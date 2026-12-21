package availability

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrInvalidServices = errors.New("serviços inválidos ou indisponíveis")

type TimeWindow struct {
	Start time.Time
	End   time.Time
}

type WorkingWindow struct {
	StartTime time.Time // apenas hora/minuto relevantes
	EndTime   time.Time
}

type ComputeParams struct {
	Date                time.Time // data alvo na timezone do tenant (00:00:00)
	Location            *time.Location
	Now                 time.Time
	SlotIntervalMinutes int
	ServiceDuration     time.Duration
	BufferBefore        time.Duration
	BufferAfter         time.Duration
	MinAdvance          time.Duration
	MaxAdvanceDays      int
	WorkingWindows      []WorkingWindow
	Breaks              []WorkingWindow
	Exceptions          []TimeWindow // bloqueios/ausências em UTC/local
	BusyBookings        []TimeWindow // marcações existentes [start, end)
	ProfessionalID      uuid.UUID
}

type Slot struct {
	StartsAt       time.Time `json:"startsAt"`
	EndsAt         time.Time `json:"endsAt"`
	ProfessionalID uuid.UUID `json:"professionalId"`
	Period         string    `json:"period"` // "morning" | "afternoon" | "evening"
}

func PeriodForHour(hour int) string {
	switch {
	case hour < 12:
		return "morning"
	case hour < 18:
		return "afternoon"
	default:
		return "evening"
	}
}

func overlaps(aStart, aEnd, bStart, bEnd time.Time) bool {
	return aStart.Before(bEnd) && bStart.Before(aEnd)
}

// ComputeAvailableSlots calcula horários disponíveis de forma determinística respeitando
// fuso horário, buffers, pausas, exceções, antecedência mínima e horizonte máximo.
func ComputeAvailableSlots(p ComputeParams) []Slot {
	if p.SlotIntervalMinutes <= 0 || p.ServiceDuration <= 0 || p.Location == nil {
		return nil
	}

	localDate := time.Date(p.Date.Year(), p.Date.Month(), p.Date.Day(), 0, 0, 0, 0, p.Location)
	nowLocal := p.Now.In(p.Location)
	earliestAllowed := nowLocal.Add(p.MinAdvance)
	latestDate := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 23, 59, 59, 0, p.Location).
		AddDate(0, 0, p.MaxAdvanceDays)

	if localDate.After(latestDate) {
		return nil
	}

	var blocked []TimeWindow
	for _, br := range p.Breaks {
		bStart := time.Date(localDate.Year(), localDate.Month(), localDate.Day(), br.StartTime.Hour(), br.StartTime.Minute(), 0, 0, p.Location)
		bEnd := time.Date(localDate.Year(), localDate.Month(), localDate.Day(), br.EndTime.Hour(), br.EndTime.Minute(), 0, 0, p.Location)
		if bEnd.After(bStart) {
			blocked = append(blocked, TimeWindow{Start: bStart, End: bEnd})
		}
	}
	blocked = append(blocked, p.Exceptions...)
	blocked = append(blocked, p.BusyBookings...)

	step := time.Duration(p.SlotIntervalMinutes) * time.Minute
	var slots []Slot

	for _, ww := range p.WorkingWindows {
		wStart := time.Date(localDate.Year(), localDate.Month(), localDate.Day(), ww.StartTime.Hour(), ww.StartTime.Minute(), 0, 0, p.Location)
		wEnd := time.Date(localDate.Year(), localDate.Month(), localDate.Day(), ww.EndTime.Hour(), ww.EndTime.Minute(), 0, 0, p.Location)

		for cursor := wStart; ; cursor = cursor.Add(step) {
			serviceEnd := cursor.Add(p.ServiceDuration)
			if serviceEnd.After(wEnd) {
				break
			}
			if cursor.Before(earliestAllowed) {
				continue
			}

			occupyStart := cursor.Add(-p.BufferBefore)
			occupyEnd := serviceEnd.Add(p.BufferAfter)

			conflict := false
			for _, b := range blocked {
				if overlaps(occupyStart, occupyEnd, b.Start, b.End) {
					conflict = true
					break
				}
			}
			if !conflict {
				slots = append(slots, Slot{
					StartsAt:       cursor,
					EndsAt:         serviceEnd,
					ProfessionalID: p.ProfessionalID,
					Period:         PeriodForHour(cursor.Hour()),
				})
			}
		}
	}

	return slots
}

type ServiceSummary struct {
	ID                  uuid.UUID
	DurationMinutes     int
	BufferBeforeMinutes int
	BufferAfterMinutes  int
	PriceCents          int
	Name                string
}

type Repository struct {
	pool *pgxpool.Pool
}

func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

