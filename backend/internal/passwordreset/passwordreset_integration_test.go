package passwordreset

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vaggo/backend/internal/mailer"
	"github.com/vaggo/backend/internal/security"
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

func newUser(t *testing.T, pool *pgxpool.Pool, active bool) (id uuid.UUID, email string) {
	t.Helper()
	hash, err := security.HashPassword("PalavraPasseAntiga-1")
	if err != nil {
		t.Fatal(err)
	}
	email = "reset-" + uuid.NewString()[:8] + "@test.local"
	if err := pool.QueryRow(context.Background(),
		`INSERT INTO users (email, password_hash, full_name, is_active) VALUES ($1, $2, 'Teste Reset', $3) RETURNING id`,
		email, hash, active).Scan(&id); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE id = $1`, id) })
	return id, email
}

func post(h http.HandlerFunc, ip, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/", bytes.NewBufferString(body))
	req.RemoteAddr = ip + ":1234"
	rec := httptest.NewRecorder()
	h(rec, req)
	return rec
}

func countResets(t *testing.T, pool *pgxpool.Pool, id uuid.UUID, onlyOpen bool) int {
	t.Helper()
	q := `SELECT count(*) FROM password_resets WHERE user_id = $1`
	if onlyOpen {
		q += ` AND used_at IS NULL`
	}
	var n int
	if err := pool.QueryRow(context.Background(), q, id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func putToken(t *testing.T, pool *pgxpool.Pool, id uuid.UUID, raw string, expires time.Time) {
	t.Helper()
	if _, err := pool.Exec(context.Background(),
		`INSERT INTO password_resets (user_id, token_hash, expires_at) VALUES ($1, $2, $3)`, id, security.HashToken(raw), expires); err != nil {
		t.Fatal(err)
	}
}

func newHandler(pool *pgxpool.Pool) *Handler {
	return NewHandler(pool, mailer.New(mailer.Config{}), "http://app.localhost", slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func TestIntegrationRequestDoesNotRevealAccounts(t *testing.T) {
	pool := testPool(t)
	h := newHandler(pool)
	id, email := newUser(t, pool, true)

	known := post(h.RequestHandler(), "10.0.0.1", `{"email":"`+email+`"}`)
	unknown := post(h.RequestHandler(), "10.0.0.2", `{"email":"ninguem-`+uuid.NewString()[:6]+`@test.local"}`)
	if known.Code != http.StatusOK || unknown.Code != http.StatusOK {
		t.Fatalf("códigos: %d / %d", known.Code, unknown.Code)
	}
	if known.Body.String() != unknown.Body.String() {
		t.Fatalf("a resposta revela se a conta existe: %q vs %q", known.Body.String(), unknown.Body.String())
	}
	deadline := time.Now().Add(5 * time.Second)
	for countResets(t, pool, id, true) != 1 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if n := countResets(t, pool, id, true); n != 1 {
		t.Fatalf("devia haver 1 token aberto, há %d", n)
	}

	// Conta inativa: mesma resposta, nenhum token.
	idOff, emailOff := newUser(t, pool, false)
	if rec := post(h.RequestHandler(), "10.0.0.3", `{"email":"`+emailOff+`"}`); rec.Code != http.StatusOK {
		t.Fatalf("inativa: %d", rec.Code)
	}
	time.Sleep(400 * time.Millisecond)
	if n := countResets(t, pool, idOff, false); n != 0 {
		t.Fatalf("conta inativa não devia receber token (%d)", n)
	}
}

func TestIntegrationNewRequestInvalidatesPreviousToken(t *testing.T) {
	pool := testPool(t)
	h := newHandler(pool)
	id, email := newUser(t, pool, true)
	putToken(t, pool, id, "token-antigo-123", time.Now().Add(time.Hour))

	post(h.RequestHandler(), "10.0.1.1", `{"email":"`+email+`"}`)
	deadline := time.Now().Add(5 * time.Second)
	for countResets(t, pool, id, false) < 2 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if n := countResets(t, pool, id, true); n != 1 {
		t.Fatalf("só o token novo devia ficar aberto, há %d", n)
	}
	rec := post(h.ConfirmHandler(), "10.0.1.2", `{"token":"token-antigo-123","password":"NovaPalavraPasse-2026"}`)
	if rec.Code != http.StatusGone {
		t.Fatalf("o token antigo devia estar invalidado: %d", rec.Code)
	}
}

func TestIntegrationConfirmResetsPasswordOnceAndRevokesSessions(t *testing.T) {
	pool := testPool(t)
	h := newHandler(pool)
	id, _ := newUser(t, pool, true)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `INSERT INTO sessions (user_id, token_hash, expires_at) VALUES ($1, $2, now() + interval '1 day')`, id, security.HashToken("sessao-1")); err != nil {
		t.Fatal(err)
	}
	putToken(t, pool, id, "token-bom-456", time.Now().Add(time.Hour))

	if rec := post(h.ConfirmHandler(), "10.0.2.1", `{"token":"token-bom-456","password":"curta"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("palavra-passe curta: %d", rec.Code)
	}
	if n := countResets(t, pool, id, true); n != 1 {
		t.Fatal("um pedido inválido não devia gastar o token")
	}

	rec := post(h.ConfirmHandler(), "10.0.2.2", `{"token":"token-bom-456","password":"NovaPalavraPasse-2026"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("redefinir: %d %s", rec.Code, rec.Body.String())
	}
	var stored string
	if err := pool.QueryRow(ctx, `SELECT password_hash FROM users WHERE id = $1`, id).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if ok, _ := security.VerifyPassword("NovaPalavraPasse-2026", stored); !ok {
		t.Fatal("a palavra-passe nova não ficou gravada")
	}
	if ok, _ := security.VerifyPassword("PalavraPasseAntiga-1", stored); ok {
		t.Fatal("a palavra-passe antiga ainda funciona")
	}
	var open int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM sessions WHERE user_id = $1 AND revoked_at IS NULL`, id).Scan(&open); err != nil || open != 0 {
		t.Fatalf("as sessões antigas deviam ter sido terminadas (%d, %v)", open, err)
	}
	if rec := post(h.ConfirmHandler(), "10.0.2.3", `{"token":"token-bom-456","password":"OutraPalavraPasse-77"}`); rec.Code != http.StatusGone {
		t.Fatalf("o token só devia servir uma vez: %d", rec.Code)
	}
}

