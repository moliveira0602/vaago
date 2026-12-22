"use client";

import { useEffect, useMemo, useRef } from "react";
import { CalendarDays, Phone } from "lucide-react";
import { Button, EmptyState } from "@vaggo/ui";
import { formatCurrency } from "@vaggo/config";
import { QUICK_ACTION, STATUS_LABELS, formatTime, type AgendaBooking } from "./domain";
import { STRIP_DAYS, stripStart, type DayLoad } from "./agendaDates";

interface Props {
  bookings: AgendaBooking[];
  date: string;
  today: string;
  timezone: string;
  isBarber: boolean;
  /** Marcações por dia da faixa de dias, para avisar sem abrir o dia. */
  loads: Record<string, DayLoad>;
  busyId: string | null;
  onDateChange: (iso: string) => void;
  onOpen: (booking: AgendaBooking) => void;
  onAdvance: (booking: AgendaBooking) => void;
}

const DAY_MS = 86_400_000;

function addDays(iso: string, delta: number): string {
  return new Date(Date.parse(`${iso}T00:00:00Z`) + delta * DAY_MS).toISOString().slice(0, 10);
}

function dayParts(iso: string) {
  const d = new Date(`${iso}T00:00:00Z`);
  return {
    weekday: new Intl.DateTimeFormat("pt-PT", { weekday: "short", timeZone: "UTC" }).format(d).replace(".", ""),
    day: d.getUTCDate(),
  };
}

function longDate(iso: string): string {
  const text = new Intl.DateTimeFormat("pt-PT", { weekday: "long", day: "numeric", month: "long", timeZone: "UTC" }).format(new Date(`${iso}T00:00:00Z`));
  return text.charAt(0).toUpperCase() + text.slice(1);
}

const RAIL: Record<string, string> = {
  pending: "var(--color-warning)",
  confirmed: "var(--color-primary)",
  checked_in: "var(--color-primary)",
  in_progress: "var(--color-warning)",
  completed: "var(--color-success)",
  cancelled: "var(--color-border)",
  no_show: "var(--color-error)",
};

