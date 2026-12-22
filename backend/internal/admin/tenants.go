package admin

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/vaggo/backend/internal/auth"
	"github.com/vaggo/backend/internal/entitlements"
	"github.com/vaggo/backend/internal/security"
	"github.com/vaggo/backend/internal/tenants"
)

var (
	slugPattern   = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,62}[a-z0-9])?$`)
	domainPattern = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]*[a-z0-9])?\.)+[a-z]{2,}$|^[a-z0-9-]+\.localhost$`)
	emailPattern  = regexp.MustCompile(`^[^@\s]+@[^@\s]+$`)
)

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// CreateTenantHandler cria uma barbearia nova com o respetivo dono (painel de gestão próprio).
func (h *Handler) CreateTenantHandler() http.HandlerFunc {
	type request struct {
		Name          string   `json:"name"`
		Slug          string   `json:"slug"`
		Phone         string   `json:"phone"`
		Address       string   `json:"address"`
		City          string   `json:"city"`
		Domains       []string `json:"domains"`
		OwnerName     string   `json:"ownerName"`
		OwnerEmail    string   `json:"ownerEmail"`
		OwnerPassword string   `json:"ownerPassword"`
		PlanKey       string   `json:"planKey"`     // por defeito: solo
		CampaignKey   string   `json:"campaignKey"` // opcional (ex.: founders)
	}
	return func(w http.ResponseWriter, r *http.Request) {
		actor, ok := auth.UserFromContext(r.Context())
		if !ok {
			writeError(w, http.StatusUnauthorized, "não autenticado")
			return
		}
		var req request
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024)).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "pedido inválido")
			return
		}
		req.Name = strings.TrimSpace(req.Name)
		req.Slug = strings.ToLower(strings.TrimSpace(req.Slug))
		req.OwnerEmail = strings.ToLower(strings.TrimSpace(req.OwnerEmail))
		req.OwnerName = strings.TrimSpace(req.OwnerName)
		switch {
		case req.Name == "" || len(req.Name) > 120:
			writeError(w, http.StatusBadRequest, "indique o nome da barbearia")
			return
		case !slugPattern.MatchString(req.Slug):
			writeError(w, http.StatusBadRequest, "identificador inválido (use a-z, 0-9 e hífens)")
			return
		case !emailPattern.MatchString(req.OwnerEmail):
			writeError(w, http.StatusBadRequest, "indique um e-mail válido para o dono")
			return
		case len(req.OwnerPassword) < 12:
			writeError(w, http.StatusBadRequest, "a palavra-passe do dono deve ter pelo menos 12 caracteres")
			return
		}
		if req.OwnerName == "" {
			req.OwnerName = "Proprietário"
		}
		domains := []string{}
		for _, d := range req.Domains {
			d = strings.ToLower(strings.TrimSpace(d))
			if d == "" {
				continue
			}
			if !domainPattern.MatchString(d) {
				writeError(w, http.StatusBadRequest, "domínio inválido: "+d)
				return
			}
			domains = append(domains, d)
		}
		hash, err := security.HashPassword(req.OwnerPassword)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "erro ao criar a barbearia")
			return
		}
		address, city := strings.TrimSpace(req.Address), strings.TrimSpace(req.City)
		if address == "" {
			address = "Morada por definir"
		}
		if city == "" {
			city = "Lisboa"
		}

		ctx := r.Context()
		tx, err := h.pool.Begin(ctx)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "erro ao criar a barbearia")
			return
		}
		defer func() { _ = tx.Rollback(ctx) }()

		fail := func(err error) {
			if isUniqueViolation(err) {
				writeError(w, http.StatusConflict, "já existe uma barbearia, domínio ou e-mail com estes dados")
				return
			}
			writeError(w, http.StatusInternalServerError, "erro ao criar a barbearia")
		}
		var tenantID, ownerID uuid.UUID
		if err := tx.QueryRow(ctx, `INSERT INTO tenants (slug, name, status, phone_e164) VALUES ($1, $2, 'active', NULLIF($3, '')) RETURNING id`,
			req.Slug, req.Name, strings.TrimSpace(req.Phone)).Scan(&tenantID); err != nil {
			fail(err)
			return
		}
		steps := []struct {
			sql  string
			args []any
		}{
			{`INSERT INTO tenant_settings (tenant_id) VALUES ($1)`, []any{tenantID}},
			{`INSERT INTO tenant_branding (tenant_id, primary_color, primary_dark_color, primary_light_color, background_color, surface_color)
			  VALUES ($1, '#142C24', '#0D1F19', '#E6EEE3', '#F7F7F2', '#FFFFFF')`, []any{tenantID}},
			{`INSERT INTO locations (tenant_id, name, address_line1, city) VALUES ($1, $2, $3, $4)`, []any{tenantID, req.Name, address, city}},
		}
		for _, s := range steps {
			if _, err := tx.Exec(ctx, s.sql, s.args...); err != nil {
				fail(err)
				return
			}
		}
		planKey := strings.TrimSpace(req.PlanKey)
		if planKey == "" {
			planKey = "solo"
		}
		trialDays := 30
		if c := strings.TrimSpace(req.CampaignKey); c != "" {
			if camp, err := entitlements.LoadCampaign(ctx, tx, c, time.Now()); err == nil {
				trialDays = camp.TrialDays
			}
		}
		if err := entitlements.Assign(ctx, tx, entitlements.AssignInput{
			TenantID: tenantID, PlanKey: planKey, Status: "trialing", TrialDays: trialDays, CampaignKey: strings.TrimSpace(req.CampaignKey),
		}, time.Now()); err != nil {
			if errors.Is(err, entitlements.ErrUnknownPlan) || errors.Is(err, entitlements.ErrCampaignClosed) || errors.Is(err, entitlements.ErrNotEligible) {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
			fail(err)
			return
		}
		for i, d := range domains {
			if _, err := tx.Exec(ctx, `INSERT INTO tenant_domains (tenant_id, domain, is_primary, verified_at) VALUES ($1, $2, $3, now())`, tenantID, d, i == 0); err != nil {
				fail(err)
				return
			}
		}
		// Nunca reutiliza contas existentes: evita associar a esta barbearia alguém que já usa a plataforma.
		if err := tx.QueryRow(ctx, `INSERT INTO users (email, password_hash, full_name) VALUES ($1, $2, $3) RETURNING id`,
			req.OwnerEmail, hash, req.OwnerName).Scan(&ownerID); err != nil {
			fail(err)
			return
		}
		if _, err := tx.Exec(ctx, `INSERT INTO tenant_memberships (tenant_id, user_id, role) VALUES ($1, $2, 'owner'::user_role)`, tenantID, ownerID); err != nil {
			fail(err)
			return
		}
		if err := audit(ctx, tx, actor.ID, &tenantID, "tenant.created", "tenant", tenantID.String(),
			map[string]any{"slug": req.Slug, "ownerEmail": req.OwnerEmail, "domains": domains}); err != nil {
			fail(err)
			return
		}
		if err := tx.Commit(ctx); err != nil {
			fail(err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"id": tenantID, "slug": req.Slug, "name": req.Name})
	}
}

