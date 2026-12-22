package admin

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func (e *adminEnv) get(path string, ck *http.Cookie) (int, string) {
	rec := e.do(http.MethodGet, path, nil, ck)
	return rec.Code, rec.Body.String()
}

func TestIntegrationDirectoryAccessControl(t *testing.T) {
	e := newAdminEnv(t)
	for _, path := range []string{"/admin/users", "/admin/customers", "/admin/bookings", "/admin/deliveries"} {
		if code, _ := e.get(path, nil); code != http.StatusUnauthorized {
			t.Errorf("GET %s sem sessão: %d", path, code)
		}
		if code, _ := e.get(path, e.barberCk); code != http.StatusForbidden {
			t.Errorf("GET %s com barbeiro: %d", path, code)
		}
	}
	for _, rt := range []struct{ method, path string }{
		{http.MethodPatch, "/admin/users/" + uuid.NewString()},
		{http.MethodPost, "/admin/users/" + uuid.NewString() + "/revoke-sessions"},
		{http.MethodDelete, "/admin/tenants/" + e.tenantID.String()},
	} {
		if rec := e.do(rt.method, rt.path, map[string]any{}, e.barberCk); rec.Code != http.StatusForbidden {
			t.Errorf("%s %s com barbeiro: esperado 403, obtido %d", rt.method, rt.path, rec.Code)
		}
	}
}

