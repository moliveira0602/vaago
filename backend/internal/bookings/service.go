package bookings

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/vaggo/backend/internal/availability"
	"github.com/vaggo/backend/internal/security"
	"github.com/vaggo/backend/internal/staffnotify"
	"github.com/vaggo/backend/internal/tenants"
)

var (
	ErrSlotConflict       = errors.New("o horário selecionado já não se encontra disponível")
	ErrInvalidServices    = errors.New("um ou mais serviços são inválidos")
	ErrBookingNotFound    = errors.New("marcação não encontrada")
	ErrInvalidTransition  = errors.New("transição de estado inválida")
	ErrCancellationCutoff = errors.New("prazo de cancelamento ultrapassado")
	ErrBookingInPast      = errors.New("a marcação já passou e não pode ser aceite")
)

var allowedTransitions = map[string]map[string]bool{
	"pending":     {"confirmed": true, "cancelled": true},
	"confirmed":   {"checked_in": true, "in_progress": true, "completed": true, "cancelled": true, "no_show": true},
	"checked_in":  {"in_progress": true, "completed": true, "cancelled": true, "no_show": true},
	"in_progress": {"completed": true, "cancelled": true},
	"completed":   {},
	"cancelled":   {},
	"no_show":     {},
}

func CanTransition(from, to string) bool {
	next, ok := allowedTransitions[from]
	return ok && next[to]
}

type CreateInput struct {
	ServiceIDs     []uuid.UUID `json:"serviceIds"`
	ProfessionalID *uuid.UUID  `json:"professionalId"`
	StartsAt       time.Time   `json:"startsAt"`
	CustomerName   string      `json:"customerName"`
	CustomerPhone  string      `json:"customerPhone"`
	CustomerEmail  string      `json:"customerEmail"`
	MarketingOptIn bool        `json:"marketingOptIn"`
	// SkipApproval confirma logo a marcação mesmo com a aprovação manual ligada. Só o servidor o define (nunca vem do
	// pedido): usa-se quando a própria barbearia propôs o horário e o cliente o aceitou.
	SkipApproval bool `json:"-"`
}

type BookingResult struct {
	ID                   uuid.UUID `json:"id"`
	ReferenceCode        string    `json:"referenceCode"`
	AccessToken          string    `json:"accessToken,omitempty"`
	Status               string    `json:"status"`
	Version              int       `json:"version"`
	StartsAt             time.Time `json:"startsAt"`
	EndsAt               time.Time `json:"endsAt"`
	TotalDurationMinutes int       `json:"totalDurationMinutes"`
	TotalPriceCents      int       `json:"totalPriceCents"`
	ProfessionalID       uuid.UUID `json:"professionalId"`
	ProfessionalName     string    `json:"professionalName"`
}

type Service struct {
	pool        *pgxpool.Pool
	availRepo   *availability.Repository
	riverClient *river.Client[pgx.Tx]
	staff       *staffnotify.Enqueuer // avisos à equipa (nova marcação, cancelamento, reagendamento)
}

// WithStaffNotifier liga os avisos à equipa (dono, gerente e barbeiro da marcação).
func (s *Service) WithStaffNotifier(e *staffnotify.Enqueuer) *Service {
	s.staff = e
	return s
}

func lockServices(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, serviceIDs []uuid.UUID) error {
	rows, err := tx.Query(ctx, `SELECT id FROM services WHERE tenant_id = $1 AND id = ANY($2) ORDER BY id FOR SHARE`, tenantID, serviceIDs)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		// Reading every row acquires its lock until this transaction commits.
	}
	return rows.Err()
}

func NewService(pool *pgxpool.Pool, availRepo *availability.Repository, riverClient *river.Client[pgx.Tx]) *Service {
	return &Service{pool: pool, availRepo: availRepo, riverClient: riverClient}
}

func GenerateReferenceCode() (string, error) {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	b := make([]byte, 8)
	for i := range b {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if err != nil {
			return "", err
		}
		b[i] = alphabet[n.Int64()]
	}
	return "VG-" + string(b), nil
}

