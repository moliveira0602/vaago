package business

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/vaggo/backend/internal/auth"
	"github.com/vaggo/backend/internal/entitlements"
	"github.com/vaggo/backend/internal/publicpage"
	"github.com/vaggo/backend/internal/tenants"
)

type settingsPayload struct {
	RequireBookingApproval bool `json:"requireBookingApproval"`
	// MessagesEnabled liga as mensagens e os pedidos de horário dos clientes (ligado por defeito).
	MessagesEnabled bool `json:"messagesEnabled"`
}

// shopStatusView é o aviso Aberta/Fechada tal como a gestão o vê.
type shopStatusView struct {
	Mode    string     `json:"mode"` // "" (sem aviso) | "open" | "closed"
	Message string     `json:"message"`
	Until   *time.Time `json:"until,omitempty"`
}

type shopStatusRequest struct {
	Mode     string `json:"mode"`     // "" limpa o aviso
	Message  string `json:"message"`  // até 160 caracteres
	Duration string `json:"duration"` // "today" = até ao fim do dia (hora da barbearia); "manual" = até eu mudar
}

func (h *Handler) loadShopStatus(r *http.Request, tenantID any) (shopStatusView, error) {
	var v shopStatusView
	var mode string
	err := h.pool.QueryRow(r.Context(),
		`SELECT COALESCE(shop_status, ''), shop_status_message, shop_status_until FROM tenant_settings WHERE tenant_id = $1`, tenantID).
		Scan(&mode, &v.Message, &v.Until)
	if err != nil {
		return v, err
	}
	// Um aviso expirado conta como "sem aviso".
	if a := tenants.ActiveShopStatus(mode, v.Message, v.Until, time.Now()); a != nil {
		v.Mode = a.Mode
	} else {
		v = shopStatusView{}
	}
	return v, nil
}

// GetShopStatusHandler devolve o aviso Aberta/Fechada atual (dono/gerente).
func (h *Handler) GetShopStatusHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scope, ok := resolveAuthorizedTenant(r)
		if !ok || !canManageAccess(scope.role) {
			writeBrandingJSON(w, http.StatusForbidden, map[string]string{"error": "sem permissão para ver o aviso"})
			return
		}
		v, err := h.loadShopStatus(r, scope.tenantID)
		if err != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao carregar o aviso"})
			return
		}
		writeBrandingJSON(w, http.StatusOK, v)
	}
}

// UpdateShopStatusHandler define ou limpa o aviso Aberta/Fechada que os clientes veem na página e na app de marcação.
// É só informação: não bloqueia marcações.
func (h *Handler) UpdateShopStatusHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scope, ok := resolveAuthorizedTenant(r)
		if !ok || !canManageAccess(scope.role) {
			writeBrandingJSON(w, http.StatusForbidden, map[string]string{"error": "sem permissão para alterar o aviso"})
			return
		}
		var req shopStatusRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048)).Decode(&req); err != nil {
			writeBrandingJSON(w, http.StatusBadRequest, map[string]string{"error": "pedido inválido"})
			return
		}
		req.Mode = strings.TrimSpace(req.Mode)
		req.Message = strings.TrimSpace(req.Message)
		if req.Mode != "" && req.Mode != "open" && req.Mode != "closed" {
			writeBrandingJSON(w, http.StatusBadRequest, map[string]string{"error": "estado inválido"})
			return
		}
		if utf8.RuneCountInString(req.Message) > 160 {
			writeBrandingJSON(w, http.StatusBadRequest, map[string]string{"error": "a mensagem pode ter no máximo 160 caracteres"})
			return
		}
		for _, c := range req.Message {
			if c < 0x20 || c == 0x7f {
				writeBrandingJSON(w, http.StatusBadRequest, map[string]string{"error": "a mensagem tem caracteres inválidos"})
				return
			}
		}
		if req.Duration != "" && req.Duration != "today" && req.Duration != "manual" {
			writeBrandingJSON(w, http.StatusBadRequest, map[string]string{"error": "duração inválida"})
			return
		}
		var until *time.Time
		var mode any
		if req.Mode == "" {
			req.Message = "" // limpar o aviso apaga também a mensagem
		} else {
			mode = req.Mode
			if req.Duration == "today" {
				var tz string
				_ = h.pool.QueryRow(r.Context(), `SELECT timezone FROM tenants WHERE id = $1`, scope.tenantID).Scan(&tz)
				loc, err := time.LoadLocation(tz)
				if err != nil {
					loc = time.UTC
				}
				now := time.Now().In(loc)
				end := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, loc).UTC()
				until = &end
			}
		}
		tx, err := h.pool.Begin(r.Context())
		if err != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao guardar o aviso"})
			return
		}
		defer func() { _ = tx.Rollback(r.Context()) }()
		actor, _ := auth.UserFromContext(r.Context())
		if _, err := tx.Exec(r.Context(),
			`UPDATE tenant_settings SET shop_status = $2, shop_status_message = $3, shop_status_until = $4, updated_at = now() WHERE tenant_id = $1`,
			scope.tenantID, mode, req.Message, until); err != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao guardar o aviso"})
			return
		}
		if _, err := tx.Exec(r.Context(),
			`INSERT INTO audit_logs (tenant_id, actor_user_id, action, resource_type, resource_id, metadata)
			 VALUES ($1, $2, 'tenant.shop_status_updated', 'tenant_settings', $3, jsonb_build_object('mode', $4::text, 'hasMessage', $5::boolean))`,
			scope.tenantID, actor.ID, scope.tenantID.String(), req.Mode, req.Message != ""); err != nil || tx.Commit(r.Context()) != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao guardar o aviso"})
			return
		}
		v, _ := h.loadShopStatus(r, scope.tenantID)
		writeBrandingJSON(w, http.StatusOK, v)
	}
}

