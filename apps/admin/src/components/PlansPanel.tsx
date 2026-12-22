"use client";

import { useCallback, useEffect, useState } from "react";
import { Button, Skeleton } from "@vaggo/ui";
import { api } from "../lib/api";

interface Plan {
  key: string;
  name: string;
  priceCents: number;
  extraProfessionalCents: number;
  maxProfessionals: number | null;
  features: Record<string, boolean>;
  isPublic: boolean;
  isActive: boolean;
  sortOrder: number;
  tenants: number;
}
interface Campaign {
  key: string;
  name: string;
  trialDays: number;
  promoMonths: number;
  promoPrices: Record<string, number>;
  maxEnrollments: number;
  remaining: number;
  startsAt: string;
  endsAt: string;
  isActive: boolean;
  open: boolean;
}
interface PlansResponse {
  plans: Plan[];
  campaigns: Campaign[];
  knownFeatures: string[];
}

const FEATURE_LABEL: Record<string, string> = {
  team_management: "Gestão de equipa",
  activity_reports: "Relatórios de atividade",
  permissions: "Gestão de permissões",
};

const eur = (cents: number) => (cents / 100).toFixed(2).replace(".", ",");
const toCents = (v: string) => Math.round(Number(v.replace(",", ".")) * 100);
const toLocalInput = (iso: string) => new Date(new Date(iso).getTime() - new Date(iso).getTimezoneOffset() * 60000).toISOString().slice(0, 16);

function PlanCard({ plan, features, onSaved }: { plan: Plan; features: string[]; onSaved: () => void }) {
  const [name, setName] = useState(plan.name);
  const [price, setPrice] = useState(eur(plan.priceCents));
  const [extra, setExtra] = useState(eur(plan.extraProfessionalCents));
  const [max, setMax] = useState(plan.maxProfessionals === null ? "" : String(plan.maxProfessionals));
  const [feat, setFeat] = useState(plan.features);
  const [isPublic, setIsPublic] = useState(plan.isPublic);
  const [isActive, setIsActive] = useState(plan.isActive);
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null);
  const internal = plan.key === "legacy";

  async function save(e: React.FormEvent) {
    e.preventDefault();
    setBusy(true);
    setMsg(null);
    try {
      await api(`/admin/plans/${plan.key}`, {
        method: "PUT",
        body: {
          name, priceCents: toCents(price), extraProfessionalCents: toCents(extra),
          maxProfessionals: max.trim() === "" ? null : Number(max), features: feat,
          isPublic, isActive, sortOrder: plan.sortOrder,
        },
      });
      setMsg({ ok: true, text: "Guardado." });
      onSaved();
    } catch (err) {
      setMsg({ ok: false, text: (err as Error).message });
    } finally {
      setBusy(false);
    }
  }

  return (
    <form onSubmit={save} className="space-y-3 rounded-[20px] bg-[var(--color-surface)] p-4 shadow-[var(--shadow-sm)]">
      <div className="flex items-baseline justify-between gap-2">
        <h3 className="text-[16px] font-bold">{plan.key}</h3>
        <span className="text-[12px] text-[var(--color-text-secondary)]">{plan.tenants} {plan.tenants === 1 ? "barbearia" : "barbearias"}</span>
      </div>
      <div>
        <label htmlFor={`n-${plan.key}`} className="field-label">Nome</label>
        <input id={`n-${plan.key}`} required maxLength={60} value={name} onChange={(e) => setName(e.target.value)} className="field" />
      </div>
      <div className="grid grid-cols-2 gap-3">
        <div>
          <label htmlFor={`p-${plan.key}`} className="field-label">Preço/mês (€, sem IVA)</label>
          <input id={`p-${plan.key}`} required inputMode="decimal" value={price} onChange={(e) => setPrice(e.target.value)} className="field" />
        </div>
        <div>
          <label htmlFor={`e-${plan.key}`} className="field-label">Profissional extra (€/mês)</label>
          <input id={`e-${plan.key}`} required inputMode="decimal" value={extra} onChange={(e) => setExtra(e.target.value)} className="field" />
        </div>
      </div>
      <div>
        <label htmlFor={`m-${plan.key}`} className="field-label">Máx. profissionais ativos (vazio = sem limite)</label>
        <input id={`m-${plan.key}`} inputMode="numeric" disabled={internal} value={max} onChange={(e) => setMax(e.target.value)} className="field" />
      </div>
      <fieldset className="space-y-1">
        <legend className="field-label">Funcionalidades aplicadas pelo backend</legend>
        {features.map((f) => (
          <label key={f} className="flex min-h-[40px] items-center gap-3 text-[14px]">
            <input type="checkbox" checked={!!feat[f]} onChange={(e) => setFeat({ ...feat, [f]: e.target.checked })} />
            {FEATURE_LABEL[f] ?? f}
          </label>
        ))}
      </fieldset>
      <div className="flex flex-wrap gap-x-6">
        <label className="flex min-h-[40px] items-center gap-3 text-[14px]"><input type="checkbox" checked={isPublic} onChange={(e) => setIsPublic(e.target.checked)} />No preçário</label>
        <label className="flex min-h-[40px] items-center gap-3 text-[14px]"><input type="checkbox" disabled={internal} checked={isActive} onChange={(e) => setIsActive(e.target.checked)} />Ativo</label>
      </div>
      {msg ? <p role={msg.ok ? "status" : "alert"} className={`text-[13px] ${msg.ok ? "" : "text-[var(--color-error)]"}`}>{msg.text}</p> : null}
      <Button type="submit" size="md" isLoading={busy}>Guardar plano</Button>
    </form>
  );
}

