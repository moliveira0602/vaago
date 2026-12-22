// Package passwordreset implementa «Esqueci-me da palavra-passe» para a equipa das barbearias.
//
// Desenho:
//   - O pedido responde sempre o mesmo (200), exista a conta ou não, e o e-mail é enviado em segundo
//     plano, para não revelar contas nem pelo conteúdo nem pelo tempo de resposta.
//   - O token tem 256 bits, vive 1 hora, só serve uma vez e só o hash fica na base de dados.
//   - Um novo pedido invalida os anteriores. Ao redefinir, todas as sessões da conta são terminadas.
//   - Pedidos limitados por IP e por e-mail; contas inativas ou de demonstração não recebem ligação.
package passwordreset

import (
	"context"
	"encoding/json"
	"errors"
	"html"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vaggo/backend/internal/auth"
	"github.com/vaggo/backend/internal/mailer"
	"github.com/vaggo/backend/internal/security"
)

type window struct {
	mu    sync.Mutex
	hits  map[string][]time.Time
	limit int
	span  time.Duration
}

func newWindow(limit int, span time.Duration) *window {
	return &window{hits: map[string][]time.Time{}, limit: limit, span: span}
}

func (w *window) allow(key string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	now := time.Now()
	kept := w.hits[key][:0]
	for _, t := range w.hits[key] {
		if now.Sub(t) < w.span {
			kept = append(kept, t)
		}
	}
	if len(kept) >= w.limit {
		w.hits[key] = kept
		return false
	}
	w.hits[key] = append(kept, now)
	if len(w.hits) > 5000 {
		w.hits = map[string][]time.Time{key: w.hits[key]}
	}
	return true
}

type Handler struct {
	pool    *pgxpool.Pool
	mail    *mailer.Mailer
	appURL  string // ex.: https://app.vaago.online
	logger  *slog.Logger
	perIP   *window
	perMail *window
	redeem  *window
}

