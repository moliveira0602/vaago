package business

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vaggo/backend/internal/auth"
)

type scheduleWindow struct {
	Start string `json:"start"`
	End   string `json:"end"`
}

type scheduleDay struct {
	DayOfWeek int              `json:"dayOfWeek"`
	Windows   []scheduleWindow `json:"windows"`
	Breaks    []scheduleWindow `json:"breaks"`
}

type scheduleInput struct {
	Days []scheduleDay `json:"days"`
}

func clockMinutes(value string) (int, bool) {
	if len(value) != 5 || value[2] != ':' {
		return 0, false
	}
	for _, index := range []int{0, 1, 3, 4} {
		if value[index] < '0' || value[index] > '9' {
			return 0, false
		}
	}
	h, errH := strconv.Atoi(value[:2])
	m, errM := strconv.Atoi(value[3:])
	return h*60 + m, errH == nil && errM == nil && h >= 0 && h < 24 && m >= 0 && m < 60
}

func validWindow(w scheduleWindow) (int, int, bool) {
	start, okStart := clockMinutes(w.Start)
	end, okEnd := clockMinutes(w.End)
	return start, end, okStart && okEnd && start < end
}

func validSchedule(days []scheduleDay) bool {
	if len(days) != 7 {
		return false
	}
	seen := [7]bool{}
	for _, day := range days {
		if day.DayOfWeek < 0 || day.DayOfWeek > 6 || seen[day.DayOfWeek] || len(day.Windows) > 4 || len(day.Breaks) > 4 {
			return false
		}
		seen[day.DayOfWeek] = true
		for i, window := range day.Windows {
			start, end, ok := validWindow(window)
			if !ok {
				return false
			}
			for _, other := range day.Windows[i+1:] {
				otherStart, otherEnd, valid := validWindow(other)
				if !valid || start < otherEnd && otherStart < end {
					return false
				}
			}
		}
		for i, pause := range day.Breaks {
			start, end, ok := validWindow(pause)
			if !ok {
				return false
			}
			inside := false
			for _, window := range day.Windows {
				windowStart, windowEnd, _ := validWindow(window)
				if start >= windowStart && end <= windowEnd {
					inside = true
					break
				}
			}
			if !inside {
				return false
			}
			for _, other := range day.Breaks[i+1:] {
				otherStart, otherEnd, valid := validWindow(other)
				if !valid || start < otherEnd && otherStart < end {
					return false
				}
			}
		}
	}
	return true
}

func scheduleProfessionalID(w http.ResponseWriter, r *http.Request) (uuid.UUID, uuid.UUID, bool) {
	scope, ok := resolveAuthorizedTenant(r)
	if !ok || !canManageAccess(scope.role) {
		http.Error(w, `{"error":"acesso restrito à gestão"}`, http.StatusForbidden)
		return uuid.Nil, uuid.Nil, false
	}
	id, err := uuid.Parse(strings.TrimSpace(chi.URLParam(r, "id")))
	if err != nil {
		http.Error(w, `{"error":"profissional inválido"}`, http.StatusBadRequest)
		return uuid.Nil, uuid.Nil, false
	}
	return scope.tenantID, id, true
}

