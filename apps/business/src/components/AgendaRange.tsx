"use client";

import { ChevronLeft, ChevronRight } from "lucide-react";
import { EmptyState } from "@vaggo/ui";
import { STATUS_LABELS, formatTime, type AgendaBooking } from "./domain";
import { daysBetween, groupByDay, rangeFor, shiftDate, type AgendaView } from "./agendaDates";

interface Props {
  view: Exclude<AgendaView, "day">;
  date: string;
  today: string;
  timezone: string;
  bookings: AgendaBooking[];
  loading: boolean;
  onDateChange: (iso: string) => void;
  onOpenDay: (iso: string) => void;
  onOpen: (booking: AgendaBooking) => void;
}

const DOT: Record<string, string> = {
  pending: "var(--color-warning)",
  confirmed: "var(--color-primary)",
  checked_in: "var(--color-primary)",
  in_progress: "var(--color-warning)",
  completed: "var(--color-success)",
  cancelled: "var(--color-border)",
  no_show: "var(--color-error)",
};

const WEEKDAYS = ["seg", "ter", "qua", "qui", "sex", "sáb", "dom"];

function fmt(iso: string, options: Intl.DateTimeFormatOptions): string {
  return new Intl.DateTimeFormat("pt-PT", { ...options, timeZone: "UTC" }).format(new Date(`${iso}T00:00:00Z`));
}

function cap(text: string): string {
  return text.charAt(0).toUpperCase() + text.slice(1);
}

const isActive = (b: AgendaBooking) => b.status !== "cancelled" && b.status !== "no_show";

