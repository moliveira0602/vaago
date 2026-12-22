/**
 * Safari fora da app instalada. Aí o Web Push não está disponível e, no WebKit, consultar o service worker e o
 * Push logo ao abrir um ecrã bloqueou a página por completo (apanhado pelo E2E). Quem usa estas APIs consulta
 * isto primeiro e salta a verificação.
 */
export function safariOutsideApp(): boolean {
  if (typeof navigator === "undefined" || typeof window === "undefined") return false;
  const ua = navigator.userAgent;
  const safari = /Safari\//.test(ua) && !/Chrome|Chromium|CriOS|FxiOS|Edg|OPR|Android/.test(ua);
  const installed = window.matchMedia?.("(display-mode: standalone)").matches === true || (navigator as Navigator & { standalone?: boolean }).standalone === true;
  return safari && !installed;
}
