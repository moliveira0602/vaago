"use client";

import { useState } from "react";
import { BottomSheet, Button } from "@vaggo/ui";
import type { ServiceItem } from "@vaggo/types";
import { createTimeRequest, type TimeRequestPayload } from "../lib/api";

type Part = TimeRequestPayload["preferredPart"];

const PARTS: Array<{ id: Part; label: string }> = [
  { id: "any", label: "Qualquer hora" },
  { id: "morning", label: "De manhã" },
  { id: "afternoon", label: "À tarde" },
  { id: "evening", label: "Ao fim do dia" },
];

interface Props {
  open: boolean;
  onClose: () => void;
  services: ServiceItem[];
  /** Serviços já escolhidos no fluxo de marcação, para não pedir duas vezes. */
  initialServiceIds: string[];
  today: string;
  barbershopName: string;
  onCreated: (result: { referenceCode: string; accessToken: string }) => void;
}

/** «Pedir horário»: o cliente diz o que quer e quando prefere; a barbearia responde com horários para aceitar com um toque. */
export function RequestSheet({ open, onClose, services, initialServiceIds, today, barbershopName, onCreated }: Props) {
  const [serviceIds, setServiceIds] = useState<string[]>(initialServiceIds);
  const [date, setDate] = useState("");
  const [part, setPart] = useState<Part>("any");
  const [note, setNote] = useState("");
  const [name, setName] = useState("");
  const [phone, setPhone] = useState("+351");
  const [email, setEmail] = useState("");
  const [website, setWebsite] = useState(""); // campo-isco: as pessoas não o veem nem preenchem
  const [error, setError] = useState<string | null>(null);
  const [sending, setSending] = useState(false);

  function toggle(id: string) {
    setServiceIds((prev) => (prev.includes(id) ? prev.filter((x) => x !== id) : prev.length >= 5 ? prev : [...prev, id]));
  }

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    if (serviceIds.length === 0) {
      setError("Escolhe o que queres marcar.");
      return;
    }
    if (!date && part === "any" && !note.trim()) {
      setError("Diz-nos quando preferes ou escreve uma nota.");
      return;
    }
    if (!navigator.onLine) {
      setError("Sem ligação à internet. Volta a tentar quando tiveres rede.");
      return;
    }
    setSending(true);
    try {
      const res = await createTimeRequest({
        serviceIds,
        ...(date ? { preferredDate: date } : {}),
        preferredPart: part,
        note: note.trim(),
        customerName: name.trim(),
        customerPhone: phone.trim(),
        customerEmail: email.trim(),
        website,
      });
      onCreated({ referenceCode: res.referenceCode, accessToken: res.accessToken });
    } catch (err) {
      setError(err instanceof Error ? err.message : "Não foi possível enviar o pedido.");
    } finally {
      setSending(false);
    }
  }

  return (
    <BottomSheet open={open} onClose={onClose} title="Pedir horário" subtitle={`Diz à ${barbershopName} o que precisas. Respondem com horários para aceitares com um toque.`}>
      <form onSubmit={submit} className="space-y-5 pb-3" aria-label="Pedido de horário">
        <fieldset>
          <legend className="field-label">O que queres marcar?</legend>
          <div className="mt-2 flex flex-wrap gap-2">
            {services.map((s) => {
              const on = serviceIds.includes(s.id);
              return (
                <button
                  key={s.id}
                  type="button"
                  aria-pressed={on}
                  onClick={() => toggle(s.id)}
                  className={`min-h-[44px] rounded-full border px-4 text-[14px] font-semibold transition-colors ${on ? "border-[var(--color-primary)] bg-[var(--color-primary)] text-[var(--color-on-primary)]" : "border-[var(--color-border)] bg-[var(--color-surface)] text-[var(--color-text)]"}`}
                >
                  {s.name}
                </button>
              );
            })}
          </div>
        </fieldset>

        <div>
          <label htmlFor="req-date" className="field-label">
            Dia preferido <span className="font-normal text-[var(--color-text-secondary)]">(opcional)</span>
          </label>
          <input id="req-date" type="date" min={today} value={date} onChange={(e) => setDate(e.target.value)} className="field" />
        </div>

        <fieldset>
          <legend className="field-label">Altura do dia</legend>
          <div className="mt-2 flex flex-wrap gap-2">
            {PARTS.map((p) => (
              <button
                key={p.id}
                type="button"
                aria-pressed={part === p.id}
                onClick={() => setPart(p.id)}
                className={`min-h-[44px] rounded-full border px-4 text-[14px] font-semibold transition-colors ${part === p.id ? "border-[var(--color-primary)] bg-[var(--color-primary)] text-[var(--color-on-primary)]" : "border-[var(--color-border)] bg-[var(--color-surface)] text-[var(--color-text)]"}`}
              >
                {p.label}
              </button>
            ))}
          </div>
        </fieldset>

        <div>
          <label htmlFor="req-note" className="field-label">
            Nota <span className="font-normal text-[var(--color-text-secondary)]">(opcional)</span>
          </label>
          <textarea id="req-note" rows={3} maxLength={500} value={note} onChange={(e) => setNote(e.target.value)} placeholder="Ex.: só posso depois das 18h, ou quero cortar com o Rui." className="field min-h-[88px] py-3" />
        </div>

        <div className="space-y-4 border-t border-[var(--color-border)] pt-5">
          <div>
            <label htmlFor="req-name" className="field-label">Nome</label>
            <input id="req-name" type="text" required autoComplete="name" value={name} onChange={(e) => setName(e.target.value)} placeholder="O teu nome" className="field" />
          </div>
          <div>
            <label htmlFor="req-phone" className="field-label">Telemóvel</label>
            <input id="req-phone" type="tel" inputMode="tel" required autoComplete="tel" value={phone} onChange={(e) => setPhone(e.target.value)} placeholder="+351912345678" className="field tabular-nums" />
          </div>
          <div>
            <label htmlFor="req-email" className="field-label">
              E-mail <span className="font-normal text-[var(--color-text-secondary)]">(recomendado)</span>
            </label>
            <input id="req-email" type="email" autoComplete="email" value={email} onChange={(e) => setEmail(e.target.value)} placeholder="nome@exemplo.pt" className="field" />
            <p className="mt-1.5 text-[12px] text-[var(--color-text-secondary)]">Enviamos-te aqui o link para voltares a esta conversa e veres a resposta.</p>
          </div>
          {/* Campo-isco para robôs: escondido de pessoas e de leitores de ecrã. */}
          <div aria-hidden="true" style={{ position: "absolute", left: "-10000px", width: 1, height: 1, overflow: "hidden" }}>
            <label>
              Website
              <input type="text" tabIndex={-1} autoComplete="off" value={website} onChange={(e) => setWebsite(e.target.value)} />
            </label>
          </div>
        </div>

        {error ? (
          <div role="alert" className="rounded-[12px] border border-[var(--color-error)]/30 bg-[var(--color-error)]/10 p-3 text-[13px] text-[var(--color-error)]">{error}</div>
        ) : null}

        <Button type="submit" fullWidth size="lg" isLoading={sending}>Enviar pedido</Button>
        <p className="text-center text-[12px] text-[var(--color-text-secondary)]">
          Ainda não é uma marcação: só fica marcada quando aceitares um horário proposto. Os teus dados servem só para esta conversa.
        </p>
      </form>
    </BottomSheet>
  );
}
