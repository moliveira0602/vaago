"use client";

import { useCallback, useEffect, useState } from "react";
import { Button, trackEvent } from "@vaggo/ui";
import { safariOutsideApp } from "./pushSupport";

type Prefs = { BookingsPush: boolean; BookingsEmail: boolean; AccountEmail: boolean; MarketingEmail: boolean };
type HistoryItem = { title: string; event: string; channel: "push" | "email"; status: "pending" | "sent" | "failed" | "skipped"; skipReason?: string; createdAt: string };
type State = { pushConfigured: boolean; vapidPublicKey: string; devices: number; prefs: Prefs; role: string; history: HistoryItem[] };

const STATUS_LABEL: Record<HistoryItem["status"], string> = { pending: "A enviar", sent: "Enviada", failed: "Falhou", skipped: "Não enviada" };

function urlBase64ToUint8Array(base64String: string): Uint8Array {
  const padding = "=".repeat((4 - (base64String.length % 4)) % 4);
  const base64 = (base64String + padding).replace(/-/g, "+").replace(/_/g, "/");
  const raw = window.atob(base64);
  const out = new Uint8Array(raw.length);
  for (let i = 0; i < raw.length; i++) out[i] = raw.charCodeAt(i);
  return out;
}

function isStandalone(): boolean {
  return window.matchMedia("(display-mode: standalone)").matches || (navigator as Navigator & { standalone?: boolean }).standalone === true;
}
function isIos(): boolean {
  return /iphone|ipad|ipod/i.test(navigator.userAgent) || (navigator.platform === "MacIntel" && navigator.maxTouchPoints > 1);
}
function platformName(): "ios" | "android" | "desktop" {
  if (isIos()) return "ios";
  if (/android/i.test(navigator.userAgent)) return "android";
  return "desktop";
}

type Support = "ok" | "ios-install" | "safari-install" | "unsupported";
function detectSupport(): Support {
  if (typeof window === "undefined") return "unsupported";
  if (isIos() && !isStandalone()) return "ios-install"; // no iOS o push só funciona com a app no ecrã principal
  if (!("serviceWorker" in navigator) || !("PushManager" in window) || !("Notification" in window)) return "unsupported";
  if (safariOutsideApp()) return "safari-install";
  return "ok";
}