type detailService struct {
	ID              uuid.UUID `json:"id"`
	Name            string    `json:"name"`
	DurationMinutes int       `json:"durationMinutes"`
	PriceCents      int       `json:"priceCents"`
	IsActive        bool      `json:"isActive"`
}

type detailProfessional struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	Specialty *string   `json:"specialty,omitempty"`
	Email     *string   `json:"email,omitempty"`
	IsActive  bool      `json:"isActive"`
}

type detailMember struct {
	ID          uuid.UUID  `json:"id"`
	Email       string     `json:"email"`
	Name        string     `json:"name"`
	Role        string     `json:"role"`
	Active      bool       `json:"active"`
	LastLoginAt *time.Time `json:"lastLoginAt"`
}

type detailBooking struct {
	ReferenceCode    string    `json:"referenceCode"`
	StartsAt         time.Time `json:"startsAt"`
	Status           string    `json:"status"`
	CustomerName     string    `json:"customerName"`
	ProfessionalName string    `json:"professionalName"`
	TotalPriceCents  int       `json:"totalPriceCents"`
}

type detailCustomer struct {
	Name       string `json:"name"`
	Phone      string `json:"phone"`
	Bookings   int    `json:"bookings"`
	SpentCents int    `json:"spentCents"`
}

// TenantDetailHandler devolve tudo o que o painel da barbearia mostra, para o superadmin.
func (h *Handler) TenantDetailHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tenantID, err := uuid.Parse(chi.URLParam(r, "id"))
		if err != nil {
			writeError(w, http.StatusBadRequest, "identificador inválido")
			return
		}
		ctx := r.Context()
		var out struct {
			ID            uuid.UUID            `json:"id"`
			Slug          string               `json:"slug"`
			Name          string               `json:"name"`
			Status        string               `json:"status"`
			Phone         *string              `json:"phone,omitempty"`
			Address       *string              `json:"address,omitempty"`
			City          *string              `json:"city,omitempty"`
			CreatedAt     time.Time            `json:"createdAt"`
			Domains       []string             `json:"domains"`
			LogoURL       string               `json:"logoUrl"`
			Owners        []string             `json:"owners"`
			Services      []detailService      `json:"services"`
			Professionals []detailProfessional `json:"professionals"`
			Bookings      []detailBooking      `json:"recentBookings"`
			Customers     []detailCustomer     `json:"customers"`
			Members       []detailMember       `json:"members"`
			Totals        struct {
				Bookings30d  int `json:"bookings30d"`
				Customers    int `json:"customers"`
				Revenue30dCt int `json:"revenue30dCents"`
			} `json:"totals"`
		}
		err = h.pool.QueryRow(ctx, `
			SELECT t.id, t.slug, t.name, t.status::text, t.phone_e164, l.address_line1, l.city, t.created_at
			FROM tenants t LEFT JOIN locations l ON l.tenant_id = t.id AND l.is_primary = true
			WHERE t.id = $1`, tenantID).Scan(&out.ID, &out.Slug, &out.Name, &out.Status, &out.Phone, &out.Address, &out.City, &out.CreatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "estabelecimento não encontrado")
			return
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "erro ao carregar o estabelecimento")
			return
		}
		out.Domains, out.Owners = []string{}, []string{}
		out.Services, out.Professionals = []detailService{}, []detailProfessional{}
		out.Bookings, out.Customers = []detailBooking{}, []detailCustomer{}

		fail := func() { writeError(w, http.StatusInternalServerError, "erro ao carregar o estabelecimento") }
		collect := func(query string, scan func(pgx.Rows) error) bool {
			rows, err := h.pool.Query(ctx, query, tenantID)
			if err != nil {
				fail()
				return false
			}
			defer rows.Close()
			for rows.Next() {
				if err := scan(rows); err != nil {
					fail()
					return false
				}
			}
			if rows.Err() != nil {
				fail()
				return false
			}
			return true
		}
		if !collect(`SELECT domain FROM tenant_domains WHERE tenant_id = $1 ORDER BY is_primary DESC, domain`, func(r pgx.Rows) error {
			var d string
			err := r.Scan(&d)
			out.Domains = append(out.Domains, d)
			return err
		}) ||
			!collect(`SELECT u.email FROM tenant_memberships m JOIN users u ON u.id = m.user_id WHERE m.tenant_id = $1 AND m.role = 'owner' AND m.is_active = true ORDER BY u.email`, func(r pgx.Rows) error {
				var e string
				err := r.Scan(&e)
				out.Owners = append(out.Owners, e)
				return err
			}) ||
			!collect(`SELECT id, name, duration_minutes, price_cents, is_active FROM services WHERE tenant_id = $1 ORDER BY sort_order, name`, func(r pgx.Rows) error {
				var s detailService
				err := r.Scan(&s.ID, &s.Name, &s.DurationMinutes, &s.PriceCents, &s.IsActive)
				out.Services = append(out.Services, s)
				return err
			}) ||
			!collect(`SELECT p.id, p.name, p.specialty, u.email, p.is_active FROM professionals p LEFT JOIN users u ON u.id = p.user_id WHERE p.tenant_id = $1 ORDER BY p.sort_order, p.name`, func(r pgx.Rows) error {
				var p detailProfessional
				err := r.Scan(&p.ID, &p.Name, &p.Specialty, &p.Email, &p.IsActive)
				out.Professionals = append(out.Professionals, p)
				return err
			}) ||
			!collect(`SELECT b.reference_code, b.starts_at, b.status::text, c.full_name, p.name, b.total_price_cents
				FROM bookings b JOIN customers c ON c.id = b.customer_id JOIN professionals p ON p.id = b.professional_id
				WHERE b.tenant_id = $1 ORDER BY b.starts_at DESC LIMIT 20`, func(r pgx.Rows) error {
				var b detailBooking
				err := r.Scan(&b.ReferenceCode, &b.StartsAt, &b.Status, &b.CustomerName, &b.ProfessionalName, &b.TotalPriceCents)
				out.Bookings = append(out.Bookings, b)
				return err
			}) ||
			!collect(`SELECT u.id, u.email, u.full_name, m.role::text, m.is_active AND u.is_active, u.last_login_at
				FROM tenant_memberships m JOIN users u ON u.id = m.user_id WHERE m.tenant_id = $1 ORDER BY m.created_at`, func(r pgx.Rows) error {
				var m detailMember
				err := r.Scan(&m.ID, &m.Email, &m.Name, &m.Role, &m.Active, &m.LastLoginAt)
				out.Members = append(out.Members, m)
				return err
			}) ||
			!collect(`SELECT c.full_name, c.phone_e164, count(b.id) FILTER (WHERE b.status = 'completed'),
				COALESCE(sum(b.total_price_cents) FILTER (WHERE b.status = 'completed'), 0)
				FROM customers c LEFT JOIN bookings b ON b.customer_id = c.id
				WHERE c.tenant_id = $1 AND c.erased_at IS NULL GROUP BY c.id ORDER BY max(b.starts_at) DESC NULLS LAST, c.full_name LIMIT 100`, func(r pgx.Rows) error {
				var c detailCustomer
				err := r.Scan(&c.Name, &c.Phone, &c.Bookings, &c.SpentCents)
				out.Customers = append(out.Customers, c)
				return err
			}) {
			return
		}
		if err := h.pool.QueryRow(ctx, `
			SELECT
			  (SELECT count(*) FROM bookings WHERE tenant_id = $1 AND starts_at >= now() - interval '30 days' AND status NOT IN ('cancelled','no_show')),
			  (SELECT count(*) FROM customers WHERE tenant_id = $1),
			  (SELECT COALESCE(sum(total_price_cents), 0) FROM bookings WHERE tenant_id = $1 AND status = 'completed' AND starts_at >= now() - interval '30 days')`,
			tenantID).Scan(&out.Totals.Bookings30d, &out.Totals.Customers, &out.Totals.Revenue30dCt); err != nil {
			fail()
			return
		}
		if out.LogoURL, err = tenants.LogoURL(ctx, h.pool, tenantID); err != nil {
			fail()
			return
		}
		writeJSON(w, http.StatusOK, out)
	}
}

