package business

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/vaggo/backend/internal/auth"
	"github.com/vaggo/backend/internal/entitlements"
)

type settingsPayload struct {
	RequireBookingApproval bool `json:"requireBookingApproval"`
}

// GetSettingsHandler devolve as definições de marcação da barbearia (só dono/gerente).
func (h *Handler) GetSettingsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scope, ok := resolveAuthorizedTenant(r)
		if !ok || !canManageAccess(scope.role) {
			writeBrandingJSON(w, http.StatusForbidden, map[string]string{"error": "sem permissão para ver as definições"})
			return
		}
		var s settingsPayload
		err := h.pool.QueryRow(r.Context(),
			`SELECT require_booking_approval FROM tenant_settings WHERE tenant_id = $1`, scope.tenantID).Scan(&s.RequireBookingApproval)
		if err != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao carregar as definições"})
			return
		}
		writeBrandingJSON(w, http.StatusOK, s)
	}
}

// UpdateSettingsHandler guarda as definições de marcação (só dono/gerente).
// Só afeta marcações novas: as pendentes ficam à espera de serem aceites.
func (h *Handler) UpdateSettingsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scope, ok := resolveAuthorizedTenant(r)
		if !ok || !canManageAccess(scope.role) {
			writeBrandingJSON(w, http.StatusForbidden, map[string]string{"error": "sem permissão para alterar as definições"})
			return
		}
		var req settingsPayload
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req); err != nil {
			writeBrandingJSON(w, http.StatusBadRequest, map[string]string{"error": "pedido inválido"})
			return
		}
		tx, err := h.pool.Begin(r.Context())
		if err != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao guardar as definições"})
			return
		}
		defer func() { _ = tx.Rollback(r.Context()) }()
		actor, _ := auth.UserFromContext(r.Context())
		if _, err := tx.Exec(r.Context(),
			`UPDATE tenant_settings SET require_booking_approval = $2, updated_at = now() WHERE tenant_id = $1`,
			scope.tenantID, req.RequireBookingApproval); err != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao guardar as definições"})
			return
		}
		if _, err := tx.Exec(r.Context(),
			`INSERT INTO audit_logs (tenant_id, actor_user_id, action, resource_type, resource_id, metadata)
			 VALUES ($1, $2, 'tenant.settings_updated', 'tenant_settings', $3, jsonb_build_object('requireBookingApproval', $4::boolean))`,
			scope.tenantID, actor.ID, scope.tenantID.String(), req.RequireBookingApproval); err != nil || tx.Commit(r.Context()) != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao guardar as definições"})
			return
		}
		writeBrandingJSON(w, http.StatusOK, req)
	}
}

// GetSubscriptionHandler devolve o plano da barbearia e a utilização dos limites (qualquer perfil de gestão).
func (h *Handler) GetSubscriptionHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scope, ok := resolveAuthorizedTenant(r)
		if !ok || !canManageAccess(scope.role) {
			writeBrandingJSON(w, http.StatusForbidden, map[string]string{"error": "sem permissão para ver a subscrição"})
			return
		}
		e, err := entitlements.Load(r.Context(), h.pool, scope.tenantID, time.Now())
		if err != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao carregar a subscrição"})
			return
		}
		var active int
		_ = h.pool.QueryRow(r.Context(), `SELECT count(*) FROM professionals WHERE tenant_id = $1 AND is_active = true`, scope.tenantID).Scan(&active)
		writeBrandingJSON(w, http.StatusOK, map[string]any{"entitlements": e, "usage": map[string]int{"activeProfessionals": active}})
	}
}
