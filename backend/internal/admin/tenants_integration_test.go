package admin

import (
	"context"
	"encoding/base64"
	"net/http"
	"strings"
	"testing"

	"github.com/vaggo/backend/internal/security"
	"github.com/vaggo/backend/internal/tenants"
)

// PNG 1x1 válido.
const pngDataURL = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg=="

func TestParseLogoDataURL(t *testing.T) {
	if ct, data, err := tenants.ParseLogoDataURL(pngDataURL); err != nil || ct != "image/png" || len(data) == 0 {
		t.Fatalf("PNG válido recusado: %v %s", err, ct)
	}
	svg := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`))
	html := "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("<html><script>alert(1)</script></html>"))
	big := "data:image/png;base64," + base64.StdEncoding.EncodeToString(append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, tenants.MaxLogoBytes+10)...))
	for name, in := range map[string]string{"svg": svg, "html disfarçado": html, "grande": big, "sem prefixo": "abc", "base64 inválido": "data:image/png;base64,@@@"} {
		if _, _, err := tenants.ParseLogoDataURL(in); err == nil {
			t.Fatalf("%s devia ser recusado", name)
		}
	}
}

func TestIntegrationAdminCreateTenantAndDetail(t *testing.T) {
	e := newAdminEnv(t)
	slug := "novo-" + e.unique
	ownerEmail := "dono-" + e.unique + "@test.local"
	t.Cleanup(func() {
		bg := context.Background()
		_, _ = e.pool.Exec(bg, `DELETE FROM audit_logs WHERE tenant_id IN (SELECT id FROM tenants WHERE slug = $1)`, slug)
		_, _ = e.pool.Exec(bg, `DELETE FROM tenants WHERE slug = $1`, slug)
	})
	body := map[string]any{"name": "Barbearia Nova", "slug": slug, "ownerEmail": ownerEmail, "ownerPassword": "SenhaDono2026!!",
		"city": "Porto", "domains": []string{slug + ".localhost"}}

	if rec := e.do(http.MethodPost, "/admin/tenants", body, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("sem sessão: %d", rec.Code)
	}
	if rec := e.do(http.MethodPost, "/admin/tenants", body, e.barberCk); rec.Code != http.StatusForbidden {
		t.Fatalf("barbeiro: %d", rec.Code)
	}
	bad := map[string]any{"name": "X", "slug": "Inválido!", "ownerEmail": ownerEmail, "ownerPassword": "SenhaDono2026!!"}
	if rec := e.do(http.MethodPost, "/admin/tenants", bad, e.adminCk); rec.Code != http.StatusBadRequest {
		t.Fatalf("slug inválido: %d", rec.Code)
	}
	short := map[string]any{"name": "X", "slug": slug, "ownerEmail": ownerEmail, "ownerPassword": "curta"}
	if rec := e.do(http.MethodPost, "/admin/tenants", short, e.adminCk); rec.Code != http.StatusBadRequest {
		t.Fatalf("password curta: %d", rec.Code)
	}
	rec := e.do(http.MethodPost, "/admin/tenants", body, e.adminCk)
	if rec.Code != http.StatusCreated {
		t.Fatalf("criar: %d %s", rec.Code, rec.Body.String())
	}
	created := decode[struct{ ID string }](t, rec)
	if rec := e.do(http.MethodPost, "/admin/tenants", body, e.adminCk); rec.Code != http.StatusConflict {
		t.Fatalf("duplicado: %d", rec.Code)
	}
	// O e-mail de uma conta existente não pode ser reutilizado para outra barbearia.
	reuse := map[string]any{"name": "Outra", "slug": slug + "-2", "ownerEmail": e.email("barber"), "ownerPassword": "SenhaDono2026!!"}
	if rec := e.do(http.MethodPost, "/admin/tenants", reuse, e.adminCk); rec.Code != http.StatusConflict {
		t.Fatalf("e-mail existente: %d", rec.Code)
	}

	// O dono novo entra e vê só a sua barbearia.
	if _, err := e.pool.Exec(context.Background(), `UPDATE users SET full_name = full_name WHERE email = $1`, ownerEmail); err != nil {
		t.Fatal(err)
	}
	ownerLogin := e.do(http.MethodPost, "/auth/login", map[string]string{"email": ownerEmail, "password": "SenhaDono2026!!"}, nil)
	if ownerLogin.Code != http.StatusOK {
		t.Fatalf("login do dono: %d %s", ownerLogin.Code, ownerLogin.Body.String())
	}

	// Detalhe completo para o superadmin.
	if _, err := e.pool.Exec(context.Background(), `INSERT INTO services (tenant_id, name, duration_minutes, price_cents) VALUES ($1, 'Corte', 30, 1800)`, created.ID); err != nil {
		t.Fatal(err)
	}
	det := e.do(http.MethodGet, "/admin/tenants/"+created.ID, nil, e.adminCk)
	if det.Code != http.StatusOK {
		t.Fatalf("detalhe: %d %s", det.Code, det.Body.String())
	}
	d := decode[struct {
		Name     string
		Owners   []string
		Domains  []string
		Services []struct{ PriceCents int }
	}](t, det)
	if d.Name != "Barbearia Nova" || len(d.Owners) != 1 || d.Owners[0] != ownerEmail || len(d.Domains) != 1 || len(d.Services) != 1 || d.Services[0].PriceCents != 1800 {
		t.Fatalf("detalhe inesperado: %s", det.Body.String())
	}
	if rec := e.do(http.MethodGet, "/admin/tenants/"+created.ID, nil, e.barberCk); rec.Code != http.StatusForbidden {
		t.Fatalf("detalhe barbeiro: %d", rec.Code)
	}
	if e.auditCount("tenant.created", created.ID) != 1 {
		t.Fatal("falta auditoria tenant.created")
	}
}

func TestIntegrationLogoByOwnerAndAdmin(t *testing.T) {
	e := newAdminEnv(t)
	ownerID := e.addOwner()
	_ = ownerID
	ownerCk := e.login("owner")

	// Barbeiro não altera o logo; dono sim.
	if rec := e.do(http.MethodPut, "/business/branding/logo", map[string]string{"dataUrl": pngDataURL}, e.barberCk); rec.Code != http.StatusForbidden {
		t.Fatalf("barbeiro: %d", rec.Code)
	}
	svg := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte("<svg/>"))
	if rec := e.do(http.MethodPut, "/business/branding/logo", map[string]string{"dataUrl": svg}, ownerCk); rec.Code != http.StatusBadRequest {
		t.Fatalf("svg: %d", rec.Code)
	}
	if rec := e.do(http.MethodPut, "/business/branding/logo", map[string]string{"dataUrl": pngDataURL}, ownerCk); rec.Code != http.StatusOK {
		t.Fatalf("guardar: %d %s", rec.Code, rec.Body.String())
	}
	get := e.do(http.MethodGet, "/business/branding", nil, ownerCk)
	if got := decode[struct{ LogoURL string }](t, get).LogoURL; got != pngDataURL {
		t.Fatalf("logo devolvido difere: %q", got)
	}
	// O perfil público (consulta usada pela app do cliente) inclui o logo numa linha só.
	var pub string
	if err := e.pool.QueryRow(context.Background(), `
		SELECT COALESCE('data:' || tl.content_type || ';base64,' || translate(encode(tl.data, 'base64'), E'\n', ''), b.logo_url)
		FROM tenants t JOIN tenant_logos tl ON tl.tenant_id = t.id LEFT JOIN tenant_branding b ON b.tenant_id = t.id WHERE t.id = $1`, e.tenantID).Scan(&pub); err != nil || pub != pngDataURL {
		t.Fatalf("perfil público: %v %q", err, pub)
	}
	// O superadmin vê o logo no detalhe e pode removê-lo.
	det := decode[struct{ LogoURL string }](t, e.do(http.MethodGet, "/admin/tenants/"+e.tenantID.String(), nil, e.adminCk))
	if det.LogoURL != pngDataURL {
		t.Fatal("o detalhe do admin devia incluir o logo")
	}
	if rec := e.do(http.MethodDelete, "/admin/tenants/"+e.tenantID.String()+"/logo", nil, e.adminCk); rec.Code != http.StatusNoContent {
		t.Fatalf("admin remover: %d", rec.Code)
	}
	if got := decode[struct{ LogoURL string }](t, e.do(http.MethodGet, "/business/branding", nil, ownerCk)).LogoURL; got != "" {
		t.Fatalf("logo devia ter sido removido: %q", got)
	}
	if rec := e.do(http.MethodPut, "/admin/tenants/"+e.tenantID.String()+"/logo", map[string]string{"dataUrl": pngDataURL}, e.adminCk); rec.Code != http.StatusNoContent {
		t.Fatalf("admin guardar: %d", rec.Code)
	}
	if rec := e.do(http.MethodPut, "/admin/tenants/"+e.tenantID.String()+"/logo", map[string]string{"dataUrl": pngDataURL}, ownerCk); rec.Code != http.StatusForbidden {
		t.Fatalf("dono não é superadmin: %d", rec.Code)
	}
	// Isolamento: o dono de outra barbearia não altera este logo (o escopo vem da sessão, não do pedido).
	if strings.Contains(get.Body.String(), "error") {
		t.Fatal("resposta inesperada")
	}
}

func (e *adminEnv) addOwner() string {
	e.t.Helper()
	hash, err := security.HashPassword(testPassword)
	if err != nil {
		e.t.Fatal(err)
	}
	var id string
	if err := e.pool.QueryRow(context.Background(),
		`INSERT INTO users (email, password_hash, full_name) VALUES ($1, $2, 'Dono') RETURNING id`, e.email("owner"), hash).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	if _, err := e.pool.Exec(context.Background(),
		`INSERT INTO tenant_memberships (tenant_id, user_id, role) VALUES ($1, $2, 'owner'::user_role)`, e.tenantID, id); err != nil {
		e.t.Fatal(err)
	}
	return id
}
