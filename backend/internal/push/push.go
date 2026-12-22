package push

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/SherClockHolmes/webpush-go"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vaggo/backend/internal/security"
	"github.com/vaggo/backend/internal/tenants"
)

type VAPIDConfig struct {
	Subject    string
	PublicKey  string
	PrivateKey string
	KeyVersion int
}

type Gateway struct {
	pool       *pgxpool.Pool
	vapid      VAPIDConfig
	httpClient *http.Client
}

func NewGateway(pool *pgxpool.Pool, vapid VAPIDConfig) *Gateway {
	// A biblioteca webpush-go acrescenta "mailto:" ao contacto; um prefixo duplicado é rejeitado pela Apple (403).
	vapid.Subject = strings.TrimSpace(vapid.Subject)
	if len(vapid.Subject) >= 7 && strings.EqualFold(vapid.Subject[:7], "mailto:") {
		vapid.Subject = vapid.Subject[7:]
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DialContext = dialPublicPushEndpoint
	return &Gateway{
		pool:  pool,
		vapid: vapid,
		httpClient: &http.Client{
			Timeout:       15 * time.Second,
			Transport:     transport,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

func dialPublicPushEndpoint(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil || port != "443" {
		return nil, errors.New("destino push inválido")
	}
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil || len(addrs) == 0 {
		return nil, errors.New("não foi possível resolver o destino push")
	}
	for _, addr := range addrs {
		if !security.IsPublicIP(addr.IP) {
			return nil, errors.New("DNS push resolveu para endereço privado ou reservado")
		}
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	return dialer.DialContext(ctx, network, net.JoinHostPort(addrs[0].IP.String(), port))
}

// PublicKey devolve a chave pública VAPID (usada pelas apps para subscrever o push).
func (g *Gateway) PublicKey() string { return g.vapid.PublicKey }

// KeyVersion devolve a versão das chaves VAPID em uso (guardada com cada subscrição).
func (g *Gateway) KeyVersion() int { return g.vapid.KeyVersion }

func (g *Gateway) IsConfigured() bool {
	return g.vapid.PublicKey != "" && g.vapid.PrivateKey != "" && g.vapid.Subject != ""
}

type Payload struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	Tag   string `json:"tag,omitempty"`
	URL   string `json:"url,omitempty"`
}

// SendToSubscription envia uma notificação Web Push encriptada e trata respostas 2xx/404/410/429/5xx.
func (g *Gateway) SendToSubscription(
	ctx context.Context,
	subscriptionID uuid.UUID,
	endpoint, p256dh, auth string,
	payload Payload,
	ttlSeconds int,
) (int, error) {
	if !g.IsConfigured() {
		return 0, errors.New("chaves VAPID não configuradas no backend")
	}
	if err := security.ValidatePushEndpoint(endpoint); err != nil {
		return 0, err
	}

	raw, err := json.Marshal(payload)
	if err != nil {
		return 0, err
	}

	sub := &webpush.Subscription{
		Endpoint: endpoint,
		Keys: webpush.Keys{
			P256dh: p256dh,
			Auth:   auth,
		},
	}

	resp, err := webpush.SendNotificationWithContext(ctx, raw, sub, &webpush.Options{
		HTTPClient:      g.httpClient,
		Subscriber:      g.vapid.Subject,
		VAPIDPublicKey:  g.vapid.PublicKey,
		VAPIDPrivateKey: g.vapid.PrivateKey,
		TTL:             ttlSeconds,
		Urgency:         webpush.UrgencyHigh,
	})
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)

	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		_, _ = g.pool.Exec(ctx, `
			UPDATE push_subscriptions
			SET last_used_at = now(), last_result = 'accepted'
			WHERE id = $1
		`, subscriptionID)
		return resp.StatusCode, nil
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		_, _ = g.pool.Exec(ctx, `
			UPDATE push_subscriptions
			SET is_active = false, revoked_at = now(), last_result = 'expired_' || $2::text
			WHERE id = $1
		`, subscriptionID, resp.StatusCode)
		return resp.StatusCode, nil
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		return resp.StatusCode, fmt.Errorf("falha temporária do serviço push: HTTP %d", resp.StatusCode)
	default:
		_, _ = g.pool.Exec(ctx, `
			UPDATE push_subscriptions SET last_result = 'error_' || $2::text WHERE id = $1
		`, subscriptionID, resp.StatusCode)
		return resp.StatusCode, nil
	}
}

func (g *Gateway) VAPIDPublicKeyHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"configured": g.IsConfigured(),
			"publicKey":  g.vapid.PublicKey,
			"keyVersion": g.vapid.KeyVersion,
		})
	}
}