function CampaignCard({ c, planKeys, onSaved }: { c: Campaign; planKeys: string[]; onSaved: () => void }) {
  const [name, setName] = useState(c.name);
  const [max, setMax] = useState(String(c.maxEnrollments));
  const [starts, setStarts] = useState(toLocalInput(c.startsAt));
  const [ends, setEnds] = useState(toLocalInput(c.endsAt));
  const [trial, setTrial] = useState(String(c.trialDays));
  const [months, setMonths] = useState(String(c.promoMonths));
  const [prices, setPrices] = useState<Record<string, string>>(Object.fromEntries(planKeys.map((k) => [k, c.promoPrices[k] !== undefined ? eur(c.promoPrices[k]) : ""])));
  const [isActive, setIsActive] = useState(c.isActive);
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null);

  async function save(e: React.FormEvent) {
    e.preventDefault();
    setBusy(true);
    setMsg(null);
    try {
      const promoPrices: Record<string, number> = {};
      for (const [k, v] of Object.entries(prices)) if (v.trim() !== "") promoPrices[k] = toCents(v);
      await api(`/admin/campaigns/${c.key}`, {
        method: "PUT",
        body: {
          name, maxEnrollments: Number(max), startsAt: new Date(starts).toISOString(), endsAt: new Date(ends).toISOString(),
          trialDays: Number(trial), promoMonths: Number(months), promoPrices, isActive,
        },
      });
      setMsg({ ok: true, text: "Guardado." });
      onSaved();
    } catch (err) {
      setMsg({ ok: false, text: (err as Error).message });
    } finally {
      setBusy(false);
    }
  }

  return (
    <form onSubmit={save} className="space-y-3 rounded-[20px] bg-[var(--color-surface)] p-4 shadow-[var(--shadow-sm)]">
      <div className="flex flex-wrap items-baseline justify-between gap-2">
        <h3 className="text-[16px] font-bold">{c.key}</h3>
        <span className="text-[13px] text-[var(--color-text-secondary)]">
          {c.maxEnrollments - c.remaining} de {c.maxEnrollments} vagas ocupadas · {c.open ? "aberta" : "fechada"}
        </span>
      </div>
      <div className="grid gap-3 sm:grid-cols-2">
        <div className="sm:col-span-2">
          <label htmlFor="c-name" className="field-label">Nome</label>
          <input id="c-name" required maxLength={80} value={name} onChange={(e) => setName(e.target.value)} className="field" />
        </div>
        <div><label htmlFor="c-max" className="field-label">Vagas</label><input id="c-max" required inputMode="numeric" value={max} onChange={(e) => setMax(e.target.value)} className="field" /></div>
        <div><label htmlFor="c-trial" className="field-label">Dias de experimentação</label><input id="c-trial" required inputMode="numeric" value={trial} onChange={(e) => setTrial(e.target.value)} className="field" /></div>
        <div><label htmlFor="c-start" className="field-label">Início</label><input id="c-start" required type="datetime-local" value={starts} onChange={(e) => setStarts(e.target.value)} className="field" /></div>
        <div><label htmlFor="c-end" className="field-label">Fim</label><input id="c-end" required type="datetime-local" value={ends} onChange={(e) => setEnds(e.target.value)} className="field" /></div>
        <div className="sm:col-span-2"><label htmlFor="c-months" className="field-label">Meses pagos com preço promocional (depois, preço normal)</label><input id="c-months" required inputMode="numeric" value={months} onChange={(e) => setMonths(e.target.value)} className="field" /></div>
      </div>
      <fieldset className="grid gap-3 sm:grid-cols-3">
        <legend className="field-label">Preço promocional/mês (€, vazio = plano não elegível)</legend>
        {planKeys.map((k) => (
          <div key={k}>
            <label htmlFor={`cp-${k}`} className="field-label">{k}</label>
            <input id={`cp-${k}`} inputMode="decimal" value={prices[k] ?? ""} onChange={(e) => setPrices({ ...prices, [k]: e.target.value })} className="field" />
          </div>
        ))}
      </fieldset>
      <label className="flex min-h-[40px] items-center gap-3 text-[14px]"><input type="checkbox" checked={isActive} onChange={(e) => setIsActive(e.target.checked)} />Campanha ativa (visível na landing e aceita adesões)</label>
      {msg ? <p role={msg.ok ? "status" : "alert"} className={`text-[13px] ${msg.ok ? "" : "text-[var(--color-error)]"}`}>{msg.text}</p> : null}
      <Button type="submit" size="md" isLoading={busy}>Guardar campanha</Button>
    </form>
  );
}

