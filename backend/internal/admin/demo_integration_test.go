package admin

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/vaggo/backend/internal/auth"
	"github.com/vaggo/backend/internal/security"
)

func (e *adminEnv) demo(kind string) *http.Cookie {
	e.t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/auth/demo", bytes.NewBufferString(`{"kind":"`+kind+`"}`))
	rec := httptest.NewRecorder()
	e.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		e.t.Fatalf("demo %s: %d %s", kind, rec.Code, rec.Body.String())
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.SessionCookieName {
			return c
		}
	}
	e.t.Fatal("sem cookie de sessão")
	return nil
}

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

// Não existe demonstração de superadmin: qualquer visitante obteria acesso (mesmo só de leitura)
// aos dados de todas as barbearias.
func TestIntegrationNoPublicDemoSuperadmin(t *testing.T) {
	e := newAdminEnv(t)
	req := httptest.NewRequest(http.MethodPost, "/auth/demo", bytes.NewBufferString(`{"kind":"admin"}`))
	rec := httptest.NewRecorder()
	e.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("demo admin deveria ser recusada (400), obteve %d", rec.Code)
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.SessionCookieName && c.Value != "" {
			t.Fatal("não deveria ser emitida sessão")
		}
	}

	// A conta antiga, se existir ativa, é desativada no arranque e as suas sessões revogadas.
	ctx := context.Background()
	var id uuid.UUID
	if err := e.pool.QueryRow(ctx, `
		INSERT INTO users (email, password_hash, full_name, is_superadmin, is_demo)
		VALUES ('demo.admin@vaago.demo', 'x', 'legado', true, true)
		ON CONFLICT (email) DO UPDATE SET is_active = true, is_superadmin = true
		RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO sessions (user_id, token_hash, expires_at) VALUES ($1, $2, now() + interval '1 hour')`,
		id, security.HashToken("legado-"+e.unique)); err != nil {
		t.Fatal(err)
	}
	if err := auth.EnsureDemoUsers(ctx, e.pool, "admin-it-"+e.unique); err != nil {
		t.Fatal(err)
	}
	var active, super bool
	var live int
	if err := e.pool.QueryRow(ctx, `SELECT is_active, is_superadmin FROM users WHERE id = $1`, id).Scan(&active, &super); err != nil {
		t.Fatal(err)
	}
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM sessions WHERE user_id = $1 AND revoked_at IS NULL`, id).Scan(&live); err != nil {
		t.Fatal(err)
	}
	if active || super || live != 0 {
		t.Fatalf("conta demo antiga devia estar desativada: active=%v super=%v sessões vivas=%d", active, super, live)
	}
}

func TestIntegrationDemoBusinessCannotChangePassword(t *testing.T) {
	e := newAdminEnv(t)
	ck := e.demo("business")
	if c := e.status(http.MethodGet, "/business/branding", "", ck); c != http.StatusOK {
		t.Fatalf("branding demo: %d", c)
	}
	if c := e.status(http.MethodPost, "/auth/password", `{"currentPassword":"x","newPassword":"NovaPalavra2026!!"}`, ck); c != http.StatusForbidden {
		t.Fatalf("mudar palavra-passe em demo deveria ser 403, obteve %d", c)
	}
	// o login normal nunca aceita contas demo
	if c := e.status(http.MethodPost, "/auth/login", `{"email":"`+auth.DemoBusinessEmail+`","password":"qualquer-coisa-123"}`, nil); c != http.StatusUnauthorized {
		t.Fatalf("login normal numa conta demo deveria ser 401, obteve %d", c)
	}
	if c := e.status(http.MethodPost, "/auth/demo", `{"kind":"outro"}`, nil); c != http.StatusBadRequest {
		t.Fatalf("tipo inválido deveria ser 400, obteve %d", c)
	}
}
