package publicpage

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"regexp"
	"strings"
	"testing"
	"time"
)

var testCfg = Config{BaseDomain: "vaago.online"}

func samplePage() *Page {
	lat, lng := 38.7223, -9.1393
	p := &Page{
		Slug: "barbearia-lisboa", Name: "Barbearia <b>Lisboa</b> & Filhos", Phone: "+351912345678", Email: "ola@exemplo.pt",
		Address: "Rua do Ouro 10", City: "Lisboa", PostalCode: "1100-060", CountryCode: "PT", Lat: &lat, Lng: &lng,
		Primary: "#142C24", UpdatedAt: time.Now(),
		Services:      []Service{{Name: "Corte", Description: "Corte clássico", DurationMinutes: 30, PriceCents: 1500}, {Name: "Barba", DurationMinutes: 20, PriceCents: 800}},
		Professionals: []Professional{{Name: "João", Specialty: "Degradês"}},
	}
	p.Hours[1] = []TimeRange{{"09:00", "13:00"}, {"14:00", "19:00"}}
	return p
}

func TestMergeRanges(t *testing.T) {
	got := MergeRanges([]TimeRange{{"14:00", "18:00"}, {"09:00", "13:00"}, {"13:00", "15:00"}, {"17:00", "19:00"}})
	want := []TimeRange{{"09:00", "19:00"}}
	if len(got) != 1 || got[0] != want[0] {
		t.Fatalf("intervalos contíguos e sobrepostos devem fundir-se: %v", got)
	}
	// Um intervalo livre entre dois períodos nunca pode aparecer como aberto.
	got = MergeRanges([]TimeRange{{"09:00", "13:00"}, {"14:00", "18:00"}})
	if len(got) != 2 {
		t.Fatalf("a pausa de almoço tem de se manter: %v", got)
	}
	if MergeRanges(nil) != nil {
		t.Fatal("sem horários devolve nil")
	}
}

func TestValidSlug(t *testing.T) {
	for _, ok := range []string{"barbearia-central", "ab", "a1-b2"} {
		if !ValidSlug(ok) {
			t.Errorf("%q devia ser válido", ok)
		}
	}
	for _, bad := range []string{"", "-ab", "ab-", "A", "a_b", "a/b", "../etc", "a b", strings.Repeat("a", 65), "a%00"} {
		if ValidSlug(bad) {
			t.Errorf("%q devia ser inválido", bad)
		}
	}
}

func TestRenderEscapesNameAndKeepsSingleScript(t *testing.T) {
	html, err := Render(samplePage(), testCfg)
	if err != nil {
		t.Fatal(err)
	}
	s := string(html)
	if strings.Contains(s, "<b>Lisboa</b>") {
		t.Fatal("o nome tem de ser escapado (XSS)")
	}
	if !strings.Contains(s, "&lt;b&gt;Lisboa&lt;/b&gt;") {
		t.Fatal("nome escapado em falta")
	}
	// Só pode haver o JSON-LD e o script de copiar: nada de scripts de terceiros.
	srcs := regexp.MustCompile(`<script[^>]*\bsrc=`).FindAllString(s, -1)
	if len(srcs) != 0 {
		t.Fatalf("a página não pode carregar scripts externos: %v", srcs)
	}
	for _, want := range []string{
		`<link rel="canonical" href="https://vaago.online/b/barbearia-lisboa">`,
		`og:locale" content="pt_PT"`,
		`name="robots" content="index,follow`,
		`href="https://barbearia-lisboa.vaago.online/?src=pagina"`,
		`Fechado`,
		`09:00–13:00, 14:00–19:00`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("em falta: %s", want)
		}
	}
}

func TestCSPHashMatchesInlineScript(t *testing.T) {
	sum := sha256.Sum256([]byte(copyScript))
	if !strings.Contains(CSP(), "sha256-"+base64.StdEncoding.EncodeToString(sum[:])) {
		t.Fatal("a CSP tem de conter o hash do script")
	}
	html, _ := Render(samplePage(), testCfg)
	if !strings.Contains(string(html), "<script>"+copyScript+"</script>") {
		t.Fatal("o script inline tem de ser exatamente o que a CSP autoriza")
	}
	if strings.Contains(CSP(), "unsafe-eval") || strings.Contains(CSP(), "script-src 'unsafe-inline'") {
		t.Fatal("CSP demasiado permissiva")
	}
}

func extractLD(t *testing.T, html string) map[string]any {
	t.Helper()
	m := regexp.MustCompile(`(?s)<script type="application/ld\+json">(.*?)</script>`).FindStringSubmatch(html)
	if m == nil {
		t.Fatal("JSON-LD em falta")
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(m[1]), &out); err != nil {
		t.Fatalf("JSON-LD inválido: %v\n%s", err, m[1])
	}
	return out
}

