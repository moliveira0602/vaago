"use client";

import { useEffect, useState } from "react";
import { Button } from "@vaggo/ui";
import { formatDayTime, type PendingBooking } from "./domain";

interface Props {
  items: PendingBooking[];
  count: number;
  timezone: string;
  /** Só dono e gerente aceitam ou recusam; o barbeiro vê o que está por confirmar. */
  canDecide: boolean;
  busyId: string | null;
  onAccept: (id: string) => void;
  onDecline: (id: string) => void;
  onOpen: (booking: PendingBooking) => void;
}

/** Marcações à espera de confirmação, de todos os dias: a barbearia vê-as sem ter de procurar no calendário. */
export function PendingBookings({ items, count, timezone, canDecide, busyId, onAccept, onDecline, onOpen }: Props) {
  // Recusar avisa o cliente e não se desfaz: pede um segundo toque.
  const [confirming, setConfirming] = useState<string | null>(null);
  useEffect(() => {
    if (!confirming) return;
    const t = window.setTimeout(() => setConfirming(null), 4000);
    return () => window.clearTimeout(t);
  }, [confirming]);

  if (count === 0) return null;
  return (
    <section aria-label="Marcações por confirmar" className="rounded-[20px] border border-[var(--color-warning,#b7791f)]/40 bg-[var(--color-surface)] p-4 shadow-[var(--shadow-sm)]">
      <h2 className="text-[16px] font-bold">
        {count === 1 ? "1 marcação por confirmar" : `${count} marcações por confirmar`}
      </h2>
      <p className="mt-0.5 text-[13px] text-[var(--color-text-secondary)]">
        {canDecide ? "O cliente só recebe a confirmação depois de aceitares." : "Aguardam confirmação da gestão."}
      </p>
      <ul className="mt-3 space-y-3">
        {items.map((b) => {
          const busy = busyId === b.id;
          return (
            <li key={b.id} className="rounded-[16px] bg-[var(--color-surface-secondary)] p-3">
              <button type="button" onClick={() => onOpen(b)} className="block w-full text-left">
                <span className="block text-[15px] font-semibold">{b.customerName}</span>
                <span className="block text-[13px] text-[var(--color-text-secondary)]">
                  {formatDayTime(b.startsAt, timezone)} · {b.services.join(", ") || "Serviço"} · {b.professionalName}
                </span>
              </button>
              {canDecide ? (
                <div className="mt-2 flex gap-2">
                  <Button size="md" variant="primary" isLoading={busy && confirming !== b.id} disabled={busy} onClick={() => { setConfirming(null); onAccept(b.id); }}>
                    Confirmar
                  </Button>
                  <Button
                    size="md"
                    variant={confirming === b.id ? "danger" : "secondary"}
                    disabled={busy}
                    onClick={() => {
                      if (confirming === b.id) { setConfirming(null); onDecline(b.id); }
                      else setConfirming(b.id);
                    }}
                  >
                    {confirming === b.id ? "Toca para recusar" : "Recusar"}
                  </Button>
                </div>
              ) : null}
            </li>
          );
        })}
      </ul>
      {count > items.length ? <p className="mt-2 text-[12px] text-[var(--color-text-secondary)]">A mostrar as {items.length} primeiras.</p> : null}
    </section>
  );
}

interface AlertProps {
  count: number;
  customerName: string;
  when: string;
  onView: () => void;
  onDismiss: () => void;
}

/** Aviso dentro da app quando chega uma marcação nova: não depende de push nem de e-mail. */
export function NewBookingBanner({ count, customerName, when, onView, onDismiss }: AlertProps) {
  return (
    <div role="alert" className="pointer-events-none fixed inset-x-0 top-0 z-50 px-4 pt-[max(12px,env(safe-area-inset-top))]">
      <div className="pointer-events-auto mx-auto flex max-w-md items-center gap-3 rounded-[18px] bg-[var(--color-ink)] p-3 text-[var(--color-on-ink)] shadow-[0_12px_32px_rgba(20,44,36,0.35)]">
        <span aria-hidden="true" className="h-2.5 w-2.5 flex-none animate-pulse rounded-full bg-[var(--color-accent)]" />
        <div className="min-w-0 flex-1">
          <p className="truncate text-[14px] font-bold">{count > 1 ? `${count} marcações novas` : "Nova marcação"}</p>
          <p className="truncate text-[13px] opacity-80">{count > 1 ? "Há marcações por confirmar." : `${customerName} · ${when}`}</p>
        </div>
        <button type="button" onClick={onView} className="min-h-[40px] flex-none rounded-full bg-[var(--color-accent)] px-4 text-[13px] font-bold text-[var(--color-on-accent)]">Ver</button>
        <button type="button" onClick={onDismiss} aria-label="Fechar aviso" className="min-h-[40px] min-w-[40px] flex-none rounded-full text-[18px] opacity-70">×</button>
      </div>
    </div>
  );
}
