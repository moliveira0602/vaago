package business

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vaggo/backend/internal/auth"
)

type managedService struct {
	ID                  uuid.UUID   `json:"id"`
	Name                string      `json:"name"`
	Description         *string     `json:"description"`
	DurationMinutes     int         `json:"durationMinutes"`
	BufferBeforeMinutes int         `json:"bufferBeforeMinutes"`
	BufferAfterMinutes  int         `json:"bufferAfterMinutes"`
	PriceCents          int         `json:"priceCents"`
	IsActive            bool        `json:"isActive"`
	ProfessionalIDs     []uuid.UUID `json:"professionalIds"`
	ImageURL            *string     `json:"imageUrl"`
}

type serviceInput struct {
	Name                string      `json:"name"`
	Description         string      `json:"description"`
	DurationMinutes     int         `json:"durationMinutes"`
	BufferBeforeMinutes int         `json:"bufferBeforeMinutes"`
	BufferAfterMinutes  int         `json:"bufferAfterMinutes"`
	PriceCents          int         `json:"priceCents"`
	IsActive            *bool       `json:"isActive"`
	ProfessionalIDs     []uuid.UUID `json:"professionalIds"`
}

func (in *serviceInput) valid() bool {
	in.Name = strings.TrimSpace(in.Name)
	in.Description = strings.TrimSpace(in.Description)
	if in.IsActive == nil || len([]rune(in.Name)) == 0 || len([]rune(in.Name)) > 120 || len([]rune(in.Description)) > 1000 ||
		in.DurationMinutes < 5 || in.DurationMinutes > 480 || in.BufferBeforeMinutes < 0 || in.BufferBeforeMinutes > 120 ||
		in.BufferAfterMinutes < 0 || in.BufferAfterMinutes > 120 || in.PriceCents < 0 || in.PriceCents > 10000000 ||
		len(in.ProfessionalIDs) > 100 {
		return false
	}
	seen := make(map[uuid.UUID]bool, len(in.ProfessionalIDs))
	for _, id := range in.ProfessionalIDs {
		if id == uuid.Nil || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

func (h *Handler) ListServicesHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scope, ok := resolveAuthorizedTenant(r)
		if !ok || !canManageAccess(scope.role) {
			http.Error(w, `{"error":"acesso restrito à gestão"}`, http.StatusForbidden)
			return
		}
		rows, err := h.pool.Query(r.Context(), `
			SELECT s.id, s.name, s.description, s.duration_minutes, s.buffer_before_minutes,
			       s.buffer_after_minutes, s.price_cents, s.is_active,
			       COALESCE(array_agg(ps.professional_id) FILTER (WHERE ps.professional_id IS NOT NULL), '{}'),
			       '/api/v1/public/images/service/' || s.id::text || '?v=' || si.etag
			FROM services s
			LEFT JOIN professional_services ps ON ps.tenant_id = s.tenant_id AND ps.service_id = s.id
			LEFT JOIN tenant_images si ON si.tenant_id = s.tenant_id AND si.kind = 'service' AND si.ref_id = s.id
			WHERE s.tenant_id = $1
			GROUP BY s.id, si.etag
			ORDER BY s.sort_order, s.name
		`, scope.tenantID)
		if err != nil {
			http.Error(w, `{"error":"erro ao carregar serviços"}`, http.StatusInternalServerError)
			return
		}
		defer rows.Close()
		items := []managedService{}
		for rows.Next() {
			var item managedService
			if err := rows.Scan(&item.ID, &item.Name, &item.Description, &item.DurationMinutes,
				&item.BufferBeforeMinutes, &item.BufferAfterMinutes, &item.PriceCents,
				&item.IsActive, &item.ProfessionalIDs, &item.ImageURL); err != nil {
				http.Error(w, `{"error":"erro ao ler serviços"}`, http.StatusInternalServerError)
				return
			}
			items = append(items, item)
		}
		if rows.Err() != nil {
			http.Error(w, `{"error":"erro ao ler serviços"}`, http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"services": items})
	}
}

func (h *Handler) CreateServiceHandler() http.HandlerFunc {
	return h.saveService(true)
}

func (h *Handler) UpdateServiceHandler() http.HandlerFunc {
	return h.saveService(false)
}

