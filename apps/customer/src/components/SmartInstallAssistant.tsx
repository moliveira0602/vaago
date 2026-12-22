"use client";

import { useEffect, useState } from "react";
import { Bell, CheckCircle2, ExternalLink, Share, Smartphone } from "lucide-react";
import { BottomSheet, Button, StatusBadge, trackEvent } from "@vaggo/ui";

type AssistantState =
  | "checking"
  | "in_app_browser"
  | "ios_install_required"
  | "ready_to_enable"
  | "active"
  | "denied"
  | "unsupported";

function urlBase64ToUint8Array(base64String: string): Uint8Array {
  const padding = "=".repeat((4 - (base64String.length % 4)) % 4);
  const base64 = (base64String + padding).replace(/-/g, "+").replace(/_/g, "/");
  const rawData = window.atob(base64);
  const outputArray = new Uint8Array(rawData.length);
  for (let i = 0; i < rawData.length; ++i) {
    outputArray[i] = rawData.charCodeAt(i);
  }
  return outputArray;
}

export function SmartInstallAssistant({
  open,
  onClose,
  referenceCode,
  accessToken,
}: {
  open: boolean;
  onClose: () => void;
  referenceCode: string;
  accessToken: string;
}) {
  const [state, setState] = useState<AssistantState>("checking");
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<string | null>(null);
  const [subscriptionId, setSubscriptionId] = useState<string | null>(null);
  const [handoffCode, setHandoffCode] = useState<string | null>(null);

  useEffect(() => {
    if (!open || typeof window === "undefined") return;

    const ua = navigator.userAgent || "";
    const isInApp = /Instagram|FBAN|FBAV|Line\/|MicroMessenger/i.test(ua);
    if (isInApp) {
      setState("in_app_browser");
      return;
    }

    const isIos = /iPad|iPhone|iPod/.test(ua) || (navigator.platform === "MacIntel" && navigator.maxTouchPoints > 1);
    const isStandalone =
      window.matchMedia("(display-mode: standalone)").matches ||
      ("standalone" in navigator && (navigator as Navigator & { standalone?: boolean }).standalone === true);

    if (isIos && !isStandalone) {
      setState("ios_install_required");
      return;
    }

    const hasApis =
      "serviceWorker" in navigator &&
      "PushManager" in window &&
      "Notification" in window;

    if (!hasApis || !window.isSecureContext) {
      setState("unsupported");
      return;
    }

    if (Notification.permission === "denied") {
      setState("denied");
      return;
    }

    setState("ready_to_enable");
  }, [open]);

  async function handleGenerateHandoff() {
    setBusy(true);
    setMessage(null);
    try {
      const res = await fetch(`/api/v1/public/bookings/${encodeURIComponent(referenceCode)}/handoff`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ accessToken }),
      });
      if (!res.ok) {
        setMessage("Não foi possível gerar o código temporário.");
        return;
      }
      const data = (await res.json()) as { handoffCode: string };
      setHandoffCode(data.handoffCode);
    } catch {
      setMessage("Não foi possível gerar o código temporário.");
    } finally {
      setBusy(false);
    }
  }

  async function handleEnablePush() {
    setBusy(true);
    setMessage(null);
    try {
      const reg = await navigator.serviceWorker.register("/sw.js");
      await navigator.serviceWorker.ready;

      const permission = await Notification.requestPermission();
      if (permission !== "granted") {
        setState("denied");
        return;
      }

      const vapidRes = await fetch("/api/v1/public/push/vapid-key", { cache: "no-store" });
      const vapid = (await vapidRes.json()) as { configured: boolean; publicKey: string };
      if (!vapid.configured || !vapid.publicKey) {
        setMessage("As notificações push ainda não têm chaves VAPID configuradas neste servidor.");
        return;
      }

      const keyBytes = urlBase64ToUint8Array(vapid.publicKey);
      const sub = await reg.pushManager.subscribe({
        userVisibleOnly: true,
        applicationServerKey: keyBytes.buffer as ArrayBuffer,
      });

      const json = sub.toJSON();
      const saveRes = await fetch("/api/v1/public/push/subscriptions", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          referenceCode,
          accessToken,
          platform: /Android/i.test(navigator.userAgent) ? "android" : "web",
          isStandalone: window.matchMedia("(display-mode: standalone)").matches,
          endpoint: sub.endpoint,
          p256dh: json.keys?.p256dh ?? "",
          auth: json.keys?.auth ?? "",
        }),
      });
      if (!saveRes.ok) {
        setMessage("Não foi possível registar o dispositivo no servidor.");
        return;
      }
      const saved = (await saveRes.json()) as { subscriptionId: string };
      setSubscriptionId(saved.subscriptionId);
      setState("active");
      trackEvent("push_enabled");
    } catch {
      setMessage("Ocorreu um erro ao configurar os lembretes neste dispositivo.");
    } finally {
      setBusy(false);
    }
  }

  async function handleSendTest() {
    if (!subscriptionId) return;
    setBusy(true);
    setMessage(null);
    try {
      const res = await fetch("/api/v1/public/push/test", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ subscriptionId, referenceCode, accessToken }),
      });
      setMessage(res.ok ? "Notificação de teste enviada!" : "Não foi possível enviar o teste.");
    } catch {
      setMessage("Não foi possível enviar o teste.");
    } finally {
      setBusy(false);
    }
  }

  return (
    <BottomSheet
      open={open}
      onClose={onClose}
      title="Receber lembretes"
      subtitle="Avisamos antes do seu corte, mesmo com o browser fechado."
    >
      <div className="space-y-4">
        {state === "in_app_browser" ? (
          <div className="space-y-3 rounded-[14px] bg-[var(--color-surface-secondary)] p-4 text-[14px]">
            <div className="flex items-center gap-2 font-semibold">
              <ExternalLink className="h-4 w-4 text-[var(--color-primary)]" />
              Abrir no browser principal
            </div>
            <p className="text-[var(--color-text-secondary)]">
              Está a utilizar um browser integrado. Para ativar lembretes, abra este link no Safari ou Chrome.
            </p>
          </div>
        ) : null}

        {state === "ios_install_required" ? (
          <div className="space-y-4">
            <div className="space-y-2.5 rounded-[14px] bg-[var(--color-surface-secondary)] p-4 text-[14px]">
              <p className="font-semibold flex items-center gap-2">
                <Smartphone className="h-4 w-4 text-[var(--color-primary)]" />
                Instalação rápida no iPhone / iPad
              </p>
              <ol className="list-decimal space-y-1.5 pl-4 text-[var(--color-text-secondary)]">
                <li>
                  Toque no botão <span className="inline-flex items-center gap-1 font-semibold text-[var(--color-text-primary)]"><Share className="h-3.5 w-3.5" /> Partilhar</span> no Safari.
                </li>
                <li>Selecione <strong>Adicionar ao ecrã principal</strong>.</li>
                <li>Abra a aplicação através do novo ícone para ativar os lembretes.</li>
              </ol>
            </div>

            {handoffCode ? (
              <div className="rounded-[14px] border border-[var(--color-primary)]/30 bg-[var(--color-primary-light)]/50 p-4 text-center">
                <p className="text-[12px] text-[var(--color-text-secondary)]">
                  Código temporário de recuperação (15 min)
                </p>
                <p className="mt-1 tabular-nums text-[22px] font-bold tracking-wider text-[var(--color-primary)]">
                  {handoffCode}
                </p>
              </div>
            ) : (
              <Button fullWidth variant="secondary" isLoading={busy} onClick={handleGenerateHandoff}>
                Gerar código de continuação
              </Button>
            )}
          </div>
        ) : null}

        {state === "ready_to_enable" ? (
          <Button fullWidth size="lg" isLoading={busy} onClick={handleEnablePush}>
            <Bell className="h-4 w-4" />
            Ativar lembretes
          </Button>
        ) : null}

        {state === "active" ? (
          <div className="space-y-3">
            <div className="flex items-center gap-2 rounded-[14px] bg-[var(--color-success)]/10 p-3.5 text-[14px] font-semibold text-[var(--color-success)]">
              <CheckCircle2 className="h-5 w-5" />
              Lembretes configurados neste dispositivo!
            </div>
            {subscriptionId ? (
              <Button fullWidth variant="secondary" isLoading={busy} onClick={handleSendTest}>
                Enviar notificação de teste
              </Button>
            ) : null}
          </div>
        ) : null}

        {state === "denied" ? (
          <div className="space-y-2 rounded-[14px] bg-[var(--color-surface-secondary)] p-4 text-[14px]">
            <StatusBadge tone="warning">Permissão recusada</StatusBadge>
            <p className="text-[var(--color-text-secondary)]">
              As notificações foram bloqueadas nas definições do browser. Pode continuar a usar o botão Adicionar ao calendário.
            </p>
          </div>
        ) : null}

        {state === "unsupported" ? (
          <p className="text-[14px] text-[var(--color-text-secondary)]">
            Este contexto não suporta Web Push (requer HTTPS e browser compatível). Utilize o botão Adicionar ao calendário.
          </p>
        ) : null}

        {message ? (
          <p className="text-[13px] text-[var(--color-text-secondary)]">{message}</p>
        ) : null}
      </div>
    </BottomSheet>
  );
}
