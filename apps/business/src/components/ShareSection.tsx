"use client";

import { useEffect, useState } from "react";
import { Button } from "@vaggo/ui";

type Share = {
  slug: string;
  pageUrl: string;
  bookingUrl: string;
  whatsappUrl: string;
  facebookUrl: string;
  embedSnippet: string;
  qrPath: string;
};

/** Link público, QR Code e atalhos de partilha da página da barbearia. */
export function ShareSection() {
  const [share, setShare] = useState<Share | null>(null);
  const [failed, setFailed] = useState(false);
  const [notice, setNotice] = useState<string | null>(null);

  useEffect(() => {
    let alive = true;
    fetch("/api/v1/business/share", { cache: "no-store" })
      .then((res) => (res.ok ? (res.json() as Promise<Share>) : Promise.reject(new Error(String(res.status)))))
      .then((data) => alive && setShare(data))
      .catch(() => alive && setFailed(true));
    return () => {
      alive = false;
    };
  }, []);

  // Regista o passo "Partilhar o link ou o QR Code" do onboarding (só uma vez por sessão).
  function markShared() {
    void fetch("/api/v1/business/onboarding/shared", { method: "POST" }).catch(() => undefined);
  }

  async function copy(text: string, message: string) {
    markShared();
    try {
      await navigator.clipboard.writeText(text);
      setNotice(message);
    } catch {
      setNotice("Não foi possível copiar. Seleciona o texto e copia manualmente.");
    }
  }

  if (failed) return null;
  if (!share) return null;

  return (
    <section aria-label="Partilhar a página da barbearia" className="rounded-[20px] bg-[var(--color-surface)] shadow-[var(--shadow-sm)] p-4 space-y-3">
      <div>
        <p className="text-[15px] font-semibold">A tua página de marcações</p>
        <p className="text-[13px] text-[var(--color-text-secondary)]">Partilha este link com os clientes. Não precisam de instalar nada.</p>
      </div>
      <p className="break-all rounded-[12px] bg-[var(--color-surface-muted,#f1f2ee)] px-3 py-2 text-[14px] font-medium">{share.pageUrl}</p>
      <div className="grid grid-cols-2 gap-2">
        <Button size="md" variant="primary" onClick={() => void copy(share.pageUrl, "Link copiado.")}>Copiar link</Button>
        <a
          href={share.pageUrl}
          target="_blank"
          rel="noopener noreferrer"
          className="inline-flex min-h-[44px] items-center justify-center rounded-[14px] border border-[var(--color-border,#d7dbd3)] text-[14px] font-semibold"
        >
          Ver página
        </a>
        <a
          href={share.whatsappUrl}
          target="_blank"
          rel="noopener noreferrer"
          onClick={markShared}
          className="inline-flex min-h-[44px] items-center justify-center rounded-[14px] border border-[var(--color-border,#d7dbd3)] text-[14px] font-semibold"
        >
          WhatsApp
        </a>
        <a
          href={share.facebookUrl}
          target="_blank"
          rel="noopener noreferrer"
          onClick={markShared}
          className="inline-flex min-h-[44px] items-center justify-center rounded-[14px] border border-[var(--color-border,#d7dbd3)] text-[14px] font-semibold"
        >
          Facebook
        </a>
        <Button size="md" variant="secondary" onClick={() => void copy(share.pageUrl, "Link copiado. Cola-o na bio do Instagram.")}>Instagram</Button>
        <Button size="md" variant="secondary" onClick={() => void copy(share.embedSnippet, "Código copiado. Cola-o no site da barbearia.")}>Para o meu site</Button>
      </div>
      <div className="flex items-center gap-4">
        {/* eslint-disable-next-line @next/next/no-img-element */}
        <img src={share.qrPath} width={120} height={120} alt={`QR Code da página ${share.slug}`} className="h-[120px] w-[120px] rounded-[12px] bg-white" />
        <div className="space-y-1 text-[13px] text-[var(--color-text-secondary)]">
          <p>Imprime o QR Code e coloca-o na montra ou no balcão.</p>
          <a href={share.qrPath} download={`${share.slug}-qr.png`} onClick={markShared} className="font-semibold text-[var(--color-text)] underline">Transferir QR Code</a>
        </div>
      </div>
      <p role="status" aria-live="polite" className="min-h-[18px] text-[13px] font-semibold">{notice}</p>
    </section>
  );
}
