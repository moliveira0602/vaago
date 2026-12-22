"use client";

import { useCallback, useEffect, useState } from "react";
import { Button } from "@vaggo/ui";

type Mode = "" | "open" | "closed";
interface View { mode: Mode; message: string; until?: string }

const MAX = 160;
const PRESETS: Record<Exclude<Mode, "">, string[]> = {
  open: ["Estamos abertos, sem espera", "Abertos até às 20h"],
  closed: ["Voltamos amanhã", "Fechado para almoço, voltamos já", "Hoje não abrimos"],
};

/** Aviso Aberta/Fechada para os clientes: aparece na página pública e na app de marcação. Não bloqueia marcações. */
export function ShopStatusSection() {
  const [saved, setSaved] = useState<View | null>(null);
  const [mode, setMode] = useState<Mode>("");
  const [message, setMessage] = useState("");
  const [duration, setDuration] = useState<"today" | "manual">("today");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [done, setDone] = useState<string | null>(null);

  const load = useCallback(async () => {
    try {
      const res = await fetch("/api/v1/business/shop-status", { cache: "no-store" });
      if (!res.ok) return;
      const v = (await res.json()) as View;
      setSaved(v);
      setMode(v.mode);
      setMessage(v.message ?? "");
      setDuration(v.until ? "today" : "manual");
    } catch { /* sem ligação */ }
  }, []);
  useEffect(() => { void load(); }, [load]);

  if (saved === null) return null;

  const dirty = mode !== saved.mode || message.trim() !== (saved.message ?? "");

  async function save(next: Mode, nextMessage: string) {
    setBusy(true); setError(null); setDone(null);
    try {
      const res = await fetch("/api/v1/business/shop-status", {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ mode: next, message: nextMessage.trim(), duration }),
      });
      const data = (await res.json().catch(() => ({}))) as View & { error?: string };
      if (!res.ok) throw new Error(data.error ?? "Não foi possível guardar o aviso.");
      setSaved(data);
      setMode(data.mode);
      setMessage(data.message ?? "");
      setDone(data.mode === "" ? "Aviso removido." : "Aviso publicado. Pode demorar até 5 minutos a aparecer na página pública.");
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy(false);
    }
  }

  const options: Array<[Mode, string]> = [["", "Sem aviso"], ["open", "Aberta"], ["closed", "Fechada"]];
  return (
    <section aria-label="Aviso aos clientes" className="space-y-3 rounded-[20px] bg-[var(--color-surface)] p-4 shadow-[var(--shadow-sm)]">
      <div>
        <p className="text-[15px] font-semibold">Aviso aos clientes</p>
        <p className="text-[13px] text-[var(--color-text-secondary)]">Mostra «Aberta» ou «Fechada» e uma nota na tua página e na app de marcação. Não impede marcações: os horários continuam a ser os que definiste.</p>
      </div>
      <div role="group" aria-label="Estado" className="grid grid-cols-3 gap-1 rounded-full bg-[var(--color-surface-secondary)] p-1">
        {options.map(([id, label]) => (
          <button key={id || "none"} type="button" aria-pressed={mode === id} onClick={() => { setMode(id); setDone(null); }}
            className={`min-h-[40px] rounded-full text-[14px] font-semibold transition-colors ${mode === id ? "bg-[var(--color-surface)] shadow-[var(--shadow-sm)]" : "text-[var(--color-text-secondary)]"}`}>
            {label}
          </button>
        ))}
      </div>
      {mode !== "" ? (
        <>
          <div>
            <label htmlFor="shop-status-msg" className="mb-1 block text-[13px] font-semibold">Mensagem (opcional)</label>
            <input id="shop-status-msg" className="field" value={message} maxLength={MAX} onChange={(e) => { setMessage(e.target.value); setDone(null); }} placeholder={mode === "closed" ? "Ex.: Voltamos amanhã às 9h" : "Ex.: Abertos até às 20h"} />
            <p className="mt-1 text-right text-[12px] text-[var(--color-text-secondary)]">{message.length}/{MAX}</p>
            <div className="mt-1 flex flex-wrap gap-2">
              {PRESETS[mode].map((p) => (
                <button key={p} type="button" onClick={() => setMessage(p)} className="min-h-[36px] rounded-full bg-[var(--color-surface-secondary)] px-3 text-[13px]">{p}</button>
              ))}
            </div>
          </div>
          <fieldset>
            <legend className="mb-1 text-[13px] font-semibold">Durante quanto tempo</legend>
            <label className="flex min-h-[40px] items-center gap-2 text-[14px]"><input type="radio" name="shop-duration" checked={duration === "today"} onChange={() => setDuration("today")} />Até ao fim do dia</label>
            <label className="flex min-h-[40px] items-center gap-2 text-[14px]"><input type="radio" name="shop-duration" checked={duration === "manual"} onChange={() => setDuration("manual")} />Até eu mudar</label>
          </fieldset>
        </>
      ) : null}
      <Button fullWidth variant="primary" isLoading={busy} disabled={busy || (!dirty && !(mode !== "" && duration !== (saved.until ? "today" : "manual")))} onClick={() => void save(mode, message)}>
        {mode === "" ? "Remover aviso" : "Publicar aviso"}
      </Button>
      {saved.mode !== "" && saved.until ? <p className="text-[12px] text-[var(--color-text-secondary)]">Ativo até {new Intl.DateTimeFormat("pt-PT", { weekday: "short", hour: "2-digit", minute: "2-digit" }).format(new Date(saved.until))}.</p> : null}
      {error ? <p role="alert" className="text-[13px] text-[var(--color-danger,#b3261e)]">{error}</p> : null}
      {done ? <p role="status" className="text-[13px] text-[var(--color-text-secondary)]">{done}</p> : null}
    </section>
  );
}
