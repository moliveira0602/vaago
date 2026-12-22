"use client";

import { useCallback, useEffect, useState } from "react";
import { ArrowLeft } from "lucide-react";
import { Button, LogoUploader, Skeleton, StatusBadge } from "@vaggo/ui";
import { SubscriptionSection } from "./SubscriptionSection";
import { api, BOOKING_STATUS_LABEL, formatDateTime, formatEuro, STATUS_LABEL, type TenantDetail } from "../lib/api";

type Section = "services" | "team" | "bookings" | "customers";
const SECTIONS: { id: Section; label: string }[] = [
  { id: "services", label: "Serviços e preços" },
  { id: "team", label: "Equipa" },
  { id: "bookings", label: "Marcações" },
  { id: "customers", label: "Clientes" },
];

export function TenantDetailView({ id, onBack }: { id: string; onBack: () => void }) {
  const [d, setD] = useState<TenantDetail | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [section, setSection] = useState<Section>("services");
  const [logoBusy, setLogoBusy] = useState(false);
  const [logoError, setLogoError] = useState<string | null>(null);

  const load = useCallback(() => {
    api<TenantDetail>(`/admin/tenants/${id}`).then(setD).catch((e: Error) => setError(e.message));
  }, [id]);
  useEffect(load, [load]);

  async function changeLogo(action: () => Promise<unknown>) {
    setLogoBusy(true);
    setLogoError(null);
    try {
      await action();
      load();
    } catch (e) {
      setLogoError((e as Error).message);
    } finally {
      setLogoBusy(false);
    }
  }

  if (error) return <p role="alert" className="text-[14px] text-[var(--color-error)]">{error}</p>;
  if (!d) return <div aria-busy="true" className="space-y-3"><Skeleton className="h-24 w-full" /><Skeleton className="h-48 w-full" /></div>;

  const th = "px-4 py-3 text-[12px] font-semibold uppercase tracking-wider text-[var(--color-text-secondary)]";
  return (
    <div className="space-y-5">
      <button type="button" onClick={onBack} className="inline-flex min-h-[44px] items-center gap-2 text-[14px] font-semibold text-[var(--color-text-secondary)] hover:text-[var(--color-text-primary)]">
        <ArrowLeft className="h-4 w-4" aria-hidden="true" />Todos os estabelecimentos
      </button>

      <section className="space-y-4 rounded-[20px] bg-[var(--color-surface)] p-5 shadow-[var(--shadow-sm)]">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div>
            <h2 className="text-[22px] font-bold tracking-[-0.02em]">{d.name}</h2>
            <p className="text-[13px] text-[var(--color-text-secondary)]">
              {d.slug}{d.address ? ` · ${d.address}` : ""}{d.city ? `, ${d.city}` : ""}{d.phone ? ` · ${d.phone}` : ""}
            </p>
          </div>
          <StatusBadge tone={d.status === "active" ? "success" : d.status === "suspended" ? "error" : "warning"}>{STATUS_LABEL[d.status]}</StatusBadge>
        </div>
        <LogoUploader
          name={d.name}
          logoUrl={d.logoUrl || null}
          busy={logoBusy}
          error={logoError}
          onError={setLogoError}
          onUpload={(dataUrl) => changeLogo(() => api(`/admin/tenants/${id}/logo`, { method: "PUT", body: { dataUrl } }))}
          onRemove={() => changeLogo(() => api(`/admin/tenants/${id}/logo`, { method: "DELETE" }))}
        />
        <dl className="grid gap-3 text-[13px] sm:grid-cols-3">
          <div><dt className="text-[var(--color-text-secondary)]">Donos</dt><dd className="font-semibold">{d.owners.join(", ") || "—"}</dd></div>
          <div><dt className="text-[var(--color-text-secondary)]">Domínios</dt><dd className="font-semibold">{d.domains.join(", ") || "Sem domínio"}</dd></div>
          <div><dt className="text-[var(--color-text-secondary)]">Criado</dt><dd className="font-semibold">{formatDateTime(d.createdAt)}</dd></div>
        </dl>
        <div className="grid grid-cols-3 gap-3">
          {[["Marcações 30d", String(d.totals.bookings30d)], ["Clientes", String(d.totals.customers)], ["Faturado 30d", formatEuro(d.totals.revenue30dCents)]].map(([label, value]) => (
            <div key={label} className="rounded-[16px] bg-[var(--color-background)] p-3">
              <p className="text-[12px] text-[var(--color-text-secondary)]">{label}</p>
              <p className="text-[20px] font-bold tabular-nums">{value}</p>
            </div>
          ))}
        </div>
      </section>

      <SubscriptionSection tenantId={id} />

      <div role="tablist" aria-label="Dados da barbearia" className="flex flex-wrap gap-2">
        {SECTIONS.map((s) => (
          <Button key={s.id} role="tab" aria-selected={section === s.id} size="md" variant={section === s.id ? "primary" : "secondary"} onClick={() => setSection(s.id)}>{s.label}</Button>
        ))}
      </div>

      <div className="overflow-x-auto rounded-[20px] bg-[var(--color-surface)] shadow-[var(--shadow-sm)]">
        {section === "services" ? (
          d.services.length === 0 ? <p className="p-5 text-[14px] text-[var(--color-text-secondary)]">Esta barbearia ainda não criou serviços.</p> : (
            <table className="w-full min-w-[480px] text-left text-[14px]"><thead className="border-b border-[var(--color-border)]"><tr><th className={th}>Serviço</th><th className={th}>Duração</th><th className={`${th} text-right`}>Preço</th><th className={th}>Estado</th></tr></thead>
              <tbody>{d.services.map((s) => (
                <tr key={s.id} className="border-b border-[var(--color-border)] last:border-0"><td className="px-4 py-3 font-semibold">{s.name}</td><td className="px-4 py-3 tabular-nums">{s.durationMinutes} min</td><td className="px-4 py-3 text-right tabular-nums">{formatEuro(s.priceCents)}</td><td className="px-4 py-3">{s.isActive ? "Ativo" : "Inativo"}</td></tr>
              ))}</tbody></table>
          )
        ) : null}
        {section === "team" ? (
          d.professionals.length === 0 ? <p className="p-5 text-[14px] text-[var(--color-text-secondary)]">Sem profissionais.</p> : (
            <table className="w-full min-w-[480px] text-left text-[14px]"><thead className="border-b border-[var(--color-border)]"><tr><th className={th}>Profissional</th><th className={th}>Especialidade</th><th className={th}>Acesso</th><th className={th}>Estado</th></tr></thead>
              <tbody>{d.professionals.map((p) => (
                <tr key={p.id} className="border-b border-[var(--color-border)] last:border-0"><td className="px-4 py-3 font-semibold">{p.name}</td><td className="px-4 py-3">{p.specialty ?? "—"}</td><td className="px-4 py-3">{p.email ?? "Sem acesso"}</td><td className="px-4 py-3">{p.isActive ? "Ativo" : "Inativo"}</td></tr>
              ))}</tbody></table>
          )
        ) : null}
        {section === "bookings" ? (
          d.recentBookings.length === 0 ? <p className="p-5 text-[14px] text-[var(--color-text-secondary)]">Sem marcações.</p> : (
            <table className="w-full min-w-[640px] text-left text-[14px]"><thead className="border-b border-[var(--color-border)]"><tr><th className={th}>Data</th><th className={th}>Cliente</th><th className={th}>Profissional</th><th className={th}>Estado</th><th className={`${th} text-right`}>Valor</th></tr></thead>
              <tbody>{d.recentBookings.map((b) => (
                <tr key={b.referenceCode} className="border-b border-[var(--color-border)] last:border-0"><td className="px-4 py-3 tabular-nums">{formatDateTime(b.startsAt)}</td><td className="px-4 py-3 font-semibold">{b.customerName}</td><td className="px-4 py-3">{b.professionalName}</td><td className="px-4 py-3">{BOOKING_STATUS_LABEL[b.status] ?? b.status}</td><td className="px-4 py-3 text-right tabular-nums">{formatEuro(b.totalPriceCents)}</td></tr>
              ))}</tbody></table>
          )
        ) : null}
        {section === "customers" ? (
          d.customers.length === 0 ? <p className="p-5 text-[14px] text-[var(--color-text-secondary)]">Sem clientes.</p> : (
            <table className="w-full min-w-[480px] text-left text-[14px]"><thead className="border-b border-[var(--color-border)]"><tr><th className={th}>Cliente</th><th className={th}>Telefone</th><th className={`${th} text-right`}>Visitas</th><th className={`${th} text-right`}>Gasto</th></tr></thead>
              <tbody>{d.customers.map((c) => (
                <tr key={c.phone} className="border-b border-[var(--color-border)] last:border-0"><td className="px-4 py-3 font-semibold">{c.name}</td><td className="px-4 py-3 tabular-nums">{c.phone}</td><td className="px-4 py-3 text-right tabular-nums">{c.bookings}</td><td className="px-4 py-3 text-right tabular-nums">{formatEuro(c.spentCents)}</td></tr>
              ))}</tbody></table>
          )
        ) : null}
      </div>
    </div>
  );
}
