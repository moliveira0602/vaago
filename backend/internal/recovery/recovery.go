// Package recovery permite ao cliente recuperar uma marcação com o telemóvel e um código SMS.
// O pedido responde sempre da mesma forma, exista ou não marcação, para não revelar clientes.
package recovery

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"regexp"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vaggo/backend/internal/security"
	"github.com/vaggo/backend/internal/tenants"
)

const (
	codeTTL         = 10 * time.Minute
	maxAttempts     = 5
	maxPerPhone     = 3  // pedidos por telemóvel e janela
	maxPerIP        = 10 // pedidos por IP e janela
	rateWindow      = 15 * time.Minute
	accessTokenDays = 30
)

var phonePattern = regexp.MustCompile(`^\+[1-9]\d{6,14}$`)

type Handler struct {
	pool   *pgxpool.Pool
	sender Sender
	logger *slog.Logger

	mu   sync.Mutex
	byIP map[string][]time.Time
}

func NewHandler(pool *pgxpool.Pool, sender Sender, logger *slog.Logger) *Handler {
	return &Handler{pool: pool, sender: sender, logger: logger, byIP: make(map[string][]time.Time)}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// allowIP regista um pedido e indica se o IP ainda está dentro do limite.
func (h *Handler) allowIP(ip string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := time.Now()
	kept := h.byIP[ip][:0]
	for _, t := range h.byIP[ip] {
		if now.Sub(t) < rateWindow {
			kept = append(kept, t)
		}
	}
	if len(kept) >= maxPerIP {
		h.byIP[ip] = kept
		return false
	}
	h.byIP[ip] = append(kept, now)
	return true
}

func generateCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

// hashCode liga o código ao estabelecimento e ao telemóvel.
func hashCode(tenantID uuid.UUID, phone, code string) []byte {
	return security.HashToken(tenantID.String() + "|" + phone + "|" + code)
}

type phoneRequest struct {
	Phone string `json:"phone"`
}

func (h *Handler) RequestHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, ok := tenants.FromContext(r.Context())
		if !ok {
			writeError(w, http.StatusBadRequest, "estabelecimento não resolvido")
			return
		}
		var req phoneRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req); err != nil || !phonePattern.MatchString(req.Phone) {
			writeError(w, http.StatusBadRequest, "número de telemóvel inválido (ex.: +351912345678)")
			return
		}
		if !h.allowIP(clientIP(r)) {
			w.Header().Set("Retry-After", "900")
			writeError(w, http.StatusTooManyRequests, "demasiados pedidos; tente novamente dentro de alguns minutos")
			return
		}

		// Resposta idêntica em todos os casos a partir daqui.
		h.issueCode(r.Context(), t.ID, req.Phone)
		writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "expiresInMinutes": int(codeTTL / time.Minute)})
	}
}

func (h *Handler) issueCode(ctx context.Context, tenantID uuid.UUID, phone string) {
	var hasBooking bool
	if err := h.pool.QueryRow(ctx, `
		SELECT EXISTS (
		  SELECT 1 FROM bookings b JOIN customers c ON c.tenant_id = b.tenant_id AND c.id = b.customer_id
		  WHERE c.tenant_id = $1 AND c.phone_e164 = $2)`, tenantID, phone).Scan(&hasBooking); err != nil || !hasBooking {
		return
	}
	var recent int
	if err := h.pool.QueryRow(ctx, `
		SELECT count(*) FROM phone_recovery_codes
		WHERE tenant_id = $1 AND phone_e164 = $2 AND created_at > now() - $3::interval`,
		tenantID, phone, fmt.Sprintf("%d seconds", int(rateWindow.Seconds()))).Scan(&recent); err != nil || recent >= maxPerPhone {
		return
	}
	code, err := generateCode()
	if err != nil {
		return
	}
	if _, err := h.pool.Exec(ctx, `
		INSERT INTO phone_recovery_codes (tenant_id, phone_e164, code_hash, expires_at)
		VALUES ($1, $2, $3, $4)`, tenantID, phone, hashCode(tenantID, phone, code), time.Now().UTC().Add(codeTTL)); err != nil {
		h.logger.Error("recuperação: erro ao guardar código", "error", err)
		return
	}
	msg := fmt.Sprintf("O seu código para recuperar a marcação é %s. Válido por %d minutos.", code, int(codeTTL/time.Minute))
	if err := h.sender.SendSMS(ctx, phone, msg); err != nil {
		h.logger.Error("recuperação: erro ao enviar SMS", "error", err)
	}
}