func NewHandler(pool *pgxpool.Pool, mail *mailer.Mailer, appURL string, logger *slog.Logger) *Handler {
	return &Handler{
		pool: pool, mail: mail, appURL: strings.TrimRight(appURL, "/"), logger: logger,
		perIP: newWindow(8, time.Hour), perMail: newWindow(3, time.Hour), redeem: newWindow(20, 15*time.Minute),
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// RequestHandler: POST /auth/forgot {email}. Responde sempre 200 (salvo limite de pedidos).
func (h *Handler) RequestHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Email string `json:"email"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "pedido inválido"})
			return
		}
		email := strings.ToLower(strings.TrimSpace(req.Email))
		if email == "" || len(email) > 254 || !strings.Contains(email, "@") {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "indica o teu e-mail"})
			return
		}
		if !h.perIP.allow(auth.ClientIP(r)) || !h.perMail.allow(email) {
			w.Header().Set("Retry-After", "3600")
			writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "demasiados pedidos; tenta novamente dentro de uma hora"})
			return
		}
		// Tudo o que revela se a conta existe corre em segundo plano.
		go h.issue(email)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	}
}

func (h *Handler) issue(email string) {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	var userID, name string
	err := h.pool.QueryRow(ctx,
		`SELECT id::text, full_name FROM users WHERE email = $1 AND is_active AND NOT is_demo`, email,
	).Scan(&userID, &name)
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			h.logger.Error("recuperação: procurar conta", "error", err)
		}
		return
	}
	raw, hash, err := security.GenerateToken(32)
	if err != nil {
		h.logger.Error("recuperação: gerar token", "error", err)
		return
	}
	tx, err := h.pool.Begin(ctx)
	if err != nil {
		h.logger.Error("recuperação: transação", "error", err)
		return
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if _, err := tx.Exec(ctx, `UPDATE password_resets SET used_at = now() WHERE user_id = $1::uuid AND used_at IS NULL`, userID); err != nil {
		h.logger.Error("recuperação: invalidar anteriores", "error", err)
		return
	}
	if _, err := tx.Exec(ctx, `INSERT INTO password_resets (user_id, token_hash, expires_at) VALUES ($1::uuid, $2, now() + interval '1 hour')`,
		userID, hash); err != nil {
		h.logger.Error("recuperação: guardar token", "error", err)
		return
	}
	if err := tx.Commit(ctx); err != nil {
		h.logger.Error("recuperação: confirmar", "error", err)
		return
	}
	if h.mail == nil || !h.mail.Enabled() {
		h.logger.Warn("recuperação de palavra-passe sem e-mail (SMTP não configurado)")
		return
	}
	link := h.appURL + "/?reset=" + raw
	if err := h.mail.Send(ctx, buildMessage(email, name, link)); err != nil {
		h.logger.Error("recuperação: enviar e-mail", "error", err)
	}
}

func buildMessage(to, name, link string) mailer.Message {
	first := strings.Fields(name)
	greet := "Olá"
	if len(first) > 0 {
		greet += ", " + first[0]
	}
	text := greet + ".\n\nPediste para redefinir a palavra-passe da tua conta Vaago. Abre esta ligação (vale 1 hora e só funciona uma vez):\n\n" +
		link + "\n\nSe não foste tu, ignora este e-mail: a tua palavra-passe não muda.\n\nVaago"
	h := `<div style="font-family:Arial,Helvetica,sans-serif;max-width:480px;margin:auto;color:#142C24">` +
		`<p style="font-size:16px">` + html.EscapeString(greet) + `.</p>` +
		`<p style="font-size:16px">Pediste para redefinir a palavra-passe da tua conta Vaago. A ligação vale 1 hora e só funciona uma vez.</p>` +
		`<p style="margin:24px 0"><a href="` + html.EscapeString(link) + `" style="background:#142C24;color:#fff;text-decoration:none;padding:14px 24px;border-radius:999px;font-weight:700;display:inline-block">Redefinir palavra-passe</a></p>` +
		`<p style="font-size:14px;color:#46544d">Se não foste tu, ignora este e-mail: a tua palavra-passe não muda.</p></div>`
	return mailer.Message{To: to, Subject: "Vaago: redefinir a palavra-passe", Text: text, HTML: h}
}

// ConfirmHandler: POST /auth/reset {token, password}.
func (h *Handler) ConfirmHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !h.redeem.allow(auth.ClientIP(r)) {
			w.Header().Set("Retry-After", "900")
			writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "demasiadas tentativas; tenta novamente dentro de 15 minutos"})
			return
		}
		var req struct {
			Token    string `json:"token"`
			Password string `json:"password"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil || req.Token == "" || len(req.Token) > 128 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "pedido inválido"})
			return
		}
		if len(req.Password) < 12 || len(req.Password) > 128 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "a nova palavra-passe deve ter 12 a 128 caracteres"})
			return
		}
		newHash, err := security.HashPassword(req.Password)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao redefinir a palavra-passe"})
			return
		}
		ctx := r.Context()
		tx, err := h.pool.Begin(ctx)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao redefinir a palavra-passe"})
			return
		}
		defer tx.Rollback(ctx) //nolint:errcheck
		// Consome o token de forma atómica: dois pedidos em simultâneo não o usam duas vezes.
		var userID string
		err = tx.QueryRow(ctx,
			`UPDATE password_resets SET used_at = now()
			 WHERE token_hash = $1 AND used_at IS NULL AND expires_at > now()
			 RETURNING user_id::text`, security.HashToken(req.Token),
		).Scan(&userID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				writeJSON(w, http.StatusGone, map[string]string{"error": "esta ligação já não é válida; pede uma nova"})
				return
			}
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao redefinir a palavra-passe"})
			return
		}
		if _, err := tx.Exec(ctx, `UPDATE users SET password_hash = $2 WHERE id = $1::uuid AND is_active`, userID, newHash); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao redefinir a palavra-passe"})
			return
		}
		if _, err := tx.Exec(ctx, `UPDATE sessions SET revoked_at = now() WHERE user_id = $1::uuid AND revoked_at IS NULL`, userID); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao redefinir a palavra-passe"})
			return
		}
		if err := tx.Commit(ctx); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao redefinir a palavra-passe"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	}
}
