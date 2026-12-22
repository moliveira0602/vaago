// Package admin implementa a API da consola Superadmin. Todas as rotas exigem
// sessão válida e is_superadmin (ver RequireSuperadmin) e as alterações ficam em audit_logs.
package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vaggo/backend/internal/auth"
	"github.com/vaggo/backend/internal/staffnotify"
)

type Handler struct {
	pool  *pgxpool.Pool
	staff *staffnotify.Enqueuer // aviso ao dono quando a subscrição muda
}

// WithStaffNotifier liga os avisos aos donos das barbearias.
func (h *Handler) WithStaffNotifier(e *staffnotify.Enqueuer) *Handler {
	h.staff = e
	return h
}

func NewHandler(pool *pgxpool.Pool) *Handler {
	return &Handler{pool: pool}
}

var flagKeyPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{1,63}$`)

var validTenantStatus = map[string]bool{"onboarding": true, "active": true, "suspended": true}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func audit(ctx context.Context, tx pgx.Tx, actor uuid.UUID, tenantID *uuid.UUID, action, resourceType, resourceID string, metadata map[string]any) error {
	meta, err := json.Marshal(metadata)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx,
		`INSERT INTO audit_logs (tenant_id, actor_user_id, action, resource_type, resource_id, metadata)
		 VALUES ($1, $2, $3, $4, $5, $6::jsonb)`,
		tenantID, actor, action, resourceType, resourceID, string(meta))
	return err
}

type overviewResponse struct {
	Tenants                 map[string]int `json:"tenants"`
	BookingsToday           int            `json:"bookingsToday"`
	Bookings30d             int            `json:"bookings30d"`
	ActiveUsers             int            `json:"activeUsers"`
	ActivePushSubscriptions int            `json:"activePushSubscriptions"`
	Queue                   map[string]int `json:"queue"`
	FailedJobs7d            int            `json:"failedJobs7d"`
	Stats                   *platformStats `json:"stats"`
}

func (h *Handler) OverviewHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		out := overviewResponse{
			Tenants: map[string]int{"onboarding": 0, "active": 0, "suspended": 0},
			Queue:   map[string]int{},
		}

		rows, err := h.pool.Query(ctx, `SELECT status::text, count(*) FROM tenants GROUP BY 1`)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "erro ao carregar estabelecimentos")
			return
		}
		for rows.Next() {
			var status string
			var n int
			if err := rows.Scan(&status, &n); err != nil {
				rows.Close()
				writeError(w, http.StatusInternalServerError, "erro ao carregar estabelecimentos")
				return
			}
			out.Tenants[status] = n
		}
		rows.Close()

		if err := h.pool.QueryRow(ctx, `
			SELECT
			  count(*) FILTER (WHERE starts_at >= date_trunc('day', now()) AND starts_at < date_trunc('day', now()) + interval '1 day' AND status NOT IN ('cancelled', 'no_show')),
			  count(*) FILTER (WHERE starts_at >= now() - interval '30 days' AND status NOT IN ('cancelled', 'no_show'))
			FROM bookings`).Scan(&out.BookingsToday, &out.Bookings30d); err != nil {
			writeError(w, http.StatusInternalServerError, "erro ao carregar reservas")
			return
		}
		if err := h.pool.QueryRow(ctx, `SELECT count(*) FROM users WHERE is_active = true`).Scan(&out.ActiveUsers); err != nil {
			writeError(w, http.StatusInternalServerError, "erro ao carregar utilizadores")
			return
		}
		if err := h.pool.QueryRow(ctx, `SELECT count(*) FROM push_subscriptions WHERE is_active = true AND revoked_at IS NULL`).Scan(&out.ActivePushSubscriptions); err != nil {
			writeError(w, http.StatusInternalServerError, "erro ao carregar subscrições push")
			return
		}

		// A fila River é opcional: se a tabela não existir, a secção fica vazia.
		if qrows, err := h.pool.Query(ctx, `SELECT state::text, count(*) FROM river_job GROUP BY 1`); err == nil {
			for qrows.Next() {
				var state string
				var n int
				if qrows.Scan(&state, &n) == nil {
					out.Queue[state] = n
				}
			}
			qrows.Close()
		}
		// Só conta o que ainda importa: o que está a repetir e o que foi descartado na última semana.
		_ = h.pool.QueryRow(ctx, `SELECT count(*) FROM river_job WHERE state = 'retryable' OR (state = 'discarded' AND COALESCE(finalized_at, created_at) > now() - interval '7 days')`).Scan(&out.FailedJobs7d)
		stats, err := h.loadPlatformStats(ctx)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "erro ao carregar estatísticas")
			return
		}
		out.Stats = stats
		writeJSON(w, http.StatusOK, out)
	}
}

type tenantRow struct {
	ID            uuid.UUID  `json:"id"`
	Slug          string     `json:"slug"`
	Name          string     `json:"name"`
	Status        string     `json:"status"`
	Timezone      string     `json:"timezone"`
	CreatedAt     time.Time  `json:"createdAt"`
	Professionals int        `json:"professionals"`
	Members       int        `json:"members"`
	Bookings30d   int        `json:"bookings30d"`
	OwnerEmail    *string    `json:"ownerEmail"`
	Plan          *string    `json:"plan"`
	SubStatus     *string    `json:"subscriptionStatus"`
	TrialEndsAt   *time.Time `json:"trialEndsAt"`
	Customers     int        `json:"customers"`
	BookingsTotal int        `json:"bookingsTotal"`
	LastBookingAt *time.Time `json:"lastBookingAt"`
}

// ListTenantsHandler lista os estabelecimentos com dono, plano, fim do período experimental e atividade.
// Filtros opcionais: q (nome, endereço ou e-mail do dono), status e plan.
func (h *Handler) ListTenantsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		qs := r.URL.Query()
		q := likePattern(qs.Get("q"))
		status := oneOf(qs.Get("status"), "onboarding", "active", "suspended")
		plan := ""
		if p := strings.TrimSpace(qs.Get("plan")); flagKeyPattern.MatchString(p) {
			plan = p
		}
		rows, err := h.pool.Query(r.Context(), `
			SELECT t.id, t.slug, t.name, t.status::text, t.timezone, t.created_at,
			  (SELECT count(*) FROM professionals p WHERE p.tenant_id = t.id AND p.is_active = true),
			  (SELECT count(*) FROM tenant_memberships m WHERE m.tenant_id = t.id AND m.is_active = true),
			  (SELECT count(*) FROM bookings b WHERE b.tenant_id = t.id AND b.starts_at >= now() - interval '30 days' AND b.status NOT IN ('cancelled', 'no_show')),
			  (SELECT u.email FROM tenant_memberships m JOIN users u ON u.id = m.user_id WHERE m.tenant_id = t.id AND m.role = 'owner' ORDER BY m.created_at LIMIT 1),
			  s.plan_key, s.status, s.trial_ends_at,
			  (SELECT count(*) FROM customers c WHERE c.tenant_id = t.id AND c.erased_at IS NULL),
			  (SELECT count(*) FROM bookings b WHERE b.tenant_id = t.id),
			  (SELECT max(b.created_at) FROM bookings b WHERE b.tenant_id = t.id)
			FROM tenants t LEFT JOIN tenant_subscriptions s ON s.tenant_id = t.id
			WHERE ($1::text = '' OR t.name ILIKE $1 ESCAPE '\' OR t.slug ILIKE $1 ESCAPE '\'
			       OR EXISTS (SELECT 1 FROM tenant_memberships m JOIN users u ON u.id = m.user_id WHERE m.tenant_id = t.id AND u.email ILIKE $1 ESCAPE '\'))
			  AND ($2::text = '' OR t.status::text = $2)
			  AND ($3::text = '' OR s.plan_key = $3)
			ORDER BY t.created_at DESC
			LIMIT 500`, q, status, plan)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "erro ao carregar estabelecimentos")
			return
		}
		defer rows.Close()
		list := []tenantRow{}
		for rows.Next() {
			var t tenantRow
			if err := rows.Scan(&t.ID, &t.Slug, &t.Name, &t.Status, &t.Timezone, &t.CreatedAt, &t.Professionals, &t.Members, &t.Bookings30d,
				&t.OwnerEmail, &t.Plan, &t.SubStatus, &t.TrialEndsAt, &t.Customers, &t.BookingsTotal, &t.LastBookingAt); err != nil {
				writeError(w, http.StatusInternalServerError, "erro ao carregar estabelecimentos")
				return
			}
			list = append(list, t)
		}
		if rows.Err() != nil {
			writeError(w, http.StatusInternalServerError, "erro ao carregar estabelecimentos")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"tenants": list})
	}
}

func (h *Handler) UpdateTenantStatusHandler() http.HandlerFunc {
	type request struct {
		Status string `json:"status"`
	}
	return func(w http.ResponseWriter, r *http.Request) {
		actor, ok := auth.UserFromContext(r.Context())
		if !ok {
			writeError(w, http.StatusUnauthorized, "não autenticado")
			return
		}
		tenantID, err := uuid.Parse(chi.URLParam(r, "id"))
		if err != nil {
			writeError(w, http.StatusBadRequest, "identificador inválido")
			return
		}
		var req request
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req); err != nil || !validTenantStatus[req.Status] {
			writeError(w, http.StatusBadRequest, "estado inválido")
			return
		}
		tx, err := h.pool.Begin(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, "erro ao atualizar estabelecimento")
			return
		}
		defer func() { _ = tx.Rollback(r.Context()) }()

		var previous string
		err = tx.QueryRow(r.Context(), `SELECT status::text FROM tenants WHERE id = $1 FOR UPDATE`, tenantID).Scan(&previous)
		if err != nil {
			writeError(w, http.StatusNotFound, "estabelecimento não encontrado")
			return
		}
		if previous == req.Status {
			writeJSON(w, http.StatusOK, map[string]string{"status": req.Status})
			return
		}
		if _, err := tx.Exec(r.Context(), `UPDATE tenants SET status = $2::tenant_status, updated_at = now() WHERE id = $1`, tenantID, req.Status); err != nil {
			writeError(w, http.StatusInternalServerError, "erro ao atualizar estabelecimento")
			return
		}
		if err := audit(r.Context(), tx, actor.ID, &tenantID, "tenant_status_changed", "tenant", tenantID.String(),
			map[string]any{"from": previous, "to": req.Status}); err != nil {
			writeError(w, http.StatusInternalServerError, "erro ao registar auditoria")
			return
		}
		if err := tx.Commit(r.Context()); err != nil {
			writeError(w, http.StatusInternalServerError, "erro ao atualizar estabelecimento")
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": req.Status})
	}
}

type flagRow struct {
	Key             string    `json:"key"`
	Description     string    `json:"description"`
	EnabledGlobally bool      `json:"enabledGlobally"`
	UpdatedAt       time.Time `json:"updatedAt"`
}

func (h *Handler) ListFlagsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rows, err := h.pool.Query(r.Context(), `SELECT key, description, enabled_globally, updated_at FROM feature_flags ORDER BY key`)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "erro ao carregar funcionalidades")
			return
		}
		defer rows.Close()
		list := []flagRow{}
		for rows.Next() {
			var f flagRow
			if err := rows.Scan(&f.Key, &f.Description, &f.EnabledGlobally, &f.UpdatedAt); err != nil {
				writeError(w, http.StatusInternalServerError, "erro ao carregar funcionalidades")
				return
			}
			list = append(list, f)
		}
		if rows.Err() != nil {
			writeError(w, http.StatusInternalServerError, "erro ao carregar funcionalidades")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"flags": list})
	}
}

func (h *Handler) CreateFlagHandler() http.HandlerFunc {
	type request struct {
		Key         string `json:"key"`
		Description string `json:"description"`
	}
	return func(w http.ResponseWriter, r *http.Request) {
		actor, ok := auth.UserFromContext(r.Context())
		if !ok {
			writeError(w, http.StatusUnauthorized, "não autenticado")
			return
		}
		var req request
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048)).Decode(&req); err != nil ||
			!flagKeyPattern.MatchString(req.Key) || len(req.Description) == 0 || len(req.Description) > 200 {
			writeError(w, http.StatusBadRequest, "chave (a-z, 0-9, _ . -) ou descrição inválida")
			return
		}
		tx, err := h.pool.Begin(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, "erro ao criar funcionalidade")
			return
		}
		defer func() { _ = tx.Rollback(r.Context()) }()
		tag, err := tx.Exec(r.Context(),
			`INSERT INTO feature_flags (key, description) VALUES ($1, $2) ON CONFLICT (key) DO NOTHING`, req.Key, req.Description)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "erro ao criar funcionalidade")
			return
		}
		if tag.RowsAffected() == 0 {
			writeError(w, http.StatusConflict, "já existe uma funcionalidade com esta chave")
			return
		}
		if err := audit(r.Context(), tx, actor.ID, nil, "feature_flag_created", "feature_flag", req.Key, map[string]any{"description": req.Description}); err != nil {
			writeError(w, http.StatusInternalServerError, "erro ao registar auditoria")
			return
		}
		if err := tx.Commit(r.Context()); err != nil {
			writeError(w, http.StatusInternalServerError, "erro ao criar funcionalidade")
			return
		}
		writeJSON(w, http.StatusCreated, map[string]string{"key": req.Key})
	}
}

func (h *Handler) SetFlagHandler() http.HandlerFunc {
	type request struct {
		Enabled bool `json:"enabled"`
	}
	return func(w http.ResponseWriter, r *http.Request) {
		actor, ok := auth.UserFromContext(r.Context())
		if !ok {
			writeError(w, http.StatusUnauthorized, "não autenticado")
			return
		}
		key := chi.URLParam(r, "key")
		if !flagKeyPattern.MatchString(key) {
			writeError(w, http.StatusBadRequest, "chave inválida")
			return
		}
		var req request
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "pedido inválido")
			return
		}
		tx, err := h.pool.Begin(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, "erro ao atualizar funcionalidade")
			return
		}
		defer func() { _ = tx.Rollback(r.Context()) }()
		tag, err := tx.Exec(r.Context(), `UPDATE feature_flags SET enabled_globally = $2, updated_at = now() WHERE key = $1`, key, req.Enabled)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "erro ao atualizar funcionalidade")
			return
		}
		if tag.RowsAffected() == 0 {
			writeError(w, http.StatusNotFound, "funcionalidade não encontrada")
			return
		}
		if err := audit(r.Context(), tx, actor.ID, nil, "feature_flag_toggled", "feature_flag", key, map[string]any{"enabled": req.Enabled}); err != nil {
			writeError(w, http.StatusInternalServerError, "erro ao registar auditoria")
			return
		}
		if err := tx.Commit(r.Context()); err != nil {
			writeError(w, http.StatusInternalServerError, "erro ao atualizar funcionalidade")
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"enabled": req.Enabled})
	}
}

type auditRow struct {
	ID           uuid.UUID `json:"id"`
	Action       string    `json:"action"`
	ResourceType string    `json:"resourceType"`
	ResourceID   *string   `json:"resourceId"`
	ActorEmail   *string   `json:"actorEmail"`
	TenantSlug   *string   `json:"tenantSlug"`
	CreatedAt    time.Time `json:"createdAt"`
}

func (h *Handler) AuditHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rows, err := h.pool.Query(r.Context(), `
			SELECT a.id, a.action, a.resource_type, a.resource_id, u.email, t.slug, a.created_at
			FROM audit_logs a
			LEFT JOIN users u ON u.id = a.actor_user_id
			LEFT JOIN tenants t ON t.id = a.tenant_id
			ORDER BY a.created_at DESC
			LIMIT 100`)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "erro ao carregar auditoria")
			return
		}
		defer rows.Close()
		list := []auditRow{}
		for rows.Next() {
			var a auditRow
			if err := rows.Scan(&a.ID, &a.Action, &a.ResourceType, &a.ResourceID, &a.ActorEmail, &a.TenantSlug, &a.CreatedAt); err != nil {
				writeError(w, http.StatusInternalServerError, "erro ao carregar auditoria")
				return
			}
			list = append(list, a)
		}
		if rows.Err() != nil {
			writeError(w, http.StatusInternalServerError, "erro ao carregar auditoria")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"events": list})
	}
}