func TestIntegrationDirectoryUsersAndSessions(t *testing.T) {
	e := newAdminEnv(t)
	type usersResp struct {
		Total int       `json:"total"`
		Users []userRow `json:"users"`
	}
	rec := e.do(http.MethodGet, "/admin/users?q="+url.QueryEscape(e.email("barber")), nil, e.adminCk)
	if rec.Code != http.StatusOK {
		t.Fatalf("users: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(strings.ToLower(rec.Body.String()), "password") {
		t.Fatalf("a lista nunca pode expor hashes: %s", rec.Body.String())
	}
	list := decode[usersResp](t, rec)
	if list.Total != 1 || len(list.Users) != 1 || len(list.Users[0].Memberships) != 1 || list.Users[0].Memberships[0].Slug != "admin-it-"+e.unique || list.Users[0].Memberships[0].Role != "barber" {
		t.Fatalf("pesquisa por e-mail: %+v", list)
	}
	barberID := list.Users[0].ID.String()
	if list.Users[0].ActiveSessions < 1 {
		t.Errorf("o barbeiro tem sessão aberta: %+v", list.Users[0])
	}
	// % e _ são literais, não curingas.
	if l := decode[usersResp](t, e.do(http.MethodGet, "/admin/users?q=%25", nil, e.adminCk)); l.Total != 0 {
		t.Errorf("«%%» não pode devolver todos os utilizadores: %d", l.Total)
	}

	// Não se desativa o próprio acesso nem outro superadmin.
	if code := e.status(http.MethodPatch, "/admin/users/"+e.adminID.String(), `{"isActive":false}`, e.adminCk); code != http.StatusConflict {
		t.Errorf("desativar-se a si próprio: %d", code)
	}
	if code := e.status(http.MethodPatch, "/admin/users/"+barberID, `{}`, e.adminCk); code != http.StatusBadRequest {
		t.Errorf("sem isActive: %d", code)
	}
	if code := e.status(http.MethodPatch, "/admin/users/"+uuid.NewString(), `{"isActive":false}`, e.adminCk); code != http.StatusNotFound {
		t.Errorf("utilizador inexistente: %d", code)
	}

	// Desativar termina as sessões e impede novo login.
	if code := e.status(http.MethodPatch, "/admin/users/"+barberID, `{"isActive":false}`, e.adminCk); code != http.StatusOK {
		t.Fatalf("desativar: %d", code)
	}
	if code, _ := e.get("/auth/me", e.barberCk); code != http.StatusNotFound && code != http.StatusUnauthorized {
		// /auth/me não está montada neste router; a prova é o login a seguir e a sessão revogada abaixo.
		_ = code
	}
	var revoked int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM sessions WHERE user_id = $1 AND revoked_at IS NULL`, barberID).Scan(&revoked); err != nil || revoked != 0 {
		t.Fatalf("as sessões do utilizador desativado têm de ficar revogadas: %d %v", revoked, err)
	}
	if rec := e.do(http.MethodPost, "/auth/login", map[string]string{"email": e.email("barber"), "password": testPassword}, nil); rec.Code == http.StatusOK {
		t.Fatal("um acesso desativado não pode entrar")
	}
	if e.auditCount("admin.user_deactivated", barberID) != 1 {
		t.Error("desativar tem de ficar na auditoria")
	}
	if code := e.status(http.MethodPatch, "/admin/users/"+barberID, `{"isActive":true}`, e.adminCk); code != http.StatusOK {
		t.Fatalf("reativar: %d", code)
	}
	ck := e.login("barber")
	if e.auditCount("admin.user_activated", barberID) != 1 {
		t.Error("reativar tem de ficar na auditoria")
	}

	// Terminar sessões.
	if rec := e.do(http.MethodPost, "/admin/users/"+barberID+"/revoke-sessions", map[string]any{}, e.adminCk); rec.Code != http.StatusOK {
		t.Fatalf("revoke: %d %s", rec.Code, rec.Body.String())
	}
	if code, _ := e.get("/admin/users", ck); code != http.StatusUnauthorized {
		t.Errorf("a sessão terminada deixa de valer: %d", code)
	}
	if e.auditCount("admin.user_sessions_revoked", barberID) != 1 {
		t.Error("terminar sessões tem de ficar na auditoria")
	}
}

func TestIntegrationDirectoryCustomersAndBookings(t *testing.T) {
	e := newAdminEnv(t)
	slug := "admin-it-" + e.unique
	type custResp struct {
		Total     int           `json:"total"`
		Customers []customerRow `json:"customers"`
	}
	type bookResp struct {
		Total    int          `json:"total"`
		Bookings []bookingRow `json:"bookings"`
	}
	c := decode[custResp](t, e.do(http.MethodGet, "/admin/customers?q="+url.QueryEscape("+351910000002")+"&tenant="+slug, nil, e.adminCk))
	if c.Total != 1 || c.Customers[0].Name != "Cliente" || c.Customers[0].TenantSlug != slug || c.Customers[0].Bookings != 1 || c.Customers[0].LastBookingAt == nil {
		t.Fatalf("clientes: %+v", c)
	}
	if c := decode[custResp](t, e.do(http.MethodGet, "/admin/customers?tenant=nao-existe-"+e.unique, nil, e.adminCk)); c.Total != 0 {
		t.Errorf("barbearia inexistente: %d", c.Total)
	}
	if c := decode[custResp](t, e.do(http.MethodGet, "/admin/customers?tenant="+url.QueryEscape("x' OR 1=1 --"), nil, e.adminCk)); c.Total != 0 || len(c.Customers) != 0 {
		t.Errorf("filtro de barbearia inválido não pode devolver nada: %+v", c)
	}

	b := decode[bookResp](t, e.do(http.MethodGet, "/admin/bookings?q=ADM-"+e.unique+"&status=confirmed&tenant="+slug, nil, e.adminCk))
	if b.Total != 1 || b.Bookings[0].CustomerPhone != "+351910000002" || b.Bookings[0].Professional != "Barbeiro" || b.Bookings[0].PriceCents != 1500 || b.Bookings[0].Timezone == "" {
		t.Fatalf("marcações: %+v", b)
	}
	if b := decode[bookResp](t, e.do(http.MethodGet, "/admin/bookings?status=cancelled&tenant="+slug, nil, e.adminCk)); b.Total != 0 {
		t.Errorf("filtro por estado: %d", b.Total)
	}
	if b := decode[bookResp](t, e.do(http.MethodGet, "/admin/bookings?status=invalido&tenant="+slug, nil, e.adminCk)); b.Total != 1 {
		t.Errorf("estado inválido ignora o filtro: %d", b.Total)
	}
	// A marcação foi há 3 horas: hoje inclui-a; amanhã já não.
	var today, tomorrow string
	_ = e.pool.QueryRow(context.Background(), `SELECT to_char(now() AT TIME ZONE 'UTC', 'YYYY-MM-DD'), to_char((now() + interval '2 days') AT TIME ZONE 'UTC', 'YYYY-MM-DD')`).Scan(&today, &tomorrow)
	if b := decode[bookResp](t, e.do(http.MethodGet, "/admin/bookings?tenant="+slug+"&from="+tomorrow, nil, e.adminCk)); b.Total != 0 {
		t.Errorf("intervalo no futuro: %d", b.Total)
	}

	// Um cliente eliminado (RGPD) nunca expõe nem deixa pesquisar os dados pessoais.
	if _, err := e.pool.Exec(context.Background(),
		`UPDATE customers SET erased_at = now(), full_name = 'Cliente removido', phone_e164 = 'removido:'||id::text, email = NULL WHERE tenant_id = $1`, e.tenantID); err != nil {
		t.Fatal(err)
	}
	c = decode[custResp](t, e.do(http.MethodGet, "/admin/customers?tenant="+slug, nil, e.adminCk))
	if c.Total != 1 || !c.Customers[0].Erased || c.Customers[0].Phone != "" || c.Customers[0].Name != "Cliente removido" {
		t.Fatalf("cliente eliminado: %+v", c)
	}
	if c := decode[custResp](t, e.do(http.MethodGet, "/admin/customers?q=removido%3A&tenant="+slug, nil, e.adminCk)); c.Total != 0 {
		t.Errorf("o marcador interno não pode ser pesquisável: %d", c.Total)
	}
	b = decode[bookResp](t, e.do(http.MethodGet, "/admin/bookings?tenant="+slug, nil, e.adminCk))
	if b.Total != 1 || b.Bookings[0].CustomerPhone != "" || b.Bookings[0].CustomerName != "Cliente removido" {
		t.Errorf("marcação de cliente eliminado: %+v", b)
	}
}

func TestIntegrationDirectoryDeliveriesAndOverview(t *testing.T) {
	e := newAdminEnv(t)
	var userID uuid.UUID
	if err := e.pool.QueryRow(context.Background(), `SELECT id FROM users WHERE email = $1`, e.email("barber")).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(context.Background(), `
		INSERT INTO staff_notifications (tenant_id, user_id, event_type, channel, title, idempotency_key, status, attempts, last_error)
		VALUES ($1, $2, 'booking_created', 'email', 'Nova marcação', $3, 'failed', 3, '550 caixa inexistente')`, e.tenantID, userID, "it-"+e.unique); err != nil {
		t.Fatal(err)
	}
	type delResp struct {
		Total      int            `json:"total"`
		Deliveries []deliveryRow  `json:"deliveries"`
		Summary    map[string]int `json:"summary7d"`
		FailedJobs []failedJobRow `json:"failedJobs"`
	}
	d := decode[delResp](t, e.do(http.MethodGet, "/admin/deliveries?status=failed&channel=email", nil, e.adminCk))
	found := false
	for _, row := range d.Deliveries {
		if row.Recipient == e.email("barber") && row.LastError != nil && strings.Contains(*row.LastError, "550") && row.Attempts == 3 && row.TenantSlug == "admin-it-"+e.unique {
			found = true
		}
	}
	if !found || d.Summary["failed"] < 1 || d.FailedJobs == nil {
		t.Fatalf("entregas: %+v", d)
	}

	// Falhas da fila: só contam as recentes. Um descarte com mais de 7 dias já não alarma nem aparece.
	kind := "it-" + e.unique
	var existing *string
	_ = e.pool.QueryRow(context.Background(), `SELECT to_regclass('river_job')::text`).Scan(&existing)
	if existing == nil { // a fila é do River; na base de testes cria-se só o que as consultas usam
		if _, err := e.pool.Exec(context.Background(), `CREATE TABLE river_job (id BIGSERIAL PRIMARY KEY, kind TEXT NOT NULL, state TEXT NOT NULL, args JSONB NOT NULL DEFAULT '{}', max_attempts INT NOT NULL DEFAULT 6, attempt INT NOT NULL DEFAULT 0, created_at TIMESTAMPTZ NOT NULL DEFAULT now(), finalized_at TIMESTAMPTZ, errors JSONB[])`); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = e.pool.Exec(context.Background(), `DROP TABLE IF EXISTS river_job`) })
	}
	t.Cleanup(func() { _, _ = e.pool.Exec(context.Background(), `DELETE FROM river_job WHERE kind = $1`, kind) })
	var recentID, oldID int64
	if err := e.pool.QueryRow(context.Background(), `INSERT INTO river_job (kind, state, args, max_attempts, attempt, finalized_at) VALUES ($1, 'discarded', '{}', 6, 6, now() - interval '1 hour') RETURNING id`, kind).Scan(&recentID); err != nil {
		t.Fatal(err)
	}
	if err := e.pool.QueryRow(context.Background(), `INSERT INTO river_job (kind, state, args, max_attempts, attempt, finalized_at) VALUES ($1, 'discarded', '{}', 6, 6, now() - interval '10 days') RETURNING id`, kind).Scan(&oldID); err != nil {
		t.Fatal(err)
	}
	d = decode[delResp](t, e.do(http.MethodGet, "/admin/deliveries", nil, e.adminCk))
	hasRecent, hasOld := false, false
	for _, j := range d.FailedJobs {
		hasRecent = hasRecent || j.ID == recentID
		hasOld = hasOld || j.ID == oldID
	}
	if !hasRecent || hasOld {
		t.Errorf("a lista só mostra falhas recentes: recente=%v antigo=%v", hasRecent, hasOld)
	}

	type overview struct {
		Stats        *platformStats `json:"stats"`
		FailedJobs7d int            `json:"failedJobs7d"`
	}
	o := decode[overview](t, e.do(http.MethodGet, "/admin/overview", nil, e.adminCk))
	if o.FailedJobs7d < 1 {
		t.Errorf("a falha recente tem de contar: %d", o.FailedJobs7d)
	}
	if _, err := e.pool.Exec(context.Background(), `DELETE FROM river_job WHERE id = $1`, recentID); err != nil {
		t.Fatal(err)
	}
	var before int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM river_job WHERE state = 'retryable' OR (state = 'discarded' AND COALESCE(finalized_at, created_at) > now() - interval '7 days')`).Scan(&before)
	if o2 := decode[overview](t, e.do(http.MethodGet, "/admin/overview", nil, e.adminCk)); o2.FailedJobs7d != before {
		t.Errorf("o contador não pode incluir o descarte antigo: %d vs %d", o2.FailedJobs7d, before)
	}
	if o.Stats == nil || o.Stats.Signups7d < 1 || o.Stats.Customers < 1 || o.Stats.BookingsTotal < 1 || o.Stats.Users < 2 || len(o.Stats.Recent) < 1 || o.Stats.ByPlan == nil {
		t.Fatalf("estatísticas: %+v", o.Stats)
	}

	type tenantsResp struct {
		Tenants []tenantRow `json:"tenants"`
	}
	list := decode[tenantsResp](t, e.do(http.MethodGet, "/admin/tenants?q="+url.QueryEscape("admin-it-"+e.unique)+"&status=active", nil, e.adminCk))
	if len(list.Tenants) != 1 || list.Tenants[0].Customers != 1 || list.Tenants[0].BookingsTotal != 1 || list.Tenants[0].LastBookingAt == nil {
		t.Fatalf("lista de estabelecimentos: %+v", list.Tenants)
	}
	if l := decode[tenantsResp](t, e.do(http.MethodGet, "/admin/tenants?q="+url.QueryEscape("admin-it-"+e.unique)+"&status=suspended", nil, e.adminCk)); len(l.Tenants) != 0 {
		t.Errorf("filtro por estado: %+v", l.Tenants)
	}
	if l := decode[tenantsResp](t, e.do(http.MethodGet, "/admin/tenants?q="+url.QueryEscape(e.email("barber")), nil, e.adminCk)); len(l.Tenants) != 1 {
		t.Errorf("pesquisa pelo e-mail de uma conta: %+v", l.Tenants)
	}
}

