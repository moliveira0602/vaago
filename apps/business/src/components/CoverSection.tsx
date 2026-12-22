"use client";

import { useEffect, useState } from "react";
import { PhotoUploader } from "@vaggo/ui";

/** Fotografia de capa da barbearia: aparece no ecrã inicial da app de marcações. Só dono e gerente. */
export function CoverSection() {
  const [url, setUrl] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    let alive = true;
    fetch("/api/v1/business/images/cover", { cache: "no-store" })
      .then((res) => (res.ok ? (res.json() as Promise<{ coverUrl: string }>) : null))
      .then((data) => { if (alive) setUrl(data?.coverUrl || null); })
      .catch(() => undefined);
    return () => { alive = false; };
  }, []);

  async function save(dataUrl: string) {
    setBusy(true);
    setError(null);
    try {
      const res = await fetch("/api/v1/business/images/cover", {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ dataUrl }),
      });
      const data = (await res.json().catch(() => null)) as { url?: string; error?: string } | null;
      if (!res.ok || !data?.url) throw new Error(data?.error ?? "Não foi possível guardar a fotografia.");
      setUrl(data.url);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Erro de ligação ao servidor.");
    } finally {
      setBusy(false);
    }
  }

  async function remove() {
    setBusy(true);
    setError(null);
    try {
      const res = await fetch("/api/v1/business/images/cover", { method: "DELETE" });
      if (!res.ok) throw new Error("Não foi possível remover a fotografia.");
      setUrl(null);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Erro de ligação ao servidor.");
    } finally {
      setBusy(false);
    }
  }

  return (
    <section aria-label="Fotografia de capa" className="space-y-3 rounded-[20px] bg-[var(--color-surface)] p-4 shadow-[var(--shadow-sm)]">
      <p className="text-[15px] font-semibold">Fotografia de capa</p>
      <PhotoUploader
        label="Capa da barbearia"
        hint="Mostra o teu espaço ou o teu trabalho. Aparece no ecrã inicial dos clientes e é recortada em formato panorâmico."
        photoUrl={url}
        aspect={16 / 9}
        maxSide={1280}
        maxBytes={250 * 1024}
        previewWidth={128}
        busy={busy}
        error={error}
        onUpload={save}
        onRemove={remove}
        onError={setError}
      />
    </section>
  );
}
