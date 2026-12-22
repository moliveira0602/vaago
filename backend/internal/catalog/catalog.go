package catalog

import (
	"encoding/json"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vaggo/backend/internal/tenants"
)

type ServiceDTO struct {
	ID                 uuid.UUID   `json:"id"`
	CategoryID         *uuid.UUID  `json:"categoryId,omitempty"`
	Name               string      `json:"name"`
	Description        *string     `json:"description,omitempty"`
	DurationMinutes    int         `json:"durationMinutes"`
	BufferAfterMinutes int         `json:"bufferAfterMinutes"`
	PriceCents         int         `json:"priceCents"`
	ImageURL           *string     `json:"imageUrl,omitempty"`
	ProfessionalIDs    []uuid.UUID `json:"professionalIds"`
}

type ProfessionalDTO struct {
	ID         uuid.UUID   `json:"id"`
	Name       string      `json:"name"`
	Specialty  *string     `json:"specialty,omitempty"`
	AvatarURL  *string     `json:"avatarUrl,omitempty"`
	ServiceIDs []uuid.UUID `json:"serviceIds"`
}

type Handler struct {
	pool *pgxpool.Pool
}

func NewHandler(pool *pgxpool.Pool) *Handler {
	return &Handler{pool: pool}
}

func (h *Handler) ListPublicServices() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, ok := tenants.FromContext(r.Context())
		if !ok {
			http.Error(w, `{"error":"estabelecimento não resolvido"}`, http.StatusBadRequest)
			return
		}

		rows, err := h.pool.Query(r.Context(), `
			SELECT s.id, s.category_id, s.name, s.description, s.duration_minutes, s.buffer_after_minutes, s.price_cents,
			       COALESCE('/api/v1/public/images/service/' || s.id::text || '?v=' || si.etag, s.image_url),
			       COALESCE(array_agg(ps.professional_id) FILTER (WHERE ps.professional_id IS NOT NULL), '{}')
			FROM services s
			LEFT JOIN professional_services ps ON ps.tenant_id = s.tenant_id AND ps.service_id = s.id
			LEFT JOIN tenant_images si ON si.tenant_id = s.tenant_id AND si.kind = 'service' AND si.ref_id = s.id
			WHERE s.tenant_id = $1 AND s.is_active = true
			GROUP BY s.id, si.etag
			ORDER BY s.sort_order ASC, s.name ASC
		`, t.ID)
		if err != nil {
			http.Error(w, `{"error":"erro ao carregar serviços"}`, http.StatusInternalServerError)
			return
		}
		defer rows.Close()

		items := []ServiceDTO{}
		for rows.Next() {
			var s ServiceDTO
			if err := rows.Scan(
				&s.ID, &s.CategoryID, &s.Name, &s.Description,
				&s.DurationMinutes, &s.BufferAfterMinutes, &s.PriceCents, &s.ImageURL, &s.ProfessionalIDs,
			); err != nil {
				http.Error(w, `{"error":"erro ao ler serviços"}`, http.StatusInternalServerError)
				return
			}
			items = append(items, s)
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"services": items})
	}
}

func (h *Handler) ListPublicProfessionals() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, ok := tenants.FromContext(r.Context())
		if !ok {
			http.Error(w, `{"error":"estabelecimento não resolvido"}`, http.StatusBadRequest)
			return
		}

		rows, err := h.pool.Query(r.Context(), `
			SELECT p.id, p.name, p.specialty, p.avatar_url,
			       COALESCE(array_agg(ps.service_id) FILTER (WHERE ps.service_id IS NOT NULL), '{}')
			FROM professionals p
			LEFT JOIN professional_services ps ON ps.tenant_id = p.tenant_id AND ps.professional_id = p.id
			WHERE p.tenant_id = $1 AND p.is_active = true
			GROUP BY p.id
			ORDER BY p.sort_order ASC, p.name ASC
		`, t.ID)
		if err != nil {
			http.Error(w, `{"error":"erro ao carregar profissionais"}`, http.StatusInternalServerError)
			return
		}
		defer rows.Close()

		items := []ProfessionalDTO{}
		for rows.Next() {
			var p ProfessionalDTO
			if err := rows.Scan(&p.ID, &p.Name, &p.Specialty, &p.AvatarURL, &p.ServiceIDs); err != nil {
				http.Error(w, `{"error":"erro ao ler profissionais"}`, http.StatusInternalServerError)
				return
			}
			items = append(items, p)
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"professionals": items})
	}
}