func (g *Gateway) RegisterSubscriptionHandler() http.HandlerFunc {
	type subReq struct {
		ReferenceCode string `json:"referenceCode"`
		AccessToken   string `json:"accessToken"`
		Platform      string `json:"platform"`
		IsStandalone  bool   `json:"isStandalone"`
		Endpoint      string `json:"endpoint"`
		P256dh        string `json:"p256dh"`
		Auth          string `json:"auth"`
	}
	return func(w http.ResponseWriter, r *http.Request) {
		t, ok := tenants.FromContext(r.Context())
		if !ok {
			http.Error(w, `{"error":"estabelecimento não resolvido"}`, http.StatusBadRequest)
			return
		}
		var req subReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, `{"error":"payload inválido"}`, http.StatusBadRequest)
			return
		}
		if err := security.ValidatePushEndpoint(req.Endpoint); err != nil {
			http.Error(w, `{"error":"endpoint push inválido"}`, http.StatusBadRequest)
			return
		}
		if strings.TrimSpace(req.P256dh) == "" || strings.TrimSpace(req.Auth) == "" {
			http.Error(w, `{"error":"chaves de encriptação em falta"}`, http.StatusBadRequest)
			return
		}

		// Validar associação segura à marcação através do access token
		tokenHash := security.HashToken(req.AccessToken)
		var customerID uuid.UUID
		err := g.pool.QueryRow(r.Context(), `
			SELECT b.customer_id
			FROM bookings b
			JOIN booking_access_tokens bat ON bat.tenant_id = b.tenant_id AND bat.booking_id = b.id
			WHERE b.tenant_id = $1 AND b.reference_code = $2
			  AND bat.token_hash = $3 AND bat.revoked_at IS NULL AND bat.expires_at > now()
		`, t.ID, req.ReferenceCode, tokenHash).Scan(&customerID)
		if err != nil {
			http.Error(w, `{"error":"autorização de marcação inválida"}`, http.StatusUnauthorized)
			return
		}

		var deviceID uuid.UUID
		err = g.pool.QueryRow(r.Context(), `
			INSERT INTO devices (tenant_id, customer_id, platform, is_standalone)
			VALUES ($1, $2, $3, $4)
			RETURNING id
		`, t.ID, customerID, req.Platform, req.IsStandalone).Scan(&deviceID)
		if err != nil {
			http.Error(w, `{"error":"erro ao registar dispositivo"}`, http.StatusInternalServerError)
			return
		}

		epSum := sha256.Sum256([]byte(req.Endpoint))
		var subID uuid.UUID
		err = g.pool.QueryRow(r.Context(), `
			INSERT INTO push_subscriptions (tenant_id, device_id, endpoint, endpoint_hash, p256dh_key, auth_key, vapid_key_version)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
			ON CONFLICT (tenant_id, endpoint_hash) DO UPDATE
			SET device_id = EXCLUDED.device_id,
			    p256dh_key = EXCLUDED.p256dh_key,
			    auth_key = EXCLUDED.auth_key,
			    vapid_key_version = EXCLUDED.vapid_key_version,
			    is_active = true,
			    revoked_at = NULL
			RETURNING id
		`, t.ID, deviceID, req.Endpoint, epSum[:], req.P256dh, req.Auth, g.vapid.KeyVersion).Scan(&subID)
		if err != nil {
			http.Error(w, `{"error":"erro ao guardar subscrição push"}`, http.StatusInternalServerError)
			return
		}

		_, _ = g.pool.Exec(r.Context(), `
			INSERT INTO notification_preferences (tenant_id, customer_id, operational_push_enabled)
			VALUES ($1, $2, true)
			ON CONFLICT (tenant_id, customer_id) DO NOTHING
		`, t.ID, customerID)

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"subscriptionId": subID})
	}
}

