package publicpage

import "html/template"

var pageTmpl = template.Must(template.New("page").Parse(`<!doctype html>
<html lang="pt-PT">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover">
<title>{{.Title}}</title>
<meta name="description" content="{{.Description}}">
<meta name="robots" content="{{.Robots}}">
<meta name="theme-color" content="{{.Primary}}">
<link rel="canonical" href="{{.Canonical}}">
<link rel="icon" href="/favicon.ico">
<meta property="og:type" content="website">
<meta property="og:locale" content="pt_PT">
<meta property="og:site_name" content="Vaago">
<meta property="og:title" content="{{.Title}}">
<meta property="og:description" content="{{.Description}}">
<meta property="og:url" content="{{.Canonical}}">
<meta property="og:image" content="{{.OGImage}}">
<meta property="og:image:alt" content="{{.Page.Name}}">
<meta name="twitter:card" content="{{if .OGLarge}}summary_large_image{{else}}summary{{end}}">
<meta name="twitter:title" content="{{.Title}}">
<meta name="twitter:description" content="{{.Description}}">
<meta name="twitter:image" content="{{.OGImage}}">
<link rel="preload" href="/assets/fonts/plus-jakarta-sans-latin.woff2" as="font" type="font/woff2" crossorigin>
<style>
@font-face{font-family:"Plus Jakarta Sans";src:url(/assets/fonts/plus-jakarta-sans-latin.woff2) format("woff2");font-weight:200 800;font-display:swap}
:root{--forest:#142C24;--lime:#D6FA53;--ivory:#F7F7F2;--muted:#5d6f66;--line:#e3e8e1;--brand:{{.Primary}};--on-brand:{{.OnPrimary}}}
*{box-sizing:border-box}
html{-webkit-text-size-adjust:100%}
body{margin:0;background:var(--ivory);color:var(--forest);font-family:"Plus Jakarta Sans",-apple-system,"Segoe UI",system-ui,sans-serif;line-height:1.5}
a{color:inherit}
.wrap{max-width:720px;margin:0 auto;padding:0 20px}
header.hero{background:var(--brand);color:var(--on-brand);padding:max(28px,env(safe-area-inset-top)) 0 36px}
.brand{display:flex;align-items:center;gap:16px}
.brand img,.brand .ini{width:72px;height:72px;border-radius:18px;flex:none;object-fit:cover;background:var(--on-brand);color:var(--brand)}
.brand .ini{display:grid;place-items:center;font-size:30px;font-weight:800}
h1{margin:0;font-size:clamp(26px,6vw,38px);line-height:1.1;letter-spacing:-.025em}
.sub{margin:4px 0 0;opacity:.85;font-size:15px}
.cta{display:inline-flex;align-items:center;justify-content:center;min-height:52px;margin-top:24px;padding:0 28px;border-radius:999px;background:var(--on-brand);color:var(--brand);font-weight:800;font-size:17px;text-decoration:none}
.cta:focus-visible,.btn:focus-visible,a:focus-visible,button:focus-visible{outline:3px solid var(--lime);outline-offset:3px}
.note{margin:12px 0 0;font-size:13px;opacity:.8}
.status{display:flex;gap:10px;align-items:flex-start;margin-top:18px;padding:12px 14px;border-radius:14px;background:var(--on-brand);color:var(--brand);font-size:15px;line-height:1.4}
.status b{font-weight:800}
.status .dot{flex:none;width:10px;height:10px;margin-top:6px;border-radius:50%;background:#1f8a4c}
.status.closed .dot{background:#b3261e}
main{padding:8px 0 40px}
section{margin-top:20px;padding:20px;background:#fff;border-radius:20px}
h2{margin:0 0 12px;font-size:19px;letter-spacing:-.015em}
ul{list-style:none;margin:0;padding:0}
.svc li{display:flex;justify-content:space-between;gap:16px;padding:12px 0;border-top:1px solid var(--line)}
.svc li:first-child{border-top:0;padding-top:0}
.svc b{display:block}.svc small{color:var(--muted)}
.price{font-weight:800;white-space:nowrap}
.team li{padding:8px 0;border-top:1px solid var(--line)}.team li:first-child{border-top:0;padding-top:0}
.team small{color:var(--muted)}
dl{margin:0}.hours div{display:flex;justify-content:space-between;gap:16px;padding:7px 0;border-top:1px solid var(--line)}
.hours div:first-child{border-top:0;padding-top:0}.hours dt{font-weight:600}.hours dd{margin:0;font-variant-numeric:tabular-nums}.closed{color:var(--muted)}
address{font-style:normal}
.rating{font-weight:800;font-size:17px}
blockquote{margin:12px 0 0;padding:12px 0 0;border-top:1px solid var(--line)}
blockquote p{margin:4px 0 0}blockquote small{color:var(--muted)}
.stars{color:#9a6a00;letter-spacing:2px}
.share{display:flex;flex-wrap:wrap;gap:10px}
.btn{display:inline-flex;align-items:center;min-height:44px;padding:0 18px;border-radius:999px;border:1.5px solid var(--forest);background:transparent;color:var(--forest);font:inherit;font-weight:700;font-size:15px;text-decoration:none;cursor:pointer}
.qr{display:flex;align-items:center;gap:16px;margin-top:16px}.qr img{width:132px;height:132px;border-radius:12px;background:#fff}
.qr p{margin:0;font-size:14px;color:var(--muted)}
#copy-status{min-height:20px;margin:10px 0 0;font-size:14px;font-weight:600}
footer{padding:8px 0 40px;text-align:center;font-size:13px;color:var(--muted)}
@media (prefers-reduced-motion:no-preference){.cta{transition:transform .15s}.cta:active{transform:scale(.98)}}
</style>
<script type="application/ld+json">{{.JSONLD}}</script>
</head>
<body>
<header class="hero">
  <div class="wrap">
    <div class="brand">
      {{if .LogoURL}}<img src="{{.LogoURL}}" width="72" height="72" alt="Logótipo de {{.Page.Name}}">{{else}}<span class="ini" aria-hidden="true">{{.Initial}}</span>{{end}}
      <div>
        <h1>{{.Page.Name}}</h1>
        {{if .Subtitle}}<p class="sub">Barbearia em {{.Subtitle}}</p>{{end}}
        {{if .RatingText}}<p class="sub">★ {{.RatingText}}</p>{{end}}
      </div>
    </div>
    {{if .StatusText}}<p class="status{{if .StatusClosed}} closed{{end}}" role="status"><span class="dot" aria-hidden="true"></span><span><b>{{.StatusText}}</b>{{if .StatusNote}} · {{.StatusNote}}{{end}}</span></p>{{end}}
    <a class="cta" href="{{.BookingURL}}?src=pagina">Marcar agora</a>
    <p class="note">Sem instalar nada. Escolhes o serviço, o profissional e o horário.</p>
  </div>
</header>
<main class="wrap">
  {{if .Services}}
  <section aria-labelledby="servicos">
    <h2 id="servicos">Serviços e preços</h2>
    <ul class="svc">
      {{range .Services}}<li><span><b>{{.Name}}</b>{{if .Description}}<small>{{.Description}}</small>{{end}}<small>{{.Duration}}</small></span><span class="price">{{.Price}}</span></li>{{end}}
    </ul>
  </section>
  {{end}}
  {{if .Page.Professionals}}
  <section aria-labelledby="equipa">
    <h2 id="equipa">Equipa</h2>
    <ul class="team">
      {{range .Page.Professionals}}<li><b>{{.Name}}</b>{{if .Specialty}}<br><small>{{.Specialty}}</small>{{end}}</li>{{end}}
    </ul>
  </section>
  {{end}}
  {{if .HasHours}}
  <section aria-labelledby="horario">
    <h2 id="horario">Horário de atendimento</h2>
    <dl class="hours">
      {{range .Hours}}<div><dt>{{.Day}}</dt><dd{{if .Closed}} class="closed"{{end}}>{{.Ranges}}</dd></div>{{end}}
    </dl>
  </section>
  {{end}}
  {{if or .Page.Address .Page.Phone .Page.Email}}
  <section aria-labelledby="contactos">
    <h2 id="contactos">Contactos e localização</h2>
    {{if .Page.Address}}<address>{{.Page.Address}}{{if .Page.PostalCode}}, {{.Page.PostalCode}}{{end}}{{if .Page.City}} {{.Page.City}}{{end}}</address>{{end}}
    {{if .Page.Phone}}<p><a href="tel:{{.Page.Phone}}">{{.Page.Phone}}</a></p>{{end}}
    {{if .Page.Email}}<p><a href="mailto:{{.Page.Email}}">{{.Page.Email}}</a></p>{{end}}
  </section>
  {{end}}
  {{if .RatingText}}
  <section aria-labelledby="avaliacoes">
    <h2 id="avaliacoes">Avaliações</h2>
    <p class="rating">★ {{.RatingText}}</p>
    <small>Só clientes com uma marcação concluída podem avaliar.</small>
    {{range .Reviews}}<blockquote><span class="stars" aria-label="{{.Stars}}">{{.Stars}}</span><p>{{.Comment}}</p><small>Cliente verificado · {{.Date}}</small></blockquote>{{end}}
  </section>
  {{end}}
  {{if .Page.CancelPolicy}}
  <section aria-labelledby="cancelamento"><h2 id="cancelamento">Cancelamentos</h2><p>{{.Page.CancelPolicy}}</p></section>
  {{end}}
  <section aria-labelledby="partilhar">
    <h2 id="partilhar">Partilhar esta barbearia</h2>
    <div class="share">
      <a class="btn" href="{{.Share.WhatsApp}}" target="_blank" rel="noopener noreferrer">WhatsApp</a>
      <a class="btn" href="{{.Share.Facebook}}" target="_blank" rel="noopener noreferrer">Facebook</a>
      <button class="btn" type="button" hidden data-copy="{{.Canonical}}" data-msg="Link copiado. Cola-o na bio do Instagram.">Instagram</button>
      <button class="btn" type="button" hidden data-copy="{{.Canonical}}" data-msg="Link copiado.">Copiar link</button>
    </div>
    <p id="copy-status" role="status" aria-live="polite"></p>
    <div class="qr">
      <img src="{{.QRURL}}" width="132" height="132" alt="QR Code para marcar na {{.Page.Name}}" loading="lazy">
      <p>Aponta a câmara do telemóvel para abrir a página.<br><a href="{{.QRURL}}" download="{{.Page.Slug}}-qr.png">Transferir QR Code</a></p>
    </div>
  </section>
</main>
<footer><div class="wrap">Marcações com <b>vaago</b> · Sem downloads obrigatórios</div></footer>
<script>{{.ScriptSource}}</script>
</body>
</html>`))
