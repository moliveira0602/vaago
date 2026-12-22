package business

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vaggo/backend/internal/auth"
)

type scheduleException struct {
	ID       uuid.UUID `json:"id"`
	StartsAt time.Time `json:"startsAt"`
	EndsAt   time.Time `json:"endsAt"`
	Reason   *string   `json:"reason"`
}

type exceptionInput struct {
	StartsAtLocal string `json:"startsAtLocal"`
	EndsAtLocal   string `json:"endsAtLocal"`
	Reason        string `json:"reason"`
}

func parseExceptionInput(in *exceptionInput, timezone string) (time.Time, time.Time, bool) {
	in.Reason = strings.TrimSpace(in.Reason)
	if len([]rune(in.Reason)) > 160 {
		return time.Time{}, time.Time{}, false
	}
	loc, err := time.LoadLocation(timezone)
	if err != nil {
		return time.Time{}, time.Time{}, false
	}
	start, errStart := time.ParseInLocation("2006-01-02T15:04", in.StartsAtLocal, loc)
	end, errEnd := time.ParseInLocation("2006-01-02T15:04", in.EndsAtLocal, loc)
	if errStart != nil || errEnd != nil || start.Format("2006-01-02T15:04") != in.StartsAtLocal ||
		end.Format("2006-01-02T15:04") != in.EndsAtLocal || !end.After(start) || !end.After(time.Now()) ||
		end.Sub(start) > 31*24*time.Hour {
		return time.Time{}, time.Time{}, false
	}
	return start.UTC(), end.UTC(), true
}

