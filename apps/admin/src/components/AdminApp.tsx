"use client";

import { useEffect, useState } from "react";
import { BarChart3, Building2, CreditCard, Flag, LayoutDashboard, LogOut, ScrollText } from "lucide-react";
import { Button, InstallApp, Skeleton, VaagoLogo, TabTransition } from "@vaggo/ui";
import type { AuthUser } from "@vaggo/types";
import { api } from "../lib/api";
import { AnalyticsPanel } from "./AnalyticsPanel";
import { AuditPanel } from "./AuditPanel";
import { FlagsPanel } from "./FlagsPanel";
import { PlansPanel } from "./PlansPanel";
import { LoginScreen } from "./LoginScreen";
import { OverviewPanel } from "./OverviewPanel";
import { TenantsPanel } from "./TenantsPanel";

type Tab = "overview" | "metrics" | "tenants" | "plans" | "flags" | "audit";

const TABS: Array<{ id: Tab; label: string; icon: typeof Flag }> = [
  { id: "overview", label: "Visão geral", icon: LayoutDashboard },
  { id: "metrics", label: "Métricas", icon: BarChart3 },
  { id: "tenants", label: "Estabelecimentos", icon: Building2 },
  { id: "plans", label: "Planos", icon: CreditCard },
  { id: "flags", label: "Funcionalidades", icon: Flag },
  { id: "audit", label: "Auditoria", icon: ScrollText },
];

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
  return (
    <div className="mx-auto min-h-dvh max-w-6xl px-6 py-8">
      <header className="flex flex-wrap items-center justify-between gap-4 border-b border-[var(--color-border)] pb-6">
        <div>
          <div className="flex items-center gap-3">
            <VaagoLogo height={24} />
            <span className="rounded-full bg-[var(--color-accent)] px-2.5 py-0.5 text-[11px] font-bold text-[var(--color-on-accent)]">Superadmin</span>
          </div>
          <h1 className="mt-1 text-[24px] font-bold tracking-[-0.02em]">{current.label}</h1>
        </div>
        <div className="flex items-center gap-3">
          <span className="hidden text-[13px] text-[var(--color-text-secondary)] sm:inline">{user.email}</span>
          <Button size="md" variant="secondary" onClick={() => void logout()}>
            <LogOut className="h-4 w-4" aria-hidden="true" />
            Sair
          </Button>
        </div>
      </header>

      <nav aria-label="Secções" className="mt-6 flex gap-2 overflow-x-auto">
        {TABS.map(({ id, label, icon: Icon }) => (
          <button
            key={id}
            type="button"
            aria-current={tab === id ? "page" : undefined}
            onClick={() => setTab(id)}
            className={[
              "inline-flex min-h-[44px] items-center gap-2 whitespace-nowrap rounded-[12px] px-4 text-[14px] font-semibold",
              tab === id
                ? "bg-[var(--color-primary)] text-[var(--color-on-primary)]"
                : "bg-[var(--color-surface-secondary)] text-[var(--color-text-primary)] hover:bg-[var(--color-border)]",
            ].join(" ")}
          >
            <Icon className="h-4 w-4" aria-hidden="true" />
            {label}
          </button>
        ))}
      </nav>

      <InstallApp className="mt-4 sm:max-w-sm" title="Adicionar Superadmin ao ecrã" hint="Abre como uma app" />

      <main className="mt-8">
        <TabTransition tabKey={tab} order={TABS.findIndex((t) => t.id === tab)}>
        {tab === "overview" ? <OverviewPanel /> : null}
        {tab === "metrics" ? <AnalyticsPanel /> : null}
        {tab === "tenants" ? <TenantsPanel /> : null}
        {tab === "plans" ? <PlansPanel /> : null}
        {tab === "flags" ? <FlagsPanel /> : null}
        {tab === "audit" ? <AuditPanel /> : null}
        </TabTransition>
      </main>
    </div>
  );
}
