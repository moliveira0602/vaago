"use client";

import { useEffect, useRef, useState } from "react";
import { Button, VaagoLogo } from "@vaggo/ui";
import type { AuthUser } from "@vaggo/types";

function slugify(name: string) {
  return name
    .normalize("NFD")
    .replace(/[\u0300-\u036f]/g, "")
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, 40);
}

type Availability = { state: "idle" | "checking" | "ok" | "taken" | "invalid"; reason?: string };

/** Registo autónomo da barbearia. Só aparece quando o Superadmin liga a funcionalidade "self_signup". */
export function SignupForm({ onDone, onCancel }: { onDone: (user: AuthUser) => void; onCancel: () => void }) {
  const [name, setName] = useState("");
  const [slug, setSlug] = useState("");
  const [slugTouched, setSlugTouched] = useState(false);
  const [ownerName, setOwnerName] = useState("");
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [accept, setAccept] = useState(false);
  const [website, setWebsite] = useState(""); // campo-isco
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [avail, setAvail] = useState<Availability>({ state: "idle" });
  const seq = useRef(0);

  const domain = typeof window === "undefined" ? "vaago.online" : window.location.host.replace(/^app\./, "");

  useEffect(() => {
    if (!slugTouched) setSlug(slugify(name));
  }, [name, slugTouched]);

  useEffect(() => {
    if (slug.length < 3) {
      setAvail({ state: "idle" });
      return;
    }
    const mine = ++seq.current;
    setAvail({ state: "checking" });
    const timer = window.setTimeout(async () => {
      try {
        const res = await fetch(`/api/v1/public/signup/available?slug=${encodeURIComponent(slug)}`, { cache: "no-store" });
        if (mine !== seq.current) return;
        if (!res.ok) return setAvail({ state: "idle" });
        const data = (await res.json()) as { available: boolean; reason?: string };
        const reason = data.reason ?? "endereço indisponível";
        setAvail(data.available ? { state: "ok" } : { state: reason.includes("em uso") ? "taken" : "invalid", reason });
      } catch {
        if (mine === seq.current) setAvail({ state: "idle" });
      }
    }, 400);
    return () => window.clearTimeout(timer);
  }, [slug]);

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    setBusy(true);
    try {
      const res = await fetch("/api/v1/public/signup", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ name, slug, ownerName, email, password, acceptTerms: accept, website }),
      });
      if (!res.ok) {
        const body = (await res.json().catch(() => ({}))) as { error?: string };
        setError(body.error ? body.error.charAt(0).toUpperCase() + body.error.slice(1) + "." : "Não foi possível criar a conta.");
        return;
      }
      const me = await fetch("/api/v1/auth/me", { cache: "no-store" });
      if (!me.ok) {
        setError("Conta criada. Entra com o teu e-mail e palavra-passe.");
        onCancel();
        return;
      }
      onDone((await me.json()) as AuthUser);
    } catch {
      setError("Erro de ligação ao servidor.");
    } finally {
      setBusy(false);
    }
  }

  const field = "field";
  return (
    <main className="mx-auto flex min-h-dvh max-w-md flex-col justify-center px-6 py-10">
      <div className="mb-6">
        <VaagoLogo height={40} />
        <h1 className="mt-8 text-[28px] font-bold leading-tight tracking-[-0.03em]">Cria a tua barbearia na Vaago</h1>
        <p className="mt-1.5 text-[15px] text-[var(--color-text-secondary)]">7 dias de experimentação gratuita, sem fidelização e sem comissões. Não precisas de cartão.</p>
      </div>
      <div className="rounded-[24px] bg-[var(--color-surface)] p-6 shadow-[var(--shadow-md)]">
        <form onSubmit={submit} className="space-y-4">
          <div>
            <label htmlFor="su-name" className="field-label">Nome da barbearia</label>
            <input id="su-name" required minLength={2} maxLength={120} autoComplete="organization" value={name} onChange={(e) => setName(e.target.value)} className={field} />
          </div>
          <div>
            <label htmlFor="su-slug" className="field-label">Endereço da tua página</label>
            <input id="su-slug" required minLength={3} maxLength={63} autoCapitalize="none" spellCheck={false} aria-describedby="su-slug-hint" value={slug} onChange={(e) => { setSlugTouched(true); setSlug(e.target.value.toLowerCase()); }} className={field} />
            <p id="su-slug-hint" className="mt-1 text-[12px] text-[var(--color-text-secondary)]" aria-live="polite">
              {domain}/b/{slug || "o-teu-nome"}
              {avail.state === "checking" ? " · a verificar…" : ""}
              {avail.state === "ok" ? " · disponível" : ""}
              {avail.state === "taken" || avail.state === "invalid" ? ` · ${avail.reason}` : ""}
            </p>
          </div>
          <div>
            <label htmlFor="su-owner" className="field-label">O teu nome</label>
            <input id="su-owner" required minLength={2} maxLength={120} autoComplete="name" value={ownerName} onChange={(e) => setOwnerName(e.target.value)} className={field} />
          </div>
          <div>
            <label htmlFor="su-email" className="field-label">E-mail</label>
            <input id="su-email" type="email" required autoComplete="email" value={email} onChange={(e) => setEmail(e.target.value)} className={field} />
          </div>
          <div>
            <label htmlFor="su-password" className="field-label">Palavra-passe</label>
            <input id="su-password" type="password" required minLength={12} autoComplete="new-password" aria-describedby="su-pw-hint" value={password} onChange={(e) => setPassword(e.target.value)} className={field} />
            <p id="su-pw-hint" className="mt-1 text-[12px] text-[var(--color-text-secondary)]">Pelo menos 12 caracteres.</p>
          </div>
          {/* Campo-isco: escondido das pessoas e dos leitores de ecrã; os robôs costumam preenchê-lo. */}
          <div aria-hidden="true" style={{ position: "absolute", left: "-10000px", width: 1, height: 1, overflow: "hidden" }}>
            <label>Website<input tabIndex={-1} autoComplete="off" value={website} onChange={(e) => setWebsite(e.target.value)} /></label>
          </div>
          <label className="flex min-h-[44px] items-start gap-3 text-[13px]">
            <input type="checkbox" required className="mt-1" checked={accept} onChange={(e) => setAccept(e.target.checked)} />
            <span>
              Li e aceito os <a className="underline" href={`https://${domain}/termos`} target="_blank" rel="noopener noreferrer">Termos de Utilização</a> e a{" "}
              <a className="underline" href={`https://${domain}/privacidade`} target="_blank" rel="noopener noreferrer">Política de Privacidade</a>.
            </span>
          </label>
          {error ? <p role="alert" className="text-[13px] text-[var(--color-error)]">{error}</p> : null}
          <Button type="submit" fullWidth size="lg" isLoading={busy} disabled={avail.state === "taken" || avail.state === "invalid"}>Criar conta</Button>
        </form>
        <button type="button" onClick={onCancel} className="mt-4 min-h-[44px] w-full text-center text-[14px] font-semibold underline">Já tenho conta. Entrar</button>
      </div>
    </main>
  );
}