func (h *Handler) ListScheduleExceptionsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tenantID, professionalID, ok := scheduleProfessionalID(w, r)
		if !ok {
			return
		}
		var exists bool
		if err := h.pool.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM professionals WHERE tenant_id = $1 AND id = $2 AND is_active = true)`, tenantID, professionalID).Scan(&exists); err != nil {
			http.Error(w, `{"error":"erro ao carregar ausências"}`, http.StatusInternalServerError)
			return
		}
		if !exists {
			http.Error(w, `{"error":"profissional não encontrado"}`, http.StatusNotFound)
			return
		}
		rows, err := h.pool.Query(r.Context(), `
			SELECT id, starts_at, ends_at, reason FROM schedule_exceptions
			WHERE tenant_id = $1 AND professional_id = $2 AND is_closed = true AND ends_at > now()
			ORDER BY starts_at LIMIT 100
		`, tenantID, professionalID)
		if err != nil {
			http.Error(w, `{"error":"erro ao carregar ausências"}`, http.StatusInternalServerError)
			return
		}
		defer rows.Close()
		items := []scheduleException{}
		for rows.Next() {
			var item scheduleException
			if err := rows.Scan(&item.ID, &item.StartsAt, &item.EndsAt, &item.Reason); err != nil {
				http.Error(w, `{"error":"erro ao ler ausências"}`, http.StatusInternalServerError)
				return
			}
			items = append(items, item)
		}
		if rows.Err() != nil {
			http.Error(w, `{"error":"erro ao ler ausências"}`, http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"exceptions": items})
	}
}

func (h *Handler) CreateScheduleExceptionHandler() http.HandlerFunc {
	return h.saveScheduleException(true)
}

func (h *Handler) UpdateScheduleExceptionHandler() http.HandlerFunc {
	return h.saveScheduleException(false)
}

func (h *Handler) saveScheduleException(create bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tenantID, professionalID, ok := scheduleProfessionalID(w, r)
		if !ok {
			return
		}
		var exceptionID uuid.UUID
		if !create {
			var err error
			exceptionID, err = uuid.Parse(chi.URLParam(r, "exceptionId"))
			if err != nil {
				http.Error(w, `{"error":"ausência inválida"}`, http.StatusBadRequest)
				return
			}
		}
		var in exceptionInput
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&in) != nil {
			http.Error(w, `{"error":"dados inválidos"}`, http.StatusBadRequest)
			return
		}
		var timezone string
		if err := h.pool.QueryRow(r.Context(), `SELECT timezone FROM tenants WHERE id = $1`, tenantID).Scan(&timezone); err != nil {
			http.Error(w, `{"error":"erro ao carregar estabelecimento"}`, http.StatusInternalServerError)
			return
		}
		start, end, valid := parseExceptionInput(&in, timezone)
		if !valid {
			http.Error(w, `{"error":"indique um intervalo futuro válido, até 31 dias, no fuso do estabelecimento"}`, http.StatusBadRequest)
			return
		}
		tx, err := h.pool.Begin(r.Context())
		if err != nil {
			http.Error(w, `{"error":"erro ao guardar ausência"}`, http.StatusInternalServerError)
			return
		}
		defer func() { _ = tx.Rollback(r.Context()) }()
		loc, _ := time.LoadLocation(timezone)
		for day := time.Date(start.In(loc).Year(), start.In(loc).Month(), start.In(loc).Day(), 0, 0, 0, 0, loc); day.Before(end.In(loc)); day = day.AddDate(0, 0, 1) {
			lockKey := fmt.Sprintf("%s:%s:%s", tenantID, professionalID, day.Format("2006-01-02"))
			if _, err := tx.Exec(r.Context(), `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, lockKey); err != nil {
				http.Error(w, `{"error":"erro ao guardar ausência"}`, http.StatusInternalServerError)
				return
			}
		}
		var active bool
		if err := tx.QueryRow(r.Context(), `SELECT is_active FROM professionals WHERE tenant_id = $1 AND id = $2 FOR UPDATE`, tenantID, professionalID).Scan(&active); errors.Is(err, pgx.ErrNoRows) {
			http.Error(w, `{"error":"profissional não encontrado"}`, http.StatusNotFound)
			return
		} else if err != nil {
			http.Error(w, `{"error":"erro ao guardar ausência"}`, http.StatusInternalServerError)
			return
		}
		if !active {
			http.Error(w, `{"error":"profissional inativo"}`, http.StatusConflict)
			return
		}
		if !create {
			var exists bool
			if err := tx.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM schedule_exceptions WHERE tenant_id = $1 AND professional_id = $2 AND id = $3 AND is_closed = true)`, tenantID, professionalID, exceptionID).Scan(&exists); err != nil {
				http.Error(w, `{"error":"erro ao guardar ausência"}`, http.StatusInternalServerError)
				return
			} else if !exists {
				http.Error(w, `{"error":"ausência não encontrada"}`, http.StatusNotFound)
				return
			}
		}
		var hasBooking bool
		if err := tx.QueryRow(r.Context(), `
			SELECT EXISTS (
			  SELECT 1 FROM bookings b WHERE b.tenant_id = $1 AND b.professional_id = $2
			    AND b.status NOT IN ('cancelled', 'no_show', 'completed')
			    AND b.starts_at - make_interval(mins => COALESCE((SELECT MAX(bs.buffer_before_minutes_snapshot) FROM booking_services bs WHERE bs.tenant_id = b.tenant_id AND bs.booking_id = b.id), 0)::int) < $4
			    AND b.ends_at + make_interval(mins => COALESCE((SELECT SUM(bs.buffer_after_minutes_snapshot) FROM booking_services bs WHERE bs.tenant_id = b.tenant_id AND bs.booking_id = b.id), 0)::int) > $3
			)
		`, tenantID, professionalID, start, end).Scan(&hasBooking); err != nil {
			http.Error(w, `{"error":"erro ao verificar marcações"}`, http.StatusInternalServerError)
			return
		}
		if hasBooking {
			http.Error(w, `{"error":"existem marcações neste período; reagende-as antes de registar a ausência"}`, http.StatusConflict)
			return
		}
		var reason *string
		if in.Reason != "" {
			reason = &in.Reason
		}
		if create {
			err = tx.QueryRow(r.Context(), `
				INSERT INTO schedule_exceptions (tenant_id, professional_id, starts_at, ends_at, is_closed, reason)
				VALUES ($1, $2, $3, $4, true, $5) RETURNING id
			`, tenantID, professionalID, start, end, reason).Scan(&exceptionID)
		} else {
			err = tx.QueryRow(r.Context(), `
				UPDATE schedule_exceptions SET starts_at = $4, ends_at = $5, reason = $6
				WHERE tenant_id = $1 AND professional_id = $2 AND id = $3 AND is_closed = true RETURNING id
			`, tenantID, professionalID, exceptionID, start, end, reason).Scan(&exceptionID)
		}
		if err != nil {
			http.Error(w, `{"error":"erro ao guardar ausência"}`, http.StatusInternalServerError)
			return
		}
		actor, _ := auth.UserFromContext(r.Context())
		action := "schedule_exception_updated"
		if create {
			action = "schedule_exception_created"
		}
		if _, err := tx.Exec(r.Context(), `INSERT INTO audit_logs (tenant_id, actor_user_id, action, resource_type, resource_id) VALUES ($1, $2, $3, 'schedule_exception', $4)`, tenantID, actor.ID, action, exceptionID.String()); err != nil {
			http.Error(w, `{"error":"erro ao registar ausência"}`, http.StatusInternalServerError)
			return
		}
		if err := h.staff.ScheduleChanged(r.Context(), tx, tenantID, professionalID, &actor.ID, "exception"); err != nil {
			http.Error(w, `{"error":"erro ao guardar ausência"}`, http.StatusInternalServerError)
			return
		}
		if err := tx.Commit(r.Context()); err != nil {
			http.Error(w, `{"error":"erro ao guardar ausência"}`, http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if create {
			w.WriteHeader(http.StatusCreated)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": exceptionID})
	}
}

func (h *Handler) DeleteScheduleExceptionHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tenantID, professionalID, ok := scheduleProfessionalID(w, r)
		if !ok {
			return
		}
		id, err := uuid.Parse(chi.URLParam(r, "exceptionId"))
		if err != nil {
			http.Error(w, `{"error":"ausência inválida"}`, http.StatusBadRequest)
			return
		}
		tx, err := h.pool.Begin(r.Context())
		if err != nil {
			http.Error(w, `{"error":"erro ao remover ausência"}`, http.StatusInternalServerError)
			return
		}
		defer func() { _ = tx.Rollback(r.Context()) }()
		var deleted uuid.UUID
		err = tx.QueryRow(r.Context(), `DELETE FROM schedule_exceptions WHERE tenant_id = $1 AND professional_id = $2 AND id = $3 AND is_closed = true RETURNING id`, tenantID, professionalID, id).Scan(&deleted)
		if errors.Is(err, pgx.ErrNoRows) {
			http.Error(w, `{"error":"ausência não encontrada"}`, http.StatusNotFound)
			return
		}
		if err != nil {
			http.Error(w, `{"error":"erro ao remover ausência"}`, http.StatusInternalServerError)
			return
		}
		actor, _ := auth.UserFromContext(r.Context())
		if _, err := tx.Exec(r.Context(), `INSERT INTO audit_logs (tenant_id, actor_user_id, action, resource_type, resource_id) VALUES ($1, $2, 'schedule_exception_deleted', 'schedule_exception', $3)`, tenantID, actor.ID, id.String()); err != nil {
			http.Error(w, `{"error":"erro ao registar alteração"}`, http.StatusInternalServerError)
			return
		}
		if err := h.staff.ScheduleChanged(r.Context(), tx, tenantID, professionalID, &actor.ID, "exception"); err != nil {
			http.Error(w, `{"error":"erro ao remover ausência"}`, http.StatusInternalServerError)
			return
		}
		if err := tx.Commit(r.Context()); err != nil {
			http.Error(w, `{"error":"erro ao remover ausência"}`, http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
