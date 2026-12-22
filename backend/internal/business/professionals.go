package business

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vaggo/backend/internal/auth"
	"github.com/vaggo/backend/internal/entitlements"
)

type professionalInput struct {
	Name      string `json:"name"`
	Specialty string `json:"specialty"`
	IsActive  *bool  `json:"isActive"`
}

func (in *professionalInput) valid() bool {
	in.Name = strings.TrimSpace(in.Name)
	in.Specialty = strings.TrimSpace(in.Specialty)
	return in.IsActive != nil && len([]rune(in.Name)) > 0 && len([]rune(in.Name)) <= 120 && len([]rune(in.Specialty)) <= 160
}

// writeLimitError traduz erros de limite do plano numa resposta 402 clara; outros erros são 500.
func writeLimitError(w http.ResponseWriter, err error) {
	var limit entitlements.ProfessionalLimitError
	if errors.As(err, &limit) {
		http.Error(w, fmt.Sprintf(`{"error":"o seu plano permite até %d profissionais ativos","code":"plan_limit"}`, limit.Limit), http.StatusPaymentRequired)
		return
	}
	http.Error(w, `{"error":"erro ao validar o plano"}`, http.StatusInternalServerError)
}

func (h *Handler) CreateProfessionalHandler() http.HandlerFunc {
	return h.saveProfessional(true)
}

func (h *Handler) UpdateProfessionalHandler() http.HandlerFunc {
	return h.saveProfessional(false)
}

func (h *Handler) saveProfessional(create bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scope, ok := resolveAuthorizedTenant(r)
		if !ok || !canManageAccess(scope.role) {
			http.Error(w, `{"error":"acesso restrito à gestão"}`, http.StatusForbidden)
			return
		}
		var professionalID uuid.UUID
		if !create {
			var err error
			professionalID, err = uuid.Parse(chi.URLParam(r, "id"))
			if err != nil {
				http.Error(w, `{"error":"profissional inválido"}`, http.StatusBadRequest)
				return
			}
		}
		var in professionalInput
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&in) != nil || !in.valid() {
			http.Error(w, `{"error":"nome ou especialidade inválidos"}`, http.StatusBadRequest)
			return
		}
		var specialty *string
		if in.Specialty != "" {
			specialty = &in.Specialty
		}
		tx, err := h.pool.Begin(r.Context())
		if err != nil {
			http.Error(w, `{"error":"erro ao guardar profissional"}`, http.StatusInternalServerError)
			return
		}
		defer func() { _ = tx.Rollback(r.Context()) }()
		if create && *in.IsActive {
			if lerr := entitlements.CheckCanActivateProfessional(r.Context(), tx, scope.tenantID); lerr != nil {
				writeLimitError(w, lerr)
				return
			}
		}
		if create {
			err = tx.QueryRow(r.Context(), `
				INSERT INTO professionals (tenant_id, location_id, name, specialty, is_active)
				VALUES ($1, (SELECT id FROM locations WHERE tenant_id = $1 AND is_primary = true ORDER BY created_at LIMIT 1), $2, $3, $4)
				RETURNING id
			`, scope.tenantID, in.Name, specialty, *in.IsActive).Scan(&professionalID)
		} else {
			if _, err := tx.Exec(r.Context(), `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, fmt.Sprintf("%s:%s:schedule", scope.tenantID, professionalID)); err != nil {
				http.Error(w, `{"error":"erro ao guardar profissional"}`, http.StatusInternalServerError)
				return
			}
			var wasActive bool
			err = tx.QueryRow(r.Context(), `SELECT is_active FROM professionals WHERE tenant_id = $1 AND id = $2 FOR UPDATE`, scope.tenantID, professionalID).Scan(&wasActive)
			if errors.Is(err, pgx.ErrNoRows) {
				http.Error(w, `{"error":"profissional não encontrado"}`, http.StatusNotFound)
				return
			}
			if err == nil && !wasActive && *in.IsActive {
				if lerr := entitlements.CheckCanActivateProfessional(r.Context(), tx, scope.tenantID); lerr != nil {
					writeLimitError(w, lerr)
					return
				}
			}
			if err == nil && wasActive && !*in.IsActive {
				var hasFutureBookings bool
				err = tx.QueryRow(r.Context(), `
					SELECT EXISTS (SELECT 1 FROM bookings WHERE tenant_id = $1 AND professional_id = $2
					  AND status NOT IN ('cancelled', 'no_show', 'completed') AND starts_at > now())
				`, scope.tenantID, professionalID).Scan(&hasFutureBookings)
				if err == nil && hasFutureBookings {
					http.Error(w, `{"error":"existem marcações futuras; reagende-as antes de desativar este profissional"}`, http.StatusConflict)
					return
				}
			}
			if err == nil {
				_, err = tx.Exec(r.Context(), `UPDATE professionals SET name = $3, specialty = $4, is_active = $5 WHERE tenant_id = $1 AND id = $2`, scope.tenantID, professionalID, in.Name, specialty, *in.IsActive)
			}
		}
		if err != nil {
			http.Error(w, `{"error":"erro ao guardar profissional"}`, http.StatusInternalServerError)
			return
		}
		actor, _ := auth.UserFromContext(r.Context())
		action := "professional_updated"
		if create {
			action = "professional_created"
		}
		if _, err := tx.Exec(r.Context(), `INSERT INTO audit_logs (tenant_id, actor_user_id, action, resource_type, resource_id) VALUES ($1, $2, $3, 'professional', $4)`, scope.tenantID, actor.ID, action, professionalID.String()); err != nil {
			http.Error(w, `{"error":"erro ao registar alteração"}`, http.StatusInternalServerError)
			return
		}
		if err := tx.Commit(r.Context()); err != nil {
			http.Error(w, `{"error":"erro ao guardar profissional"}`, http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if create {
			w.WriteHeader(http.StatusCreated)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": professionalID})
	}
}
