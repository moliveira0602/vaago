"use client";

import { useState } from "react";
import { EmptyState, StatusBadge } from "@vaggo/ui";
import { BOOKING_STATUS_LABEL, formatEuro, type BookingRow, type Page } from "../lib/api";
import { Field, FIELD, ListState, Pager, SearchField, SelectField, TableCard, TenantSelect, TH, useDebounced, useList } from "./listKit";

const TONE: Record<string, "success" | "warning" | "error" | "primary" | "neutral"> = {
  pending: "warning", confirmed: "primary", checked_in: "primary", in_progress: "primary", completed: "success", cancelled: "error", no_show: "error",
};

function when(iso: string, tz: string): string {
  return new Intl.DateTimeFormat("pt-PT", { dateStyle: "short", timeStyle: "short", timeZone: tz }).format(new Date(iso));
}

export function BookingsPanel() {
  const [q, setQ] = useState("");
  const [tenant, setTenant] = useState("");
  const [status, setStatus] = useState("");
  const [from, setFrom] = useState("");
  const [to, setTo] = useState("");
  const [page, setPage] = useState(1);
  const dq = useDebounced(q);
  const reset = <T,>(set: (v: T) => void) => (v: T) => { set(v); setPage(1); };
  const { data, error } = useList<{ bookings: BookingRow[] } & Page>("/admin/bookings", { q: dq, tenant, status, from, to, page });
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap gap-3">
        <SearchField value={q} onChange={reset(setQ)} placeholder="Referência, cliente ou telefone" />
        <TenantSelect value={tenant} onChange={reset(setTenant)} />
        <SelectField label="Estado" value={status} onChange={reset(setStatus)} options={[["", "Todos"], ...Object.entries(BOOKING_STATUS_LABEL)]} />
        <Field label="De"><input type="date" value={from} onChange={(e) => reset(setFrom)(e.target.value)} className={FIELD} /></Field>
        <Field label="Até"><input type="date" value={to} onChange={(e) => reset(setTo)(e.target.value)} className={FIELD} /></Field>
      </div>
      <ListState error={error} data={data} />
      {data && data.bookings.length === 0 ? <EmptyState title="Sem marcações" description="Nenhuma marcação corresponde aos filtros." /> : null}
      {data && data.bookings.length > 0 ? (
        <>
          <TableCard caption="Marcações de todas as barbearias" minWidth={980}>
            <thead className="border-b border-[var(--color-border)]">
              <tr><th scope="col" className={TH}>Quando</th><th scope="col" className={TH}>Barbearia</th><th scope="col" className={TH}>Cliente</th><th scope="col" className={TH}>Serviço</th><th scope="col" className={TH}>Estado</th><th scope="col" className={`${TH} text-right`}>Preço</th><th scope="col" className={TH}>Referência</th></tr>
            </thead>
            <tbody>
              {data.bookings.map((b) => (
                <tr key={b.id} className="border-b border-[var(--color-border)] last:border-0">
                  <td className="whitespace-nowrap px-4 py-3 tabular-nums">{when(b.startsAt, b.timezone)}</td>
                  <td className="px-4 py-3">{b.tenantName}<p className="text-[12px] text-[var(--color-text-secondary)]">com {b.professional}</p></td>
                  <td className="px-4 py-3"><p className="font-semibold">{b.customerName}</p><p className="text-[12px] tabular-nums text-[var(--color-text-secondary)]">{b.customerPhone || "—"}</p></td>
                  <td className="px-4 py-3">{b.services || "—"}</td>
                  <td className="px-4 py-3"><StatusBadge tone={TONE[b.status] ?? "neutral"}>{BOOKING_STATUS_LABEL[b.status] ?? b.status}</StatusBadge></td>
                  <td className="px-4 py-3 text-right tabular-nums">{formatEuro(b.priceCents)}</td>
                  <td className="px-4 py-3 font-mono text-[12px] text-[var(--color-text-secondary)]">{b.referenceCode}</td>
                </tr>
              ))}
            </tbody>
          </TableCard>
          <Pager page={data.page} total={data.total} pageSize={data.pageSize} onPage={setPage} />
        </>
      ) : null}
    </div>
  );
}
