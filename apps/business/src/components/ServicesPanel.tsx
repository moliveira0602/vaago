"use client";

import { useCallback, useEffect, useState } from "react";
import { BottomSheet, Button, EmptyState, PhotoUploader } from "@vaggo/ui";
import { formatCurrency, formatDurationMinutes } from "@vaggo/config";

interface Professional {
  id: string;
  name: string;
}

interface Service {
  id: string;
  name: string;
  description: string | null;
  durationMinutes: number;
  bufferBeforeMinutes: number;
  bufferAfterMinutes: number;
  priceCents: number;
  isActive: boolean;
  professionalIds: string[];
  imageUrl?: string | null;
}

interface ServiceForm {
  name: string;
  description: string;
  durationMinutes: string;
  bufferBeforeMinutes: string;
  bufferAfterMinutes: string;
  price: string;
  isActive: boolean;
  professionalIds: string[];
}

const emptyForm: ServiceForm = {
  name: "", description: "", durationMinutes: "30", bufferBeforeMinutes: "0",
  bufferAfterMinutes: "0", price: "", isActive: true, professionalIds: [],
};

function centsToInput(cents: number): string {
  return `${Math.floor(cents / 100)},${String(cents % 100).padStart(2, "0")}`;
}

function inputToCents(value: string): number | null {
  const match = /^(\d{1,6})(?:[,.](\d{1,2}))?$/.exec(value.trim());
  if (!match) return null;
  return Number(match[1]) * 100 + Number((match[2] ?? "").padEnd(2, "0"));
}

const fieldClass = "mt-1 min-h-[48px] w-full rounded-[12px] border border-[var(--color-border)] bg-[var(--color-surface)] px-3 text-[15px] outline-none focus:border-[var(--color-primary)]";

