"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { ArrowLeft, Ban, CalendarClock, MessageCircle, Phone, Send } from "lucide-react";
import { BottomSheet, Button, EmptyState, Skeleton } from "@vaggo/ui";
import { formatDayTime, formatTime, type InboxItem, type InboxMessage, type InboxSlot, type InboxThread } from "./domain";

const PART: Record<string, string> = { morning: "de manhã", afternoon: "à tarde", evening: "ao fim do dia" };
const TEMPLATES = [
  "Olá! Já vejo a agenda e respondo-te.",
  "Claro, sem problema. Até já!",
  "Podes ligar-nos para combinarmos?",
  "Obrigado pelo aviso.",
];

async function api<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(`/api/v1/business${path}`, { cache: "no-store", ...init, headers: { "Content-Type": "application/json", ...(init?.headers ?? {}) } });
  if (!res.ok) {
    let msg = "Não foi possível concluir.";
    try {
      const j = (await res.json()) as { error?: string };
      if (j.error) msg = j.error;
    } catch {
      /* sem corpo */
    }
    throw new Error(msg);
  }
  return res.status === 204 ? (undefined as T) : ((await res.json()) as T);
}

function ago(iso: string, tz: string): string {
  const d = new Date(iso);
  const diff = Date.now() - d.getTime();
  if (diff < 60_000) return "agora";
  if (diff < 3_600_000) return `há ${Math.floor(diff / 60_000)} min`;
  const sameDay = new Intl.DateTimeFormat("en-CA", { timeZone: tz }).format(d) === new Intl.DateTimeFormat("en-CA", { timeZone: tz }).format(new Date());
  return sameDay ? formatTime(iso, tz) : formatDayTime(iso, tz);
}

interface Props {
  timezone: string;
  canBlock: boolean;
  /** Muda quando chegam novidades (SSE ou refresco periódico): recarrega a lista e a conversa aberta. */
  refreshKey: number;
  /** Avisa a app para atualizar o contador. */
  onChanged: () => void;
}

type Filter = "all" | "requests" | "unread";

export function InboxPanel({ timezone, canBlock, refreshKey, onChanged }: Props) {
  const [items, setItems] = useState<InboxItem[] | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [filter, setFilter] = useState<Filter>("all");
  const [openId, setOpenId] = useState<string | null>(null);

  const loadList = useCallback(async () => {
    try {
      const data = await api<{ conversations: InboxItem[] }>("/inbox");
      setItems(data.conversations);
      setError(null);
    } catch (e) {
      setError((e as Error).message);
    }
  }, []);

  useEffect(() => {
    void loadList();
  }, [loadList, refreshKey]);

  if (openId) {
    return (
      <ThreadView
        id={openId}
        timezone={timezone}
        canBlock={canBlock}
        refreshKey={refreshKey}
        onBack={() => { setOpenId(null); void loadList(); onChanged(); }}
        onChanged={() => { void loadList(); onChanged(); }}
      />
    );
  }

  const shown = (items ?? []).filter((i) => (filter === "requests" ? i.kind === "request" && i.status === "open" : filter === "unread" ? i.unread > 0 : true));
  const chips: Array<{ id: Filter; label: string; n?: number }> = [
    { id: "all", label: "Todas" },
    { id: "requests", label: "Pedidos", n: (items ?? []).filter((i) => i.kind === "request" && i.status === "open").length },
    { id: "unread", label: "Por ler", n: (items ?? []).filter((i) => i.unread > 0).length },
  ];

  return (
    <section aria-label="Mensagens" className="space-y-4">
      <div className="flex flex-wrap gap-2" role="group" aria-label="Filtrar conversas">
        {chips.map((c) => (
          <button
            key={c.id}
            type="button"
            aria-pressed={filter === c.id}
            onClick={() => setFilter(c.id)}
            className={`min-h-[44px] rounded-full border px-4 text-[14px] font-semibold ${filter === c.id ? "border-[var(--color-primary)] bg-[var(--color-primary)] text-[var(--color-on-primary)]" : "border-[var(--color-border)] bg-[var(--color-surface)]"}`}
          >
            {c.label}{c.n ? ` · ${c.n}` : ""}
          </button>
        ))}
      </div>

      {error && !items ? <p role="alert" className="text-[13px] text-[var(--color-danger,#b3261e)]">{error}</p> : null}
      {!items && !error ? <div className="space-y-3"><Skeleton className="h-20 w-full rounded-[16px]" /><Skeleton className="h-20 w-full rounded-[16px]" /></div> : null}
      {items && shown.length === 0 ? (
        <EmptyState
          title={filter === "all" ? "Ainda não há mensagens" : "Nada por aqui"}
          description="Quando um cliente pedir um horário ou escrever sobre uma marcação, aparece aqui e recebes um aviso."
        />
      ) : null}

      <ul className="space-y-3">
        {shown.map((i) => (
          <li key={i.id}>
            <button type="button" onClick={() => setOpenId(i.id)} className="flex w-full items-start gap-3 rounded-[18px] bg-[var(--color-surface)] p-4 text-left shadow-[var(--shadow-sm)]">
              <span className={`mt-1 h-2.5 w-2.5 flex-none rounded-full ${i.unread > 0 ? "bg-[var(--color-primary)]" : "bg-transparent"}`} aria-hidden="true" />
              <span className="min-w-0 flex-1">
                <span className="flex items-center justify-between gap-2">
                  <span className="truncate text-[15px] font-bold">{i.customerName}</span>
                  <span className="flex-none text-[12px] text-[var(--color-text-secondary)]">{ago(i.lastMessageAt, timezone)}</span>
                </span>
                <span className="mt-0.5 block text-[12px] font-semibold text-[var(--color-text-secondary)]">
                  {i.kind === "request" ? (i.status === "open" ? "Pedido de horário" : i.status === "booked" ? "Pedido concluído" : "Pedido recusado") : `Marcação${i.bookingStartsAt ? ` · ${formatDayTime(i.bookingStartsAt, timezone)}` : ""}`}
                  {i.services.length ? ` · ${i.services.join(", ")}` : ""}
                </span>
                <span className={`mt-1 block truncate text-[14px] ${i.unread > 0 ? "font-semibold" : "text-[var(--color-text-secondary)]"}`}>
                  {i.lastSender === "staff" ? "Tu: " : ""}{i.lastMessage}
                </span>
              </span>
              {i.unread > 0 ? <span aria-label={`${i.unread} por ler`} className="mt-1 min-w-[22px] flex-none rounded-full bg-[var(--color-primary)] px-1.5 py-0.5 text-center text-[12px] font-bold text-[var(--color-on-primary)]">{i.unread}</span> : null}
            </button>
          </li>
        ))}
      </ul>
    </section>
  );
}

