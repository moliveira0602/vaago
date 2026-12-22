"use client";

import { useState } from "react";
import { EmptyState, StatusBadge } from "@vaggo/ui";
import { formatDateTime, type DeliveryRow, type FailedJob, type Page } from "../lib/api";
import { ListState, Pager, SelectField, TableCard, TH, useList } from "./listKit";

const STATUS: Record<string, { label: string; tone: "success" | "warning" | "error" | "neutral" }> = {
  sent: { label: "Enviado", tone: "success" }, pending: { label: "Pendente", tone: "warning" },
  failed: { label: "Falhou", tone: "error" }, skipped: { label: "Não enviado", tone: "neutral" },
};
const EVENT: Record<string, string> = {
  booking_created: "Nova marcação", booking_cancelled: "Marcação cancelada", booking_rescheduled: "Marcação reagendada",
  trial_ending: "Fim do período experimental", subscription_changed: "Subscrição alterada", schedule_changed: "Horários alterados",
};
const STATE_LABEL: Record<string, string> = { retryable: "A repetir", discarded: "Descartado" };

export function DeliveriesPanel() {
  const [status, setStatus] = useState("");
  const [channel, setChannel] = useState("");
  const [page, setPage] = useState(1);
  const { data, error } = useList<{ deliveries: DeliveryRow[]; summary7d: Record<string, number>; failedJobs: FailedJob[] } & Page>("/admin/deliveries", { status, channel, page });
  return (
    <div className="space-y-8">
      <section aria-labelledby="dl-sum" className="space-y-4">
        <div className="flex flex-wrap items-end justify-between gap-3">
          <div>
            <h2 id="dl-sum" className="text-[15px] font-semibold">Avisos à equipa (últimos 7 dias)</h2>
            <p className="mt-1 text-[13px] text-[var(--color-text-secondary)]">E-mail e push enviados aos donos, gerentes e barbeiros. Os e-mails ao cliente e as confirmações vão pela fila abaixo.</p>
          </div>
          <div className="flex flex-wrap gap-3">
            <SelectField label="Estado" value={status} onChange={(v) => { setStatus(v); setPage(1); }} options={[["", "Todos"], ["sent", "Enviados"], ["failed", "Falhados"], ["skipped", "Não enviados"], ["pending", "Pendentes"]]} />
            <SelectField label="Canal" value={channel} onChange={(v) => { setChannel(v); setPage(1); }} options={[["", "Todos"], ["email", "E-mail"], ["push", "Push"]]} />
          </div>
        </div>
        {data ? (
          <ul className="flex flex-wrap gap-2" aria-label="Resumo dos últimos 7 dias">
            {Object.entries(STATUS).map(([k, s]) => <li key={k}><StatusBadge tone={s.tone}>{s.label}: {data.summary7d[k] ?? 0}</StatusBadge></li>)}
          </ul>
        ) : null}
        <ListState error={error} data={data} />
        {data && data.deliveries.length === 0 ? <EmptyState title="Sem avisos" description="Ainda não houve avisos com estes filtros." /> : null}
        {data && data.deliveries.length > 0 ? (
          <>
            <TableCard caption="Avisos à equipa" minWidth={820}>
              <thead className="border-b border-[var(--color-border)]">
                <tr><th scope="col" className={TH}>Quando</th><th scope="col" className={TH}>Aviso</th><th scope="col" className={TH}>Para</th><th scope="col" className={TH}>Canal</th><th scope="col" className={TH}>Estado</th></tr>
              </thead>
              <tbody>
                {data.deliveries.map((d) => (
                  <tr key={d.id} className="border-b border-[var(--color-border)] align-top last:border-0">
                    <td className="whitespace-nowrap px-4 py-3 tabular-nums text-[var(--color-text-secondary)]">{formatDateTime(d.createdAt)}</td>
                    <td className="px-4 py-3">{EVENT[d.event] ?? d.event}<p className="text-[12px] text-[var(--color-text-secondary)]">{d.tenantSlug}</p></td>
                    <td className="px-4 py-3">{d.recipient}</td>
                    <td className="px-4 py-3">{d.channel === "email" ? "E-mail" : "Push"}</td>
                    <td className="px-4 py-3">
                      <StatusBadge tone={STATUS[d.status]?.tone ?? "neutral"}>{STATUS[d.status]?.label ?? d.status}</StatusBadge>
                      {d.lastError ? <p className="mt-1 max-w-[320px] break-words text-[12px] text-[var(--color-error)]">{d.lastError}{d.attempts > 1 ? ` (${d.attempts} tentativas)` : ""}</p> : null}
                      {d.skipReason ? <p className="mt-1 text-[12px] text-[var(--color-text-secondary)]">{d.skipReason}</p> : null}
                    </td>
                  </tr>
                ))}
              </tbody>
            </TableCard>
            <Pager page={data.page} total={data.total} pageSize={data.pageSize} onPage={setPage} />
          </>
        ) : null}
      </section>
      <section aria-labelledby="dl-jobs" className="space-y-3">
        <h2 id="dl-jobs" className="text-[15px] font-semibold">Fila com erros</h2>
        {data && data.failedJobs.length === 0 ? <p className="rounded-[16px] bg-[var(--color-surface)] p-4 text-[14px] shadow-[var(--shadow-sm)]">Sem trabalhos falhados. Confirmações, lembretes e avisos estão a sair.</p> : null}
        {data && data.failedJobs.length > 0 ? (
          <TableCard caption="Trabalhos da fila com erro" minWidth={720}>
            <thead className="border-b border-[var(--color-border)]">
              <tr><th scope="col" className={TH}>Trabalho</th><th scope="col" className={TH}>Estado</th><th scope="col" className={`${TH} text-right`}>Tentativas</th><th scope="col" className={TH}>Último erro</th></tr>
            </thead>
            <tbody>
              {data.failedJobs.map((j) => (
                <tr key={j.id} className="border-b border-[var(--color-border)] align-top last:border-0">
                  <td className="px-4 py-3"><span className="font-mono text-[13px]">{j.kind}</span><p className="text-[12px] tabular-nums text-[var(--color-text-secondary)]">{formatDateTime(j.createdAt)}</p></td>
                  <td className="px-4 py-3"><StatusBadge tone={j.state === "discarded" ? "error" : "warning"}>{STATE_LABEL[j.state] ?? j.state}</StatusBadge></td>
                  <td className="px-4 py-3 text-right tabular-nums">{j.attempt}/{j.maxAttempts}</td>
                  <td className="max-w-[360px] break-words px-4 py-3 text-[12px] text-[var(--color-text-secondary)]">{j.lastError ?? "—"}</td>
                </tr>
              ))}
            </tbody>
          </TableCard>
        ) : null}
      </section>
    </div>
  );
}
