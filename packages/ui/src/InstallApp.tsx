"use client";

import { useCallback, useEffect, useState } from "react";
import { Download, PlusSquare, Share, X } from "lucide-react";
import { BottomSheet } from "./BottomSheet";
import { Button } from "./Button";

interface BeforeInstallPromptEvent extends Event {
  prompt: () => Promise<void>;
  userChoice: Promise<{ outcome: "accepted" | "dismissed" }>;
}

const DISMISS_KEY = "vaago:install-dismissed";
const DISMISS_DAYS = 7;

function isStandalone(): boolean {
  return (
    window.matchMedia("(display-mode: standalone)").matches ||
    (navigator as Navigator & { standalone?: boolean }).standalone === true
  );
}

function isIosDevice(): boolean {
  const ua = navigator.userAgent || "";
  return /iPad|iPhone|iPod/.test(ua) || (navigator.platform === "MacIntel" && navigator.maxTouchPoints > 1);
}

/**
 * Convite para adicionar a app ao ecrã principal.
 * Android/Chrome/Edge: 1 toque abre o diálogo nativo de instalação.
 * iPhone/iPad: o sistema não permite instalar por código, por isso mostra os 3 passos do Safari.
 */
export function InstallApp({ className = "", title = "Adicionar ao ecrã", hint = "Abre como uma app" }: { className?: string; title?: string; hint?: string }) {
  const [deferred, setDeferred] = useState<BeforeInstallPromptEvent | null>(null);
  const [ios, setIos] = useState(false);
  const [hidden, setHidden] = useState(true);
  const [sheet, setSheet] = useState(false);

  useEffect(() => {
    if (isStandalone()) return;
    const dismissedAt = Number(localStorage.getItem(DISMISS_KEY) ?? 0);
    if (dismissedAt && Date.now() - dismissedAt < DISMISS_DAYS * 86_400_000) return;

    // O service worker é necessário para a app ser instalável e para as notificações.
    if ("serviceWorker" in navigator) void navigator.serviceWorker.register("/sw.js").catch(() => undefined);

    const onPrompt = (e: Event) => {
      e.preventDefault();
      setDeferred(e as BeforeInstallPromptEvent);
      setHidden(false);
    };
    const onInstalled = () => setHidden(true);
    window.addEventListener("beforeinstallprompt", onPrompt);
    window.addEventListener("appinstalled", onInstalled);
    if (isIosDevice()) {
      setIos(true);
      setHidden(false);
    }
    return () => {
      window.removeEventListener("beforeinstallprompt", onPrompt);
      window.removeEventListener("appinstalled", onInstalled);
    };
  }, []);

  const dismiss = useCallback(() => {
    localStorage.setItem(DISMISS_KEY, String(Date.now()));
    setHidden(true);
  }, []);

  async function install() {
    if (deferred) {
      await deferred.prompt();
      const { outcome } = await deferred.userChoice;
      setDeferred(null);
      if (outcome === "accepted") setHidden(true);
      return;
    }
    if (ios) setSheet(true);
  }

  if (hidden || (!deferred && !ios)) return null;

  return (
    <>
      <div
        className={`vaago-install flex items-center gap-3 rounded-[18px] p-2.5 pl-3 ${className}`}
      >
        <span className="vi-icon flex h-9 w-9 shrink-0 items-center justify-center rounded-full">
          <Download className="h-[18px] w-[18px]" aria-hidden="true" />
        </span>
        <div className="min-w-0 flex-1">
          <p className="truncate text-[13px] font-semibold leading-tight">{title}</p>
          <p className="truncate text-[11px] leading-tight opacity-80">{hint}</p>
        </div>
        <button
          type="button"
          onClick={() => void install()}
          className="vi-btn min-h-[36px] shrink-0 rounded-full px-3.5 text-[12px] font-bold active:scale-[0.97]"
        >
          {deferred ? "Adicionar" : "Como fazer"}
        </button>
        <button type="button" onClick={dismiss} aria-label="Fechar" className="vi-close flex h-8 w-8 shrink-0 items-center justify-center rounded-full opacity-70 hover:opacity-100">
          <X className="h-4 w-4" />
        </button>
      </div>

      <BottomSheet open={sheet} onClose={() => setSheet(false)} title="Adicionar ao ecrã principal" subtitle="No iPhone são 3 toques no Safari.">
        <ol className="space-y-4 text-[15px] text-[var(--color-text-primary)]">
          <li className="flex items-center gap-3">
            <span className="flex h-10 w-10 shrink-0 items-center justify-center rounded-full bg-[var(--color-accent)] text-[var(--color-on-accent)]"><Share className="h-5 w-5" /></span>
            <span>Toque em <b>Partilhar</b>, o quadrado com a seta, na barra do Safari.</span>
          </li>
          <li className="flex items-center gap-3">
            <span className="flex h-10 w-10 shrink-0 items-center justify-center rounded-full bg-[var(--color-accent)] text-[var(--color-on-accent)]"><PlusSquare className="h-5 w-5" /></span>
            <span>Escolha <b>Adicionar ao ecrã principal</b>.</span>
          </li>
          <li className="flex items-center gap-3">
            <span className="flex h-10 w-10 shrink-0 items-center justify-center rounded-full bg-[var(--color-accent)] text-[13px] font-bold text-[var(--color-on-accent)]">OK</span>
            <span>Toque em <b>Adicionar</b>. O ícone fica no ecrã, ao lado das outras apps.</span>
          </li>
        </ol>
        <Button fullWidth variant="accent" className="mt-5" onClick={() => setSheet(false)}>Percebi</Button>
      </BottomSheet>
    </>
  );
}
