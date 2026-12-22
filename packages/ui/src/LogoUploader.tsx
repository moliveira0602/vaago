"use client";

import { useId, useRef, useState } from "react";
import { Button } from "./Button";

const MAX_BYTES = 140 * 1024;
const ACCEPTED = ["image/png", "image/jpeg", "image/webp"];

function loadImage(file: File): Promise<HTMLImageElement> {
  return new Promise((resolve, reject) => {
    const url = URL.createObjectURL(file);
    const img = new Image();
    img.onload = () => { URL.revokeObjectURL(url); resolve(img); };
    img.onerror = () => { URL.revokeObjectURL(url); reject(new Error("Não foi possível ler a imagem.")); };
    img.src = url;
  });
}

/** Reduz a imagem (máx. 512 px) e converte para WebP, mantendo a transparência, abaixo do limite da API. */
export async function prepareLogo(file: File): Promise<string> {
  if (!ACCEPTED.includes(file.type)) throw new Error("Use uma imagem PNG, JPEG ou WebP.");
  if (file.size > 12 * 1024 * 1024) throw new Error("A imagem é demasiado grande.");
  const img = await loadImage(file);
  for (const side of [512, 384, 256, 160]) {
    const scale = Math.min(1, side / Math.max(img.naturalWidth, img.naturalHeight));
    const canvas = document.createElement("canvas");
    canvas.width = Math.max(1, Math.round(img.naturalWidth * scale));
    canvas.height = Math.max(1, Math.round(img.naturalHeight * scale));
    const ctx = canvas.getContext("2d");
    if (!ctx) throw new Error("O browser não consegue processar a imagem.");
    ctx.drawImage(img, 0, 0, canvas.width, canvas.height);
    for (const quality of [0.92, 0.8, 0.65]) {
      const dataUrl = canvas.toDataURL("image/webp", quality);
      // base64 → bytes aproximados
      if (dataUrl.startsWith("data:image/webp") && (dataUrl.length - 23) * 0.75 <= MAX_BYTES) return dataUrl;
    }
    // O Safari não gera WebP no canvas: recorre a PNG, que mantém a transparência do logo.
    const png = canvas.toDataURL("image/png");
    if (png.startsWith("data:image/png") && (png.length - png.indexOf(",") - 1) * 0.75 <= MAX_BYTES) return png;
  }
  throw new Error("A imagem continua demasiado pesada. Tente um logo mais simples.");
}

export interface LogoUploaderProps {
  name: string;
  logoUrl: string | null;
  canEdit?: boolean;
  busy?: boolean;
  error?: string | null;
  onUpload: (dataUrl: string) => void | Promise<void>;
  onRemove: () => void | Promise<void>;
  onError?: (message: string) => void;
}

export function LogoUploader({ name, logoUrl, canEdit = true, busy = false, error, onUpload, onRemove, onError }: LogoUploaderProps) {
  const inputId = useId();
  const inputRef = useRef<HTMLInputElement>(null);
  const [preparing, setPreparing] = useState(false);
  const initials = name.split(/\s+/).filter(Boolean).slice(0, 2).map((w) => w[0]?.toUpperCase()).join("") || "?";

  async function onFile(file: File | undefined) {
    if (!file) return;
    setPreparing(true);
    try {
      await onUpload(await prepareLogo(file));
    } catch (e) {
      onError?.((e as Error).message);
    } finally {
      setPreparing(false);
      if (inputRef.current) inputRef.current.value = "";
    }
  }

  const loading = busy || preparing;
  return (
    <div className="flex items-center gap-4">
      <div className="flex h-[72px] w-[72px] shrink-0 items-center justify-center overflow-hidden rounded-[18px] border border-[var(--color-border)] bg-[var(--color-surface)]">
        {logoUrl ? (
          // eslint-disable-next-line @next/next/no-img-element -- data URL pequeno, não passa pelo otimizador
          <img src={logoUrl} alt={`Logo de ${name}`} className="h-full w-full object-contain" />
        ) : (
          <span aria-hidden="true" className="text-[22px] font-bold text-[var(--color-text-secondary)]">{initials}</span>
        )}
      </div>
      <div className="min-w-0 flex-1 space-y-2">
        {canEdit ? (
          <div className="flex flex-wrap gap-2">
            <input id={inputId} ref={inputRef} type="file" accept={ACCEPTED.join(",")} className="sr-only" onChange={(e) => void onFile(e.target.files?.[0])} />
            <Button type="button" size="md" variant="secondary" isLoading={loading} onClick={() => inputRef.current?.click()}>
              {logoUrl ? "Trocar logo" : "Carregar logo"}
            </Button>
            {logoUrl ? <Button type="button" size="md" variant="ghost" disabled={loading} onClick={() => void onRemove()}>Remover</Button> : null}
          </div>
        ) : null}
        <p className="text-[12px] text-[var(--color-text-secondary)]">PNG, JPEG ou WebP. É reduzido automaticamente. Aparece na app dos clientes.</p>
        {error ? <p role="alert" className="text-[13px] text-[var(--color-error)]">{error}</p> : null}
      </div>
    </div>
  );
}
