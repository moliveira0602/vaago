package publicpage

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html/template"
	"math"
	"net/url"
	"strings"
)

// Config define os endereços públicos. Em localhost usa as portas de desenvolvimento.
type Config struct {
	BaseDomain string // ex.: vaago.online
}

func (c Config) dev() bool { return c.BaseDomain == "" || c.BaseDomain == "localhost" }

// SiteURL: origem canónica das páginas públicas.
func (c Config) SiteURL() string {
	if c.dev() {
		return "http://localhost:8080"
	}
	return "https://" + c.BaseDomain
}

func (c Config) PageURL(slug string) string { return c.SiteURL() + "/b/" + slug }

// BookingURL: a app de marcação da barbearia.
func (c Config) BookingURL(slug string) string {
	if c.dev() {
		return "http://" + slug + ".localhost:3000/"
	}
	return "https://" + slug + "." + c.BaseDomain + "/"
}

type shareLinks struct{ WhatsApp, Facebook string }

func shareFor(name, pageURL string) shareLinks {
	text := "Marca o teu corte na " + name + ": " + pageURL
	return shareLinks{
		WhatsApp: "https://wa.me/?text=" + url.QueryEscape(text),
		Facebook: "https://www.facebook.com/sharer/sharer.php?u=" + url.QueryEscape(pageURL),
	}
}

// ShareLinks é usado também pela app de gestão.
func ShareLinks(name, pageURL string) (whatsapp, facebook string) {
	s := shareFor(name, pageURL)
	return s.WhatsApp, s.Facebook
}

var weekdays = []string{"Domingo", "Segunda-feira", "Terça-feira", "Quarta-feira", "Quinta-feira", "Sexta-feira", "Sábado"}
var schemaDays = []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}
var weekOrder = []int{1, 2, 3, 4, 5, 6, 0} // segunda a domingo

type hourRow struct {
	Day    string
	Ranges string // "09:00–13:00, 14:00–18:00" ou "Fechado"
	Closed bool
}

type serviceRow struct {
	Name, Description, Duration, Price string
}

type reviewRow struct {
	Stars   string
	Comment string
	Date    string
}

type view struct {
	Page         *Page
	Title        string
	Description  string
	Canonical    string
	BookingURL   string
	LogoURL      string
	OGImage      string
	OGLarge      bool
	Robots       string
	Primary      string
	OnPrimary    string
	Initial      string
	Subtitle     string
	StatusClosed bool
	StatusText   string // "Aberta" / "Fechada" (vazio = sem aviso)
	StatusNote   string
	Services     []serviceRow
	Hours        []hourRow
	HasHours     bool
	Reviews      []reviewRow
	RatingText   string
	Share        shareLinks
	QRURL        string
	JSONLD       template.JS
	ScriptSource template.JS
}

func hexLuminance(hex string) float64 {
	if len(hex) != 7 || hex[0] != '#' {
		return 0
	}
	var rgb [3]float64
	for i := 0; i < 3; i++ {
		var v int
		if _, err := fmt.Sscanf(hex[1+i*2:3+i*2], "%02x", &v); err != nil {
			return 0
		}
		c := float64(v) / 255
		if c <= 0.03928 {
			c /= 12.92
		} else {
			c = pow((c+0.055)/1.055, 2.4)
		}
		rgb[i] = c
	}
	return 0.2126*rgb[0] + 0.7152*rgb[1] + 0.0722*rgb[2]
}

func pow(x, y float64) float64 {
	return math.Pow(x, y)
}

// ValidHex garante uma cor #RRGGBB (vem da base de dados, mas nunca se confia ao escrever CSS).
func ValidHex(c string) string {
	if len(c) == 7 && c[0] == '#' {
		for _, r := range c[1:] {
			if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F') {
				return "#142C24"
			}
		}
		return c
	}
	return "#142C24"
}

// OnColor devolve o texto (escuro ou claro) com contraste suficiente sobre o fundo dado.
func OnColor(bg string) string {
	if hexLuminance(ValidHex(bg)) > 0.4 {
		return "#142C24"
	}
	return "#F7F7F2"
}

