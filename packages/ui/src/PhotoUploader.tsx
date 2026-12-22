"use client";

import { useId, useRef, useState } from "react";
import { Button } from "./Button";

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

/**
 * Reduz a fotografia (lado maior até `maxSide`), recorta ao enquadramento pedido e converte para WebP
 * abaixo de `maxBytes`. O recorte é centrado, para a imagem ficar igual em todos os ecrãs.
 */
export async function preparePhoto(file: File, opts: { maxSide: number; maxBytes: number; aspect: number }): Promise<string> {
  if (!ACCEPTED.includes(file.type)) throw new Error("Use uma imagem PNG, JPEG ou WebP.");
  if (file.size > 20 * 1024 * 1024) throw new Error("A imagem é demasiado grande.");
  const img = await loadImage(file);
  // Retângulo de origem com o enquadramento pedido (largura / altura), centrado.
  let sw = img.naturalWidth;
  let sh = img.naturalHeight;
  if (sw / sh > opts.aspect) sw = Math.round(sh * opts.aspect);
  else sh = Math.round(sw / opts.aspect);
  const sx = Math.round((img.naturalWidth - sw) / 2);
  const sy = Math.round((img.naturalHeight - sh) / 2);
  for (const side of [opts.maxSide, Math.round(opts.maxSide * 0.8), Math.round(opts.maxSide * 0.6), Math.round(opts.maxSide * 0.45)]) {
    const scale = Math.min(1, side / Math.max(sw, sh));
    const canvas = document.createElement("canvas");
    canvas.width = Math.max(1, Math.round(sw * scale));
    canvas.height = Math.max(1, Math.round(sh * scale));
    const ctx = canvas.getContext("2d");
    if (!ctx) throw new Error("O browser não consegue processar a imagem.");
    ctx.drawImage(img, sx, sy, sw, sh, 0, 0, canvas.width, canvas.height);
    // O Safari não sabe gerar WebP no canvas (devolve PNG): nesse caso usa JPEG, que todos os browsers geram.
    for (const mime of ["image/webp", "image/jpeg"]) {
      for (const quality of [0.86, 0.74, 0.62, 0.5]) {
        const dataUrl = canvas.toDataURL(mime, quality);
        if (dataUrl.startsWith(`data:${mime}`) && (dataUrl.length - dataUrl.indexOf(",") - 1) * 0.75 <= opts.maxBytes) return dataUrl;
      }
    }
  }
  throw new Error("A imagem continua demasiado pesada. Tente outra fotografia.");
}

export interface PhotoUploaderProps {
  label: string;
  hint?: string;
  photoUrl: string | null;
  /** Largura / altura do enquadramento (ex.: 16/9 para a capa, 1 para um serviço). */
  aspect: number;
  maxSide: number;
  maxBytes: number;
  busy?: boolean;
  error?: string | null;
  onUpload: (dataUrl: string) => void | Promise<void>;
  onRemove: () => void | Promise<void>;
  onError?: (message: string) => void;
  /** Largura do pré-visualizador em px (a altura segue o enquadramento). */
  previewWidth?: number;
}

export function PhotoUploader({ label, hint, photoUrl, aspect, maxSide, maxBytes, busy = false, error, onUpload, onRemove, onError, previewWidth = 120 }: PhotoUploaderProps) {
  const inputId = useId();
  const inputRef = useRef<HTMLInputElement>(null);
  const [preparing, setPreparing] = useState(false);
  const loading = busy || preparing;

  async function onFile(file: File | undefined) {
    if (!file) return;
    setPreparing(true);
    try {
      await onUpload(await preparePhoto(file, { maxSide, maxBytes, aspect }));
    } catch (e) {
      onError?.((e as Error).message);
    } finally {
      setPreparing(false);
      if (inputRef.current) inputRef.current.value = "";
    }
  }

  return (
    <div className="flex items-start gap-4">
      <div
        className="flex shrink-0 items-center justify-center overflow-hidden rounded-[14px] border border-[var(--color-border)] bg-[var(--color-surface)]"
        style={{ width: previewWidth, height: Math.round(previewWidth / aspect) }}
      >
        {photoUrl ? (
          // eslint-disable-next-line @next/next/no-img-element -- imagem pequena, servida pela API
          <img src={photoUrl} alt={label} className="h-full w-full object-cover" />
        ) : (
          <span aria-hidden="true" className="px-2 text-center text-[12px] text-[var(--color-text-secondary)]">Sem fotografia</span>
        )}
      </div>
      <div className="min-w-0 flex-1 space-y-2">
        <p className="text-[14px] font-semibold">{label}</p>
        <div className="flex flex-wrap gap-2">
          <input id={inputId} ref={inputRef} type="file" accept={ACCEPTED.join(",")} className="sr-only" onChange={(e) => void onFile(e.target.files?.[0])} />
          <Button type="button" size="md" variant="secondary" isLoading={loading} onClick={() => inputRef.current?.click()}>
            {photoUrl ? "Trocar" : "Carregar"}
          </Button>
          {photoUrl ? <Button type="button" size="md" variant="ghost" disabled={loading} onClick={() => void onRemove()}>Remover</Button> : null}
        </div>
        {hint ? <p className="text-[12px] text-[var(--color-text-secondary)]">{hint}</p> : null}
        {error ? <p role="alert" className="text-[13px] text-[var(--color-error)]">{error}</p> : null}
      </div>
    </div>
  );
}