func (s *Service) CreateBooking(ctx context.Context, tenant *tenants.Tenant, in CreateInput) (*BookingResult, error) {
	if len(in.ServiceIDs) == 0 {
		return nil, ErrInvalidServices
	}

	loc, err := time.LoadLocation(tenant.Timezone)
	if err != nil {
		loc = time.UTC
	}
	localStart := in.StartsAt.In(loc)
	dateStr := localStart.Format("2006-01-02")

	// 1. Verificar disponibilidade real no backend
	slots, err := s.availRepo.GetDayAvailability(ctx, tenant.ID, tenant.Timezone, dateStr, in.ServiceIDs, in.ProfessionalID)
	if err != nil {
		if errors.Is(err, availability.ErrInvalidServices) {
			return nil, ErrInvalidServices
		}
		return nil, err
	}

	var matchedSlot *availability.Slot
	for i := range slots {
		if slots[i].StartsAt.Equal(in.StartsAt) {
			matchedSlot = &slots[i]
			break
		}
	}
	if matchedSlot == nil {
		return nil, ErrSlotConflict
	}

	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, fmt.Sprintf("%s:%s:schedule", tenant.ID, matchedSlot.ProfessionalID)); err != nil {
		return nil, err
	}

	// Serializar reservas do mesmo profissional/dia antes de repetir a verificação.
	// A constraint EXCLUDE cobre sobreposição do serviço; este lock também cobre
	// buffers de preparação/limpeza, que não estão no time_range persistido.
	lockKey := fmt.Sprintf("%s:%s:%s", tenant.ID, matchedSlot.ProfessionalID, dateStr)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, lockKey); err != nil {
		return nil, err
	}
	if err := lockServices(ctx, tx, tenant.ID, in.ServiceIDs); err != nil {
		return nil, err
	}
	currentSlots, err := s.availRepo.GetDayAvailability(ctx, tenant.ID, tenant.Timezone, dateStr, in.ServiceIDs, &matchedSlot.ProfessionalID)
	if err != nil {
		return nil, err
	}
	stillAvailable := false
	for _, slot := range currentSlots {
		if slot.StartsAt.Equal(in.StartsAt) {
			stillAvailable = true
			break
		}
	}
	if !stillAvailable {
		return nil, ErrSlotConflict
	}

	// 2. Carregar serviços reais da BD (nunca confiar em preços/durações do frontend)
	rows, err := tx.Query(ctx, `
		SELECT id, name, duration_minutes, buffer_before_minutes, buffer_after_minutes, price_cents
		FROM services
		WHERE tenant_id = $1 AND is_active = true AND id = ANY($2)
	`, tenant.ID, in.ServiceIDs)
	if err != nil {
		return nil, err
	}
	var svcs []availability.ServiceSummary
	var totalDuration, totalPrice int
	for rows.Next() {
		var sv availability.ServiceSummary
		if err := rows.Scan(&sv.ID, &sv.Name, &sv.DurationMinutes, &sv.BufferBeforeMinutes, &sv.BufferAfterMinutes, &sv.PriceCents); err != nil {
			rows.Close()
			return nil, err
		}
		totalDuration += sv.DurationMinutes
		totalPrice += sv.PriceCents
		svcs = append(svcs, sv)
	}
	rows.Close()
	if len(svcs) != len(in.ServiceIDs) {
		return nil, ErrInvalidServices
	}

	var profName string
	err = tx.QueryRow(ctx, `
		SELECT name FROM professionals WHERE tenant_id = $1 AND id = $2 AND is_active = true
	`, tenant.ID, matchedSlot.ProfessionalID).Scan(&profName)
	if err != nil {
		return nil, ErrSlotConflict
	}

	// 3. Upsert cliente
	var customerID uuid.UUID
	var emailPtr *string
	if trimmed := strings.TrimSpace(in.CustomerEmail); trimmed != "" {
		emailPtr = &trimmed
	}
	err = tx.QueryRow(ctx, `
		INSERT INTO customers (tenant_id, full_name, phone_e164, email, marketing_opt_in, marketing_opt_in_at)
		VALUES ($1, $2, $3, $4, $5, CASE WHEN $5 THEN now() ELSE NULL END)
		ON CONFLICT (tenant_id, phone_e164) DO UPDATE
		SET full_name = EXCLUDED.full_name,
		    email = COALESCE(EXCLUDED.email, customers.email),
		    updated_at = now()
		RETURNING id
	`, tenant.ID, strings.TrimSpace(in.CustomerName), strings.TrimSpace(in.CustomerPhone), emailPtr, in.MarketingOptIn).Scan(&customerID)
	if err != nil {
		return nil, err
	}

	// 4. Inserir marcação (protegida por EXCLUDE USING gist contra concorrência)
	refCode, err := GenerateReferenceCode()
	if err != nil {
		return nil, err
	}
	endsAt := in.StartsAt.Add(time.Duration(totalDuration) * time.Minute)

	var requireApproval bool
	if err := tx.QueryRow(ctx, `SELECT require_booking_approval FROM tenant_settings WHERE tenant_id = $1`, tenant.ID).Scan(&requireApproval); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	requireApproval = requireApproval && !in.SkipApproval
	initialStatus := "confirmed"
	if requireApproval {
		initialStatus = "pending"
	}

	var bookingID uuid.UUID
	err = tx.QueryRow(ctx, `
		INSERT INTO bookings (
			tenant_id, customer_id, professional_id, reference_code, status, version,
			starts_at, ends_at, total_duration_minutes, total_price_cents, source
		)
		VALUES ($1, $2, $3, $4, $9::booking_status, 1, $5, $6, $7, $8, 'customer_pwa')
		RETURNING id
	`, tenant.ID, customerID, matchedSlot.ProfessionalID, refCode, in.StartsAt.UTC(), endsAt.UTC(), totalDuration, totalPrice, initialStatus).Scan(&bookingID)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23P01" {
			return nil, ErrSlotConflict
		}
		return nil, err
	}

	// 5. Inserir booking_services & booking_events
	for _, sv := range svcs {
		_, err = tx.Exec(ctx, `
			INSERT INTO booking_services (
				tenant_id, booking_id, service_id, service_name_snapshot,
				duration_minutes_snapshot, buffer_before_minutes_snapshot,
				buffer_after_minutes_snapshot, price_cents_snapshot
			)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		`, tenant.ID, bookingID, sv.ID, sv.Name, sv.DurationMinutes, sv.BufferBeforeMinutes, sv.BufferAfterMinutes, sv.PriceCents)
		if err != nil {
			return nil, err
		}
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO booking_events (tenant_id, booking_id, event_type, actor_type)
		VALUES ($1, $2, 'booking_created', 'customer')
	`, tenant.ID, bookingID)
	if err != nil {
		return nil, err
	}

	// 6. Gerar access token seguro para gestão sem conta
	rawToken, tokenHash, err := security.GenerateToken(32)
	if err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO booking_access_tokens (tenant_id, booking_id, token_hash, expires_at)
		VALUES ($1, $2, $3, $4)
	`, tenant.ID, bookingID, tokenHash, endsAt.Add(30*24*time.Hour))
	if err != nil {
		return nil, err
	}

	// 7. Enfileirar jobs River NA MESMA TRANSAÇÃO
	// Com aprovação ativa a marcação fica pendente: o cliente só é notificado (email + push)
	// quando a barbearia a aceita (ver Accept).
	if !requireApproval {
		if err := s.enqueueConfirmation(ctx, tx, tenant.ID, bookingID, 1, in.StartsAt); err != nil {
			return nil, err
		}
	}

	// A equipa é avisada de toda a marcação nova, também das que ficam por aceitar.
	if err := s.staff.BookingEvent(ctx, tx, tenant.ID, bookingID, 1, staffnotify.EventBookingCreated); err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}

	return &BookingResult{
		ID:                   bookingID,
		ReferenceCode:        refCode,
		AccessToken:          rawToken,
		Status:               initialStatus,
		Version:              1,
		StartsAt:             in.StartsAt,
		EndsAt:               endsAt,
		TotalDurationMinutes: totalDuration,
		TotalPriceCents:      totalPrice,
		ProfessionalID:       matchedSlot.ProfessionalID,
		ProfessionalName:     profName,
	}, nil
}