export function AgendaPanel({ bookings, date, today, timezone, isBarber, loads, busyId, onDateChange, onOpen, onAdvance }: Props) {
  const stripRef = useRef<HTMLDivElement>(null);
  const start = stripStart(date, today);
  const days = Array.from({ length: STRIP_DAYS }, (_, i) => addDays(start, i));
  if (!days.includes(date)) days.push(date);

  useEffect(() => {
    // Desloca só a faixa de dias. scrollIntoView mexia também na página (scroll horizontal indevido).
    const strip = stripRef.current;
    const selected = strip?.querySelector<HTMLElement>('[aria-pressed="true"]');
    if (!strip || !selected) return;
    strip.scrollTo({ left: selected.offsetLeft - (strip.clientWidth - selected.offsetWidth) / 2 });
  }, [date]);

  const active = bookings.filter((b) => b.status !== "cancelled" && b.status !== "no_show");
  const done = bookings.filter((b) => b.status === "completed").length;
  const revenue = active.reduce((sum, b) => sum + b.priceCents, 0);

  // A "seguinte" só faz sentido hoje: marcação em curso ou a primeira que ainda não terminou.
  const focusId = useMemo(() => {
    if (date !== today) return null;
    const now = Date.now();
    const open = bookings.filter((b) => ["pending", "confirmed", "checked_in", "in_progress"].includes(b.status));
    return (open.find((b) => b.status === "in_progress") ?? open.find((b) => Date.parse(b.endsAt) > now))?.id ?? null;
  }, [bookings, date, today]);

  return (
    <div className="space-y-5">
      <div>
        <div className="flex items-center justify-between gap-3">
          <h2 className="text-[18px] font-bold tracking-[-0.02em]">{date === today ? `Hoje, ${longDate(date).split(", ")[1] ?? ""}` : longDate(date)}</h2>
          <label className="relative flex h-11 w-11 cursor-pointer items-center justify-center rounded-full bg-[var(--color-surface)] shadow-[var(--shadow-sm)]">
            <CalendarDays className="h-5 w-5" aria-hidden="true" />
            <span className="sr-only">Escolher data</span>
            <input type="date" value={date} onChange={(e) => e.target.value && onDateChange(e.target.value)} className="absolute inset-0 cursor-pointer opacity-0" />
          </label>
        </div>
        <p className="mt-1 text-[13px] text-[var(--color-text-secondary)]">
          {active.length === 0 ? "Sem marcações ativas" : `${active.length} ${active.length === 1 ? "marcação" : "marcações"} · ${done} ${done === 1 ? "concluída" : "concluídas"}`}
          {!isBarber && active.length > 0 ? ` · ${formatCurrency(revenue)}` : ""}
        </p>
      </div>

      <div ref={stripRef} className="relative -mx-5 -mt-2 flex gap-2 overflow-x-auto overscroll-x-contain px-5 pb-1 pt-2" role="group" aria-label="Escolher dia">
        {days.map((iso) => {
          const { weekday, day } = dayParts(iso);
          const selected = iso === date;
          // Só dias de hoje em diante e que não estão abertos: o dia aberto já mostra a lista.
          const load = !selected && iso >= today ? loads[iso] : undefined;
          const waiting = (load?.pending ?? 0) > 0;
          const label = load
            ? `, ${load.total} ${load.total === 1 ? "marcação" : "marcações"}${waiting ? `, ${load.pending} por confirmar` : ""}`
            : "";
          return (
            <button
              key={iso}
              type="button"
              aria-pressed={selected}
              aria-label={`${weekday} ${day}${iso === today ? " (hoje)" : ""}${label}`}
              onClick={() => onDateChange(iso)}
              className={[
                "relative flex min-h-[68px] min-w-[54px] shrink-0 flex-col items-center justify-center rounded-[16px] px-2 transition-colors",
                selected ? "bg-[var(--color-accent)] text-[var(--color-on-accent)] shadow-[var(--shadow-md)]" : "bg-[var(--color-surface)] shadow-[var(--shadow-sm)]",
              ].join(" ")}
            >
              {load ? (
                <span
                  aria-hidden="true"
                  data-day-load={load.total}
                  data-day-waiting={waiting ? "1" : undefined}
                  className={`absolute -top-1.5 right-0.5 flex h-[18px] min-w-[18px] items-center justify-center rounded-full px-1 text-[11px] font-bold leading-none tabular-nums shadow-[var(--shadow-sm)] ${waiting ? "bg-[var(--color-warning)] text-[#1A1308]" : "bg-[var(--color-primary)] text-[var(--color-on-primary)]"}`}
                >
                  {load.total > 9 ? "9+" : load.total}
                </span>
              ) : null}
              <span className={`text-[11px] font-medium ${selected ? "opacity-90" : "text-[var(--color-text-secondary)]"}`}>{weekday}</span>
              <span className="tabular-nums text-[19px] font-bold">{day}</span>
              {iso === today ? <span aria-hidden="true" className={`mt-0.5 h-1 w-1 rounded-full ${selected ? "bg-[var(--color-on-accent)]" : "bg-[var(--color-primary)]"}`} /> : <span className="mt-0.5 h-1 w-1" />}
            </button>
          );
        })}
      </div>

      {bookings.length === 0 ? (
        <EmptyState icon={<CalendarDays className="h-6 w-6" />} title="Dia livre" description="Não há marcações para este dia. Novas marcações aparecem aqui assim que chegam." />
      ) : (
        <ol className="space-y-3">
          {bookings.map((b) => {
            const quick = QUICK_ACTION[b.status];
            const focus = b.id === focusId;
            const faded = b.status === "cancelled" || b.status === "no_show";
            return (
              <li key={b.id} className="grid grid-cols-[52px_minmax(0,1fr)] gap-3">
                <div className="pt-4 text-right">
                  <p className={`tabular-nums text-[16px] font-bold leading-none ${faded ? "text-[var(--color-text-secondary)]" : ""}`}>{formatTime(b.startsAt, timezone)}</p>
                  <p className="mt-1 tabular-nums text-[11px] text-[var(--color-text-secondary)]">{formatTime(b.endsAt, timezone)}</p>
                </div>
                <div
                  className={[
                    "overflow-hidden rounded-[20px] shadow-[var(--shadow-sm)]",
                    focus ? "bg-[var(--color-ink)] text-[var(--color-on-ink)] shadow-[var(--shadow-md)]" : "bg-[var(--color-surface)]",
                    faded ? "opacity-60" : "",
                  ].join(" ")}
                >
                  <button type="button" onClick={() => onOpen(b)} className="flex w-full items-stretch gap-3 p-4 text-left">
                    <span aria-hidden="true" className="w-1 shrink-0 rounded-full" style={{ background: focus ? "var(--color-accent)" : RAIL[b.status] }} />
                    <span className="min-w-0 flex-1">
                      <span className="flex items-center justify-between gap-2">
                        <span className={`truncate text-[16px] font-semibold ${b.status === "cancelled" ? "line-through" : ""}`}>{b.customerName}</span>
                        {!isBarber ? <span className="tabular-nums text-[14px] font-semibold">{formatCurrency(b.priceCents)}</span> : null}
                      </span>
                      <span className={`mt-0.5 block truncate text-[13px] ${focus ? "opacity-70" : "text-[var(--color-text-secondary)]"}`}>
                        {b.services.join(" + ")}{isBarber ? "" : ` · ${b.professionalName}`}
                      </span>
                      <span className="mt-2 flex items-center gap-2 text-[12px] font-semibold">
                        <span className="inline-flex items-center gap-1.5">
                          <span aria-hidden="true" className="h-2 w-2 rounded-full" style={{ background: focus ? "var(--color-accent)" : RAIL[b.status] }} />
                          {focus && b.status !== "in_progress" ? "A seguir" : STATUS_LABELS[b.status]}
                        </span>
                        <span className={`tabular-nums font-normal ${focus ? "opacity-70" : "text-[var(--color-text-secondary)]"}`}>{b.durationMinutes} min</span>
                      </span>
                    </span>
                  </button>
                  {quick && !faded ? (
                    <div className={`flex items-center gap-2 border-t px-4 py-2.5 ${focus ? "border-white/10" : "border-[var(--color-border)]"}`}>
                      {
                        <Button size="md" variant={focus ? "accent" : "primary"} className="!min-h-[40px] flex-1 !text-[14px]" isLoading={busyId === b.id} onClick={() => onAdvance(b)}>
                          {quick.label}
                        </Button>
                      }
                      {b.customerPhone ? (
                        <a href={`tel:${b.customerPhone}`} aria-label={`Ligar a ${b.customerName}`} className={`flex h-10 w-10 items-center justify-center rounded-full ${focus ? "bg-white/10" : "bg-[var(--color-surface-secondary)]"}`}>
                          <Phone className="h-4 w-4" aria-hidden="true" />
                        </a>
                      ) : null}
                    </div>
                  ) : null}
                </div>
              </li>
            );
          })}
        </ol>
      )}
    </div>
  );
}
