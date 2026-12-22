"use client";

import { useState } from "react";
import { Button, VaagoLogo } from "@vaggo/ui";

/**
 * Recuperação de palavra-passe da equipa.
 * - Sem `token`: pede o e-mail e mostra sempre a mesma mensagem (não revela se a conta existe).
 * - Com `token` (ligação do e-mail, `?reset=`): pede a palavra-passe nova.
 */
export function PasswordResetForm({ token, initialEmail = "", onDone, onCancel }: {
  token?: string | null;
  initialEmail?: string;
  onDone: () => void;
  onCancel: () => void;
}) {
  const [email, setEmail] = useState(initialEmail);
  const [password, setPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const [sent, setSent] = useState(false);
  const [finished, setFinished] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function request(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    setBusy(true);
    try {
      const res = await fetch("/api/v1/auth/forgot", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ email }),
      });
      if (res.status === 429) {
        setError("Já pediste várias vezes. Tenta novamente dentro de uma hora.");
        return;
      }
      if (!res.ok) {
        const data = (await res.json().catch(() => null)) as { error?: string } | null;
        setError(data?.error ?? "Não foi possível enviar o pedido.");
        return;
      }
      setSent(true);
    } catch {
      setError("Erro de ligação ao servidor.");
    } finally {
      setBusy(false);
    }
  }

  async function confirm(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    if (password.length < 12) {
      setError("A palavra-passe deve ter pelo menos 12 caracteres.");
      return;
    }
    setBusy(true);
    try {
      const res = await fetch("/api/v1/auth/reset", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ token, password }),
      });
      if (!res.ok) {
        const data = (await res.json().catch(() => null)) as { error?: string } | null;
        setError(data?.error ?? "Não foi possível redefinir a palavra-passe.");
        return;
      }
      setPassword("");
      setFinished(true);
    } catch {
      setError("Erro de ligação ao servidor.");
    } finally {
      setBusy(false);
    }
  }

  return (
    <main className="mx-auto flex min-h-dvh max-w-md flex-col justify-center px-6 py-10">
      <div className="mb-6">
        <VaagoLogo height={40} />
        <h1 className="mt-8 text-[28px] font-bold leading-tight tracking-[-0.03em]">
          {token ? "Escolhe a nova palavra-passe" : "Recuperar a palavra-passe"}
        </h1>
        <p className="mt-1.5 text-[15px] text-[var(--color-text-secondary)]">
          {token
            ? "Usa pelo menos 12 caracteres. Vais ter de entrar outra vez em todos os dispositivos."
            : "Indica o e-mail da tua conta e enviamos-te uma ligação para escolheres uma nova."}
        </p>
      </div>
      <div className="rounded-[24px] bg-[var(--color-surface)] p-6 shadow-[var(--shadow-md)]">
        {finished ? (
          <div className="space-y-4" role="status">
            <p className="text-[15px]">Palavra-passe alterada. Já podes entrar com a nova.</p>
            <Button type="button" fullWidth size="lg" onClick={onDone}>Entrar</Button>
          </div>
        ) : sent ? (
          <div className="space-y-4" role="status">
            <p className="text-[15px]">
              Se existir uma conta com esse e-mail, enviámos-te uma ligação. Vale 1 hora. Se não chegar em alguns minutos, vê o spam.
            </p>
            <Button type="button" variant="secondary" fullWidth size="lg" onClick={onCancel}>Voltar ao início de sessão</Button>
          </div>
        ) : token ? (
          <form onSubmit={confirm} className="space-y-4">
            <div>
              <label htmlFor="reset-password" className="field-label">Nova palavra-passe</label>
              <input id="reset-password" type="password" required minLength={12} maxLength={128} autoComplete="new-password" value={password} onChange={(e) => setPassword(e.target.value)} className="field" />
            </div>
            {error ? <p role="alert" className="text-[13px] text-[var(--color-error)]">{error}</p> : null}
            <Button type="submit" fullWidth size="lg" isLoading={busy}>Guardar palavra-passe</Button>
          </form>
        ) : (
          <form onSubmit={request} className="space-y-4">
            <div>
              <label htmlFor="reset-email" className="field-label">E-mail</label>
              <input id="reset-email" type="email" required autoComplete="username" value={email} onChange={(e) => setEmail(e.target.value)} className="field" />
            </div>
            {error ? <p role="alert" className="text-[13px] text-[var(--color-error)]">{error}</p> : null}
            <Button type="submit" fullWidth size="lg" isLoading={busy}>Enviar ligação</Button>
          </form>
        )}
        {!finished && !sent ? (
          <button type="button" onClick={onCancel} className="mt-4 min-h-[44px] w-full text-center text-[14px] font-semibold underline">
            Voltar ao início de sessão
          </button>
        ) : null}
      </div>
    </main>
  );
}
