package business

import (
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/vaggo/backend/internal/auth"
	"github.com/vaggo/backend/internal/push"
	"github.com/vaggo/backend/internal/security"
	"github.com/vaggo/backend/internal/staffnotify"
)

// Qualquer membro da equipa (incluindo barbeiros) gere os avisos do próprio utilizador.
func notificationsScope(w http.ResponseWriter, r *http.Request) (accessScope, *auth.User, bool) {
	scope, ok := resolveAuthorizedTenant(r)
	u, hasUser := auth.UserFromContext(r.Context())
	if !ok || !hasUser {
		writeBrandingJSON(w, http.StatusForbidden, map[string]string{"error": "sem permissão"})
		return accessScope{}, nil, false
	}
	return scope, u, true
}

type historyItem struct {
	Title      string    `json:"title"`
	Event      string    `json:"event"`
	Channel    string    `json:"channel"`
	Status     string    `json:"status"`
	SkipReason string    `json:"skipReason,omitempty"`
	CreatedAt  time.Time `json:"createdAt"`
}

// GetNotificationsHandler devolve o estado das notificações do utilizador: preferências, dispositivos e histórico.
func (h *Handler) GetNotificationsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scope, u, ok := notificationsScope(w, r)
		if !ok {
			return
		}
		prefs, err := staffnotify.LoadPrefs(r.Context(), h.pool, scope.tenantID, u.ID, scope.role)
		if err != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao carregar as notificações"})
			return
		}
		var devices int
		_ = h.pool.QueryRow(r.Context(), `SELECT count(*) FROM push_subscriptions ps JOIN devices d ON d.tenant_id = ps.tenant_id AND d.id = ps.device_id
			WHERE ps.tenant_id = $1 AND d.user_id = $2 AND ps.is_active`, scope.tenantID, u.ID).Scan(&devices)
		history := []historyItem{}
		if rows, err := h.pool.Query(r.Context(), `SELECT title, event_type, channel, status, COALESCE(skip_reason, ''), created_at
			FROM staff_notifications WHERE tenant_id = $1 AND user_id = $2 ORDER BY created_at DESC LIMIT 12`, scope.tenantID, u.ID); err == nil {
			for rows.Next() {
				var it historyItem
				if rows.Scan(&it.Title, &it.Event, &it.Channel, &it.Status, &it.SkipReason, &it.CreatedAt) == nil {
					history = append(history, it)
				}
			}
			rows.Close()
		}
		configured, publicKey := false, ""
		if h.pusher != nil {
			configured = h.pusher.IsConfigured()
			if k, ok := h.pusher.(interface{ PublicKey() string }); ok && configured {
				publicKey = k.PublicKey()
			}
		}
		writeBrandingJSON(w, http.StatusOK, map[string]any{
			"pushConfigured": configured, "vapidPublicKey": publicKey, "devices": devices,
			"prefs": prefs, "role": scope.role, "history": history,
		})
	}
}

