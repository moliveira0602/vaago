"use client";

import { useCallback, useEffect, useState } from "react";
import { Button, EmptyState, Skeleton, StatusBadge } from "@vaggo/ui";
import { CreateTenantForm } from "./CreateTenantForm";
import { TenantDetailView } from "./TenantDetailView";
import { api, formatDateTime, STATUS_LABEL, type TenantRow, type TenantStatus } from "../lib/api";

const TONE: Record<TenantStatus, "success" | "warning" | "error"> = {
  active: "success",
  onboarding: "warning",
  suspended: "error",
};

export function TenantsPanel() {
  const [tenants, setTenants] = useState<TenantRow[] | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [confirming, setConfirming] = useState<string | null>(null);
  const [busy, setBusy] = useState<string | null>(null);
  const [openId, setOpenId] = useState<string | null>(null);
  const [creating, setCreating] = useState(false);

  const load = useCallback(() => {
    api<{ tenants: TenantRow[] }>("/admin/tenants")
      .then((d) => setTenants(d.tenants))
      .catch((e: Error) => setError(e.message));
  }, []);
  useEffect(load, [load]);

  async function setStatus(t: TenantRow, status: TenantStatus) {
    setBusy(t.id);
    setError(null);
    try {
      await api(`/admin/tenants/${t.id}/status`, { method: "PATCH", body: { status } });
      setConfirming(null);
      load();
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy(null);
    }
  }

  if (openId) return <TenantDetailView id={openId} onBack={() => { setOpenId(null); load(); }} />;
  if (!tenants && !error) return <div aria-busy="true" className="space-y-3">{[0, 1, 2].map((i) => <Skeleton key={i} className="h-16 w-full" />)}</div>;
  return (
    <div className="space-y-4">
      {error ? <p role="alert" className="text-[14px] text-[var(--color-error)]">{error}</p> : null}
      {creating ? (
        <CreateTenantForm onCancel={() => setCreating(false)} onCreated={(id) => { setCreating(false); load(); setOpenId(id); }} />
      ) : (
        <div className="flex justify-end"><Button size="md" onClick={() => setCreating(true)}>Nova barbearia</Button></div>
      )}
      {tenants && tenants.length === 0 ? (
        <EmptyState title="Sem estabelecimentos" description="Ainda não existem estabelecimentos registados." />
      ) : null}
      {tenants && tenants.length > 0 ? (
        <div className="overflow-x-auto rounded-[20px] bg-[var(--color-surface)] shadow-[var(--shadow-sm)]">
          <table className="w-full min-w-[720px] text-left text-[14px]">
            <caption className="sr-only">Estabelecimentos da plataforma</caption>
            <thead className="border-b border-[var(--color-border)] text-[12px] uppercase tracking-wider text-[var(--color-text-secondary)]">
              <tr>
                <th scope="col" className="px-4 py-3 font-semibold">Estabelecimento</th>
                <th scope="col" className="px-4 py-3 font-semibold">Estado</th>
                <th scope="col" className="px-4 py-3 text-right font-semibold">Equipa</th>
                <th scope="col" className="px-4 py-3 text-right font-semibold">Reservas 30d</th>
                <th scope="col" className="px-4 py-3 font-semibold">Criado</th>
                <th scope="col" className="px-4 py-3"><span className="sr-only">Ações</span></th>
              </tr>
            </thead>
            <tbody>
              {tenants.map((t) => (
                <tr key={t.id} className="border-b border-[var(--color-border)] last:border-0">
                  <td className="px-4 py-3">
                    <button type="button" onClick={() => setOpenId(t.id)} className="text-left font-semibold underline-offset-2 hover:underline">{t.name}</button>
                    <p className="text-[12px] text-[var(--color-text-secondary)]">{t.slug}</p>
                  </td>
                  <td className="px-4 py-3"><StatusBadge tone={TONE[t.status]}>{STATUS_LABEL[t.status]}</StatusBadge></td>
                  <td className="px-4 py-3 text-right tabular-nums">{t.professionals} prof. · {t.members} contas</td>
                  <td className="px-4 py-3 text-right tabular-nums">{t.bookings30d}</td>
                  <td className="px-4 py-3 tabular-nums text-[var(--color-text-secondary)]">{formatDateTime(t.createdAt)}</td>
                  <td className="px-4 py-3 text-right">
                    {t.status === "suspended" || t.status === "onboarding" ? (
                      <Button size="md" variant="secondary" isLoading={busy === t.id} onClick={() => void setStatus(t, "active")}>Ativar</Button>
                    ) : confirming === t.id ? (
                      <span className="inline-flex gap-2">
                        <Button size="md" variant="danger" isLoading={busy === t.id} onClick={() => void setStatus(t, "suspended")}>Confirmar suspensão</Button>
                        <Button size="md" variant="ghost" onClick={() => setConfirming(null)}>Cancelar</Button>
                      </span>
                    ) : (
                      <Button size="md" variant="ghost" onClick={() => setConfirming(t.id)}>Suspender</Button>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : null}
    </div>
  );
}