// settingsUpdate: só se altera o que vem no pedido (cada interruptor da app envia apenas o seu campo).
type settingsUpdate struct {
	RequireBookingApproval *bool `json:"requireBookingApproval"`
	MessagesEnabled        *bool `json:"messagesEnabled"`
}

// GetSettingsHandler devolve as definições de marcação da barbearia (só dono/gerente).
func (h *Handler) GetSettingsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scope, ok := resolveAuthorizedTenant(r)
		if !ok || !canManageAccess(scope.role) {
			writeBrandingJSON(w, http.StatusForbidden, map[string]string{"error": "sem permissão para ver as definições"})
			return
		}
		var s settingsPayload
		err := h.pool.QueryRow(r.Context(),
			`SELECT require_booking_approval, messages_enabled FROM tenant_settings WHERE tenant_id = $1`, scope.tenantID).Scan(&s.RequireBookingApproval, &s.MessagesEnabled)
		if err != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao carregar as definições"})
			return
		}
		writeBrandingJSON(w, http.StatusOK, s)
	}
}

// UpdateSettingsHandler guarda as definições de marcação (só dono/gerente).
// Só afeta marcações novas: as pendentes ficam à espera de serem aceites.
func (h *Handler) UpdateSettingsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scope, ok := resolveAuthorizedTenant(r)
		if !ok || !canManageAccess(scope.role) {
			writeBrandingJSON(w, http.StatusForbidden, map[string]string{"error": "sem permissão para alterar as definições"})
			return
		}
		var req settingsUpdate
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req); err != nil {
			writeBrandingJSON(w, http.StatusBadRequest, map[string]string{"error": "pedido inválido"})
			return
		}
		tx, err := h.pool.Begin(r.Context())
		if err != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao guardar as definições"})
			return
		}
		defer func() { _ = tx.Rollback(r.Context()) }()
		actor, _ := auth.UserFromContext(r.Context())
		if _, err := tx.Exec(r.Context(),
			`UPDATE tenant_settings SET require_booking_approval = COALESCE($2, require_booking_approval),
			        messages_enabled = COALESCE($3, messages_enabled), updated_at = now() WHERE tenant_id = $1`,
			scope.tenantID, req.RequireBookingApproval, req.MessagesEnabled); err != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao guardar as definições"})
			return
		}
		if _, err := tx.Exec(r.Context(),
			`INSERT INTO audit_logs (tenant_id, actor_user_id, action, resource_type, resource_id, metadata)
			 VALUES ($1, $2, 'tenant.settings_updated', 'tenant_settings', $3, jsonb_strip_nulls(jsonb_build_object('requireBookingApproval', $4::boolean, 'messagesEnabled', $5::boolean)))`,
			scope.tenantID, actor.ID, scope.tenantID.String(), req.RequireBookingApproval, req.MessagesEnabled); err != nil || tx.Commit(r.Context()) != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao guardar as definições"})
			return
		}
		var out settingsPayload
		if err := h.pool.QueryRow(r.Context(), `SELECT require_booking_approval, messages_enabled FROM tenant_settings WHERE tenant_id = $1`, scope.tenantID).
			Scan(&out.RequireBookingApproval, &out.MessagesEnabled); err != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao carregar as definições"})
			return
		}
		writeBrandingJSON(w, http.StatusOK, out)
	}
}

