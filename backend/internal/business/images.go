package business

import (
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/vaggo/backend/internal/auth"
	"github.com/vaggo/backend/internal/tenants"
)

func (h *Handler) auditImage(r *http.Request, tx pgx.Tx, scope accessScope, action, resource, resourceID string) error {
	actor, _ := auth.UserFromContext(r.Context())
	_, err := tx.Exec(r.Context(),
		`INSERT INTO audit_logs (tenant_id, actor_user_id, action, resource_type, resource_id, metadata)
		 VALUES ($1, $2, $3, $4, $5, '{}'::jsonb)`, scope.tenantID, actor.ID, action, resource, resourceID)
	return err
}

// imageTarget resolve o que a rota altera: a capa (ref = barbearia) ou um serviço da barbearia.
func (h *Handler) imageTarget(r *http.Request, scope accessScope, kind string) (uuid.UUID, bool) {
	if kind == tenants.ImageCover {
		return scope.tenantID, true
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return uuid.Nil, false
	}
	var exists bool
	if err := h.pool.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM services WHERE id = $1 AND tenant_id = $2)`, id, scope.tenantID).Scan(&exists); err != nil || !exists {
		return uuid.Nil, false
	}
	return id, true
}

// SetImageHandler guarda a capa ou a fotografia de um serviço (só dono/gerente).
// Corpo: {"dataUrl":"data:image/webp;base64,..."}. Resposta: {"url": "<caminho público versionado>"}.
func (h *Handler) SetImageHandler(kind string) http.HandlerFunc {
	maxBytes := tenants.MaxCoverBytes
	if kind == tenants.ImageService {
		maxBytes = tenants.MaxServiceBytes
	}
	return func(w http.ResponseWriter, r *http.Request) {
		scope, ok := resolveAuthorizedTenant(r)
		if !ok || !canManageAccess(scope.role) {
			writeBrandingJSON(w, http.StatusForbidden, map[string]string{"error": "sem permissão para alterar as fotografias"})
			return
		}
		ref, ok := h.imageTarget(r, scope, kind)
		if !ok {
			writeBrandingJSON(w, http.StatusNotFound, map[string]string{"error": "serviço não encontrado"})
			return
		}
		var req struct {
			DataURL string `json:"dataUrl"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, int64(maxBytes)*2)).Decode(&req); err != nil {
			writeBrandingJSON(w, http.StatusBadRequest, map[string]string{"error": "pedido inválido ou imagem demasiado grande"})
			return
		}
		contentType, data, err := tenants.ParseImageDataURL(req.DataURL, maxBytes)
		if err != nil {
			writeBrandingJSON(w, http.StatusBadRequest, map[string]string{"error": "use uma imagem PNG, JPEG ou WebP"})
			return
		}
		tx, err := h.pool.Begin(r.Context())
		if err != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao guardar a fotografia"})
			return
		}
		defer func() { _ = tx.Rollback(r.Context()) }()
		etag, err := tenants.SetImage(r.Context(), tx, scope.tenantID, kind, ref, contentType, data)
		if err != nil || h.auditImage(r, tx, scope, "tenant.image_set", "tenant_image_"+kind, ref.String()) != nil || tx.Commit(r.Context()) != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao guardar a fotografia"})
			return
		}
		url := tenants.CoverURL(etag)
		if kind == tenants.ImageService {
			url = tenants.ServiceImageURL(ref, etag)
		}
		writeBrandingJSON(w, http.StatusOK, map[string]any{"url": url})
	}
}

// DeleteImageHandler remove a capa ou a fotografia de um serviço (só dono/gerente).
func (h *Handler) DeleteImageHandler(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scope, ok := resolveAuthorizedTenant(r)
		if !ok || !canManageAccess(scope.role) {
			writeBrandingJSON(w, http.StatusForbidden, map[string]string{"error": "sem permissão para alterar as fotografias"})
			return
		}
		ref, ok := h.imageTarget(r, scope, kind)
		if !ok {
			writeBrandingJSON(w, http.StatusNotFound, map[string]string{"error": "serviço não encontrado"})
			return
		}
		tx, err := h.pool.Begin(r.Context())
		if err != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao remover a fotografia"})
			return
		}
		defer func() { _ = tx.Rollback(r.Context()) }()
		if err := tenants.DeleteImage(r.Context(), tx, scope.tenantID, kind, ref); err != nil ||
			h.auditImage(r, tx, scope, "tenant.image_removed", "tenant_image_"+kind, ref.String()) != nil || tx.Commit(r.Context()) != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao remover a fotografia"})
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// CoverHandler devolve o URL (versionado) da capa atual, para a app de gestão.
func (h *Handler) CoverHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scope, ok := resolveAuthorizedTenant(r)
		if !ok {
			writeBrandingJSON(w, http.StatusForbidden, map[string]string{"error": "sem acesso ao estabelecimento"})
			return
		}
		etag, err := tenants.CoverETag(r.Context(), h.pool, scope.tenantID)
		if err != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao carregar a capa"})
			return
		}
		url := ""
		if etag != "" {
			url = tenants.CoverURL(etag)
		}
		writeBrandingJSON(w, http.StatusOK, map[string]any{"coverUrl": url})
	}
}
