"use client";

import { useState } from "react";
import { Button, EmptyState, StatusBadge } from "@vaggo/ui";
import { api, formatDateTime, ROLE_LABEL, type Page, type UserRow } from "../lib/api";
import { ListState, Pager, SearchField, SelectField, TableCard, TH, useDebounced, useList } from "./listKit";

export function UsersPanel() {
  const [q, setQ] = useState("");
  const [state, setState] = useState("");
  const [page, setPage] = useState(1);
  const dq = useDebounced(q);
  const { data, error, reload } = useList<{ users: UserRow[] } & Page>("/admin/users", { q: dq, state, page });
  const [confirm, setConfirm] = useState<string | null>(null);
  const [busy, setBusy] = useState<string | null>(null);
  const [problem, setProblem] = useState<string | null>(null);

  async function run(id: string, call: () => Promise<unknown>) {
    setBusy(id);
    setProblem(null);
    try {
      await call();
      setConfirm(null);
      reload();
    } catch (e) {
      setProblem((e as Error).message);
    } finally {
      setBusy(null);
    }
  }

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap gap-3">
        <SearchField value={q} onChange={(v) => { setQ(v); setPage(1); }} placeholder="Nome ou e-mail" />
        <SelectField label="Estado" value={state} onChange={(v) => { setState(v); setPage(1); }} options={[["", "Todos"], ["active", "Ativos"], ["inactive", "Desativados"], ["superadmin", "Superadmins"]]} />
      </div>
      {problem ? <p role="alert" className="text-[14px] text-[var(--color-error)]">{problem}</p> : null}
      <ListState error={error} data={data} />
      {data && data.users.length === 0 ? <EmptyState title="Sem utilizadores" description="Nenhum acesso corresponde à pesquisa." /> : null}
      {data && data.users.length > 0 ? (
        <>
          <TableCard caption="Utilizadores da plataforma" minWidth={860}>
            <thead className="border-b border-[var(--color-border)]">
              <tr><th scope="col" className={TH}>Utilizador</th><th scope="col" className={TH}>Acesso a</th><th scope="col" className={TH}>Último acesso</th><th scope="col" className={`${TH} text-right`}>Sessões</th><th scope="col" className={TH}>Estado</th><th scope="col" className={TH}><span className="sr-only">Ações</span></th></tr>
            </thead>
            <tbody>
              {data.users.map((u) => (
                <tr key={u.id} className="border-b border-[var(--color-border)] align-top last:border-0">
                  <td className="px-4 py-3"><p className="font-semibold">{u.fullName}</p><p className="text-[12px] text-[var(--color-text-secondary)]">{u.email}</p></td>
                  <td className="px-4 py-3">
                    {u.isSuperadmin ? <StatusBadge tone="primary">Superadmin</StatusBadge> : u.memberships.length === 0 ? <span className="text-[var(--color-text-secondary)]">—</span> : (
                      <ul className="space-y-0.5">{u.memberships.map((m) => <li key={m.slug} className="text-[13px]"><span className="font-semibold">{m.name}</span> <span className="text-[var(--color-text-secondary)]">· {ROLE_LABEL[m.role] ?? m.role}{m.active ? "" : " (inativo)"}</span></li>)}</ul>
                    )}
                  </td>
                  <td className="whitespace-nowrap px-4 py-3 tabular-nums text-[var(--color-text-secondary)]">{u.lastLoginAt ? formatDateTime(u.lastLoginAt) : "Nunca entrou"}</td>
                  <td className="px-4 py-3 text-right tabular-nums">{u.activeSessions}</td>
                  <td className="px-4 py-3"><StatusBadge tone={u.isActive ? "success" : "error"}>{u.isActive ? "Ativo" : "Desativado"}</StatusBadge></td>
                  <td className="px-4 py-3 text-right">
                    {u.isSuperadmin ? null : confirm === u.id ? (
                      <span className="inline-flex flex-wrap justify-end gap-2">
                        <Button size="md" variant="danger" isLoading={busy === u.id} onClick={() => void run(u.id, () => api(`/admin/users/${u.id}`, { method: "PATCH", body: { isActive: !u.isActive } }))}>{u.isActive ? "Confirmar desativação" : "Confirmar reativação"}</Button>
                        <Button size="md" variant="ghost" onClick={() => setConfirm(null)}>Cancelar</Button>
                      </span>
                    ) : (
                      <span className="inline-flex flex-wrap justify-end gap-2">
                        {u.activeSessions > 0 ? <Button size="md" variant="ghost" isLoading={busy === u.id} onClick={() => void run(u.id, () => api(`/admin/users/${u.id}/revoke-sessions`, { method: "POST", body: {} }))}>Terminar sessões</Button> : null}
                        <Button size="md" variant="secondary" onClick={() => setConfirm(u.id)}>{u.isActive ? "Desativar" : "Reativar"}</Button>
                      </span>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </TableCard>
          <Pager page={data.page} total={data.total} pageSize={data.pageSize} onPage={setPage} />
        </>
      ) : null}
    </div>
  );
}
