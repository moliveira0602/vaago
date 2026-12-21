import Link from "next/link";

export default function NotFound() {
  return (
    <main className="mx-auto flex min-h-dvh max-w-md flex-col items-center justify-center gap-4 px-6 text-center">
      <p className="tabular-nums text-[44px] font-bold tracking-[-0.03em]">404</p>
      <h1 className="text-[20px] font-bold">Página não encontrada</h1>
      <p className="text-[14px] text-[var(--color-text-secondary)]">
        O endereço que abriu não existe ou foi movido.
      </p>
      <Link
        href="/"
        className="flex min-h-[48px] items-center rounded-[14px] bg-[var(--color-primary)] px-6 text-[15px] font-semibold text-[var(--color-on-primary)]"
      >
        Voltar ao início
      </Link>
    </main>
  );
}
