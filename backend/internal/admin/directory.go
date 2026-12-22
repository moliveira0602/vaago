package admin

// directory.go: vistas de toda a plataforma para o Superadmin — utilizadores, clientes, marcações,
// entregas de avisos e erros da fila — mais as estatísticas da visão geral. São listas paginadas e
// com pesquisa no servidor. As alterações (desativar acesso, terminar sessões, eliminar uma
// barbearia) ficam em audit_logs; a leitura de dados pessoais é só do superadmin (RequireSuperadmin).

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vaggo/backend/internal/auth"
	"github.com/vaggo/backend/internal/removetenant"
)

const pageSize = 50

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// likePattern devolve o padrão ILIKE (com `\` como escape) para a pesquisa, ou "" sem filtro.
func likePattern(q string) string {
	q = strings.TrimSpace(q)
	if r := []rune(q); len(r) > 80 {
		q = string(r[:80])
	}
	if q == "" {
		return ""
	}
	return "%" + likeEscaper.Replace(q) + "%"
}

func pageOf(r *http.Request) (page, offset int) {
	page = 1
	if v, err := strconv.Atoi(r.URL.Query().Get("page")); err == nil && v > 1 && v <= 10000 {
		page = v
	}
	return page, (page - 1) * pageSize
}

// slugFilter aceita só um slug válido; qualquer outra coisa não filtra por barbearia nenhuma (devolve vazio).
func slugFilter(r *http.Request) string {
	s := strings.TrimSpace(r.URL.Query().Get("tenant"))
	if slugPattern.MatchString(s) {
		return s
	}
	return ""
}

func oneOf(value string, allowed ...string) string {
	for _, a := range allowed {
		if value == a {
			return value
		}
	}
	return ""
}

func dayParam(r *http.Request, name string, plusDays int) *time.Time {
	t, err := time.Parse("2006-01-02", r.URL.Query().Get(name))
	if err != nil {
		return nil
	}
	t = t.AddDate(0, 0, plusDays)
	return &t
}

func listFail(w http.ResponseWriter, what string) {
	writeError(w, http.StatusInternalServerError, "erro ao carregar "+what)
}

// ---------------------------------------------------------------- utilizadores

type userMembership struct {
	Slug   string `json:"slug"`
	Name   string `json:"name"`
	Role   string `json:"role"`
	Active bool   `json:"active"`
}

type userRow struct {
	ID             uuid.UUID        `json:"id"`
	Email          string           `json:"email"`
	FullName       string           `json:"fullName"`
	IsSuperadmin   bool             `json:"isSuperadmin"`
	IsActive       bool             `json:"isActive"`
	LastLoginAt    *time.Time       `json:"lastLoginAt"`
	CreatedAt      time.Time        `json:"createdAt"`
	ActiveSessions int              `json:"activeSessions"`
	Memberships    []userMembership `json:"memberships"`
}

