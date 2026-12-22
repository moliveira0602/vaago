"use client";

import { useEffect, useState } from "react";
import { EmptyState, Skeleton } from "@vaggo/ui";
import { api, formatDateTime, type AuditEvent } from "../lib/api";

const ACTION_LABEL: Record<string, string> = {
  tenant_status_changed: "Estado do estabelecimento alterado",
  feature_flag_created: "Funcionalidade criada",
  feature_flag_toggled: "Funcionalidade ligada/desligada",
  password_changed: "Palavra-passe alterada",
  "admin.user_deactivated": "Acesso desativado",
  "admin.user_activated": "Acesso reativado",
  "admin.user_sessions_revoked": "Sessões terminadas",
  "admin.tenant_deleted": "Estabelecimento eliminado",
};

export function AuditPanel() {
  const [events, setEvents] = useState<AuditEvent[] | null>(null);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    api<{ events: AuditEvent[] }>("/admin/audit").then((d) => setEvents(d.events)).catch((e: Error) => setError(e.message));
  }, []);

  if (error) return <p role="alert" className="text-[14px] text-[var(--color-error)]">{error}</p>;
  if (!events) return <Skeleton className="h-40 w-full" />;
  if (events.length === 0) return <EmptyState title="Sem eventos" description="As ações administrativas ficam registadas aqui." />;
  return (
    <div className="overflow-x-auto rounded-[20px] bg-[var(--color-surface)] shadow-[var(--shadow-sm)]">
      <table className="w-full min-w-[640px] text-left text-[14px]">
        <caption className="sr-only">Últimos 100 eventos de auditoria</caption>
        <thead className="border-b border-[var(--color-border)] text-[12px] uppercase tracking-wider text-[var(--color-text-secondary)]">
          <tr>
            <th scope="col" className="px-4 py-3 font-semibold">Quando</th>
            <th scope="col" className="px-4 py-3 font-semibold">Ação</th>
            <th scope="col" className="px-4 py-3 font-semibold">Autor</th>
            <th scope="col" className="px-4 py-3 font-semibold">Estabelecimento</th>
          </tr>
        </thead>
        <tbody>
          {events.map((ev) => (
            <tr key={ev.id} className="border-b border-[var(--color-border)] last:border-0">
              <td className="whitespace-nowrap px-4 py-3 tabular-nums text-[var(--color-text-secondary)]">{formatDateTime(ev.createdAt)}</td>
              <td className="px-4 py-3">
                {ACTION_LABEL[ev.action] ?? ev.action}
                {ev.resourceId ? <span className="ml-2 font-mono text-[12px] text-[var(--color-text-secondary)]">{ev.resourceId.slice(0, 8)}</span> : null}
              </td>
              <td className="px-4 py-3">{ev.actorEmail ?? "—"}</td>
              <td className="px-4 py-3">{ev.tenantSlug ?? "—"}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
