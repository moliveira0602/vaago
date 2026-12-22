package publicpage

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/skip2/go-qrcode"
)

type cached struct {
	body []byte
	at   time.Time
}

// Handler serve /b/{slug}, /b/{slug}/logo, /b/{slug}/qr.png, /sitemap.xml e /robots.txt.
type Handler struct {
	repo   *Repository
	cfg    Config
	logger *slog.Logger

	mu    sync.Mutex
	pages map[string]cached
	ttl   time.Duration

	// onView (opcional) regista uma visita à página; é chamado fora do pedido e nunca o atrasa.
	onView func(ctx context.Context, slug string)
	views  chan struct{}
	isBot  func(string) bool
}

// WithViewRecorder liga a contagem de visitas (sem dados pessoais; ignora robots e pré-visualizações).
func (h *Handler) WithViewRecorder(fn func(ctx context.Context, slug string), isBot func(string) bool) *Handler {
	h.onView, h.isBot = fn, isBot
	h.views = make(chan struct{}, 16) // limita a concorrência: o excesso descarta-se em vez de acumular
	return h
}

func (h *Handler) recordView(r *http.Request, slug string, isBot func(string) bool) {
	if h.onView == nil || r.Method != http.MethodGet || isBot(r.UserAgent()) || r.Header.Get("DNT") == "1" || r.Header.Get("Sec-GPC") == "1" {
		return
	}
	select {
	case h.views <- struct{}{}:
		go func() {
			defer func() { <-h.views }()
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			h.onView(ctx, slug)
		}()
	default:
	}
}

func NewHandler(pool *pgxpool.Pool, cfg Config, logger *slog.Logger) *Handler {
	return &Handler{repo: NewRepository(pool), cfg: cfg, logger: logger, pages: map[string]cached{}, ttl: 60 * time.Second}
}

func setCommon(w http.ResponseWriter) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
}

func (h *Handler) notFound(w http.ResponseWriter) {
	setCommon(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=60")
	w.Header().Set("X-Robots-Tag", "noindex")
	w.WriteHeader(http.StatusNotFound)
	_, _ = w.Write(RenderNotFound())
}

func (h *Handler) cachedPage(slug string) ([]byte, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	c, ok := h.pages[slug]
	if !ok || time.Since(c.at) > h.ttl {
		return nil, false
	}
	return c.body, true
}

func (h *Handler) storePage(slug string, body []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.pages) >= 256 { // limite simples: evita crescimento com slugs aleatórios válidos
		h.pages = map[string]cached{}
	}
	h.pages[slug] = cached{body: body, at: time.Now()}
}

func (h *Handler) PageHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		slug := strings.ToLower(chi.URLParam(r, "slug"))
		if !ValidSlug(slug) {
			h.notFound(w)
			return
		}
		body, ok := h.cachedPage(slug)
		if !ok {
			page, err := h.repo.Load(r.Context(), slug)
			if errors.Is(err, ErrNotFound) {
				h.notFound(w)
				return
			}
			if err != nil {
				h.logger.Error("página pública", "slug", slug, "error", err)
				http.Error(w, "erro temporário", http.StatusServiceUnavailable)
				return
			}
			body, err = Render(page, h.cfg)
			if err != nil {
				h.logger.Error("render página pública", "slug", slug, "error", err)
				http.Error(w, "erro temporário", http.StatusInternalServerError)
				return
			}
			h.storePage(slug, body)
		}
		setCommon(w)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", CSP())
		w.Header().Set("Cache-Control", "public, max-age=300, stale-while-revalidate=600")
		w.Header().Set("Content-Language", "pt-PT")
		_, _ = w.Write(body)
		h.recordView(r, slug, h.isBot)
	}
}

func (h *Handler) LogoHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ct, data, err := h.repo.Logo(r.Context(), strings.ToLower(chi.URLParam(r, "slug")))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		setCommon(w)
		w.Header().Set("Content-Type", ct)
		w.Header().Set("Cache-Control", "public, max-age=3600")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
		_, _ = w.Write(data)
	}
}

// QRPNG gera um QR Code (PNG) para o endereço dado.
func QRPNG(content string, size int) ([]byte, error) {
	return qrcode.Encode(content, qrcode.Medium, size)
}

func (h *Handler) QRHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		slug := strings.ToLower(chi.URLParam(r, "slug"))
		if !h.repo.SlugExists(r.Context(), slug) {
			http.NotFound(w, r)
			return
		}
		png, err := QRPNG(h.cfg.PageURL(slug), 512)
		if err != nil {
			http.Error(w, "erro temporário", http.StatusInternalServerError)
			return
		}
		setCommon(w)
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "public, max-age=86400")
		_, _ = w.Write(png)
	}
}

type urlSet struct {
	XMLName xml.Name     `xml:"urlset"`
	Xmlns   string       `xml:"xmlns,attr"`
	URLs    []sitemapURL `xml:"url"`
}
type sitemapURL struct {
	Loc     string `xml:"loc"`
	LastMod string `xml:"lastmod,omitempty"`
}

func (h *Handler) SitemapHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		entries, err := h.repo.Sitemap(r.Context())
		if err != nil {
			http.Error(w, "erro temporário", http.StatusServiceUnavailable)
			return
		}
		set := urlSet{Xmlns: "http://www.sitemaps.org/schemas/sitemap/0.9"}
		set.URLs = append(set.URLs, sitemapURL{Loc: h.cfg.SiteURL() + "/"}) // a home comercial
		set.URLs = append(set.URLs, sitemapURL{Loc: h.cfg.SiteURL() + "/termos/"}, sitemapURL{Loc: h.cfg.SiteURL() + "/privacidade/"})
		for _, e := range entries {
			set.URLs = append(set.URLs, sitemapURL{Loc: h.cfg.PageURL(e.Slug), LastMod: e.UpdatedAt.UTC().Format("2006-01-02")})
		}
		var buf bytes.Buffer
		buf.WriteString(xml.Header)
		enc := xml.NewEncoder(&buf)
		enc.Indent("", " ")
		if err := enc.Encode(set); err != nil {
			http.Error(w, "erro temporário", http.StatusInternalServerError)
			return
		}
		setCommon(w)
		w.Header().Set("Content-Type", "application/xml; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		_, _ = w.Write(buf.Bytes())
	}
}

// RobotsTxt: só as páginas públicas das barbearias são para indexar; apps privadas e API ficam de fora.
func (h *Handler) RobotsHandler() http.HandlerFunc {
	body := func(site string) string {
		return "User-agent: *\nAllow: /b/\nDisallow: /api/\nDisallow: /pitch/\n\nSitemap: " + site + "/sitemap.xml\n"
	}
	return func(w http.ResponseWriter, r *http.Request) {
		setCommon(w)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		_, _ = w.Write([]byte(body(h.cfg.SiteURL())))
	}
}