func (g *Gateway) SendTestNotificationHandler() http.HandlerFunc {
	type testReq struct {
		SubscriptionID uuid.UUID `json:"subscriptionId"`
		ReferenceCode  string    `json:"referenceCode"`
		AccessToken    string    `json:"accessToken"`
	}
	return func(w http.ResponseWriter, r *http.Request) {
		t, ok := tenants.FromContext(r.Context())
		if !ok {
			http.Error(w, `{"error":"estabelecimento não resolvido"}`, http.StatusBadRequest)
			return
		}
		if !g.IsConfigured() {
			http.Error(w, `{"error":"chaves VAPID ainda não configuradas no servidor"}`, http.StatusServiceUnavailable)
			return
		}
		var req testReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.SubscriptionID == uuid.Nil || strings.TrimSpace(req.ReferenceCode) == "" || strings.TrimSpace(req.AccessToken) == "" {
			http.Error(w, `{"error":"payload inválido"}`, http.StatusBadRequest)
			return
		}

		var endpoint, p256dh, auth string
		err := g.pool.QueryRow(r.Context(), `
			SELECT ps.endpoint, ps.p256dh_key, ps.auth_key
			FROM push_subscriptions ps
			JOIN devices d ON d.tenant_id = ps.tenant_id AND d.id = ps.device_id
			JOIN bookings b ON b.tenant_id = d.tenant_id AND b.customer_id = d.customer_id
			JOIN booking_access_tokens bat ON bat.tenant_id = b.tenant_id AND bat.booking_id = b.id
			WHERE ps.tenant_id = $1 AND ps.id = $2 AND ps.is_active = true
			  AND b.reference_code = $3 AND bat.token_hash = $4
			  AND bat.revoked_at IS NULL AND bat.expires_at > now()
		`, t.ID, req.SubscriptionID, req.ReferenceCode, security.HashToken(req.AccessToken)).Scan(&endpoint, &p256dh, &auth)
		if err != nil {
			http.Error(w, `{"error":"subscrição não encontrada ou acesso inválido"}`, http.StatusNotFound)
			return
		}

		status, err := g.SendToSubscription(r.Context(), req.SubscriptionID, endpoint, p256dh, auth, Payload{
			Title: t.Name,
			Body:  "Os seus lembretes estão ativos neste dispositivo.",
			Tag:   "test-notification",
			URL:   "/",
		}, 300)
		if err != nil {
			slog.Error("push: falha no envio de teste", "err", err.Error(), "status", status)
			http.Error(w, `{"error":"falha ao enviar notificação de teste"}`, http.StatusBadGateway)
			return
		}
		if status < 200 || status >= 300 {
			slog.Warn("push: serviço push recusou o teste", "status", status)
			http.Error(w, `{"error":"o serviço push não aceitou a notificação"}`, http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"status": status})
	}
}

func generateHandoffCode() (string, error) {
	const chars = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	b := make([]byte, 6)
	for i := range b {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(chars))))
		if err != nil {
			return "", err
		}
		b[i] = chars[n.Int64()]
	}
	return "BK-" + string(b), nil
}

