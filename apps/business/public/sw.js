// Service worker mínimo: torna a app instalável. Não guarda dados em cache.
self.addEventListener("install", () => self.skipWaiting());
self.addEventListener("activate", (e) => e.waitUntil(self.clients.claim()));
