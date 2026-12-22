"use client";

import { useEffect, useState } from "react";
import { AlertTriangle, CheckCircle2 } from "lucide-react";
import { Skeleton, CountUp, StatusBadge } from "@vaggo/ui";
import { api, formatDateTime, formatEuro, PLAN_LABEL, STATUS_LABEL, type Overview, type TenantStatus } from "../lib/api";

const QUEUE_LABEL: Record<string, string> = {
  available: "Disponíveis", scheduled: "Agendados", running: "Em execução", retryable: "A repetir",
  completed: "Concluídos", discarded: "Descartados", cancelled: "Cancelados", pending: "Pendentes",
};
const TONE: Record<TenantStatus, "success" | "warning" | "error"> = { active: "success", onboarding: "warning", suspended: "error" };

function Kpi({ label, value, hint, format }: { label: string; value: number; hint?: string | undefined; format?: (n: number) => string }) {
  return (
    <div className="rounded-[20px] bg-[var(--color-surface)] p-5 shadow-[var(--shadow-sm)]">
      <p className="text-[13px] font-medium text-[var(--color-text-secondary)]">{label}</p>
      <p className="mt-2 text-[28px] font-bold tabular-nums leading-none">{format ? format(value) : <CountUp value={value} />}</p>
      {hint ? <p className="mt-2 text-[12px] text-[var(--color-text-secondary)]">{hint}</p> : null}
    </div>
  );
}

function Section({ id, title, hint, children }: { id: string; title: string; hint?: string; children: React.ReactNode }) {
  return (
    <section aria-labelledby={id}>
      <div className="mb-3 flex flex-wrap items-baseline justify-between gap-2">
        <h2 id={id} className="text-[15px] font-semibold">{title}</h2>
        {hint ? <p className="text-[12px] text-[var(--color-text-secondary)]">{hint}</p> : null}
      </div>
      {children}
    </section>
  );
}

