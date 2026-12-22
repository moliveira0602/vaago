// Cálculos puros das vistas semana e mês da agenda (sem React, para poderem ser testados).
// As datas são "AAAA-MM-DD" no fuso da barbearia; os cálculos usam UTC só como calendário.

export type AgendaView = "day" | "week" | "month";

const DAY_MS = 86_400_000;

export function addDays(iso: string, delta: number): string {
  return new Date(Date.parse(`${iso}T00:00:00Z`) + delta * DAY_MS).toISOString().slice(0, 10);
}

/** Segunda-feira da semana que contém `iso` (semana de segunda a domingo). */
export function mondayOf(iso: string): string {
  const weekday = new Date(`${iso}T00:00:00Z`).getUTCDay(); // 0 = domingo
  return addDays(iso, -((weekday + 6) % 7));
}

export function addMonths(iso: string, delta: number): string {
  const d = new Date(`${iso}T00:00:00Z`);
  const target = new Date(Date.UTC(d.getUTCFullYear(), d.getUTCMonth() + delta, 1));
  const lastDay = new Date(Date.UTC(target.getUTCFullYear(), target.getUTCMonth() + 1, 0)).getUTCDate();
  target.setUTCDate(Math.min(d.getUTCDate(), lastDay));
  return target.toISOString().slice(0, 10);
}

/** Intervalo (inclusivo) a pedir ao servidor. O mês vai de segunda a domingo, até 6 semanas (42 dias). */
export function rangeFor(view: AgendaView, iso: string): { from: string; to: string } {
  if (view === "day") return { from: iso, to: iso };
  if (view === "week") {
    const from = mondayOf(iso);
    return { from, to: addDays(from, 6) };
  }
  const first = `${iso.slice(0, 7)}-01`;
  const from = mondayOf(first);
  const last = addDays(addMonths(first, 1), -1);
  return { from, to: addDays(mondayOf(last), 6) };
}

/** Todos os dias de um intervalo, por ordem. */
export function daysBetween(from: string, to: string): string[] {
  const out: string[] = [];
  for (let d = from; d <= to && out.length < 60; d = addDays(d, 1)) out.push(d);
  return out;
}

/** Dia civil ("AAAA-MM-DD") de um instante, no fuso indicado. */
export function localDay(isoInstant: string, timeZone: string): string {
  return new Intl.DateTimeFormat("en-CA", { timeZone, year: "numeric", month: "2-digit", day: "2-digit" }).format(new Date(isoInstant));
}

export function groupByDay<T extends { startsAt: string }>(items: T[], timeZone: string): Map<string, T[]> {
  const map = new Map<string, T[]>();
  for (const item of items) {
    const key = localDay(item.startsAt, timeZone);
    const bucket = map.get(key);
    if (bucket) bucket.push(item);
    else map.set(key, [item]);
  }
  for (const bucket of map.values()) bucket.sort((a, b) => Date.parse(a.startsAt) - Date.parse(b.startsAt));
  return map;
}

/** Desloca a data de referência uma "página" da vista (dia, semana ou mês). */
export function shiftDate(view: AgendaView, iso: string, direction: -1 | 1): string {
  if (view === "day") return addDays(iso, direction);
  if (view === "week") return addDays(iso, 7 * direction);
  return addMonths(iso, direction);
}