var ptMonths = []string{"", "janeiro", "fevereiro", "março", "abril", "maio", "junho", "julho", "agosto", "setembro", "outubro", "novembro", "dezembro"}

func buildView(p *Page, cfg Config) view {
	pageURL := cfg.PageURL(p.Slug)
	v := view{Page: p, Canonical: pageURL, BookingURL: cfg.BookingURL(p.Slug), Primary: ValidHex(p.Primary)}
	v.OnPrimary = OnColor(v.Primary)
	v.Initial = strings.ToUpper(string([]rune(p.Name)[:1]))
	v.Share = shareFor(p.Name, pageURL)
	v.QRURL = "/b/" + p.Slug + "/qr.png"
	if p.HasLogo {
		v.LogoURL = "/b/" + p.Slug + "/logo"
		if p.LogoType == "image/png" || p.LogoType == "image/jpeg" {
			v.OGImage = cfg.SiteURL() + v.LogoURL
		}
	}
	if v.OGImage == "" {
		v.OGImage, v.OGLarge = cfg.SiteURL()+"/assets/og-vaago.png", true
	}
	v.Robots = "noindex,follow"
	if p.Indexable() {
		v.Robots = "index,follow,max-image-preview:large"
	}

	place := ""
	if p.City != "" {
		place = " em " + p.City
		v.Subtitle = p.City
	}
	v.Title = p.Name + " · Barbearia" + place + " | Vaago"

	desc := p.Name + place + ": marca online"
	if len(p.Services) > 0 {
		min := p.Services[0].PriceCents
		for _, s := range p.Services {
			if s.PriceCents < min {
				min = s.PriceCents
			}
		}
		desc += fmt.Sprintf(", %d %s a partir de %s", len(p.Services), plural(len(p.Services), "serviço", "serviços"), formatEuros(min))
	}
	if n := len(p.Professionals); n > 0 {
		desc += fmt.Sprintf(" com %d %s", n, plural(n, "profissional", "profissionais"))
	}
	v.Description = desc + ". Sem instalar nada."

	for _, s := range p.Services {
		v.Services = append(v.Services, serviceRow{Name: s.Name, Description: s.Description, Duration: fmt.Sprintf("%d min", s.DurationMinutes), Price: formatEuros(s.PriceCents)})
	}
	for _, d := range weekOrder {
		row := hourRow{Day: weekdays[d], Closed: len(p.Hours[d]) == 0}
		if row.Closed {
			row.Ranges = "Fechado"
		} else {
			parts := make([]string, 0, len(p.Hours[d]))
			for _, r := range p.Hours[d] {
				parts = append(parts, r.Start+"–"+r.End)
			}
			row.Ranges = strings.Join(parts, ", ")
			v.HasHours = true
		}
		v.Hours = append(v.Hours, row)
	}
	if p.RatingCount > 0 {
		v.RatingText = fmt.Sprintf("%s de 5 · %d %s", strings.Replace(fmt.Sprintf("%.1f", p.RatingAverage), ".", ",", 1), p.RatingCount, plural(p.RatingCount, "avaliação verificada", "avaliações verificadas"))
		for _, r := range p.Reviews {
			v.Reviews = append(v.Reviews, reviewRow{
				Stars: strings.Repeat("★", r.Rating) + strings.Repeat("☆", 5-r.Rating), Comment: r.Comment,
				Date: fmt.Sprintf("%s de %d", ptMonths[r.CreatedAt.Month()], r.CreatedAt.Year()),
			})
		}
	}
	switch p.StatusMode {
	case "open":
		v.StatusText, v.StatusNote = "Aberta", p.StatusMessage
	case "closed":
		v.StatusText, v.StatusNote, v.StatusClosed = "Fechada", p.StatusMessage, true
	}
	v.JSONLD = template.JS(jsonLD(p, v, cfg))
	v.ScriptSource = template.JS(copyScript)
	return v
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// jsonLD gera o schema.org HairSalon só com dados reais. Campos sem dados são omitidos.
func jsonLD(p *Page, v view, cfg Config) string {
	m := map[string]any{
		"@context": "https://schema.org",
		"@type":    "HairSalon",
		"@id":      v.Canonical + "#negocio",
		"name":     p.Name,
		"url":      v.Canonical,
	}
	if v.LogoURL != "" {
		m["image"] = cfg.SiteURL() + v.LogoURL
		m["logo"] = cfg.SiteURL() + v.LogoURL
	}
	if p.Phone != "" {
		m["telephone"] = p.Phone
	}
	if p.Email != "" {
		m["email"] = p.Email
	}
	if p.Address != "" {
		addr := map[string]any{"@type": "PostalAddress", "streetAddress": p.Address, "addressCountry": firstNonEmpty(p.CountryCode, "PT")}
		if p.City != "" {
			addr["addressLocality"] = p.City
		}
		if p.PostalCode != "" {
			addr["postalCode"] = p.PostalCode
		}
		m["address"] = addr
	}
	if p.Lat != nil && p.Lng != nil {
		m["geo"] = map[string]any{"@type": "GeoCoordinates", "latitude": *p.Lat, "longitude": *p.Lng}
	}
	var specs []map[string]any
	for _, d := range weekOrder {
		for _, r := range p.Hours[d] {
			specs = append(specs, map[string]any{"@type": "OpeningHoursSpecification", "dayOfWeek": schemaDays[d], "opens": r.Start, "closes": r.End})
		}
	}
	if len(specs) > 0 {
		m["openingHoursSpecification"] = specs
	}
	if len(p.Services) > 0 {
		var items []map[string]any
		for _, s := range p.Services {
			items = append(items, map[string]any{
				"@type": "Offer", "priceCurrency": "EUR", "price": fmt.Sprintf("%.2f", float64(s.PriceCents)/100),
				"itemOffered": map[string]any{"@type": "Service", "name": s.Name},
			})
		}
		m["hasOfferCatalog"] = map[string]any{"@type": "OfferCatalog", "name": "Serviços", "itemListElement": items}
	}
	m["potentialAction"] = map[string]any{"@type": "ReserveAction", "target": v.BookingURL, "name": "Marcar"}
	if p.RatingCount > 0 {
		m["aggregateRating"] = map[string]any{
			"@type": "AggregateRating", "ratingValue": fmt.Sprintf("%.1f", p.RatingAverage),
			"reviewCount": p.RatingCount, "bestRating": 5, "worstRating": 1,
		}
	}
	b, _ := json.Marshal(m) // json.Marshal escapa <, > e & (seguro dentro de <script>)
	return string(b)
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// copyScript é o único JavaScript da página (copiar o link). O hash vai na CSP.
const copyScript = `document.querySelectorAll("[data-copy]").forEach(function(b){b.hidden=false;b.addEventListener("click",function(){var u=b.getAttribute("data-copy"),m=b.getAttribute("data-msg")||"Link copiado.",s=document.getElementById("copy-status");function ok(){if(s){s.textContent=m}}if(navigator.clipboard&&navigator.clipboard.writeText){navigator.clipboard.writeText(u).then(ok,function(){window.prompt("Copia o link:",u)})}else{window.prompt("Copia o link:",u)}})});`

// CSP devolve a política da página (HTML sem scripts de terceiros nem recursos externos).
func CSP() string {
	sum := sha256.Sum256([]byte(copyScript))
	return "default-src 'none'; style-src 'unsafe-inline'; img-src 'self' data:; font-src 'self'; script-src 'sha256-" +
		base64.StdEncoding.EncodeToString(sum[:]) + "'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
}

func Render(p *Page, cfg Config) ([]byte, error) {
	var buf bytes.Buffer
	if err := pageTmpl.Execute(&buf, buildView(p, cfg)); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func RenderNotFound() []byte {
	return []byte(`<!doctype html><html lang="pt-PT"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="robots" content="noindex"><title>Página não encontrada · Vaago</title><style>body{margin:0;min-height:100dvh;display:grid;place-items:center;background:#142C24;color:#F7F7F2;font-family:system-ui,sans-serif;text-align:center;padding:24px}a{color:#D6FA53}</style></head><body><main><h1>Página não encontrada</h1><p>Esta barbearia não existe ou ainda não está disponível.</p><p><a href="https://vaago.online/">Ir para a Vaago</a></p></main></body></html>`)
}
