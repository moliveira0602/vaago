"use client";

import { useCallback, useEffect, useState } from "react";
import { Button } from "@vaggo/ui";
import { api, formatDateTime } from "../lib/api";

interface Ent {
  planKey: string;
  planName: string;
  status: string;
  maxProfessionals: number | null;
  trialEndsAt?: string;
  trialExpired: boolean;
  campaignKey?: string;
  priceCents: number;
}
interface PlanOpt { key: string; name: string; isActive: boolean }

const STATUS: Record<string, string> = { trialing: "Em experimentação", active: "Ativa", past_due: "Pagamento em atraso", cancelled: "Cancelada" };

/** Plano e estado da barbearia (cobrança manual): o Superadmin atribui o plano e regista o estado. */
export function SubscriptionSection({ tenantId }: { tenantId: string }) {
  const [ent, setEnt] = useState<Ent | null>(null);
  const [plans, setPlans] = useState<PlanOpt[]>([]);
  const [campaignOpen, setCampaignOpen] = useState(false);
  const [planKey, setPlanKey] = useState("");
  const [status, setStatus] = useState("active");
  const [trialDays, setTrialDays] = useState("30");
  const [extra, setExtra] = useState("0");
  const [useCampaign, setUseCampaign] = useState(false);
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null);

  const load = useCallback(() => {
    api<Ent>(`/admin/tenants/${tenantId}/subscription`).then((e) => { setEnt(e); setPlanKey(e.planKey); setStatus(e.status); }).catch(() => undefined);
    api<{ plans: PlanOpt[]; campaigns: Array<{ key: string; open: boolean }> }>("/admin/plans")
      .then((d) => { setPlans(d.plans.filter((p) => p.isActive)); setCampaignOpen(d.campaigns.some((c) => c.key === "founders" && c.open)); })
      .catch(() => undefined);
  }, [tenantId]);
  useEffect(load, [load]);

  async function save(e: React.FormEvent) {
    e.preventDefault();
    setBusy(true);
    setMsg(null);
    try {
      await api(`/admin/tenants/${tenantId}/subscription`, {
        method: "PUT",
        body: { planKey, status, trialDays: Number(trialDays), extraProfessionals: Number(extra), campaignKey: useCampaign ? "founders" : "", note },
      });
      setMsg({ ok: true, text: "Subscrição guardada." });
      load();
    } catch (err) {
      setMsg({ ok: false, text: (err as Error).message });
    } finally {
      setBusy(false);
    }
  }

  if (!ent) return null;
  return (
    <section className="space-y-3 rounded-[20px] bg-[var(--color-surface)] p-5 shadow-[var(--shadow-sm)]" aria-label="Subscrição">
      <h2 className="text-[16px] font-bold">Subscrição</h2>
      <p className="text-[14px]">
        <strong>{ent.planName}</strong> · {STATUS[ent.status] ?? ent.status}
        {ent.maxProfessionals !== null ? ` · até ${ent.maxProfessionals} profissionais` : " · sem limite de profissionais"}
        {ent.priceCents > 0 ? ` · ${(ent.priceCents / 100).toFixed(2).replace(".", ",")} €/mês + IVA` : ""}
        {ent.campaignKey ? ` · campanha ${ent.campaignKey}` : ""}
      </p>
      {ent.trialEndsAt ? <p className="text-[13px] text-[var(--color-text-secondary)]">Experimentação até {formatDateTime(ent.trialEndsAt)}{ent.trialExpired ? " — terminou" : ""}</p> : null}
      <form onSubmit={save} className="grid gap-3 sm:grid-cols-2">
        <div>
          <label htmlFor="s-plan" className="field-label">Plano</label>
          <select id="s-plan" value={planKey} onChange={(e) => setPlanKey(e.target.value)} className="field">
            {plans.map((p) => <option key={p.key} value={p.key}>{p.name}</option>)}
          </select>
        </div>
        <div>
          <label htmlFor="s-status" className="field-label">Estado</label>
          <select id="s-status" value={status} onChange={(e) => setStatus(e.target.value)} className="field">
            {Object.entries(STATUS).map(([k, v]) => <option key={k} value={k}>{v}</option>)}
          </select>
        </div>
        {status === "trialing" ? (
          <div><label htmlFor="s-trial" className="field-label">Dias de experimentação (a partir de hoje)</label><input id="s-trial" inputMode="numeric" value={trialDays} onChange={(e) => setTrialDays(e.target.value)} className="field" /></div>
        ) : null}
        <div><label htmlFor="s-extra" className="field-label">Profissionais extra</label><input id="s-extra" inputMode="numeric" value={extra} onChange={(e) => setExtra(e.target.value)} className="field" /></div>
        <div className="sm:col-span-2"><label htmlFor="s-note" className="field-label">Nota interna (ex.: fatura, pagamento)</label><input id="s-note" maxLength={500} value={note} onChange={(e) => setNote(e.target.value)} className="field" /></div>
        {campaignOpen ? (
          <label className="flex min-h-[40px] items-center gap-3 text-[14px] sm:col-span-2"><input type="checkbox" checked={useCampaign} onChange={(e) => setUseCampaign(e.target.checked)} />Aderir ao programa Founders (ocupa uma vaga)</label>
        ) : null}
        <div className="sm:col-span-2">
          {msg ? <p role={msg.ok ? "status" : "alert"} className={`mb-2 text-[13px] ${msg.ok ? "" : "text-[var(--color-error)]"}`}>{msg.text}</p> : null}
          <Button type="submit" size="md" isLoading={busy}>Guardar subscrição</Button>
        </div>
      </form>
    </section>
  );
}
