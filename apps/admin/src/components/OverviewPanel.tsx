"use client";

import { useEffect, useState } from "react";
import { Skeleton, CountUp } from "@vaggo/ui";
import { api, STATUS_LABEL, type Overview, type TenantStatus } from "../lib/api";

const QUEUE_LABEL: Record<string, string> = {
  available: "Disponíveis",
  scheduled: "Agendados",
  running: "Em execução",
  retryable: "A repetir",
  completed: "Concluídos",
  discarded: "Descartados",
  cancelled: "Cancelados",
  pending: "Pendentes",
};

function Stat({ label, value, hint }: { label: string; value: number; hint?: string }) {
  return (
    <div className="rounded-[20px] bg-[var(--color-surface)] shadow-[var(--shadow-sm)] p-5">
      <p className="text-[13px] font-medium text-[var(--color-text-secondary)]">{label}</p>
      <p className="mt-2 tabular-nums text-[28px] font-bold"><CountUp value={value} /></p>
      {hint ? <p className="mt-1 text-[12px] text-[var(--color-text-secondary)]">{hint}</p> : null}
    </div>
  );
}

export function OverviewPanel() {
  const [data, setData] = useState<Overview | null>(null);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    api<Overview>("/admin/overview").then(setData).catch((e: Error) => setError(e.message));
  }, []);

  if (error) return <p role="alert" className="text-[14px] text-[var(--color-error)]">{error}</p>;
  if (!data) {
    return (
      <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4" aria-busy="true">
        {[0, 1, 2, 3].map((i) => <Skeleton key={i} className="h-28 w-full" />)}
      </div>
    );
  }
  const queueEntries = Object.entries(data.queue);
  return (
    <div className="space-y-8">
      <section aria-labelledby="ov-platform">
        <h2 id="ov-platform" className="mb-3 text-[15px] font-semibold">Plataforma</h2>
        <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
          <Stat label="Reservas hoje" value={data.bookingsToday} />
          <Stat label="Reservas (30 dias)" value={data.bookings30d} />
          <Stat label="Utilizadores ativos" value={data.activeUsers} />
          <Stat label="Subscrições push ativas" value={data.activePushSubscriptions} />
        </div>
      </section>
      <section aria-labelledby="ov-tenants">
        <h2 id="ov-tenants" className="mb-3 text-[15px] font-semibold">Estabelecimentos</h2>
        <div className="grid gap-4 sm:grid-cols-3">
          {(Object.keys(STATUS_LABEL) as TenantStatus[]).map((s) => (
            <Stat key={s} label={STATUS_LABEL[s]} value={data.tenants[s] ?? 0} />
          ))}
        </div>
      </section>
      <section aria-labelledby="ov-queue">
        <h2 id="ov-queue" className="mb-3 text-[15px] font-semibold">Fila de notificações (River)</h2>
        {queueEntries.length === 0 ? (
          <p className="text-[13px] text-[var(--color-text-secondary)]">Sem trabalhos registados.</p>
        ) : (
          <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
            {queueEntries.map(([state, n]) => <Stat key={state} label={QUEUE_LABEL[state] ?? state} value={n} />)}
          </div>
        )}
      </section>
    </div>
  );
}