func (h *Handler) GetScheduleHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tenantID, professionalID, ok := scheduleProfessionalID(w, r)
		if !ok {
			return
		}
		var exists bool
		if err := h.pool.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM professionals WHERE tenant_id = $1 AND id = $2 AND is_active = true)`, tenantID, professionalID).Scan(&exists); err != nil {
			http.Error(w, `{"error":"erro ao carregar horário"}`, http.StatusInternalServerError)
			return
		}
		if !exists {
			http.Error(w, `{"error":"profissional não encontrado"}`, http.StatusNotFound)
			return
		}
		days := make([]scheduleDay, 7)
		for i := range days {
			days[i] = scheduleDay{DayOfWeek: i, Windows: []scheduleWindow{}, Breaks: []scheduleWindow{}}
		}
		for _, table := range []struct {
			name    string
			isBreak bool
		}{{"working_hours", false}, {"schedule_breaks", true}} {
			// Table names are fixed constants, never supplied by a request.
			rows, err := h.pool.Query(r.Context(), `SELECT day_of_week, to_char(start_time, 'HH24:MI'), to_char(end_time, 'HH24:MI') FROM `+table.name+` WHERE tenant_id = $1 AND professional_id = $2 ORDER BY day_of_week, start_time`, tenantID, professionalID)
			if err != nil {
				http.Error(w, `{"error":"erro ao carregar horário"}`, http.StatusInternalServerError)
				return
			}
			for rows.Next() {
				var day int
				var window scheduleWindow
				if err := rows.Scan(&day, &window.Start, &window.End); err != nil {
					rows.Close()
					http.Error(w, `{"error":"erro ao ler horário"}`, http.StatusInternalServerError)
					return
				}
				if table.isBreak {
					days[day].Breaks = append(days[day].Breaks, window)
				} else {
					days[day].Windows = append(days[day].Windows, window)
				}
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				http.Error(w, `{"error":"erro ao ler horário"}`, http.StatusInternalServerError)
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(scheduleInput{Days: days})
	}
}

func (h *Handler) SaveScheduleHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tenantID, professionalID, ok := scheduleProfessionalID(w, r)
		if !ok {
			return
		}
		var in scheduleInput
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&in) != nil || !validSchedule(in.Days) {
			http.Error(w, `{"error":"horário inválido: use intervalos sem sobreposição e pausas dentro do expediente"}`, http.StatusBadRequest)
			return
		}
		tx, err := h.pool.Begin(r.Context())
		if err != nil {
			http.Error(w, `{"error":"erro ao guardar horário"}`, http.StatusInternalServerError)
			return
		}
		defer func() { _ = tx.Rollback(r.Context()) }()
		if _, err := tx.Exec(r.Context(), `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, fmt.Sprintf("%s:%s:schedule", tenantID, professionalID)); err != nil {
			http.Error(w, `{"error":"erro ao guardar horário"}`, http.StatusInternalServerError)
			return
		}
		var id uuid.UUID
		err = tx.QueryRow(r.Context(), `SELECT id FROM professionals WHERE tenant_id = $1 AND id = $2 AND is_active = true FOR UPDATE`, tenantID, professionalID).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			http.Error(w, `{"error":"profissional não encontrado"}`, http.StatusNotFound)
			return
		}
		if err != nil {
			http.Error(w, `{"error":"erro ao guardar horário"}`, http.StatusInternalServerError)
			return
		}
		for _, table := range []string{"working_hours", "schedule_breaks"} {
			if _, err := tx.Exec(r.Context(), `DELETE FROM `+table+` WHERE tenant_id = $1 AND professional_id = $2`, tenantID, professionalID); err != nil {
				http.Error(w, `{"error":"erro ao guardar horário"}`, http.StatusInternalServerError)
				return
			}
		}
		for _, day := range in.Days {
			for _, window := range day.Windows {
				if _, err := tx.Exec(r.Context(), `INSERT INTO working_hours (tenant_id, professional_id, day_of_week, start_time, end_time) VALUES ($1, $2, $3, $4::time, $5::time)`, tenantID, professionalID, day.DayOfWeek, window.Start, window.End); err != nil {
					http.Error(w, `{"error":"erro ao guardar horário"}`, http.StatusInternalServerError)
					return
				}
			}
			for _, pause := range day.Breaks {
				if _, err := tx.Exec(r.Context(), `INSERT INTO schedule_breaks (tenant_id, professional_id, day_of_week, start_time, end_time) VALUES ($1, $2, $3, $4::time, $5::time)`, tenantID, professionalID, day.DayOfWeek, pause.Start, pause.End); err != nil {
					http.Error(w, `{"error":"erro ao guardar horário"}`, http.StatusInternalServerError)
					return
				}
			}
		}
		actor, _ := auth.UserFromContext(r.Context())
		if _, err := tx.Exec(r.Context(), `INSERT INTO audit_logs (tenant_id, actor_user_id, action, resource_type, resource_id) VALUES ($1, $2, 'schedule_updated', 'professional', $3)`, tenantID, actor.ID, professionalID.String()); err != nil {
			http.Error(w, `{"error":"erro ao registar alteração"}`, http.StatusInternalServerError)
			return
		}
		if err := h.staff.ScheduleChanged(r.Context(), tx, tenantID, professionalID, &actor.ID, "weekly"); err != nil {
			http.Error(w, `{"error":"erro ao guardar horário"}`, http.StatusInternalServerError)
			return
		}
		if err := tx.Commit(r.Context()); err != nil {
			http.Error(w, `{"error":"erro ao guardar horário"}`, http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
