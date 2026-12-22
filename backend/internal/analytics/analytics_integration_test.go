package analytics

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vaggo/backend/internal/tenants"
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

func seedTenant(t *testing.T, pool *pgxpool.Pool) *tenants.Tenant {
	t.Helper()
	id := uuid.New()
	slug := "an-" + strings.ReplaceAll(id.String()[:8], "-", "")
	if _, err := pool.Exec(context.Background(), `INSERT INTO tenants (id, slug, name, status) VALUES ($1,$2,$3,'active')`, id, slug, "Barbearia "+slug); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM tenants WHERE id = $1`, id) })
	return &tenants.Tenant{ID: id, Slug: slug, Name: slug}
}

func post(h http.HandlerFunc, tenant *tenants.Tenant, body string, hdr map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/public/analytics", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "203.0.113.7:4000"
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	if tenant != nil {
		req = req.WithContext(tenants.ContextWithTenant(req.Context(), tenant))
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func count(t *testing.T, pool *pgxpool.Pool, where string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM analytics_events WHERE `+where, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestBuildValidation(t *testing.T) {
	tid := uuid.New()
	flow := uuid.NewString()
	one, seven, big := 1, 7, 90000
	cases := []struct {
		name     string
		p        payload
		tenant   *uuid.UUID
		platform bool
		ok       bool
	}{
		{"etapa válida", payload{Name: "booking_step", Step: &one, FlowID: flow}, &tid, false, true},
		{"etapa fora do intervalo", payload{Name: "booking_step", Step: &seven, FlowID: flow}, &tid, false, false},
		{"etapa sem fluxo", payload{Name: "booking_step", Step: &one}, &tid, false, false},
		{"etapa sem número", payload{Name: "booking_step", FlowID: flow}, &tid, false, false},
		{"fluxo não é uuid", payload{Name: "booking_step", Step: &one, FlowID: "joao@example.com"}, &tid, false, false},
		{"concluída com duração", payload{Name: "booking_done", FlowID: flow, DurationS: &one}, &tid, false, true},
		{"concluída com duração absurda", payload{Name: "booking_done", FlowID: flow, DurationS: &big}, &tid, false, false},
		{"evento desconhecido", payload{Name: "click_everything"}, &tid, false, false},
		{"page_view não vem do cliente", payload{Name: "page_view"}, &tid, false, false},
		{"app de marcação sem barbearia", payload{Name: "install_shown"}, nil, false, false},
		{"plataforma: instalação", payload{Name: "install_shown", App: "business"}, nil, true, true},
		{"plataforma: app errada", payload{Name: "install_shown", App: "customer"}, nil, true, false},
		{"plataforma: funil não é permitido", payload{Name: "booking_step", App: "business", Step: &one, FlowID: flow}, nil, true, false},
		{"plataforma desconhecida", payload{Name: "install_shown", Platform: "toaster"}, &tid, false, false},
		{"origem desconhecida", payload{Name: "booking_step", Step: &one, FlowID: flow, Source: "joao"}, &tid, false, false},
	}
	for _, c := range cases {
		_, err := build(c.p, c.tenant, c.platform)
		if (err == nil) != c.ok {
			t.Errorf("%s: erro=%v, esperado ok=%v", c.name, err, c.ok)
		}
	}
	// Em eventos simples nada de extra é guardado, mesmo que o cliente o envie.
	e, err := build(payload{Name: "install_shown", FlowID: flow, Source: "page", Platform: "ios"}, &tid, false)
	if err != nil || e.FlowID != nil || e.Source != "" || e.Platform != "ios" {
		t.Errorf("campos a mais deviam ser descartados: %+v %v", e, err)
	}
}

func TestIsBot(t *testing.T) {
	for _, ua := range []string{"", "Googlebot/2.1", "WhatsApp/2.23", "facebookexternalhit/1.1", "curl/8.0", "Mozilla/5.0 HeadlessChrome", "Slackbot-LinkExpanding"} {
		if !IsBot(ua) {
			t.Errorf("%q devia ser tratado como robot", ua)
		}
	}
	if IsBot("Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 Safari/604.1") {
		t.Error("um iPhone não é um robot")
	}
}

func TestLimiterWindow(t *testing.T) {
	now := time.Now()
	l := newLimiter(3, time.Minute)
	l.nowFunc = func() time.Time { return now }
	for i := 0; i < 3; i++ {
		if !l.allow("a") {
			t.Fatalf("pedido %d devia passar", i)
		}
	}
	if l.allow("a") {
		t.Fatal("o 4.º pedido devia ser recusado")
	}
	if !l.allow("b") {
		t.Fatal("outro IP não deve ser afetado")
	}
	now = now.Add(61 * time.Second)
	if !l.allow("a") {
		t.Fatal("depois da janela volta a passar")
	}
}

func TestIntegrationIngestAndPrivacy(t *testing.T) {
	pool := testPool(t)
	h := NewHandler(NewStore(pool))
	tn := seedTenant(t, pool)
	flow := uuid.NewString()

	// Eventos válidos ficam ligados à barbearia do domínio, não a algo que o cliente diga.
	for _, body := range []string{
		`{"name":"booking_step","step":1,"flowId":"` + flow + `","source":"page","platform":"ios"}`,
		`{"name":"booking_step","step":2,"flowId":"` + flow + `","source":"page"}`,
		`{"name":"booking_done","flowId":"` + flow + `","durationS":95,"source":"page"}`,
		`{"name":"install_shown","platform":"android"}`,
	} {
		if rec := post(h.TenantHandler(), tn, body, nil); rec.Code != http.StatusNoContent {
			t.Fatalf("%s → %d %s", body, rec.Code, rec.Body.String())
		}
	}
	if n := count(t, pool, `tenant_id = $1`, tn.ID); n != 4 {
		t.Fatalf("eventos gravados: %d", n)
	}
	if n := count(t, pool, `tenant_id = $1 AND name = 'booking_done' AND duration_s = 95 AND source = 'page' AND app = 'customer'`, tn.ID); n != 1 {
		t.Fatalf("booking_done: %d", n)
	}
	// Mesmo que o corpo traga um tenant ou app diferentes, ignora-se.
	spoof := `{"name":"install_shown","app":"business","tenantId":"` + uuid.NewString() + `"}`
	if rec := post(h.TenantHandler(), tn, spoof, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("spoof: %d", rec.Code)
	}
	if n := count(t, pool, `tenant_id = $1 AND app = 'customer' AND name = 'install_shown'`, tn.ID); n != 2 {
		t.Fatalf("o evento devia ficar na barbearia do domínio: %d", n)
	}

	// Do Not Track e Global Privacy Control: responde 204 mas não grava nada.
	before := count(t, pool, `tenant_id = $1`, tn.ID)
	for _, hdr := range []map[string]string{{"DNT": "1"}, {"Sec-GPC": "1"}} {
		if rec := post(h.TenantHandler(), tn, `{"name":"install_shown"}`, hdr); rec.Code != http.StatusNoContent {
			t.Fatalf("opt-out: %d", rec.Code)
		}
	}
	if after := count(t, pool, `tenant_id = $1`, tn.ID); after != before {
		t.Fatalf("o opt-out gravou %d eventos", after-before)
	}

	// Pedidos inválidos e sem barbearia.
	for _, body := range []string{`{`, `{"name":"x"}`, `{"name":"booking_step","step":9,"flowId":"` + flow + `"}`, `{"name":"page_view"}`} {
		if rec := post(h.TenantHandler(), tn, body, nil); rec.Code != http.StatusBadRequest {
			t.Errorf("%s → %d, esperado 400", body, rec.Code)
		}
	}
	if rec := post(h.TenantHandler(), nil, `{"name":"install_shown"}`, nil); rec.Code != http.StatusBadRequest {
		t.Errorf("sem barbearia: %d", rec.Code)
	}
	big := `{"name":"install_shown","platform":"` + strings.Repeat("x", 2000) + `"}`
	if rec := post(h.TenantHandler(), tn, big, nil); rec.Code != http.StatusBadRequest {
		t.Errorf("corpo grande: %d", rec.Code)
	}

	// Gestão: só eventos de instalação e push, sem barbearia.
	if rec := post(h.PlatformHandler(), nil, `{"name":"push_enabled","app":"business","platform":"ios"}`, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("plataforma: %d", rec.Code)
	}
	if rec := post(h.PlatformHandler(), nil, `{"name":"booking_done","app":"business"}`, nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("plataforma não aceita funil: %d", rec.Code)
	}
	if n := count(t, pool, `tenant_id IS NULL AND app = 'business' AND name = 'push_enabled' AND platform = 'ios'`); n < 1 {
		t.Fatal("evento da plataforma não gravado")
	}

	// Limite por IP: o 121.º pedido no mesmo minuto é recusado.
	lim := NewHandler(NewStore(pool))
	var last int
	for i := 0; i < 125; i++ {
		last = post(lim.TenantHandler(), tn, `{"name":"install_dismissed"}`, nil).Code
		if last == http.StatusTooManyRequests {
			if i != 120 {
				t.Fatalf("limite aplicado no pedido %d, esperado 121.º", i+1)
			}
			break
		}
	}
	if last != http.StatusTooManyRequests {
		t.Fatal("o limite por IP não foi aplicado")
	}
}

// A tabela não tem nenhuma coluna capaz de identificar uma pessoa. Este teste falha se alguém a acrescentar.
func TestIntegrationSchemaHasNoPersonalColumns(t *testing.T) {
	pool := testPool(t)
	rows, err := pool.Query(context.Background(), `SELECT column_name FROM information_schema.columns WHERE table_name = 'analytics_events' ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	allowed := map[string]bool{"id": true, "occurred_at": true, "tenant_id": true, "app": true, "name": true, "step": true, "flow_id": true, "duration_s": true, "platform": true, "source": true}
	for rows.Next() {
		var c string
		_ = rows.Scan(&c)
		if !allowed[c] {
			t.Errorf("coluna inesperada em analytics_events: %q (a tabela não pode guardar dados pessoais)", c)
		}
	}
}

func TestIntegrationRetentionAndPageViews(t *testing.T) {
	pool := testPool(t)
	st := NewStore(pool)
	tn := seedTenant(t, pool)
	ctx := context.Background()
	for _, days := range []int{10, RetentionDays + 5} {
		if _, err := pool.Exec(ctx, `INSERT INTO analytics_events (tenant_id, app, name, occurred_at) VALUES ($1,'customer','install_shown', now() - make_interval(days => $2))`, tn.ID, days); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.Purge(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	if n := count(t, pool, `tenant_id = $1`, tn.ID); n != 1 {
		t.Fatalf("após a limpeza devia sobrar 1 evento, sobraram %d", n)
	}
	// Visita à página: só conta para barbearias ativas.
	if err := st.RecordPageView(ctx, tn.Slug); err != nil {
		t.Fatal(err)
	}
	if err := st.RecordPageView(ctx, "nao-existe-"+tn.Slug); err != nil {
		t.Fatal(err)
	}
	if n := count(t, pool, `tenant_id = $1 AND name = 'page_view' AND app = 'public_page'`, tn.ID); n != 1 {
		t.Fatalf("visitas: %d", n)
	}
	if _, err := pool.Exec(ctx, `UPDATE tenants SET status = 'suspended' WHERE id = $1`, tn.ID); err != nil {
		t.Fatal(err)
	}
	_ = st.RecordPageView(ctx, tn.Slug)
	if n := count(t, pool, `tenant_id = $1 AND name = 'page_view'`, tn.ID); n != 1 {
		t.Fatalf("barbearia suspensa não conta visitas: %d", n)
	}
}