func TestIntegrationDeleteTenant(t *testing.T) {
	e := newAdminEnv(t)
	path := "/admin/tenants/" + e.tenantID.String()
	slug := "admin-it-" + e.unique
	if code := e.status(http.MethodDelete, path, `{"confirmSlug":"`+slug+`"}`, e.adminCk); code != http.StatusConflict {
		t.Fatalf("uma barbearia ativa não se elimina: %d", code)
	}
	if code := e.status(http.MethodPatch, path+"/status", `{"status":"suspended"}`, e.adminCk); code != http.StatusOK {
		t.Fatalf("suspender: %d", code)
	}
	if code := e.status(http.MethodDelete, path, `{"confirmSlug":"outro"}`, e.adminCk); code != http.StatusBadRequest {
		t.Errorf("slug errado: %d", code)
	}
	if code := e.status(http.MethodDelete, path, `{}`, e.adminCk); code != http.StatusBadRequest {
		t.Errorf("sem confirmação: %d", code)
	}
	var still int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM tenants WHERE id = $1`, e.tenantID).Scan(&still)
	if still != 1 {
		t.Fatal("pedidos recusados não podem apagar nada")
	}
	rec := e.do(http.MethodDelete, path, map[string]string{"confirmSlug": slug}, e.adminCk)
	if rec.Code != http.StatusOK {
		t.Fatalf("eliminar: %d %s", rec.Code, rec.Body.String())
	}
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM tenants WHERE id = $1`, e.tenantID).Scan(&still)
	var customers, bookings int
	_ = e.pool.QueryRow(context.Background(), `SELECT (SELECT count(*) FROM customers WHERE tenant_id = $1), (SELECT count(*) FROM bookings WHERE tenant_id = $1)`, e.tenantID).Scan(&customers, &bookings)
	if still != 0 || customers != 0 || bookings != 0 {
		t.Fatalf("a barbearia e os seus dados têm de desaparecer: %d %d %d", still, customers, bookings)
	}
	var audits int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM audit_logs WHERE action = 'admin.tenant_deleted' AND resource_id = $1 AND actor_user_id = $2`, e.tenantID.String(), e.adminID).Scan(&audits)
	if audits != 1 {
		t.Error("eliminar tem de ficar na auditoria")
	}
	var supers int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM users WHERE id = $1`, e.adminID).Scan(&supers)
	if supers != 1 {
		t.Error("o superadmin nunca é eliminado")
	}
}
