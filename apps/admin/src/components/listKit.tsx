"use client";

import { useCallback, useEffect, useState } from "react";
import { Button, Skeleton } from "@vaggo/ui";
import { api, qs, type TenantRow } from "../lib/api";

export const TH = "px-4 py-3 text-[12px] font-semibold uppercase tracking-wider text-[var(--color-text-secondary)]";
export const FIELD = "min-h-[44px] w-full rounded-[12px] border border-[var(--color-border)] bg-[var(--color-surface)] px-3 text-[14px]";

export function useDebounced<T>(value: T, ms = 300): T {
  const [v, setV] = useState(value);
  useEffect(() => {
    const t = setTimeout(() => setV(value), ms);
    return () => clearTimeout(t);
  }, [value, ms]);
  return v;
}

/** Carrega uma lista paginada da API; uma resposta antiga nunca substitui a mais recente. */
export function useList<T>(path: string, params: Record<string, string | number | undefined>) {
  const [data, setData] = useState<T | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [tick, setTick] = useState(0);
  const key = JSON.stringify(params);
  useEffect(() => {
    let live = true;
    api<T>(path + qs(JSON.parse(key) as Record<string, string | number | undefined>))
      .then((d) => { if (live) { setData(d); setError(null); } })
      .catch((e: Error) => { if (live) setError(e.message); });
    return () => { live = false; };
  }, [path, key, tick]);
  const reload = useCallback(() => setTick((n) => n + 1), []);
  return { data, error, reload };
}

export function useTenantOptions(): { slug: string; name: string }[] {
  const [list, setList] = useState<{ slug: string; name: string }[]>([]);
  useEffect(() => {
    api<{ tenants: TenantRow[] }>("/admin/tenants").then((d) => setList(d.tenants.map((t) => ({ slug: t.slug, name: t.name })))).catch(() => undefined);
  }, []);
  return list;
}

export function Field({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <label className="block min-w-[150px] flex-1 text-[12px] font-semibold text-[var(--color-text-secondary)]">
      {label}
      <span className="mt-1 block text-[var(--color-text-primary)]">{children}</span>
    </label>
  );
}

export function SearchField({ value, onChange, placeholder }: { value: string; onChange: (v: string) => void; placeholder: string }) {
  return (
    <Field label="Pesquisar">
      <input type="search" value={value} maxLength={80} placeholder={placeholder} onChange={(e) => onChange(e.target.value)} className={FIELD} />
    </Field>
  );
}

export function SelectField({ label, value, onChange, options }: { label: string; value: string; onChange: (v: string) => void; options: [string, string][] }) {
  return (
    <Field label={label}>
      <select value={value} onChange={(e) => onChange(e.target.value)} className={FIELD}>
        {options.map(([v, l]) => <option key={v} value={v}>{l}</option>)}
      </select>
    </Field>
  );
}

export function TenantSelect({ value, onChange }: { value: string; onChange: (v: string) => void }) {
  const tenants = useTenantOptions();
  return <SelectField label="Barbearia" value={value} onChange={onChange} options={[["", "Todas"], ...tenants.map((t): [string, string] => [t.slug, t.name])]} />;
}

export function Pager({ page, total, pageSize, onPage }: { page: number; total: number; pageSize: number; onPage: (p: number) => void }) {
  const pages = Math.max(1, Math.ceil(total / pageSize));
  const from = total === 0 ? 0 : (page - 1) * pageSize + 1;
  const to = Math.min(total, page * pageSize);
  return (
    <div className="flex flex-wrap items-center justify-between gap-3 text-[13px] text-[var(--color-text-secondary)]">
      <p aria-live="polite">{total === 0 ? "Sem resultados" : `${from}–${to} de ${total}`}</p>
      <div className="flex gap-2">
        <Button size="md" variant="secondary" disabled={page <= 1} onClick={() => onPage(page - 1)}>Anterior</Button>
        <Button size="md" variant="secondary" disabled={page >= pages} onClick={() => onPage(page + 1)}>Seguinte</Button>
      </div>
    </div>
  );
}

export function TableCard({ caption, minWidth, children }: { caption: string; minWidth: number; children: React.ReactNode }) {
  return (
    <div className="overflow-x-auto rounded-[20px] bg-[var(--color-surface)] shadow-[var(--shadow-sm)]">
      <table className="w-full text-left text-[14px]" style={{ minWidth }}>
        <caption className="sr-only">{caption}</caption>
        {children}
      </table>
    </div>
  );
}

export function ListState({ error, data }: { error: string | null; data: unknown }) {
  if (error) return <p role="alert" className="text-[14px] text-[var(--color-error)]">{error}</p>;
  if (!data) return <div aria-busy="true" className="space-y-3">{[0, 1, 2].map((i) => <Skeleton key={i} className="h-14 w-full" />)}</div>;
  return null;
}
