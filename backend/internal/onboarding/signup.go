package onboarding

import (
	"context"
	"encoding/json"
	"errors"
	"html"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vaggo/backend/internal/auth"
	"github.com/vaggo/backend/internal/entitlements"
	"github.com/vaggo/backend/internal/mailer"
	"github.com/vaggo/backend/internal/security"
)

// TermsVersion identifica a versão dos Termos e da Política de Privacidade aceites no registo.
const TermsVersion = "2026-12"

// SignupFlag é o interruptor global (Superadmin → Funcionalidades). Desligado até haver documentos legais.
const SignupFlag = "self_signup"

var (
	slugRe  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,61}[a-z0-9]$`)
	emailRe = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)

	reserved = map[string]bool{}
)

func init() {
	for _, s := range strings.Fields(`www app admin api b pitch mail smtp imap pop ftp cpanel webmail whm autodiscover autoconfig
		static assets cdn vaago suporte support ajuda help blog docs status dev staging test demo painel login registo signup
		ns1 ns2 localhost root _api well-known sitemap robots`) {
		reserved[s] = true
	}
}

// window é um limitador simples de janela deslizante (em memória; o processo da API é único).
type window struct {
	mu    sync.Mutex
	hits  map[string][]time.Time
	limit int
	span  time.Duration
}

func newWindow(limit int, span time.Duration) *window {
	return &window{hits: map[string][]time.Time{}, limit: limit, span: span}
}

// allow regista uma tentativa e diz se ainda está dentro do limite.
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
	if len(w.hits) > 5000 { // evita crescimento com muitas chaves
		w.hits = map[string][]time.Time{key: w.hits[key]}
	}
	return true
}

type Signup struct {
	pool       *pgxpool.Pool
	auth       *auth.Service
	mail       *mailer.Mailer
	notify     string
	baseDomain string
	logger     *slog.Logger
	perIP      *window
	global     *window
	check      *window
}

func NewSignup(pool *pgxpool.Pool, authSvc *auth.Service, mail *mailer.Mailer, notifyEmail, baseDomain string, logger *slog.Logger) *Signup {
	return &Signup{
		pool: pool, auth: authSvc, mail: mail, notify: notifyEmail, baseDomain: baseDomain, logger: logger,
		perIP: newWindow(5, time.Hour), global: newWindow(100, 24*time.Hour), check: newWindow(60, time.Minute),
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Signup) enabled(ctx context.Context) bool {
	var on bool
	err := s.pool.QueryRow(ctx, `SELECT enabled_globally FROM feature_flags WHERE key = $1`, SignupFlag).Scan(&on)
	return err == nil && on
}

// StatusHandler diz à app se deve mostrar "Criar conta".
func (s *Signup) StatusHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]bool{"enabled": s.enabled(r.Context())})
	}
}

func slugProblem(slug string) string {
	switch {
	case !slugRe.MatchString(slug):
		return "usa 3 a 63 caracteres: letras minúsculas, números e hífens"
	case reserved[slug]:
		return "este endereço está reservado"
	}
	return ""
}

// AvailableHandler indica se um endereço (slug) está livre.
func (s *Signup) AvailableHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.enabled(r.Context()) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "o registo online ainda não está disponível"})
			return
		}
		if !s.check.allow(auth.ClientIP(r)) {
			w.Header().Set("Retry-After", "60")
			writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "demasiados pedidos"})
			return
		}
		slug := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("slug")))
		if p := slugProblem(slug); p != "" {
			writeJSON(w, http.StatusOK, map[string]any{"available": false, "reason": p})
			return
		}
		var taken bool
		if err := s.pool.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM tenants WHERE slug = $1)`, slug).Scan(&taken); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro temporário"})
			return
		}
		out := map[string]any{"available": !taken}
		if taken {
			out["reason"] = "este endereço já está em uso"
		}
		writeJSON(w, http.StatusOK, out)
	}
}

type signupRequest struct {
	Name        string `json:"name"`
	Slug        string `json:"slug"`
	OwnerName   string `json:"ownerName"`
	Email       string `json:"email"`
	Password    string `json:"password"`
	AcceptTerms bool   `json:"acceptTerms"`
	Website     string `json:"website"` // campo-isco: pessoas não o veem nem preenchem
}

func isUnique(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23505"
}

