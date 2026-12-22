package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vaggo/backend/internal/auth"
	"github.com/vaggo/backend/internal/business"
	"github.com/vaggo/backend/internal/security"
)

const testPassword = "AdminTeste2026!!"

type adminEnv struct {
	t        *testing.T
	pool     *pgxpool.Pool
	router   http.Handler
	tenantID uuid.UUID
	adminID  uuid.UUID
	unique   string
	adminCk  *http.Cookie
	barberCk *http.Cookie
}

func newAdminEnv(t *testing.T) *adminEnv {
	t.Helper()
	dbName := os.Getenv("VAGGO_TEST_DB")
	if dbName == "" {
		t.Skip("defina VAGGO_TEST_DB e DATABASE_URL para executar testes PostgreSQL")
	}
	if !strings.HasPrefix(dbName, "vaggo_it_") {
		t.Fatal("VAGGO_TEST_DB deve apontar para uma base isolada")
	}
	cfg, err := pgxpool.ParseConfig(os.Getenv("DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.Database = dbName
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	ctx := context.Background()
	hash, err := security.HashPassword(testPassword)
	if err != nil {
		t.Fatal(err)
	}
	e := &adminEnv{t: t, pool: pool, tenantID: uuid.New(), adminID: uuid.New()}
	barberID, proID, customerID := uuid.New(), uuid.New(), uuid.New()
	e.unique = strings.ReplaceAll(e.tenantID.String(), "-", "")[:12]

	fixtures := []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO tenants (id, slug, name, status) VALUES ($1, $2, 'Barbearia admin teste', 'active')`, []any{e.tenantID, "admin-it-" + e.unique}},
		{`INSERT INTO users (id, email, password_hash, full_name, is_superadmin) VALUES ($1, $2, $3, 'Super Admin', true)`, []any{e.adminID, e.email("super"), hash}},
		{`INSERT INTO users (id, email, password_hash, full_name) VALUES ($1, $2, $3, 'Barbeiro')`, []any{barberID, e.email("barber"), hash}},
		{`INSERT INTO tenant_memberships (tenant_id, user_id, role) VALUES ($1, $2, 'barber'::user_role)`, []any{e.tenantID, barberID}},
		{`INSERT INTO professionals (id, tenant_id, user_id, name) VALUES ($1, $2, $3, 'Barbeiro')`, []any{proID, e.tenantID, barberID}},
		{`INSERT INTO customers (id, tenant_id, full_name, phone_e164) VALUES ($1, $2, 'Cliente', '+351910000002')`, []any{customerID, e.tenantID}},
		{`INSERT INTO bookings (tenant_id, customer_id, professional_id, reference_code, starts_at, ends_at, total_duration_minutes, total_price_cents)
		  VALUES ($1, $2, $3, $4, now() - interval '3 hours', now() - interval '2 hours 30 minutes', 30, 1500)`,
			[]any{e.tenantID, customerID, proID, "ADM-" + e.unique}},
	}
	for _, f := range fixtures {
		if _, err := pool.Exec(ctx, f.sql, f.args...); err != nil {
			t.Fatalf("fixture: %v", err)
		}
	}
	t.Cleanup(func() {
		bg := context.Background()
		_, _ = pool.Exec(bg, `DELETE FROM audit_logs WHERE actor_user_id = $1 OR tenant_id = $2`, e.adminID, e.tenantID)
		_, _ = pool.Exec(bg, `DELETE FROM feature_flags WHERE key LIKE $1`, "it-"+e.unique+"%")
		_, _ = pool.Exec(bg, `DELETE FROM tenants WHERE id = $1`, e.tenantID)
		_, _ = pool.Exec(bg, `DELETE FROM users WHERE email LIKE $1`, "%-"+e.unique+"@test.local")
	})

	authSvc := auth.NewService(pool, false)
	h := NewHandler(pool)
	r := chi.NewRouter()
	r.Post("/auth/login", authSvc.LoginHandler())
	r.Group(func(r chi.Router) {
		r.Use(authSvc.RequireAuth)
		r.Post("/auth/password", authSvc.ChangePasswordHandler())
	})
	r.Group(func(r chi.Router) {
		r.Use(authSvc.RequireAuth)
		r.Use(authSvc.RequireSuperadmin)
		r.Get("/admin/overview", h.OverviewHandler())
		r.Get("/admin/tenants", h.ListTenantsHandler())
		r.Patch("/admin/tenants/{id}/status", h.UpdateTenantStatusHandler())
		r.Get("/admin/flags", h.ListFlagsHandler())
		r.Post("/admin/flags", h.CreateFlagHandler())
		r.Put("/admin/flags/{key}", h.SetFlagHandler())
		r.Get("/admin/audit", h.AuditHandler())
		r.Delete("/admin/tenants/{id}", h.DeleteTenantHandler())
		r.Get("/admin/users", h.ListUsersHandler())
		r.Patch("/admin/users/{id}", h.SetUserActiveHandler())
		r.Post("/admin/users/{id}/revoke-sessions", h.RevokeUserSessionsHandler())
		r.Get("/admin/customers", h.ListCustomersHandler())
		r.Get("/admin/bookings", h.ListBookingsHandler())
		r.Get("/admin/deliveries", h.DeliveriesHandler())
		r.Get("/admin/analytics", h.AnalyticsHandler())
		r.Post("/admin/tenants", h.CreateTenantHandler())
		r.Get("/admin/tenants/{id}", h.TenantDetailHandler())
		r.Put("/admin/tenants/{id}/logo", h.SetTenantLogoHandler())
		r.Delete("/admin/tenants/{id}/logo", h.DeleteTenantLogoHandler())
	})
	r.Group(func(r chi.Router) {
		r.Use(authSvc.RequireAuth)
		bh := business.NewHandler(pool, business.NewSSEBroker())
		r.Get("/business/branding", bh.GetBrandingHandler())
		r.Put("/business/branding/logo", bh.SetLogoHandler())
		r.Delete("/business/branding/logo", bh.DeleteLogoHandler())
	})
	e.router = r
	e.adminCk = e.login("super")
	e.barberCk = e.login("barber")
	return e
}

func (e *adminEnv) email(who string) string { return who + "-" + e.unique + "@test.local" }

func (e *adminEnv) login(who string) *http.Cookie {
	e.t.Helper()
	rec := e.do(http.MethodPost, "/auth/login", map[string]string{"email": e.email(who), "password": testPassword}, nil)
	if rec.Code != http.StatusOK {
		e.t.Fatalf("login %s: %d %s", who, rec.Code, rec.Body.String())
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.SessionCookieName {
			return c
		}
	}
	e.t.Fatal("cookie de sessão em falta")
	return nil
}

func (e *adminEnv) do(method, path string, body any, ck *http.Cookie) *httptest.ResponseRecorder {
	e.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			e.t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	if ck != nil {
		req.AddCookie(ck)
	}
	rec := httptest.NewRecorder()
	e.router.ServeHTTP(rec, req)
	return rec
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("resposta inválida %q: %v", rec.Body.String(), err)
	}
	return v
}

func (e *adminEnv) auditCount(action, resourceID string) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(),
		`SELECT count(*) FROM audit_logs WHERE action = $1 AND resource_id = $2 AND actor_user_id = $3`,
		action, resourceID, e.adminID).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func TestIntegrationAdminAccessControl(t *testing.T) {
	e := newAdminEnv(t)
	routes := []struct{ method, path string }{
		{http.MethodGet, "/admin/overview"},
		{http.MethodGet, "/admin/tenants"},
		{http.MethodPatch, "/admin/tenants/" + e.tenantID.String() + "/status"},
		{http.MethodGet, "/admin/flags"},
		{http.MethodPost, "/admin/flags"},
		{http.MethodPut, "/admin/flags/qualquer"},
		{http.MethodGet, "/admin/audit"},
	}
	for _, rt := range routes {
		if rec := e.do(rt.method, rt.path, map[string]any{}, nil); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s sem sessão: esperado 401, obtido %d", rt.method, rt.path, rec.Code)
		}
		if rec := e.do(rt.method, rt.path, map[string]any{}, e.barberCk); rec.Code != http.StatusForbidden {
			t.Errorf("%s %s com barbeiro: esperado 403, obtido %d", rt.method, rt.path, rec.Code)
		}
	}
	var status string
	if err := e.pool.QueryRow(context.Background(), `SELECT status::text FROM tenants WHERE id = $1`, e.tenantID).Scan(&status); err != nil || status != "active" {
		t.Fatalf("estado do estabelecimento alterado indevidamente: %q %v", status, err)
	}
}

func TestIntegrationAdminOverviewAndTenants(t *testing.T) {
	e := newAdminEnv(t)

	rec := e.do(http.MethodGet, "/admin/overview", nil, e.adminCk)
	if rec.Code != http.StatusOK {
		t.Fatalf("overview: %d %s", rec.Code, rec.Body.String())
	}
	ov := decode[overviewResponse](t, rec)
	if ov.Tenants["active"] < 1 || ov.Bookings30d < 1 || ov.ActiveUsers < 2 {
		t.Fatalf("overview não reflete as fixtures: %+v", ov)
	}

	rec = e.do(http.MethodGet, "/admin/tenants", nil, e.adminCk)
	if rec.Code != http.StatusOK {
		t.Fatalf("tenants: %d", rec.Code)
	}
	var found *tenantRow
	list := decode[struct{ Tenants []tenantRow }](t, rec)
	for i := range list.Tenants {
		if list.Tenants[i].ID == e.tenantID {
			found = &list.Tenants[i]
		}
	}
	if found == nil {
		t.Fatal("estabelecimento de teste em falta na listagem")
	}
	if found.Professionals != 1 || found.Members != 1 || found.Bookings30d != 1 || found.Status != "active" {
		t.Fatalf("contagens incorretas: %+v", *found)
	}
}

func TestIntegrationAdminTenantStatus(t *testing.T) {
	e := newAdminEnv(t)
	path := "/admin/tenants/" + e.tenantID.String() + "/status"

	for name, tc := range map[string]struct {
		path string
		body any
		want int
	}{
		"estado inválido": {path, map[string]string{"status": "apagado"}, http.StatusBadRequest},
		"corpo vazio":     {path, map[string]string{}, http.StatusBadRequest},
		"id inválido":     {"/admin/tenants/nao-e-uuid/status", map[string]string{"status": "active"}, http.StatusBadRequest},
		"não existe":      {"/admin/tenants/" + uuid.NewString() + "/status", map[string]string{"status": "active"}, http.StatusNotFound},
	} {
		if rec := e.do(http.MethodPatch, tc.path, tc.body, e.adminCk); rec.Code != tc.want {
			t.Errorf("%s: esperado %d, obtido %d (%s)", name, tc.want, rec.Code, rec.Body.String())
		}
	}

	if rec := e.do(http.MethodPatch, path, map[string]string{"status": "suspended"}, e.adminCk); rec.Code != http.StatusOK {
		t.Fatalf("suspender: %d %s", rec.Code, rec.Body.String())
	}
	var status string
	var meta []byte
	if err := e.pool.QueryRow(context.Background(), `SELECT status::text FROM tenants WHERE id = $1`, e.tenantID).Scan(&status); err != nil || status != "suspended" {
		t.Fatalf("estado na base: %q %v", status, err)
	}
	if err := e.pool.QueryRow(context.Background(),
		`SELECT metadata FROM audit_logs WHERE action = 'tenant_status_changed' AND resource_id = $1 AND tenant_id = $2`,
		e.tenantID.String(), e.tenantID).Scan(&meta); err != nil {
		t.Fatalf("auditoria em falta: %v", err)
	}
	var m map[string]string
	if err := json.Unmarshal(meta, &m); err != nil || m["from"] != "active" || m["to"] != "suspended" {
		t.Fatalf("metadados de auditoria incorretos: %s", meta)
	}

	// Repetir o mesmo estado é idempotente e não gera novo evento.
	if rec := e.do(http.MethodPatch, path, map[string]string{"status": "suspended"}, e.adminCk); rec.Code != http.StatusOK {
		t.Fatalf("repetir: %d", rec.Code)
	}
	if n := e.auditCount("tenant_status_changed", e.tenantID.String()); n != 1 {
		t.Fatalf("esperado 1 evento de auditoria, obtido %d", n)
	}

	if rec := e.do(http.MethodPatch, path, map[string]string{"status": "active"}, e.adminCk); rec.Code != http.StatusOK {
		t.Fatalf("reativar: %d", rec.Code)
	}
	if n := e.auditCount("tenant_status_changed", e.tenantID.String()); n != 2 {
		t.Fatalf("esperado 2 eventos de auditoria, obtido %d", n)
	}
}

func TestIntegrationAdminFeatureFlags(t *testing.T) {
	e := newAdminEnv(t)
	key := "it-" + e.unique + "-smart-fill"

	for name, body := range map[string]map[string]string{
		"chave inválida":  {"key": "Chave Inválida!", "description": "x"},
		"sem descrição":   {"key": key, "description": ""},
		"descrição longa": {"key": key, "description": strings.Repeat("x", 201)},
	} {
		if rec := e.do(http.MethodPost, "/admin/flags", body, e.adminCk); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: esperado 400, obtido %d", name, rec.Code)
		}
	}

	if rec := e.do(http.MethodPost, "/admin/flags", map[string]string{"key": key, "description": "Lista de espera"}, e.adminCk); rec.Code != http.StatusCreated {
		t.Fatalf("criar: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(http.MethodPost, "/admin/flags", map[string]string{"key": key, "description": "outra"}, e.adminCk); rec.Code != http.StatusConflict {
		t.Fatalf("duplicada: esperado 409, obtido %d", rec.Code)
	}

	flag := func() flagRow {
		rec := e.do(http.MethodGet, "/admin/flags", nil, e.adminCk)
		if rec.Code != http.StatusOK {
			t.Fatalf("listar: %d", rec.Code)
		}
		for _, f := range decode[struct{ Flags []flagRow }](t, rec).Flags {
			if f.Key == key {
				return f
			}
		}
		t.Fatal("flag em falta na listagem")
		return flagRow{}
	}
	if f := flag(); f.EnabledGlobally || f.Description != "Lista de espera" {
		t.Fatalf("nova flag deve começar desligada: %+v", f)
	}

	if rec := e.do(http.MethodPut, "/admin/flags/"+key, map[string]bool{"enabled": true}, e.adminCk); rec.Code != http.StatusOK {
		t.Fatalf("ligar: %d", rec.Code)
	}
	if !flag().EnabledGlobally {
		t.Fatal("flag deveria estar ligada")
	}
	if rec := e.do(http.MethodPut, "/admin/flags/it-"+e.unique+"-inexistente", map[string]bool{"enabled": true}, e.adminCk); rec.Code != http.StatusNotFound {
		t.Fatalf("inexistente: esperado 404, obtido %d", rec.Code)
	}
	if e.auditCount("feature_flag_created", key) != 1 || e.auditCount("feature_flag_toggled", key) != 1 {
		t.Fatal("eventos de auditoria das flags em falta")
	}
}

func TestIntegrationAdminAuditList(t *testing.T) {
	e := newAdminEnv(t)
	if rec := e.do(http.MethodPatch, "/admin/tenants/"+e.tenantID.String()+"/status", map[string]string{"status": "onboarding"}, e.adminCk); rec.Code != http.StatusOK {
		t.Fatalf("alterar estado: %d", rec.Code)
	}
	rec := e.do(http.MethodGet, "/admin/audit", nil, e.adminCk)
	if rec.Code != http.StatusOK {
		t.Fatalf("auditoria: %d", rec.Code)
	}
	events := decode[struct{ Events []auditRow }](t, rec).Events
	if len(events) == 0 || len(events) > 100 {
		t.Fatalf("número de eventos inesperado: %d", len(events))
	}
	top := events[0]
	if top.Action != "tenant_status_changed" || top.ActorEmail == nil || *top.ActorEmail != e.email("super") ||
		top.TenantSlug == nil || *top.TenantSlug != "admin-it-"+e.unique {
		t.Fatalf("evento mais recente incorreto: %+v", top)
	}
	for i := 1; i < len(events); i++ {
		if events[i].CreatedAt.After(events[i-1].CreatedAt) {
			t.Fatal("eventos fora de ordem (mais recente primeiro)")
		}
	}
}

func TestIntegrationLoginRateLimit(t *testing.T) {
	e := newAdminEnv(t)
	attempt := func(password string) int {
		return e.do(http.MethodPost, "/auth/login", map[string]string{"email": e.email("barber"), "password": password}, nil).Code
	}
	for i := 0; i < 5; i++ {
		if code := attempt(fmt.Sprintf("errada-%d", i)); code != http.StatusUnauthorized {
			t.Fatalf("tentativa %d: esperado 401, obtido %d", i, code)
		}
	}
	// Depois de 5 falhas, até a palavra-passe certa é recusada durante a janela.
	if code := attempt(testPassword); code != http.StatusTooManyRequests {
		t.Fatalf("esperado 429, obtido %d", code)
	}
	// Outra conta (outra chave) não é afetada.
	if rec := e.do(http.MethodPost, "/auth/login", map[string]string{"email": e.email("super"), "password": testPassword}, nil); rec.Code != http.StatusOK {
		t.Fatalf("limite não deve afetar outras contas: %d", rec.Code)
	}
}

// status faz um pedido ao router de teste e devolve só o código HTTP.
func (e *adminEnv) status(method, path, body string, ck *http.Cookie) int {
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	if ck != nil {
		req.AddCookie(ck)
	}
	rec := httptest.NewRecorder()
	e.router.ServeHTTP(rec, req)
	return rec.Code
}