func (h *Handler) ListUsersHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := likePattern(r.URL.Query().Get("q"))
		state := oneOf(r.URL.Query().Get("state"), "active", "inactive", "superadmin")
		page, offset := pageOf(r)
		const where = `
			WHERE ($1::text = '' OR u.email ILIKE $1 ESCAPE '\' OR u.full_name ILIKE $1 ESCAPE '\')
			  AND ($2::text = '' OR ($2 = 'active' AND u.is_active) OR ($2 = 'inactive' AND NOT u.is_active) OR ($2 = 'superadmin' AND u.is_superadmin))`
		var total int
		if err := h.pool.QueryRow(r.Context(), `SELECT count(*) FROM users u`+where, q, state).Scan(&total); err != nil {
			listFail(w, "utilizadores")
			return
		}
		rows, err := h.pool.Query(r.Context(), `
			SELECT u.id, u.email, u.full_name, u.is_superadmin, u.is_active, u.last_login_at, u.created_at,
			  (SELECT count(*) FROM sessions s WHERE s.user_id = u.id AND s.revoked_at IS NULL AND s.expires_at > now()),
			  COALESCE((SELECT json_agg(json_build_object('slug', t.slug, 'name', t.name, 'role', m.role::text, 'active', m.is_active) ORDER BY t.name)
			            FROM tenant_memberships m JOIN tenants t ON t.id = m.tenant_id WHERE m.user_id = u.id), '[]'::json)
			FROM users u`+where+`
			ORDER BY u.created_at DESC LIMIT $3 OFFSET $4`, q, state, pageSize, offset)
		if err != nil {
			listFail(w, "utilizadores")
			return
		}
		defer rows.Close()
		list := []userRow{}
		for rows.Next() {
			var u userRow
			var memberships []byte
			if err := rows.Scan(&u.ID, &u.Email, &u.FullName, &u.IsSuperadmin, &u.IsActive, &u.LastLoginAt, &u.CreatedAt, &u.ActiveSessions, &memberships); err != nil {
				listFail(w, "utilizadores")
				return
			}
			if json.Unmarshal(memberships, &u.Memberships) != nil {
				u.Memberships = []userMembership{}
			}
			list = append(list, u)
		}
		if rows.Err() != nil {
			listFail(w, "utilizadores")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"users": list, "total": total, "page": page, "pageSize": pageSize})
	}
}

// userTarget valida o utilizador alvo de uma ação: existe, não é o próprio e não é outro superadmin.
func (h *Handler) userTarget(w http.ResponseWriter, r *http.Request, tx pgx.Tx) (actor *auth.User, target uuid.UUID, email string, ok bool) {
	actor, found := auth.UserFromContext(r.Context())
	if !found {
		writeError(w, http.StatusUnauthorized, "não autenticado")
		return actor, uuid.Nil, "", false
	}
	target, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "identificador inválido")
		return actor, uuid.Nil, "", false
	}
	var isSuper bool
	if err := tx.QueryRow(r.Context(), `SELECT email, is_superadmin FROM users WHERE id = $1 FOR UPDATE`, target).Scan(&email, &isSuper); err != nil {
		writeError(w, http.StatusNotFound, "utilizador não encontrado")
		return actor, uuid.Nil, "", false
	}
	if target == actor.ID || isSuper {
		writeError(w, http.StatusConflict, "não é possível alterar o teu acesso nem o de outro superadmin")
		return actor, uuid.Nil, "", false
	}
	return actor, target, email, true
}

// SetUserActiveHandler ativa ou desativa um acesso. Desativar termina logo todas as sessões.
func (h *Handler) SetUserActiveHandler() http.HandlerFunc {
	type request struct {
		IsActive *bool `json:"isActive"`
	}
	return func(w http.ResponseWriter, r *http.Request) {
		var req request
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 512)).Decode(&req) != nil || req.IsActive == nil {
			writeError(w, http.StatusBadRequest, "pedido inválido")
			return
		}
		tx, err := h.pool.Begin(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, "erro ao atualizar acesso")
			return
		}
		defer func() { _ = tx.Rollback(r.Context()) }()
		actor, target, email, ok := h.userTarget(w, r, tx)
		if !ok {
			return
		}
		if _, err := tx.Exec(r.Context(), `UPDATE users SET is_active = $2, updated_at = now() WHERE id = $1`, target, *req.IsActive); err != nil {
			writeError(w, http.StatusInternalServerError, "erro ao atualizar acesso")
			return
		}
		action := "admin.user_activated"
		if !*req.IsActive {
			action = "admin.user_deactivated"
			if _, err := tx.Exec(r.Context(), `UPDATE sessions SET revoked_at = now() WHERE user_id = $1 AND revoked_at IS NULL`, target); err != nil {
				writeError(w, http.StatusInternalServerError, "erro ao atualizar acesso")
				return
			}
		}
		if err := audit(r.Context(), tx, actor.ID, nil, action, "user", target.String(), map[string]any{"email": email}); err != nil {
			writeError(w, http.StatusInternalServerError, "erro ao atualizar acesso")
			return
		}
		if err := tx.Commit(r.Context()); err != nil {
			writeError(w, http.StatusInternalServerError, "erro ao atualizar acesso")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"isActive": *req.IsActive})
	}
}

