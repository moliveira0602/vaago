"use client";

import { useMemo, useState } from "react";
import { Phone, Search, Users } from "lucide-react";
import { Avatar, EmptyState, StatusBadge } from "@vaggo/ui";
import { formatCurrency } from "@vaggo/config";
import type { CustomerRow } from "./domain";

const FREQUENT_FROM = 5;

function formatPhone(e164: string): string {
  const pt = /^\+351(\d{3})(\d{3})(\d{3})$/.exec(e164);
  return pt ? `+351 ${pt[1]} ${pt[2]} ${pt[3]}` : e164;
}

export function CustomersPanel({ customers }: { customers: CustomerRow[] }) {
  const [query, setQuery] = useState("");

  const sorted = useMemo(
    () => [...customers].sort((a, b) => b.visitsCount - a.visitsCount || a.fullName.localeCompare(b.fullName, "pt")),
    [customers],
  );
  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    const digits = q.replace(/\D/g, "");
    if (!q) return sorted;
    return sorted.filter((c) => c.fullName.toLowerCase().includes(q) || (digits.length >= 3 && c.phoneE164.replace(/\D/g, "").includes(digits)));
  }, [sorted, query]);

  const totalPaid = customers.reduce((sum, c) => sum + c.totalPaidCents, 0);
  const frequent = customers.filter((c) => c.visitsCount >= FREQUENT_FROM).length;

  if (customers.length === 0) {
    return (
      <EmptyState
        icon={<Users className="h-6 w-6" />}
        title="Ainda sem clientes"
        description="Os clientes são criados automaticamente quando fazem uma marcação."
      />
    );
  }

  return (
    <div className="space-y-5">
      <section aria-label="Resumo" className="grid grid-cols-3 gap-3">
        <div className="rounded-[20px] bg-[var(--color-ink)] p-4 text-[var(--color-on-ink)] shadow-[var(--shadow-md)]">
          <p className="text-[12px] opacity-70">Clientes</p>
          <p className="mt-1 tabular-nums text-[28px] font-bold leading-none text-[var(--color-accent)]">{customers.length}</p>
        </div>
        <div className="rounded-[20px] bg-[var(--color-surface)] p-4 shadow-[var(--shadow-sm)]">
          <p className="text-[12px] text-[var(--color-text-secondary)]">Frequentes</p>
          <p className="mt-1 tabular-nums text-[28px] font-bold leading-none">{frequent}</p>
        </div>
        <div className="rounded-[20px] bg-[var(--color-surface)] p-4 shadow-[var(--shadow-sm)]">
          <p className="text-[12px] text-[var(--color-text-secondary)]">Faturado</p>
          <p className="mt-1 tabular-nums text-[20px] font-bold leading-none">{formatCurrency(totalPaid)}</p>
        </div>
      </section>

      <div className="relative">
        <Search className="pointer-events-none absolute left-4 top-1/2 h-4 w-4 -translate-y-1/2 text-[var(--color-text-secondary)]" aria-hidden="true" />
        <input
          type="search"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          placeholder="Procurar por nome ou telemóvel"
          aria-label="Procurar clientes"
          className="field !pl-11"
        />
      </div>

      {filtered.length === 0 ? (
        <EmptyState title="Sem resultados" description="Nenhum cliente corresponde à pesquisa. Experimente só uma parte do nome ou do número." />
      ) : (
        <ul className="space-y-2.5">
          {filtered.map((c) => (
            <li key={c.id} className="flex items-center gap-3 rounded-[20px] bg-[var(--color-surface)] p-3.5 shadow-[var(--shadow-sm)]">
              <Avatar name={c.fullName} />
              <div className="min-w-0 flex-1">
                <div className="flex items-center gap-2">
                  <p className="truncate text-[15px] font-semibold">{c.fullName}</p>
                  {c.visitsCount >= FREQUENT_FROM ? <StatusBadge tone="primary">Frequente</StatusBadge> : null}
                </div>
                <p className="mt-0.5 tabular-nums text-[13px] text-[var(--color-text-secondary)]">{formatPhone(c.phoneE164)}</p>
                <p className="mt-0.5 text-[12px] text-[var(--color-text-secondary)]">
                  {c.visitsCount} {c.visitsCount === 1 ? "visita" : "visitas"} · <span className="tabular-nums font-semibold text-[var(--color-text-primary)]">{formatCurrency(c.totalPaidCents)}</span>
                </p>
              </div>
              <a href={`tel:${c.phoneE164}`} aria-label={`Ligar a ${c.fullName}`} className="flex h-11 w-11 shrink-0 items-center justify-center rounded-full bg-[var(--color-surface-secondary)]">
                <Phone className="h-4 w-4" aria-hidden="true" />
              </a>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