// SignupHandler cria a barbearia (em onboarding, não pública), o dono, o trial e inicia sessão.
func (s *Signup) SignupHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.enabled(r.Context()) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "o registo online ainda não está disponível"})
			return
		}
		var req signupRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "pedido inválido"})
			return
		}
		if req.Website != "" { // robô: responde como se tivesse corrido bem, sem criar nada
			writeJSON(w, http.StatusCreated, map[string]string{"slug": "ok"})
			return
		}
		req.Name, req.OwnerName = strings.TrimSpace(req.Name), strings.TrimSpace(req.OwnerName)
		req.Slug, req.Email = strings.ToLower(strings.TrimSpace(req.Slug)), strings.ToLower(strings.TrimSpace(req.Email))
		bad := func(msg string) { writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg}) }
		switch {
		case utf8.RuneCountInString(req.Name) < 2 || utf8.RuneCountInString(req.Name) > 120:
			bad("indica o nome da barbearia")
			return
		case slugProblem(req.Slug) != "":
			bad("endereço inválido: " + slugProblem(req.Slug))
			return
		case utf8.RuneCountInString(req.OwnerName) < 2 || utf8.RuneCountInString(req.OwnerName) > 120:
			bad("indica o teu nome")
			return
		case !emailRe.MatchString(req.Email) || len(req.Email) > 254:
			bad("indica um e-mail válido")
			return
		case len(req.Password) < 12 || len(req.Password) > 200:
			bad("a palavra-passe deve ter pelo menos 12 caracteres")
			return
		case !req.AcceptTerms:
			bad("tens de aceitar os Termos e a Política de Privacidade")
			return
		}
		// Só os pedidos válidos gastam quota: quem corrige gralhas não fica bloqueado, e a validação não toca na base de dados.
		if !s.perIP.allow(auth.ClientIP(r)) || !s.global.allow("all") {
			w.Header().Set("Retry-After", "3600")
			writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "demasiados registos; tenta novamente mais tarde"})
			return
		}
		hash, err := security.HashPassword(req.Password)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao criar a conta"})
			return
		}
		ctx := r.Context()
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao criar a conta"})
			return
		}
		defer func() { _ = tx.Rollback(ctx) }()
		fail := func(err error) {
			if isUnique(err) || errors.Is(err, pgx.ErrNoRows) {
				writeJSON(w, http.StatusConflict, map[string]string{"error": "o endereço ou o e-mail já estão em uso"})
				return
			}
			s.logger.Error("registo de barbearia", "error", err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao criar a conta"})
		}
		var tenantID, ownerID uuid.UUID
		if err := tx.QueryRow(ctx, `INSERT INTO tenants (slug, name, status) VALUES ($1, $2, 'onboarding') RETURNING id`, req.Slug, req.Name).Scan(&tenantID); err != nil {
			fail(err)
			return
		}
		for _, q := range []string{
			`INSERT INTO tenant_settings (tenant_id) VALUES ($1)`,
			`INSERT INTO tenant_branding (tenant_id, primary_color, primary_dark_color, primary_light_color, background_color, surface_color)
			 VALUES ($1, '#142C24', '#0D1F19', '#E6EEE3', '#F7F7F2', '#FFFFFF')`,
			`INSERT INTO locations (tenant_id, name, address_line1, city) SELECT id, name, '` + placeholderAddress + `', 'Lisboa' FROM tenants WHERE id = $1`,
			`INSERT INTO tenant_onboarding (tenant_id, terms_accepted_at, terms_version) VALUES ($1, now(), '` + TermsVersion + `')`,
		} {
			if _, err := tx.Exec(ctx, q, tenantID); err != nil {
				fail(err)
				return
			}
		}
		if err := entitlements.Assign(ctx, tx, entitlements.AssignInput{TenantID: tenantID, PlanKey: "solo", Status: "trialing", TrialDays: 7}, time.Now()); err != nil {
			fail(err)
			return
		}
		// Nunca reutiliza contas existentes.
		if err := tx.QueryRow(ctx, `INSERT INTO users (email, password_hash, full_name) VALUES ($1, $2, $3) RETURNING id`, req.Email, hash, req.OwnerName).Scan(&ownerID); err != nil {
			fail(err)
			return
		}
		if _, err := tx.Exec(ctx, `INSERT INTO tenant_memberships (tenant_id, user_id, role) VALUES ($1, $2, 'owner'::user_role)`, tenantID, ownerID); err != nil {
			fail(err)
			return
		}
		if _, err := tx.Exec(ctx, `INSERT INTO audit_logs (tenant_id, actor_user_id, action, resource_type, resource_id, metadata)
			VALUES ($1, $2, 'tenant.self_signup', 'tenant', $3, jsonb_build_object('slug', $4::text, 'termsVersion', $5::text))`,
			tenantID, ownerID, req.Slug, req.Slug, TermsVersion); err != nil {
			fail(err)
			return
		}
		if err := tx.Commit(ctx); err != nil {
			fail(err)
			return
		}
		if err := s.auth.StartSession(ctx, w, r, ownerID); err != nil {
			s.logger.Error("sessão após registo", "error", err)
		}
		go s.notifyTeam(req.Name, req.Slug)
		go s.welcomeOwner(req.Email, req.OwnerName, req.Name)
		writeJSON(w, http.StatusCreated, map[string]string{"slug": req.Slug})
	}
}

