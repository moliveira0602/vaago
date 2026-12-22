// Testes da camada PWA: service worker (executado numa sandbox), política de instalação e consistência dos ficheiros.
// Executar: pnpm test:pwa
import { test } from "node:test";
import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { readFileSync, readdirSync } from "node:fs";
import vm from "node:vm";
import { fileURLToPath } from "node:url";
import { dirname, join } from "node:path";
import {
  DAY_MS, EMPTY_INSTALL_STATE, nextVisitState, parseInstallState, parseVisitState,
  shouldOfferInstall, VISIT_GAP_MS, withDismissal, withInstalled,
} from "../../packages/ui/src/installPolicy.ts";
import { addDays, addMonths, dayLoads, daysBetween, groupByDay, localDay, mondayOf, rangeFor, shiftDate, stripRange } from "../../apps/business/src/components/agendaDates.ts";

const ROOT = join(dirname(fileURLToPath(import.meta.url)), "../..");
const APPS = ["customer", "business", "admin"];
const read = (p) => readFileSync(join(ROOT, p), "utf8");
const sha = (p) => createHash("sha256").update(readFileSync(join(ROOT, p))).digest("hex");

// ---------------------------------------------------------------- consistência
test("sw.js, offline.html e splash são idênticos nas três apps", () => {
  for (const f of ["sw.js", "offline.html"]) {
    const hashes = new Set(APPS.map((a) => sha(`apps/${a}/public/${f}`)));
    assert.equal(hashes.size, 1, `${f} difere entre apps`);
  }
  const splash = readdirSync(join(ROOT, "apps/customer/public/splash")).sort();
  assert.ok(splash.length >= 8);
  for (const a of ["business", "admin"]) {
    assert.deepEqual(readdirSync(join(ROOT, `apps/${a}/public/splash`)).sort(), splash);
  }
});