// SetTenantLogoHandler define o logo de qualquer barbearia. Corpo: {"dataUrl":"data:image/..."}.
func (h *Handler) SetTenantLogoHandler() http.HandlerFunc {
	type request struct {
		DataURL string `json:"dataUrl"`
	}
	return func(w http.ResponseWriter, r *http.Request) {
		h.changeLogo(w, r, func(req *http.Request, tx pgx.Tx, tenantID uuid.UUID) (string, error) {
			var body request
			if err := json.NewDecoder(http.MaxBytesReader(w, req.Body, tenants.MaxLogoBytes*2)).Decode(&body); err != nil {
				return "", errBadLogo
			}
			ct, data, err := tenants.ParseLogoDataURL(body.DataURL)
			if err != nil {
				return "", errBadLogo
			}
			return "tenant.logo_set", tenants.SetLogo(req.Context(), tx, tenantID, ct, data)
		})
	}
}

func (h *Handler) DeleteTenantLogoHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		h.changeLogo(w, r, func(req *http.Request, tx pgx.Tx, tenantID uuid.UUID) (string, error) {
			return "tenant.logo_removed", tenants.DeleteLogo(req.Context(), tx, tenantID)
		})
	}
}

var errBadLogo = errors.New("logo inválido")

func (h *Handler) changeLogo(w http.ResponseWriter, r *http.Request, apply func(*http.Request, pgx.Tx, uuid.UUID) (string, error)) {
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
	ctx := r.Context()
	tx, err := h.pool.Begin(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "erro ao guardar o logo")
		return
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tenants WHERE id = $1)`, tenantID).Scan(&exists); err != nil || !exists {
		writeError(w, http.StatusNotFound, "estabelecimento não encontrado")
		return
	}
	action, err := apply(r, tx, tenantID)
	if errors.Is(err, errBadLogo) {
		writeError(w, http.StatusBadRequest, "use uma imagem PNG, JPEG ou WebP até 150 KB")
		return
	}
	if err != nil || audit(ctx, tx, actor.ID, &tenantID, action, "tenant_logo", tenantID.String(), map[string]any{}) != nil || tx.Commit(ctx) != nil {
		writeError(w, http.StatusInternalServerError, "erro ao guardar o logo")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