// GetSubscriptionHandler devolve o plano da barbearia e a utilização dos limites (qualquer perfil de gestão).
func (h *Handler) GetSubscriptionHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scope, ok := resolveAuthorizedTenant(r)
		if !ok || !canManageAccess(scope.role) {
			writeBrandingJSON(w, http.StatusForbidden, map[string]string{"error": "sem permissão para ver a subscrição"})
			return
		}
		e, err := entitlements.Load(r.Context(), h.pool, scope.tenantID, time.Now())
		if err != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao carregar a subscrição"})
			return
		}
		var active int
		_ = h.pool.QueryRow(r.Context(), `SELECT count(*) FROM professionals WHERE tenant_id = $1 AND is_active = true`, scope.tenantID).Scan(&active)
		writeBrandingJSON(w, http.StatusOK, map[string]any{"entitlements": e, "usage": map[string]int{"activeProfessionals": active}})
	}
}

type sharePayload struct {
	Slug         string `json:"slug"`
	PageURL      string `json:"pageUrl"`
	BookingURL   string `json:"bookingUrl"`
	WhatsAppURL  string `json:"whatsappUrl"`
	FacebookURL  string `json:"facebookUrl"`
	EmbedSnippet string `json:"embedSnippet"`
	QRPath       string `json:"qrPath"`
}

func (h *Handler) shareFor(r *http.Request, tenantID any) (slug, name string, err error) {
	err = h.pool.QueryRow(r.Context(), `SELECT slug, name FROM tenants WHERE id = $1`, tenantID).Scan(&slug, &name)
	return
}

// GetShareHandler devolve o link público, o QR Code e os atalhos de partilha da barbearia.
func (h *Handler) GetShareHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scope, ok := resolveAuthorizedTenant(r)
		if !ok || !canManageAccess(scope.role) {
			writeBrandingJSON(w, http.StatusForbidden, map[string]string{"error": "sem permissão para ver a partilha"})
			return
		}
		slug, name, err := h.shareFor(r, scope.tenantID)
		if err != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao carregar a partilha"})
			return
		}
		pageURL, bookingURL := h.publicPages.PageURL(slug), h.publicPages.BookingURL(slug)
		wa, fb := publicpage.ShareLinks(name, pageURL)
		writeBrandingJSON(w, http.StatusOK, sharePayload{
			Slug: slug, PageURL: pageURL, BookingURL: bookingURL, WhatsAppURL: wa, FacebookURL: fb,
			EmbedSnippet: `<a href="` + pageURL + `" target="_blank" rel="noopener">Marcar na ` + htmlEscape(name) + `</a>`,
			QRPath:       "/api/v1/business/share/qr.png",
		})
	}
}

// GetShareQRHandler devolve o QR Code em PNG (no mesmo domínio, para a CSP da app o aceitar).
func (h *Handler) GetShareQRHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scope, ok := resolveAuthorizedTenant(r)
		if !ok || !canManageAccess(scope.role) {
			http.Error(w, "sem permissão", http.StatusForbidden)
			return
		}
		slug, _, err := h.shareFor(r, scope.tenantID)
		if err != nil {
			http.Error(w, "erro temporário", http.StatusInternalServerError)
			return
		}
		png, err := publicpage.QRPNG(h.publicPages.PageURL(slug), 768)
		if err != nil {
			http.Error(w, "erro temporário", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "private, max-age=3600")
		w.Header().Set("Content-Disposition", `inline; filename="`+slug+`-qr.png"`)
		_, _ = w.Write(png)
	}
}

func htmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(s)
}