// RevokeUserSessionsHandler termina todas as sessões abertas de um acesso (o utilizador tem de entrar de novo).
func (h *Handler) RevokeUserSessionsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tx, err := h.pool.Begin(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, "erro ao terminar sessões")
			return
		}
		defer func() { _ = tx.Rollback(r.Context()) }()
		actor, target, email, ok := h.userTarget(w, r, tx)
		if !ok {
			return
		}
		tag, err := tx.Exec(r.Context(), `UPDATE sessions SET revoked_at = now() WHERE user_id = $1 AND revoked_at IS NULL`, target)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "erro ao terminar sessões")
			return
		}
		if err := audit(r.Context(), tx, actor.ID, nil, "admin.user_sessions_revoked", "user", target.String(), map[string]any{"email": email, "sessions": tag.RowsAffected()}); err != nil {
			writeError(w, http.StatusInternalServerError, "erro ao terminar sessões")
			return
		}
		if err := tx.Commit(r.Context()); err != nil {
			writeError(w, http.StatusInternalServerError, "erro ao terminar sessões")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"revoked": tag.RowsAffected()})
	}
}

// ---------------------------------------------------------------- clientes

type customerRow struct {
	ID             uuid.UUID  `json:"id"`
	Name           string     `json:"name"`
	Phone          string     `json:"phone"`
	Email          *string    `json:"email"`
	MarketingOptIn bool       `json:"marketingOptIn"`
	Erased         bool       `json:"erased"`
	CreatedAt      time.Time  `json:"createdAt"`
	TenantSlug     string     `json:"tenantSlug"`
	TenantName     string     `json:"tenantName"`
	Bookings       int        `json:"bookings"`
	LastBookingAt  *time.Time `json:"lastBookingAt"`
}

// ListCustomersHandler lista os clientes inscritos em todas as barbearias. Um cliente já eliminado
// (RGPD) aparece sem nome, telefone nem e-mail.
func (h *Handler) ListCustomersHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := likePattern(r.URL.Query().Get("q"))
		slug := slugFilter(r)
		if r.URL.Query().Get("tenant") != "" && slug == "" {
			writeJSON(w, http.StatusOK, map[string]any{"customers": []customerRow{}, "total": 0, "page": 1, "pageSize": pageSize})
			return
		}
		page, offset := pageOf(r)
		const where = `
			FROM customers c JOIN tenants t ON t.id = c.tenant_id
			WHERE ($1::text = '' OR (c.erased_at IS NULL AND (c.full_name ILIKE $1 ESCAPE '\' OR c.phone_e164 ILIKE $1 ESCAPE '\' OR c.email ILIKE $1 ESCAPE '\')))
			  AND ($2::text = '' OR t.slug = $2)`
		var total int
		if err := h.pool.QueryRow(r.Context(), `SELECT count(*) `+where, q, slug).Scan(&total); err != nil {
			listFail(w, "clientes")
			return
		}
		rows, err := h.pool.Query(r.Context(), `
			SELECT c.id, CASE WHEN c.erased_at IS NULL THEN c.full_name ELSE 'Cliente removido' END,
			  CASE WHEN c.erased_at IS NULL THEN c.phone_e164 ELSE '' END,
			  CASE WHEN c.erased_at IS NULL THEN c.email END,
			  c.marketing_opt_in AND c.erased_at IS NULL, c.erased_at IS NOT NULL, c.created_at, t.slug, t.name,
			  (SELECT count(*) FROM bookings b WHERE b.tenant_id = c.tenant_id AND b.customer_id = c.id),
			  (SELECT max(b.starts_at) FROM bookings b WHERE b.tenant_id = c.tenant_id AND b.customer_id = c.id)
			`+where+` ORDER BY c.created_at DESC LIMIT $3 OFFSET $4`, q, slug, pageSize, offset)
		if err != nil {
			listFail(w, "clientes")
			return
		}
		defer rows.Close()
		list := []customerRow{}
		for rows.Next() {
			var c customerRow
			if err := rows.Scan(&c.ID, &c.Name, &c.Phone, &c.Email, &c.MarketingOptIn, &c.Erased, &c.CreatedAt, &c.TenantSlug, &c.TenantName, &c.Bookings, &c.LastBookingAt); err != nil {
				listFail(w, "clientes")
				return
			}
			list = append(list, c)
		}
		if rows.Err() != nil {
			listFail(w, "clientes")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"customers": list, "total": total, "page": page, "pageSize": pageSize})
	}
}

