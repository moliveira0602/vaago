package tenants

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type contextKey string

const tenantContextKey contextKey = "tenant_context"

type Tenant struct {
	ID       uuid.UUID `json:"id"`
	Slug     string    `json:"slug"`
	Name     string    `json:"name"`
	Status   string    `json:"status"`
	Timezone string    `json:"timezone"`
	Locale   string    `json:"locale"`
	Currency string    `json:"currency"`
	Phone    *string   `json:"phone,omitempty"`
}

type Branding struct {
	LogoURL           *string `json:"logoUrl,omitempty"`
	CoverPhotoURL     *string `json:"coverPhotoUrl,omitempty"`
	PrimaryColor      string  `json:"primaryColor"`
	PrimaryDarkColor  string  `json:"primaryDarkColor"`
	PrimaryLightColor string  `json:"primaryLightColor"`
	BackgroundColor   string  `json:"backgroundColor"`
	SurfaceColor      string  `json:"surfaceColor"`
}

// ShopStatus é o aviso manual da barbearia aos clientes (Aberta/Fechada + mensagem curta).
type ShopStatus struct {
	Mode    string     `json:"mode"` // "open" | "closed"
	Message string     `json:"message,omitempty"`
	Until   *time.Time `json:"until,omitempty"`
}

// ActiveShopStatus devolve o aviso se existir e ainda não tiver expirado; senão nil.
func ActiveShopStatus(mode, message string, until *time.Time, now time.Time) *ShopStatus {
	if mode != "open" && mode != "closed" {
		return nil
	}
	if until != nil && !until.After(now) {
		return nil
	}
	return &ShopStatus{Mode: mode, Message: strings.TrimSpace(message), Until: until}
}

type PublicProfile struct {
	Tenant
	Address                 *string     `json:"address,omitempty"`
	City                    *string     `json:"city,omitempty"`
	CancellationNoticeHours int         `json:"cancellationNoticeHours"`
	CancellationPolicyText  *string     `json:"cancellationPolicyText,omitempty"`
	Branding                Branding    `json:"branding"`
	Rating                  Rating      `json:"rating"`
	ShopStatus              *ShopStatus `json:"shopStatus,omitempty"`
	MessagesEnabled         bool        `json:"messagesEnabled"`
}

// Rating resume as avaliações visíveis da barbearia.
type Rating struct {
	Average float64 `json:"average"`
	Count   int     `json:"count"`
}

type Repository struct {
	pool *pgxpool.Pool
}

func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

