package business

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/mail"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/vaggo/backend/internal/auth"
	"github.com/vaggo/backend/internal/security"
)

func canManageAccess(role string) bool {
	return role == "owner" || role == "manager"
}

func (h *Handler) ListProfessionalAccessHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scope, ok := resolveAuthorizedTenant(r)
		if !ok || !canManageAccess(scope.role) {
			http.Error(w, `{"error":"acesso restrito à gestão"}`, http.StatusForbidden)
			return
		}
		rows, err := h.pool.Query(r.Context(), `
			SELECT p.id, p.name, p.specialty, p.is_active, u.email
			FROM professionals p
			LEFT JOIN users u ON u.id = p.user_id
			WHERE p.tenant_id = $1
			ORDER BY p.sort_order, p.name
		`, scope.tenantID)
		if err != nil {
			http.Error(w, `{"error":"erro ao carregar barbeiros"}`, http.StatusInternalServerError)
			return
		}
		defer rows.Close()
		type accessRow struct {
			ID        uuid.UUID `json:"id"`
			Name      string    `json:"name"`
			Specialty *string   `json:"specialty,omitempty"`
			IsActive  bool      `json:"isActive"`
			Email     *string   `json:"email,omitempty"`
		}
		items := []accessRow{}
		for rows.Next() {
			var item accessRow
			if err := rows.Scan(&item.ID, &item.Name, &item.Specialty, &item.IsActive, &item.Email); err != nil {
				http.Error(w, `{"error":"erro ao ler barbeiros"}`, http.StatusInternalServerError)
				return
			}
			items = append(items, item)
		}
		if err := rows.Err(); err != nil {
			http.Error(w, `{"error":"erro ao ler barbeiros"}`, http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"professionals": items})
	}
}

func (h *Handler) CreateProfessionalAccessHandler() http.HandlerFunc {
	type createRequest struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	return func(w http.ResponseWriter, r *http.Request) {
		scope, ok := resolveAuthorizedTenant(r)
		if !ok || !canManageAccess(scope.role) {
			http.Error(w, `{"error":"acesso restrito à gestão"}`, http.StatusForbidden)
			return
		}
		professionalID, err := uuid.Parse(chi.URLParam(r, "id"))
		if err != nil {
			http.Error(w, `{"error":"barbeiro inválido"}`, http.StatusBadRequest)
			return
		}
		var req createRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
			http.Error(w, `{"error":"dados inválidos"}`, http.StatusBadRequest)
			return
		}
		email := strings.ToLower(strings.TrimSpace(req.Email))
		addr, err := mail.ParseAddress(email)
		if err != nil || addr.Address != email || len(req.Password) < 12 || len(req.Password) > 128 {
			http.Error(w, `{"error":"indique um email válido e uma palavra-passe de 12 a 128 caracteres"}`, http.StatusBadRequest)
			return
		}
		hash, err := security.HashPassword(req.Password)
		if err != nil {
			http.Error(w, `{"error":"erro ao criar acesso"}`, http.StatusInternalServerError)
			return
		}
		tx, err := h.pool.Begin(r.Context())
		if err != nil {
			http.Error(w, `{"error":"erro ao criar acesso"}`, http.StatusInternalServerError)
			return
		}
		defer func() { _ = tx.Rollback(r.Context()) }()
		var existingUserID *uuid.UUID
		var professionalName string
		err = tx.QueryRow(r.Context(), `
			SELECT user_id, name FROM professionals
			WHERE tenant_id = $1 AND id = $2 AND is_active = true
			FOR UPDATE
		`, scope.tenantID, professionalID).Scan(&existingUserID, &professionalName)
		if errors.Is(err, pgx.ErrNoRows) {
			http.Error(w, `{"error":"barbeiro não encontrado"}`, http.StatusNotFound)
			return
		}
		if err != nil {
			http.Error(w, `{"error":"erro ao criar acesso"}`, http.StatusInternalServerError)
			return
		}
		if existingUserID != nil {
			http.Error(w, `{"error":"este barbeiro já tem acesso"}`, http.StatusConflict)
			return
		}
		var userID uuid.UUID
		err = tx.QueryRow(r.Context(), `
			INSERT INTO users (email, password_hash, full_name)
			VALUES ($1, $2, $3) RETURNING id
		`, email, hash, professionalName).Scan(&userID)
		if err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" {
				http.Error(w, `{"error":"email já utilizado"}`, http.StatusConflict)
			} else {
				http.Error(w, `{"error":"erro ao criar acesso"}`, http.StatusInternalServerError)
			}
			return
		}
		if _, err := tx.Exec(r.Context(), `
			INSERT INTO tenant_memberships (tenant_id, user_id, role)
			VALUES ($1, $2, 'barber')
		`, scope.tenantID, userID); err != nil {
			http.Error(w, `{"error":"erro ao criar acesso"}`, http.StatusInternalServerError)
			return
		}
		if _, err := tx.Exec(r.Context(), `
			UPDATE professionals SET user_id = $3 WHERE tenant_id = $1 AND id = $2
		`, scope.tenantID, professionalID, userID); err != nil {
			http.Error(w, `{"error":"erro ao criar acesso"}`, http.StatusInternalServerError)
			return
		}
		actor, _ := auth.UserFromContext(r.Context())
		if _, err := tx.Exec(r.Context(), `
			INSERT INTO audit_logs (tenant_id, actor_user_id, action, resource_type, resource_id, metadata)
			VALUES ($1, $2, 'barber_access_created', 'professional', $3, jsonb_build_object('email', $4::text))
		`, scope.tenantID, actor.ID, professionalID.String(), email); err != nil {
			http.Error(w, `{"error":"erro ao criar acesso"}`, http.StatusInternalServerError)
			return
		}
		if err := tx.Commit(r.Context()); err != nil {
			http.Error(w, `{"error":"erro ao criar acesso"}`, http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"professionalId": professionalID, "email": email})
	}
}