// ---------------------------------------------------------------- marcações

type bookingRow struct {
	ID            uuid.UUID `json:"id"`
	Reference     string    `json:"referenceCode"`
	Status        string    `json:"status"`
	StartsAt      time.Time `json:"startsAt"`
	PriceCents    int       `json:"priceCents"`
	Source        string    `json:"source"`
	CreatedAt     time.Time `json:"createdAt"`
	TenantSlug    string    `json:"tenantSlug"`
	TenantName    string    `json:"tenantName"`
	Timezone      string    `json:"timezone"`
	CustomerName  string    `json:"customerName"`
	CustomerPhone string    `json:"customerPhone"`
	Professional  string    `json:"professional"`
	Services      string    `json:"services"`
}

func (h *Handler) ListBookingsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		qs := r.URL.Query()
		q := likePattern(qs.Get("q"))
		slug := slugFilter(r)
		if qs.Get("tenant") != "" && slug == "" {
			writeJSON(w, http.StatusOK, map[string]any{"bookings": []bookingRow{}, "total": 0, "page": 1, "pageSize": pageSize})
			return
		}
		status := oneOf(qs.Get("status"), "pending", "confirmed", "checked_in", "in_progress", "completed", "cancelled", "no_show")
		from, to := dayParam(r, "from", 0), dayParam(r, "to", 1)
		page, offset := pageOf(r)
		const where = `
			FROM bookings b
			JOIN tenants t ON t.id = b.tenant_id
			JOIN customers c ON c.tenant_id = b.tenant_id AND c.id = b.customer_id
			JOIN professionals p ON p.tenant_id = b.tenant_id AND p.id = b.professional_id
			WHERE ($1::text = '' OR b.reference_code ILIKE $1 ESCAPE '\' OR (c.erased_at IS NULL AND (c.full_name ILIKE $1 ESCAPE '\' OR c.phone_e164 ILIKE $1 ESCAPE '\')))
			  AND ($2::text = '' OR t.slug = $2)
			  AND ($3::text = '' OR b.status::text = $3)
			  AND ($4::timestamptz IS NULL OR b.starts_at >= $4)
			  AND ($5::timestamptz IS NULL OR b.starts_at < $5)`
		var total int
		if err := h.pool.QueryRow(r.Context(), `SELECT count(*) `+where, q, slug, status, from, to).Scan(&total); err != nil {
			listFail(w, "marcações")
			return
		}
		rows, err := h.pool.Query(r.Context(), `
			SELECT b.id, b.reference_code, b.status::text, b.starts_at, b.total_price_cents, b.source, b.created_at,
			  t.slug, t.name, t.timezone,
			  CASE WHEN c.erased_at IS NULL THEN c.full_name ELSE 'Cliente removido' END,
			  CASE WHEN c.erased_at IS NULL THEN c.phone_e164 ELSE '' END,
			  p.name,
			  COALESCE((SELECT string_agg(bs.service_name_snapshot, ' + ' ORDER BY bs.service_name_snapshot) FROM booking_services bs WHERE bs.tenant_id = b.tenant_id AND bs.booking_id = b.id), '')
			`+where+` ORDER BY b.starts_at DESC LIMIT $6 OFFSET $7`, q, slug, status, from, to, pageSize, offset)
		if err != nil {
			listFail(w, "marcações")
			return
		}
		defer rows.Close()
		list := []bookingRow{}
		for rows.Next() {
			var b bookingRow
			if err := rows.Scan(&b.ID, &b.Reference, &b.Status, &b.StartsAt, &b.PriceCents, &b.Source, &b.CreatedAt, &b.TenantSlug, &b.TenantName, &b.Timezone, &b.CustomerName, &b.CustomerPhone, &b.Professional, &b.Services); err != nil {
				listFail(w, "marcações")
				return
			}
			list = append(list, b)
		}
		if rows.Err() != nil {
			listFail(w, "marcações")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"bookings": list, "total": total, "page": page, "pageSize": pageSize})
	}
}

