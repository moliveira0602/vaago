// Package publicpage serve a página pública de cada barbearia (vaago.online/b/<slug>) como HTML
// renderizado no servidor, com metadata, dados estruturados, sitemap e ferramentas de partilha.
// Só usa dados reais da base de dados: nada é inventado para SEO.
package publicpage

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var slugPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,62}[a-z0-9])?$`)

// ErrNotFound: barbearia inexistente ou não ativa (nunca revelamos a diferença).
var ErrNotFound = errors.New("barbearia não encontrada")

// placeholderAddress é o valor que o Superadmin grava quando a morada ainda não é conhecida.
const placeholderAddress = "Morada por definir"

type Service struct {
	Name            string
	Description     string
	DurationMinutes int
	PriceCents      int
}

type Professional struct {
	Name      string
	Specialty string
}

type TimeRange struct{ Start, End string } // "09:00", "18:30"

type Review struct {
	Rating    int
	Comment   string
	CreatedAt time.Time
}

type Page struct {
	Slug         string
	Name         string
	Phone        string
	Email        string
	Address      string // vazio se desconhecida
	City         string
	PostalCode   string
	CountryCode  string
	Lat, Lng     *float64
	Primary      string
	HasLogo      bool
	LogoType     string
	UpdatedAt    time.Time
	CancelPolicy string
	CancelHours  int

	StatusMode    string // "open" | "closed" | "" (aviso manual da barbearia, já filtrado por validade)
	StatusMessage string

	Services      []Service
	Professionals []Professional
	Hours         [7][]TimeRange // índice = dia da semana (0 = domingo)
	RatingAverage float64
	RatingCount   int
	Reviews       []Review
}

// Indexable: só páginas com conteúdo útil entram no sitemap (evita páginas vazias no índice).
func (p *Page) Indexable() bool { return len(p.Services) > 0 && len(p.Professionals) > 0 }

type Repository struct{ pool *pgxpool.Pool }

func NewRepository(pool *pgxpool.Pool) *Repository { return &Repository{pool: pool} }

func ValidSlug(s string) bool { return slugPattern.MatchString(s) }

func (r *Repository) Load(ctx context.Context, slug string) (*Page, error) {
	if !ValidSlug(slug) {
		return nil, ErrNotFound
	}
	var p Page
	var phone, email, addr, city, postal, country, logoType, policy *string
	var statusMode, statusMsg string
	var statusUntil *time.Time
	err := r.pool.QueryRow(ctx, `
		SELECT t.id::text, t.slug, t.name, t.phone_e164, t.email, t.updated_at,
		       l.address_line1, l.city, l.postal_code, l.country_code, l.latitude::float8, l.longitude::float8,
		       b.primary_color, tl.content_type, ts.cancellation_notice_hours, ts.cancellation_policy_text,
		       COALESCE(ts.shop_status, ''), ts.shop_status_message, ts.shop_status_until
		FROM tenants t
		JOIN tenant_branding b ON b.tenant_id = t.id
		JOIN tenant_settings ts ON ts.tenant_id = t.id
		LEFT JOIN locations l ON l.tenant_id = t.id AND l.is_primary = true
		LEFT JOIN tenant_logos tl ON tl.tenant_id = t.id
		WHERE t.slug = $1 AND t.status = 'active'
		LIMIT 1`, slug).Scan(new(string), &p.Slug, &p.Name, &phone, &email, &p.UpdatedAt,
		&addr, &city, &postal, &country, &p.Lat, &p.Lng, &p.Primary, &logoType, &p.CancelHours, &policy, &statusMode, &statusMsg, &statusUntil)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	str := func(s *string) string {
		if s == nil {
			return ""
		}
		return strings.TrimSpace(*s)
	}
	if (statusMode == "open" || statusMode == "closed") && (statusUntil == nil || statusUntil.After(time.Now())) {
		p.StatusMode, p.StatusMessage = statusMode, strings.TrimSpace(statusMsg)
	}
	p.Phone, p.Email, p.PostalCode, p.CountryCode, p.CancelPolicy = str(phone), str(email), str(postal), str(country), str(policy)
	if a := str(addr); a != "" && a != placeholderAddress {
		p.Address, p.City = a, str(city)
	}
	if lt := str(logoType); lt != "" {
		p.HasLogo, p.LogoType = true, lt
	}

	rows, err := r.pool.Query(ctx, `
		SELECT s.name, COALESCE(s.description, ''), s.duration_minutes, s.price_cents
		FROM services s JOIN tenants t ON t.id = s.tenant_id
		WHERE t.slug = $1 AND s.is_active ORDER BY s.sort_order, s.name`, slug)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var s Service
		if err := rows.Scan(&s.Name, &s.Description, &s.DurationMinutes, &s.PriceCents); err != nil {
			rows.Close()
			return nil, err
		}
		p.Services = append(p.Services, s)
	}
	rows.Close()

	prows, err := r.pool.Query(ctx, `
		SELECT pr.name, COALESCE(pr.specialty, '')
		FROM professionals pr JOIN tenants t ON t.id = pr.tenant_id
		WHERE t.slug = $1 AND pr.is_active ORDER BY pr.sort_order, pr.name`, slug)
	if err != nil {
		return nil, err
	}
	for prows.Next() {
		var pr Professional
		if err := prows.Scan(&pr.Name, &pr.Specialty); err != nil {
			prows.Close()
			return nil, err
		}
		p.Professionals = append(p.Professionals, pr)
	}
	prows.Close()

	hrows, err := r.pool.Query(ctx, `
		SELECT wh.day_of_week, to_char(wh.start_time, 'HH24:MI'), to_char(wh.end_time, 'HH24:MI')
		FROM working_hours wh
		JOIN professionals pr ON pr.tenant_id = wh.tenant_id AND pr.id = wh.professional_id AND pr.is_active
		JOIN tenants t ON t.id = wh.tenant_id
		WHERE t.slug = $1`, slug)
	if err != nil {
		return nil, err
	}
	var raw [7][]TimeRange
	for hrows.Next() {
		var d int
		var tr TimeRange
		if err := hrows.Scan(&d, &tr.Start, &tr.End); err != nil {
			hrows.Close()
			return nil, err
		}
		if d >= 0 && d < 7 {
			raw[d] = append(raw[d], tr)
		}
	}
	hrows.Close()
	for d := range raw {
		p.Hours[d] = MergeRanges(raw[d])
	}

	_ = r.pool.QueryRow(ctx, `
		SELECT COALESCE(ROUND(AVG(rv.rating)::numeric, 1), 0)::float8, COUNT(*)
		FROM reviews rv JOIN tenants t ON t.id = rv.tenant_id
		WHERE t.slug = $1 AND rv.is_visible`, slug).Scan(&p.RatingAverage, &p.RatingCount)
	if p.RatingCount > 0 {
		rrows, err := r.pool.Query(ctx, `
			SELECT rv.rating, rv.comment, rv.created_at
			FROM reviews rv JOIN tenants t ON t.id = rv.tenant_id
			WHERE t.slug = $1 AND rv.is_visible AND rv.comment IS NOT NULL AND btrim(rv.comment) <> ''
			ORDER BY rv.created_at DESC LIMIT 5`, slug)
		if err == nil {
			for rrows.Next() {
				var rv Review
				if rrows.Scan(&rv.Rating, &rv.Comment, &rv.CreatedAt) == nil {
					p.Reviews = append(p.Reviews, rv)
				}
			}
			rrows.Close()
		}
	}
	return &p, nil
}

// MergeRanges junta intervalos sobrepostos ou contíguos ("09:00-13:00" + "13:00-18:00" = "09:00-18:00").
// Intervalos com um intervalo livre entre si ficam separados: não se anuncia como aberto o que está fechado.
func MergeRanges(in []TimeRange) []TimeRange {
	if len(in) == 0 {
		return nil
	}
	rs := append([]TimeRange(nil), in...)
	sort.Slice(rs, func(i, j int) bool { return rs[i].Start < rs[j].Start })
	out := []TimeRange{rs[0]}
	for _, r := range rs[1:] {
		last := &out[len(out)-1]
		if r.Start <= last.End {
			if r.End > last.End {
				last.End = r.End
			}
			continue
		}
		out = append(out, r)
	}
	return out
}

// SitemapEntry é uma barbearia com página indexável.
type SitemapEntry struct {
	Slug      string
	UpdatedAt time.Time
}

func (r *Repository) Sitemap(ctx context.Context) ([]SitemapEntry, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT t.slug, t.updated_at
		FROM tenants t
		WHERE t.status = 'active'
		  AND EXISTS (SELECT 1 FROM services s WHERE s.tenant_id = t.id AND s.is_active)
		  AND EXISTS (SELECT 1 FROM professionals p WHERE p.tenant_id = t.id AND p.is_active)
		ORDER BY t.slug LIMIT 50000`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SitemapEntry
	for rows.Next() {
		var e SitemapEntry
		if err := rows.Scan(&e.Slug, &e.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// Logo devolve o logo de uma barbearia ativa.
func (r *Repository) Logo(ctx context.Context, slug string) (contentType string, data []byte, err error) {
	if !ValidSlug(slug) {
		return "", nil, ErrNotFound
	}
	err = r.pool.QueryRow(ctx, `
		SELECT tl.content_type, tl.data FROM tenant_logos tl JOIN tenants t ON t.id = tl.tenant_id
		WHERE t.slug = $1 AND t.status = 'active'`, slug).Scan(&contentType, &data)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil, ErrNotFound
	}
	return
}

// SlugExists indica se há uma barbearia ativa (para o QR Code).
func (r *Repository) SlugExists(ctx context.Context, slug string) bool {
	if !ValidSlug(slug) {
		return false
	}
	var ok bool
	_ = r.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tenants WHERE slug = $1 AND status = 'active')`, slug).Scan(&ok)
	return ok
}

func formatEuros(cents int) string {
	return strings.Replace(fmt.Sprintf("%.2f €", float64(cents)/100), ".", ",", 1)
}
