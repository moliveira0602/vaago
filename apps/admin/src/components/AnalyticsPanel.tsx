"use client";

import { useCallback, useEffect, useState } from "react";
import { Skeleton } from "@vaggo/ui";
import { api } from "../lib/api";

interface Summary {
  days: number;
  pageViews: number;
  funnel: Array<{ step: number; label: string; flows: number }>;
  completed: number;
  startedFromPage: number;
  completedFromPage: number;
  medianDurationS: number | null;
  install: Array<{ app: string; shown: number; accepted: number; dismissed: number; installed: number; pushEnabled: number }>;
  bookingsCreated: number;
  bookingsCancelled: number;
  onboarding: { signups: number; published: number; shared: number; firstBooking: number };
  subscriptions: Record<string, number>;
}

const PERIODS = [7, 30, 90] as const;
const APP_LABEL: Record<string, string> = { customer: "Clientes (marcação)", business: "Barbearias (gestão)" };
const SUB_LABEL: Record<string, string> = { trialing: "Em período experimental", active: "Ativas", past_due: "Pagamento em atraso", cancelled: "Canceladas", interno: "Plano interno" };

const pct = (part: number, whole: number) => (whole > 0 ? `${Math.round((part / whole) * 100)} %` : "—");
function duration(s: number | null) {
  if (s === null) return "—";
  if (s < 60) return `${s} s`;
  return `${Math.floor(s / 60)} min ${String(s % 60).padStart(2, "0")} s`;
}

function Kpi({ label, value, hint }: { label: string; value: string | number; hint?: string }) {
  return (
    <div className="rounded-[20px] bg-[var(--color-surface)] p-5 shadow-[var(--shadow-sm)]">
      <p className="text-[13px] font-medium text-[var(--color-text-secondary)]">{label}</p>
      <p className="mt-2 text-[28px] font-bold tabular-nums">{value}</p>
      {hint ? <p className="mt-1 text-[12px] text-[var(--color-text-secondary)]">{hint}</p> : null}
    </div>
  );
}

function Section({ id, title, note, children }: { id: string; title: string; note?: string; children: React.ReactNode }) {
  return (
    <section aria-labelledby={id} className="space-y-3">
      <div>
        <h2 id={id} className="text-[15px] font-semibold">{title}</h2>
        {note ? <p className="mt-0.5 text-[12px] text-[var(--color-text-secondary)]">{note}</p> : null}
      </div>
      {children}
    </section>
  );
}