func (s *Service) CancelByToken(ctx context.Context, tenantID uuid.UUID, refCode, rawToken, reason string) error {
	tokenHash := security.HashToken(rawToken)
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var bookingID uuid.UUID
	var status string
	var startsAt time.Time
	var noticeHours, version int
	err = tx.QueryRow(ctx, `
		SELECT b.id, b.status::text, b.starts_at, ts.cancellation_notice_hours, b.version
		FROM bookings b
		JOIN booking_access_tokens bat ON bat.tenant_id = b.tenant_id AND bat.booking_id = b.id
		JOIN tenant_settings ts ON ts.tenant_id = b.tenant_id
		WHERE b.tenant_id = $1 AND b.reference_code = $2
		  AND bat.token_hash = $3 AND bat.revoked_at IS NULL AND bat.expires_at > now()
		FOR UPDATE OF b
	`, tenantID, refCode, tokenHash).Scan(&bookingID, &status, &startsAt, &noticeHours, &version)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrBookingNotFound
		}
		return err
	}
	if !CanTransition(status, "cancelled") {
		return ErrInvalidTransition
	}
	if time.Now().UTC().Add(time.Duration(noticeHours) * time.Hour).After(startsAt) {
		return ErrCancellationCutoff
	}

	_, err = tx.Exec(ctx, `
		UPDATE bookings
		SET status = 'cancelled', version = version + 1, cancellation_reason = $3, updated_at = now()
		WHERE tenant_id = $1 AND id = $2
	`, tenantID, bookingID, reason)
	if err != nil {
		return err
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO booking_events (tenant_id, booking_id, event_type, actor_type, payload)
		VALUES ($1, $2, 'booking_cancelled', 'customer', jsonb_build_object('reason', $3::text))
	`, tenantID, bookingID, reason)
	if err != nil {
		return err
	}
	if err := s.staff.BookingEvent(ctx, tx, tenantID, bookingID, version+1, staffnotify.EventBookingCancelled); err != nil {
		return err
	}

	return tx.Commit(ctx)
}

type BookingDetails struct {
	ID                   uuid.UUID   `json:"id"`
	ReferenceCode        string      `json:"referenceCode"`
	Status               string      `json:"status"`
	Version              int         `json:"version"`
	StartsAt             time.Time   `json:"startsAt"`
	EndsAt               time.Time   `json:"endsAt"`
	TotalDurationMinutes int         `json:"totalDurationMinutes"`
	TotalPriceCents      int         `json:"totalPriceCents"`
	ProfessionalID       uuid.UUID   `json:"professionalId"`
	ProfessionalName     string      `json:"professionalName"`
	CustomerName         string      `json:"customerName"`
	Services             []string    `json:"services"`
	Review               *ReviewView `json:"review,omitempty"`
}

func (s *Service) GetByToken(ctx context.Context, tenantID uuid.UUID, refCode, rawToken string) (*BookingDetails, error) {
	tokenHash := security.HashToken(rawToken)
	var d BookingDetails
	err := s.pool.QueryRow(ctx, `
		SELECT b.id, b.reference_code, b.status::text, b.version, b.starts_at, b.ends_at,
		       b.total_duration_minutes, b.total_price_cents,
		       p.id, p.name, c.full_name,
		       COALESCE(array_agg(bs.service_name_snapshot) FILTER (WHERE bs.id IS NOT NULL), '{}')
		FROM bookings b
		JOIN booking_access_tokens bat ON bat.tenant_id = b.tenant_id AND bat.booking_id = b.id
		JOIN professionals p ON p.tenant_id = b.tenant_id AND p.id = b.professional_id
		JOIN customers c ON c.tenant_id = b.tenant_id AND c.id = b.customer_id
		LEFT JOIN booking_services bs ON bs.tenant_id = b.tenant_id AND bs.booking_id = b.id
		WHERE b.tenant_id = $1 AND b.reference_code = $2
		  AND bat.token_hash = $3 AND bat.revoked_at IS NULL AND bat.expires_at > now()
		GROUP BY b.id, p.id, c.id
	`, tenantID, refCode, tokenHash).Scan(
		&d.ID, &d.ReferenceCode, &d.Status, &d.Version, &d.StartsAt, &d.EndsAt,
		&d.TotalDurationMinutes, &d.TotalPriceCents,
		&d.ProfessionalID, &d.ProfessionalName, &d.CustomerName, &d.Services,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrBookingNotFound
		}
		return nil, err
	}
	d.Review = s.reviewFor(ctx, tenantID, d.ID)
	return &d, nil
}

// enqueueConfirmation enfileira (na transação) a confirmação por email + push e os lembretes 24h/1h.
func (s *Service) enqueueConfirmation(ctx context.Context, tx pgx.Tx, tenantID, bookingID uuid.UUID, version int, startsAt time.Time) error {
	if s.riverClient == nil {
		return nil
	}
	if _, err := s.riverClient.InsertTx(ctx, tx, BookingConfirmationArgs{
		TenantID: tenantID, BookingID: bookingID, BookingVersion: version,
	}, nil); err != nil {
		return fmt.Errorf("enfileirar confirmação: %w", err)
	}
	now := time.Now().UTC()
	for _, r := range []struct {
		kind   string
		before time.Duration
	}{{"24h", 24 * time.Hour}, {"1h", time.Hour}} {
		at := startsAt.UTC().Add(-r.before)
		if !at.After(now) {
			continue
		}
		if _, err := s.riverClient.InsertTx(ctx, tx, BookingReminderArgs{
			TenantID: tenantID, BookingID: bookingID, BookingVersion: version, ReminderType: r.kind,
		}, &river.InsertOpts{ScheduledAt: at}); err != nil {
			return fmt.Errorf("enfileirar lembrete %s: %w", r.kind, err)
		}
	}
	return nil
}

// CancelByStaff é o cancelamento (ou recusa, se estava pendente) feito pela barbearia. Na mesma transação regista o evento
// e enfileira o aviso ao cliente (e-mail e push), desde que a marcação ainda não tenha passado.
// professionalID, se não nulo, restringe a marcações desse profissional.
func (s *Service) CancelByStaff(ctx context.Context, tenantID, bookingID uuid.UUID, professionalID *uuid.UUID, actorID *uuid.UUID) error {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var status string
	var version int
	var startsAt time.Time
	err = tx.QueryRow(ctx, `
		SELECT status::text, version, starts_at FROM bookings
		WHERE tenant_id = $1 AND id = $2 AND ($3::uuid IS NULL OR professional_id = $3)
		FOR UPDATE
	`, tenantID, bookingID, professionalID).Scan(&status, &version, &startsAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrBookingNotFound
		}
		return err
	}
	if !CanTransition(status, "cancelled") {
		return ErrInvalidTransition
	}
	newVersion := version + 1
	if _, err := tx.Exec(ctx, `
		UPDATE bookings SET status = 'cancelled', version = $3, updated_at = now()
		WHERE tenant_id = $1 AND id = $2
	`, tenantID, bookingID, newVersion); err != nil {
		return err
	}
	eventType := EventCancelledByShop
	if status == "pending" {
		eventType = EventDeclined
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO booking_events (tenant_id, booking_id, event_type, actor_type, actor_id, payload)
		VALUES ($1, $2, $3, 'staff', $4, jsonb_build_object('previousStatus', $5::text))
	`, tenantID, bookingID, "booking_cancelled_by_staff", actorID, status); err != nil {
		return err
	}
	if s.riverClient != nil && startsAt.After(time.Now()) {
		if _, err := s.riverClient.InsertTx(ctx, tx, BookingConfirmationArgs{
			TenantID: tenantID, BookingID: bookingID, BookingVersion: newVersion, EventType: eventType,
		}, nil); err != nil {
			return fmt.Errorf("enfileirar aviso de cancelamento: %w", err)
		}
	}
	return tx.Commit(ctx)
}