// notifyTeam avisa a equipa para preparar o endereço <slug>.<domínio> (o DNS é gerido fora da plataforma).
func (s *Signup) notifyTeam(name, slug string) {
	if s.mail == nil || !s.mail.Enabled() || s.notify == "" {
		s.logger.Warn("nova barbearia registada sem aviso por e-mail (SMTP/NOTIFY_EMAIL em falta)", "slug", slug)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	host := slug + "." + s.baseDomain
	text := "Nova barbearia registada: " + name + "\n\nEndereço pedido: " + host +
		"\n\nPara a barbearia poder publicar a página de marcações, é preciso criar o subdomínio " + host +
		" (DNS, subdomínio no cPanel e cópia da app do cliente). Passos em deploy/vps/README.md, secção \"Nova barbearia\"." +
		"\n\nA barbearia vê o estado no cartão de onboarding e só consegue publicar quando " + host + " responder."
	if err := s.mail.Send(ctx, mailer.Message{To: s.notify, Subject: "Vaago: nova barbearia registada (" + slug + ")", Text: text}); err != nil {
		s.logger.Error("aviso de nova barbearia", "slug", slug, "error", err)
	}
}

// welcomeOwner envia ao dono o e-mail de boas-vindas, com os primeiros passos. É em segundo plano e nunca
// falha o registo: se o e-mail não sair, o cartão de onboarding na app diz o mesmo.
func (s *Signup) welcomeOwner(to, ownerName, shop string) {
	if s.mail == nil || !s.mail.Enabled() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	scheme := "https"
	if s.baseDomain == "localhost" {
		scheme = "http"
	}
	appURL := scheme + "://app." + s.baseDomain
	first := ""
	if f := strings.Fields(ownerName); len(f) > 0 {
		first = ", " + f[0]
	}
	text := "Olá" + first + ".\n\nA conta de " + shop + " está criada e os teus 7 dias de experimentação já começaram. Sem cartão e sem fidelização.\n\n" +
		"Para receberes a primeira marcação:\n" +
		"1. Entra na app: " + appURL + "\n" +
		"2. Segue o cartão \"Põe a tua barbearia a funcionar\": serviços, equipa e horários.\n" +
		"3. Publica a página e partilha o link ou o QR Code com os teus clientes.\n\n" +
		"Se precisares de ajuda, responde a este e-mail.\n\nVaago"
	html := `<div style="font-family:Arial,Helvetica,sans-serif;max-width:520px;margin:auto;color:#142C24;font-size:16px;line-height:1.5">` +
		`<p>Olá` + htmlEscape(first) + `.</p>` +
		`<p>A conta de <strong>` + htmlEscape(shop) + `</strong> está criada e os teus <strong>7 dias de experimentação</strong> já começaram. Sem cartão e sem fidelização.</p>` +
		`<p>Para receberes a primeira marcação:</p><ol><li>Entra na app.</li><li>Segue o cartão «Põe a tua barbearia a funcionar»: serviços, equipa e horários.</li><li>Publica a página e partilha o link ou o QR Code com os teus clientes.</li></ol>` +
		`<p style="margin:24px 0"><a href="` + htmlEscape(appURL) + `" style="background:#142C24;color:#fff;text-decoration:none;padding:14px 24px;border-radius:999px;font-weight:700;display:inline-block">Abrir a Vaago</a></p>` +
		`<p style="font-size:14px;color:#46544d">Se precisares de ajuda, responde a este e-mail.</p></div>`
	if err := s.mail.Send(ctx, mailer.Message{To: to, Subject: "Bem-vindo à Vaago: os teus 7 dias começaram", Text: text, HTML: html}); err != nil {
		s.logger.Error("e-mail de boas-vindas", "error", err)
	}
}

func htmlEscape(v string) string { return html.EscapeString(v) }
