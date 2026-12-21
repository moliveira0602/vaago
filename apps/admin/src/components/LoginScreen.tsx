"use client";

import { useState } from "react";
import { Button, InstallApp, VaagoLogo } from "@vaggo/ui";
import type { AuthUser } from "@vaggo/types";
import { ApiError, api } from "../lib/api";

export function LoginScreen({ onLoggedIn }: { onLoggedIn: (user: AuthUser) => void }) {
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [loading, setLoading] = useState(false);

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    setLoading(true);
    try {
      const user = await api<AuthUser>("/auth/login", { method: "POST", body: { email, password } });
      if (!user.isSuperadmin) {
        // Sessão válida mas sem permissões de consola: termina-a de imediato.
        await api("/auth/logout", { method: "POST" }).catch(() => undefined);
        setError("Esta conta não tem acesso à consola de administração.");
        return;
      }
      setPassword("");
      onLoggedIn(user);
    } catch (err) {
      if (err instanceof ApiError && err.status === 429) setError(err.message);
      else if (err instanceof ApiError && err.status === 401) setError("Credenciais inválidas.");
      else setError("Não foi possível ligar ao servidor.");
    } finally {
      setLoading(false);
    }
  }

  return (
    <main className="mx-auto flex min-h-dvh max-w-sm flex-col justify-center px-6">
      <div className="mb-8">
        <VaagoLogo height={36} />
        <h1 className="mt-8 text-[24px] font-bold tracking-[-0.02em]">Consola de administração</h1>
        <p className="mt-1 text-[14px] text-[var(--color-text-secondary)]">Acesso restrito à equipa da plataforma.</p>
      </div>
      <form onSubmit={submit} className="space-y-4">
        <div>
          <label htmlFor="admin-email" className="field-label">E-mail</label>
          <input
            id="admin-email"
            type="email"
            required
            autoComplete="username"
            value={email}
            onChange={(e) => setEmail(e.target.value)}
            className="field"
          />
        </div>
        <div>
          <label htmlFor="admin-password" className="field-label">Palavra-passe</label>
          <input
            id="admin-password"
            type="password"
            required
            autoComplete="current-password"
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            className="field"
          />
        </div>
        {error ? (
          <p role="alert" className="rounded-[12px] border border-[var(--color-error)]/30 bg-[var(--color-error)]/10 p-3 text-[13px] text-[var(--color-error)]">
            {error}
          </p>
        ) : null}
        <Button type="submit" fullWidth isLoading={loading}>Entrar</Button>
      </form>
      <InstallApp className="mt-4" title="Adicionar Superadmin ao ecrã" hint="Abre como uma app" />
    </main>
  );
}