func TestJSONLDOnlyRealData(t *testing.T) {
	p := samplePage()
	html, _ := Render(p, testCfg)
	ld := extractLD(t, string(html))
	if ld["@type"] != "HairSalon" || ld["name"] != p.Name {
		t.Fatalf("tipo/nome errados: %v", ld)
	}
	if _, has := ld["aggregateRating"]; has {
		t.Fatal("sem avaliações reais não pode haver aggregateRating")
	}
	if _, has := ld["address"]; !has {
		t.Fatal("a morada real devia constar")
	}
	if _, has := ld["openingHoursSpecification"]; !has {
		t.Fatal("o horário real devia constar")
	}

	p.RatingAverage, p.RatingCount = 4.5, 12
	html, _ = Render(p, testCfg)
	ar, ok := extractLD(t, string(html))["aggregateRating"].(map[string]any)
	if !ok || ar["reviewCount"].(float64) != 12 || ar["ratingValue"] != "4.5" {
		t.Fatalf("aggregateRating com dados reais esperado: %v", ar)
	}
}

func TestMissingDataIsOmitted(t *testing.T) {
	p := &Page{Slug: "so-nome", Name: "Só Nome", Primary: "#142C24"}
	html, err := Render(p, testCfg)
	if err != nil {
		t.Fatal(err)
	}
	s := string(html)
	ld := extractLD(t, s)
	for _, k := range []string{"address", "geo", "telephone", "openingHoursSpecification", "hasOfferCatalog", "aggregateRating"} {
		if _, has := ld[k]; has {
			t.Errorf("%s não devia existir sem dados", k)
		}
	}
	if !strings.Contains(s, `content="noindex,follow"`) {
		t.Fatal("página sem serviços nem profissionais não deve ser indexada")
	}
	for _, bad := range []string{"Serviços e preços", "Horário de atendimento", "Contactos e localização", "Avaliações"} {
		if strings.Contains(s, bad) {
			t.Errorf("secção vazia não devia aparecer: %s", bad)
		}
	}
}

func TestOnColorContrast(t *testing.T) {
	if OnColor("#D6FA53") != "#142C24" {
		t.Fatal("fundo lima precisa de texto escuro")
	}
	if OnColor("#142C24") != "#F7F7F2" {
		t.Fatal("fundo floresta precisa de texto claro")
	}
	if ValidHex("red;}</style><script>") != "#142C24" {
		t.Fatal("cores inválidas nunca chegam ao CSS")
	}
}

func TestQRPNG(t *testing.T) {
	png, err := QRPNG("https://vaago.online/b/x", 256)
	if err != nil || len(png) < 100 || string(png[1:4]) != "PNG" {
		t.Fatalf("QR inválido: %v", err)
	}
}

// O aviso Aberta/Fechada aparece na página só quando existe, com a mensagem escapada, e nunca altera o JSON-LD
// (não é o horário oficial do negócio: é um aviso temporário).
func TestRenderShopStatusBanner(t *testing.T) {
	none, _ := Render(samplePage(), testCfg)
	if strings.Contains(string(none), `class="status`) {
		t.Fatal("sem aviso configurado não deve aparecer nenhum banner")
	}
	p := samplePage()
	p.StatusMode, p.StatusMessage = "closed", `Fechado hoje <script>alert(1)</script> & volto amanhã`
	closed, err := Render(p, testCfg)
	if err != nil {
		t.Fatal(err)
	}
	h := string(closed)
	if !strings.Contains(h, `class="status closed"`) || !strings.Contains(h, "<b>Fechada</b>") || !strings.Contains(h, `role="status"`) {
		t.Fatal("banner Fechada em falta")
	}
	if strings.Contains(h, "<script>alert(1)</script>") || !strings.Contains(h, "&lt;script&gt;alert(1)") {
		t.Fatal("a mensagem tem de ser escapada")
	}
	if strings.Count(h, "<script") != 2 { // JSON-LD + script de copiar o link
		t.Fatalf("o aviso não pode acrescentar scripts: %d", strings.Count(h, "<script"))
	}
	p.StatusMode, p.StatusMessage = "open", ""
	open, _ := Render(p, testCfg)
	if !strings.Contains(string(open), "<b>Aberta</b>") || strings.Contains(string(open), `class="status closed"`) {
		t.Fatal("banner Aberta em falta ou marcado como fechado")
	}
	if strings.Contains(string(closed), "Voltamos") || !strings.Contains(string(closed), `"@type":"HairSalon"`) {
		t.Fatal("JSON-LD inesperado")
	}
}