// CreateHandoffHandler gera um código temporário de utilização única (15 min) para continuidade iOS PWA.
func (g *Gateway) CreateHandoffHandler() http.HandlerFunc {
	type handoffReq struct {
		AccessToken string `json:"accessToken"`
	}
	return func(w http.ResponseWriter, r *http.Request) {
		t, ok := tenants.FromContext(r.Context())
		if !ok {
			http.Error(w, `{"error":"estabelecimento não resolvido"}`, http.StatusBadRequest)
			return
		}
		refCode := chi.URLParam(r, "reference")
		var req handoffReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.AccessToken == "" {
			http.Error(w, `{"error":"accessToken obrigatório"}`, http.StatusBadRequest)
			return
		}

		tokenHash := security.HashToken(req.AccessToken)
		var bookingID uuid.UUID
		err := g.pool.QueryRow(r.Context(), `
			SELECT b.id
			FROM bookings b
			JOIN booking_access_tokens bat ON bat.tenant_id = b.tenant_id AND bat.booking_id = b.id
			WHERE b.tenant_id = $1 AND b.reference_code = $2
			  AND bat.token_hash = $3 AND bat.revoked_at IS NULL AND bat.expires_at > now()
		`, t.ID, refCode, tokenHash).Scan(&bookingID)
		if err != nil {
			http.Error(w, `{"error":"marcação não autorizada"}`, http.StatusUnauthorized)
			return
		}

		code, err := generateHandoffCode()
		if err != nil {
			http.Error(w, `{"error":"erro ao gerar código"}`, http.StatusInternalServerError)
			return
		}
		expiresAt := time.Now().UTC().Add(15 * time.Minute)
		_, err = g.pool.Exec(r.Context(), `
			INSERT INTO booking_handoffs (tenant_id, booking_id, code_hash, expires_at)
			VALUES ($1, $2, $3, $4)
		`, t.ID, bookingID, security.HashToken(code), expiresAt)
		if err != nil {
			http.Error(w, `{"error":"erro ao guardar handoff"}`, http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"handoffCode": code,
			"expiresAt":   expiresAt,
		})
	}
}

// RedeemHandoffHandler consome o código de utilização única na PWA instalada e devolve novo token.
func (g *Gateway) RedeemHandoffHandler() http.HandlerFunc {
	type redeemReq struct {
		Code string `json:"code"`
	}
	return func(w http.ResponseWriter, r *http.Request) {
		t, ok := tenants.FromContext(r.Context())
		if !ok {
			http.Error(w, `{"error":"estabelecimento não resolvido"}`, http.StatusBadRequest)
			return
		}
		var req redeemReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.Code) == "" {
			http.Error(w, `{"error":"código inválido"}`, http.StatusBadRequest)
			return
		}

		codeHash := security.HashToken(strings.ToUpper(strings.TrimSpace(req.Code)))
		tx, err := g.pool.BeginTx(r.Context(), pgx.TxOptions{})
		if err != nil {
			http.Error(w, `{"error":"erro interno"}`, http.StatusInternalServerError)
			return
		}
		defer func() { _ = tx.Rollback(r.Context()) }()

		var bookingID uuid.UUID
		err = tx.QueryRow(r.Context(), `
			UPDATE booking_handoffs
			SET consumed_at = now()
			WHERE tenant_id = $1 AND code_hash = $2 AND consumed_at IS NULL AND expires_at > now()
			RETURNING booking_id
		`, t.ID, codeHash).Scan(&bookingID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				http.Error(w, `{"error":"código inválido ou expirado"}`, http.StatusNotFound)
				return
			}
			http.Error(w, `{"error":"erro interno"}`, http.StatusInternalServerError)
			return
		}

		rawToken, tokenHash, err := security.GenerateToken(32)
		if err != nil {
			http.Error(w, `{"error":"erro ao gerar acesso"}`, http.StatusInternalServerError)
			return
		}
		var refCode string
		var startsAt, endsAt time.Time
		err = tx.QueryRow(r.Context(), `
			SELECT reference_code, starts_at, ends_at FROM bookings WHERE tenant_id = $1 AND id = $2
		`, t.ID, bookingID).Scan(&refCode, &startsAt, &endsAt)
		if err != nil {
			http.Error(w, `{"error":"marcação não encontrada"}`, http.StatusNotFound)
			return
		}

		_, err = tx.Exec(r.Context(), `
			INSERT INTO booking_access_tokens (tenant_id, booking_id, token_hash, expires_at)
			VALUES ($1, $2, $3, $4)
		`, t.ID, bookingID, tokenHash, endsAt.Add(30*24*time.Hour))
		if err != nil {
			http.Error(w, `{"error":"erro ao associar sessão"}`, http.StatusInternalServerError)
			return
		}

		if err := tx.Commit(r.Context()); err != nil {
			http.Error(w, `{"error":"erro ao confirmar"}`, http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"referenceCode": refCode,
			"accessToken":   rawToken,
			"startsAt":      startsAt,
		})
	}
}