function ThreadView({ id, timezone, canBlock, refreshKey, onBack, onChanged }: { id: string; timezone: string; canBlock: boolean; refreshKey: number; onBack: () => void; onChanged: () => void }) {
  const [t, setT] = useState<InboxThread | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [text, setText] = useState("");
  const [busy, setBusy] = useState<string | null>(null);
  const [proposeOpen, setProposeOpen] = useState(false);
  const [declineArmed, setDeclineArmed] = useState(false);
  const endRef = useRef<HTMLDivElement | null>(null);
  const count = t?.messages.length ?? 0;

  const load = useCallback(async () => {
    try {
      const data = await api<InboxThread>(`/inbox/${id}`);
      setT(data);
      setError(null);
    } catch (e) {
      setError((e as Error).message);
    }
  }, [id]);

  useEffect(() => {
    void load();
  }, [load, refreshKey]);

  // Abrir a conversa conta como ler; mantém-se atualizada enquanto estiver aberta.
  useEffect(() => {
    void api(`/inbox/${id}/read`, { method: "POST", body: "{}" }).then(onChanged).catch(() => undefined);
    const timer = window.setInterval(() => {
      if (document.visibilityState === "visible") void load();
    }, 10_000);
    return () => window.clearInterval(timer);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [id, load]);

  useEffect(() => {
    endRef.current?.scrollIntoView({ block: "end" });
  }, [count]);

  async function act(label: string, fn: () => Promise<unknown>) {
    setBusy(label);
    setError(null);
    try {
      await fn();
      await load();
      onChanged();
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy(null);
    }
  }

  async function send(body: string) {
    const clean = body.trim();
    if (!clean) return;
    await act("send", async () => {
      await api(`/inbox/${id}/messages`, { method: "POST", body: JSON.stringify({ body: clean }) });
      setText("");
    });
  }

  if (!t) {
    return (
      <section className="space-y-4">
        <button type="button" onClick={onBack} className="flex min-h-[44px] items-center gap-2 text-[14px] font-semibold"><ArrowLeft className="h-4 w-4" />Mensagens</button>
        {error ? <p role="alert" className="text-[13px] text-[var(--color-danger,#b3261e)]">{error}</p> : <Skeleton className="h-40 w-full rounded-[16px]" />}
      </section>
    );
  }

  const digits = t.customerPhone.replace(/[^\d]/g, "");
  const wish = [t.preferredDate ? new Intl.DateTimeFormat("pt-PT", { weekday: "long", day: "numeric", month: "long", timeZone: "UTC" }).format(new Date(`${t.preferredDate}T12:00:00Z`)) : null, t.preferredPart && t.preferredPart !== "any" ? PART[t.preferredPart] : null].filter(Boolean).join(" · ");

  return (
    <section aria-label={`Conversa com ${t.customerName}`} className="space-y-4">
      <button type="button" onClick={onBack} className="flex min-h-[44px] items-center gap-2 text-[14px] font-semibold"><ArrowLeft className="h-4 w-4" />Mensagens</button>

      <div className="rounded-[20px] bg-[var(--color-surface)] p-4 shadow-[var(--shadow-sm)]">
        <p className="text-[17px] font-bold">{t.customerName}</p>
        <p className="mt-0.5 text-[13px] text-[var(--color-text-secondary)]">
          {t.kind === "request" ? "Pedido de horário" : "Conversa da marcação"} · {t.reference}
          {t.services.length ? ` · ${t.services.join(", ")}` : ""}
        </p>
        {wish ? <p className="mt-1 text-[13px]">Prefere: <b>{wish}</b></p> : null}
        {t.booking ? <p className="mt-1 text-[13px]">Marcação: <b>{formatDayTime(t.booking.startsAt, timezone)}</b></p> : null}
        <div className="mt-3 flex flex-wrap gap-2">
          <a href={`tel:${t.customerPhone}`} className="inline-flex min-h-[44px] items-center gap-2 rounded-full border border-[var(--color-border)] px-4 text-[13px] font-semibold"><Phone className="h-4 w-4" />Ligar</a>
          {digits ? <a href={`https://wa.me/${digits}`} target="_blank" rel="noopener noreferrer" className="inline-flex min-h-[44px] items-center gap-2 rounded-full border border-[var(--color-border)] px-4 text-[13px] font-semibold"><MessageCircle className="h-4 w-4" />Abrir no WhatsApp</a> : null}
        </div>
        {t.customerBlocked ? <p role="status" className="mt-3 text-[13px] font-semibold text-[var(--color-danger,#b3261e)]">Cliente bloqueado: não pode escrever nem enviar pedidos.</p> : null}
      </div>

      <ol className="flex flex-col gap-2.5" aria-live="polite" aria-label="Mensagens da conversa">
        {t.messages.map((m) => <Bubble key={m.id} m={m} tz={timezone} />)}
      </ol>
      <div ref={endRef} />

      {error ? <p role="alert" className="text-[13px] text-[var(--color-danger,#b3261e)]">{error}</p> : null}

      {t.canPropose ? (
        <div className="space-y-2.5 rounded-[20px] bg-[var(--color-surface)] p-4 shadow-[var(--shadow-sm)]">
          <Button fullWidth onClick={() => setProposeOpen(true)}><CalendarClock className="h-4 w-4" />Propor horários</Button>
          <Button fullWidth variant={declineArmed ? "danger" : "ghost"} isLoading={busy === "decline"} onClick={() => (declineArmed ? void act("decline", () => api(`/inbox/${id}/decline`, { method: "POST", body: "{}" })) : setDeclineArmed(true))}>
            {declineArmed ? "Confirmar: avisar o cliente que não há horário" : "Não temos horário"}
          </Button>
        </div>
      ) : null}

      {t.canWrite ? (
        <div className="space-y-2.5">
          <div className="flex flex-wrap gap-2" role="group" aria-label="Respostas rápidas">
            {TEMPLATES.map((tpl) => (
              <button key={tpl} type="button" disabled={busy !== null} onClick={() => void send(tpl)} className="min-h-[44px] rounded-full border border-[var(--color-border)] bg-[var(--color-surface)] px-3.5 text-[13px] font-semibold disabled:opacity-60">{tpl}</button>
            ))}
          </div>
          <form onSubmit={(e) => { e.preventDefault(); void send(text); }} className="flex items-end gap-2">
            <label htmlFor="inbox-text" className="sr-only">Resposta ao cliente</label>
            <textarea id="inbox-text" rows={1} maxLength={1000} value={text} onChange={(e) => setText(e.target.value)} placeholder="Escreve uma resposta" className="min-h-[48px] flex-1 resize-none rounded-[12px] border border-[var(--color-border)] bg-[var(--color-surface)] px-3 py-3 text-[15px]" />
            <Button type="submit" size="lg" aria-label="Enviar resposta" isLoading={busy === "send"} disabled={!text.trim()}><Send className="h-4 w-4" /></Button>
          </form>
          <p className="text-[12px] text-[var(--color-text-secondary)]">O cliente recebe um aviso (notificação e e-mail), sem o texto da mensagem. Só o vê ao abrir a conversa.</p>
        </div>
      ) : (
        <p role="status" className="text-[13px] text-[var(--color-text-secondary)]">Esta conversa está fechada.</p>
      )}

      {canBlock ? (
        <Button fullWidth variant="ghost" isLoading={busy === "block"} onClick={() => void act("block", () => api(`/inbox/${id}/block`, { method: "POST", body: JSON.stringify({ blocked: !t.customerBlocked }) }))}>
          <Ban className="h-4 w-4" />{t.customerBlocked ? "Desbloquear cliente" : "Bloquear cliente (spam ou abuso)"}
        </Button>
      ) : null}

      <ProposeSheet open={proposeOpen} onClose={() => setProposeOpen(false)} id={id} timezone={timezone} wishDate={t.preferredDate} onSent={() => { setProposeOpen(false); void load(); onChanged(); }} />
    </section>
  );
}

function Bubble({ m, tz }: { m: InboxMessage; tz: string }) {
  if (m.sender === "system") {
    return <li className="self-center rounded-full bg-[var(--color-surface-secondary)] px-3 py-1.5 text-center text-[12px] text-[var(--color-text-secondary)]">{m.body}</li>;
  }
  const mine = m.sender === "staff";
  return (
    <li className={`flex max-w-[88%] flex-col gap-1.5 ${mine ? "self-end items-end" : "self-start items-start"}`}>
      <div className={`whitespace-pre-wrap break-words rounded-[16px] px-3.5 py-2.5 text-[14px] leading-snug ${mine ? "rounded-br-[4px] bg-[var(--color-ink)] text-[var(--color-on-ink)]" : "rounded-bl-[4px] border border-[var(--color-border)] bg-[var(--color-surface)]"}`}>{m.body}</div>
      {m.proposals?.map((p) => (
        <p key={p.id} className="rounded-[12px] border border-[var(--color-border)] bg-[var(--color-surface)] px-3 py-2 text-[13px]">
          <b>{formatDayTime(p.startsAt, tz)}</b> · {p.professionalName} ·{" "}
          <span className="text-[var(--color-text-secondary)]">{p.status === "open" ? "à espera do cliente" : p.status === "accepted" ? "aceite" : p.status === "withdrawn" ? "retirado" : "expirado"}</span>
        </p>
      ))}
      <span className="px-1 text-[11px] text-[var(--color-text-secondary)]">{mine ? "Tu" : "Cliente"} · {formatTime(m.createdAt, tz)}</span>
    </li>
  );
}

function ProposeSheet({ open, onClose, id, timezone, wishDate, onSent }: { open: boolean; onClose: () => void; id: string; timezone: string; wishDate: string | undefined; onSent: () => void }) {
  const today = new Intl.DateTimeFormat("en-CA", { timeZone: timezone }).format(new Date());
  const [date, setDate] = useState(wishDate && wishDate >= today ? wishDate : today);
  const [slots, setSlots] = useState<InboxSlot[] | null>(null);
  const [picked, setPicked] = useState<InboxSlot[]>([]);
  const [note, setNote] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [sending, setSending] = useState(false);

  useEffect(() => {
    if (!open || !date) return;
    let alive = true;
    setSlots(null);
    api<{ slots: InboxSlot[] }>(`/inbox/${id}/slots?date=${encodeURIComponent(date)}`)
      .then((d) => { if (alive) { setSlots(d.slots); setError(null); } })
      .catch((e) => { if (alive) { setSlots([]); setError((e as Error).message); } });
    return () => { alive = false; };
  }, [open, date, id]);

  const key = (s: InboxSlot) => `${s.professionalId}|${s.startsAt}`;
  function toggle(s: InboxSlot) {
    setPicked((prev) => (prev.some((p) => key(p) === key(s)) ? prev.filter((p) => key(p) !== key(s)) : prev.length >= 3 ? prev : [...prev, s]));
  }

  async function send() {
    setSending(true);
    setError(null);
    try {
      await api(`/inbox/${id}/proposals`, { method: "POST", body: JSON.stringify({ slots: picked.map((p) => ({ professionalId: p.professionalId, startsAt: p.startsAt })), note: note.trim() }) });
      setPicked([]);
      setNote("");
      onSent();
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setSending(false);
    }
  }

  return (
    <BottomSheet open={open} onClose={onClose} title="Propor horários" subtitle="Escolhe até 3. O cliente aceita um com um toque e a marcação fica logo confirmada.">
      <div className="space-y-4 pb-3">
        <label className="block text-[13px] font-semibold">Dia
          <input type="date" min={today} value={date} onChange={(e) => { setDate(e.target.value); }} className="mt-1 min-h-[48px] w-full rounded-[12px] border border-[var(--color-border)] bg-[var(--color-surface)] px-3 text-[15px]" />
        </label>
        {slots === null ? <p className="text-[13px] text-[var(--color-text-secondary)]">A carregar horários…</p> : null}
        {slots && slots.length === 0 && !error ? <p className="text-[13px] text-[var(--color-text-secondary)]">Sem horários livres neste dia. Escolhe outro dia.</p> : null}
        <div className="grid grid-cols-3 gap-2.5">
          {(slots ?? []).map((s) => {
            const on = picked.some((p) => key(p) === key(s));
            return (
              <button key={key(s)} type="button" aria-pressed={on} onClick={() => toggle(s)} className={`min-h-[48px] rounded-[12px] border px-2 text-[14px] font-semibold ${on ? "border-[var(--color-primary)] bg-[var(--color-primary)] text-[var(--color-on-primary)]" : "border-[var(--color-border)] bg-[var(--color-surface)]"}`}>
                {formatTime(s.startsAt, timezone)}
                <span className="block text-[11px] font-normal opacity-80">{s.professionalName}</span>
              </button>
            );
          })}
        </div>
        {picked.length > 0 ? (
          <p className="text-[13px] text-[var(--color-text-secondary)]">Escolhidos: {picked.map((p) => formatDayTime(p.startsAt, timezone)).join(" · ")}</p>
        ) : null}
        <label className="block text-[13px] font-semibold">Mensagem <span className="font-normal text-[var(--color-text-secondary)]">(opcional)</span>
          <textarea rows={2} maxLength={300} value={note} onChange={(e) => setNote(e.target.value)} placeholder="Ex.: Temos estes horários livres." className="mt-1 w-full rounded-[12px] border border-[var(--color-border)] bg-[var(--color-surface)] px-3 py-3 text-[15px]" />
        </label>
        {error ? <p role="alert" className="text-[13px] text-[var(--color-danger,#b3261e)]">{error}</p> : null}
        <Button fullWidth size="lg" isLoading={sending} disabled={picked.length === 0} onClick={() => void send()}>
          Enviar {picked.length > 0 ? `${picked.length} ${picked.length === 1 ? "horário" : "horários"}` : "horários"}
        </Button>
      </div>
    </BottomSheet>
  );
}

export function NewMessageBanner({ count, onView, onDismiss }: { count: number; onView: () => void; onDismiss: () => void }) {
  return (
    <div role="alert" className="pointer-events-none fixed inset-x-0 top-0 z-50 px-4 pt-[max(12px,env(safe-area-inset-top))]">
      <div className="pointer-events-auto mx-auto flex max-w-md items-center gap-3 rounded-[18px] bg-[var(--color-ink)] p-3 text-[var(--color-on-ink)] shadow-[0_12px_32px_rgba(20,44,36,0.35)]">
        <span aria-hidden="true" className="h-2.5 w-2.5 flex-none animate-pulse rounded-full bg-[var(--color-accent)]" />
        <div className="min-w-0 flex-1">
          <p className="truncate text-[14px] font-bold">{count > 1 ? `${count} mensagens novas` : "Mensagem nova"}</p>
          <p className="truncate text-[13px] opacity-80">Um cliente escreveu ou pediu um horário.</p>
        </div>
        <button type="button" onClick={onView} className="min-h-[40px] flex-none rounded-full bg-[var(--color-accent)] px-4 text-[13px] font-bold text-[var(--color-on-accent)]">Ver</button>
        <button type="button" onClick={onDismiss} aria-label="Fechar aviso" className="min-h-[40px] min-w-[40px] flex-none rounded-full text-[18px] opacity-70">×</button>
      </div>
    </div>
  );
}
