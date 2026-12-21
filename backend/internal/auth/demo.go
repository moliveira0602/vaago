package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vaggo/backend/internal/security"
)

// Conta de demonstração de gestão. Não tem palavra-passe utilizável: o login normal nunca a aceita.
// Não existe demonstração de superadmin: expor um superadmin (mesmo só de leitura) a qualquer visitante
// mostraria os dados de todas as barbearias.
const (
	DemoBusinessEmail = "demo.gestao@vaago.demo"
	demoAdminLegacy   = "demo.admin@vaago.demo" // conta antiga, desativada no arranque
	demoSessionTTL    = 12 * time.Hour
)

// EnableDemo liga o acesso de demonstração neste serviço (DEMO_MODE=true).
func (s *Service) EnableDemo() {
	s.demoEnabled = true
	s.demoLimiter = newLoginLimiter(40, 15*time.Minute)
}

// EnsureDemoUsers cria (ou atualiza) a conta de demonstração de gestão ("manager" da barbearia indicada)
// e desativa a antiga conta de demonstração de superadmin, revogando as suas sessões.
func EnsureDemoUsers(ctx context.Context, pool *pgxpool.Pool, tenantSlug string) error {
	raw, _, err := security.GenerateToken(32)
	if err != nil {
		return err
	}
	hash, err := security.HashPassword(raw) // palavra-passe aleatória, descartada
	if err != nil {
		return err
	}
	upsert := func(email, name string, super bool) (uuid.UUID, error) {
		var id uuid.UUID
		err := pool.QueryRow(ctx, `
			INSERT INTO users (email, password_hash, full_name, is_superadmin, is_demo)
			VALUES ($1, $2, $3, $4, true)
			ON CONFLICT (email) DO UPDATE SET full_name = EXCLUDED.full_name, is_superadmin = EXCLUDED.is_superadmin,
			  is_demo = true, is_active = true
			RETURNING id`, email, hash, name, super).Scan(&id)
		return id, err
	}
	bizID, err := upsert(DemoBusinessEmail, "Demonstração · Gestão", false)
	if err != nil {
		return err
	}
	if _, err := pool.Exec(ctx, `UPDATE sessions SET revoked_at = now()
		WHERE revoked_at IS NULL AND user_id IN (SELECT id FROM users WHERE email = $1)`, demoAdminLegacy); err != nil {
		return err
	}
	if _, err := pool.Exec(ctx, `UPDATE users SET is_active = false, is_superadmin = false WHERE email = $1`, demoAdminLegacy); err != nil {
		return err
	}
	_, err = pool.Exec(ctx, `
		INSERT INTO tenant_memberships (tenant_id, user_id, role)
		SELECT id, $1, 'manager'::user_role FROM tenants WHERE slug = $2
		ON CONFLICT (tenant_id, user_id) DO UPDATE SET role = 'manager'::user_role, is_active = true`, bizID, tenantSlug)
	return err
}

// DemoStatusHandler diz ao frontend se deve mostrar o botão de demonstração.
func (s *Service) DemoStatusHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(map[string]bool{"enabled": s.demoEnabled})
	}
}

// DemoLoginHandler abre sessão na conta de demonstração de gestão ({"kind":"business"}).
func (s *Service) DemoLoginHandler() http.HandlerFunc {
	type req struct {
		Kind string `json:"kind"`
	}
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.demoEnabled {
			http.Error(w, `{"error":"demonstração indisponível"}`, http.StatusNotFound)
			return
		}
		ip := clientIP(r)
		if s.demoLimiter.blocked(ip) {
			w.Header().Set("Retry-After", "900")
			http.Error(w, `{"error":"demasiados pedidos; tente novamente dentro de 15 minutos"}`, http.StatusTooManyRequests)
			return
		}
		s.demoLimiter.fail(ip) // conta cada entrada para limitar abusos

		var body req
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&body); err != nil {
			http.Error(w, `{"error":"pedido inválido"}`, http.StatusBadRequest)
			return
		}
		if !strings.EqualFold(body.Kind, "business") {
			http.Error(w, `{"error":"tipo inválido"}`, http.StatusBadRequest)
			return
		}
		email := DemoBusinessEmail
		var userID uuid.UUID
		if err := s.pool.QueryRow(r.Context(),
			`SELECT id FROM users WHERE email = $1 AND is_demo = true AND is_active = true`, email).Scan(&userID); err != nil {
			http.Error(w, `{"error":"demonstração indisponível"}`, http.StatusNotFound)
			return
		}
		rawToken, tokenHash, err := security.GenerateToken(32)
		if err != nil {
			http.Error(w, `{"error":"erro ao iniciar sessão"}`, http.StatusInternalServerError)
			return
		}
		expiresAt := time.Now().UTC().Add(demoSessionTTL)
		if _, err := s.pool.Exec(r.Context(),
			`INSERT INTO sessions (user_id, token_hash, user_agent, expires_at) VALUES ($1, $2, $3, $4)`,
			userID, tokenHash, r.UserAgent(), expiresAt); err != nil {
			http.Error(w, `{"error":"erro ao guardar sessão"}`, http.StatusInternalServerError)
			return
		}
		http.SetCookie(w, &http.Cookie{
			Name: SessionCookieName, Value: rawToken, Path: "/", HttpOnly: true,
			Secure: s.cookieSecure, SameSite: http.SameSiteLaxMode, Expires: expiresAt,
		})
		user, err := s.loadUser(r.Context(), userID)
		if err != nil {
			http.Error(w, `{"error":"erro ao carregar utilizador"}`, http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(user)
	}
}

// DemoGuard limita o que as contas de demonstração podem alterar:
// a conta de gestão não muda a palavra-passe nem cria acessos; qualquer conta demo com superadmin é só de leitura.
func (s *Service) DemoGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, ok := UserFromContext(r.Context())
		if ok && u.IsDemo && r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
			p := r.URL.Path
			if u.IsSuperadmin || strings.HasSuffix(p, "/auth/password") || strings.HasSuffix(p, "/access") {
				http.Error(w, `{"error":"modo demonstração: esta ação não está disponível"}`, http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
