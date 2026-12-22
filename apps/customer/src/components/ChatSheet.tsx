"use client";

import { useEffect, useRef, useState } from "react";
import { BottomSheet, Button } from "@vaggo/ui";
import { Clock, Send } from "lucide-react";
import {
  acceptChatProposal,
  markChatRead,
  sendChatMessage,
  sendChatQuick,
  type BookingCreatedResponse,
  type ChatMessage,
  type ChatThread,
  type ProposalView,
} from "../lib/api";

const QUICK_LABEL: Record<string, string> = {
  late_10: "Vou atrasar-me 10 min",
  late_20: "Vou atrasar-me 20 min",
  arriving: "Estou a chegar",
};

function when(iso: string, tz: string): string {
  const d = new Intl.DateTimeFormat("pt-PT", { weekday: "long", day: "numeric", month: "long", timeZone: tz }).format(new Date(iso));
  const h = new Intl.DateTimeFormat("pt-PT", { hour: "2-digit", minute: "2-digit", timeZone: tz }).format(new Date(iso));
  return `${d.charAt(0).toUpperCase()}${d.slice(1)} às ${h}`;
}

function clock(iso: string, tz: string): string {
  return new Intl.DateTimeFormat("pt-PT", { hour: "2-digit", minute: "2-digit", timeZone: tz }).format(new Date(iso));
}

interface Props {
  open: boolean;
  onClose: () => void;
  reference: string;
  token: string;
  tz: string;
  barbershopName: string;
  thread: ChatThread | null;
  loadError: string | null;
  gone: boolean;
  reload: () => Promise<void>;
  /** Chamado quando o cliente aceita um horário: a marcação já está confirmada. */
  onAccepted: (booking: BookingCreatedResponse) => void;
}

export function ChatSheet({ open, onClose, reference, token, tz, barbershopName, thread, loadError, gone, reload, onAccepted }: Props) {
  const [text, setText] = useState("");
  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const endRef = useRef<HTMLDivElement | null>(null);
  const unread = thread?.unread ?? 0;
  const count = thread?.messages.length ?? 0;

  // Abrir a conversa conta como ler.
  useEffect(() => {
    if (open && unread > 0) {
      void markChatRead(reference, token).then(reload).catch(() => undefined);
    }
  }, [open, unread, reference, token, reload]);

  useEffect(() => {
    if (open) endRef.current?.scrollIntoView({ block: "end" });
  }, [open, count]);

  async function run(label: string, fn: () => Promise<void>) {
    setBusy(label);
    setError(null);
    try {
      await fn();
      await reload();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Não foi possível concluir.");
      await reload();
    } finally {
      setBusy(null);
    }
  }

  async function send(e: React.FormEvent) {
    e.preventDefault();
    const body = text.trim();
    if (!body) return;
    await run("send", async () => {
      await sendChatMessage(reference, token, body);
      setText("");
    });
  }

  async function accept(p: ProposalView) {
    setBusy(p.id);
    setError(null);
    try {
      const res = await acceptChatProposal(reference, token, p.id);
      onAccepted(res.booking);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Não foi possível aceitar este horário.");
      await reload();
    } finally {
      setBusy(null);
    }
  }

  const title = thread?.kind === "booking" ? "Falar com a barbearia" : "O teu pedido de horário";
  const closedNote =
    thread?.status === "declined" ? "A barbearia não tem horário para este pedido. Podes fazer uma marcação normal ou enviar outro pedido."
    : thread?.status === "booked" ? "Pedido concluído: o horário ficou marcado."
    : thread && !thread.canWrite ? "Esta conversa está fechada."
    : null;

  return (
    <BottomSheet open={open} onClose={onClose} title={title} subtitle={`${barbershopName} · ${reference}`}>
      <div className="flex min-h-[320px] flex-col pb-2">
        {gone ? (
          <p role="alert" className="rounded-[12px] bg-[var(--color-surface-secondary)] p-4 text-[14px]">Esta conversa já não está disponível. Podes enviar um novo pedido.</p>
        ) : !thread ? (
          <p className="py-10 text-center text-[14px] text-[var(--color-text-secondary)]">{loadError ?? "A carregar a conversa…"}</p>
        ) : (
          <>
            <ol className="flex flex-1 flex-col gap-2.5" aria-live="polite" aria-label="Mensagens">
              {thread.messages.length === 0 ? (
                <li className="py-8 text-center text-[14px] text-[var(--color-text-secondary)]">Ainda não há mensagens. Escreve à barbearia, por exemplo para avisar de um atraso ou perguntar algo sobre a marcação.</li>
              ) : null}
              {thread.messages.map((m) => (
                <MessageBubble key={m.id} m={m} tz={tz} busy={busy} canAccept={thread.canWrite} onAccept={accept} />
              ))}
            </ol>
            <div ref={endRef} />

            {closedNote ? <p role="status" className="mt-3 rounded-[12px] bg-[var(--color-surface-secondary)] p-3 text-[13px] text-[var(--color-text-secondary)]">{closedNote}</p> : null}

            {thread.canWrite && thread.quickActions && thread.quickActions.length > 0 ? (
              <div className="mt-3 flex flex-wrap gap-2" role="group" aria-label="Avisos rápidos">
                {thread.quickActions.map((a) => (
                  <button
                    key={a}
                    type="button"
                    disabled={busy !== null}
                    onClick={() => void run(a, () => sendChatQuick(reference, token, a))}
                    className="min-h-[44px] rounded-full border border-[var(--color-border)] bg-[var(--color-surface)] px-4 text-[13px] font-semibold disabled:opacity-60"
                  >
                    {QUICK_LABEL[a] ?? a}
                  </button>
                ))}
              </div>
            ) : null}

            {error ? <p role="alert" className="mt-3 text-[13px] text-[var(--color-error)]">{error}</p> : null}

            {thread.canWrite ? (
              <form onSubmit={send} className="mt-3 flex items-end gap-2">
                <label htmlFor="chat-text" className="sr-only">Mensagem para a barbearia</label>
                <textarea
                  id="chat-text"
                  rows={1}
                  maxLength={1000}
                  value={text}
                  onChange={(e) => setText(e.target.value)}
                  placeholder="Escreve uma mensagem"
                  className="field min-h-[48px] flex-1 resize-none py-3"
                />
                <Button type="submit" size="lg" aria-label="Enviar mensagem" isLoading={busy === "send"} disabled={!text.trim()}>
                  <Send className="h-4 w-4" />
                </Button>
              </form>
            ) : null}
            <p className="mt-3 text-center text-[12px] text-[var(--color-text-secondary)]">
              Respondemos pela barbearia durante o horário de funcionamento. Para avisos em cima da hora, liga para a barbearia.
            </p>
          </>
        )}
      </div>
    </BottomSheet>
  );
}

