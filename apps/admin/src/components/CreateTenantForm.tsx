"use client";

import { useState } from "react";
import { Button } from "@vaggo/ui";
import { api } from "../lib/api";

const FIELD = "mt-1 min-h-[44px] w-full rounded-[12px] border border-[var(--color-border)] bg-[var(--color-surface)] px-3 text-[14px]";

function slugify(name: string): string {
  return name.normalize("NFD").replace(/[\u0300-\u036f]/g, "").toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "").slice(0, 60);
}

export function CreateTenantForm({ onCreated, onCancel }: { onCreated: (id: string) => void; onCancel: () => void }) {
  const [name, setName] = useState("");
  const [slug, setSlug] = useState("");
  const [slugTouched, setSlugTouched] = useState(false);
  const [city, setCity] = useState("");
  const [address, setAddress] = useState("");
  const [phone, setPhone] = useState("");
  const [domain, setDomain] = useState("");
  const [ownerName, setOwnerName] = useState("");
  const [ownerEmail, setOwnerEmail] = useState("");
  const [ownerPassword, setOwnerPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError(null);
    try {
      const created = await api<{ id: string }>("/admin/tenants", {
        method: "POST",
        body: { name, slug, city, address, phone, domains: domain ? [domain] : [], ownerName, ownerEmail, ownerPassword },
      });
      onCreated(created.id);
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setBusy(false);
    }
  }

  return (
    <form onSubmit={submit} className="space-y-4 rounded-[20px] bg-[var(--color-surface)] p-5 shadow-[var(--shadow-sm)]">
      <h2 className="text-[17px] font-bold">Nova barbearia</h2>
      <div className="grid gap-3 sm:grid-cols-2">
        <label className="block text-[13px] font-semibold">Nome
          <input required maxLength={120} className={FIELD} value={name} onChange={(e) => { setName(e.target.value); if (!slugTouched) setSlug(slugify(e.target.value)); }} />
        </label>
        <label className="block text-[13px] font-semibold">Identificador
          <input required className={FIELD} value={slug} onChange={(e) => { setSlugTouched(true); setSlug(e.target.value.toLowerCase()); }} />
        </label>
        <label className="block text-[13px] font-semibold">Cidade
          <input className={FIELD} value={city} onChange={(e) => setCity(e.target.value)} />
        </label>
        <label className="block text-[13px] font-semibold">Morada
          <input className={FIELD} value={address} onChange={(e) => setAddress(e.target.value)} />
        </label>
        <label className="block text-[13px] font-semibold">Telefone
          <input type="tel" className={FIELD} value={phone} onChange={(e) => setPhone(e.target.value)} placeholder="+351…" />
        </label>
        <label className="block text-[13px] font-semibold">Domínio da app do cliente
          <input className={FIELD} value={domain} onChange={(e) => setDomain(e.target.value)} placeholder="reservas.barbearia.pt" />
        </label>
      </div>
      <fieldset className="space-y-3 rounded-[16px] border border-[var(--color-border)] p-4">
        <legend className="px-1 text-[13px] font-semibold">Dono da barbearia (acesso à gestão)</legend>
        <div className="grid gap-3 sm:grid-cols-3">
          <label className="block text-[13px] font-semibold">Nome
            <input className={FIELD} value={ownerName} onChange={(e) => setOwnerName(e.target.value)} />
          </label>
          <label className="block text-[13px] font-semibold">E-mail
            <input type="email" required className={FIELD} value={ownerEmail} onChange={(e) => setOwnerEmail(e.target.value)} />
          </label>
          <label className="block text-[13px] font-semibold">Palavra-passe inicial
            <input type="password" required minLength={12} autoComplete="new-password" className={FIELD} value={ownerPassword} onChange={(e) => setOwnerPassword(e.target.value)} />
          </label>
        </div>
        <p className="text-[12px] text-[var(--color-text-secondary)]">Mínimo de 12 caracteres. Envie-a ao dono por um canal seguro; ele pode alterá-la na gestão.</p>
      </fieldset>
      {error ? <p role="alert" className="text-[14px] text-[var(--color-error)]">{error}</p> : null}
      <div className="flex gap-2">
        <Button type="submit" isLoading={busy}>Criar barbearia</Button>
        <Button type="button" variant="ghost" onClick={onCancel}>Cancelar</Button>
      </div>
    </form>
  );
}
