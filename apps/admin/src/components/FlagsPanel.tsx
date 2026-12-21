"use client";

import { useCallback, useEffect, useState } from "react";
import { Button, EmptyState, Skeleton } from "@vaggo/ui";
import { api, formatDateTime, type FlagRow } from "../lib/api";

export function FlagsPanel() {
  const [flags, setFlags] = useState<FlagRow[] | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [key, setKey] = useState("");
  const [description, setDescription] = useState("");
  const [creating, setCreating] = useState(false);

  const load = useCallback(() => {
    api<{ flags: FlagRow[] }>("/admin/flags")
      .then((d) => setFlags(d.flags))
      .catch((e: Error) => setError(e.message));
  }, []);
  useEffect(load, [load]);

  async function toggle(f: FlagRow) {
    setError(null);
    try {
      await api(`/admin/flags/${encodeURIComponent(f.key)}`, { method: "PUT", body: { enabled: !f.enabledGlobally } });
      load();
    } catch (e) {
      setError((e as Error).message);
    }
  }

  async function create(e: React.FormEvent) {
    e.preventDefault();
    setCreating(true);
    setError(null);
    try {
      await api("/admin/flags", { method: "POST", body: { key, description } });
      setKey("");
      setDescription("");
      load();
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setCreating(false);
    }
  }

  return (
    <div className="space-y-6">
      {error ? <p role="alert" className="text-[14px] text-[var(--color-error)]">{error}</p> : null}
      <form onSubmit={create} className="grid gap-3 rounded-[20px] bg-[var(--color-surface)] shadow-[var(--shadow-sm)] p-4 sm:grid-cols-[1fr_2fr_auto] sm:items-end">
        <div>
          <label htmlFor="flag-key" className="field-label">Chave</label>
          <input id="flag-key" required pattern="[a-z0-9][a-z0-9_.\-]{1,63}" title="a-z, 0-9, _ . - (2 a 64 caracteres)" value={key} onChange={(e) => setKey(e.target.value)} className="field" />
        </div>
        <div>
          <label htmlFor="flag-desc" className="field-label">Descrição</label>
          <input id="flag-desc" required maxLength={200} value={description} onChange={(e) => setDescription(e.target.value)} className="field" />
        </div>
        <Button type="submit" size="md" isLoading={creating}>Criar</Button>
      </form>

      {!flags && !error ? <Skeleton className="h-16 w-full" /> : null}
      {flags && flags.length === 0 ? <EmptyState title="Sem funcionalidades" description="Crie a primeira flag acima. Novas flags começam desligadas." /> : null}
      {flags && flags.length > 0 ? (
        <ul className="divide-y divide-[var(--color-border)] rounded-[20px] bg-[var(--color-surface)] shadow-[var(--shadow-sm)]">
          {flags.map((f) => (
            <li key={f.key} className="flex items-center justify-between gap-4 px-4 py-3">
              <div className="min-w-0">
                <p className="font-mono text-[14px] font-semibold">{f.key}</p>
                <p className="text-[13px] text-[var(--color-text-secondary)]">{f.description}</p>
                <p className="text-[12px] tabular-nums text-[var(--color-text-secondary)]">Atualizada {formatDateTime(f.updatedAt)}</p>
              </div>
              <button
                type="button"
                role="switch"
                aria-checked={f.enabledGlobally}
                aria-label={`${f.key}: ${f.enabledGlobally ? "ligada" : "desligada"}`}
                onClick={() => void toggle(f)}
                className={`relative h-8 w-14 shrink-0 rounded-full transition-colors ${f.enabledGlobally ? "bg-[var(--color-primary)]" : "bg-[var(--color-border)]"}`}
              >
                <span className={`absolute top-1 h-6 w-6 rounded-full bg-white shadow transition-all ${f.enabledGlobally ? "left-7" : "left-1"}`} />
              </button>
            </li>
          ))}
        </ul>
      ) : null}
    </div>
  );
}