// ---------------------------------------------------------------- entregas e erros

type deliveryRow struct {
	ID         uuid.UUID  `json:"id"`
	Event      string     `json:"event"`
	Channel    string     `json:"channel"`
	Status     string     `json:"status"`
	Attempts   int        `json:"attempts"`
	SkipReason *string    `json:"skipReason"`
	LastError  *string    `json:"lastError"`
	CreatedAt  time.Time  `json:"createdAt"`
	SentAt     *time.Time `json:"sentAt"`
	Recipient  string     `json:"recipient"`
	TenantSlug string     `json:"tenantSlug"`
}

type failedJobRow struct {
	ID          int64      `json:"id"`
	Kind        string     `json:"kind"`
	State       string     `json:"state"`
	Attempt     int        `json:"attempt"`
	MaxAttempts int        `json:"maxAttempts"`
	CreatedAt   time.Time  `json:"createdAt"`
	FinalizedAt *time.Time `json:"finalizedAt"`
	LastError   *string    `json:"lastError"`
}

// DeliveriesHandler mostra os avisos enviados à equipa (e-mail e push) e os trabalhos da fila que
// falharam, para o Superadmin ver o que não chegou e porquê.
func (h *Handler) DeliveriesHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		qs := r.URL.Query()
		status := oneOf(qs.Get("status"), "pending", "sent", "failed", "skipped")
		channel := oneOf(qs.Get("channel"), "email", "push")
		page, offset := pageOf(r)
		ctx := r.Context()
		var total int
		if err := h.pool.QueryRow(ctx, `SELECT count(*) FROM staff_notifications n WHERE ($1::text = '' OR n.status = $1) AND ($2::text = '' OR n.channel = $2)`, status, channel).Scan(&total); err != nil {
			listFail(w, "entregas")
			return
		}
		rows, err := h.pool.Query(ctx, `
			SELECT n.id, n.event_type, n.channel, n.status, n.attempts, n.skip_reason, n.last_error, n.created_at, n.sent_at, u.email, t.slug
			FROM staff_notifications n JOIN users u ON u.id = n.user_id JOIN tenants t ON t.id = n.tenant_id
			WHERE ($1::text = '' OR n.status = $1) AND ($2::text = '' OR n.channel = $2)
			ORDER BY n.created_at DESC LIMIT $3 OFFSET $4`, status, channel, pageSize, offset)
		if err != nil {
			listFail(w, "entregas")
			return
		}
		defer rows.Close()
		list := []deliveryRow{}
		for rows.Next() {
			var d deliveryRow
			if err := rows.Scan(&d.ID, &d.Event, &d.Channel, &d.Status, &d.Attempts, &d.SkipReason, &d.LastError, &d.CreatedAt, &d.SentAt, &d.Recipient, &d.TenantSlug); err != nil {
				listFail(w, "entregas")
				return
			}
			list = append(list, d)
		}
		if rows.Err() != nil {
			listFail(w, "entregas")
			return
		}
		summary := map[string]int{}
		if srows, err := h.pool.Query(ctx, `SELECT status, count(*) FROM staff_notifications WHERE created_at > now() - interval '7 days' GROUP BY 1`); err == nil {
			for srows.Next() {
				var s string
				var n int
				if srows.Scan(&s, &n) == nil {
					summary[s] = n
				}
			}
			srows.Close()
		}
		// A fila River é opcional (como na visão geral): sem tabela, a lista fica vazia.
		jobs := []failedJobRow{}
		if jrows, err := h.pool.Query(ctx, `
			SELECT id, kind, state::text, attempt, max_attempts, created_at, finalized_at,
			  CASE WHEN array_length(errors, 1) > 0 THEN left(errors[array_length(errors, 1)]->>'error', 400) END
			FROM river_job WHERE state = 'retryable' OR (state = 'discarded' AND COALESCE(finalized_at, created_at) > now() - interval '7 days') ORDER BY id DESC LIMIT 30`); err == nil {
			for jrows.Next() {
				var j failedJobRow
				if jrows.Scan(&j.ID, &j.Kind, &j.State, &j.Attempt, &j.MaxAttempts, &j.CreatedAt, &j.FinalizedAt, &j.LastError) == nil {
					jobs = append(jobs, j)
				}
			}
			jrows.Close()
		}
		writeJSON(w, http.StatusOK, map[string]any{"deliveries": list, "total": total, "page": page, "pageSize": pageSize, "summary7d": summary, "failedJobs": jobs})
	}
}

