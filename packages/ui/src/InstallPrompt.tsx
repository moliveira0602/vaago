"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { Check, PlusSquare, Share } from "lucide-react";
import { trackEvent } from "./analytics";
import { BottomSheet } from "./BottomSheet";
import { Button } from "./Button";
import {
  clearDeferredInstallPrompt,
  getDeferredInstallPrompt,
  INSTALLABLE_EVENT,
  INSTALLED_EVENT,
  type BeforeInstallPromptEvent,
} from "./pwa";
import {
  nextVisitState,
  parseInstallState,
  parseVisitState,
  shouldOfferInstall,
  withDismissal,
  withInstalled,
} from "./installPolicy";

function isStandalone(): boolean {
  return window.matchMedia("(display-mode: standalone)").matches || (navigator as Navigator & { standalone?: boolean }).standalone === true;
}

function isIos(): boolean {
  const ua = navigator.userAgent || "";
  return /iPad|iPhone|iPod/.test(ua) || (navigator.platform === "MacIntel" && navigator.maxTouchPoints > 1);
}

function read(key: string): string | null {
  try {
    return localStorage.getItem(key);
  } catch {
    return null;
  }
}
function write(key: string, value: string) {
  try {
    localStorage.setItem(key, value);
  } catch {
    // armazenamento indisponível (modo privado): o convite simplesmente não é memorizado
  }
}

/** Conta uma visita (sessão) por montagem e devolve o total. Para convites por utilização recorrente. */
function countVisit(storageKey: string): number {
  const key = `${storageKey}:visits`;
  const next = nextVisitState(parseVisitState(read(key)), Date.now());
  write(key, JSON.stringify(next));
  return next.count;
}

export interface InstallPromptProps {
  /** Memoriza dispensas e instalação. Uma chave por app, ex.: "vaago:install:customer". */
  storageKey: string;
  title: string;
  description?: string;
  benefits?: string[];
  acceptLabel?: string;
  dismissLabel?: string;
  /** Só mostra a partir de N visitas (utilização recorrente). 0 = logo que o contexto o justifique. */
  minVisits?: number;
  className?: string;
}

/**
 * Convite opcional e contextual para adicionar a app ao ecrã principal.
 * Só aparece quando o navegador o permite de facto: instalação nativa (Android/Desktop Chromium)
 * ou instruções (iPhone/iPad). Noutros navegadores não mostra nada em vez de simular.
 */
export function InstallPrompt({ storageKey, title, description, benefits, acceptLabel = "Adicionar ao ecrã principal", dismissLabel = "Agora não", minVisits = 0, className = "" }: InstallPromptProps) {
  const [deferred, setDeferred] = useState<BeforeInstallPromptEvent | null>(null);
  const [ios, setIos] = useState(false);
  const [eligible, setEligible] = useState(false);
  const [sheet, setSheet] = useState(false);
  const shownRef = useRef(false);

  useEffect(() => {
    if (isStandalone()) return;
    const visits = countVisit(storageKey);
    if (visits < minVisits) return;
    if (!shouldOfferInstall(parseInstallState(read(storageKey)), Date.now())) return;
    setEligible(true);
    setIos(isIos());
    setDeferred(getDeferredInstallPrompt());
    const onInstallable = () => setDeferred(getDeferredInstallPrompt());
    const onInstalled = () => {
      write(storageKey, JSON.stringify(withInstalled(parseInstallState(read(storageKey)), Date.now())));
      setEligible(false);
    };
    window.addEventListener(INSTALLABLE_EVENT, onInstallable);
    window.addEventListener(INSTALLED_EVENT, onInstalled);
    return () => {
      window.removeEventListener(INSTALLABLE_EVENT, onInstallable);
      window.removeEventListener(INSTALLED_EVENT, onInstalled);
    };
  }, [storageKey, minVisits]);

  const dismiss = useCallback(() => {
    write(storageKey, JSON.stringify(withDismissal(parseInstallState(read(storageKey)), Date.now())));
    setEligible(false);
    setSheet(false);
  }, [storageKey]);

  async function accept() {
    trackEvent("install_accepted");
    if (deferred) {
      await deferred.prompt();
      const { outcome } = await deferred.userChoice;
      clearDeferredInstallPrompt();
      setDeferred(null);
      if (outcome === "accepted") {
        write(storageKey, JSON.stringify(withInstalled(parseInstallState(read(storageKey)), Date.now())));
        setEligible(false);
      } else {
        dismiss();
      }
      return;
    }
    if (ios) setSheet(true);
  }

  const visible = eligible && (Boolean(deferred) || ios);
  useEffect(() => {
    if (visible && !shownRef.current) {
      shownRef.current = true;
      trackEvent("install_shown"); // só quando o convite aparece de facto
    }
  }, [visible]);

  if (!visible) return null;

  return (
    <>
      <section aria-label="Adicionar ao ecrã principal" className={`rounded-[20px] bg-[var(--color-surface)] p-4 shadow-[var(--shadow-sm)] ${className}`}>
        <p className="text-[16px] font-bold leading-snug tracking-[-0.01em]">{title}</p>
        {description ? <p className="mt-1 text-[14px] leading-snug text-[var(--color-text-secondary)]">{description}</p> : null}
        {benefits?.length ? (
          <ul className="mt-3 space-y-1.5">
            {benefits.map((b) => (
              <li key={b} className="flex items-start gap-2 text-[14px]">
                <Check className="mt-0.5 h-4 w-4 shrink-0 text-[var(--color-primary)]" aria-hidden="true" />
                <span>{b}</span>
              </li>
            ))}
          </ul>
        ) : null}
        <div className="mt-4 flex flex-col gap-2 sm:flex-row">
          <Button size="md" variant="primary" onClick={() => void accept()} className="sm:flex-1">
            {acceptLabel}
          </Button>
          <Button size="md" variant="secondary" onClick={() => { trackEvent("install_dismissed"); dismiss(); }}>
            {dismissLabel}
          </Button>
        </div>
      </section>

      <BottomSheet open={sheet} onClose={() => setSheet(false)} title="Adicionar ao ecrã principal" subtitle="No iPhone e no iPad são 3 toques. Funciona melhor no Safari.">
        <ol className="space-y-4 text-[15px] text-[var(--color-text-primary)]">
          <li className="flex items-center gap-3">
            <span className="flex h-10 w-10 shrink-0 items-center justify-center rounded-full bg-[var(--color-primary)] text-[var(--color-on-primary)]"><Share className="h-5 w-5" /></span>
            <span>Toca em <b>Partilhar</b>, o quadrado com a seta, na barra do navegador.</span>
          </li>
          <li className="flex items-center gap-3">
            <span className="flex h-10 w-10 shrink-0 items-center justify-center rounded-full bg-[var(--color-primary)] text-[var(--color-on-primary)]"><PlusSquare className="h-5 w-5" /></span>
            <span>Escolhe <b>Adicionar ao ecrã principal</b>.</span>
          </li>
          <li className="flex items-center gap-3">
            <span className="flex h-10 w-10 shrink-0 items-center justify-center rounded-full bg-[var(--color-primary)] text-[13px] font-bold text-[var(--color-on-primary)]">OK</span>
            <span>Toca em <b>Adicionar</b>. O ícone fica no ecrã, ao lado das outras apps.</span>
          </li>
        </ol>
        <Button fullWidth variant="primary" className="mt-5" onClick={dismiss}>Percebi</Button>
      </BottomSheet>
    </>
  );
}
