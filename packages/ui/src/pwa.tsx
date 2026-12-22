"use client";

import { useCallback, useEffect, useState, useSyncExternalStore } from "react";
import { Wifi, WifiOff } from "lucide-react";
import { configureAnalytics, CUSTOMER_ENDPOINT, PLATFORM_ENDPOINT, trackEvent } from "./analytics";

// Next.js substitui process.env.NODE_ENV no build; a declaração evita depender de @types/node neste pacote.
declare const process: { env: { NODE_ENV?: string } };

/** Evento `beforeinstallprompt` (Chromium). Guardado globalmente porque dispara uma só vez, cedo. */
export interface BeforeInstallPromptEvent extends Event {
  prompt: () => Promise<void>;
  userChoice: Promise<{ outcome: "accepted" | "dismissed" }>;
}

declare global {
  interface Window {
    __vaagoInstallPrompt?: BeforeInstallPromptEvent | null;
  }
}

export const INSTALLABLE_EVENT = "vaago:installable";
export const INSTALLED_EVENT = "vaago:installed";

export function getDeferredInstallPrompt(): BeforeInstallPromptEvent | null {
  return typeof window === "undefined" ? null : (window.__vaagoInstallPrompt ?? null);
}

export function clearDeferredInstallPrompt() {
  if (typeof window !== "undefined") window.__vaagoInstallPrompt = null;
}

function subscribeOnline(cb: () => void) {
  window.addEventListener("online", cb);
  window.addEventListener("offline", cb);
  return () => {
    window.removeEventListener("online", cb);
    window.removeEventListener("offline", cb);
  };
}

/**
 * Estado da ligação. `navigator.onLine` só sabe se há uma rede ligada, não se há internet:
 * por isso os pedidos à API continuam a tratar os seus próprios erros de rede.
 */
export function useOnline(): boolean {
  return useSyncExternalStore(subscribeOnline, () => navigator.onLine, () => true);
}

/**
 * Registo do service worker, aviso de atualização, aviso de ligação e captura do evento de instalação.
 * Montar uma única vez no layout de cada app.
 */
export function PwaProvider({ analytics }: { analytics?: "customer" | "business" } = {}) {
  const online = useOnline();
  const [waiting, setWaiting] = useState<ServiceWorker | null>(null);
  const [justBack, setJustBack] = useState(false);

  // Medição sem dados pessoais (ver analytics.ts). A app de Superadmin não a ativa.
  useEffect(() => {
    if (analytics === "customer") configureAnalytics({ endpoint: CUSTOMER_ENDPOINT });
    if (analytics === "business") configureAnalytics({ endpoint: PLATFORM_ENDPOINT, app: "business" });
  }, [analytics]);

  // Instalação: o evento dispara cedo e só uma vez, por isso é guardado aqui.
  useEffect(() => {
    const onPrompt = (e: Event) => {
      e.preventDefault();
      window.__vaagoInstallPrompt = e as BeforeInstallPromptEvent;
      window.dispatchEvent(new Event(INSTALLABLE_EVENT));
    };
    const onInstalled = () => {
      trackEvent("pwa_installed");
      clearDeferredInstallPrompt();
      window.dispatchEvent(new Event(INSTALLED_EVENT));
    };
    window.addEventListener("beforeinstallprompt", onPrompt);
    window.addEventListener("appinstalled", onInstalled);
    return () => {
      window.removeEventListener("beforeinstallprompt", onPrompt);
      window.removeEventListener("appinstalled", onInstalled);
    };
  }, []);

  // Service worker (só em produção: em desenvolvimento os ficheiros não têm hash).
  useEffect(() => {
    if (process.env.NODE_ENV !== "production" || !("serviceWorker" in navigator)) return;
    let cancelled = false;
    let reloading = false;
    let timer: number | undefined;

    const onControllerChange = () => {
      if (reloading) return;
      reloading = true;
      window.location.reload();
    };
    navigator.serviceWorker.addEventListener("controllerchange", onControllerChange);

    navigator.serviceWorker
      .register("/sw.js")
      .then((reg) => {
        if (cancelled) return;
        const track = (sw: ServiceWorker | null) => {
          if (!sw) return;
          sw.addEventListener("statechange", () => {
            // "installed" com um service worker já ativo = há uma versão nova à espera.
            if (sw.state === "installed" && navigator.serviceWorker.controller) setWaiting(reg.waiting ?? sw);
          });
        };
        if (reg.waiting && navigator.serviceWorker.controller) setWaiting(reg.waiting);
        track(reg.installing);
        reg.addEventListener("updatefound", () => track(reg.installing));
        const check = () => void reg.update().catch(() => undefined);
        timer = window.setInterval(check, 60 * 60_000);
        document.addEventListener("visibilitychange", () => {
          if (document.visibilityState === "visible") check();
        });
      })
      .catch(() => undefined);

    return () => {
      cancelled = true;
      if (timer) window.clearInterval(timer);
      navigator.serviceWorker.removeEventListener("controllerchange", onControllerChange);
    };
  }, []);

  // Mensagem breve quando a ligação regressa.
  useEffect(() => {
    if (!online) return;
    if (!document.documentElement.dataset.vaagoWasOffline) return;
    delete document.documentElement.dataset.vaagoWasOffline;
    setJustBack(true);
    const t = window.setTimeout(() => setJustBack(false), 3000);
    return () => window.clearTimeout(t);
  }, [online]);
  useEffect(() => {
    if (!online) document.documentElement.dataset.vaagoWasOffline = "1";
  }, [online]);

  const applyUpdate = useCallback(() => waiting?.postMessage({ type: "SKIP_WAITING" }), [waiting]);

  return (
    <>
      {!online ? (
        <div role="status" aria-live="polite" className="fixed inset-x-0 top-0 z-[90] flex items-center justify-center gap-2 bg-[var(--color-ink)] px-4 pb-2 pt-[calc(env(safe-area-inset-top)+8px)] text-center text-[13px] font-semibold text-[var(--color-on-ink)]">
          <WifiOff className="h-4 w-4 shrink-0" aria-hidden="true" />
          Sem ligação. Os horários e as marcações só aparecem com internet.
        </div>
      ) : justBack ? (
        <div role="status" aria-live="polite" className="fixed inset-x-0 top-0 z-[90] flex items-center justify-center gap-2 bg-[var(--color-accent)] px-4 pb-2 pt-[calc(env(safe-area-inset-top)+8px)] text-center text-[13px] font-semibold text-[var(--color-on-accent)]">
          <Wifi className="h-4 w-4 shrink-0" aria-hidden="true" />
          Ligação restabelecida.
        </div>
      ) : null}

      {waiting ? (
        <div role="status" aria-live="polite" className="fixed inset-x-3 bottom-[calc(env(safe-area-inset-bottom)+92px)] z-[90] mx-auto flex max-w-md items-center gap-3 rounded-[18px] bg-[var(--color-ink)] p-3 pl-4 text-[var(--color-on-ink)] shadow-[var(--shadow-md)]">
          <p className="min-w-0 flex-1 text-[13px] font-semibold leading-snug">Há uma nova versão da Vaago.</p>
          <button type="button" onClick={applyUpdate} className="min-h-[40px] shrink-0 rounded-full bg-[var(--color-accent)] px-4 text-[13px] font-bold text-[var(--color-on-accent)]">
            Atualizar
          </button>
        </div>
      ) : null}
    </>
  );
}
