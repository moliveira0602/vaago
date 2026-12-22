"use client";

import { useMemo, useState } from "react";
import { Download, Phone, Search, ShieldCheck, Trash2, Users } from "lucide-react";
import { Avatar, BottomSheet, Button, EmptyState, StatusBadge } from "@vaggo/ui";
import { formatCurrency } from "@vaggo/config";
import type { CustomerRow } from "./domain";

const FREQUENT_FROM = 5;

function formatPhone(e164: string): string {
  const pt = /^\+351(\d{3})(\d{3})(\d{3})$/.exec(e164);
  return pt ? `+351 ${pt[1]} ${pt[2]} ${pt[3]}` : e164;
}

async function apiError(res: Response, fallback: string): Promise<string> {
  try {
    const data = (await res.json()) as { error?: string };
    return data.error ?? fallback;
  } catch {
    return fallback;
  }
}

/** Direitos RGPD do cliente: exportar os dados e eliminá-los (anonimização irreversível). */
function PrivacySheet({ customer, onClose, onErased }: { customer: CustomerRow | null; onClose: () => void; onErased: () => void }) {
  const [busy, setBusy] = useState<"export" | "erase" | null>(null);
  const [confirming, setConfirming] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [done, setDone] = useState<string | null>(null);

  function close() {
    setConfirming(false);
    setError(null);
    setDone(null);
    onClose();
  }

  async function exportData() {
    if (!customer) return;
    setBusy("export");
    setError(null);
    setDone(null);
    try {
      const res = await fetch(`/api/v1/business/customers/${customer.id}/export`, { cache: "no-store" });
      if (!res.ok) {
        setError(await apiError(res, "Não foi possível exportar os dados."));
        return;
      }
      const url = URL.createObjectURL(await res.blob());
      const link = document.createElement("a");
      link.href = url;
      link.download = `vaago-cliente-${customer.id.slice(0, 8)}.json`;
      document.body.append(link);
      link.click();
      link.remove();
      URL.revokeObjectURL(url);
      setDone("Ficheiro descarregado. Contém dados pessoais: guarda-o e partilha-o com cuidado.");
    } catch {
      setError("Sem ligação. Tenta outra vez.");
    } finally {
      setBusy(null);
    }
  }

  async function erase() {
    if (!customer) return;
    setBusy("erase");
    setError(null);
    try {
      const res = await fetch(`/api/v1/business/customers/${customer.id}/erase`, { method: "POST" });
      if (!res.ok) {
        setConfirming(false);
        setError(await apiError(res, "Não foi possível eliminar os dados."));
        return;
      }
      setConfirming(false);
      onErased();
      close();
    } catch {
      setError("Sem ligação. Tenta outra vez.");
    } finally {
      setBusy(null);
    }
  }

  return (
    <BottomSheet open={Boolean(customer)} onClose={close} title={customer?.fullName ?? "Cliente"} subtitle="Dados pessoais e privacidade (RGPD)">
      {customer ? (
        <div className="space-y-3">
          <dl className="space-y-1 rounded-[16px] bg-[var(--color-surface-secondary)] p-3.5 text-[14px]">
            <div className="flex justify-between gap-3"><dt className="text-[var(--color-text-secondary)]">Telemóvel</dt><dd className="tabular-nums">{formatPhone(customer.phoneE164)}</dd></div>
            <div className="flex justify-between gap-3"><dt className="text-[var(--color-text-secondary)]">E-mail</dt><dd className="truncate">{customer.email ?? "—"}</dd></div>
            <div className="flex justify-between gap-3"><dt className="text-[var(--color-text-secondary)]">Visitas</dt><dd className="tabular-nums">{customer.visitsCount}</dd></div>
          </dl>

          <Button fullWidth variant="secondary" isLoading={busy === "export"} onClick={() => void exportData()}>
            <Download className="h-4 w-4" aria-hidden="true" /> Exportar dados (JSON)
          </Button>
          <p className="text-[12px] text-[var(--color-text-secondary)]">Tudo o que a Vaago guarda sobre este cliente: contactos, consentimento, marcações e avaliações. Útil para responder a um pedido de acesso.</p>

          {confirming ? (
            <div role="alertdialog" aria-label="Confirmar eliminação" className="space-y-3 rounded-[16px] border border-[var(--color-error)] p-3.5">
              <p className="text-[14px] font-semibold">Eliminar os dados de {customer.fullName}?</p>
              <p className="text-[13px] text-[var(--color-text-secondary)]">Apaga o nome, telemóvel, e-mail, notas, dispositivos de notificação e o texto livre das marcações e avaliações. As marcações ficam no histórico, sem identificação. <strong>Não dá para desfazer.</strong></p>
              <div className="grid grid-cols-2 gap-2">
                <Button variant="secondary" onClick={() => setConfirming(false)}>Cancelar</Button>
                <Button variant="danger" isLoading={busy === "erase"} onClick={() => void erase()}>Eliminar</Button>
              </div>
            </div>
          ) : (
            <Button fullWidth variant="ghost" onClick={() => { setError(null); setDone(null); setConfirming(true); }}>
              <Trash2 className="h-4 w-4" aria-hidden="true" /> Eliminar dados do cliente
            </Button>
          )}
          {error ? <p role="alert" className="text-[13px] text-[var(--color-error)]">{error}</p> : null}
          {done ? <p role="status" className="text-[13px] text-[var(--color-text-secondary)]">{done}</p> : null}
        </div>
      ) : null}
    </BottomSheet>
  );
}

export function CustomersPanel({ customers, onErased }: { customers: CustomerRow[]; onErased: () => void }) {
  const [query, setQuery] = useState("");
  const [privacyFor, setPrivacyFor] = useState<CustomerRow | null>(null);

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
                <p className="truncate text-[15px] font-semibold">{c.fullName}</p>
                <p className="mt-0.5 tabular-nums text-[13px] text-[var(--color-text-secondary)]">{formatPhone(c.phoneE164)}</p>
                <p className="mt-0.5 flex flex-wrap items-center gap-x-2 gap-y-1 text-[12px] text-[var(--color-text-secondary)]">
                  <span>{c.visitsCount} {c.visitsCount === 1 ? "visita" : "visitas"} · <span className="tabular-nums font-semibold text-[var(--color-text-primary)]">{formatCurrency(c.totalPaidCents)}</span></span>
                  {c.visitsCount >= FREQUENT_FROM ? <StatusBadge tone="primary">Frequente</StatusBadge> : null}
                </p>
              </div>
              <button type="button" onClick={() => setPrivacyFor(c)} aria-label={`Privacidade e dados de ${c.fullName}`} className="flex h-11 w-11 shrink-0 items-center justify-center rounded-full bg-[var(--color-surface-secondary)]">
                <ShieldCheck className="h-4 w-4" aria-hidden="true" />
              </button>
              <a href={`tel:${c.phoneE164}`} aria-label={`Ligar a ${c.fullName}`} className="flex h-11 w-11 shrink-0 items-center justify-center rounded-full bg-[var(--color-surface-secondary)]">
                <Phone className="h-4 w-4" aria-hidden="true" />
              </a>
            </li>
          ))}
        </ul>
      )}
      <PrivacySheet customer={privacyFor} onClose={() => setPrivacyFor(null)} onErased={onErased} />
    </div>
  );
}
