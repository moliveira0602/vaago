"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { BottomSheet, Button, EmptyState } from "@vaggo/ui";

interface Professional { id: string; name: string }
interface Window { start: string; end: string }
interface Day { dayOfWeek: number; windows: Window[]; breaks: Window[] }
interface ScheduleException { id: string; startsAt: string; endsAt: string; reason: string | null }

const dayNames = ["Domingo", "Segunda-feira", "Terça-feira", "Quarta-feira", "Quinta-feira", "Sexta-feira", "Sábado"];
const inputClass = "min-h-[44px] rounded-[10px] border border-[var(--color-border)] bg-[var(--color-surface)] px-2 text-[14px]";

function localInputFromIso(iso: string, timezone: string): string {
  const parts = new Intl.DateTimeFormat("en-GB", {
    timeZone: timezone, year: "numeric", month: "2-digit", day: "2-digit",
    hour: "2-digit", minute: "2-digit", hourCycle: "h23",
  }).formatToParts(new Date(iso));
  const part = (type: string) => parts.find((item) => item.type === type)?.value ?? "";
  return `${part("year")}-${part("month")}-${part("day")}T${part("hour")}:${part("minute")}`;
}

function formatExceptionDate(iso: string, timezone: string): string {
  return new Intl.DateTimeFormat("pt-PT", { timeZone: timezone, day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" }).format(new Date(iso));
}

export function SchedulePanel({ professionals, timezone }: { professionals: Professional[]; timezone: string }) {
  const [professionalId, setProfessionalId] = useState("");
  const [days, setDays] = useState<Day[]>([]);
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [exceptions, setExceptions] = useState<ScheduleException[]>([]);
  const [editingException, setEditingException] = useState<ScheduleException | "new" | null>(null);
  const [exceptionStart, setExceptionStart] = useState("");
  const [exceptionEnd, setExceptionEnd] = useState("");
  const [exceptionReason, setExceptionReason] = useState("");
  const [exceptionError, setExceptionError] = useState<string | null>(null);
  const [savingException, setSavingException] = useState(false);
  const [removingException, setRemovingException] = useState<string | null>(null);
  const scheduleRequest = useRef(0);
  const exceptionsRequest = useRef(0);
  const currentProfessionalId = useRef(professionalId);
  currentProfessionalId.current = professionalId;

  useEffect(() => {
    if (!professionals.some((p) => p.id === professionalId)) setProfessionalId(professionals[0]?.id ?? "");
  }, [professionals, professionalId]);

  const load = useCallback(async () => {
    if (!professionalId || professionalId !== currentProfessionalId.current) return;
    const requestId = ++scheduleRequest.current;
    setLoading(true);
    setError(null);
    try {
      const res = await fetch(`/api/v1/business/professionals/${professionalId}/schedule`, { cache: "no-store" });
      if (!res.ok) throw new Error("Não foi possível carregar o horário.");
      const data = (await res.json()) as { days: Day[] };
      if (scheduleRequest.current === requestId && professionalId === currentProfessionalId.current) setDays(data.days);
    } catch (e) {
      if (scheduleRequest.current === requestId && professionalId === currentProfessionalId.current) setError(e instanceof Error ? e.message : "Erro de ligação ao servidor.");
    } finally {
      if (scheduleRequest.current === requestId && professionalId === currentProfessionalId.current) setLoading(false);
    }
  }, [professionalId]);

  useEffect(() => { void load(); }, [load]);

  const loadExceptions = useCallback(async () => {
    if (!professionalId || professionalId !== currentProfessionalId.current) return;
    const requestId = ++exceptionsRequest.current;
    try {
      const res = await fetch(`/api/v1/business/professionals/${professionalId}/exceptions`, { cache: "no-store" });
      if (!res.ok) throw new Error("Não foi possível carregar as ausências.");
      const data = (await res.json()) as { exceptions: ScheduleException[] };
      if (exceptionsRequest.current === requestId && professionalId === currentProfessionalId.current) {
        setExceptions(data.exceptions);
        setExceptionError(null);
      }
    } catch (e) {
      if (exceptionsRequest.current === requestId && professionalId === currentProfessionalId.current) setExceptionError(e instanceof Error ? e.message : "Erro de ligação ao servidor.");
    }
  }, [professionalId]);

  useEffect(() => { void loadExceptions(); }, [loadExceptions]);

  function updateDay(dayOfWeek: number, kind: "windows" | "breaks", next: Window[]) {
    setDays((current) => current.map((day) => day.dayOfWeek === dayOfWeek ? { ...day, [kind]: next } : day));
    setNotice(null);
  }

  async function save() {
    setSaving(true);
    setError(null);
    setNotice(null);
    try {
      const res = await fetch(`/api/v1/business/professionals/${professionalId}/schedule`, {
        method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ days }),
      });
      if (!res.ok) {
        const data = (await res.json().catch(() => null)) as { error?: string } | null;
        throw new Error(data?.error ?? "Não foi possível guardar o horário.");
      }
      setNotice("Horário guardado. A disponibilidade online foi atualizada.");
      await load();
    } catch (e) {
      setError(e instanceof Error ? e.message : "Erro de ligação ao servidor.");
    } finally {
      setSaving(false);
    }
  }

  function openException(item?: ScheduleException) {
    setExceptionError(null);
    setEditingException(item ?? "new");
    const tomorrow = new Date(Date.now() + 24 * 60 * 60 * 1000).toISOString();
    const date = localInputFromIso(tomorrow, timezone).slice(0, 10);
    setExceptionStart(item ? localInputFromIso(item.startsAt, timezone) : `${date}T09:00`);
    setExceptionEnd(item ? localInputFromIso(item.endsAt, timezone) : `${date}T18:00`);
    setExceptionReason(item?.reason ?? "");
  }

  async function saveException(e: React.FormEvent) {
    e.preventDefault();
    if (!editingException) return;
    setSavingException(true);
    setExceptionError(null);
    try {
      const isNew = editingException === "new";
      const url = `/api/v1/business/professionals/${professionalId}/exceptions${isNew ? "" : `/${editingException.id}`}`;
      const res = await fetch(url, {
        method: isNew ? "POST" : "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ startsAtLocal: exceptionStart, endsAtLocal: exceptionEnd, reason: exceptionReason }),
      });
      if (!res.ok) {
        const data = (await res.json().catch(() => null)) as { error?: string } | null;
        throw new Error(data?.error ?? "Não foi possível guardar a ausência.");
      }
      setEditingException(null);
      setNotice("Ausência guardada. Os horários online foram atualizados.");
      await loadExceptions();
    } catch (e) {
      setExceptionError(e instanceof Error ? e.message : "Erro de ligação ao servidor.");
    } finally {
      setSavingException(false);
    }
  }

  async function removeException(id: string) {
    if (!window.confirm("Remover esta ausência e voltar a disponibilizar o horário?")) return;
    setRemovingException(id);
    setExceptionError(null);
    try {
      const res = await fetch(`/api/v1/business/professionals/${professionalId}/exceptions/${id}`, { method: "DELETE" });
      if (!res.ok) throw new Error("Não foi possível remover a ausência.");
      setNotice("Ausência removida.");
      await loadExceptions();
    } catch (e) {
      setExceptionError(e instanceof Error ? e.message : "Erro de ligação ao servidor.");
    } finally {
      setRemovingException(null);
    }
  }

  if (professionals.length === 0) return <EmptyState title="Sem profissionais" description="Crie um profissional antes de definir horários." />;

  return (
    <div className="space-y-4">
      <p className="text-[13px] text-[var(--color-text-secondary)]">Defina o expediente e as pausas de cada profissional. Alterações não movem marcações já confirmadas.</p>
      <label className="block text-[13px] font-semibold">Profissional
        <select value={professionalId} disabled={saving || savingException || Boolean(removingException)} onChange={(e) => { currentProfessionalId.current = e.target.value; scheduleRequest.current += 1; exceptionsRequest.current += 1; setProfessionalId(e.target.value); setDays([]); setExceptions([]); setNotice(null); }} className={`mt-1 w-full ${inputClass}`}>
          {professionals.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
        </select>
      </label>
      {loading ? <p className="text-[13px] text-[var(--color-text-secondary)]">A carregar horário…</p> : null}
      {!loading && days.map((day) => (
        <section key={day.dayOfWeek} className="space-y-3 rounded-[20px] bg-[var(--color-surface)] shadow-[var(--shadow-sm)] p-4">
          <div className="flex items-center justify-between">
            <h2 className="text-[15px] font-semibold">{dayNames[day.dayOfWeek]}</h2>
            <span className="text-[12px] text-[var(--color-text-secondary)]">{day.windows.length === 0 ? "Folga" : "Aberto"}</span>
          </div>
          {(["windows", "breaks"] as const).map((kind) => (
            <div key={kind} className="space-y-2">
              <p className="text-[12px] font-semibold text-[var(--color-text-secondary)]">{kind === "windows" ? "Expediente" : "Pausas"}</p>
              {day[kind].map((window, index) => (
                <div key={index} className="flex items-center gap-2">
                  <input aria-label={`${dayNames[day.dayOfWeek]} ${kind === "windows" ? "expediente" : "pausa"} início ${index + 1}`} type="time" required value={window.start} onChange={(e) => updateDay(day.dayOfWeek, kind, day[kind].map((item, i) => i === index ? { ...item, start: e.target.value } : item))} className={`min-w-0 flex-1 ${inputClass}`} />
                  <span className="text-[13px]">a</span>
                  <input aria-label={`${dayNames[day.dayOfWeek]} ${kind === "windows" ? "expediente" : "pausa"} fim ${index + 1}`} type="time" required value={window.end} onChange={(e) => updateDay(day.dayOfWeek, kind, day[kind].map((item, i) => i === index ? { ...item, end: e.target.value } : item))} className={`min-w-0 flex-1 ${inputClass}`} />
                  <button type="button" aria-label="Remover intervalo" onClick={() => updateDay(day.dayOfWeek, kind, day[kind].filter((_, i) => i !== index))} className="min-h-[44px] min-w-[44px] rounded-[10px] border border-[var(--color-border)] text-[18px]">×</button>
                </div>
              ))}
              {day[kind].length < 4 ? <button type="button" onClick={() => updateDay(day.dayOfWeek, kind, [...day[kind], kind === "windows" ? { start: "09:00", end: "18:00" } : { start: "13:00", end: "14:00" }])} className="min-h-[44px] text-[13px] font-semibold text-[var(--color-primary)]">+ {kind === "windows" ? "Adicionar expediente" : "Adicionar pausa"}</button> : null}
            </div>
          ))}
        </section>
      ))}
      {error ? <p role="alert" className="text-[13px] text-[var(--color-error)]">{error}</p> : null}
      {notice ? <p role="status" className="text-[13px] text-[var(--color-success)]">{notice}</p> : null}
      <Button fullWidth onClick={() => void save()} disabled={loading || days.length !== 7} isLoading={saving}>Guardar horário</Button>
      <section className="space-y-3 border-t border-[var(--color-border)] pt-5">
        <div className="flex items-center justify-between gap-3">
          <div>
            <h2 className="text-[16px] font-semibold">Ausências</h2>
            <p className="text-[12px] text-[var(--color-text-secondary)]">Bloqueie férias e outros períodos sem atendimento.</p>
          </div>
          <Button size="md" variant="secondary" onClick={() => openException()}>Adicionar</Button>
        </div>
        {exceptions.length === 0 ? <p className="text-[13px] text-[var(--color-text-secondary)]">Sem ausências futuras.</p> : null}
        {exceptions.map((item) => (
          <div key={item.id} className="rounded-[14px] border border-[var(--color-border)] bg-[var(--color-surface)] p-3">
            <p className="text-[14px] font-semibold">{item.reason || "Indisponível"}</p>
            <p className="mt-0.5 text-[12px] text-[var(--color-text-secondary)]">{formatExceptionDate(item.startsAt, timezone)} – {formatExceptionDate(item.endsAt, timezone)}</p>
            <div className="mt-2 flex gap-2">
              <Button size="md" variant="secondary" onClick={() => openException(item)}>Editar</Button>
              <Button size="md" variant="danger" isLoading={removingException === item.id} onClick={() => void removeException(item.id)}>Remover</Button>
            </div>
          </div>
        ))}
        {exceptionError && !editingException ? <p role="alert" className="text-[13px] text-[var(--color-error)]">{exceptionError}</p> : null}
      </section>
      <BottomSheet open={editingException !== null} onClose={() => { setEditingException(null); setExceptionError(null); }} title={editingException === "new" ? "Nova ausência" : "Editar ausência"} subtitle={`Horas de ${timezone}`}>
        <form onSubmit={saveException} className="space-y-3 pb-3">
          <label className="block text-[13px] font-semibold">Início<input type="datetime-local" required value={exceptionStart} onChange={(e) => setExceptionStart(e.target.value)} className={`mt-1 w-full ${inputClass}`} /></label>
          <label className="block text-[13px] font-semibold">Fim<input type="datetime-local" required value={exceptionEnd} onChange={(e) => setExceptionEnd(e.target.value)} className={`mt-1 w-full ${inputClass}`} /></label>
          <label className="block text-[13px] font-semibold">Motivo (opcional)<input maxLength={160} value={exceptionReason} onChange={(e) => setExceptionReason(e.target.value)} className={`mt-1 w-full ${inputClass}`} /></label>
          {exceptionError ? <p role="alert" className="text-[13px] text-[var(--color-error)]">{exceptionError}</p> : null}
          <Button type="submit" fullWidth isLoading={savingException}>Guardar ausência</Button>
        </form>
      </BottomSheet>
    </div>
  );
}