export function ServicesPanel({ professionals }: { professionals: Professional[] }) {
  const [services, setServices] = useState<Service[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [editing, setEditing] = useState<Service | "new" | null>(null);
  const [form, setForm] = useState<ServiceForm>(emptyForm);
  const [saving, setSaving] = useState(false);
  const [photoBusy, setPhotoBusy] = useState(false);
  const [photoError, setPhotoError] = useState<string | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const res = await fetch("/api/v1/business/services", { cache: "no-store" });
      if (!res.ok) throw new Error("Não foi possível carregar os serviços.");
      const data = (await res.json()) as { services: Service[] };
      setServices(data.services);
      setError(null);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Erro de ligação ao servidor.");
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => { void load(); }, [load]);

  async function savePhoto(serviceId: string, dataUrl: string) {
    setPhotoBusy(true);
    setPhotoError(null);
    try {
      const res = await fetch(`/api/v1/business/images/service/${serviceId}`, {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ dataUrl }),
      });
      const data = (await res.json().catch(() => null)) as { url?: string; error?: string } | null;
      if (!res.ok || !data?.url) throw new Error(data?.error ?? "Não foi possível guardar a fotografia.");
      const url = data.url;
      setServices((list) => list.map((s) => (s.id === serviceId ? { ...s, imageUrl: url } : s)));
      setEditing((cur) => (cur && cur !== "new" && cur.id === serviceId ? { ...cur, imageUrl: url } : cur));
    } catch (e) {
      setPhotoError(e instanceof Error ? e.message : "Erro de ligação ao servidor.");
    } finally {
      setPhotoBusy(false);
    }
  }

  async function removePhoto(serviceId: string) {
    setPhotoBusy(true);
    setPhotoError(null);
    try {
      const res = await fetch(`/api/v1/business/images/service/${serviceId}`, { method: "DELETE" });
      if (!res.ok) throw new Error("Não foi possível remover a fotografia.");
      setServices((list) => list.map((s) => (s.id === serviceId ? { ...s, imageUrl: null } : s)));
      setEditing((cur) => (cur && cur !== "new" && cur.id === serviceId ? { ...cur, imageUrl: null } : cur));
    } catch (e) {
      setPhotoError(e instanceof Error ? e.message : "Erro de ligação ao servidor.");
    } finally {
      setPhotoBusy(false);
    }
  }

  function openForm(service?: Service) {
    setError(null);
    setPhotoError(null);
    setEditing(service ?? "new");
    setForm(service ? {
      name: service.name,
      description: service.description ?? "",
      durationMinutes: String(service.durationMinutes),
      bufferBeforeMinutes: String(service.bufferBeforeMinutes),
      bufferAfterMinutes: String(service.bufferAfterMinutes),
      price: centsToInput(service.priceCents),
      isActive: service.isActive,
      professionalIds: service.professionalIds.filter((id) => professionals.some((p) => p.id === id)),
    } : { ...emptyForm, professionalIds: professionals.map((p) => p.id) });
  }

  function setField<K extends keyof ServiceForm>(key: K, value: ServiceForm[K]) {
    setForm((current) => ({ ...current, [key]: value }));
  }

  async function save(e: React.FormEvent) {
    e.preventDefault();
    if (!editing) return;
    const priceCents = inputToCents(form.price);
    if (priceCents === null || priceCents > 10_000_000) {
      setError("Introduza um preço válido, por exemplo 18,00.");
      return;
    }
    const payload = {
      name: form.name.trim(), description: form.description.trim(),
      durationMinutes: Number(form.durationMinutes),
      bufferBeforeMinutes: Number(form.bufferBeforeMinutes),
      bufferAfterMinutes: Number(form.bufferAfterMinutes),
      priceCents, isActive: form.isActive, professionalIds: form.professionalIds,
    };
    setSaving(true);
    setError(null);
    try {
      const isNew = editing === "new";
      const res = await fetch(isNew ? "/api/v1/business/services" : `/api/v1/business/services/${editing.id}`, {
        method: isNew ? "POST" : "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(payload),
      });
      if (!res.ok) {
        const data = (await res.json().catch(() => null)) as { error?: string } | null;
        throw new Error(data?.error ?? "Não foi possível guardar o serviço.");
      }
      setEditing(null);
      await load();
    } catch (e) {
      setError(e instanceof Error ? e.message : "Erro de ligação ao servidor.");
    } finally {
      setSaving(false);
    }
  }

  return (
    <div className="space-y-3">
      <div className="flex items-center justify-between gap-3">
        <p className="text-[13px] text-[var(--color-text-secondary)]">Preços, duração e profissionais disponíveis na marcação online.</p>
        <Button size="md" onClick={() => openForm()}>Adicionar</Button>
      </div>
      {error && !editing ? <p role="alert" className="text-[13px] text-[var(--color-error)]">{error}</p> : null}
      {loading ? <p className="text-[13px] text-[var(--color-text-secondary)]">A carregar serviços…</p> : null}
      {!loading && services.length === 0 ? <EmptyState title="Sem serviços" description="Adicione o primeiro serviço para permitir marcações online." /> : null}
      {services.map((service) => (
        <div key={service.id} className="flex items-center justify-between gap-3 rounded-[20px] bg-[var(--color-surface)] shadow-[var(--shadow-sm)] p-4">
          {service.imageUrl ? (
            // eslint-disable-next-line @next/next/no-img-element -- miniatura servida pela API
            <img src={service.imageUrl} alt="" className="h-12 w-12 shrink-0 rounded-[12px] object-cover" />
          ) : null}
          <div className="min-w-0 flex-1">
            <p className="text-[15px] font-semibold">{service.name}{!service.isActive ? <span className="ml-2 text-[12px] font-normal text-[var(--color-text-secondary)]">Inativo</span> : null}</p>
            <p className="text-[13px] text-[var(--color-text-secondary)]">{formatDurationMinutes(service.durationMinutes)} · {formatCurrency(service.priceCents)}</p>
            <p className="text-[12px] text-[var(--color-text-secondary)]">{service.professionalIds.length} profissionais</p>
          </div>
          <Button size="md" variant="secondary" onClick={() => openForm(service)}>Editar</Button>
        </div>
      ))}

      <BottomSheet open={editing !== null} onClose={() => { setEditing(null); setError(null); }} title={editing === "new" ? "Novo serviço" : "Editar serviço"}>
        <form onSubmit={save} className="space-y-3 pb-3">
          <label className="block text-[13px] font-semibold">Nome<input required maxLength={120} value={form.name} onChange={(e) => setField("name", e.target.value)} className={fieldClass} /></label>
          <label className="block text-[13px] font-semibold">Descrição<textarea maxLength={1000} value={form.description} onChange={(e) => setField("description", e.target.value)} className={`${fieldClass} min-h-[84px] py-3`} /></label>
          <div className="grid grid-cols-2 gap-3">
            <label className="block text-[13px] font-semibold">Duração (min)<input type="number" required min={5} max={480} step={1} value={form.durationMinutes} onChange={(e) => setField("durationMinutes", e.target.value)} className={fieldClass} /></label>
            <label className="block text-[13px] font-semibold">Preço (€)<input required inputMode="decimal" value={form.price} onChange={(e) => setField("price", e.target.value)} placeholder="18,00" className={fieldClass} /></label>
            <label className="block text-[13px] font-semibold">Preparação (min)<input type="number" required min={0} max={120} step={1} value={form.bufferBeforeMinutes} onChange={(e) => setField("bufferBeforeMinutes", e.target.value)} className={fieldClass} /></label>
            <label className="block text-[13px] font-semibold">Limpeza (min)<input type="number" required min={0} max={120} step={1} value={form.bufferAfterMinutes} onChange={(e) => setField("bufferAfterMinutes", e.target.value)} className={fieldClass} /></label>
          </div>
          <fieldset>
            <legend className="text-[13px] font-semibold">Profissionais que prestam o serviço</legend>
            <div className="mt-2 space-y-2">
              {professionals.map((professional) => (
                <label key={professional.id} className="flex min-h-[44px] items-center gap-3 rounded-[12px] border border-[var(--color-border)] px-3 text-[14px]">
                  <input type="checkbox" checked={form.professionalIds.includes(professional.id)} onChange={(e) => setField("professionalIds", e.target.checked ? [...form.professionalIds, professional.id] : form.professionalIds.filter((id) => id !== professional.id))} />
                  {professional.name}
                </label>
              ))}
            </div>
          </fieldset>
          {editing && editing !== "new" ? (
            <PhotoUploader
              label="Fotografia do serviço"
              hint="Opcional. Aparece ao cliente na escolha do serviço."
              photoUrl={editing.imageUrl ?? null}
              aspect={1}
              maxSide={640}
              maxBytes={130 * 1024}
              previewWidth={84}
              busy={photoBusy}
              error={photoError}
              onUpload={(dataUrl) => savePhoto(editing.id, dataUrl)}
              onRemove={() => removePhoto(editing.id)}
              onError={setPhotoError}
            />
          ) : editing === "new" ? (
            <p className="text-[12px] text-[var(--color-text-secondary)]">Depois de guardar o serviço, podes juntar uma fotografia.</p>
          ) : null}
          <label className="flex min-h-[44px] items-center gap-3 text-[14px]"><input type="checkbox" checked={form.isActive} onChange={(e) => setField("isActive", e.target.checked)} />Disponível para marcações</label>
          {error ? <p role="alert" className="text-[13px] text-[var(--color-error)]">{error}</p> : null}
          <Button type="submit" fullWidth isLoading={saving}>Guardar serviço</Button>
        </form>
      </BottomSheet>
    </div>
  );
}