/** Métricas de produto: funil de marcação, instalação, notificações, onboarding e subscrições. */
export function AnalyticsPanel() {
  const [days, setDays] = useState<(typeof PERIODS)[number]>(30);
  const [data, setData] = useState<Summary | null>(null);
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(() => {
    setData(null);
    setError(null);
    api<Summary>(`/admin/analytics?days=${days}`).then(setData).catch((e: Error) => setError(e.message));
  }, [days]);
  useEffect(load, [load]);

  const started = data?.funnel[0]?.flows ?? 0;
  const empty = data !== null && data.pageViews === 0 && started === 0 && data.install.length === 0 && data.bookingsCreated === 0;

  return (
    <div className="space-y-8">
      <div className="flex flex-wrap items-end justify-between gap-3">
        <p className="max-w-xl text-[13px] text-[var(--color-text-secondary)]">
          Medição própria, sem cookies nem dados pessoais. Quem ativa «Do Not Track» não é contado. Os eventos são apagados ao fim de 90 dias.
        </p>
        <div role="group" aria-label="Período" className="inline-flex rounded-[14px] bg-[var(--color-surface)] p-1 shadow-[var(--shadow-sm)]">
          {PERIODS.map((p) => (
            <button
              key={p}
              type="button"
              aria-pressed={days === p}
              onClick={() => setDays(p)}
              className={`min-h-[40px] rounded-[10px] px-4 text-[14px] font-semibold ${days === p ? "bg-[var(--color-primary)] text-[var(--color-on-primary)]" : "text-[var(--color-text-secondary)]"}`}
            >
              {p} dias
            </button>
          ))}
        </div>
      </div>

      {error ? <p role="alert" className="text-[14px] text-[var(--color-error)]">{error}</p> : null}
      {!data && !error ? (
        <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4" aria-busy="true">
          {[0, 1, 2, 3].map((i) => <Skeleton key={i} className="h-28 w-full" />)}
        </div>
      ) : null}

      {data ? (
        <>
          <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
            <Kpi label="Visitas às páginas públicas" value={data.pageViews} hint="Cada abertura de /b/… por um navegador. Pode subestimar: a página fica em cache durante 5 minutos." />
            <Kpi label="Marcações iniciadas" value={started} />
            <Kpi label="Marcações concluídas" value={data.completed} hint={`Conversão: ${pct(data.completed, started)}`} />
            <Kpi label="Tempo mediano até concluir" value={duration(data.medianDurationS)} hint="Desde a escolha do serviço." />
          </div>
          {empty ? <p className="text-[14px] text-[var(--color-text-secondary)]">Ainda não há dados neste período.</p> : null}

          <Section id="an-funnel" title="Funil de marcação" note="Fluxos distintos que chegaram a cada etapa. A etapa «Profissional» só existe em barbearias com mais de um profissional, por isso tem menos fluxos.">
            <ol className="space-y-2">
              {data.funnel.map((s, i) => {
                const prev = i === 0 ? s.flows : (data.funnel[i - 1]?.flows ?? s.flows);
                const width = started > 0 ? Math.max(2, Math.round((s.flows / started) * 100)) : 0;
                return (
                  <li key={s.step} className="rounded-[14px] bg-[var(--color-surface)] p-3 shadow-[var(--shadow-sm)]">
                    <div className="flex items-baseline justify-between gap-3 text-[14px]">
                      <span className="font-semibold">{s.label}</span>
                      <span className="tabular-nums">
                        {s.flows} <span className="text-[12px] text-[var(--color-text-secondary)]">· {pct(s.flows, started)} do início{i > 0 && prev > s.flows ? ` · perde ${prev - s.flows}` : ""}</span>
                      </span>
                    </div>
                    <div className="mt-2 h-2 rounded-full bg-[var(--color-border,#e3e6df)]" aria-hidden="true">
                      <div className="h-2 rounded-full bg-[var(--color-ink,#142C24)]" style={{ width: `${width}%` }} />
                    </div>
                  </li>
                );
              })}
            </ol>
            <p className="text-[13px] text-[var(--color-text-secondary)]">
              Vindas da página pública: {data.startedFromPage} iniciadas, {data.completedFromPage} concluídas ({pct(data.completedFromPage, data.startedFromPage)}).
            </p>
          </Section>

          <Section id="an-real" title="Marcações reais" note="Contadas na base de dados: não dependem do navegador nem da medição.">
            <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
              <Kpi label="Criadas" value={data.bookingsCreated} />
              <Kpi label="Canceladas" value={data.bookingsCancelled} hint={`Taxa: ${pct(data.bookingsCancelled, data.bookingsCreated)}`} />
            </div>
          </Section>

          <Section id="an-install" title="Instalação e notificações" note="«Aceites» conta os toques em «Adicionar ao ecrã principal». «Instaladas» só conta quando o navegador o confirma (Android e Chromium); no iPhone a instalação não é mensurável.">
            {data.install.length === 0 ? (
              <p className="text-[14px] text-[var(--color-text-secondary)]">Sem eventos neste período.</p>
            ) : (
              <div className="overflow-x-auto rounded-[20px] bg-[var(--color-surface)] shadow-[var(--shadow-sm)]">
                <table className="w-full min-w-[520px] text-left text-[14px]">
                  <thead className="text-[12px] text-[var(--color-text-secondary)]">
                    <tr>
                      <th scope="col" className="p-3 font-medium">App</th>
                      <th scope="col" className="p-3 text-right font-medium">Convites</th>
                      <th scope="col" className="p-3 text-right font-medium">Aceites</th>
                      <th scope="col" className="p-3 text-right font-medium">«Agora não»</th>
                      <th scope="col" className="p-3 text-right font-medium">Instaladas</th>
                      <th scope="col" className="p-3 text-right font-medium">Push ativado</th>
                    </tr>
                  </thead>
                  <tbody>
                    {data.install.map((r) => (
                      <tr key={r.app} className="border-t border-[var(--color-border,#e3e6df)] tabular-nums">
                        <th scope="row" className="p-3 font-semibold">{APP_LABEL[r.app] ?? r.app}</th>
                        <td className="p-3 text-right">{r.shown}</td>
                        <td className="p-3 text-right">{r.accepted}</td>
                        <td className="p-3 text-right">{r.dismissed}</td>
                        <td className="p-3 text-right">{r.installed}</td>
                        <td className="p-3 text-right">{r.pushEnabled}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </Section>

          <Section id="an-onboarding" title="Registo e onboarding" note="Barbearias que se registaram sozinhas no período, e até onde chegaram.">
            {data.onboarding.signups === 0 ? (
              <p className="text-[14px] text-[var(--color-text-secondary)]">Nenhum registo autónomo neste período. Se o registo online estiver desligado, é o esperado.</p>
            ) : (
              <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
                <Kpi label="Registos" value={data.onboarding.signups} />
                <Kpi label="Publicaram a página" value={data.onboarding.published} hint={pct(data.onboarding.published, data.onboarding.signups)} />
                <Kpi label="Partilharam o link" value={data.onboarding.shared} hint={pct(data.onboarding.shared, data.onboarding.signups)} />
                <Kpi label="Receberam uma marcação" value={data.onboarding.firstBooking} hint={pct(data.onboarding.firstBooking, data.onboarding.signups)} />
              </div>
            )}
          </Section>

          <Section id="an-subs" title="Subscrições (estado atual)" note="Retrato de hoje, não do período. Renovações, cancelamentos e a conversão do período experimental em pagamento só serão mensuráveis quando houver cobrança automática.">
            <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-5">
              {Object.entries(SUB_LABEL).map(([k, label]) => <Kpi key={k} label={label} value={data.subscriptions[k] ?? 0} />)}
            </div>
          </Section>
        </>
      ) : null}
    </div>
  );
}