export function PlansPanel() {
  const [data, setData] = useState<PlansResponse | null>(null);
  const [error, setError] = useState<string | null>(null);
  const load = useCallback(() => {
    api<PlansResponse>("/admin/plans").then(setData).catch((e: Error) => setError(e.message));
  }, []);
  useEffect(load, [load]);

  if (error) return <p role="alert" className="text-[14px] text-[var(--color-error)]">{error}</p>;
  if (!data) return <Skeleton className="h-48 w-full" />;
  const sellable = data.plans.filter((p) => p.isPublic).map((p) => p.key);
  return (
    <div className="space-y-6">
      <p className="text-[13px] text-[var(--color-text-secondary)]">
        Os preços e limites daqui são a única fonte da plataforma e da landing. Só funcionalidades que o backend aplica podem ser ligadas. Cobrança manual: regista o estado de cada barbearia na sua ficha.
      </p>
      <div className="grid gap-4 md:grid-cols-2">
        {data.plans.map((p) => <PlanCard key={`${p.key}-${p.name}-${p.priceCents}`} plan={p} features={data.knownFeatures} onSaved={load} />)}
      </div>
      <h2 className="text-[18px] font-bold tracking-[-0.02em]">Campanhas</h2>
      {data.campaigns.map((c) => <CampaignCard key={c.key} c={c} planKeys={sellable} onSaved={load} />)}
    </div>
  );
}