func (r *Repository) GetDayAvailability(
	ctx context.Context,
	tenantID uuid.UUID,
	timezone string,
	dateStr string,
	serviceIDs []uuid.UUID,
	professionalID *uuid.UUID,
) ([]Slot, error) {
	return r.GetDayAvailabilityExcluding(ctx, tenantID, timezone, dateStr, serviceIDs, professionalID, nil, nil)
}

type BookingSlotProfile struct {
	DurationMinutes     int
	BufferBeforeMinutes int
	BufferAfterMinutes  int
}

// GetDayAvailabilityExcluding evaluates a booking's saved duration and buffers
// while omitting that booking from the busy list during rescheduling.
func (r *Repository) GetDayAvailabilityExcluding(
	ctx context.Context,
	tenantID uuid.UUID,
	timezone string,
	dateStr string,
	serviceIDs []uuid.UUID,
	professionalID *uuid.UUID,
	excludedBookingID *uuid.UUID,
	profile *BookingSlotProfile,
) ([]Slot, error) {
	loc, err := time.LoadLocation(timezone)
	if err != nil {
		loc = time.UTC
	}
	targetDate, err := time.ParseInLocation("2006-01-02", dateStr, loc)
	if err != nil {
		return nil, fmt.Errorf("data inválida (esperado YYYY-MM-DD): %w", err)
	}

	var minAdvMin, maxAdvDays, slotInterval int
	err = r.pool.QueryRow(ctx, `
		SELECT min_advance_minutes, max_advance_days, slot_interval_minutes
		FROM tenant_settings WHERE tenant_id = $1
	`, tenantID).Scan(&minAdvMin, &maxAdvDays, &slotInterval)
	if err != nil {
		return nil, fmt.Errorf("carregar definições do tenant: %w", err)
	}

	// Somar duração e buffers dos serviços selecionados
	var serviceCount, totalDuration, maxBufferBefore, totalBufferAfter int
	err = r.pool.QueryRow(ctx, `
		SELECT COUNT(*), COALESCE(SUM(duration_minutes), 0),
		       COALESCE(MAX(buffer_before_minutes), 0),
		       COALESCE(SUM(buffer_after_minutes), 0)
		FROM services
		WHERE tenant_id = $1 AND is_active = true AND id = ANY($2)
	`, tenantID, serviceIDs).Scan(&serviceCount, &totalDuration, &maxBufferBefore, &totalBufferAfter)
	if err != nil {
		return nil, err
	}
	if totalDuration <= 0 || serviceCount != len(serviceIDs) {
		return nil, ErrInvalidServices
	}
	if profile != nil {
		totalDuration = profile.DurationMinutes
		maxBufferBefore = profile.BufferBeforeMinutes
		totalBufferAfter = profile.BufferAfterMinutes
	}

	// Selecionar profissionais habilitados para TODOS os serviços pedidos
	var profIDs []uuid.UUID
	if professionalID != nil {
		var count int
		err = r.pool.QueryRow(ctx, `
			SELECT COUNT(DISTINCT ps.service_id)
			FROM professional_services ps
			JOIN professionals p ON p.tenant_id = ps.tenant_id AND p.id = ps.professional_id
			WHERE ps.tenant_id = $1 AND ps.professional_id = $2 AND p.is_active = true AND ps.service_id = ANY($3)
		`, tenantID, *professionalID, serviceIDs).Scan(&count)
		if err != nil || count < len(serviceIDs) {
			return []Slot{}, nil
		}
		profIDs = []uuid.UUID{*professionalID}
	} else {
		rows, err := r.pool.Query(ctx, `
			SELECT p.id
			FROM professionals p
			JOIN professional_services ps ON ps.tenant_id = p.tenant_id AND ps.professional_id = p.id
			WHERE p.tenant_id = $1 AND p.is_active = true AND ps.service_id = ANY($2)
			GROUP BY p.id, p.sort_order
			HAVING COUNT(DISTINCT ps.service_id) = $3
			ORDER BY p.sort_order ASC
		`, tenantID, serviceIDs, len(serviceIDs))
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var id uuid.UUID
			if err := rows.Scan(&id); err != nil {
				return nil, err
			}
			profIDs = append(profIDs, id)
		}
	}

	dow := int(targetDate.Weekday())
	dayStart := time.Date(targetDate.Year(), targetDate.Month(), targetDate.Day(), 0, 0, 0, 0, loc)
	dayEnd := dayStart.AddDate(0, 0, 1)
	now := time.Now().In(loc)

	var allSlots []Slot
	seenStart := make(map[int64]bool)

	for _, pid := range profIDs {
		ww, err := r.loadWorkingWindows(ctx, tenantID, pid, dow)
		if err != nil || len(ww) == 0 {
			continue
		}
		breaks, err := r.loadBreaks(ctx, tenantID, pid, dow)
		if err != nil {
			return nil, err
		}
		exceptions, err := r.loadExceptions(ctx, tenantID, pid, dayStart, dayEnd)
		if err != nil {
			return nil, err
		}
		busy, err := r.loadBusyBookings(ctx, tenantID, pid, dayStart, dayEnd, excludedBookingID)
		if err != nil {
			return nil, err
		}

		slots := ComputeAvailableSlots(ComputeParams{
			Date:                targetDate,
			Location:            loc,
			Now:                 now,
			SlotIntervalMinutes: slotInterval,
			ServiceDuration:     time.Duration(totalDuration) * time.Minute,
			BufferBefore:        time.Duration(maxBufferBefore) * time.Minute,
			BufferAfter:         time.Duration(totalBufferAfter) * time.Minute,
			MinAdvance:          time.Duration(minAdvMin) * time.Minute,
			MaxAdvanceDays:      maxAdvDays,
			WorkingWindows:      ww,
			Breaks:              breaks,
			Exceptions:          exceptions,
			BusyBookings:        busy,
			ProfessionalID:      pid,
		})

		for _, s := range slots {
			if professionalID == nil {
				ts := s.StartsAt.Unix()
				if seenStart[ts] {
					continue
				}
				seenStart[ts] = true
			}
			allSlots = append(allSlots, s)
		}
	}

	sort.Slice(allSlots, func(i, j int) bool {
		return allSlots[i].StartsAt.Before(allSlots[j].StartsAt)
	})

	if allSlots == nil {
		return []Slot{}, nil
	}
	return allSlots, nil
}

