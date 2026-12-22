"use client";

import { useEffect, useState } from "react";
import { Star } from "lucide-react";
import { EmptyState, Skeleton } from "@vaggo/ui";
import { formatCurrency } from "@vaggo/config";

interface Item { name: string; count: number; revenueCents: number }
interface Report {
  days: number;
  showMoney: boolean;
  summary: {
    bookings: number; completed: number; cancelled: number; noShow: number; revenueCents: number; avgTicketCents: number;
    cancellationRate: number; noShowRate: number; newCustomers: number; returningCustomers: number;
  };
  byDay: Array<{ date: string; bookings: number; revenueCents: number }>;
  topServices: Item[];
  byProfessional: Item[];
  byWeekday: number[];
}
interface Reviews {
  average: number; count: number; distribution: number[];
  items: Array<{ rating: number; comment?: string; customer: string; professional: string; createdAt: string }>;
}

const WEEKDAYS = ["Dom", "Seg", "Ter", "Qua", "Qui", "Sex", "Sáb"];
const pct = (v: number) => `${Math.round(v * 100)}%`;
const dec = (n: number) => n.toFixed(1).replace(".", ",");

function Stars({ value, size = 16 }: { value: number; size?: number }) {
  return (
    <span className="inline-flex gap-0.5 text-[var(--color-primary)]" role="img" aria-label={`${dec(value)} de 5 estrelas`}>
      {[1, 2, 3, 4, 5].map((i) => (
        <Star key={i} width={size} height={size} fill={i <= Math.round(value) ? "currentColor" : "none"} strokeWidth={1.8} aria-hidden="true" />
      ))}
    </span>
  );
}

function Bars({ rows, money }: { rows: Item[]; money: boolean }) {
  const max = Math.max(1, ...rows.map((r) => r.count));
  return (
    <ul className="space-y-3">
      {rows.map((r) => (
        <li key={r.name}>
          <div className="flex items-baseline justify-between gap-3 text-[14px]">
            <span className="truncate font-medium">{r.name}</span>
            <span className="shrink-0 tabular-nums text-[13px] text-[var(--color-text-secondary)]">
              {r.count}{money && r.revenueCents > 0 ? ` · ${formatCurrency(r.revenueCents, "EUR")}` : ""}
            </span>
          </div>
          <div className="mt-1.5 h-2 overflow-hidden rounded-full bg-[var(--color-surface-secondary)]">
            <div className="h-full rounded-full bg-[var(--color-primary)]" style={{ width: `${(r.count / max) * 100}%` }} />
          </div>
        </li>
      ))}
    </ul>
  );
}

