package business

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vaggo/backend/internal/auth"
	"github.com/vaggo/backend/internal/mailer"
	"github.com/vaggo/backend/internal/onboarding"
	"github.com/vaggo/backend/internal/publicpage"
)

func onboardingPool(t *testing.T) *pgxpool.Pool {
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

// TestIntegrationSelfSignupAndOnboarding percorre o caminho real: registo → onboarding → publicação.
func TestIntegrationSelfSignupAndOnboarding(t *testing.T) {
	pool := onboardingPool(t)
	ctx := context.Background()
	authSvc := auth.NewService(pool, false)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	signup := onboarding.NewSignup(pool, authSvc, mailer.New(mailer.Config{}), "", "localhost", logger)
	h := NewHandler(pool, NewSSEBroker()).WithPublicPages(publicpage.Config{BaseDomain: "localhost"})

	router := chi.NewRouter()
	router.Get("/public/signup/status", signup.StatusHandler())
	router.Get("/public/signup/available", signup.AvailableHandler())
	router.Post("/public/signup", signup.SignupHandler())
	router.Post("/auth/login", authSvc.LoginHandler())
	router.Group(func(r chi.Router) {
		r.Use(authSvc.RequireAuth)
		r.Get("/auth/me", authSvc.MeHandler())
		r.Get("/business/onboarding", h.GetOnboardingHandler())
		r.Post("/business/onboarding/publish", h.PublishHandler())
		r.Post("/business/onboarding/shared", h.MarkSharedHandler())
		r.Post("/business/onboarding/dismiss", h.DismissOnboardingHandler())
		r.Put("/business/establishment", h.UpdateEstablishmentHandler())
	})
	call := func(cookie *http.Cookie, method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req.RemoteAddr = "203.0.113.7:4000"
		if cookie != nil {
			req.AddCookie(cookie)
		}
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		return res
	}

	// Estado inicial do interruptor global; restaura no fim (a base é partilhada com outros testes).
	var was bool
	if err := pool.QueryRow(ctx, `SELECT enabled_globally FROM feature_flags WHERE key = 'self_signup'`).Scan(&was); err != nil {
		t.Fatalf("flag self_signup em falta (migração 000016?): %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `UPDATE feature_flags SET enabled_globally = $1 WHERE key = 'self_signup'`, was)
	})
	setFlag := func(on bool) {
		if _, err := pool.Exec(ctx, `UPDATE feature_flags SET enabled_globally = $1 WHERE key = 'self_signup'`, on); err != nil {
			t.Fatal(err)
		}
	}

	uniq := strings.ReplaceAll(uuid.NewString(), "-", "")[:10]
	slug, email := "onb-"+uniq, "dono-"+uniq+"@test.local"
	body := func(m map[string]any) string { b, _ := json.Marshal(m); return string(b) }
	good := map[string]any{"name": "Barbearia " + uniq, "slug": slug, "ownerName": "Dona Teste", "email": email, "password": "PalavraPasse2026!", "acceptTerms": true}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM users WHERE email = $1`, email)
		_, _ = pool.Exec(ctx, `DELETE FROM tenants WHERE slug = $1`, slug)
	})

	// 1. Desligado por defeito: nada é criado.
	setFlag(false)
	if res := call(nil, http.MethodPost, "/public/signup", body(good)); res.Code != http.StatusNotFound {
		t.Fatalf("registo com o interruptor desligado: %d", res.Code)
	}
	if res := call(nil, http.MethodGet, "/public/signup/status", ""); !strings.Contains(res.Body.String(), `"enabled":false`) {
		t.Fatalf("status desligado: %s", res.Body.String())
	}
	setFlag(true)

	// 2. Validações e proteções.
	for name, mut := range map[string]map[string]any{
		"termos":     {"acceptTerms": false},
		"password":   {"password": "curta"},
		"email":      {"email": "sem-arroba"},
		"reservado":  {"slug": "admin"},
		"slug mau":   {"slug": "Mau_Slug"},
		"nome vazio": {"name": " "},
	} {
		req := map[string]any{}
		for k, v := range good {
			req[k] = v
		}
		for k, v := range mut {
			req[k] = v
		}
		if res := call(nil, http.MethodPost, "/public/signup", body(req)); res.Code != http.StatusBadRequest {
			t.Errorf("%s: esperado 400, obtido %d", name, res.Code)
		}
	}
	honey := map[string]any{"website": "http://spam"}
	for k, v := range good {
		honey[k] = v
	}
	if res := call(nil, http.MethodPost, "/public/signup", body(honey)); res.Code != http.StatusCreated {
		t.Fatalf("honeypot deve responder como sucesso: %d", res.Code)
	}
	var n int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM tenants WHERE slug = $1`, slug).Scan(&n)
	if n != 0 {
		t.Fatal("o campo-isco não pode criar barbearias")
	}

	// 3. Registo real: tenant em onboarding, trial Solo, dono com sessão.
	res := call(nil, http.MethodPost, "/public/signup", body(good))
	if res.Code != http.StatusCreated || len(res.Result().Cookies()) == 0 {
		t.Fatalf("registo: %d %s", res.Code, res.Body.String())
	}
	cookie := res.Result().Cookies()[0]
	var status, plan, subStatus string
	var trialDays float64
	if err := pool.QueryRow(ctx, `SELECT t.status::text, s.plan_key, s.status, EXTRACT(EPOCH FROM (s.trial_ends_at - now())) / 86400
		FROM tenants t JOIN tenant_subscriptions s ON s.tenant_id = t.id WHERE t.slug = $1`, slug).Scan(&status, &plan, &subStatus, &trialDays); err != nil {
		t.Fatalf("estado inicial não encontrado: %v", err)
	}
	if status != "onboarding" || plan != "solo" || subStatus != "trialing" || trialDays < 29 || trialDays > 30 {
		t.Fatalf("estado inicial: %s/%s/%s, trial %.1f dias", status, plan, subStatus, trialDays)
	}
	var terms *string
	_ = pool.QueryRow(ctx, `SELECT o.terms_version FROM tenant_onboarding o JOIN tenants t ON t.id = o.tenant_id WHERE t.slug = $1`, slug).Scan(&terms)
	if terms == nil || *terms != onboarding.TermsVersion {
		t.Fatalf("consentimento não registado: %v", terms)
	}
	if res := call(cookie, http.MethodGet, "/auth/me", ""); res.Code != http.StatusOK || !strings.Contains(res.Body.String(), slug) {
		t.Fatalf("o dono tem de ver a barbearia em onboarding: %d %s", res.Code, res.Body.String())
	}
	// Duplicados: mesmo endereço ou mesmo e-mail.
	if res := call(nil, http.MethodPost, "/public/signup", body(good)); res.Code != http.StatusConflict {
		t.Fatalf("registo duplicado: %d", res.Code)
	}
	if res := call(nil, http.MethodGet, "/public/signup/available?slug="+slug, ""); !strings.Contains(res.Body.String(), `"available":false`) {
		t.Fatalf("disponibilidade: %s", res.Body.String())
	}
	if res := call(nil, http.MethodGet, "/public/signup/available?slug=livre-"+uniq, ""); !strings.Contains(res.Body.String(), `"available":true`) {
		t.Fatalf("disponibilidade livre: %s", res.Body.String())
	}
	// A palavra-passe escolhida permite entrar (a sessão do registo e o login coincidem).
	if res := call(nil, http.MethodPost, "/auth/login", body(map[string]any{"email": email, "password": "PalavraPasse2026!"})); res.Code != http.StatusOK {
		t.Fatalf("login após registo: %d", res.Code)
	}

	// 4. Onboarding: só "criar conta" está feito; publicar é recusado no servidor.
	type stepsResp struct {
		Steps []struct {
			Key     string
			Done    bool
			Blocked string
		}
		Done, Total, Percent int
		CoreDone, Complete   bool
		TenantStatus         string
	}
	get := func() stepsResp {
		t.Helper()
		res := call(cookie, http.MethodGet, "/business/onboarding", "")
		var st stepsResp
		if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &st) != nil {
			t.Fatalf("onboarding: %d %s", res.Code, res.Body.String())
		}
		return st
	}
	done := func(st stepsResp, key string) bool {
		for _, s := range st.Steps {
			if s.Key == key {
				return s.Done
			}
		}
		t.Fatalf("passo %s em falta", key)
		return false
	}
	st := get()
	if st.Total != 8 || st.Done != 1 || st.CoreDone || !done(st, "account") || done(st, "establishment") {
		t.Fatalf("estado inicial do onboarding: %+v", st)
	}
	if res := call(cookie, http.MethodPost, "/business/onboarding/publish", ""); res.Code != http.StatusConflict || !strings.Contains(res.Body.String(), "setup_incomplete") {
		t.Fatalf("publicar sem configurar: %d %s", res.Code, res.Body.String())
	}

	// Estabelecimento: validação no servidor e normalização do telefone.
	for _, bad := range []string{
		`{"phone":"123","address":"Rua do Ouro 10","city":"Lisboa"}`,
		`{"phone":"912345678","address":"","city":"Lisboa"}`,
		`{"phone":"912345678","address":"Rua do Ouro 10","city":"Lisboa","postalCode":"1100"}`,
	} {
		if res := call(cookie, http.MethodPut, "/business/establishment", bad); res.Code != http.StatusBadRequest {
			t.Errorf("estabelecimento inválido aceite: %s → %d", bad, res.Code)
		}
	}
	if res := call(cookie, http.MethodPut, "/business/establishment", `{"phone":"912 345 678","address":"Rua do Ouro 10","city":"Lisboa","postalCode":"1100-060"}`); res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "+351912345678") {
		t.Fatalf("guardar estabelecimento: %d %s", res.Code, res.Body.String())
	}
	st = get()
	if !done(st, "establishment") || st.CoreDone {
		t.Fatalf("depois do estabelecimento: %+v", st)
	}

	// Serviços, profissionais e horários: o progresso vem dos dados reais.
	var tenantID, proID uuid.UUID
	_ = pool.QueryRow(ctx, `SELECT id FROM tenants WHERE slug = $1`, slug).Scan(&tenantID)
	proID = uuid.New()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO services (tenant_id, name, duration_minutes, price_cents) VALUES ($1, 'Corte', 30, 1500)`, []any{tenantID}},
		{`INSERT INTO professionals (id, tenant_id, name) VALUES ($1, $2, 'João')`, []any{proID, tenantID}},
	} {
		if _, err := pool.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	if st = get(); !done(st, "services") || !done(st, "professionals") || done(st, "hours") || st.CoreDone {
		t.Fatalf("sem horários ainda: %+v", st)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO working_hours (tenant_id, professional_id, day_of_week, start_time, end_time) VALUES ($1, $2, 1, '09:00', '18:00')`, tenantID, proID); err != nil {
		t.Fatal(err)
	}
	if st = get(); !st.CoreDone || st.Complete || st.Done != 5 {
		t.Fatalf("configuração inicial completa: %+v", st)
	}

	// 5. Publicar (em localhost o endereço de marcações conta como pronto) e idempotência.
	if res := call(cookie, http.MethodPost, "/business/onboarding/publish", ""); res.Code != http.StatusOK {
		t.Fatalf("publicar: %d %s", res.Code, res.Body.String())
	}
	_ = pool.QueryRow(ctx, `SELECT status::text FROM tenants WHERE id = $1`, tenantID).Scan(&status)
	if status != "active" {
		t.Fatalf("estado depois de publicar: %s", status)
	}
	if res := call(cookie, http.MethodPost, "/business/onboarding/publish", ""); res.Code != http.StatusOK {
		t.Fatalf("publicar duas vezes: %d", res.Code)
	}
	var audited int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM audit_logs WHERE tenant_id = $1 AND action IN ('tenant.self_signup','tenant.published','tenant.establishment_updated')`, tenantID).Scan(&audited)
	if audited != 3 {
		t.Fatalf("auditoria: %d registos", audited)
	}

	// 6. Partilha, primeira marcação e esconder o cartão.
	if res := call(cookie, http.MethodPost, "/business/onboarding/shared", ""); res.Code != http.StatusNoContent {
		t.Fatalf("marcar partilha: %d", res.Code)
	}
	if st = get(); !done(st, "publish") || !done(st, "share") || done(st, "first_booking") || st.Done != 7 {
		t.Fatalf("depois de publicar e partilhar: %+v", st)
	}
	if res := call(cookie, http.MethodPost, "/business/onboarding/dismiss", ""); res.Code != http.StatusNoContent {
		t.Fatalf("esconder: %d", res.Code)
	}
	if !strings.Contains(call(cookie, http.MethodGet, "/business/onboarding", "").Body.String(), `"dismissed":true`) {
		t.Fatal("o cartão devia ficar escondido")
	}

	// 7. Sem sessão não há acesso.
	for _, p := range []string{"/business/onboarding"} {
		if res := call(nil, http.MethodGet, p, ""); res.Code != http.StatusUnauthorized {
			t.Errorf("%s sem sessão: %d", p, res.Code)
		}
	}
}

// TestIntegrationSignupRateLimit: a 6.ª tentativa a partir do mesmo IP é recusada.
func TestIntegrationSignupRateLimit(t *testing.T) {
	pool := onboardingPool(t)
	ctx := context.Background()
	var was bool
	if err := pool.QueryRow(ctx, `SELECT enabled_globally FROM feature_flags WHERE key = 'self_signup'`).Scan(&was); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `UPDATE feature_flags SET enabled_globally = $1 WHERE key = 'self_signup'`, was)
	})
	_, _ = pool.Exec(ctx, `UPDATE feature_flags SET enabled_globally = true WHERE key = 'self_signup'`)

	signup := onboarding.NewSignup(pool, auth.NewService(pool, false), mailer.New(mailer.Config{}), "", "localhost", slog.New(slog.NewTextHandler(io.Discard, nil)))
	h := signup.SignupHandler()
	uniq := strings.ReplaceAll(uuid.NewString(), "-", "")[:8]
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM users WHERE email LIKE $1`, "rl-"+uniq+"-%")
		_, _ = pool.Exec(ctx, `DELETE FROM tenants WHERE slug LIKE $1`, "rl-"+uniq+"-%")
	})
	send := func(body string) int {
		req := httptest.NewRequest(http.MethodPost, "/public/signup", strings.NewReader(body))
		req.RemoteAddr = "198.51.100.9:1234"
		res := httptest.NewRecorder()
		h(res, req)
		return res.Code
	}
	// Pedidos inválidos não gastam quota: quem corrige gralhas não fica bloqueado.
	for i := 0; i < 8; i++ {
		if c := send(`{"name":"X","slug":"admin","ownerName":"Y","email":"a@b.pt","password":"curta","acceptTerms":true}`); c != http.StatusBadRequest {
			t.Fatalf("pedido inválido %d: %d", i, c)
		}
	}
	codes := []int{}
	for i := 0; i < 6; i++ {
		n := string(rune('a' + i))
		codes = append(codes, send(`{"name":"Barbearia","slug":"rl-`+uniq+`-`+n+`","ownerName":"Dono","email":"rl-`+uniq+`-`+n+`@test.local","password":"PalavraPasse2026!","acceptTerms":true}`))
	}
	if codes[4] != http.StatusCreated || codes[5] != http.StatusTooManyRequests {
		t.Fatalf("limite por IP: %v", codes)
	}
}
