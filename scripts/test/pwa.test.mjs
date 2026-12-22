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
