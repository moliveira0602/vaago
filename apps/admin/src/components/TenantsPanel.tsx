"use client";

import { useCallback, useEffect, useState } from "react";
import { Button, EmptyState, Skeleton, StatusBadge } from "@vaggo/ui";
import { CreateTenantForm } from "./CreateTenantForm";
import { TenantDetailView } from "./TenantDetailView";
import { SearchField, SelectField, TableCard, TH, useDebounced } from "./listKit";
import { api, formatDateTime, PLAN_LABEL, qs, STATUS_LABEL, type TenantRow, type TenantStatus } from "../lib/api";

const TONE: Record<TenantStatus, "success" | "warning" | "error"> = { active: "success", onboarding: "warning", suspended: "error" };

function daysLeft(iso: string): number {
  return Math.ceil((new Date(iso).getTime() - Date.now()) / 86_400_000);
}

function Trial({ t }: { t: TenantRow }) {
  if (t.subscriptionStatus !== "trialing" || !t.trialEndsAt) return <span className="text-[var(--color-text-secondary)]">{t.subscriptionStatus === "active" ? "Subscrição ativa" : t.subscriptionStatus === "cancelled" ? "Cancelada" : t.subscriptionStatus === "past_due" ? "Em atraso" : "—"}</span>;
  const d = daysLeft(t.trialEndsAt);
  return d < 0 ? <StatusBadge tone="error">Experimentação terminou</StatusBadge> : <StatusBadge tone={d <= 3 ? "warning" : "neutral"}>{d === 0 ? "Acaba hoje" : `${d} ${d === 1 ? "dia" : "dias"} de experimentação`}</StatusBadge>;
}

export function TenantsPanel() {
  const [tenants, setTenants] = useState<TenantRow[] | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [confirming, setConfirming] = useState<string | null>(null);
  const [busy, setBusy] = useState<string | null>(null);
  const [openId, setOpenId] = useState<string | null>(null);
  const [creating, setCreating] = useState(false);
  const [q, setQ] = useState("");
  const [status, setStatus] = useState("");
  const [plan, setPlan] = useState("");
  const dq = useDebounced(q);

  const load = useCallback(() => {
    api<{ tenants: TenantRow[] }>(`/admin/tenants${qs({ q: dq, status, plan })}`)
      .then((d) => { setTenants(d.tenants); setError(null); })
      .catch((e: Error) => setError(e.message));
  }, [dq, status, plan]);
  useEffect(load, [load]);

  async function setTenantStatus(t: TenantRow, next: TenantStatus) {
    setBusy(t.id);
    setError(null);
    try {
      await api(`/admin/tenants/${t.id}/status`, { method: "PATCH", body: { status: next } });
      setConfirming(null);
      load();
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy(null);
    }
  }

  if (openId) return <TenantDetailView id={openId} onBack={() => { setOpenId(null); load(); }} />;
  return (
    <div className="space-y-4">
      {creating ? (
        <CreateTenantForm onCancel={() => setCreating(false)} onCreated={(id) => { setCreating(false); load(); setOpenId(id); }} />
      ) : (
        <div className="flex flex-wrap items-end gap-3">
          <SearchField value={q} onChange={setQ} placeholder="Nome, endereço ou e-mail do dono" />
          <SelectField label="Estado" value={status} onChange={setStatus} options={[["", "Todos"], ["active", "Ativos"], ["onboarding", "Em configuração"], ["suspended", "Suspensos"]]} />
          <SelectField label="Plano" value={plan} onChange={setPlan} options={[["", "Todos"], ...Object.entries(PLAN_LABEL)]} />
          <Button size="md" onClick={() => setCreating(true)}>Nova barbearia</Button>
        </div>
      )}
      {error ? <p role="alert" className="text-[14px] text-[var(--color-error)]">{error}</p> : null}
      {!tenants && !error ? <div aria-busy="true" className="space-y-3">{[0, 1, 2].map((i) => <Skeleton key={i} className="h-16 w-full" />)}</div> : null}
      {tenants && tenants.length === 0 ? <EmptyState title="Sem estabelecimentos" description={q || status || plan ? "Nenhum estabelecimento corresponde aos filtros." : "Ainda não existem estabelecimentos registados."} /> : null}
      {tenants && tenants.length > 0 ? (
        <TableCard caption="Estabelecimentos da plataforma" minWidth={860}>
          <thead className="border-b border-[var(--color-border)]">
            <tr>
              <th scope="col" className={TH}>Estabelecimento</th><th scope="col" className={TH}>Plano</th>
              <th scope="col" className={TH}>Estado</th><th scope="col" className={`${TH} text-right`}>Clientes</th><th scope="col" className={`${TH} text-right`}>Marcações</th>
              <th scope="col" className={TH}>Atividade</th><th scope="col" className={TH}><span className="sr-only">Ações</span></th>
            </tr>
          </thead>
          <tbody>
            {tenants.map((t) => (
              <tr key={t.id} className="border-b border-[var(--color-border)] align-top last:border-0">
                <td className="px-4 py-3"><button type="button" onClick={() => setOpenId(t.id)} className="text-left font-semibold underline-offset-2 hover:underline">{t.name}</button><p className="text-[12px]">{t.ownerEmail ?? "Sem dono"}</p><p className="text-[12px] text-[var(--color-text-secondary)]">{t.slug} · {t.professionals} prof. · {t.members} {t.members === 1 ? "conta" : "contas"}</p></td>
                <td className="px-4 py-3"><p className="font-semibold">{t.plan ? PLAN_LABEL[t.plan] ?? t.plan : "—"}</p><div className="mt-0.5 text-[12px]"><Trial t={t} /></div></td>
                <td className="px-4 py-3"><StatusBadge tone={TONE[t.status]}>{STATUS_LABEL[t.status]}</StatusBadge></td>
                <td className="px-4 py-3 text-right tabular-nums">{t.customers}</td>
                <td className="px-4 py-3 text-right tabular-nums">{t.bookingsTotal}<p className="text-[12px] text-[var(--color-text-secondary)]">{t.bookings30d} em 30 dias</p></td>
                <td className="whitespace-nowrap px-4 py-3 tabular-nums text-[var(--color-text-secondary)]">{t.lastBookingAt ? <>Marcação {formatDateTime(t.lastBookingAt)}</> : "Sem marcações"}<p className="text-[12px]">Criado {formatDateTime(t.createdAt)}</p></td>
                <td className="px-4 py-3 text-right">
                  {t.status === "suspended" || t.status === "onboarding" ? (
                    <Button size="md" variant="secondary" isLoading={busy === t.id} onClick={() => void setTenantStatus(t, "active")}>Ativar</Button>
                  ) : confirming === t.id ? (
                    <span className="inline-flex gap-2">
                      <Button size="md" variant="danger" isLoading={busy === t.id} onClick={() => void setTenantStatus(t, "suspended")}>Confirmar suspensão</Button>
                      <Button size="md" variant="ghost" onClick={() => setConfirming(null)}>Cancelar</Button>
                    </span>
                  ) : (
                    <Button size="md" variant="ghost" onClick={() => setConfirming(t.id)}>Suspender</Button>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </TableCard>
      ) : null}
    </div>
  );
}
