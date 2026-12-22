package bookings

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/riverqueue/river"
	"github.com/vaggo/backend/internal/availability"
	"github.com/vaggo/backend/internal/security"
	"github.com/vaggo/backend/internal/staffnotify"
	"github.com/vaggo/backend/internal/tenants"
)

type RescheduleInput struct {
	Token           string     `json:"token"`
	StartsAt        time.Time  `json:"startsAt"`
	ProfessionalID  *uuid.UUID `json:"professionalId"`
	ExpectedVersion int        `json:"expectedVersion"`
}

type rescheduleAccess struct {
	ID                  uuid.UUID
	Status              string
	Version             int
	StartsAt            time.Time
	ProfessionalID      uuid.UUID
	DurationMinutes     int
	BufferBeforeMinutes int
	BufferAfterMinutes  int
	NoticeHours         int
	ServiceIDs          []uuid.UUID
}

type rowQueryer interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func loadRescheduleAccess(ctx context.Context, q rowQueryer, tenantID uuid.UUID, refCode, rawToken string, lock bool) (*rescheduleAccess, error) {
	var a rescheduleAccess
	query := `
		SELECT b.id, b.status::text, b.version, b.starts_at, b.professional_id,
		       b.total_duration_minutes,
		       COALESCE((SELECT MAX(bs.buffer_before_minutes_snapshot) FROM booking_services bs WHERE bs.tenant_id = b.tenant_id AND bs.booking_id = b.id), 0),
		       COALESCE((SELECT SUM(bs.buffer_after_minutes_snapshot) FROM booking_services bs WHERE bs.tenant_id = b.tenant_id AND bs.booking_id = b.id), 0),
		       ts.cancellation_notice_hours,
		       ARRAY(SELECT bs.service_id FROM booking_services bs WHERE bs.tenant_id = b.tenant_id AND bs.booking_id = b.id ORDER BY bs.id)
		FROM bookings b
		JOIN booking_access_tokens bat ON bat.tenant_id = b.tenant_id AND bat.booking_id = b.id
		JOIN tenant_settings ts ON ts.tenant_id = b.tenant_id
		WHERE b.tenant_id = $1 AND b.reference_code = $2
		  AND bat.token_hash = $3 AND bat.revoked_at IS NULL AND bat.expires_at > now()`
	if lock {
		query += ` FOR UPDATE OF b`
	}
	err := q.QueryRow(ctx, query, tenantID, refCode, security.HashToken(rawToken)).Scan(
		&a.ID, &a.Status, &a.Version, &a.StartsAt, &a.ProfessionalID,
		&a.DurationMinutes, &a.BufferBeforeMinutes, &a.BufferAfterMinutes,
		&a.NoticeHours, &a.ServiceIDs,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrBookingNotFound
	}
	if err != nil {
		return nil, err
	}
	if a.Status != "confirmed" && a.Status != "pending" {
		return nil, ErrInvalidTransition
	}
	if time.Now().UTC().Add(time.Duration(a.NoticeHours) * time.Hour).After(a.StartsAt) {
		return nil, ErrCancellationCutoff
	}
	if len(a.ServiceIDs) == 0 {
		return nil, ErrInvalidServices
	}
	return &a, nil
}

func (s *Service) GetRescheduleAvailability(ctx context.Context, tenant *tenants.Tenant, refCode, token, date string, professionalID *uuid.UUID) ([]availability.Slot, error) {
	a, err := loadRescheduleAccess(ctx, s.pool, tenant.ID, refCode, token, false)
	if err != nil {
		return nil, err
	}
	profile := &availability.BookingSlotProfile{
		DurationMinutes: a.DurationMinutes, BufferBeforeMinutes: a.BufferBeforeMinutes,
		BufferAfterMinutes: a.BufferAfterMinutes,
	}
	slots, err := s.availRepo.GetDayAvailabilityExcluding(ctx, tenant.ID, tenant.Timezone, date, a.ServiceIDs, professionalID, &a.ID, profile)
	if errors.Is(err, availability.ErrInvalidServices) {
		return nil, ErrInvalidServices
	}
	return slots, err
}

