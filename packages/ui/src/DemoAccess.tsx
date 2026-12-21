"use client";

import { useEffect, useState } from "react";
import { Button } from "./Button";

export interface DemoAccessProps<U> {
  /** "business" entra na gestão da barbearia de demonstração; "admin" na consola (só leitura). */
  kind: "business" | "admin";
  onLoggedIn: (user: U) => void;
}

/**
 * Botão "Entrar na demonstração": aparece só se a API tiver o modo demo ligado.
 * Não pede dados nem cria conta; abre sessão numa conta de demonstração.
 */
export function DemoAccess<U>({ kind, onLoggedIn }: DemoAccessProps<U>) {
  const [enabled, setEnabled] = useState(false);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    let alive = true;
    fetch("/api/v1/auth/demo", { cache: "no-store" })
      .then((r) => (r.ok ? r.json() : { enabled: false }))
      .then((d: { enabled?: boolean }) => alive && setEnabled(Boolean(d.enabled)))
      .catch(() => undefined);
    return () => {
      alive = false;
    };
  }, []);

  if (!enabled) return null;

  async function enter() {
    setError(null);
    setLoading(true);
    try {
      const res = await fetch("/api/v1/auth/demo", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ kind }),
      });
      if (res.status === 429) {
        setError("Demasiadas entradas seguidas. Tente novamente dentro de alguns minutos.");
        return;
      }
      if (!res.ok) {
        setError("A demonstração não está disponível neste momento.");
        return;
      }
      onLoggedIn((await res.json()) as U);
    } catch {
      setError("Não foi possível ligar ao servidor.");
    } finally {
      setLoading(false);
    }
  }

  return (
    <div className="mt-6">
      <div className="flex items-center gap-3 text-[12px] font-semibold text-[var(--color-text-secondary)]">
        <span className="h-px flex-1 bg-[var(--color-border)]" />
        ou
        <span className="h-px flex-1 bg-[var(--color-border)]" />
      </div>
      <Button type="button" variant="accent" fullWidth isLoading={loading} onClick={() => void enter()} className="mt-4">
        Entrar na demonstração
      </Button>
      <p className="mt-3 text-center text-[13px] text-[var(--color-text-secondary)]">
        {kind === "admin"
          ? "Sem conta nem palavra-passe. Acesso só de leitura a dados fictícios."
          : "Sem conta nem palavra-passe. Pode explorar e experimentar com dados fictícios."}
      </p>
      {error ? (
        <p role="alert" className="mt-3 text-center text-[13px] text-[var(--color-error)]">
          {error}
        </p>
      ) : null}
    </div>
  );
}