type verifyRequest struct {
	Phone string `json:"phone"`
	Code  string `json:"code"`
}

func (h *Handler) VerifyHandler() http.HandlerFunc {
	const invalid = "código inválido ou expirado"
	return func(w http.ResponseWriter, r *http.Request) {
		t, ok := tenants.FromContext(r.Context())
		if !ok {
			writeError(w, http.StatusBadRequest, "estabelecimento não resolvido")
			return
		}
		var req verifyRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req); err != nil ||
			!phonePattern.MatchString(req.Phone) || len(req.Code) != 6 {
			writeError(w, http.StatusBadRequest, invalid)
			return
		}
		if !h.allowIP(clientIP(r)) {
			w.Header().Set("Retry-After", "900")
			writeError(w, http.StatusTooManyRequests, "demasiadas tentativas; tente novamente dentro de alguns minutos")
			return
		}

		ctx := r.Context()
		tx, err := h.pool.Begin(ctx)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "erro interno")
			return
		}
		defer func() { _ = tx.Rollback(ctx) }()

		var id uuid.UUID
		var storedHash []byte
		var attempts int
		err = tx.QueryRow(ctx, `
			SELECT id, code_hash, attempts FROM phone_recovery_codes
			WHERE tenant_id = $1 AND phone_e164 = $2 AND consumed_at IS NULL AND expires_at > now()
			ORDER BY created_at DESC LIMIT 1 FOR UPDATE`, t.ID, req.Phone).Scan(&id, &storedHash, &attempts)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				writeError(w, http.StatusUnauthorized, invalid)
				return
			}
			writeError(w, http.StatusInternalServerError, "erro interno")
			return
		}
		if attempts >= maxAttempts {
			writeError(w, http.StatusUnauthorized, invalid)
			return
		}
		if subtle.ConstantTimeCompare(storedHash, hashCode(t.ID, req.Phone, req.Code)) != 1 {
			// O incremento tem de persistir mesmo recusando o pedido.
			if _, err := tx.Exec(ctx, `UPDATE phone_recovery_codes SET attempts = attempts + 1 WHERE id = $1`, id); err == nil {
				_ = tx.Commit(ctx)
			}
			writeError(w, http.StatusUnauthorized, invalid)
			return
		}
		if _, err := tx.Exec(ctx, `UPDATE phone_recovery_codes SET consumed_at = now() WHERE id = $1`, id); err != nil {
			writeError(w, http.StatusInternalServerError, "erro interno")
			return
		}

		// A marcação a recuperar é a próxima ainda ativa; se não houver, a mais recente.
		var bookingID uuid.UUID
		var refCode string
		var startsAt, endsAt time.Time
		err = tx.QueryRow(ctx, `
			SELECT b.id, b.reference_code, b.starts_at, b.ends_at
			FROM bookings b JOIN customers c ON c.tenant_id = b.tenant_id AND c.id = b.customer_id
			WHERE c.tenant_id = $1 AND c.phone_e164 = $2
			ORDER BY (b.starts_at >= now() AND b.status NOT IN ('cancelled', 'no_show')) DESC,
			         CASE WHEN b.starts_at >= now() THEN b.starts_at END ASC,
			         b.starts_at DESC
			LIMIT 1`, t.ID, req.Phone).Scan(&bookingID, &refCode, &startsAt, &endsAt)
		if err != nil {
			writeError(w, http.StatusNotFound, "marcação não encontrada")
			return
		}
		rawToken, tokenHash, err := security.GenerateToken(32)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "erro ao gerar acesso")
			return
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO booking_access_tokens (tenant_id, booking_id, token_hash, expires_at)
			VALUES ($1, $2, $3, $4)`, t.ID, bookingID, tokenHash, endsAt.Add(accessTokenDays*24*time.Hour)); err != nil {
			writeError(w, http.StatusInternalServerError, "erro ao associar sessão")
			return
		}
		if err := tx.Commit(ctx); err != nil {
			writeError(w, http.StatusInternalServerError, "erro ao confirmar")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"referenceCode": refCode, "accessToken": rawToken, "startsAt": startsAt})
	}
}