func (s *Service) RescheduleByToken(ctx context.Context, tenant *tenants.Tenant, refCode string, in RescheduleInput) (*BookingDetails, error) {
	if in.StartsAt.IsZero() || in.ExpectedVersion < 1 {
		return nil, ErrSlotConflict
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	a, err := loadRescheduleAccess(ctx, tx, tenant.ID, refCode, in.Token, true)
	if err != nil {
		return nil, err
	}
	if a.Version != in.ExpectedVersion {
		return nil, ErrSlotConflict
	}
	loc, err := time.LoadLocation(tenant.Timezone)
	if err != nil {
		loc = time.UTC
	}
	date := in.StartsAt.In(loc).Format("2006-01-02")
	profile := &availability.BookingSlotProfile{
		DurationMinutes: a.DurationMinutes, BufferBeforeMinutes: a.BufferBeforeMinutes,
		BufferAfterMinutes: a.BufferAfterMinutes,
	}
	// Select the target professional before taking the same per-day lock used by booking creation.
	slots, err := s.availRepo.GetDayAvailabilityExcluding(ctx, tenant.ID, tenant.Timezone, date, a.ServiceIDs, in.ProfessionalID, &a.ID, profile)
	if err != nil {
		if errors.Is(err, availability.ErrInvalidServices) {
			return nil, ErrInvalidServices
		}
		return nil, err
	}
	var target *availability.Slot
	for i := range slots {
		if slots[i].StartsAt.Equal(in.StartsAt) {
			target = &slots[i]
			break
		}
	}
	if target == nil {
		return nil, ErrSlotConflict
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, fmt.Sprintf("%s:%s:schedule", tenant.ID, target.ProfessionalID)); err != nil {
		return nil, err
	}
	lockKey := fmt.Sprintf("%s:%s:%s", tenant.ID, target.ProfessionalID, date)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, lockKey); err != nil {
		return nil, err
	}
	if err := lockServices(ctx, tx, tenant.ID, a.ServiceIDs); err != nil {
		return nil, err
	}
	slots, err = s.availRepo.GetDayAvailabilityExcluding(ctx, tenant.ID, tenant.Timezone, date, a.ServiceIDs, &target.ProfessionalID, &a.ID, profile)
	if err != nil {
		if errors.Is(err, availability.ErrInvalidServices) {
			return nil, ErrInvalidServices
		}
		return nil, err
	}
	available := false
	for _, slot := range slots {
		if slot.StartsAt.Equal(in.StartsAt) {
			available = true
			break
		}
	}
	if !available {
		return nil, ErrSlotConflict
	}
	endsAt := in.StartsAt.Add(time.Duration(a.DurationMinutes) * time.Minute)
	newVersion := a.Version + 1
	_, err = tx.Exec(ctx, `
		UPDATE bookings SET starts_at = $3, ends_at = $4, professional_id = $5,
		                    version = $6, updated_at = now()
		WHERE tenant_id = $1 AND id = $2
	`, tenant.ID, a.ID, in.StartsAt.UTC(), endsAt.UTC(), target.ProfessionalID, newVersion)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23P01" {
			return nil, ErrSlotConflict
		}
		return nil, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE booking_access_tokens SET expires_at = GREATEST(expires_at, $3)
		WHERE tenant_id = $1 AND booking_id = $2 AND revoked_at IS NULL
	`, tenant.ID, a.ID, endsAt.Add(30*24*time.Hour)); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO booking_events (tenant_id, booking_id, event_type, actor_type, payload)
		VALUES ($1, $2, 'booking_rescheduled', 'customer',
		        jsonb_build_object('oldStartsAt', $3::timestamptz, 'newStartsAt', $4::timestamptz,
		                           'oldProfessionalId', $5::uuid, 'newProfessionalId', $6::uuid))
	`, tenant.ID, a.ID, a.StartsAt, in.StartsAt.UTC(), a.ProfessionalID, target.ProfessionalID); err != nil {
		return nil, err
	}
	if s.riverClient != nil {
		if _, err := s.riverClient.InsertTx(ctx, tx, BookingConfirmationArgs{TenantID: tenant.ID, BookingID: a.ID, BookingVersion: newVersion, EventType: "booking_rescheduled"}, nil); err != nil {
			return nil, err
		}
		now := time.Now().UTC()
		for _, reminder := range []struct {
			kind   string
			before time.Duration
		}{{"24h", 24 * time.Hour}, {"1h", time.Hour}} {
			scheduledAt := in.StartsAt.UTC().Add(-reminder.before)
			if scheduledAt.After(now) {
				if _, err := s.riverClient.InsertTx(ctx, tx, BookingReminderArgs{
					TenantID: tenant.ID, BookingID: a.ID, BookingVersion: newVersion, ReminderType: reminder.kind,
				}, &river.InsertOpts{ScheduledAt: scheduledAt}); err != nil {
					return nil, err
				}
			}
		}
	}
	if err := s.staff.BookingEvent(ctx, tx, tenant.ID, a.ID, newVersion, staffnotify.EventBookingRescheduled); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return s.GetByToken(ctx, tenant.ID, refCode, in.Token)
}
