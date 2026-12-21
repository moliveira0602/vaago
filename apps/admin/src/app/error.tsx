"use client";

import { useEffect } from "react";

export default function GlobalError({
  error,
  reset,
}: {
  error: Error & { digest?: string };
  reset: () => void;
}) {
  useEffect(() => {
    console.error(error);
  }, [error]);

  return (
    <main className="mx-auto flex min-h-dvh max-w-md flex-col items-center justify-center gap-4 px-6 text-center">
      <h1 className="text-[22px] font-bold tracking-[-0.02em]">Algo correu mal</h1>
      <p className="text-[14px] text-[var(--color-text-secondary)]">
        Não foi possível carregar esta página. Tente novamente dentro de instantes.
      </p>
      <button
        type="button"
        onClick={reset}
        className="min-h-[48px] rounded-[14px] bg-[var(--color-primary)] px-6 text-[15px] font-semibold text-[var(--color-on-primary)]"
      >
        Tentar novamente
      </button>
    </main>
  );
}
