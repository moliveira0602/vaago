package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vaggo/backend/internal/security"
)

const SessionCookieName = "vaggo_session"

type contextKey string

const userContextKey contextKey = "auth_user"

type Membership struct {
	TenantID       uuid.UUID  `json:"tenantId"`
	TenantSlug     string     `json:"tenantSlug"`
	TenantName     string     `json:"tenantName"`
	Role           string     `json:"role"`
	ProfessionalID *uuid.UUID `json:"professionalId,omitempty"`
}

type User struct {
	ID           uuid.UUID    `json:"id"`
	Email        string       `json:"email"`
	FullName     string       `json:"fullName"`
	IsSuperadmin bool         `json:"isSuperadmin"`
	IsDemo       bool         `json:"isDemo"`
	Memberships  []Membership `json:"memberships"`
}

type Service struct {
	pool         *pgxpool.Pool
	cookieSecure bool
	limiter      *loginLimiter
	// accountLimiter limita falhas por conta, independentemente do IP: RealIP confia em cabeçalhos
	// X-Forwarded-For enviados pelo cliente, pelo que o limite por IP sozinho pode ser contornado.
	accountLimiter *loginLimiter
	demoEnabled    bool
	demoLimiter    *loginLimiter
}

func NewService(pool *pgxpool.Pool, cookieSecure bool) *Service {
	return &Service{pool: pool, cookieSecure: cookieSecure, limiter: newLoginLimiter(5, 15*time.Minute), accountLimiter: newLoginLimiter(25, 15*time.Minute)}
}

func (s *Service) LoginHandler() http.HandlerFunc {
	type loginReq struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	return func(w http.ResponseWriter, r *http.Request) {
		var req loginReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, `{"error":"pedido inválido"}`, http.StatusBadRequest)
			return
		}
		email := strings.ToLower(strings.TrimSpace(req.Email))
		limitKey := email + "|" + clientIP(r)
		if s.limiter.blocked(limitKey) || s.accountLimiter.blocked(email) {
			w.Header().Set("Retry-After", "900")
			http.Error(w, `{"error":"demasiadas tentativas; tente novamente dentro de 15 minutos"}`, http.StatusTooManyRequests)
			return
		}

		var userID uuid.UUID
		var passwordHash string
		var isActive bool
		err := s.pool.QueryRow(r.Context(),
			`SELECT id, password_hash, is_active AND NOT is_demo FROM users WHERE email = $1`, email,
		).Scan(&userID, &passwordHash, &isActive)
		if err != nil || !isActive {
			s.limiter.fail(limitKey)
			s.accountLimiter.fail(email)
			http.Error(w, `{"error":"credenciais inválidas"}`, http.StatusUnauthorized)
			return
		}

		match, err := security.VerifyPassword(req.Password, passwordHash)
		if err != nil || !match {
			s.limiter.fail(limitKey)
			s.accountLimiter.fail(email)
			http.Error(w, `{"error":"credenciais inválidas"}`, http.StatusUnauthorized)
			return
		}

		s.limiter.reset(limitKey)
		s.accountLimiter.reset(email)
		if err := s.StartSession(r.Context(), w, r, userID); err != nil {
			http.Error(w, `{"error":"erro ao iniciar sessão"}`, http.StatusInternalServerError)
			return
		}

		user, err := s.loadUser(r.Context(), userID)
		if err != nil {
			http.Error(w, `{"error":"erro ao carregar utilizador"}`, http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(user)
	}
}

// StartSession cria a sessão do utilizador e define o cookie. É usada no login e no registo autónomo,
// para haver um único sítio onde se emitem sessões.
func (s *Service) StartSession(ctx context.Context, w http.ResponseWriter, r *http.Request, userID uuid.UUID) error {
	rawToken, tokenHash, err := security.GenerateToken(32)
	if err != nil {
		return err
	}
	expiresAt := time.Now().UTC().Add(7 * 24 * time.Hour)
	if _, err := s.pool.Exec(ctx,
		`INSERT INTO sessions (user_id, token_hash, user_agent, expires_at) VALUES ($1, $2, $3, $4)`,
		userID, tokenHash, r.UserAgent(), expiresAt,
	); err != nil {
		return err
	}
	_, _ = s.pool.Exec(ctx, `UPDATE users SET last_login_at = now() WHERE id = $1`, userID)
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    rawToken,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.cookieSecure,
		SameSite: http.SameSiteLaxMode,
		Expires:  expiresAt,
	})
	return nil
}

// ClientIP devolve o IP do pedido (o middleware já normaliza RemoteAddr).
func ClientIP(r *http.Request) string { return clientIP(r) }

func (s *Service) LogoutHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if cookie, err := r.Cookie(SessionCookieName); err == nil && cookie.Value != "" {
			hash := security.HashToken(cookie.Value)
			_, _ = s.pool.Exec(r.Context(), `UPDATE sessions SET revoked_at = now() WHERE token_hash = $1`, hash)
		}
		http.SetCookie(w, &http.Cookie{
			Name:     SessionCookieName,
			Value:    "",
			Path:     "/",
			HttpOnly: true,
			Secure:   s.cookieSecure,
			SameSite: http.SameSiteLaxMode,
			MaxAge:   -1,
		})
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Service) MeHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, ok := UserFromContext(r.Context())
		if !ok {
			http.Error(w, `{"error":"não autenticado"}`, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(u)
	}
}