// ---------------------------------------------------------------- visão geral (estatísticas extra)

type recentSignup struct {
	Slug       string    `json:"slug"`
	Name       string    `json:"name"`
	Status     string    `json:"status"`
	Plan       *string   `json:"plan"`
	OwnerEmail *string   `json:"ownerEmail"`
	CreatedAt  time.Time `json:"createdAt"`
}

type platformStats struct {
	Signups7d       int            `json:"signups7d"`
	Signups30d      int            `json:"signups30d"`
	Trialing        int            `json:"trialing"`
	TrialEndingSoon int            `json:"trialEndingSoon"`
	TrialExpired    int            `json:"trialExpired"`
	Customers       int            `json:"customers"`
	BookingsTotal   int            `json:"bookingsTotal"`
	Users           int            `json:"users"`
	InactiveTenants int            `json:"inactiveTenants"`
	MRRCents        int            `json:"mrrCents"`
	PayingTenants   int            `json:"payingTenants"`
	ByPlan          map[string]int `json:"byPlan"`
	Recent          []recentSignup `json:"recentSignups"`
}

func (h *Handler) loadPlatformStats(ctx context.Context) (*platformStats, error) {
	out := &platformStats{ByPlan: map[string]int{}, Recent: []recentSignup{}}
	if err := h.pool.QueryRow(ctx, `
		SELECT
		  (SELECT count(*) FROM tenants WHERE created_at > now() - interval '7 days'),
		  (SELECT count(*) FROM tenants WHERE created_at > now() - interval '30 days'),
		  (SELECT count(*) FROM tenant_subscriptions WHERE status = 'trialing' AND trial_ends_at > now()),
		  (SELECT count(*) FROM tenant_subscriptions WHERE status = 'trialing' AND trial_ends_at > now() AND trial_ends_at <= now() + interval '3 days'),
		  (SELECT count(*) FROM tenant_subscriptions WHERE status = 'trialing' AND trial_ends_at <= now()),
		  (SELECT count(*) FROM customers WHERE erased_at IS NULL),
		  (SELECT count(*) FROM bookings),
		  (SELECT count(*) FROM users),
		  (SELECT count(*) FROM tenants t WHERE t.status = 'active' AND NOT EXISTS (SELECT 1 FROM bookings b WHERE b.tenant_id = t.id AND b.created_at > now() - interval '14 days')),
		  COALESCE((SELECT sum(CASE WHEN s.promo_price_cents IS NOT NULL AND (s.promo_ends_at IS NULL OR s.promo_ends_at > now()) THEN s.promo_price_cents ELSE p.price_cents END
		                       + s.extra_professionals * p.extra_professional_cents)
		            FROM tenant_subscriptions s JOIN plans p ON p.key = s.plan_key WHERE s.status = 'active' AND s.plan_key <> 'legacy'), 0),
		  (SELECT count(*) FROM tenant_subscriptions WHERE status = 'active' AND plan_key <> 'legacy')`).
		Scan(&out.Signups7d, &out.Signups30d, &out.Trialing, &out.TrialEndingSoon, &out.TrialExpired, &out.Customers, &out.BookingsTotal,
			&out.Users, &out.InactiveTenants, &out.MRRCents, &out.PayingTenants); err != nil {
		return nil, err
	}
	rows, err := h.pool.Query(ctx, `SELECT plan_key, count(*) FROM tenant_subscriptions GROUP BY 1`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var k string
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			rows.Close()
			return nil, err
		}
		out.ByPlan[k] = n
	}
	rows.Close()
	rrows, err := h.pool.Query(ctx, `
		SELECT t.slug, t.name, t.status::text, s.plan_key, (SELECT u.email FROM tenant_memberships m JOIN users u ON u.id = m.user_id WHERE m.tenant_id = t.id AND m.role = 'owner' ORDER BY m.created_at LIMIT 1), t.created_at
		FROM tenants t LEFT JOIN tenant_subscriptions s ON s.tenant_id = t.id ORDER BY t.created_at DESC LIMIT 6`)
	if err != nil {
		return nil, err
	}
	defer rrows.Close()
	for rrows.Next() {
		var s recentSignup
		if err := rrows.Scan(&s.Slug, &s.Name, &s.Status, &s.Plan, &s.OwnerEmail, &s.CreatedAt); err != nil {
			return nil, err
		}
		out.Recent = append(out.Recent, s)
	}
	return out, rrows.Err()
}

