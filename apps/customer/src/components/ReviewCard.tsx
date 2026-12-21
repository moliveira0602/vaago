"use client";

import { useState } from "react";
import { CheckCircle2, Star } from "lucide-react";
import { Button } from "@vaggo/ui";
import { submitReview, type ReviewInfo } from "../lib/api";

const LABELS = ["", "Muito mau", "Fraco", "Razoável", "Bom", "Excelente"];

/** Avaliação da marcação concluída: estrelas e comentário opcional. Só aparece depois do atendimento. */
export function ReviewCard({ referenceCode, token, existing }: { referenceCode: string; token: string; existing?: ReviewInfo | undefined }) {
  const [done, setDone] = useState<ReviewInfo | null>(existing ?? null);
  const [rating, setRating] = useState(0);
  const [comment, setComment] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  if (done) {
    return (
      <section aria-label="A sua avaliação" className="mt-5 rounded-[20px] bg-[var(--color-surface)] p-5 text-center shadow-[var(--shadow-sm)]">
        <CheckCircle2 className="mx-auto h-7 w-7 text-[var(--color-primary)]" aria-hidden="true" />
        <p className="mt-2 text-[16px] font-semibold text-[var(--color-text-primary)]">Obrigado pela sua avaliação</p>
        <p className="mt-1 text-[13px] text-[var(--color-text-secondary)]">{"★".repeat(done.rating)}{"☆".repeat(5 - done.rating)}{done.comment ? ` · “${done.comment}”` : ""}</p>
      </section>
    );
  }

  async function send() {
    if (rating < 1) return;
    setBusy(true);
    setError(null);
    try {
      await submitReview(referenceCode, token, rating, comment.trim());
      setDone({ rating, comment: comment.trim(), createdAt: new Date().toISOString() });
    } catch (e) {
      setError(e instanceof Error ? e.message : "Não foi possível enviar a avaliação.");
    } finally {
      setBusy(false);
    }
  }

  return (
    <section aria-label="Avaliar o atendimento" className="mt-5 rounded-[20px] bg-[var(--color-surface)] p-5 text-[var(--color-text-primary)] shadow-[var(--shadow-sm)]">
      <p className="text-[16px] font-semibold">Como correu?</p>
      <p className="mt-1 text-[13px] text-[var(--color-text-secondary)]">A sua opinião ajuda a barbearia e os próximos clientes.</p>
      <div role="radiogroup" aria-label="Nota de 1 a 5" className="mt-3 flex gap-1">
        {[1, 2, 3, 4, 5].map((n) => (
          <button
            key={n}
            type="button"
            role="radio"
            aria-checked={rating === n}
            aria-label={`${n} ${n === 1 ? "estrela" : "estrelas"}`}
            onClick={() => setRating(n)}
            className="flex h-11 w-11 items-center justify-center rounded-full text-[var(--color-primary)] active:scale-95"
          >
            <Star width={30} height={30} strokeWidth={1.8} fill={n <= rating ? "currentColor" : "none"} aria-hidden="true" />
          </button>
        ))}
      </div>
      {rating > 0 ? <p className="mt-1 text-[13px] font-semibold">{LABELS[rating]}</p> : null}
      <label className="mt-3 block text-[13px] font-semibold">
        Comentário (opcional)
        <textarea
          value={comment}
          onChange={(e) => setComment(e.target.value)}
          maxLength={500}
          rows={3}
          className="mt-1 w-full resize-none rounded-[12px] border border-[var(--color-border)] bg-[var(--color-background)] p-3 text-[var(--color-text-primary)]"
        />
      </label>
      {error ? <p role="alert" className="mt-2 text-[13px] text-[var(--color-error)]">{error}</p> : null}
      <Button fullWidth variant="accent" className="mt-3" disabled={rating < 1} isLoading={busy} onClick={() => void send()}>
        Enviar avaliação
      </Button>
    </section>
  );
}
