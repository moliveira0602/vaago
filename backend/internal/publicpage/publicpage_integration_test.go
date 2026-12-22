package publicpage

import (
	"context"
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"log/slog"
)

func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	db := os.Getenv("VAGGO_TEST_DB")
	if db == "" {
		t.Skip("defina VAGGO_TEST_DB e DATABASE_URL para executar testes PostgreSQL")
	}
	if !strings.HasPrefix(db, "vaggo_it_") {
		t.Fatal("VAGGO_TEST_DB deve ter o prefixo vaggo_it_")
	}
	cfg, err := pgxpool.ParseConfig(os.Getenv("DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.Database = db
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func exec(t *testing.T, pool *pgxpool.Pool, q string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), q, args...); err != nil {
		t.Fatalf("%v\n%s", err, q)
	}
}

// seed cria uma barbearia completa (ou só o esqueleto) e devolve o slug.
func seed(t *testing.T, pool *pgxpool.Pool, status string, full bool) string {
	t.Helper()
	id := uuid.New()
	slug := "pp-" + strings.ReplaceAll(id.String()[:8], "-", "")
	exec(t, pool, `INSERT INTO tenants (id, slug, name, status, phone_e164) VALUES ($1,$2,$3,$4::tenant_status,'+351911111111')`, id, slug, "Barbearia "+slug, status)
	exec(t, pool, `INSERT INTO tenant_branding (tenant_id) VALUES ($1)`, id)
	exec(t, pool, `INSERT INTO tenant_settings (tenant_id, cancellation_policy_text) VALUES ($1, 'Cancela até 2 h antes.')`, id)
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM tenants WHERE id = $1`, id) })
	if !full {
		return slug
	}
	exec(t, pool, `INSERT INTO locations (tenant_id, name, address_line1, city, postal_code) VALUES ($1,'Loja','Rua do Ouro 10','Lisboa','1100-060')`, id)
	exec(t, pool, `INSERT INTO services (tenant_id, name, duration_minutes, price_cents) VALUES ($1,'Corte',30,1500)`, id)
	exec(t, pool, `INSERT INTO services (tenant_id, name, duration_minutes, price_cents, is_active) VALUES ($1,'Serviço escondido',30,999,false)`, id)
	pid := uuid.New()
	exec(t, pool, `INSERT INTO professionals (id, tenant_id, name) VALUES ($1,$2,'João')`, pid, id)
	exec(t, pool, `INSERT INTO professionals (tenant_id, name, is_active) VALUES ($1,'Inativo',false)`, id)
	exec(t, pool, `INSERT INTO working_hours (tenant_id, professional_id, day_of_week, start_time, end_time) VALUES ($1,$2,1,'09:00','13:00'),($1,$2,1,'14:00','18:00')`, id, pid)
	return slug
}

func serve(t *testing.T, h *Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	r := chi.NewRouter()
	r.Get("/b/{slug}", h.PageHandler())
	r.Get("/b/{slug}/logo", h.LogoHandler())
	r.Get("/b/{slug}/qr.png", h.QRHandler())
	r.Get("/sitemap.xml", h.SitemapHandler())
	r.Get("/robots.txt", h.RobotsHandler())
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

func TestIntegrationPublicPage(t *testing.T) {
	pool := testPool(t)
	h := NewHandler(pool, Config{BaseDomain: "vaago.online"}, slog.Default())
	full := seed(t, pool, "active", true)
	empty := seed(t, pool, "active", false)
	suspended := seed(t, pool, "suspended", true)
	onboarding := seed(t, pool, "onboarding", true)

	rec := serve(t, h, "/b/"+full)
	if rec.Code != 200 {
		t.Fatalf("página completa: %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"Corte", "15,00 €", "João", "Rua do Ouro 10", "09:00–13:00, 14:00–18:00", "Cancela até 2 h antes.", `content="index,follow`} {
		if !strings.Contains(body, want) {
			t.Errorf("em falta na página: %s", want)
		}
	}
	for _, bad := range []string{"Serviço escondido", "Inativo", "aggregateRating"} {
		if strings.Contains(body, bad) {
			t.Errorf("não devia aparecer: %s", bad)
		}
	}
	if !strings.Contains(rec.Header().Get("Content-Security-Policy"), "default-src 'none'") {
		t.Error("CSP em falta")
	}

	if rec := serve(t, h, "/b/"+empty); rec.Code != 200 || !strings.Contains(rec.Body.String(), `content="noindex,follow"`) {
		t.Errorf("barbearia ativa sem serviços: %d e noindex esperado", rec.Code)
	}
	for _, slug := range []string{suspended, onboarding, "nao-existe", "A_B", "..%2Fetc"} {
		rec := serve(t, h, "/b/"+slug)
		if rec.Code != 404 || rec.Header().Get("X-Robots-Tag") != "noindex" {
			t.Errorf("%s: esperado 404 + noindex, obtido %d", slug, rec.Code)
		}
		if strings.Contains(rec.Body.String(), "Barbearia pp-") {
			t.Errorf("%s: não pode revelar dados de barbearias não ativas", slug)
		}
	}
	if rec := serve(t, h, "/b/"+full+"/qr.png"); rec.Code != 200 || rec.Header().Get("Content-Type") != "image/png" {
		t.Errorf("QR: %d", rec.Code)
	}
	if rec := serve(t, h, "/b/"+suspended+"/qr.png"); rec.Code != 404 {
		t.Errorf("QR de barbearia suspensa: %d", rec.Code)
	}
	if rec := serve(t, h, "/b/"+full+"/logo"); rec.Code != 404 {
		t.Errorf("sem logótipo devia ser 404: %d", rec.Code)
	}
}

