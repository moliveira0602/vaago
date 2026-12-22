/* Preçário e programa Founders: lidos da API (GET /api/v1/public/plans). Nenhum preço, limite ou
   funcionalidade está escrito no HTML: o que o Superadmin configura é o que aparece aqui.
   O conteúdo vem sempre como texto (textContent), nunca como HTML. */
(function () {
  "use strict";
  var API = "/api/v1/public";
  var DEMO = "https://barbearia-central.vaago.online";
  var SIGNUP = "https://app.vaago.online/?registo=1";
  var FEATURE_LABEL = {
    team_management: "Gestão de equipa e agendas individuais",
    activity_reports: "Relatórios de atividade",
    permissions: "Gestão de permissões"
  };

  function el(tag, cls, text) {
    var n = document.createElement(tag);
    if (cls) n.className = cls;
    if (text !== undefined) n.textContent = text;
    return n;
  }
  function eur(cents) { return (cents / 100).toFixed(2).replace(".", ",") + " €"; }
  function date(iso) {
    try { return new Date(iso).toLocaleDateString("pt-PT", { day: "numeric", month: "long", year: "numeric" }); } catch (e) { return ""; }
  }
  function getJSON(path) {
    return fetch(API + path, { headers: { Accept: "application/json" }, credentials: "omit" }).then(function (r) {
      if (!r.ok) throw new Error(String(r.status));
      return r.json();
    });
  }

  var signupEnabled = false;
  function ctaTarget() {
    return signupEnabled
      ? { href: SIGNUP, label: "Criar a minha barbearia" }
      : { href: DEMO, label: "Experimentar a demonstração" };
  }
  // Os botões de ação seguem o estado do registo: com o registo desligado levam à demonstração.
  function applyCtas() {
    var t = ctaTarget();
    Array.prototype.forEach.call(document.querySelectorAll("[data-signup-cta]"), function (a) {
      a.href = t.href;
      var arrow = a.querySelector("svg");
      var label = a.hasAttribute("data-short") ? (signupEnabled ? "Criar conta" : "Experimentar") : t.label;
      Array.prototype.forEach.call(Array.prototype.slice.call(a.childNodes), function (n) { if (n.nodeType === 3) a.removeChild(n); });
      a.insertBefore(document.createTextNode(label + (arrow ? " " : "")), a.firstChild);
    });
  }

  function planFeatures(plan, data) {
    var items = [];
    if (plan.maxProfessionals === null || plan.maxProfessionals === undefined) items.push("Profissionais sem limite");
    else if (plan.maxProfessionals === 1) items.push("1 profissional");
    else items.push("Até " + plan.maxProfessionals + " profissionais");
    Object.keys(FEATURE_LABEL).forEach(function (k) { if (plan.features && plan.features[k]) items.push(FEATURE_LABEL[k]); });
    if (plan.extraProfessionalCents > 0) items.push("Profissional adicional: " + eur(plan.extraProfessionalCents) + "/mês" + (data.vatIncluded ? "" : " + IVA"));
    return items;
  }

  function renderPlans(data) {
    var root = document.getElementById("plans");
    root.textContent = "";
    var camp = data.campaign && data.campaign.open ? data.campaign : null;
    var t = ctaTarget();
    (data.plans || []).forEach(function (plan) {
      var card = el("article", "plan" + (camp && camp.promoPrices && camp.promoPrices[plan.key] !== undefined ? " is-open" : ""));
      card.appendChild(el("h3", "", plan.name));
      var price = el("div", "price");
      price.appendChild(el("strong", "", eur(plan.priceCents)));
      price.appendChild(el("span", "", "/mês" + (data.vatIncluded ? "" : " + IVA")));
      card.appendChild(price);
      if (camp && camp.promoPrices && camp.promoPrices[plan.key] !== undefined) {
        card.appendChild(el("p", "promo", "Founders: " + eur(camp.promoPrices[plan.key]) + "/mês nos primeiros " + camp.promoMonths + " meses pagos. Depois, " + eur(plan.priceCents) + "/mês."));
      }
      var ul = el("ul");
      planFeatures(plan, data).forEach(function (f) { ul.appendChild(el("li", "", f)); });
      card.appendChild(ul);
      var a = el("a", "button forest", t.label);
      a.href = t.href;
      a.setAttribute("data-signup-cta", "");
      card.appendChild(a);
      root.appendChild(card);
    });
    root.setAttribute("aria-busy", "false");
    if (!root.children.length) fail();
  }

  function renderFounders(data) {
    var sec = document.getElementById("founders");
    var c = data.campaign;
    if (!sec || !c || !c.open) { if (sec) sec.hidden = true; return; }
    var names = {};
    (data.plans || []).forEach(function (p) { names[p.key] = p; });
    document.getElementById("f-title").textContent = "Vaago Founders: as primeiras " + c.maxEnrollments + " barbearias entram com condições especiais.";
    document.getElementById("f-lead").textContent = "Ainda há " + c.remaining + (c.remaining === 1 ? " vaga" : " vagas") + ". Campanha válida até " + date(c.endsAt) + ".";
    var terms = document.getElementById("f-terms");
    terms.textContent = "";
    [
      c.trialDays + " dias de experimentação gratuita",
      "Preço promocional nos primeiros " + c.promoMonths + " meses pagos",
      "Sem fidelização",
      "Apoio na configuração inicial"
    ].forEach(function (x) { terms.appendChild(el("li", "", x)); });
    var prices = document.getElementById("f-prices");
    prices.textContent = "";
    Object.keys(c.promoPrices || {}).forEach(function (k) {
      var plan = names[k];
      if (!plan) return;
      var box = el("div");
      box.appendChild(el("b", "", plan.name));
      box.appendChild(el("strong", "", eur(c.promoPrices[k]) + "/mês"));
      box.appendChild(el("s", "", "preço normal " + eur(plan.priceCents) + "/mês"));
      prices.appendChild(box);
    });
    document.getElementById("f-fine").textContent =
      "Os valores são por mês" + (data.vatIncluded ? "" : " e sem IVA") + ". Terminados os " + c.promoMonths + " meses pagos com preço promocional, passa a valer o preço normal do plano. Não há fidelização: podes cancelar quando quiseres.";
    sec.hidden = false;
  }

  function fail() {
    var root = document.getElementById("plans");
    if (!root) return;
    root.textContent = "";
    root.setAttribute("aria-busy", "false");
    var p = el("p", "plans-status", "Não foi possível carregar os preços agora.");
    var b = el("button", "", "Tentar outra vez");
    b.type = "button";
    b.addEventListener("click", load);
    p.appendChild(b);
    root.appendChild(p);
  }

  function load() {
    var root = document.getElementById("plans");
    if (!root) return;
    root.setAttribute("aria-busy", "true");
    root.textContent = "";
    root.appendChild(el("p", "plans-status", "A carregar os preços…"));
    getJSON("/plans").then(function (data) { renderPlans(data); renderFounders(data); applyCtas(); }).catch(fail);
  }

  // Estado do registo online: se estiver desligado, os botões levam à demonstração.
  getJSON("/signup/status")
    .then(function (s) { signupEnabled = Boolean(s && s.enabled); })
    .catch(function () { signupEnabled = false; })
    .then(function () { applyCtas(); load(); });
})();