func (h *Handler) saveService(create bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scope, ok := resolveAuthorizedTenant(r)
		if !ok || !canManageAccess(scope.role) {
			http.Error(w, `{"error":"acesso restrito à gestão"}`, http.StatusForbidden)
			return
		}
		var serviceID uuid.UUID
		if !create {
			var err error
			serviceID, err = uuid.Parse(chi.URLParam(r, "id"))
			if err != nil {
				http.Error(w, `{"error":"serviço inválido"}`, http.StatusBadRequest)
				return
			}
		}
		var in serviceInput
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&in) != nil || !in.valid() {
			http.Error(w, `{"error":"verifique nome, duração, preço, pausas e profissionais"}`, http.StatusBadRequest)
			return
		}
		tx, err := h.pool.Begin(r.Context())
		if err != nil {
			http.Error(w, `{"error":"erro ao guardar serviço"}`, http.StatusInternalServerError)
			return
		}
		defer func() { _ = tx.Rollback(r.Context()) }()
		var matching int
		if err := tx.QueryRow(r.Context(), `
			SELECT COUNT(*) FROM professionals WHERE tenant_id = $1 AND is_active = true AND id = ANY($2)
		`, scope.tenantID, in.ProfessionalIDs).Scan(&matching); err != nil {
			http.Error(w, `{"error":"erro ao validar profissionais"}`, http.StatusInternalServerError)
			return
		}
		if matching != len(in.ProfessionalIDs) {
			http.Error(w, `{"error":"um ou mais profissionais não pertencem a este estabelecimento ou estão inativos"}`, http.StatusBadRequest)
			return
		}
		var description *string
		if in.Description != "" {
			description = &in.Description
		}
		if create {
			err = tx.QueryRow(r.Context(), `
				INSERT INTO services (tenant_id, name, description, duration_minutes, buffer_before_minutes,
				                      buffer_after_minutes, price_cents, is_active)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id
			`, scope.tenantID, in.Name, description, in.DurationMinutes, in.BufferBeforeMinutes,
				in.BufferAfterMinutes, in.PriceCents, *in.IsActive).Scan(&serviceID)
		} else {
			err = tx.QueryRow(r.Context(), `
				UPDATE services
				SET name = $3, description = $4, duration_minutes = $5, buffer_before_minutes = $6,
				    buffer_after_minutes = $7, price_cents = $8, is_active = $9
				WHERE tenant_id = $1 AND id = $2 RETURNING id
			`, scope.tenantID, serviceID, in.Name, description, in.DurationMinutes, in.BufferBeforeMinutes,
				in.BufferAfterMinutes, in.PriceCents, *in.IsActive).Scan(&serviceID)
		}
		if errors.Is(err, pgx.ErrNoRows) {
			http.Error(w, `{"error":"serviço não encontrado"}`, http.StatusNotFound)
			return
		}
		if err != nil {
			http.Error(w, `{"error":"erro ao guardar serviço"}`, http.StatusInternalServerError)
			return
		}
		if _, err := tx.Exec(r.Context(), `DELETE FROM professional_services WHERE tenant_id = $1 AND service_id = $2`, scope.tenantID, serviceID); err != nil {
			http.Error(w, `{"error":"erro ao guardar profissionais"}`, http.StatusInternalServerError)
			return
		}
		if len(in.ProfessionalIDs) > 0 {
			if _, err := tx.Exec(r.Context(), `
				INSERT INTO professional_services (tenant_id, professional_id, service_id)
				SELECT $1, p.id, $2 FROM professionals p
				WHERE p.tenant_id = $1 AND p.is_active = true AND p.id = ANY($3)
			`, scope.tenantID, serviceID, in.ProfessionalIDs); err != nil {
				http.Error(w, `{"error":"erro ao guardar profissionais"}`, http.StatusInternalServerError)
				return
			}
		}
		actor, _ := auth.UserFromContext(r.Context())
		action := "service_updated"
		if create {
			action = "service_created"
		}
		if _, err := tx.Exec(r.Context(), `
			INSERT INTO audit_logs (tenant_id, actor_user_id, action, resource_type, resource_id)
			VALUES ($1, $2, $3, 'service', $4)
		`, scope.tenantID, actor.ID, action, serviceID.String()); err != nil {
			http.Error(w, `{"error":"erro ao registar alteração"}`, http.StatusInternalServerError)
			return
		}
		if err := tx.Commit(r.Context()); err != nil {
			http.Error(w, `{"error":"erro ao guardar serviço"}`, http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if create {
			w.WriteHeader(http.StatusCreated)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": serviceID})
	}
}
