"use client";

import { useState } from "react";
import { EmptyState, StatusBadge } from "@vaggo/ui";
import { formatDateTime, type CustomerRow, type Page } from "../lib/api";
import { ListState, Pager, SearchField, TableCard, TenantSelect, TH, useDebounced, useList } from "./listKit";

export function CustomersPanel() {
  const [q, setQ] = useState("");
  const [tenant, setTenant] = useState("");
  const [page, setPage] = useState(1);
  const dq = useDebounced(q);
  const { data, error } = useList<{ customers: CustomerRow[] } & Page>("/admin/customers", { q: dq, tenant, page });
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap gap-3">
        <SearchField value={q} onChange={(v) => { setQ(v); setPage(1); }} placeholder="Nome, telefone ou e-mail" />
        <TenantSelect value={tenant} onChange={(v) => { setTenant(v); setPage(1); }} />
      </div>
      <ListState error={error} data={data} />
      {data && data.customers.length === 0 ? <EmptyState title="Sem clientes" description="Nenhum cliente corresponde à pesquisa." /> : null}
      {data && data.customers.length > 0 ? (
        <>
          <TableCard caption="Clientes inscritos em todas as barbearias" minWidth={860}>
            <thead className="border-b border-[var(--color-border)]">
              <tr><th scope="col" className={TH}>Cliente</th><th scope="col" className={TH}>Contacto</th><th scope="col" className={TH}>Barbearia</th><th scope="col" className={`${TH} text-right`}>Marcações</th><th scope="col" className={TH}>Última</th><th scope="col" className={TH}>Inscrito</th></tr>
            </thead>
            <tbody>
              {data.customers.map((c) => (
                <tr key={c.id} className="border-b border-[var(--color-border)] last:border-0">
                  <td className="px-4 py-3">
                    <p className={c.erased ? "text-[var(--color-text-secondary)]" : "font-semibold"}>{c.name}</p>
                    {c.erased ? <StatusBadge tone="neutral">Dados eliminados</StatusBadge> : c.marketingOptIn ? <p className="text-[12px] text-[var(--color-text-secondary)]">Aceita comunicações</p> : null}
                  </td>
                  <td className="px-4 py-3 tabular-nums">{c.phone || "—"}{c.email ? <p className="text-[12px] text-[var(--color-text-secondary)]">{c.email}</p> : null}</td>
                  <td className="px-4 py-3">{c.tenantName}<p className="text-[12px] text-[var(--color-text-secondary)]">{c.tenantSlug}</p></td>
                  <td className="px-4 py-3 text-right tabular-nums">{c.bookings}</td>
                  <td className="whitespace-nowrap px-4 py-3 tabular-nums text-[var(--color-text-secondary)]">{c.lastBookingAt ? formatDateTime(c.lastBookingAt) : "—"}</td>
                  <td className="whitespace-nowrap px-4 py-3 tabular-nums text-[var(--color-text-secondary)]">{formatDateTime(c.createdAt)}</td>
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
