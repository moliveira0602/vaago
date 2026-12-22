/**
 * Medição de produto first-party, sem dados pessoais.
 *
 * - Não usa cookies, localStorage nem sessionStorage: nada é guardado no dispositivo.
 * - Não envia IP (o servidor não o guarda), nem nomes, telefones, e-mails ou referências de marcação.
 * - O identificador de fluxo (`newFlowId`) é um UUID aleatório que vive só em memória, numa visita.
 * - Respeita Do Not Track e Global Privacy Control: nesses casos nada é enviado.
 * - Falhas de rede nunca chegam ao utilizador.
 */

export type AnalyticsEventName =
  | "booking_step"
  | "booking_done"
  | "install_shown"
  | "install_accepted"
  | "install_dismissed"
  | "pwa_installed"
  | "push_enabled";

export type AnalyticsPlatform = "ios" | "android" | "desktop" | "other";
export type AnalyticsSource = "page" | "direct";

export interface AnalyticsExtra {
  step?: number;
  flowId?: string;
  durationS?: number;
  source?: AnalyticsSource;
}

interface AnalyticsConfig {
  /** Sem endpoint, nada é enviado (por defeito, e na app de Superadmin). */
  endpoint: string | null;
  /** App de gestão: o servidor não associa o evento a nenhuma barbearia. */
  app?: "business";
}

let config: AnalyticsConfig = { endpoint: null };

export const CUSTOMER_ENDPOINT = "/api/v1/public/analytics";
export const PLATFORM_ENDPOINT = "/api/v1/public/analytics/platform";

export function configureAnalytics(next: Partial<AnalyticsConfig>): void {
  config = { ...config, ...next };
}

interface NavigatorLike {
  doNotTrack?: string | null;
  globalPrivacyControl?: boolean;
  userAgent?: string;
  platform?: string;
  maxTouchPoints?: number;
}

export function isTrackingAllowed(nav: NavigatorLike | undefined): boolean {
  if (!nav) return false;
  if (nav.doNotTrack === "1" || nav.doNotTrack === "yes") return false;
  if (nav.globalPrivacyControl === true) return false;
  return true;
}

export function detectPlatform(nav: NavigatorLike | undefined): AnalyticsPlatform {
  const ua = nav?.userAgent ?? "";
  if (/iphone|ipad|ipod/i.test(ua) || (nav?.platform === "MacIntel" && (nav?.maxTouchPoints ?? 0) > 1)) return "ios";
  if (/android/i.test(ua)) return "android";
  if (/windows|macintosh|linux|cros/i.test(ua)) return "desktop";
  return "other";
}

/** `?src=pagina` vem do botão «Marcar» da página pública da barbearia. */
export function sourceFromSearch(search: string): AnalyticsSource {
  return new URLSearchParams(search).get("src") === "pagina" ? "page" : "direct";
}

let sourceCache: AnalyticsSource | null = null;
/** Lida uma só vez, em memória: a origem da visita não é guardada no dispositivo. */
export function currentSource(): AnalyticsSource {
  if (sourceCache) return sourceCache;
  sourceCache = typeof window === "undefined" ? "direct" : sourceFromSearch(window.location.search);
  return sourceCache;
}

export function newFlowId(): string {
  const c = (globalThis as { crypto?: Crypto }).crypto;
  if (c?.randomUUID) return c.randomUUID();
  const b = new Uint8Array(16);
  if (c?.getRandomValues) c.getRandomValues(b);
  else for (let i = 0; i < 16; i++) b[i] = Math.floor(Math.random() * 256);
  b[6] = ((b[6] ?? 0) & 0x0f) | 0x40;
  b[8] = ((b[8] ?? 0) & 0x3f) | 0x80;
  const h = Array.from(b, (x) => x.toString(16).padStart(2, "0")).join("");
  return `${h.slice(0, 8)}-${h.slice(8, 12)}-${h.slice(12, 16)}-${h.slice(16, 20)}-${h.slice(20)}`;
}

/** Corpo do pedido. Só campos da lista de permissões; nunca texto livre. */
export function buildPayload(name: AnalyticsEventName, extra: AnalyticsExtra, platform: AnalyticsPlatform, app?: "business") {
  const p: Record<string, unknown> = { name, platform };
  if (app) p.app = app;
  if (name === "booking_step" || name === "booking_done") {
    if (extra.flowId) p.flowId = extra.flowId;
    if (extra.source) p.source = extra.source;
  }
  if (name === "booking_step" && typeof extra.step === "number") p.step = extra.step;
  if (name === "booking_done" && typeof extra.durationS === "number") p.durationS = Math.max(0, Math.round(extra.durationS));
  return p;
}

export function trackEvent(name: AnalyticsEventName, extra: AnalyticsExtra = {}): void {
  try {
    if (!config.endpoint || typeof navigator === "undefined" || typeof fetch === "undefined") return;
    if (!isTrackingAllowed(navigator as unknown as NavigatorLike)) return;
    const body = JSON.stringify(buildPayload(name, extra, detectPlatform(navigator as unknown as NavigatorLike), config.app));
    void fetch(config.endpoint, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body,
      keepalive: true,
      credentials: "omit", // a medição nunca leva a sessão nem cookies
      cache: "no-store",
    }).catch(() => undefined);
  } catch {
    // a medição nunca deve afetar a app
  }
}