func TestIntegrationExpiredAndUnknownTokensAreRefused(t *testing.T) {
	pool := testPool(t)
	h := newHandler(pool)
	id, _ := newUser(t, pool, true)
	putToken(t, pool, id, "token-expirado-789", time.Now().Add(-time.Minute))
	for _, tok := range []string{"token-expirado-789", "nao-existe"} {
		rec := post(h.ConfirmHandler(), "10.0.3.1", `{"token":"`+tok+`","password":"NovaPalavraPasse-2026"}`)
		if rec.Code != http.StatusGone {
			t.Fatalf("token %q: %d", tok, rec.Code)
		}
	}
}

func TestIntegrationRequestIsRateLimited(t *testing.T) {
	pool := testPool(t)
	h := newHandler(pool)
	_, email := newUser(t, pool, true)
	for i := 0; i < 3; i++ {
		if rec := post(h.RequestHandler(), "10.0.4.1", `{"email":"`+email+`"}`); rec.Code != http.StatusOK {
			t.Fatalf("pedido %d: %d", i, rec.Code)
		}
	}
	if rec := post(h.RequestHandler(), "10.0.4.1", `{"email":"`+email+`"}`); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("o 4.º pedido ao mesmo e-mail devia ser limitado: %d", rec.Code)
	}
	if rec := post(h.RequestHandler(), "10.0.4.9", `{"email":"sem-arroba"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("e-mail inválido: %d", rec.Code)
	}
}
