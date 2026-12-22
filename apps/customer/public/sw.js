// Service Worker da Vaago. O ficheiro é idêntico nas três apps (cliente, gestão e admin).
//
// Regras de segurança:
//  - Nunca guarda respostas da API nem páginas HTML: podem conter horários ou dados pessoais.
//  - Só guarda ficheiros estáticos (JS/CSS/fontes com hash, ícones) e a página offline.
//  - Pedidos que não sejam GET, de outras origens ou para /api/ passam sempre pela rede.
//
// Atualização segura: o novo service worker espera até a pessoa aceitar ("Atualizar") ou fechar a app.

const BUILD_ID = "__BUILD_ID__"; // substituído em scripts/build-static.sh
const DEV = BUILD_ID.startsWith("__");
const SHELL_CACHE = "vaago-shell-" + BUILD_ID;
const ASSET_CACHE = "vaago-assets-v1";
const OFFLINE_URL = "/offline.html";
const MAX_ASSET_ENTRIES = 120;

// "immutable": nomes com hash, cache primeiro. "swr": serve da cache e atualiza em segundo plano.
function classify(request) {
  if (request.method !== "GET") return "bypass";
  const url = new URL(request.url);
  if (url.origin !== self.location.origin) return "bypass";
  const p = url.pathname;
  if (p.startsWith("/api/") || p === "/sw.js" || p === "/manifest.webmanifest" || p === OFFLINE_URL) return "bypass";
  if (p.startsWith("/_next/static/")) return "immutable";
  if (p.startsWith("/icons/") || p.startsWith("/brand/") || p.startsWith("/images/")) return "swr";
  if (request.mode === "navigate") return "navigate";
  return "bypass";
}

async function trim(cache) {
  const keys = await cache.keys();
  for (let i = 0; i < keys.length - MAX_ASSET_ENTRIES; i++) await cache.delete(keys[i]);
}

async function store(request, response) {
  if (!response || !response.ok || response.type !== "basic") return;
  const cache = await caches.open(ASSET_CACHE);
  await cache.put(request, response);
  await trim(cache);
}

self.addEventListener("install", (event) => {
  if (DEV) return;
  event.waitUntil(caches.open(SHELL_CACHE).then((cache) => cache.add(new Request(OFFLINE_URL, { cache: "reload" }))));
});

self.addEventListener("activate", (event) => {
  event.waitUntil(
    (async () => {
      const names = await caches.keys();
      await Promise.all(names.filter((n) => n.startsWith("vaago-shell-") && n !== SHELL_CACHE).map((n) => caches.delete(n)));
      await self.clients.claim();
    })(),
  );
});

self.addEventListener("message", (event) => {
  if (event.data && event.data.type === "SKIP_WAITING") self.skipWaiting();
});

self.addEventListener("fetch", (event) => {
  if (DEV) return; // em desenvolvimento nada é intercetado (os ficheiros não têm hash)
  const request = event.request;
  const kind = classify(request);
  if (kind === "bypass") return;

  if (kind === "navigate") {
    // Rede primeiro. Só mostra a página offline se não houver ligação; nunca serve páginas antigas.
    event.respondWith(
      fetch(request).catch(async () => (await caches.match(OFFLINE_URL)) || Response.error()),
    );
    return;
  }

  event.respondWith(
    (async () => {
      const cached = await caches.match(request);
      if (kind === "immutable") {
        if (cached) return cached;
        const response = await fetch(request);
        event.waitUntil(store(request, response.clone()));
        return response;
      }
      const refresh = fetch(request)
        .then((response) => {
          event.waitUntil(store(request, response.clone()));
          return response;
        })
        .catch(() => undefined);
      if (cached) {
        event.waitUntil(refresh);
        return cached;
      }
      return (await refresh) || Response.error();
    })(),
  );
});

self.addEventListener("push", (event) => {
  if (!event.data) return;
  let payload = { title: "Vaago", body: "Tens uma atualização.", url: "/" };
  try {
    payload = { ...payload, ...event.data.json() };
  } catch {
    payload.body = event.data.text();
  }

  event.waitUntil(
    self.registration.showNotification(payload.title, {
      body: payload.body,
      tag: payload.tag || "vaago-update",
      data: { url: payload.url || "/" },
    }),
  );
});

self.addEventListener("notificationclick", (event) => {
  event.notification.close();
  const rawUrl = event.notification.data?.url || "/";
  // Prevenir open redirect: permitir apenas caminhos relativos da mesma origem
  const targetUrl = typeof rawUrl === "string" && rawUrl.startsWith("/") && !rawUrl.startsWith("//") && !rawUrl.startsWith("/\\") ? rawUrl : "/";

  event.waitUntil(
    self.clients.matchAll({ type: "window", includeUncontrolled: true }).then((clients) => {
      for (const client of clients) {
        if ("focus" in client) {
          client.navigate(targetUrl);
          return client.focus();
        }
      }
      return self.clients.openWindow(targetUrl);
    }),
  );
});
