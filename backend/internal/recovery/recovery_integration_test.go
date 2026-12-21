package recovery

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vaggo/backend/internal/tenants"
)

type captureSender struct {
	mu   sync.Mutex
	sent []struct{ to, msg string }
}

func (c *captureSender) SendSMS(_ context.Context, to, msg string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sent = append(c.sent, struct{ to, msg string }{to, msg})
	return nil
}

func (c *captureSender) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.sent)
}

var codeInMessage = regexp.MustCompile(`\b(\d{6})\b`)

func (c *captureSender) lastCode(t *testing.T) string {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.sent) == 0 {
		t.Fatal("nenhum SMS enviado")
	}
	m := codeInMessage.FindStringSubmatch(c.sent[len(c.sent)-1].msg)
	if m == nil {
		t.Fatal("SMS sem código")
	}
	return m[1]
}

type env struct {
	t      *testing.T
	pool   *pgxpool.Pool
	router http.Handler
	sms    *captureSender
	slug   string
	tenant uuid.UUID
	phone  string
	ref    string
}

func newEnv(t *testing.T) *env {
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

	e := &env{t: t, pool: pool, sms: &captureSender{}, tenant: uuid.New()}
	unique := strings.ReplaceAll(e.tenant.String(), "-", "")[:12]
	e.slug = "rec-it-" + unique
	e.phone = "+3519" + unique[:8]
	for _, c := range e.phone[1:] {
		if c < '0' || c > '9' { // garante só dígitos
			e.phone = "+351912345678"
			break
		}
	}
	e.ref = "REC-" + unique
	customer, pro := uuid.New(), uuid.New()
	fixtures := []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO tenants (id, slug, name, status) VALUES ($1, $2, 'Barbearia recuperação', 'active')`, []any{e.tenant, e.slug}},
		{`INSERT INTO professionals (id, tenant_id, name) VALUES ($1, $2, 'Barbeiro')`, []any{pro, e.tenant}},
		{`INSERT INTO customers (id, tenant_id, full_name, phone_e164) VALUES ($1, $2, 'Cliente', $3)`, []any{customer, e.tenant, e.phone}},
		{`INSERT INTO bookings (tenant_id, customer_id, professional_id, reference_code, starts_at, ends_at, total_duration_minutes, total_price_cents)
		  VALUES ($1, $2, $3, $4, now() + interval '2 days', now() + interval '2 days 30 minutes', 30, 1500)`, []any{e.tenant, customer, pro, e.ref}},
	}
	for _, f := range fixtures {
		if _, err := pool.Exec(context.Background(), f.sql, f.args...); err != nil {
			t.Fatalf("fixture: %v", err)
		}
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM tenants WHERE id = $1`, e.tenant) })

	h := NewHandler(pool, e.sms, slog.New(slog.NewTextHandler(io.Discard, nil)))
	r := chi.NewRouter()
	r.Use(tenants.TenantMiddleware(tenants.NewRepository(pool), "localhost", true))
	r.Post("/public/recovery/request", h.RequestHandler())
	r.Post("/public/recovery/verify", h.VerifyHandler())
	e.router = r
	return e
}

func (e *env) post(path string, body any) *httptest.ResponseRecorder {
	e.t.Helper()
	var buf bytes.Buffer
	_ = json.NewEncoder(&buf).Encode(body)
	req := httptest.NewRequest(http.MethodPost, path, &buf)
	req.Header.Set("X-Tenant-Slug", e.slug)
	req.RemoteAddr = "192.0.2." + "10:5555"
	rec := httptest.NewRecorder()
	e.router.ServeHTTP(rec, req)
	return rec
}

