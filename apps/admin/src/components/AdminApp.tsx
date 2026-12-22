"use client";

import { useEffect, useState } from "react";
import { BarChart3, Building2, CalendarDays, Contact, CreditCard, Flag, LayoutDashboard, LogOut, ScrollText, Send, Users } from "lucide-react";
import { Button, InstallApp, Skeleton, VaagoLogo, TabTransition } from "@vaggo/ui";
import type { AuthUser } from "@vaggo/types";
import { api } from "../lib/api";
import { AnalyticsPanel } from "./AnalyticsPanel";
import { AuditPanel } from "./AuditPanel";
import { BookingsPanel } from "./BookingsPanel";
import { CustomersPanel } from "./CustomersPanel";
import { DeliveriesPanel } from "./DeliveriesPanel";
import { FlagsPanel } from "./FlagsPanel";
import { PlansPanel } from "./PlansPanel";
import { LoginScreen } from "./LoginScreen";
import { OverviewPanel } from "./OverviewPanel";
import { TenantsPanel } from "./TenantsPanel";
import { UsersPanel } from "./UsersPanel";

type Tab = "overview" | "metrics" | "tenants" | "users" | "customers" | "bookings" | "deliveries" | "audit" | "plans" | "flags";

const GROUPS: Array<{ title: string; tabs: Array<{ id: Tab; label: string; icon: typeof Flag }> }> = [
  { title: "Plataforma", tabs: [
    { id: "overview", label: "Visão geral", icon: LayoutDashboard },
    { id: "metrics", label: "Métricas", icon: BarChart3 },
  ] },
  { title: "Gestão", tabs: [
    { id: "tenants", label: "Estabelecimentos", icon: Building2 },
    { id: "users", label: "Utilizadores", icon: Users },
    { id: "customers", label: "Clientes", icon: Contact },
    { id: "bookings", label: "Marcações", icon: CalendarDays },
  ] },
  { title: "Operação", tabs: [
    { id: "deliveries", label: "Entregas e erros", icon: Send },
    { id: "audit", label: "Auditoria", icon: ScrollText },
  ] },
  { title: "Configuração", tabs: [
    { id: "plans", label: "Planos", icon: CreditCard },
    { id: "flags", label: "Funcionalidades", icon: Flag },
  ] },
];
const TABS = GROUPS.flatMap((g) => g.tabs);

export function AdminApp() {
  const [user, setUser] = useState<AuthUser | null>(null);
  const [checking, setChecking] = useState(true);
  const [tab, setTab] = useState<Tab>("overview");

  useEffect(() => {
    api<AuthUser>("/auth/me")
      .then((u) => setUser(u.isSuperadmin ? u : null))
      .catch(() => setUser(null))
      .finally(() => setChecking(false));
  }, []);

  async function logout() {
    await api("/auth/logout", { method: "POST" }).catch(() => undefined);
    setUser(null);
    setTab("overview");
  }

  if (checking) {
    return (
      <div className="mx-auto max-w-sm px-6 pt-24" aria-busy="true">
        <Skeleton className="h-40 w-full" />
      </div>
    );
  }
  if (!user) return <LoginScreen onLoggedIn={setUser} />;

  const current = TABS.find((t) => t.id === tab)!;
  const group = GROUPS.find((g) => g.tabs.some((t) => t.id === tab))!;
  const pill = (active: boolean) => [
    "inline-flex min-h-[44px] items-center gap-2 whitespace-nowrap rounded-[12px] px-4 text-[14px] font-semibold",
    active ? "bg-[var(--color-primary)] text-[var(--color-on-primary)]" : "bg-[var(--color-surface-secondary)] text-[var(--color-text-primary)] hover:bg-[var(--color-border)]",
  ].join(" ");
  const item = (active: boolean) => [
    "flex min-h-[44px] w-full items-center gap-3 rounded-[12px] px-3 text-left text-[14px] font-semibold",
    active ? "bg-[var(--color-primary)] text-[var(--color-on-primary)]" : "text-[var(--color-text-primary)] hover:bg-[var(--color-surface-secondary)]",
  ].join(" ");
  return (
    <div className="mx-auto min-h-dvh max-w-7xl px-6 py-8">
      <header className="flex flex-wrap items-center justify-between gap-4 border-b border-[var(--color-border)] pb-6">
        <div className="flex items-center gap-3">
          <VaagoLogo height={24} />
          <span className="rounded-full bg-[var(--color-accent)] px-2.5 py-0.5 text-[11px] font-bold text-[var(--color-on-accent)]">Superadmin</span>
        </div>
        <div className="flex items-center gap-3">
          <span className="hidden text-[13px] text-[var(--color-text-secondary)] sm:inline">{user.email}</span>
          <Button size="md" variant="secondary" onClick={() => void logout()}>
            <LogOut className="h-4 w-4" aria-hidden="true" />
            Sair
          </Button>
        </div>
      </header>

      <nav aria-label="Secções" className="mt-6 flex gap-2 overflow-x-auto lg:hidden">
        {TABS.map(({ id, label, icon: Icon }) => (
          <button key={id} type="button" aria-current={tab === id ? "page" : undefined} onClick={() => setTab(id)} className={pill(tab === id)}>
            <Icon className="h-4 w-4" aria-hidden="true" />
            {label}
          </button>
        ))}
      </nav>

      <div className="mt-6 lg:grid lg:grid-cols-[232px_minmax(0,1fr)] lg:gap-10">
        <nav aria-label="Secções" className="sticky top-6 hidden self-start lg:block">
          {GROUPS.map((g) => (
            <div key={g.title} className="mb-5">
              <p className="mb-1.5 px-3 text-[11px] font-bold uppercase tracking-wider text-[var(--color-text-secondary)]">{g.title}</p>
              <ul className="space-y-1">
                {g.tabs.map(({ id, label, icon: Icon }) => (
                  <li key={id}>
                    <button type="button" aria-current={tab === id ? "page" : undefined} onClick={() => setTab(id)} className={item(tab === id)}>
                      <Icon className="h-4 w-4 shrink-0" aria-hidden="true" />
                      {label}
                    </button>
                  </li>
                ))}
              </ul>
            </div>
          ))}
        </nav>

        <div className="min-w-0">
          <div className="mb-6">
            <p className="text-[12px] font-semibold uppercase tracking-wider text-[var(--color-text-secondary)]">{group.title}</p>
            <h1 className="mt-0.5 text-[26px] font-bold tracking-[-0.02em]">{current.label}</h1>
          </div>
      <InstallApp className="mb-6 sm:max-w-sm" title="Adicionar Superadmin ao ecrã" hint="Abre como uma app" />

      <main>
        <TabTransition tabKey={tab} order={TABS.findIndex((t) => t.id === tab)}>
        {tab === "overview" ? <OverviewPanel /> : null}
        {tab === "metrics" ? <AnalyticsPanel /> : null}
        {tab === "tenants" ? <TenantsPanel /> : null}
        {tab === "users" ? <UsersPanel /> : null}
        {tab === "customers" ? <CustomersPanel /> : null}
        {tab === "bookings" ? <BookingsPanel /> : null}
        {tab === "deliveries" ? <DeliveriesPanel /> : null}
        {tab === "plans" ? <PlansPanel /> : null}
        {tab === "flags" ? <FlagsPanel /> : null}
        {tab === "audit" ? <AuditPanel /> : null}
        </TabTransition>
      </main>
        </div>
      </div>
    </div>
  );
}