func (r *Repository) ResolveByHostOrSlug(ctx context.Context, host, slug string) (*Tenant, error) {
	cleanHost := strings.Split(strings.ToLower(strings.TrimSpace(host)), ":")[0]

	const query = `
		SELECT t.id, t.slug, t.name, t.status::text, t.timezone, t.locale, t.currency, t.phone_e164
		FROM tenants t
		LEFT JOIN tenant_domains td ON td.tenant_id = t.id AND td.domain = $1
		WHERE t.status = 'active'
		  AND (td.domain IS NOT NULL OR ($2 <> '' AND t.slug = $2))
		LIMIT 1
	`
	var t Tenant
	err := r.pool.QueryRow(ctx, query, cleanHost, slug).Scan(
		&t.ID, &t.Slug, &t.Name, &t.Status, &t.Timezone, &t.Locale, &t.Currency, &t.Phone,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return &t, nil
}

func (r *Repository) GetPublicProfile(ctx context.Context, tenantID uuid.UUID) (*PublicProfile, error) {
	const query = `
		SELECT t.id, t.slug, t.name, t.status::text, t.timezone, t.locale, t.currency, t.phone_e164,
		       l.address_line1, l.city, ts.cancellation_notice_hours, ts.cancellation_policy_text,
		       COALESCE('data:' || tl.content_type || ';base64,' || translate(encode(tl.data, 'base64'), E'\n', ''), b.logo_url),
		       COALESCE('/api/v1/public/images/cover?v=' || ti.etag, b.cover_photo_url), b.primary_color, b.primary_dark_color,
		       b.primary_light_color, b.background_color, b.surface_color,
		       COALESCE(ts.shop_status, ''), ts.shop_status_message, ts.shop_status_until, ts.messages_enabled
		FROM tenants t
		LEFT JOIN locations l ON l.tenant_id = t.id AND l.is_primary = true
		JOIN tenant_settings ts ON ts.tenant_id = t.id
		JOIN tenant_branding b ON b.tenant_id = t.id
		LEFT JOIN tenant_logos tl ON tl.tenant_id = t.id
		LEFT JOIN tenant_images ti ON ti.tenant_id = t.id AND ti.kind = 'cover' AND ti.ref_id = t.id
		WHERE t.id = $1 AND t.status = 'active'
		LIMIT 1
	`
	var p PublicProfile
	var statusMode, statusMessage string
	var statusUntil *time.Time
	err := r.pool.QueryRow(ctx, query, tenantID).Scan(
		&p.ID, &p.Slug, &p.Name, &p.Status, &p.Timezone, &p.Locale, &p.Currency, &p.Phone,
		&p.Address, &p.City,
		&p.CancellationNoticeHours, &p.CancellationPolicyText,
		&p.Branding.LogoURL, &p.Branding.CoverPhotoURL,
		&p.Branding.PrimaryColor, &p.Branding.PrimaryDarkColor,
		&p.Branding.PrimaryLightColor, &p.Branding.BackgroundColor, &p.Branding.SurfaceColor,
		&statusMode, &statusMessage, &statusUntil, &p.MessagesEnabled,
	)
	if err != nil {
		return nil, err
	}
	p.ShopStatus = ActiveShopStatus(statusMode, statusMessage, statusUntil, time.Now())
	_ = r.pool.QueryRow(ctx, `SELECT COALESCE(ROUND(AVG(rating)::numeric, 1), 0)::float8, COUNT(*) FROM reviews WHERE tenant_id = $1 AND is_visible`, tenantID).Scan(&p.Rating.Average, &p.Rating.Count)
	return &p, nil
}

// ContextWithTenant devolve um contexto com a barbearia já resolvida (usado por testes e por rotas internas).
func ContextWithTenant(ctx context.Context, t *Tenant) context.Context {
	return context.WithValue(ctx, tenantContextKey, t)
}

func FromContext(ctx context.Context) (*Tenant, bool) {
	t, ok := ctx.Value(tenantContextKey).(*Tenant)
	return t, ok && t != nil
}

func ExtractSubdomainSlug(host, baseDomain string) string {
	cleanHost := strings.Split(strings.ToLower(strings.TrimSpace(host)), ":")[0]
	suffix := "." + strings.ToLower(baseDomain)
	if strings.HasSuffix(cleanHost, suffix) {
		sub := strings.TrimSuffix(cleanHost, suffix)
		if sub != "" && sub != "www" && sub != "app" && sub != "admin" {
			return sub
		}
	}
	return ""
}

func TenantMiddleware(repo *Repository, baseDomain string, allowDevHeader bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			slug := ExtractSubdomainSlug(r.Host, baseDomain)
			if slug == "" && allowDevHeader {
				slug = strings.TrimSpace(r.Header.Get("X-Tenant-Slug"))
			}

			t, err := repo.ResolveByHostOrSlug(r.Context(), r.Host, slug)
			if err != nil {
				http.Error(w, `{"error":"erro interno ao resolver estabelecimento"}`, http.StatusInternalServerError)
				return
			}
			if t == nil {
				http.Error(w, `{"error":"estabelecimento não encontrado"}`, http.StatusNotFound)
				return
			}
			ctx := context.WithValue(r.Context(), tenantContextKey, t)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func PublicProfileHandler(repo *Repository) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, ok := FromContext(r.Context())
		if !ok {
			http.Error(w, `{"error":"estabelecimento não resolvido"}`, http.StatusBadRequest)
			return
		}
		profile, err := repo.GetPublicProfile(r.Context(), t.ID)
		if err != nil {
			http.Error(w, `{"error":"perfil não encontrado"}`, http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(profile)
	}
}

func PublicManifestHandler(repo *Repository) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, ok := FromContext(r.Context())
		if !ok {
			http.Error(w, `{"error":"estabelecimento não resolvido"}`, http.StatusBadRequest)
			return
		}
		profile, err := repo.GetPublicProfile(r.Context(), t.ID)
		if err != nil {
			http.Error(w, `{"error":"perfil não encontrado"}`, http.StatusNotFound)
			return
		}
		manifest := map[string]any{
			"id":               "/" + profile.Slug,
			"name":             "Vaago",
			"short_name":       "Vaago",
			"description":      "Marcações rápidas em " + profile.Name,
			"start_url":        "/?source=pwa",
			"scope":            "/",
			"display":          "standalone",
			"orientation":      "portrait",
			"theme_color":      profile.Branding.PrimaryColor,
			"background_color": profile.Branding.BackgroundColor,
			"icons": []map[string]string{
				{"src": "/icons/vaago-icon-192.png", "sizes": "192x192", "type": "image/png", "purpose": "any"},
				{"src": "/icons/vaago-icon-512.png", "sizes": "512x512", "type": "image/png", "purpose": "any"},
				{"src": "/icons/vaago-icon-512.png", "sizes": "512x512", "type": "image/png", "purpose": "maskable"},
			},
		}
		w.Header().Set("Content-Type", "application/manifest+json")
		_ = json.NewEncoder(w).Encode(manifest)
	}
}