// UpdateNotificationPrefsHandler guarda as preferências do utilizador (só as de marcações e conta).
func (h *Handler) UpdateNotificationPrefsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scope, u, ok := notificationsScope(w, r)
		if !ok {
			return
		}
		var req struct {
			BookingsPush  bool `json:"bookingsPush"`
			BookingsEmail bool `json:"bookingsEmail"`
			AccountEmail  bool `json:"accountEmail"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req); err != nil {
			writeBrandingJSON(w, http.StatusBadRequest, map[string]string{"error": "pedido inválido"})
			return
		}
		current, err := staffnotify.LoadPrefs(r.Context(), h.pool, scope.tenantID, u.ID, scope.role)
		if err != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao guardar"})
			return
		}
		// O barbeiro não gere a conta/subscrição da barbearia: esse e-mail fica como está.
		next := staffnotify.Prefs{BookingsPush: req.BookingsPush, BookingsEmail: req.BookingsEmail, AccountEmail: current.AccountEmail, MarketingEmail: current.MarketingEmail}
		if canManageAccess(scope.role) {
			next.AccountEmail = req.AccountEmail
		}
		if err := staffnotify.SavePrefs(r.Context(), h.pool, scope.tenantID, u.ID, next); err != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao guardar"})
			return
		}
		writeBrandingJSON(w, http.StatusOK, next)
	}
}

// SubscribeNotificationsHandler regista este dispositivo para receber Web Push.
func (h *Handler) SubscribeNotificationsHandler() http.HandlerFunc {
	type subReq struct {
		Endpoint     string `json:"endpoint"`
		P256dh       string `json:"p256dh"`
		Auth         string `json:"auth"`
		Platform     string `json:"platform"`
		IsStandalone bool   `json:"isStandalone"`
	}
	return func(w http.ResponseWriter, r *http.Request) {
		scope, u, ok := notificationsScope(w, r)
		if !ok {
			return
		}
		var req subReq
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
			writeBrandingJSON(w, http.StatusBadRequest, map[string]string{"error": "pedido inválido"})
			return
		}
		if err := security.ValidatePushEndpoint(req.Endpoint); err != nil {
			writeBrandingJSON(w, http.StatusBadRequest, map[string]string{"error": "endpoint push inválido"})
			return
		}
		if strings.TrimSpace(req.P256dh) == "" || strings.TrimSpace(req.Auth) == "" || len(req.P256dh) > 200 || len(req.Auth) > 100 {
			writeBrandingJSON(w, http.StatusBadRequest, map[string]string{"error": "chaves de encriptação inválidas"})
			return
		}
		platform := req.Platform
		if platform != "ios" && platform != "android" && platform != "desktop" {
			platform = "web"
		}
		sum := sha256.Sum256([]byte(req.Endpoint))
		var deviceID uuid.UUID
		// Reutiliza o dispositivo se este endpoint já era deste utilizador: evita acumular dispositivos.
		err := h.pool.QueryRow(r.Context(), `SELECT ps.device_id FROM push_subscriptions ps
			JOIN devices d ON d.tenant_id = ps.tenant_id AND d.id = ps.device_id
			WHERE ps.tenant_id = $1 AND ps.endpoint_hash = $2 AND d.user_id = $3`, scope.tenantID, sum[:], u.ID).Scan(&deviceID)
		if err != nil {
			if err := h.pool.QueryRow(r.Context(), `INSERT INTO devices (tenant_id, user_id, platform, is_standalone) VALUES ($1, $2, $3, $4) RETURNING id`,
				scope.tenantID, u.ID, platform, req.IsStandalone).Scan(&deviceID); err != nil {
				writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao registar o dispositivo"})
				return
			}
		} else {
			_, _ = h.pool.Exec(r.Context(), `UPDATE devices SET platform = $3, is_standalone = $4, last_seen_at = now() WHERE tenant_id = $1 AND id = $2`, scope.tenantID, deviceID, platform, req.IsStandalone)
		}
		version := 1
		if g, ok := h.pusher.(*push.Gateway); ok && g != nil {
			version = g.KeyVersion()
		}
		if _, err := h.pool.Exec(r.Context(), `
			INSERT INTO push_subscriptions (tenant_id, device_id, endpoint, endpoint_hash, p256dh_key, auth_key, vapid_key_version)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
			ON CONFLICT (tenant_id, endpoint_hash) DO UPDATE
			SET device_id = EXCLUDED.device_id, p256dh_key = EXCLUDED.p256dh_key, auth_key = EXCLUDED.auth_key,
			    vapid_key_version = EXCLUDED.vapid_key_version, is_active = true, revoked_at = NULL`,
			scope.tenantID, deviceID, req.Endpoint, sum[:], req.P256dh, req.Auth, version); err != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao guardar a subscrição"})
			return
		}
		writeBrandingJSON(w, http.StatusCreated, map[string]bool{"subscribed": true})
	}
}

// UnsubscribeNotificationsHandler desativa a subscrição deste dispositivo (só se for do próprio utilizador).
func (h *Handler) UnsubscribeNotificationsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scope, u, ok := notificationsScope(w, r)
		if !ok {
			return
		}
		var req struct {
			Endpoint string `json:"endpoint"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048)).Decode(&req); err != nil || req.Endpoint == "" {
			writeBrandingJSON(w, http.StatusBadRequest, map[string]string{"error": "pedido inválido"})
			return
		}
		sum := sha256.Sum256([]byte(req.Endpoint))
		_, err := h.pool.Exec(r.Context(), `UPDATE push_subscriptions ps SET is_active = false, revoked_at = now(), last_result = 'unsubscribed'
			FROM devices d WHERE ps.tenant_id = $1 AND ps.endpoint_hash = $2 AND d.tenant_id = ps.tenant_id AND d.id = ps.device_id AND d.user_id = $3`,
			scope.tenantID, sum[:], u.ID)
		if err != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao remover"})
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

var (
	testMu   sync.Mutex
	testLast = map[uuid.UUID]time.Time{}
)

// TestNotificationHandler envia uma notificação de teste aos dispositivos do próprio utilizador.
func (h *Handler) TestNotificationHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scope, u, ok := notificationsScope(w, r)
		if !ok {
			return
		}
		if h.pusher == nil || !h.pusher.IsConfigured() {
			writeBrandingJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "as notificações push ainda não estão configuradas neste servidor"})
			return
		}
		testMu.Lock()
		if last, ok := testLast[u.ID]; ok && time.Since(last) < 10*time.Second {
			testMu.Unlock()
			w.Header().Set("Retry-After", "10")
			writeBrandingJSON(w, http.StatusTooManyRequests, map[string]string{"error": "espera uns segundos antes de testar outra vez"})
			return
		}
		if len(testLast) > 2000 {
			testLast = map[uuid.UUID]time.Time{}
		}
		testLast[u.ID] = time.Now()
		testMu.Unlock()

		rows, err := h.pool.Query(r.Context(), `SELECT ps.id, ps.endpoint, ps.p256dh_key, ps.auth_key FROM push_subscriptions ps
			JOIN devices d ON d.tenant_id = ps.tenant_id AND d.id = ps.device_id
			WHERE ps.tenant_id = $1 AND d.user_id = $2 AND ps.is_active`, scope.tenantID, u.ID)
		if err != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao enviar"})
			return
		}
		type sub struct {
			id                   uuid.UUID
			endpoint, p256, auth string
		}
		var subs []sub
		for rows.Next() {
			var s sub
			if rows.Scan(&s.id, &s.endpoint, &s.p256, &s.auth) == nil {
				subs = append(subs, s)
			}
		}
		rows.Close()
		sent := 0
		for _, s := range subs {
			code, err := h.pusher.SendToSubscription(r.Context(), s.id, s.endpoint, s.p256, s.auth,
				push.Payload{Title: "Vaago", Body: "As notificações estão a funcionar neste dispositivo.", Tag: "vaago-test", URL: "/"}, 300)
			if err == nil && code >= 200 && code < 300 {
				sent++
			}
		}
		writeBrandingJSON(w, http.StatusOK, map[string]int{"devices": len(subs), "sent": sent})
	}
}
