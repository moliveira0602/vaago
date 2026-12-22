package business

import (
	"encoding/json"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/vaggo/backend/internal/auth"
	"github.com/vaggo/backend/internal/onboarding"
)

func (h *Handler) onboardingScope(w http.ResponseWriter, r *http.Request) (accessScope, bool) {
	scope, ok := resolveAuthorizedTenant(r)
	if !ok || !canManageAccess(scope.role) {
		writeBrandingJSON(w, http.StatusForbidden, map[string]string{"error": "sem permissão"})
		return accessScope{}, false
	}
	return scope, true
}

// GetOnboardingHandler devolve o progresso do onboarding (dono/gerente).
func (h *Handler) GetOnboardingHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scope, ok := h.onboardingScope(w, r)
		if !ok {
			return
		}
		st, _, err := onboarding.Load(r.Context(), h.pool, scope.tenantID, h.publicPages, h.checker)
		if err != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao carregar o progresso"})
			return
		}
		writeBrandingJSON(w, http.StatusOK, st)
	}
}

// PublishHandler publica a página de marcações. A validação é toda no servidor.
func (h *Handler) PublishHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scope, ok := h.onboardingScope(w, r)
		if !ok {
			return
		}
		st, _, err := onboarding.Load(r.Context(), h.pool, scope.tenantID, h.publicPages, h.checker)
		if err != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao publicar"})
			return
		}
		if st.TenantStatus == "active" {
			writeBrandingJSON(w, http.StatusOK, st)
			return
		}
		if st.TenantStatus != "onboarding" {
			writeBrandingJSON(w, http.StatusConflict, map[string]string{"error": "esta barbearia não pode ser publicada"})
			return
		}
		if !st.CoreDone {
			writeBrandingJSON(w, http.StatusConflict, map[string]string{"error": "conclui primeiro o estabelecimento, os serviços, os profissionais e os horários", "code": "setup_incomplete"})
			return
		}
		if !st.SiteReady {
			writeBrandingJSON(w, http.StatusConflict, map[string]string{"error": "o teu endereço de marcações ainda está a ser preparado pela equipa Vaago", "code": "site_not_ready"})
			return
		}
		actor, _ := auth.UserFromContext(r.Context())
		tx, err := h.pool.Begin(r.Context())
		if err != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao publicar"})
			return
		}
		defer func() { _ = tx.Rollback(r.Context()) }()
		if _, err := tx.Exec(r.Context(), `UPDATE tenants SET status = 'active', updated_at = now() WHERE id = $1 AND status = 'onboarding'`, scope.tenantID); err != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao publicar"})
			return
		}
		if _, err := tx.Exec(r.Context(), `INSERT INTO tenant_onboarding (tenant_id, published_at) VALUES ($1, now())
			ON CONFLICT (tenant_id) DO UPDATE SET published_at = now()`, scope.tenantID); err != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao publicar"})
			return
		}
		if _, err := tx.Exec(r.Context(),
			`INSERT INTO audit_logs (tenant_id, actor_user_id, action, resource_type, resource_id, metadata)
			 VALUES ($1, $2, 'tenant.published', 'tenant', $3, '{}'::jsonb)`, scope.tenantID, actor.ID, scope.tenantID.String()); err != nil || tx.Commit(r.Context()) != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao publicar"})
			return
		}
		st, _, err = onboarding.Load(r.Context(), h.pool, scope.tenantID, h.publicPages, h.checker)
		if err != nil {
			writeBrandingJSON(w, http.StatusOK, map[string]string{"status": "active"})
			return
		}
		writeBrandingJSON(w, http.StatusOK, st)
	}
}

// markOnboardingHandler regista um marco simples (partilha ou esconder o cartão).
func (h *Handler) markOnboardingHandler(column string) http.HandlerFunc {
	query := `INSERT INTO tenant_onboarding (tenant_id, ` + column + `) VALUES ($1, now())
		ON CONFLICT (tenant_id) DO UPDATE SET ` + column + ` = COALESCE(tenant_onboarding.` + column + `, now())`
	return func(w http.ResponseWriter, r *http.Request) {
		scope, ok := h.onboardingScope(w, r)
		if !ok {
			return
		}
		if _, err := h.pool.Exec(r.Context(), query, scope.tenantID); err != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao guardar"})
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *Handler) MarkSharedHandler() http.HandlerFunc { return h.markOnboardingHandler("shared_at") }
func (h *Handler) DismissOnboardingHandler() http.HandlerFunc {
	return h.markOnboardingHandler("dismissed_at")
}

// UpdateEstablishmentHandler guarda a morada e o telefone da barbearia (passo 2 do onboarding).
func (h *Handler) UpdateEstablishmentHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scope, ok := h.onboardingScope(w, r)
		if !ok {
			return
		}
		var req onboarding.Establishment
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
			writeBrandingJSON(w, http.StatusBadRequest, map[string]string{"error": "pedido inválido"})
			return
		}
		req.Address, req.City, req.PostalCode = strings.TrimSpace(req.Address), strings.TrimSpace(req.City), strings.TrimSpace(req.PostalCode)
		bad := func(msg string) { writeBrandingJSON(w, http.StatusBadRequest, map[string]string{"error": msg}) }
		if n := utf8.RuneCountInString(req.Address); n < 3 || n > 160 {
			bad("indica a morada (rua e número)")
			return
		}
		if n := utf8.RuneCountInString(req.City); n < 2 || n > 80 {
			bad("indica a localidade")
			return
		}
		if err := onboarding.ValidatePostal(req.PostalCode); err != nil {
			bad(err.Error())
			return
		}
		phone, err := onboarding.NormalizePhone(req.Phone)
		if err != nil {
			bad(err.Error())
			return
		}
		actor, _ := auth.UserFromContext(r.Context())
		tx, err := h.pool.Begin(r.Context())
		if err != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao guardar"})
			return
		}
		defer func() { _ = tx.Rollback(r.Context()) }()
		tag, err := tx.Exec(r.Context(), `UPDATE locations SET address_line1 = $2, city = $3, postal_code = NULLIF($4, '')
			WHERE tenant_id = $1 AND is_primary`, scope.tenantID, req.Address, req.City, req.PostalCode)
		if err == nil && tag.RowsAffected() == 0 {
			_, err = tx.Exec(r.Context(), `INSERT INTO locations (tenant_id, name, address_line1, city, postal_code)
				SELECT id, name, $2, $3, NULLIF($4, '') FROM tenants WHERE id = $1`, scope.tenantID, req.Address, req.City, req.PostalCode)
		}
		if err == nil {
			_, err = tx.Exec(r.Context(), `UPDATE tenants SET phone_e164 = $2, updated_at = now() WHERE id = $1`, scope.tenantID, phone)
		}
		if err == nil {
			_, err = tx.Exec(r.Context(),
				`INSERT INTO audit_logs (tenant_id, actor_user_id, action, resource_type, resource_id, metadata)
				 VALUES ($1, $2, 'tenant.establishment_updated', 'tenant', $3, '{}'::jsonb)`, scope.tenantID, actor.ID, scope.tenantID.String())
		}
		if err != nil || tx.Commit(r.Context()) != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao guardar"})
			return
		}
		writeBrandingJSON(w, http.StatusOK, onboarding.Establishment{Phone: phone, Address: req.Address, City: req.City, PostalCode: req.PostalCode})
	}
}