func TestIntegrationRecoveryHappyPath(t *testing.T) {
	e := newEnv(t)
	rec := e.post("/public/recovery/request", map[string]string{"phone": e.phone})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("pedido: %d %s", rec.Code, rec.Body.String())
	}
	if e.sms.count() != 1 {
		t.Fatalf("esperado 1 SMS, enviados %d", e.sms.count())
	}
	code := e.sms.lastCode(t)

	rec = e.post("/public/recovery/verify", map[string]string{"phone": e.phone, "code": code})
	if rec.Code != http.StatusOK {
		t.Fatalf("verificação: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		ReferenceCode string    `json:"referenceCode"`
		AccessToken   string    `json:"accessToken"`
		StartsAt      time.Time `json:"startsAt"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.ReferenceCode != e.ref || out.AccessToken == "" {
		t.Fatalf("resposta inesperada: %s", rec.Body.String())
	}

	// O código é de uso único.
	if rec = e.post("/public/recovery/verify", map[string]string{"phone": e.phone, "code": code}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("reutilização: esperado 401, obtido %d", rec.Code)
	}
}

func TestIntegrationRecoveryDoesNotRevealUnknownPhone(t *testing.T) {
	e := newEnv(t)
	known := e.post("/public/recovery/request", map[string]string{"phone": e.phone})
	unknown := e.post("/public/recovery/request", map[string]string{"phone": "+351900000000"})
	if known.Code != http.StatusAccepted || unknown.Code != http.StatusAccepted || known.Body.String() != unknown.Body.String() {
		t.Fatalf("respostas devem ser idênticas: %d %q vs %d %q", known.Code, known.Body.String(), unknown.Code, unknown.Body.String())
	}
	if e.sms.count() != 1 {
		t.Fatalf("só o número com marcação deve receber SMS, enviados %d", e.sms.count())
	}
}

func TestIntegrationRecoveryRejectsBadInput(t *testing.T) {
	e := newEnv(t)
	for _, phone := range []string{"", "912345678", "+35", "+351abc", "+3519123456789012345"} {
		if rec := e.post("/public/recovery/request", map[string]string{"phone": phone}); rec.Code != http.StatusBadRequest {
			t.Errorf("telefone %q: esperado 400, obtido %d", phone, rec.Code)
		}
	}
	if rec := e.post("/public/recovery/verify", map[string]string{"phone": e.phone, "code": "12"}); rec.Code != http.StatusBadRequest {
		t.Errorf("código curto: esperado 400, obtido %d", rec.Code)
	}
}

func TestIntegrationRecoveryLocksAfterWrongAttempts(t *testing.T) {
	e := newEnv(t)
	e.post("/public/recovery/request", map[string]string{"phone": e.phone})
	good := e.sms.lastCode(t)
	wrong := "000000"
	if good == wrong {
		wrong = "111111"
	}
	for i := 0; i < maxAttempts; i++ {
		if rec := e.post("/public/recovery/verify", map[string]string{"phone": e.phone, "code": wrong}); rec.Code != http.StatusUnauthorized {
			t.Fatalf("tentativa %d: esperado 401, obtido %d", i, rec.Code)
		}
	}
	// Depois de 5 falhas o código certo já não funciona.
	if rec := e.post("/public/recovery/verify", map[string]string{"phone": e.phone, "code": good}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("código bloqueado: esperado 401, obtido %d", rec.Code)
	}
}

func TestIntegrationRecoveryExpiredAndRateLimited(t *testing.T) {
	e := newEnv(t)
	e.post("/public/recovery/request", map[string]string{"phone": e.phone})
	code := e.sms.lastCode(t)
	if _, err := e.pool.Exec(context.Background(), `UPDATE phone_recovery_codes SET expires_at = now() - interval '1 minute' WHERE tenant_id = $1`, e.tenant); err != nil {
		t.Fatal(err)
	}
	if rec := e.post("/public/recovery/verify", map[string]string{"phone": e.phone, "code": code}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expirado: esperado 401, obtido %d", rec.Code)
	}

	// No máximo 3 SMS por telemóvel na janela (o 1.º já foi enviado).
	for i := 0; i < 5; i++ {
		e.post("/public/recovery/request", map[string]string{"phone": e.phone})
	}
	if e.sms.count() != maxPerPhone {
		t.Fatalf("esperado %d SMS no máximo, enviados %d", maxPerPhone, e.sms.count())
	}
}

func TestIntegrationRecoveryIsTenantScoped(t *testing.T) {
	e := newEnv(t)
	e.post("/public/recovery/request", map[string]string{"phone": e.phone})
	code := e.sms.lastCode(t)

	otherTenant := uuid.New()
	otherSlug := "rec-other-" + strings.ReplaceAll(otherTenant.String(), "-", "")[:8]
	if _, err := e.pool.Exec(context.Background(), `INSERT INTO tenants (id, slug, name, status) VALUES ($1, $2, 'Outra', 'active')`, otherTenant, otherSlug); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = e.pool.Exec(context.Background(), `DELETE FROM tenants WHERE id = $1`, otherTenant) })

	body, _ := json.Marshal(map[string]string{"phone": e.phone, "code": code})
	req := httptest.NewRequest(http.MethodPost, "/public/recovery/verify", bytes.NewReader(body))
	req.Header.Set("X-Tenant-Slug", otherSlug)
	req.RemoteAddr = "192.0.2.11:5555"
	rec := httptest.NewRecorder()
	e.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("código de outro estabelecimento: esperado 401, obtido %d", rec.Code)
	}
}