export function AgendaRange({ view, date, today, timezone, bookings, loading, onDateChange, onOpenDay, onOpen }: Props) {
  const { from, to } = rangeFor(view, date);
  const days = daysBetween(from, to);
  const byDay = groupByDay(bookings, timezone);
  const month = date.slice(0, 7);
  const title = view === "week" ? `${fmt(from, { day: "numeric", month: "short" }).replace(".", "")} – ${fmt(to, { day: "numeric", month: "short" }).replace(".", "")}` : cap(fmt(date, { month: "long", year: "numeric" }));
  // No mês, só conta o próprio mês: os dias esbatidos da grelha pertencem aos meses vizinhos.
  const activeTotal = days
    .filter((d) => view === "week" || d.slice(0, 7) === month)
    .reduce((n, d) => n + (byDay.get(d) ?? []).filter(isActive).length, 0);

  return (
    <div className="space-y-4">
      <div className="flex items-center justify-between gap-2">
        <button type="button" onClick={() => onDateChange(shiftDate(view, date, -1))} aria-label={view === "week" ? "Semana anterior" : "Mês anterior"} className="flex h-11 w-11 items-center justify-center rounded-full bg-[var(--color-surface)] shadow-[var(--shadow-sm)]">
          <ChevronLeft className="h-5 w-5" aria-hidden="true" />
        </button>
        <div className="text-center">
          <h2 className="text-[17px] font-bold tracking-[-0.02em]">{title}</h2>
          <p className="mt-0.5 text-[12px] text-[var(--color-text-secondary)]" aria-live="polite">
            {loading ? "A carregar…" : activeTotal === 0 ? "Sem marcações ativas" : `${activeTotal} ${activeTotal === 1 ? "marcação" : "marcações"}`}
          </p>
        </div>
        <button type="button" onClick={() => onDateChange(shiftDate(view, date, 1))} aria-label={view === "week" ? "Semana seguinte" : "Mês seguinte"} className="flex h-11 w-11 items-center justify-center rounded-full bg-[var(--color-surface)] shadow-[var(--shadow-sm)]">
          <ChevronRight className="h-5 w-5" aria-hidden="true" />
        </button>
      </div>

      {view === "month" ? (
        <div>
          <div className="grid grid-cols-7 gap-1 text-center text-[11px] font-medium text-[var(--color-text-secondary)]" aria-hidden="true">
            {WEEKDAYS.map((w) => <span key={w}>{w}</span>)}
          </div>
          <div className="mt-1 grid grid-cols-7 gap-1">
            {days.map((d) => {
              const list = byDay.get(d) ?? [];
              const active = list.filter(isActive);
              const outside = d.slice(0, 7) !== month;
              const isToday = d === today;
              return (
                <button
                  key={d}
                  type="button"
                  onClick={() => onOpenDay(d)}
                  aria-label={`${cap(fmt(d, { weekday: "long", day: "numeric", month: "long" }))}: ${active.length === 0 ? "sem marcações" : `${active.length} ${active.length === 1 ? "marcação" : "marcações"}`}${isToday ? " (hoje)" : ""}`}
                  className={[
                    "flex min-h-[52px] flex-col items-center justify-center gap-1 rounded-[12px] px-1 py-1.5 transition-colors",
                    isToday ? "bg-[var(--color-accent)] text-[var(--color-on-accent)] shadow-[var(--shadow-md)]" : "bg-[var(--color-surface)] shadow-[var(--shadow-sm)]",
                    outside && !isToday ? "opacity-45" : "",
                  ].join(" ")}
                >
                  <span className="tabular-nums text-[14px] font-bold leading-none">{Number(d.slice(8))}</span>
                  {active.length > 0 ? (
                    <span className={`tabular-nums rounded-full px-1.5 text-[11px] font-bold leading-[18px] ${isToday ? "bg-[var(--color-on-accent)] text-[var(--color-accent)]" : "bg-[var(--color-ink)] text-[var(--color-on-ink)]"}`}>{active.length}</span>
                  ) : (
                    <span aria-hidden="true" className="h-[18px]" />
                  )}
                </button>
              );
            })}
          </div>
          <p className="mt-3 text-[12px] text-[var(--color-text-secondary)]">Toque num dia para ver o detalhe.</p>
        </div>
      ) : (
        <ol className="space-y-3">
          {days.map((d) => {
            const list = byDay.get(d) ?? [];
            const isToday = d === today;
            return (
              <li key={d} className={`rounded-[20px] shadow-[var(--shadow-sm)] ${isToday ? "bg-[var(--color-ink)] text-[var(--color-on-ink)]" : "bg-[var(--color-surface)]"}`}>
                <button type="button" onClick={() => onOpenDay(d)} className="flex w-full items-center justify-between gap-3 px-4 py-3 text-left" aria-label={`Abrir ${cap(fmt(d, { weekday: "long", day: "numeric", month: "long" }))}`}>
                  <span className="text-[15px] font-bold">{cap(fmt(d, { weekday: "long", day: "numeric", month: "short" }).replace(".", ""))}{isToday ? " · hoje" : ""}</span>
                  <span className={`tabular-nums text-[12px] ${isToday ? "opacity-70" : "text-[var(--color-text-secondary)]"}`}>{list.filter(isActive).length === 0 ? "livre" : `${list.filter(isActive).length} ${list.filter(isActive).length === 1 ? "marcação" : "marcações"}`}</span>
                </button>
                {list.length > 0 ? (
                  <ul className={`border-t px-2 py-1 ${isToday ? "border-white/10" : "border-[var(--color-border)]"}`}>
                    {list.map((b) => (
                      <li key={b.id}>
                        <button type="button" onClick={() => onOpen(b)} className="flex min-h-[44px] w-full items-center gap-3 rounded-[12px] px-2 py-1.5 text-left">
                          <span className="tabular-nums w-[44px] shrink-0 text-[14px] font-bold">{formatTime(b.startsAt, timezone)}</span>
                          <span aria-hidden="true" className="h-2 w-2 shrink-0 rounded-full" style={{ background: DOT[b.status] }} />
                          <span className={`min-w-0 flex-1 truncate text-[14px] ${b.status === "cancelled" ? "line-through opacity-60" : ""}`}>{b.customerName}</span>
                          <span className={`shrink-0 text-[12px] ${isToday ? "opacity-70" : "text-[var(--color-text-secondary)]"}`}>{STATUS_LABELS[b.status]}</span>
                        </button>
                      </li>
                    ))}
                  </ul>
                ) : null}
              </li>
            );
          })}
        </ol>
      )}

      {!loading && view === "week" && activeTotal === 0 && bookings.length === 0 ? (
        <EmptyState title="Semana livre" description="Não há marcações nesta semana." />
      ) : null}
    </div>
  );
}