// ---------------------------------------------------------------- eliminar uma barbearia

// DeleteTenantHandler elimina uma barbearia e tudo o que é só dela (marcações, clientes, fotografias,
// acessos que só lhe pertencem). Só se estiver suspensa e com o slug escrito no pedido. Não se desfaz.
func (h *Handler) DeleteTenantHandler() http.HandlerFunc {
	type request struct {
		ConfirmSlug string `json:"confirmSlug"`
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
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 512)).Decode(&req) != nil {
			writeError(w, http.StatusBadRequest, "pedido inválido")
			return
		}
		var slug, status string
		if err := h.pool.QueryRow(r.Context(), `SELECT slug, status::text FROM tenants WHERE id = $1`, tenantID).Scan(&slug, &status); err != nil {
			writeError(w, http.StatusNotFound, "estabelecimento não encontrado")
			return
		}
		if status != "suspended" {
			writeError(w, http.StatusConflict, "suspende primeiro o estabelecimento")
			return
		}
		if strings.TrimSpace(req.ConfirmSlug) != slug {
			writeError(w, http.StatusBadRequest, "escreve o endereço do estabelecimento para confirmar")
			return
		}
		plan, err := removetenant.Execute(r.Context(), h.pool, slug)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "erro ao eliminar estabelecimento")
			return
		}
		// O estabelecimento já não existe: o registo de auditoria fica sem barbearia associada.
		if tx, err := h.pool.Begin(r.Context()); err == nil {
			_ = audit(r.Context(), tx, actor.ID, nil, "admin.tenant_deleted", "tenant", tenantID.String(), map[string]any{"slug": slug, "counts": plan.Counts, "users": len(plan.Users)})
			_ = tx.Commit(r.Context())
		}
		writeJSON(w, http.StatusOK, map[string]any{"deleted": slug, "counts": plan.Counts, "users": len(plan.Users)})
	}
}
