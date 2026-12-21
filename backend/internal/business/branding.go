package business

import (
	"encoding/json"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/vaggo/backend/internal/auth"
	"github.com/vaggo/backend/internal/tenants"
)

func writeBrandingJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (h *Handler) auditBranding(r *http.Request, tx pgx.Tx, scope accessScope, action string) error {
	actor, _ := auth.UserFromContext(r.Context())
	_, err := tx.Exec(r.Context(),
		`INSERT INTO audit_logs (tenant_id, actor_user_id, action, resource_type, resource_id, metadata)
		 VALUES ($1, $2, $3, 'tenant_logo', $4, '{}'::jsonb)`, scope.tenantID, actor.ID, action, scope.tenantID.String())
	return err
}

// GetBrandingHandler devolve o logo do estabelecimento da sessão (qualquer perfil).
func (h *Handler) GetBrandingHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scope, ok := resolveAuthorizedTenant(r)
		if !ok {
			writeBrandingJSON(w, http.StatusForbidden, map[string]string{"error": "sem acesso ao estabelecimento"})
			return
		}
		logo, err := tenants.LogoURL(r.Context(), h.pool, scope.tenantID)
		if err != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao carregar o logo"})
			return
		}
		writeBrandingJSON(w, http.StatusOK, map[string]any{"logoUrl": logo})
	}
}

// SetLogoHandler guarda o logo (só dono/gerente). Corpo: {"dataUrl":"data:image/webp;base64,..."}.
func (h *Handler) SetLogoHandler() http.HandlerFunc {
	type request struct {
		DataURL string `json:"dataUrl"`
	}
	return func(w http.ResponseWriter, r *http.Request) {
		scope, ok := resolveAuthorizedTenant(r)
		if !ok || !canManageAccess(scope.role) {
			writeBrandingJSON(w, http.StatusForbidden, map[string]string{"error": "sem permissão para alterar o logo"})
			return
		}
		var req request
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, tenants.MaxLogoBytes*2)).Decode(&req); err != nil {
			writeBrandingJSON(w, http.StatusBadRequest, map[string]string{"error": "pedido inválido ou imagem demasiado grande"})
			return
		}
		contentType, data, err := tenants.ParseLogoDataURL(req.DataURL)
		if err != nil {
			writeBrandingJSON(w, http.StatusBadRequest, map[string]string{"error": "use uma imagem PNG, JPEG ou WebP até 150 KB"})
			return
		}
		tx, err := h.pool.Begin(r.Context())
		if err != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao guardar o logo"})
			return
		}
		defer func() { _ = tx.Rollback(r.Context()) }()
		if err := tenants.SetLogo(r.Context(), tx, scope.tenantID, contentType, data); err != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao guardar o logo"})
			return
		}
		if err := h.auditBranding(r, tx, scope, "tenant.logo_set"); err != nil || tx.Commit(r.Context()) != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao guardar o logo"})
			return
		}
		writeBrandingJSON(w, http.StatusOK, map[string]any{"logoUrl": req.DataURL})
	}
}

// DeleteLogoHandler remove o logo (só dono/gerente).
func (h *Handler) DeleteLogoHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scope, ok := resolveAuthorizedTenant(r)
		if !ok || !canManageAccess(scope.role) {
			writeBrandingJSON(w, http.StatusForbidden, map[string]string{"error": "sem permissão para alterar o logo"})
			return
		}
		tx, err := h.pool.Begin(r.Context())
		if err != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao remover o logo"})
			return
		}
		defer func() { _ = tx.Rollback(r.Context()) }()
		if err := tenants.DeleteLogo(r.Context(), tx, scope.tenantID); err != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao remover o logo"})
			return
		}
		if err := h.auditBranding(r, tx, scope, "tenant.logo_removed"); err != nil || tx.Commit(r.Context()) != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao remover o logo"})
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