func (s *Service) ChangePasswordHandler() http.HandlerFunc {
	type passwordRequest struct {
		CurrentPassword string `json:"currentPassword"`
		NewPassword     string `json:"newPassword"`
	}
	return func(w http.ResponseWriter, r *http.Request) {
		u, ok := UserFromContext(r.Context())
		if !ok {
			http.Error(w, `{"error":"não autenticado"}`, http.StatusUnauthorized)
			return
		}
		var req passwordRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil || len(req.NewPassword) < 12 || len(req.NewPassword) > 128 {
			http.Error(w, `{"error":"a nova palavra-passe deve ter 12 a 128 caracteres"}`, http.StatusBadRequest)
			return
		}
		var currentHash string
		if err := s.pool.QueryRow(r.Context(), `SELECT password_hash FROM users WHERE id = $1 AND is_active = true`, u.ID).Scan(&currentHash); err != nil {
			http.Error(w, `{"error":"utilizador não encontrado"}`, http.StatusUnauthorized)
			return
		}
		matches, err := security.VerifyPassword(req.CurrentPassword, currentHash)
		if err != nil || !matches {
			http.Error(w, `{"error":"palavra-passe atual incorreta"}`, http.StatusForbidden)
			return
		}
		newHash, err := security.HashPassword(req.NewPassword)
		if err != nil {
			http.Error(w, `{"error":"erro ao alterar palavra-passe"}`, http.StatusInternalServerError)
			return
		}
		tx, err := s.pool.Begin(r.Context())
		if err != nil {
			http.Error(w, `{"error":"erro ao alterar palavra-passe"}`, http.StatusInternalServerError)
			return
		}
		defer func() { _ = tx.Rollback(r.Context()) }()
		if _, err := tx.Exec(r.Context(), `UPDATE users SET password_hash = $2, updated_at = now() WHERE id = $1`, u.ID, newHash); err != nil {
			http.Error(w, `{"error":"erro ao alterar palavra-passe"}`, http.StatusInternalServerError)
			return
		}
		cookie, _ := r.Cookie(SessionCookieName)
		if _, err := tx.Exec(r.Context(), `UPDATE sessions SET revoked_at = now() WHERE user_id = $1 AND token_hash <> $2 AND revoked_at IS NULL`, u.ID, security.HashToken(cookie.Value)); err != nil {
			http.Error(w, `{"error":"erro ao alterar palavra-passe"}`, http.StatusInternalServerError)
			return
		}
		if _, err := tx.Exec(r.Context(), `INSERT INTO audit_logs (actor_user_id, action, resource_type, resource_id) VALUES ($1, 'password_changed', 'user', $2)`, u.ID, u.ID.String()); err != nil {
			http.Error(w, `{"error":"erro ao alterar palavra-passe"}`, http.StatusInternalServerError)
			return
		}
		if err := tx.Commit(r.Context()); err != nil {
			http.Error(w, `{"error":"erro ao alterar palavra-passe"}`, http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Service) RequireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(SessionCookieName)
		if err != nil || cookie.Value == "" {
			http.Error(w, `{"error":"não autenticado"}`, http.StatusUnauthorized)
			return
		}
		hash := security.HashToken(cookie.Value)
		var userID uuid.UUID
		err = s.pool.QueryRow(r.Context(),
			`SELECT user_id FROM sessions WHERE token_hash = $1 AND revoked_at IS NULL AND expires_at > now()`,
			hash,
		).Scan(&userID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				http.Error(w, `{"error":"sessão expirada ou inválida"}`, http.StatusUnauthorized)
				return
			}
			http.Error(w, `{"error":"erro interno"}`, http.StatusInternalServerError)
			return
		}
		u, err := s.loadUser(r.Context(), userID)
		if err != nil {
			http.Error(w, `{"error":"utilizador inativo"}`, http.StatusUnauthorized)
			return
		}
		ctx := context.WithValue(r.Context(), userContextKey, u)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Service) RequireSuperadmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, ok := UserFromContext(r.Context())
		if !ok || !u.IsSuperadmin {
			http.Error(w, `{"error":"acesso restrito a superadmin"}`, http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func UserFromContext(ctx context.Context) (*User, bool) {
	u, ok := ctx.Value(userContextKey).(*User)
	return u, ok && u != nil
}

func (s *Service) loadUser(ctx context.Context, userID uuid.UUID) (*User, error) {
	var u User
	err := s.pool.QueryRow(ctx,
		`SELECT id, email, full_name, is_superadmin, is_demo FROM users WHERE id = $1 AND is_active = true`,
		userID,
	).Scan(&u.ID, &u.Email, &u.FullName, &u.IsSuperadmin, &u.IsDemo)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT tm.tenant_id, t.slug, t.name, tm.role::text, p.id
		FROM tenant_memberships tm
		JOIN tenants t ON t.id = tm.tenant_id
		LEFT JOIN professionals p ON p.tenant_id = tm.tenant_id AND p.user_id = tm.user_id AND p.is_active = true
		WHERE tm.user_id = $1 AND tm.is_active = true AND t.status IN ('active', 'onboarding')
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	u.Memberships = []Membership{}
	for rows.Next() {
		var m Membership
		if err := rows.Scan(&m.TenantID, &m.TenantSlug, &m.TenantName, &m.Role, &m.ProfessionalID); err != nil {
			return nil, err
		}
		u.Memberships = append(u.Memberships, m)
	}
	return &u, rows.Err()
}

// clientIP devolve o IP do pedido; o middleware RealIP já normaliza RemoteAddr.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