// Accept é a aceitação da marcação pela barbearia: pending -> confirmed. Na mesma transação
// regista o evento e enfileira o email e a notificação push ao cliente, mais os lembretes.
// professionalID, se não nulo, restringe a marcações desse profissional.
func (s *Service) Accept(ctx context.Context, tenantID, bookingID uuid.UUID, professionalID *uuid.UUID, actorID *uuid.UUID) error {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var status string
	var version int
	var startsAt time.Time
	err = tx.QueryRow(ctx, `
		SELECT status::text, version, starts_at FROM bookings
		WHERE tenant_id = $1 AND id = $2 AND ($3::uuid IS NULL OR professional_id = $3)
		FOR UPDATE
	`, tenantID, bookingID, professionalID).Scan(&status, &version, &startsAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrBookingNotFound
		}
		return err
	}
	if !CanTransition(status, "confirmed") {
		return ErrInvalidTransition
	}
	if !startsAt.After(time.Now()) {
		return ErrBookingInPast
	}
	newVersion := version + 1
	if _, err := tx.Exec(ctx, `
		UPDATE bookings SET status = 'confirmed', version = $3, updated_at = now()
		WHERE tenant_id = $1 AND id = $2
	`, tenantID, bookingID, newVersion); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO booking_events (tenant_id, booking_id, event_type, actor_type, actor_id)
		VALUES ($1, $2, 'booking_accepted', 'staff', $3)
	`, tenantID, bookingID, actorID); err != nil {
		return err
	}
	if err := s.enqueueConfirmation(ctx, tx, tenantID, bookingID, newVersion, startsAt); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