func TestIntegrationSitemapAndRobots(t *testing.T) {
	pool := testPool(t)
	h := NewHandler(pool, Config{BaseDomain: "vaago.online"}, slog.Default())
	full := seed(t, pool, "active", true)
	empty := seed(t, pool, "active", false)
	suspended := seed(t, pool, "suspended", true)

	rec := serve(t, h, "/sitemap.xml")
	if rec.Code != 200 {
		t.Fatalf("sitemap: %d", rec.Code)
	}
	var set urlSet
	if err := xml.Unmarshal(rec.Body.Bytes(), &set); err != nil {
		t.Fatalf("XML inválido: %v", err)
	}
	locs := map[string]bool{}
	for _, u := range set.URLs {
		locs[u.Loc] = true
	}
	if !locs["https://vaago.online/"] {
		t.Error("a home comercial devia estar no sitemap")
	}
	if !locs["https://vaago.online/b/"+full] {
		t.Error("barbearia completa devia estar no sitemap")
	}
	if locs["https://vaago.online/b/"+empty] || locs["https://vaago.online/b/"+suspended] {
		t.Error("páginas vazias ou suspensas não entram no sitemap")
	}

	robots := serve(t, h, "/robots.txt").Body.String()
	for _, want := range []string{"Allow: /b/", "Disallow: /api/", "Sitemap: https://vaago.online/sitemap.xml"} {
		if !strings.Contains(robots, want) {
			t.Errorf("robots.txt sem %q", want)
		}
	}
}

// A visita só conta se for um browser a pedir a página: robots, pré-visualizações e Do Not Track ficam de fora.
func TestIntegrationPageViewRecording(t *testing.T) {
	pool := testPool(t)
	slug := seed(t, pool, "active", true)
	got := make(chan string, 8)
	h := NewHandler(pool, Config{BaseDomain: "vaago.online"}, slog.Default()).WithViewRecorder(
		func(_ context.Context, s string) { got <- s },
		func(ua string) bool { return strings.Contains(strings.ToLower(ua), "bot") || ua == "" },
	)
	r := chi.NewRouter()
	r.Get("/b/{slug}", h.PageHandler())
	do := func(ua string, hdr map[string]string) {
		req := httptest.NewRequest(http.MethodGet, "/b/"+slug, nil)
		req.Header.Set("User-Agent", ua)
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("página: %d", rec.Code)
		}
	}
	do("Googlebot/2.1", nil)
	do("Mozilla/5.0 iPhone", map[string]string{"DNT": "1"})
	do("Mozilla/5.0 iPhone", map[string]string{"Sec-GPC": "1"})
	do("Mozilla/5.0 iPhone", nil)
	select {
	case s := <-got:
		if s != slug {
			t.Fatalf("slug registado: %q", s)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a visita de um browser não foi registada")
	}
	select {
	case s := <-got:
		t.Fatalf("visita a mais registada (%q): robots e opt-outs não contam", s)
	case <-time.After(300 * time.Millisecond):
	}
}
