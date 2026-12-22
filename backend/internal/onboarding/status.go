// Package onboarding acompanha uma barbearia desde o registo até à primeira marcação.
// O progresso é derivado dos dados reais (serviços, profissionais, horários, marcações): nada é
// "marcado como feito" à mão, exceto a partilha do link e a publicação, que são ações explícitas.
package onboarding

import (
	"context"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

const placeholderAddress = "Morada por definir"

type Step struct {
	Key     string `json:"key"`
	Title   string `json:"title"`
	Hint    string `json:"hint"`
	Done    bool   `json:"done"`
	Blocked string `json:"blocked,omitempty"` // motivo, quando o passo ainda não pode avançar
}

type Establishment struct {
	Phone      string `json:"phone"`
	Address    string `json:"address"`
	City       string `json:"city"`
	PostalCode string `json:"postalCode"`
}

type Status struct {
	Steps         []Step        `json:"steps"`
	Done          int           `json:"done"`
	Total         int           `json:"total"`
	Percent       int           `json:"percent"`
	Complete      bool          `json:"complete"`  // os 8 passos
	CoreDone      bool          `json:"coreDone"`  // configuração inicial (passos 2 a 5)
	Dismissed     bool          `json:"dismissed"` // o dono escondeu o cartão
	TenantStatus  string        `json:"tenantStatus"`
	SiteReady     bool          `json:"siteReady"`
	PageURL       string        `json:"pageUrl"`
	BookingURL    string        `json:"bookingUrl"`
	Establishment Establishment `json:"establishment"`
}

// URLs resolve os endereços públicos de uma barbearia.
type URLs interface {
	PageURL(slug string) string
	BookingURL(slug string) string
}

// Checker diz se o endereço de marcações da barbearia (<slug>.<domínio>) já está a responder.
type Checker struct {
	BaseDomain string
	client     *http.Client
	mu         sync.Mutex
	cache      map[string]checkEntry
}

type checkEntry struct {
	ok bool
	at time.Time
}

func NewChecker(baseDomain string) *Checker {
	return &Checker{
		BaseDomain: baseDomain,
		cache:      map[string]checkEntry{},
		client: &http.Client{
			Timeout: 4 * time.Second,
			// Nunca segue redirecionamentos: o endereço tem de responder por si.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
			Transport: &http.Transport{
				DialContext:         (&net.Dialer{Timeout: 3 * time.Second}).DialContext,
				TLSHandshakeTimeout: 3 * time.Second,
			},
		},
	}
}

// Ready: em desenvolvimento (localhost) não há subdomínios, por isso considera-se pronto.
func (c *Checker) Ready(ctx context.Context, slug string) bool {
	if c.BaseDomain == "" || c.BaseDomain == "localhost" {
		return true
	}
	c.mu.Lock()
	if e, ok := c.cache[slug]; ok && time.Since(e.at) < 20*time.Second {
		c.mu.Unlock()
		return e.ok
	}
	c.mu.Unlock()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+slug+"."+c.BaseDomain+"/", nil)
	ok := false
	if err == nil {
		if res, err := c.client.Do(req); err == nil {
			_ = res.Body.Close()
			ok = res.StatusCode == http.StatusOK && strings.HasPrefix(res.Header.Get("Content-Type"), "text/html")
		}
	}
	c.mu.Lock()
	if len(c.cache) > 512 {
		c.cache = map[string]checkEntry{}
	}
	c.cache[slug] = checkEntry{ok: ok, at: time.Now()}
	c.mu.Unlock()
	return ok
}

// Load calcula o estado do onboarding de uma barbearia.
func Load(ctx context.Context, pool *pgxpool.Pool, tenantID uuid.UUID, urls URLs, checker *Checker) (*Status, string, error) {
	var slug, tenantStatus, phone, address, city, postal string
	var hasServices, hasPros, hasHours, hasBooking, shared, dismissed bool
	err := pool.QueryRow(ctx, `
		SELECT t.slug, t.status::text, COALESCE(t.phone_e164, ''),
		       COALESCE(l.address_line1, ''), COALESCE(l.city, ''), COALESCE(l.postal_code, ''),
		       EXISTS (SELECT 1 FROM services s WHERE s.tenant_id = t.id AND s.is_active),
		       EXISTS (SELECT 1 FROM professionals p WHERE p.tenant_id = t.id AND p.is_active),
		       EXISTS (SELECT 1 FROM working_hours w
		               JOIN professionals p ON p.tenant_id = w.tenant_id AND p.id = w.professional_id AND p.is_active
		               WHERE w.tenant_id = t.id),
		       EXISTS (SELECT 1 FROM bookings b WHERE b.tenant_id = t.id),
		       COALESCE(o.shared_at IS NOT NULL, false), COALESCE(o.dismissed_at IS NOT NULL, false)
		FROM tenants t
		LEFT JOIN locations l ON l.tenant_id = t.id AND l.is_primary
		LEFT JOIN tenant_onboarding o ON o.tenant_id = t.id
		WHERE t.id = $1`, tenantID).Scan(&slug, &tenantStatus, &phone, &address, &city, &postal,
		&hasServices, &hasPros, &hasHours, &hasBooking, &shared, &dismissed)
	if err != nil {
		return nil, "", err
	}
	if address == placeholderAddress {
		address = ""
	}
	published := tenantStatus == "active"
	siteReady := published || checker.Ready(ctx, slug)

	st := &Status{
		TenantStatus: tenantStatus, Dismissed: dismissed, SiteReady: siteReady,
		PageURL: urls.PageURL(slug), BookingURL: urls.BookingURL(slug),
		Establishment: Establishment{Phone: phone, Address: address, City: city, PostalCode: postal},
	}
	establishment := address != "" && phone != ""
	st.CoreDone = establishment && hasServices && hasPros && hasHours

	publishStep := Step{Key: "publish", Title: "Publicar a página de marcações", Hint: "A página fica visível e os clientes já podem marcar.", Done: published}
	if !published {
		switch {
		case !st.CoreDone:
			publishStep.Blocked = "Conclui primeiro os passos anteriores."
		case !siteReady:
			publishStep.Blocked = "O teu endereço de marcações ainda está a ser preparado pela equipa Vaago. Avisamos-te por e-mail."
		}
	}
	st.Steps = []Step{
		{Key: "account", Title: "Criar conta", Hint: "Já tens acesso à gestão.", Done: true},
		{Key: "establishment", Title: "Configurar o estabelecimento", Hint: "Morada e telefone aparecem na tua página pública.", Done: establishment},
		{Key: "services", Title: "Adicionar serviços", Hint: "Pelo menos um serviço com duração e preço.", Done: hasServices},
		{Key: "professionals", Title: "Configurar profissionais", Hint: "Quem atende os clientes.", Done: hasPros},
		{Key: "hours", Title: "Definir horários", Hint: "Dias e horas em que cada profissional atende.", Done: hasHours},
		publishStep,
		{Key: "share", Title: "Partilhar o link ou o QR Code", Hint: "Mostra aos teus clientes como marcar.", Done: shared},
		{Key: "first_booking", Title: "Receber a primeira marcação", Hint: "Fica concluído quando o primeiro cliente marcar.", Done: hasBooking},
	}
	for _, s := range st.Steps {
		if s.Done {
			st.Done++
		}
	}
	st.Total = len(st.Steps)
	st.Percent = st.Done * 100 / st.Total
	st.Complete = st.Done == st.Total
	return st, slug, nil
}