export function ReportsPanel() {
  const [days, setDays] = useState<7 | 30 | 90>(30);
  const [report, setReport] = useState<Report | null>(null);
  const [reviews, setReviews] = useState<Reviews | null>(null);
  const [error, setError] = useState(false);
  const [notInPlan, setNotInPlan] = useState(false);

  useEffect(() => {
    let alive = true;
    setReport(null);
    fetch(`/api/v1/business/reports?days=${days}`, { cache: "no-store" })
      .then((r) => {
        if (r.status === 402) {
          if (alive) setNotInPlan(true);
          return Promise.reject(new Error("plano"));
        }
        return r.ok ? r.json() : Promise.reject(new Error("falha"));
      })
      .then((d: Report) => alive && (setReport(d), setError(false), setNotInPlan(false)))
      .catch(() => alive && setError(true));
    return () => { alive = false; };
  }, [days]);

  useEffect(() => {
    let alive = true;
    fetch("/api/v1/business/reviews", { cache: "no-store" })
      .then((r) => (r.ok ? r.json() : Promise.reject(new Error("falha"))))
      .then((d: Reviews) => alive && setReviews(d))
      .catch(() => undefined);
    return () => { alive = false; };
  }, []);

  const maxDay = Math.max(1, ...(report?.byDay.map((d) => d.bookings) ?? [1]));
  const maxWd = Math.max(1, ...(report?.byWeekday ?? [1]));
  const money = report?.showMoney ?? false;
  const card = "rounded-[20px] bg-[var(--color-surface)] p-4 shadow-[var(--shadow-sm)]";

  return (
    <div className="space-y-5">
      <div role="group" aria-label="Período" className="grid grid-cols-3 gap-2 rounded-[16px] bg-[var(--color-surface-secondary)] p-1">
        {([7, 30, 90] as const).map((d) => (
          <button
            key={d}
            type="button"
            aria-pressed={days === d}
            onClick={() => setDays(d)}
            className={`min-h-[40px] rounded-[12px] text-[14px] font-semibold ${days === d ? "bg-[var(--color-primary)] text-[var(--color-on-primary)]" : "text-[var(--color-text-primary)]"}`}
          >
            {d} dias
          </button>
        ))}
      </div>

      {notInPlan ? (
        <EmptyState title="Relatórios não incluídos no seu plano" description="Passe para o plano Studio ou superior para ver os relatórios de atividade." />
      ) : error ? (
        <EmptyState title="Não foi possível carregar os relatórios" description="Tente novamente dentro de instantes." />
      ) : !report ? (
        <div className="space-y-3"><Skeleton className="h-28 w-full" /><Skeleton className="h-44 w-full" /></div>
      ) : (
        <>
          <section aria-label="Resumo do período" className="grid grid-cols-2 gap-3">
            <div className="rounded-[20px] bg-[var(--color-ink)] p-4 text-[var(--color-on-ink)] shadow-[var(--shadow-md)]">
              <p className="text-[12px] opacity-80">Marcações concluídas</p>
              <p className="mt-1 tabular-nums text-[32px] font-bold leading-none text-[var(--color-accent)]">{report.summary.completed}</p>
            </div>
            {money ? (
              <div className={card}>
                <p className="text-[12px] text-[var(--color-text-secondary)]">Faturado</p>
                <p className="mt-1 tabular-nums text-[28px] font-bold leading-none">{formatCurrency(report.summary.revenueCents, "EUR")}</p>
              </div>
            ) : (
              <div className={card}>
                <p className="text-[12px] text-[var(--color-text-secondary)]">Marcações no período</p>
                <p className="mt-1 tabular-nums text-[28px] font-bold leading-none">{report.summary.bookings}</p>
              </div>
            )}
            {money ? (
              <div className={card}>
                <p className="text-[12px] text-[var(--color-text-secondary)]">Ticket médio</p>
                <p className="mt-1 tabular-nums text-[22px] font-bold leading-none">{formatCurrency(report.summary.avgTicketCents, "EUR")}</p>
              </div>
            ) : null}
            <div className={card}>
              <p className="text-[12px] text-[var(--color-text-secondary)]">Cancelamentos · faltas</p>
              <p className="mt-1 tabular-nums text-[22px] font-bold leading-none">{pct(report.summary.cancellationRate)} · {pct(report.summary.noShowRate)}</p>
            </div>
            <div className={card}>
              <p className="text-[12px] text-[var(--color-text-secondary)]">Clientes novos</p>
              <p className="mt-1 tabular-nums text-[22px] font-bold leading-none">{report.summary.newCustomers}</p>
            </div>
            <div className={card}>
              <p className="text-[12px] text-[var(--color-text-secondary)]">Clientes que voltaram</p>
              <p className="mt-1 tabular-nums text-[22px] font-bold leading-none">{report.summary.returningCustomers}</p>
            </div>
          </section>

          <section aria-label="Marcações por dia" className={card}>
            <p className="text-[15px] font-semibold">Marcações por dia</p>
            <div className="mt-4 flex h-28 items-end gap-[3px]" role="img" aria-label={`Marcações por dia nos últimos ${days} dias`}>
              {report.byDay.map((d) => (
                <span
                  key={d.date}
                  title={`${d.date}: ${d.bookings}`}
                  className="min-w-[2px] flex-1 rounded-t-[3px] bg-[var(--color-primary)]"
                  style={{ height: `${Math.max(d.bookings > 0 ? 6 : 2, (d.bookings / maxDay) * 100)}%`, opacity: d.bookings > 0 ? 1 : 0.25 }}
                />
              ))}
            </div>
          </section>

          {report.topServices.length > 0 ? (
            <section aria-label="Serviços mais pedidos" className={card}>
              <p className="mb-3 text-[15px] font-semibold">Serviços mais pedidos</p>
              <Bars rows={report.topServices} money={money} />
            </section>
          ) : null}

          {report.byProfessional.length > 0 ? (
            <section aria-label="Por profissional" className={card}>
              <p className="mb-3 text-[15px] font-semibold">Por profissional</p>
              <Bars rows={report.byProfessional} money={money} />
            </section>
          ) : null}

          <section aria-label="Dias mais cheios" className={card}>
            <p className="text-[15px] font-semibold">Dias mais cheios</p>
            <div className="mt-4 grid grid-cols-7 gap-2">
              {report.byWeekday.map((n, i) => (
                <div key={i} className="flex flex-col items-center gap-1.5">
                  <div className="flex h-16 w-full items-end rounded-[8px] bg-[var(--color-surface-secondary)]">
                    <div className="w-full rounded-[8px] bg-[var(--color-primary)]" style={{ height: `${(n / maxWd) * 100}%` }} />
                  </div>
                  <span className="text-[11px] text-[var(--color-text-secondary)]">{WEEKDAYS[i]}</span>
                  <span className="tabular-nums text-[12px] font-semibold">{n}</span>
                </div>
              ))}
            </div>
          </section>
        </>
      )}

      <section aria-label="Avaliações" className={`${card} space-y-4`}>
        <p className="text-[15px] font-semibold">Avaliações dos clientes</p>
        {!reviews || reviews.count === 0 ? (
          <p className="text-[14px] text-[var(--color-text-secondary)]">Ainda sem avaliações. Os clientes avaliam depois de a marcação estar concluída.</p>
        ) : (
          <>
            <div className="flex items-center gap-4">
              <p className="tabular-nums text-[44px] font-bold leading-none tracking-[-0.03em]">{dec(reviews.average)}</p>
              <div>
                <Stars value={reviews.average} size={18} />
                <p className="mt-1 text-[13px] text-[var(--color-text-secondary)]">{reviews.count} {reviews.count === 1 ? "avaliação" : "avaliações"}</p>
              </div>
            </div>
            <ul className="space-y-1.5" aria-label="Distribuição das notas">
              {[5, 4, 3, 2, 1].map((s) => (
                <li key={s} className="flex items-center gap-3 text-[13px]">
                  <span className="w-3 tabular-nums">{s}</span>
                  <span className="h-2 flex-1 overflow-hidden rounded-full bg-[var(--color-surface-secondary)]">
                    <span className="block h-full rounded-full bg-[var(--color-primary)]" style={{ width: `${((reviews.distribution[s - 1] ?? 0) / reviews.count) * 100}%` }} />
                  </span>
                  <span className="w-6 text-right tabular-nums text-[var(--color-text-secondary)]">{reviews.distribution[s - 1] ?? 0}</span>
                </li>
              ))}
            </ul>
            <ul className="space-y-3 border-t border-[var(--color-border)] pt-4">
              {reviews.items.map((it, i) => (
                <li key={i}>
                  <div className="flex items-center justify-between gap-3">
                    <Stars value={it.rating} size={14} />
                    <span className="text-[12px] text-[var(--color-text-secondary)]">{new Date(it.createdAt).toLocaleDateString("pt-PT")}</span>
                  </div>
                  {it.comment ? <p className="mt-1.5 text-[14px] leading-snug">{it.comment}</p> : null}
                  <p className="mt-1 text-[12px] text-[var(--color-text-secondary)]">{it.customer} · com {it.professional}</p>
                </li>
              ))}
            </ul>
          </>
        )}
      </section>
    </div>
  );
}