export function OverviewPanel() {
  const [data, setData] = useState<Overview | null>(null);
  const [error, setError] = useState<string | null>(null);
  useEffect(() => { api<Overview>("/admin/overview").then(setData).catch((e: Error) => setError(e.message)); }, []);

  if (error) return <p role="alert" className="text-[14px] text-[var(--color-error)]">{error}</p>;
  if (!data) return <div className="grid grid-cols-2 gap-3 sm:gap-4 lg:grid-cols-4" aria-busy="true">{[0, 1, 2, 3].map((i) => <Skeleton key={i} className="h-28 w-full" />)}</div>;

  const s = data.stats;
  const failedJobs = (data.queue.retryable ?? 0) + (data.queue.discarded ?? 0);
  const attention: { text: string }[] = [];
  if (s?.trialEndingSoon) attention.push({ text: `${s.trialEndingSoon} ${s.trialEndingSoon === 1 ? "período experimental acaba" : "períodos experimentais acabam"} nos próximos 3 dias: combina o plano com ${s.trialEndingSoon === 1 ? "essa barbearia" : "essas barbearias"}.` });
  if (s?.trialExpired) attention.push({ text: `${s.trialExpired} ${s.trialExpired === 1 ? "período experimental já terminou" : "períodos experimentais já terminaram"} sem plano atribuído.` });
  if (s?.inactiveTenants) attention.push({ text: `${s.inactiveTenants} ${s.inactiveTenants === 1 ? "barbearia ativa sem" : "barbearias ativas sem"} marcações novas há 14 dias.` });
  if (failedJobs) attention.push({ text: `${failedJobs} ${failedJobs === 1 ? "trabalho da fila falhou" : "trabalhos da fila falharam"}: vê o separador Entregas e erros.` });
  if (data.tenants.suspended) attention.push({ text: `${data.tenants.suspended} ${data.tenants.suspended === 1 ? "barbearia suspensa" : "barbearias suspensas"}.` });
  const queueEntries = Object.entries(data.queue);
  const plans = s ? Object.entries(s.byPlan).sort((a, b) => b[1] - a[1]) : [];
  const planTotal = plans.reduce((n, [, v]) => n + v, 0);

  return (
    <div className="space-y-8">
      <section aria-label="Estado da plataforma" className={`flex items-start gap-3 rounded-[20px] p-5 shadow-[var(--shadow-sm)] ${attention.length ? "bg-[var(--color-warning-bg,var(--color-surface))]" : "bg-[var(--color-surface)]"}`}>
        {attention.length ? <AlertTriangle className="mt-0.5 h-5 w-5 shrink-0 text-[var(--color-warning,currentColor)]" aria-hidden="true" /> : <CheckCircle2 className="mt-0.5 h-5 w-5 shrink-0 text-[var(--color-success,currentColor)]" aria-hidden="true" />}
        <div>
          <h2 className="text-[15px] font-semibold">{attention.length ? "Precisa de atenção" : "Tudo em ordem"}</h2>
          {attention.length ? (
            <ul className="mt-1 list-disc space-y-1 pl-5 text-[14px]">{attention.map((a) => <li key={a.text}>{a.text}</li>)}</ul>
          ) : (
            <p className="mt-1 text-[14px] text-[var(--color-text-secondary)]">Sem períodos experimentais a acabar, sem trabalhos falhados e sem barbearias paradas.</p>
          )}
        </div>
      </section>

      {s ? (
        <Section id="ov-growth" title="Crescimento" hint="Receita estimada a partir dos planos atribuídos; a cobrança é manual.">
          <div className="grid grid-cols-2 gap-3 sm:gap-4 lg:grid-cols-4">
            <Kpi label="Barbearias novas (7 dias)" value={s.signups7d} hint={`${s.signups30d} nos últimos 30 dias`} />
            <Kpi label="Em período experimental" value={s.trialing} hint={s.trialEndingSoon ? `${s.trialEndingSoon} a acabar em 3 dias` : "Nenhum a acabar em 3 dias"} />
            <Kpi label="Receita mensal estimada" value={s.mrrCents} format={formatEuro} hint={`${s.payingTenants} ${s.payingTenants === 1 ? "subscrição ativa" : "subscrições ativas"}`} />
            <Kpi label="Barbearias" value={Object.values(data.tenants).reduce((n, v) => n + v, 0)} hint={`${data.tenants.active ?? 0} ativas · ${data.tenants.onboarding ?? 0} em configuração`} />
          </div>
        </Section>
      ) : null}

      <Section id="ov-platform" title="Atividade">
        <div className="grid grid-cols-2 gap-3 sm:gap-4 lg:grid-cols-4">
          <Kpi label="Marcações hoje" value={data.bookingsToday} />
          <Kpi label="Marcações (30 dias)" value={data.bookings30d} hint={s ? `${s.bookingsTotal} no total` : undefined} />
          <Kpi label="Clientes inscritos" value={s?.customers ?? 0} />
          <Kpi label="Utilizadores ativos" value={data.activeUsers} hint={`${data.activePushSubscriptions} com push ativo`} />
        </div>
      </Section>

      {s ? (
        <div className="grid gap-8 lg:grid-cols-2">
          <Section id="ov-plans" title="Barbearias por plano">
            {planTotal === 0 ? <p className="text-[13px] text-[var(--color-text-secondary)]">Sem subscrições.</p> : (
              <ul className="space-y-3 rounded-[20px] bg-[var(--color-surface)] p-5 shadow-[var(--shadow-sm)]">
                {plans.map(([key, n]) => (
                  <li key={key}>
                    <div className="flex justify-between text-[13px]"><span className="font-semibold">{PLAN_LABEL[key] ?? key}</span><span className="tabular-nums text-[var(--color-text-secondary)]">{n}</span></div>
                    <div className="mt-1 h-2 overflow-hidden rounded-full bg-[var(--color-surface-secondary)]" role="presentation"><div className="h-full rounded-full bg-[var(--color-primary)]" style={{ width: `${Math.max(4, Math.round((n / planTotal) * 100))}%` }} /></div>
                  </li>
                ))}
              </ul>
            )}
          </Section>
          <Section id="ov-recent" title="Últimas barbearias">
            {s.recentSignups.length === 0 ? <p className="text-[13px] text-[var(--color-text-secondary)]">Sem registos.</p> : (
              <ul className="divide-y divide-[var(--color-border)] rounded-[20px] bg-[var(--color-surface)] shadow-[var(--shadow-sm)]">
                {s.recentSignups.map((r) => (
                  <li key={r.slug} className="flex items-center justify-between gap-3 px-5 py-3">
                    <div className="min-w-0"><p className="truncate text-[14px] font-semibold">{r.name}</p><p className="truncate text-[12px] text-[var(--color-text-secondary)]">{r.ownerEmail ?? r.slug} · {formatDateTime(r.createdAt)}</p></div>
                    <span className="flex shrink-0 items-center gap-2">{r.plan ? <span className="text-[12px] text-[var(--color-text-secondary)]">{PLAN_LABEL[r.plan] ?? r.plan}</span> : null}<StatusBadge tone={TONE[r.status]}>{STATUS_LABEL[r.status]}</StatusBadge></span>
                  </li>
                ))}
              </ul>
            )}
          </Section>
        </div>
      ) : null}

      <Section id="ov-queue" title="Fila de notificações" hint="Confirmações, lembretes e avisos">
        {queueEntries.length === 0 ? <p className="text-[13px] text-[var(--color-text-secondary)]">Sem trabalhos registados.</p> : (
          <div className="grid grid-cols-2 gap-3 sm:gap-4 lg:grid-cols-4">{queueEntries.map(([state, n]) => <Kpi key={state} label={QUEUE_LABEL[state] ?? state} value={n} />)}</div>
        )}
      </Section>
    </div>
  );
}