/** Notificações da equipa: push neste dispositivo, preferências e histórico recente. */
export function NotificationsSection() {
  const [state, setState] = useState<State | null>(null);
  const [failed, setFailed] = useState(false);
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState<string | null>(null);
  const [support, setSupport] = useState<Support>("ok");
  const [permission, setPermission] = useState<NotificationPermission | "n/a">("n/a");
  const [hereSubscribed, setHereSubscribed] = useState(false);

  const load = useCallback(async () => {
    try {
      const res = await fetch("/api/v1/business/notifications", { cache: "no-store" });
      if (!res.ok) throw new Error(String(res.status));
      setState((await res.json()) as State);
      setFailed(false);
    } catch {
      setFailed(true);
    }
  }, []);

  useEffect(() => {
    setSupport(detectSupport());
    if (typeof Notification !== "undefined") setPermission(Notification.permission);
    void load();
    if ("serviceWorker" in navigator && !safariOutsideApp()) {
      navigator.serviceWorker.ready
        .then((reg) => reg.pushManager.getSubscription())
        .then((sub) => setHereSubscribed(Boolean(sub)))
        .catch(() => undefined);
    }
  }, [load]);

  async function enable() {
    if (!state) return;
    setBusy(true);
    setNotice(null);
    try {
      const perm = await Notification.requestPermission();
      setPermission(perm);
      if (perm !== "granted") {
        setNotice("A permissão foi recusada. Para ativar, permite as notificações nas definições do navegador para este site.");
        return;
      }
      const reg = await navigator.serviceWorker.ready;
      const key = urlBase64ToUint8Array(state.vapidPublicKey);
      const sub = await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: key.buffer as ArrayBuffer });
      const json = sub.toJSON();
      const res = await fetch("/api/v1/business/notifications/subscribe", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ endpoint: json.endpoint, p256dh: json.keys?.p256dh, auth: json.keys?.auth, platform: platformName(), isStandalone: isStandalone() }),
      });
      if (!res.ok) throw new Error(String(res.status));
      setHereSubscribed(true);
      trackEvent("push_enabled");
      setNotice("Notificações ativadas neste dispositivo.");
      await load();
    } catch {
      setNotice("Não foi possível ativar as notificações. Tenta outra vez.");
    } finally {
      setBusy(false);
    }
  }

  async function disable() {
    setBusy(true);
    setNotice(null);
    try {
      const reg = await navigator.serviceWorker.ready;
      const sub = await reg.pushManager.getSubscription();
      if (sub) {
        await fetch("/api/v1/business/notifications/subscribe", {
          method: "DELETE",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ endpoint: sub.endpoint }),
        });
        await sub.unsubscribe();
      }
      setHereSubscribed(false);
      setNotice("Notificações desativadas neste dispositivo.");
      await load();
    } catch {
      setNotice("Não foi possível desativar. Tenta outra vez.");
    } finally {
      setBusy(false);
    }
  }

  async function sendTest() {
    setBusy(true);
    setNotice(null);
    try {
      const res = await fetch("/api/v1/business/notifications/test", { method: "POST" });
      const data = (await res.json().catch(() => ({}))) as { sent?: number; devices?: number; error?: string };
      if (res.status === 429) setNotice("Espera uns segundos antes de testar outra vez.");
      else if (!res.ok) setNotice(data.error ?? "Não foi possível enviar o teste.");
      else if (!data.devices) setNotice("Ainda não há nenhum dispositivo com notificações ativas.");
      else setNotice(data.sent ? "Teste enviado. Deves recebê-lo dentro de instantes." : "O envio falhou. Tenta desativar e ativar outra vez.");
      await load();
    } finally {
      setBusy(false);
    }
  }

  async function savePrefs(next: Prefs) {
    if (!state) return;
    const previous = state;
    setState({ ...state, prefs: next });
    try {
      const res = await fetch("/api/v1/business/notifications/prefs", {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ bookingsPush: next.BookingsPush, bookingsEmail: next.BookingsEmail, accountEmail: next.AccountEmail }),
      });
      if (!res.ok) throw new Error(String(res.status));
    } catch {
      setState(previous);
      setNotice("Não foi possível guardar a preferência.");
    }
  }

  if (failed || !state) return null;
  const canManageAccount = state.role === "owner" || state.role === "manager";
  const p = state.prefs;

  return (
    <section aria-label="Notificações" className="rounded-[20px] bg-[var(--color-surface)] shadow-[var(--shadow-sm)] p-4 space-y-4">
      <div>
        <p className="text-[15px] font-semibold">Notificações</p>
        <p className="text-[13px] text-[var(--color-text-secondary)]">Recebe um aviso quando há uma marcação nova, cancelada ou reagendada.</p>
      </div>

      <div className="space-y-2">
        <p className="text-[14px] font-semibold">Neste dispositivo</p>
        {!state.pushConfigured ? (
          <p className="text-[13px] text-[var(--color-text-secondary)]">As notificações push ainda não estão configuradas neste servidor. Os avisos por e-mail continuam a funcionar.</p>
        ) : support === "ios-install" ? (
          <div className="text-[13px] text-[var(--color-text-secondary)] space-y-1">
            <p>No iPhone, as notificações só funcionam com a Vaago no ecrã principal:</p>
            <ol className="list-decimal pl-5 space-y-0.5">
              <li>Toca em Partilhar, na barra do Safari.</li>
              <li>Escolhe «Adicionar ao ecrã principal».</li>
              <li>Abre a Vaago a partir do novo ícone e volta aqui.</li>
            </ol>
          </div>
        ) : support === "safari-install" ? (
          <p className="text-[13px] text-[var(--color-text-secondary)]">No Safari, as notificações só funcionam com a Vaago instalada (Ficheiro › Adicionar ao Dock, no Mac). Instala-a, abre-a a partir do novo ícone e volta aqui.</p>
        ) : support === "unsupported" ? (
          <p className="text-[13px] text-[var(--color-text-secondary)]">Este navegador não suporta notificações push. Usa o Chrome, Edge, Firefox ou o Safari mais recente.</p>
        ) : permission === "denied" ? (
          <p className="text-[13px] text-[var(--color-text-secondary)]">As notificações estão bloqueadas para este site. Permite-as nas definições do navegador e volta a abrir esta página.</p>
        ) : hereSubscribed ? (
          <div className="grid grid-cols-2 gap-2">
            <Button size="md" variant="secondary" disabled={busy} onClick={() => void sendTest()}>Enviar teste</Button>
            <Button size="md" variant="secondary" disabled={busy} onClick={() => void disable()}>Desativar</Button>
          </div>
        ) : (
          <Button size="md" variant="primary" disabled={busy} onClick={() => void enable()}>Ativar notificações</Button>
        )}
        {state.devices > 0 ? <p className="text-[12px] text-[var(--color-text-secondary)]">{state.devices} {state.devices === 1 ? "dispositivo ativo" : "dispositivos ativos"} na tua conta.</p> : null}
      </div>

      <div className="space-y-1">
        <p className="text-[14px] font-semibold">O que queres receber</p>
        <label className="flex min-h-[44px] items-center gap-3 text-[14px]">
          <input type="checkbox" checked={p.BookingsPush} onChange={(e) => void savePrefs({ ...p, BookingsPush: e.target.checked })} />
          <span>Marcações — notificação push</span>
        </label>
        <label className="flex min-h-[44px] items-center gap-3 text-[14px]">
          <input type="checkbox" checked={p.BookingsEmail} onChange={(e) => void savePrefs({ ...p, BookingsEmail: e.target.checked })} />
          <span>Marcações — e-mail</span>
        </label>
        {canManageAccount ? (
          <label className="flex min-h-[44px] items-start gap-3 text-[14px]">
            <input type="checkbox" className="mt-1" checked={p.AccountEmail} onChange={(e) => void savePrefs({ ...p, AccountEmail: e.target.checked })} />
            <span>
              Conta e subscrição — e-mail
              <span className="block text-[12px] text-[var(--color-text-secondary)]">Alterações ao plano e fim do período experimental.</span>
            </span>
          </label>
        ) : null}
      </div>

      {state.history.length > 0 ? (
        <div className="space-y-1">
          <p className="text-[14px] font-semibold">Últimos avisos</p>
          <ul className="divide-y divide-[var(--color-border,#e3e6df)]">
            {state.history.map((h, i) => (
              <li key={`${h.createdAt}-${i}`} className="flex items-start justify-between gap-3 py-2 text-[13px]">
                <span className="min-w-0">
                  <span className="block truncate font-medium">{h.title}</span>
                  <span className="block text-[12px] text-[var(--color-text-secondary)]">
                    {h.channel === "push" ? "Push" : "E-mail"} · {new Date(h.createdAt).toLocaleString("pt-PT", { day: "2-digit", month: "2-digit", hour: "2-digit", minute: "2-digit" })}
                    {h.status === "skipped" && h.skipReason ? ` · ${h.skipReason}` : ""}
                  </span>
                </span>
                <span className={`shrink-0 text-[12px] font-semibold ${h.status === "failed" ? "text-[var(--color-danger,#b3261e)]" : ""}`}>{STATUS_LABEL[h.status]}</span>
              </li>
            ))}
          </ul>
        </div>
      ) : null}

      <p role="status" aria-live="polite" className="min-h-[18px] text-[13px] font-semibold">{notice}</p>
    </section>
  );
}
