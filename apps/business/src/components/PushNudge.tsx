"use client";

import { useEffect, useState } from "react";
import { safariOutsideApp } from "./pushSupport";

const KEY = "vaago-push-nudge-until";

/**
 * Lembrete discreto para ativar as notificações neste dispositivo. Só aparece quando o navegador as suporta
 * e ainda não estão ativas aqui. «Agora não» adia 7 dias.
 */
export function PushNudge({ onOpen }: { onOpen: () => void }) {
  const [show, setShow] = useState(false);

  useEffect(() => {
    let cancelled = false;
    (async () => {
      try {
        const until = Number(localStorage.getItem(KEY) ?? 0);
        if (until > Date.now()) return;
        if (!("serviceWorker" in navigator) || !("PushManager" in window) || !("Notification" in window)) return;
        if (Notification.permission === "denied") return;
        if (safariOutsideApp()) return; // sem Web Push fora da app instalada; ver pushSupport.ts
        const reg = await navigator.serviceWorker.ready;
        const sub = await reg.pushManager.getSubscription();
        if (!cancelled && !sub) setShow(true);
      } catch { /* sem suporte */ }
    })();
    return () => { cancelled = true; };
  }, []);

  if (!show) return null;
  return (
    <section aria-label="Ativar notificações" className="rounded-[20px] bg-[var(--color-ink)] p-4 text-[var(--color-on-ink)]">
      <p className="text-[15px] font-bold">Não percas nenhuma marcação</p>
      <p className="mt-1 text-[13px] opacity-80">Ativa as notificações neste dispositivo para saberes logo que um cliente marca, mesmo com a app fechada.</p>
      <div className="mt-3 flex gap-2">
        <button type="button" onClick={onOpen} className="min-h-[44px] rounded-full bg-[var(--color-accent)] px-5 text-[14px] font-bold text-[var(--color-on-accent)]">Ativar</button>
        <button type="button" onClick={() => { localStorage.setItem(KEY, String(Date.now() + 7 * 864e5)); setShow(false); }} className="min-h-[44px] rounded-full px-4 text-[14px] font-semibold opacity-80">Agora não</button>
      </div>
    </section>
  );
}