test("offline.html é autónomo: sem recursos externos e em pt-PT", () => {
  const html = read("apps/customer/public/offline.html");
  assert.match(html, /lang="pt-PT"/);
  assert.doesNotMatch(html, /(src|href)=["']https?:/i);
  assert.doesNotMatch(html, /url\(\s*["']?https?:/i);
  assert.match(html, /Sem ligação/);
});

test("manifests têm ícones any e maskable e modo standalone", () => {
  const m = JSON.parse(read("apps/business/public/manifest.webmanifest"));
  assert.equal(m.display, "standalone");
  assert.ok(m.icons.some((i) => i.purpose === "maskable" && i.sizes === "512x512"));
  assert.ok(m.icons.some((i) => i.purpose === "any"));
  assert.ok(m.id);
});

// ---------------------------------------------------------------- service worker
function makeSandbox({ buildId = "20260101000000", online = true } = {}) {
  const listeners = {};
  const store = new Map(); // nome da cache -> Map(url -> Response)
  const fetched = [];
  const state = { online, skipWaiting: 0, claimed: 0, notFound: new Set() };
  const opened = [];

  class FakeResponse {
    constructor(body = "", init = {}) { this.body = body; this.ok = init.ok ?? true; this.status = init.status ?? 200; this.type = init.type ?? "basic"; }
    clone() { return new FakeResponse(this.body, this); }
    static error() { const r = new FakeResponse("", { ok: false, status: 0 }); r.type = "error"; return r; }
  }
  class FakeRequest {
    constructor(url, init = {}) { this.url = url.startsWith("http") ? url : `https://b.vaago.online${url}`; this.method = init.method ?? "GET"; this.mode = init.mode ?? "cors"; this.cache = init.cache; }
  }
  const openCache = (name) => {
    if (!store.has(name)) store.set(name, new Map());
    const c = store.get(name);
    return {
      add: async (req) => { const r = await fakeFetch(req); c.set(typeof req === "string" ? new FakeRequest(req).url : req.url, r); },
      put: async (req, res) => { c.set(req.url, res); },
      keys: async () => [...c.keys()].map((u) => new FakeRequest(u)),
      delete: async (req) => c.delete(typeof req === "string" ? req : req.url),
    };
  };
  const caches = {
    open: async (n) => openCache(n),
    keys: async () => [...store.keys()],
    delete: async (n) => store.delete(n),
    match: async (req) => {
      const url = typeof req === "string" ? new FakeRequest(req).url : req.url;
      for (const c of store.values()) if (c.has(url)) return c.get(url);
      return undefined;
    },
  };
  async function fakeFetch(req) {
    const url = typeof req === "string" ? new FakeRequest(req).url : req.url;
    fetched.push(url);
    if (!state.online) throw new TypeError("Failed to fetch");
    if (state.notFound.has(url)) return new FakeResponse("nada", { ok: false, status: 404 });
    return new FakeResponse(url.endsWith("/offline.html") ? "OFFLINE" : `net:${url}`);
  }
  const self = {
    location: { origin: "https://b.vaago.online" },
    addEventListener: (type, fn) => { listeners[type] = fn; },
    skipWaiting: () => { state.skipWaiting++; },
    clients: { claim: async () => { state.claimed++; }, matchAll: async () => [], openWindow: async (u) => { opened.push(u); } },
    registration: { showNotification: async () => undefined },
  };
  const ctx = vm.createContext({ self, caches, fetch: fakeFetch, Request: FakeRequest, Response: FakeResponse, URL, console });
  const source = read("apps/customer/public/sw.js").replace(/__BUILD_ID__/g, buildId);
  vm.runInContext(source, ctx);
  return { listeners, store, fetched, state, opened, FakeRequest, FakeResponse };
}

// Dispara um evento 'fetch' e devolve a resposta (ou undefined se o SW não interveio).
async function doFetch(sb, req) {
  let responded;
  let pending = [];
  sb.listeners.fetch({ request: req, respondWith: (p) => { responded = p; }, waitUntil: (p) => pending.push(p) });
  const res = responded ? await responded : undefined;
  await Promise.all(pending);
  return res;
}
async function lifecycle(sb, type) {
  const pending = [];
  sb.listeners[type]({ waitUntil: (p) => pending.push(p) });
  await Promise.all(pending);
}

test("SW: instala a página offline e ativa sem forçar skipWaiting", async () => {
  const sb = makeSandbox();
  await lifecycle(sb, "install");
  assert.ok(sb.store.get("vaago-shell-20260101000000").has("https://b.vaago.online/offline.html"));
  assert.equal(sb.state.skipWaiting, 0, "não pode ativar sozinho: a atualização é feita pela pessoa");
  await lifecycle(sb, "activate");
  assert.equal(sb.state.claimed, 1);
});

test("SW: só a mensagem SKIP_WAITING ativa a versão nova", () => {
  const sb = makeSandbox();
  sb.listeners.message({ data: { type: "OUTRA" } });
  assert.equal(sb.state.skipWaiting, 0);
  sb.listeners.message({ data: { type: "SKIP_WAITING" } });
  assert.equal(sb.state.skipWaiting, 1);
});

test("SW: ao ativar apaga caches de versões anteriores e mantém as de ficheiros", async () => {
  const sb = makeSandbox({ buildId: "NOVA" });
  sb.store.set("vaago-shell-ANTIGA", new Map());
  sb.store.set("vaago-assets-v1", new Map());
  await lifecycle(sb, "install");
  await lifecycle(sb, "activate");
  assert.ok(!sb.store.has("vaago-shell-ANTIGA"));
  assert.ok(sb.store.has("vaago-assets-v1"));
  assert.ok(sb.store.has("vaago-shell-NOVA"));
});

test("SW: a API nunca é intercetada nem guardada", async () => {
  const sb = makeSandbox();
  for (const path of ["/api/v1/public/availability?date=2026-12-23", "/api/v1/business/agenda", "/api/v1/public/bookings/VG-1"]) {
    assert.equal(await doFetch(sb, new sb.FakeRequest(path)), undefined, path);
    // Mesmo uma navegação direta para a API não pode cair na página offline nem na cache.
    assert.equal(await doFetch(sb, new sb.FakeRequest(path, { mode: "navigate" })), undefined, `${path} (navigate)`);
  }
  assert.equal(sb.store.size, 0);
});

test("SW: pedidos não-GET, de outra origem, manifest e sw.js passam pela rede", async () => {
  const sb = makeSandbox();
  assert.equal(await doFetch(sb, new sb.FakeRequest("/api/v1/public/bookings", { method: "POST" })), undefined);
  assert.equal(await doFetch(sb, new sb.FakeRequest("https://fonts.googleapis.com/css")), undefined);
  assert.equal(await doFetch(sb, new sb.FakeRequest("/manifest.webmanifest")), undefined);
  assert.equal(await doFetch(sb, new sb.FakeRequest("/sw.js")), undefined);
  assert.equal(sb.store.size, 0);
});

test("SW: navegação vai à rede e nunca guarda páginas", async () => {
  const sb = makeSandbox();
  const res = await doFetch(sb, new sb.FakeRequest("/", { mode: "navigate" }));
  assert.equal(res.body, "net:https://b.vaago.online/");
  assert.equal(sb.store.size, 0, "páginas não podem ficar em cache");
});

test("SW: sem rede, a navegação mostra a página offline", async () => {
  const sb = makeSandbox();
  await lifecycle(sb, "install");
  sb.state.online = false;
  const res = await doFetch(sb, new sb.FakeRequest("/", { mode: "navigate" }));
  assert.equal(res.body, "OFFLINE");
});

test("SW: estáticos com hash ficam em cache e servem-se sem rede", async () => {
  const sb = makeSandbox();
  const req = new sb.FakeRequest("/_next/static/chunks/app-abc123.js");
  assert.equal((await doFetch(sb, req)).body, "net:https://b.vaago.online/_next/static/chunks/app-abc123.js");
  sb.state.online = false;
  assert.equal((await doFetch(sb, req)).body, "net:https://b.vaago.online/_next/static/chunks/app-abc123.js");
});

test("SW: respostas com erro não entram na cache", async () => {
  const sb = makeSandbox();
  const req = new sb.FakeRequest("/_next/static/chunks/falha.js");
  sb.state.notFound.add(req.url);
  const res = await doFetch(sb, req);
  assert.equal(res.status, 404);
  assert.equal(sb.store.get("vaago-assets-v1")?.size ?? 0, 0);
});

test("SW: em desenvolvimento (sem versão) não intercepta nada", async () => {
  const sb = makeSandbox({ buildId: "__BUILD_ID__" });
  await lifecycle(sb, "install");
  assert.equal(sb.store.size, 0);
  assert.equal(await doFetch(sb, new sb.FakeRequest("/_next/static/chunks/x.js")), undefined);
  assert.equal(await doFetch(sb, new sb.FakeRequest("/", { mode: "navigate" })), undefined);
});

test("SW: o clique numa notificação só aceita caminhos da mesma origem", async () => {
  for (const [raw, expected] of [["//evil.example", "/"], ["https://evil.example", "/"], ["/\\evil", "/"], ["/marcacao/VG-1", "/marcacao/VG-1"]]) {
    const sb = makeSandbox();
    const pending = [];
    sb.listeners.notificationclick({ notification: { close() {}, data: { url: raw } }, waitUntil: (p) => pending.push(p) });
    await Promise.all(pending);
    assert.deepEqual(sb.opened, [expected], raw);
  }
});

// ---------------------------------------------------------------- política de instalação
const T0 = 1_800_000_000_000;

test("instalação: oferece à primeira vez e respeita 'Agora não' (14 d, 60 d, depois nunca)", () => {
  let s = EMPTY_INSTALL_STATE;
  assert.equal(shouldOfferInstall(s, T0), true);
  s = withDismissal(s, T0);
  assert.equal(shouldOfferInstall(s, T0 + 13 * DAY_MS), false);
  assert.equal(shouldOfferInstall(s, T0 + 14 * DAY_MS), true);
  s = withDismissal(s, T0 + 14 * DAY_MS);
  assert.equal(shouldOfferInstall(s, T0 + 14 * DAY_MS + 59 * DAY_MS), false);
  assert.equal(shouldOfferInstall(s, T0 + 14 * DAY_MS + 60 * DAY_MS), true);
  s = withDismissal(s, T0 + 80 * DAY_MS);
  assert.equal(shouldOfferInstall(s, T0 + 10_000 * DAY_MS), false, "à terceira dispensa deixa de insistir");
});

test("instalação: depois de instalada nunca volta a oferecer", () => {
  assert.equal(shouldOfferInstall(withInstalled(EMPTY_INSTALL_STATE, T0), T0 + 400 * DAY_MS), false);
});

test("instalação: estado guardado corrompido não parte nada", () => {
  for (const raw of [null, "", "{", "[]", '{"dismissals":"x"}', '{"dismissals":999,"lastDismissedAt":1}']) {
    const s = parseInstallState(raw);
    assert.ok(Number.isFinite(s.dismissals) && s.dismissals >= 0 && s.dismissals <= 10);
  }
});

test("visitas: uma sessão conta uma vez e só volta a contar passados 30 minutos", () => {
  let v = nextVisitState(null, T0);
  assert.equal(v.count, 1);
  v = nextVisitState(v, T0 + 5 * 60_000);
  assert.equal(v.count, 1);
  v = nextVisitState(v, T0 + 5 * 60_000 + VISIT_GAP_MS);
  assert.equal(v.count, 2);
  assert.equal(parseVisitState("lixo"), null);
});

// ---------------------------------------------------------------- analytics (sem dados pessoais)
import {
  buildPayload, configureAnalytics, detectPlatform, isTrackingAllowed, newFlowId, sourceFromSearch, trackEvent,
} from "../../packages/ui/src/analytics.ts";

test("analytics: respeita Do Not Track e Global Privacy Control", () => {
  assert.equal(isTrackingAllowed(undefined), false);
  assert.equal(isTrackingAllowed({ doNotTrack: "1" }), false);
  assert.equal(isTrackingAllowed({ globalPrivacyControl: true }), false);
  assert.equal(isTrackingAllowed({ doNotTrack: "0" }), true);
  assert.equal(isTrackingAllowed({}), true);
});

test("analytics: payload só leva campos da lista de permissões", () => {
  const flow = newFlowId();
  assert.match(flow, /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/);
  const step = buildPayload("booking_step", { step: 3, flowId: flow, source: "page", durationS: 5 }, "ios");
  assert.deepEqual(step, { name: "booking_step", platform: "ios", flowId: flow, source: "page", step: 3 });
  const done = buildPayload("booking_done", { flowId: flow, durationS: 94.6, source: "direct", step: 2 }, "android");
  assert.deepEqual(done, { name: "booking_done", platform: "android", flowId: flow, source: "direct", durationS: 95 });
  // Em eventos simples nada de extra segue, mesmo que seja passado.
  assert.deepEqual(buildPayload("install_shown", { flowId: flow, step: 1, source: "page" }, "desktop"), { name: "install_shown", platform: "desktop" });
  assert.deepEqual(buildPayload("push_enabled", {}, "ios", "business"), { name: "push_enabled", platform: "ios", app: "business" });
});

test("analytics: plataforma e origem", () => {
  assert.equal(detectPlatform({ userAgent: "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X)" }), "ios");
  assert.equal(detectPlatform({ userAgent: "Mozilla/5.0 (Macintosh)", platform: "MacIntel", maxTouchPoints: 5 }), "ios");
  assert.equal(detectPlatform({ userAgent: "Mozilla/5.0 (Linux; Android 14)" }), "android");
  assert.equal(detectPlatform({ userAgent: "Mozilla/5.0 (Windows NT 10.0)" }), "desktop");
  assert.equal(detectPlatform({ userAgent: "" }), "other");
  assert.equal(sourceFromSearch("?src=pagina"), "page");
  assert.equal(sourceFromSearch("?src=outra"), "direct");
  assert.equal(sourceFromSearch(""), "direct");
});

test("analytics: trackEvent não envia sem configuração nem com opt-out; não guarda nada no dispositivo", async () => {
  const calls = [];
  const storage = { touched: false };
  const trap = new Proxy({}, { get() { storage.touched = true; return () => undefined; } });
  Object.defineProperty(globalThis, "navigator", { value: { userAgent: "Mozilla/5.0 (iPhone)", doNotTrack: null }, configurable: true, writable: true });
  globalThis.fetch = (url, init) => { calls.push({ url, init }); return Promise.resolve({ ok: true }); };
  globalThis.localStorage = trap;
  globalThis.sessionStorage = trap;
  globalThis.document = { get cookie() { storage.touched = true; return ""; }, set cookie(_v) { storage.touched = true; } };

  trackEvent("install_shown"); // sem endpoint configurado
  assert.equal(calls.length, 0);

  configureAnalytics({ endpoint: "/api/v1/public/analytics" });
  trackEvent("install_shown");
  assert.equal(calls.length, 1);
  assert.equal(calls[0].url, "/api/v1/public/analytics");
  assert.equal(calls[0].init.credentials, "omit");
  assert.equal(calls[0].init.keepalive, true);
  assert.deepEqual(JSON.parse(calls[0].init.body), { name: "install_shown", platform: "ios" });

  globalThis.navigator = { userAgent: "x", doNotTrack: "1" };
  trackEvent("install_shown");
  globalThis.navigator = { userAgent: "x", globalPrivacyControl: true };
  trackEvent("install_shown");
  assert.equal(calls.length, 1, "com DNT/GPC nada é enviado");

  globalThis.navigator = { userAgent: "x" };
  globalThis.fetch = () => Promise.reject(new Error("rede em baixo"));
  assert.doesNotThrow(() => trackEvent("push_enabled")); // falhas de rede nunca chegam ao utilizador
  assert.equal(storage.touched, false, "a medição não pode tocar em cookies nem em localStorage/sessionStorage");
  configureAnalytics({ endpoint: null });
});

test("analytics: a app de Superadmin não ativa a medição", () => {
  assert.doesNotMatch(read("apps/admin/src/app/layout.tsx"), /PwaProvider analytics=/);
  assert.match(read("apps/customer/src/app/layout.tsx"), /PwaProvider analytics="customer"/);
  assert.match(read("apps/business/src/app/layout.tsx"), /PwaProvider analytics="business"/);
});

// ---------------------------------------------------------------- landing (home comercial)
test("home: sem preços escritos na página e secções pela ordem definida", () => {
  const html = read("deploy/vps/home/index.html");
  const dynamic = read("deploy/vps/home/assets/pricing.js");
  // Os preços vêm da API: nada de "12,90 €" no HTML nem em pricing.js.
  assert.doesNotMatch(html, /\d+[,.]\d{2}\s*(€|EUR)/i, "preço escrito no HTML");
  assert.doesNotMatch(dynamic, /\d+[,.]\d{2}\s*(€|EUR)/i, "preço escrito em pricing.js");
  // Indexável (F2 prometeu abrir a home na F6) e com canonical e Open Graph.
  assert.match(html, /<meta name="robots" content="index, follow/);
  assert.match(html, /<link rel="canonical" href="https:\/\/vaago\.online\/">/);
  assert.match(html, /property="og:image" content="https:\/\/vaago\.online\/assets\/og-vaago\.png"/);
  assert.match(html, /<title>Vaago — Marcações, clientes e gestão para barbearias<\/title>/);
  assert.match(html, /<h1>A tua barbearia\.<br>No teu ritmo\.<\/h1>/);
  assert.match(html, /Sem downloads obrigatórios\. Sem complicações\./);
  // Dados estruturados: nada de avaliações nem ofertas inventadas.
  const ld = JSON.parse(html.match(/<script type="application\/ld\+json">(.*?)<\/script>/s)[1]);
  assert.ok(ld["@graph"].some((n) => n["@type"] === "Organization"));
  assert.doesNotMatch(JSON.stringify(ld), /aggregateRating|offers|review|price/i);
  // Ordem das secções (hero → … → CTA final → rodapé).
  const order = ["inicio", "sem-instalacao", "produto", "gestao", "pagina", "como-funciona", "precos", "founders", "perguntas"];
  const pos = order.map((id) => html.indexOf(`id="${id}"`));
  assert.ok(pos.every((p) => p > 0), `secção em falta: ${order.filter((_, i) => pos[i] < 0)}`);
  assert.deepEqual([...pos].sort((a, b) => a - b), pos, "as secções não estão pela ordem definida");
  assert.ok(html.indexOf('class="final-cta"') > pos[pos.length - 1] && html.indexOf("<footer") > html.indexOf('class="final-cta"'));
  // A Google Fonts deixou de ser usada (fonte própria) e a CSP da home continua a bastar.
  assert.doesNotMatch(html, /fonts\.googleapis\.com/);
  assert.doesNotMatch(html, /\b(onclick|onerror)=/i);
});

test("home: não promete o que não existe", () => {
  const html = read("deploy/vps/home/index.html");
  for (const claim of [/vista (semanal|mensal)/i, /agenda (semanal|mensal)/i, /suporte priorit/i, /relatórios avançados/i, /\bSMS\b/, /WhatsApp (Business|automático)/i, /avalia(ç|c)ões? verificadas/i]) {
    assert.doesNotMatch(html, claim, `promessa sem suporte no produto: ${claim}`);
  }
});

function runPricing({ plans, signupEnabled }) {
  const created = [];
  const makeEl = (tag) => {
    const el = {
      tag, children: [], attrs: {}, listeners: {}, className: "", _text: "", href: "", hidden: false,
      get textContent() { return this._text; },
      set textContent(v) { this._text = String(v); if (v === "") this.children = []; },
      get innerHTML() { throw new Error("innerHTML lido"); },
      set innerHTML(_v) { throw new Error("innerHTML nunca deve ser usado com dados da API"); },
      get childNodes() { return this.children; },
      appendChild(c) { this.children.push(c); return c; },
      removeChild(c) { this.children = this.children.filter((x) => x !== c); },
      insertBefore(c) { this.children.unshift(c); return c; },
      setAttribute(k, v) { this.attrs[k] = v; }, hasAttribute(k) { return k in this.attrs; },
      addEventListener(ev, fn) { this.listeners[ev] = fn; },
      querySelector() { return null; },
    };
    created.push(el);
    return el;
  };
  const byId = {};
  for (const id of ["plans", "founders", "f-title", "f-lead", "f-terms", "f-prices", "f-fine"]) byId[id] = makeEl("div");
  byId.founders.hidden = true;
  const ctas = [Object.assign(makeEl("a"), { attrs: { "data-signup-cta": "" } })];
  const doc = {
    createElement: makeEl, createTextNode: (t) => ({ nodeType: 3, text: t }),
    getElementById: (id) => byId[id] ?? null,
    querySelectorAll: (sel) => (sel === "[data-signup-cta]" ? ctas : []),
  };
  const fetched = [];
  const sandbox = {
    document: doc, console, Date, Object, Array, String, Boolean, Math, Promise,
    fetch: (url) => {
      fetched.push(url);
      const body = url.endsWith("/signup/status") ? { enabled: signupEnabled } : plans;
      return Promise.resolve({ ok: true, json: () => Promise.resolve(body) });
    },
  };
  vm.createContext(sandbox);
  vm.runInContext(read("deploy/vps/home/assets/pricing.js"), sandbox);
  return { byId, fetched, ctas, flush: () => new Promise((r) => setTimeout(r, 20)) };
}
const texts = (el) => [el._text, ...el.children.flatMap(texts)].filter(Boolean);

test("home: pricing.js desenha os planos e a campanha a partir da API, só com texto", async () => {
  const plans = {
    currency: "EUR", vatIncluded: false, commission: 0,
    plans: [
      { key: "solo", name: "Solo", priceCents: 1290, extraProfessionalCents: 0, maxProfessionals: 1, features: {} },
      { key: "business", name: "Business <img src=x onerror=alert(1)>", priceCents: 2990, extraProfessionalCents: 400, maxProfessionals: 6, features: { team_management: true, permissions: true } },
    ],
    campaign: { key: "founders", trialDays: 30, promoMonths: 6, promoPrices: { solo: 990, business: 2490 }, maxEnrollments: 100, remaining: 1, endsAt: "2027-12-01T00:00:00Z", open: true },
  };
  const r = runPricing({ plans, signupEnabled: true });
  await r.flush();
  assert.deepEqual(r.fetched.sort(), ["/api/v1/public/plans", "/api/v1/public/signup/status"]);
  const all = texts(r.byId.plans).join(" | ");
  for (const want of ["12,90 €", "/mês + IVA", "1 profissional", "Até 6 profissionais", "Gestão de equipa e agendas individuais", "Gestão de permissões", "Profissional adicional: 4,00 €/mês + IVA", "Founders: 9,90 €/mês nos primeiros 6 meses pagos. Depois, 12,90 €/mês."]) {
    assert.ok(all.includes(want), `em falta: ${want}\n${all}`);
  }
  assert.ok(all.includes("Business <img src=x onerror=alert(1)>"), "o nome vem como texto, sem ser interpretado");
  assert.equal(r.byId.plans.attrs["aria-busy"], "false");
  // Founders: aparece com as condições e as vagas reais.
  assert.equal(r.byId.founders.hidden, false);
  assert.equal(r.byId["f-title"]._text, "Vaago Founders: as primeiras 100 barbearias entram com condições especiais.");
  assert.match(r.byId["f-lead"]._text, /Ainda há 1 vaga\./);
  const terms = texts(r.byId["f-terms"]);
  assert.deepEqual(terms, ["30 dias de experimentação gratuita", "Preço promocional nos primeiros 6 meses pagos", "Sem fidelização", "Apoio na configuração inicial"]);
  assert.match(r.byId["f-fine"]._text, /passa a valer o preço normal do plano/);
  // Com o registo ligado os botões levam ao registo.
  assert.equal(r.ctas[0].href, "https://app.vaago.online/?registo=1");
});

test("home: sem campanha aberta o bloco Founders fica escondido e os botões levam ao login da app", async () => {
  const plans = { currency: "EUR", vatIncluded: false, plans: [{ key: "solo", name: "Solo", priceCents: 1290, extraProfessionalCents: 0, maxProfessionals: null, features: {} }] };
  const r = runPricing({ plans, signupEnabled: false });
  await r.flush();
  assert.equal(r.byId.founders.hidden, true);
  assert.ok(texts(r.byId.plans).includes("Profissionais sem limite"));
  assert.equal(r.ctas[0].href, "https://app.vaago.online/");
});

test("home: sem demonstração, com 7 dias grátis e páginas legais publicadas", () => {
  const html = read("deploy/vps/home/index.html");
  assert.doesNotMatch(html, /barbearia-central|emonstra[çc]/i, "a home não pode apontar para a barbearia de demonstração");
  assert.match(html, /app\.vaago\.online\/\?registo=1/);
  assert.match(html, /7 dias grátis/);
  assert.match(html, /href="\/termos\/"/);
  assert.match(html, /href="\/privacidade\/"/);
  for (const [dir, title] of [["termos", "Termos de Utilização"], ["privacidade", "Política de Privacidade"]]) {
    const page = read(`deploy/vps/home/${dir}/index.html`);
    assert.match(page, new RegExp(`<title>${title} — Vaago</title>`));
    assert.match(page, new RegExp(`rel="canonical" href="https://vaago.online/${dir}/"`));
    assert.match(page, /7 dias|RGPD/);
  }
  const signup = read("apps/business/src/components/SignupForm.tsx");
  assert.match(signup, /7 dias de experimentação/);
  assert.doesNotMatch(signup, /30 dias/);
  const pricing = read("deploy/vps/home/assets/pricing.js");
  assert.doesNotMatch(pricing, /DEMO|demonstra/i);
});

test("home: o proxy do domínio principal só abre o preçário e o estado do registo, e só em leitura", () => {
  const php = read("deploy/vps/api-proxy.php");
  assert.match(php, /api\/v1\/public\/\(plans\|signup\/status\)/);
  assert.match(php, /\$public && !in_array\(\$method, \['GET', 'HEAD'\], true\)/);
  const ht = read("deploy/vps/htaccess-home");
  assert.match(ht, /RewriteRule \^api\/v1\/public\/\(plans\|signup\/status\)\$ \/_api\.php \[L\]/);
  assert.doesNotMatch(ht, /RewriteRule \^api\/v1\/\(?\.\*/);
});

// ---------------------------------------------------------------- agenda: vistas semana e mês
test("agenda: a semana vai de segunda a domingo", () => {
  assert.equal(mondayOf("2026-12-22"), "2026-12-21"); // terça
  assert.equal(mondayOf("2026-12-21"), "2026-12-21"); // segunda
  assert.equal(mondayOf("2026-12-27"), "2026-12-21"); // domingo pertence à semana que acaba nele
  assert.deepEqual(rangeFor("week", "2026-12-27"), { from: "2026-12-21", to: "2026-12-27" });
  assert.deepEqual(rangeFor("day", "2026-12-22"), { from: "2026-12-22", to: "2026-12-22" });
});

test("agenda: o mês pede segunda a domingo e nunca mais de 42 dias", () => {
  for (let m = 0; m < 36; m++) {
    const date = addMonths("2026-01-01", m);
    const { from, to } = rangeFor("month", date);
    const days = daysBetween(from, to);
    assert.equal(mondayOf(from), from, `começa a uma segunda (${date})`);
    assert.equal(days.length % 7, 0, `semanas completas (${date})`);
    assert.ok(days.length >= 28 && days.length <= 42, `${days.length} dias em ${date}`);
    assert.ok(days.includes(`${date.slice(0, 7)}-01`) && days.includes(addDays(addMonths(`${date.slice(0, 7)}-01`, 1), -1)), `cobre o mês de ${date}`);
  }
  // fevereiro de 2027 começa a uma segunda e acaba a um domingo: 4 semanas certas
  assert.deepEqual(rangeFor("month", "2027-02-10"), { from: "2027-02-01", to: "2027-02-28" });
  // agosto de 2026 começa a um sábado: 6 semanas, o limite do servidor
  const aug = rangeFor("month", "2026-08-15");
  assert.equal(daysBetween(aug.from, aug.to).length, 42);
});

test("agenda: navegação entre meses não salta mês nos fins de mês", () => {
  assert.equal(addMonths("2026-01-31", 1), "2026-02-28");
  assert.equal(addMonths("2028-01-31", 1), "2028-02-29"); // ano bissexto
  assert.equal(addMonths("2026-03-31", -1), "2026-02-28");
  assert.equal(addMonths("2026-12-15", 1), "2027-01-15");
  assert.equal(addMonths("2026-01-15", -1), "2025-12-15");
  assert.equal(shiftDate("month", "2026-10-31", 1).slice(0, 7), "2026-11");
  assert.equal(shiftDate("week", "2026-12-28", -1), "2026-12-21");
  assert.equal(shiftDate("day", "2026-12-31", 1), "2027-01-01");
});

test("agenda: as marcações agrupam-se pelo dia do fuso da barbearia, não pelo UTC", () => {
  // 23:30 UTC de 30/jun já é 00:30 de 1/jul em Lisboa (verão, UTC+1)
  assert.equal(localDay("2026-06-30T23:30:00Z", "Europe/Lisbon"), "2026-07-01");
  assert.equal(localDay("2026-06-30T23:30:00Z", "UTC"), "2026-06-30");
  // no inverno Lisboa coincide com UTC
  assert.equal(localDay("2026-12-31T23:30:00Z", "Europe/Lisbon"), "2026-12-31");
  const groups = groupByDay(
    [{ startsAt: "2026-06-30T23:30:00Z", id: "c" }, { startsAt: "2026-06-30T10:00:00Z", id: "a" }, { startsAt: "2026-06-30T09:00:00Z", id: "b" }],
    "Europe/Lisbon",
  );
  assert.deepEqual([...groups.keys()].sort(), ["2026-06-30", "2026-07-01"]);
  assert.deepEqual(groups.get("2026-06-30").map((x) => x.id), ["b", "a"], "ordenadas por hora");
});

test("agenda: o mês de outubro (mudança de hora) continua a caber no limite do servidor", () => {
  const { from, to } = rangeFor("month", "2026-10-20");
  assert.deepEqual({ from, to }, { from: "2026-09-28", to: "2026-11-01" });
  assert.ok(daysBetween(from, to).length <= 42);
});

test("RGPD: os botões de exportar e eliminar existem e a eliminação pede confirmação", () => {
  const panel = read("apps/business/src/components/CustomersPanel.tsx");
  assert.match(panel, /\/business\/customers\/\$\{customer\.id\}\/export/);
  assert.match(panel, /\/business\/customers\/\$\{customer\.id\}\/erase/);
  assert.match(panel, /setConfirming\(true\)/, "a eliminação passa por um passo de confirmação");
  assert.match(panel, /Não dá para desfazer/);
  assert.match(panel, /method: "POST"/);
});

test("faixa de dias da agenda: intervalo contíguo e contagem por dia ignora canceladas e faltas", () => {
  // Hoje: a faixa começa 2 dias antes e cobre 16 dias.
  assert.deepEqual(stripRange("2026-12-22", "2026-12-22"), { from: "2026-12-20", to: "2027-01-04" });
  // Data escolhida muito antiga: a faixa recua para a mostrar.
  assert.equal(stripRange("2026-11-01", "2026-12-22").from, "2026-10-30");
  // Nunca ultrapassa o limite de 42 dias do servidor.
  const { from, to } = stripRange("2027-06-01", "2026-12-22");
  assert.ok(daysBetween(from, to).length <= 42);

  const loads = dayLoads(
    [
      { startsAt: "2026-12-23T10:00:00Z", status: "confirmed" },
      { startsAt: "2026-12-23T11:00:00Z", status: "pending" },
      { startsAt: "2026-12-23T12:00:00Z", status: "cancelled" },
      { startsAt: "2026-12-23T13:00:00Z", status: "no_show" },
      // 23:30 UTC de 24/12 já é 25/12? Não: em Lisboa (UTC+0 no inverno) é 24/12.
      { startsAt: "2026-12-24T23:30:00Z", status: "confirmed" },
    ],
    "Europe/Lisbon",
  );
  assert.deepEqual(loads["2026-12-23"], { total: 2, pending: 1 });
  assert.deepEqual(loads["2026-12-24"], { total: 1, pending: 0 });
  // Fuso à frente de UTC muda o dia civil.
  assert.equal(dayLoads([{ startsAt: "2026-12-24T23:30:00Z", status: "confirmed" }], "Europe/Helsinki")["2026-12-25"]?.total, 1);
});