function MessageBubble({ m, tz, busy, canAccept, onAccept }: { m: ChatMessage; tz: string; busy: string | null; canAccept: boolean; onAccept: (p: ProposalView) => void }) {
  if (m.sender === "system") {
    return <li className="self-center rounded-full bg-[var(--color-surface-secondary)] px-3 py-1.5 text-center text-[12px] text-[var(--color-text-secondary)]">{m.body}</li>;
  }
  const mine = m.sender === "customer";
  return (
    <li className={`flex max-w-[88%] flex-col gap-1.5 ${mine ? "self-end items-end" : "self-start items-start"}`}>
      <div
        className={`whitespace-pre-wrap break-words rounded-[16px] px-3.5 py-2.5 text-[14px] leading-snug ${mine ? "rounded-br-[4px] bg-[var(--color-ink)] text-[var(--color-on-ink)]" : "rounded-bl-[4px] border border-[var(--color-border)] bg-[var(--color-surface)] text-[var(--color-text)]"}`}
      >
        {m.body}
      </div>
      {m.proposals && m.proposals.length > 0 ? (
        <ul className="flex w-full flex-col gap-2" aria-label="Horários propostos">
          {m.proposals.map((p) => {
            const open = p.status === "open";
            return (
              <li key={p.id} className="rounded-[14px] border border-[var(--color-border)] bg-[var(--color-surface)] p-3">
                <p className="text-[14px] font-bold">{when(p.startsAt, tz)}</p>
                <p className="mt-0.5 text-[12px] text-[var(--color-text-secondary)]">com {p.professionalName}</p>
                {open && canAccept ? (
                  <Button size="md" fullWidth className="mt-2.5" isLoading={busy === p.id} disabled={busy !== null && busy !== p.id} onClick={() => onAccept(p)}>
                    Aceitar este horário
                  </Button>
                ) : (
                  <p className="mt-2 flex items-center gap-1.5 text-[12px] font-semibold text-[var(--color-text-secondary)]">
                    <Clock className="h-3.5 w-3.5" aria-hidden="true" />
                    {p.status === "accepted" ? "Aceite" : p.status === "withdrawn" ? "Retirado pela barbearia" : "Expirado"}
                  </p>
                )}
              </li>
            );
          })}
        </ul>
      ) : null}
      <span className="px-1 text-[11px] text-[var(--color-text-secondary)]">{mine ? "Tu" : "Barbearia"} · {clock(m.createdAt, tz)}</span>
    </li>
  );
}
