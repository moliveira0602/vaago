"use client";

import { useCallback, useEffect, useState } from "react";
import { Check } from "lucide-react";
import { BottomSheet, Button } from "@vaggo/ui";

export type OnboardingStep = { key: string; title: string; hint: string; done: boolean; blocked?: string };
export type OnboardingStatus = {
  steps: OnboardingStep[];
  done: number;
  total: number;
  percent: number;
  complete: boolean;
  coreDone: boolean;
  dismissed: boolean;
  tenantStatus: string;
  siteReady: boolean;
  pageUrl: string;
  bookingUrl: string;
  establishment: { phone: string; address: string; city: string; postalCode: string };
};
export type OnboardingState = "loading" | "error" | OnboardingStatus;
type Target = "services" | "team" | "hours" | "more";

const INPUT = "mt-1 min-h-[48px] w-full rounded-[12px] border border-[var(--color-border)] bg-[var(--color-surface)] px-3";

async function apiError(res: Response, fallback: string) {
  try {
    const body = (await res.json()) as { error?: string };
    return body.error ? body.error.charAt(0).toUpperCase() + body.error.slice(1) + (body.error.endsWith(".") ? "" : ".") : fallback;
  } catch {
    return fallback;
  }
}

/** Cartão "Põe a tua barbearia a funcionar": 8 passos, progresso derivado dos dados reais (guardado no servidor). */
export function OnboardingSection({
  refreshKey,
  onNavigate,
  onState,
}: {
  refreshKey: string;
  onNavigate: (target: Target) => void;
  onState: (state: OnboardingState) => void;
}) {
  const [status, setStatus] = useState<OnboardingStatus | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [sheet, setSheet] = useState(false);
  const [form, setForm] = useState({ phone: "", address: "", city: "", postalCode: "" });
  const [formError, setFormError] = useState<string | null>(null);

  const load = useCallback(async () => {
    try {
      const res = await fetch("/api/v1/business/onboarding", { cache: "no-store" });
      if (!res.ok) throw new Error(String(res.status));
      const data = (await res.json()) as OnboardingStatus;
      setStatus(data);
      onState(data);
    } catch {
      onState("error");
    }
  }, [onState]);

  useEffect(() => {
    void load();
  }, [load, refreshKey]);

  async function publish() {
    setBusy(true);
    setError(null);
    setNotice(null);
    try {
      const res = await fetch("/api/v1/business/onboarding/publish", { method: "POST" });
      if (!res.ok) {
        setError(await apiError(res, "Não foi possível publicar. Tenta novamente."));
        return;
      }
      setNotice("Página publicada. Já podes partilhar o link.");
      await load();
    } catch {
      setError("Erro de ligação ao servidor.");
    } finally {
      setBusy(false);
    }
  }

  async function dismiss() {
    setStatus((s) => (s ? { ...s, dismissed: true } : s));
    try {
      await fetch("/api/v1/business/onboarding/dismiss", { method: "POST" });
    } catch {
      /* o cartão volta na próxima visita */
    }
  }

  function openSheet() {
    const e = status?.establishment;
    setForm({ phone: e?.phone ?? "", address: e?.address ?? "", city: e?.city ?? "", postalCode: e?.postalCode ?? "" });
    setFormError(null);
    setSheet(true);
  }

  async function saveEstablishment(ev: React.FormEvent) {
    ev.preventDefault();
    setBusy(true);
    setFormError(null);
    try {
      const res = await fetch("/api/v1/business/establishment", {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(form),
      });
      if (!res.ok) {
        setFormError(await apiError(res, "Não foi possível guardar."));
        return;
      }
      setSheet(false);
      await load();
    } catch {
      setFormError("Erro de ligação ao servidor.");
    } finally {
      setBusy(false);
    }
  }

  if (!status || status.dismissed || status.complete) return null;

  const next = status.steps.find((s) => !s.done);
  const action = (s: OnboardingStep): { label: string; run: () => void } | null => {
    switch (s.key) {
      case "establishment": return { label: "Preencher", run: openSheet };
      case "services": return { label: "Adicionar", run: () => onNavigate("services") };
      case "professionals": return { label: "Configurar", run: () => onNavigate("team") };
      case "hours": return { label: "Definir", run: () => onNavigate("hours") };
      case "publish": return s.blocked ? null : { label: "Publicar", run: () => void publish() };
      case "share": return { label: "Ver link e QR", run: () => onNavigate("more") };
      default: return null;
    }
  };

  return (
    <>
      <section aria-labelledby="onb-title" className="rounded-[20px] bg-[var(--color-surface)] p-4 shadow-[var(--shadow-sm)]">
        <div className="flex items-start justify-between gap-3">
          <div>
            <h2 id="onb-title" className="text-[16px] font-bold tracking-[-0.01em]">Põe a tua barbearia a funcionar</h2>
            <p className="text-[13px] text-[var(--color-text-secondary)]">{status.done} de {status.total} passos concluídos. O progresso fica guardado.</p>
          </div>
          <button type="button" onClick={() => void dismiss()} className="min-h-[44px] shrink-0 px-2 text-[13px] font-semibold text-[var(--color-text-secondary)] underline">Esconder</button>
        </div>
        <div
          role="progressbar"
          aria-label="Progresso da configuração"
          aria-valuemin={0}
          aria-valuemax={100}
          aria-valuenow={status.percent}
          className="mt-3 h-2 overflow-hidden rounded-full bg-[var(--color-border)]"
        >
          <div className="h-full rounded-full bg-[var(--color-primary)] transition-[width] duration-500" style={{ width: `${status.percent}%` }} />
        </div>
        <ol className="mt-3 divide-y divide-[var(--color-border)]">
          {status.steps.map((s, i) => {
            const a = s.done ? null : action(s);
            const isNext = next?.key === s.key;
            return (
              <li key={s.key} className="flex items-center gap-3 py-2.5">
                <span
                  aria-hidden="true"
                  className={`grid h-6 w-6 shrink-0 place-items-center rounded-full text-[12px] font-bold ${s.done ? "bg-[var(--color-primary)] text-[var(--color-on-primary)]" : "border border-[var(--color-border)] text-[var(--color-text-secondary)]"}`}
                >
                  {s.done ? <Check className="h-3.5 w-3.5" /> : i + 1}
                </span>
                <div className="min-w-0 flex-1">
                  <p className={`text-[14px] font-semibold ${s.done ? "text-[var(--color-text-secondary)] line-through" : ""}`}>
                    {s.title}
                    <span className="sr-only">{s.done ? " (concluído)" : " (por fazer)"}</span>
                  </p>
                  {!s.done ? <p className="text-[12px] text-[var(--color-text-secondary)]">{s.blocked ?? s.hint}</p> : null}
                </div>
                {a ? (
                  <Button size="md" variant={isNext ? "primary" : "secondary"} onClick={a.run} isLoading={busy && s.key === "publish"}>{a.label}</Button>
                ) : null}
              </li>
            );
          })}
        </ol>
        {error ? <p role="alert" className="mt-2 text-[13px] text-[var(--color-error)]">{error}</p> : null}
        {notice ? <p role="status" className="mt-2 text-[13px] font-semibold">{notice}</p> : null}
      </section>

      <BottomSheet open={sheet} onClose={() => setSheet(false)} title="Dados do estabelecimento" subtitle="Aparecem na tua página pública.">
        <form onSubmit={saveEstablishment} className="space-y-3">
          <label className="block text-[13px] font-semibold">Morada (rua e número)
            <input required minLength={3} maxLength={160} autoComplete="street-address" value={form.address} onChange={(e) => setForm({ ...form, address: e.target.value })} className={INPUT} />
          </label>
          <div className="grid grid-cols-[1fr_130px] gap-3">
            <label className="block text-[13px] font-semibold">Localidade
              <input required minLength={2} maxLength={80} autoComplete="address-level2" value={form.city} onChange={(e) => setForm({ ...form, city: e.target.value })} className={INPUT} />
            </label>
            <label className="block text-[13px] font-semibold">Código postal
              <input inputMode="numeric" placeholder="0000-000" maxLength={8} autoComplete="postal-code" value={form.postalCode} onChange={(e) => setForm({ ...form, postalCode: e.target.value })} className={INPUT} />
            </label>
          </div>
          <label className="block text-[13px] font-semibold">Telefone
            <input required type="tel" inputMode="tel" autoComplete="tel" placeholder="912 345 678" value={form.phone} onChange={(e) => setForm({ ...form, phone: e.target.value })} className={INPUT} />
          </label>
          {formError ? <p role="alert" className="text-[13px] text-[var(--color-error)]">{formError}</p> : null}
          <Button type="submit" fullWidth isLoading={busy}>Guardar</Button>
        </form>
      </BottomSheet>
    </>
  );
}