func (r *Repository) loadWorkingWindows(ctx context.Context, tenantID, profID uuid.UUID, dow int) ([]WorkingWindow, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT start_time, end_time FROM working_hours
		WHERE tenant_id = $1 AND professional_id = $2 AND day_of_week = $3
		ORDER BY start_time ASC
	`, tenantID, profID, dow)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var res []WorkingWindow
	for rows.Next() {
		var w WorkingWindow
		if err := rows.Scan(&w.StartTime, &w.EndTime); err != nil {
			return nil, err
		}
		res = append(res, w)
	}
	return res, rows.Err()
}

func (r *Repository) loadBreaks(ctx context.Context, tenantID, profID uuid.UUID, dow int) ([]WorkingWindow, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT start_time, end_time FROM schedule_breaks
		WHERE tenant_id = $1 AND professional_id = $2 AND day_of_week = $3
	`, tenantID, profID, dow)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var res []WorkingWindow
	for rows.Next() {
		var w WorkingWindow
		if err := rows.Scan(&w.StartTime, &w.EndTime); err != nil {
			return nil, err
		}
		res = append(res, w)
	}
	return res, rows.Err()
}

func (r *Repository) loadExceptions(ctx context.Context, tenantID, profID uuid.UUID, start, end time.Time) ([]TimeWindow, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT starts_at, ends_at FROM schedule_exceptions
		WHERE tenant_id = $1
		  AND (professional_id IS NULL OR professional_id = $2)
		  AND is_closed = true
		  AND starts_at < $4 AND ends_at > $3
	`, tenantID, profID, start, end)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var res []TimeWindow
	for rows.Next() {
		var tw TimeWindow
		if err := rows.Scan(&tw.Start, &tw.End); err != nil {
			return nil, err
		}
		res = append(res, tw)
	}
	return res, rows.Err()
}

func (r *Repository) loadBusyBookings(ctx context.Context, tenantID, profID uuid.UUID, start, end time.Time, excludedBookingID *uuid.UUID) ([]TimeWindow, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT b.starts_at - make_interval(mins => COALESCE(MAX(bs.buffer_before_minutes_snapshot), 0)::int),
		       b.ends_at + make_interval(mins => COALESCE(SUM(bs.buffer_after_minutes_snapshot), 0)::int)
		FROM bookings b
		LEFT JOIN booking_services bs ON bs.tenant_id = b.tenant_id AND bs.booking_id = b.id
		WHERE b.tenant_id = $1 AND b.professional_id = $2
		  AND b.status NOT IN ('cancelled', 'no_show')
		  AND ($5::uuid IS NULL OR b.id <> $5)
		GROUP BY b.id
		HAVING b.starts_at - make_interval(mins => COALESCE(MAX(bs.buffer_before_minutes_snapshot), 0)::int) < $4
		   AND b.ends_at + make_interval(mins => COALESCE(SUM(bs.buffer_after_minutes_snapshot), 0)::int) > $3
	`, tenantID, profID, start, end, excludedBookingID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var res []TimeWindow
	for rows.Next() {
		var tw TimeWindow
		if err := rows.Scan(&tw.Start, &tw.End); err != nil {
			return nil, err
		}
		res = append(res, tw)
	}
	return res, rows.Err()
}
