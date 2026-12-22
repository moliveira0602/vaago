import type { ShopStatus } from "@vaggo/types";

/** Aviso da barbearia aos clientes: «Aberta» ou «Fechada» com uma nota curta. Só informa; as marcações seguem os horários. */
export function ShopStatusBanner({ status }: { status?: ShopStatus | undefined }) {
  if (!status || (status.mode !== "open" && status.mode !== "closed")) return null;
  const closed = status.mode === "closed";
  return (
    <div className="mx-auto max-w-lg px-4 pt-3">
      <p
        role="status"
        className={`flex items-start gap-2.5 rounded-[14px] border px-3.5 py-3 text-[14px] leading-snug ${
          closed
            ? "border-[var(--color-danger,#b3261e)]/35 bg-[var(--color-surface)] text-[var(--color-text)]"
            : "border-[var(--color-success,#1f8a4c)]/35 bg-[var(--color-surface)] text-[var(--color-text)]"
        }`}
      >
        <span aria-hidden="true" className={`mt-[6px] h-2.5 w-2.5 flex-none rounded-full ${closed ? "bg-[var(--color-danger,#b3261e)]" : "bg-[var(--color-success,#1f8a4c)]"}`} />
        <span>
          <b className="font-bold">{closed ? "Fechada" : "Aberta"}</b>
          {status.message ? <> · {status.message}</> : null}
        </span>
      </p>
    </div>
  );
}
