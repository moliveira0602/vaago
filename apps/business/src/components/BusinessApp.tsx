"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import {
  BarChart3,
  Calendar,
  CheckCircle2,
  Home,
  LogOut,
  MessageCircle,
  MoreHorizontal,
  KeyRound,
  Scissors,
  Users,
} from "lucide-react";
import {
  BottomNav,
  BottomSheet,
  Button,
  EmptyState,
  Skeleton,
  StatusBadge,
  LogoUploader,
  VaagoLogo,
  TabTransition,
  CountUp,
  InstallPrompt,
} from "@vaggo/ui";
import { formatCurrency, formatDurationMinutes } from "@vaggo/config";
import { ShareSection } from "./ShareSection";
import { NotificationsSection } from "./NotificationsSection";
import { OnboardingSection, type OnboardingState } from "./OnboardingSection";
import { SignupForm } from "./SignupForm";
import { PasswordResetForm } from "./PasswordResetForm";
import { CoverSection } from "./CoverSection";
import type { AuthUser, BookingStatus } from "@vaggo/types";
import { ServicesPanel } from "./ServicesPanel";
import { SchedulePanel } from "./SchedulePanel";
import { AgendaPanel } from "./AgendaPanel";
import { AgendaRange } from "./AgendaRange";
import { dayLoads, rangeFor, stripRange, type AgendaView, type DayLoad } from "./agendaDates";
import { CustomersPanel } from "./CustomersPanel";
import { ReportsPanel } from "./ReportsPanel";
import { QUICK_ACTION, STATUS_LABELS, STATUS_TONE, formatDayTime, formatTime, type AgendaBooking, type CustomerRow } from "./domain";
import { NewBookingBanner, PendingBookings } from "./PendingBookings";
import { PushNudge } from "./PushNudge";
import { ShopStatusSection } from "./ShopStatusSection";
import { usePendingBookings } from "./usePendingBookings";
import { InboxPanel, NewMessageBanner } from "./InboxPanel";
import { useInbox } from "./useInbox";

type Tab = "home" | "inbox" | "agenda" | "customers" | "services" | "team" | "hours" | "reports" | "more";

interface ProfessionalAccess {
  id: string;
  name: string;
  specialty?: string;
  isActive: boolean;
  email?: string;
}

interface DashboardData {
  timezone: string;
  totalToday: number;
  completedToday: number;
  cancelledToday: number;
  expectedRevenueCents: number;
  recordedRevenueCents: number;
  nextBooking: {
    id: string;
    referenceCode: string;
    startsAt: string;
    customerName: string;
    professionalName: string;
    durationMinutes: number;
  } | null;
}

const NEXT_STATUSES: Partial<Record<BookingStatus, BookingStatus[]>> = {
  pending: ["confirmed", "cancelled"],
  confirmed: ["checked_in", "in_progress", "completed", "no_show", "cancelled"],
  checked_in: ["in_progress", "completed", "no_show", "cancelled"],
  in_progress: ["completed", "cancelled"],
};

function todayInTimezone(timezone: string): string {
  const parts = new Intl.DateTimeFormat("en-GB", {
    timeZone: timezone, year: "numeric", month: "2-digit", day: "2-digit",
  }).formatToParts(new Date());
  const part = (type: string) => parts.find((item) => item.type === type)?.value ?? "";
  return `${part("year")}-${part("month")}-${part("day")}`;
}

export function BusinessApp() {
  const [user, setUser] = useState<AuthUser | null>(null);
  const [checkingAuth, setCheckingAuth] = useState(true);
  const [tab, setTab] = useState<Tab>("home");

  // Login
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [loginError, setLoginError] = useState<string | null>(null);
  const [loggingIn, setLoggingIn] = useState(false);

  // Dados operacionais
  const [dashboard, setDashboard] = useState<DashboardData | null>(null);
  const [agendaDate, setAgendaDate] = useState(() => todayInTimezone("Europe/Lisbon"));
  const [agendaView, setAgendaView] = useState<AgendaView>("day");
  // Cada resposta traz a chave do pedido: dados de outro dia/vista nunca aparecem como se fossem os atuais.
  const [agendaData, setAgendaData] = useState<{ key: string; bookings: AgendaBooking[] }>({ key: "", bookings: [] });
  const timezoneRef = useRef("Europe/Lisbon");
  const [stripLoads, setStripLoads] = useState<Record<string, DayLoad>>({});
  const agendaKey = `${agendaView}:${agendaDate}`;
  const agenda = agendaData.key === agendaKey ? agendaData.bookings : [];
  const agendaLoading = agendaData.key !== agendaKey;
  const [customers, setCustomers] = useState<CustomerRow[]>([]);
  const [selectedBooking, setSelectedBooking] = useState<AgendaBooking | null>(null);
  const [updatingStatus, setUpdatingStatus] = useState(false);
  const [quickBusyId, setQuickBusyId] = useState<string | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);
  const [professionals, setProfessionals] = useState<ProfessionalAccess[]>([]);
  const [selectedProfessional, setSelectedProfessional] = useState<ProfessionalAccess | null>(null);
  const [editingProfessional, setEditingProfessional] = useState<ProfessionalAccess | "new" | null>(null);
  const [professionalName, setProfessionalName] = useState("");
  const [professionalSpecialty, setProfessionalSpecialty] = useState("");
  const [professionalActive, setProfessionalActive] = useState(true);
  const [savingProfessional, setSavingProfessional] = useState(false);
  const [newBarberEmail, setNewBarberEmail] = useState("");
  const [newBarberPassword, setNewBarberPassword] = useState("");
  const [creatingAccess, setCreatingAccess] = useState(false);
  const [passwordOpen, setPasswordOpen] = useState(false);
  const [currentPassword, setCurrentPassword] = useState("");
  const [nextPassword, setNextPassword] = useState("");
  const [savingPassword, setSavingPassword] = useState(false);
  const [notice, setNotice] = useState<string | null>(null);
  const [logoUrl, setLogoUrl] = useState<string | null>(null);
  const [logoBusy, setLogoBusy] = useState(false);
  const [requireApproval, setRequireApproval] = useState<boolean | null>(null);
  const [approvalBusy, setApprovalBusy] = useState(false);
  const [approvalError, setApprovalError] = useState<string | null>(null);
  const [messagesEnabled, setMessagesEnabled] = useState<boolean | null>(null);
  const [messagesBusy, setMessagesBusy] = useState(false);
  const [logoError, setLogoError] = useState<string | null>(null);
  const role = user?.memberships[0]?.role;
  const isBarber = role === "barber";
  const canManageTeam = role === "owner" || role === "manager";
  const inbox = useInbox(Boolean(user));
  const inboxReload = inbox.reload;
  const [inboxKey, setInboxKey] = useState(0);
  const pending = usePendingBookings(Boolean(user), inbox.summary.unread);
  const pendingReload = pending.reload;
  const [onboarding, setOnboarding] = useState<OnboardingState>("loading");
  const [signupEnabled, setSignupEnabled] = useState(false);
  const [showSignup, setShowSignup] = useState(false);
  const [showReset, setShowReset] = useState(false);
  const [resetToken, setResetToken] = useState<string | null>(null);

  useEffect(() => {
    if (user || checkingAuth) return;
    let alive = true;
    fetch("/api/v1/public/signup/status", { cache: "no-store" })
      .then((res) => (res.ok ? (res.json() as Promise<{ enabled: boolean }>) : null))
      .then((data) => {
        if (!alive) return;
        const enabled = Boolean(data?.enabled);
        setSignupEnabled(enabled);
        // A landing leva aqui com ?registo=1: abre logo o formulário (só se o registo estiver ligado).
        if (enabled && new URLSearchParams(window.location.search).get("registo") === "1") setShowSignup(true);
      })
      .catch(() => undefined);
    return () => {
      alive = false;
    };
  }, [user, checkingAuth]);

  // A ligação do e-mail de recuperação traz ?reset=<token>.
  useEffect(() => {
    if (user || checkingAuth) return;
    const token = new URLSearchParams(window.location.search).get("reset");
    if (token) {
      setResetToken(token);
      setShowReset(true);
    }
  }, [user, checkingAuth]);

  useEffect(() => {
    fetch("/api/v1/auth/me", { cache: "no-store" })
      .then((res) => (res.ok ? (res.json() as Promise<AuthUser>) : null))
      .then((u) => setUser(u))
      .catch(() => setUser(null))
      .finally(() => setCheckingAuth(false));
  }, []);

  const loadDashboard = useCallback(async () => {
    const res = await fetch("/api/v1/business/dashboard", { cache: "no-store" });
    if (res.ok) {
      const data = (await res.json()) as DashboardData;
      setDashboard(data);
      setAgendaDate((current) => current === todayInTimezone("Europe/Lisbon") ? todayInTimezone(data.timezone) : current);
    }
  }, []);

  const loadAgenda = useCallback(async () => {
    const { from, to } = rangeFor(agendaView, agendaDate);
    const query = agendaView === "day" ? `date=${agendaDate}` : `from=${from}&to=${to}`;
    const key = `${agendaView}:${agendaDate}`;
    const res = await fetch(`/api/v1/business/agenda?${query}`, { cache: "no-store" });
    if (res.ok) {
      const data = (await res.json()) as { bookings: AgendaBooking[] };
      setAgendaData({ key, bookings: data.bookings });
    }
    // Números por cima dos dias da faixa. Falhar aqui não pode estragar a agenda do dia.
    if (agendaView === "day") {
      try {
        const tz = timezoneRef.current;
        const strip = stripRange(agendaDate, todayInTimezone(tz));
        const stripRes = await fetch(`/api/v1/business/agenda?from=${strip.from}&to=${strip.to}`, { cache: "no-store" });
        if (stripRes.ok) {
          const stripData = (await stripRes.json()) as { bookings: AgendaBooking[] };
          setStripLoads(dayLoads(stripData.bookings, tz));
        }
      } catch {
        /* mantém os números anteriores */
      }
    }
  }, [agendaDate, agendaView]);

  const loadCustomers = useCallback(async () => {
    const res = await fetch("/api/v1/business/customers", { cache: "no-store" });
    if (res.ok) {
      const data = (await res.json()) as { customers: CustomerRow[] };
      setCustomers(data.customers);
    }
  }, []);

  const loadProfessionals = useCallback(async () => {
    const res = await fetch("/api/v1/business/professionals/access", { cache: "no-store" });
    if (res.ok) {
      const data = (await res.json()) as { professionals: ProfessionalAccess[] };
      setProfessionals(data.professionals);
    }
  }, []);

  useEffect(() => {
    if (!user) return;
    fetch("/api/v1/business/branding", { cache: "no-store" })
      .then((res) => (res.ok ? (res.json() as Promise<{ logoUrl: string }>) : null))
      .then((data) => setLogoUrl(data?.logoUrl || null))
      .catch(() => undefined);
  }, [user]);

  useEffect(() => {
    if (!user || !canManageTeam) return;
    fetch("/api/v1/business/settings", { cache: "no-store" })
      .then((res) => (res.ok ? (res.json() as Promise<{ requireBookingApproval: boolean; messagesEnabled?: boolean }>) : null))
      .then((data) => {
        setRequireApproval(data ? data.requireBookingApproval : null);
        setMessagesEnabled(data ? data.messagesEnabled !== false : null);
      })
      .catch(() => undefined);
  }, [user, canManageTeam]);

  async function saveApproval(next: boolean) {
    setApprovalBusy(true);
    setApprovalError(null);
    try {
      const res = await fetch("/api/v1/business/settings", {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ requireBookingApproval: next }),
      });
      if (!res.ok) throw new Error("Não foi possível guardar a definição.");
      setRequireApproval(next);
    } catch (e) {
      setApprovalError((e as Error).message);
    } finally {
      setApprovalBusy(false);
    }
  }

  async function saveMessages(next: boolean) {
    setMessagesBusy(true);
    setApprovalError(null);
    try {
      const res = await fetch("/api/v1/business/settings", {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ messagesEnabled: next }),
      });
      if (!res.ok) throw new Error("Não foi possível guardar a definição.");
      setMessagesEnabled(next);
    } catch (e) {
      setApprovalError((e as Error).message);
    } finally {
      setMessagesBusy(false);
    }
  }

  async function saveLogo(dataUrl: string) {
    setLogoBusy(true);
    setLogoError(null);
    try {
      const res = await fetch("/api/v1/business/branding/logo", {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ dataUrl }),
      });
      const body = (await res.json().catch(() => ({}))) as { error?: string };
      if (!res.ok) throw new Error(body.error ?? "Não foi possível guardar o logo.");
      setLogoUrl(dataUrl);
    } catch (e) {
      setLogoError((e as Error).message);
    } finally {
      setLogoBusy(false);
    }
  }

  async function removeLogo() {
    setLogoBusy(true);
    setLogoError(null);
    try {
      const res = await fetch("/api/v1/business/branding/logo", { method: "DELETE" });
      if (!res.ok) throw new Error("Não foi possível remover o logo.");
      setLogoUrl(null);
    } catch (e) {
      setLogoError((e as Error).message);
    } finally {
      setLogoBusy(false);
    }
  }

  useEffect(() => {
    if (!user) return;
    void loadDashboard();
    if (!isBarber) void loadCustomers();
  }, [user, isBarber, loadDashboard, loadCustomers]);

  // A agenda recarrega ao mudar de dia ou de vista; o resto não precisa.
  useEffect(() => {
    if (user) void loadAgenda();
  }, [user, loadAgenda]);

  useEffect(() => {
    if ((tab === "team" || tab === "services" || tab === "hours") && canManageTeam) void loadProfessionals();
  }, [tab, canManageTeam, loadProfessionals]);

  // Atualização automática. O SSE (quando funciona) traz as mudanças de imediato; por baixo há sempre
  // um refresco periódico e outro ao voltar à app (no telemóvel o SSE cai quando a app vai para segundo plano).
  useEffect(() => {
    if (!user) return;
    const refresh = () => {
      loadDashboard().catch(() => undefined);
      loadAgenda().catch(() => undefined);
      pendingReload().catch(() => undefined);
      inboxReload().catch(() => undefined);
      setInboxKey((k) => k + 1);
    };
    const refreshIfVisible = () => {
      if (document.visibilityState === "visible") refresh();
    };
    const timer = window.setInterval(refreshIfVisible, 15_000);
    document.addEventListener("visibilitychange", refreshIfVisible);
    window.addEventListener("focus", refreshIfVisible);
    window.addEventListener("online", refreshIfVisible);
    window.addEventListener("pageshow", refreshIfVisible);
    // Os barbeiros não têm acesso ao SSE; ficam só com o refresco periódico.
    const es = isBarber ? null : new EventSource("/api/v1/business/events");
    if (es) es.onmessage = refresh;
    return () => {
      window.clearInterval(timer);
      document.removeEventListener("visibilitychange", refreshIfVisible);
      window.removeEventListener("focus", refreshIfVisible);
      window.removeEventListener("online", refreshIfVisible);
      window.removeEventListener("pageshow", refreshIfVisible);
      es?.close();
    };
  }, [user, isBarber, loadDashboard, loadAgenda, pendingReload, inboxReload]);

  async function handleLogin(e: React.FormEvent) {
    e.preventDefault();
    setLoginError(null);
    setLoggingIn(true);
    try {
      const res = await fetch("/api/v1/auth/login", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ email, password }),
      });
      if (!res.ok) {
        setLoginError("Credenciais inválidas.");
        return;
      }
      const u = (await res.json()) as AuthUser;
      setPassword("");
      setUser(u);
    } catch {
      setLoginError("Erro de ligação ao servidor.");
    } finally {
      setLoggingIn(false);
    }
  }

  async function handleLogout() {
    await fetch("/api/v1/auth/logout", { method: "POST" });
    setUser(null);
    setTab("home");
    setDashboard(null);
    setAgendaData({ key: "", bookings: [] });
    setCustomers([]);
    setProfessionals([]);
    setSelectedBooking(null);
    setSelectedProfessional(null);
    setEditingProfessional(null);
    setPasswordOpen(false);
    setCurrentPassword("");
    setNextPassword("");
    setNewBarberPassword("");
    setNotice(null);
  }

  async function changeBookingStatus(id: string, status: BookingStatus) {
    setUpdatingStatus(true);
    setActionError(null);
    try {
      const res = await fetch(`/api/v1/business/bookings/${id}/status`, {
        method: "PATCH",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ status }),
      });
      if (res.ok) {
        setSelectedBooking(null);
        await Promise.all([loadDashboard(), loadAgenda(), pendingReload()]);
      } else {
        setActionError("Não foi possível atualizar a marcação. Atualize a agenda e tente novamente.");
      }
    } catch {
      setActionError("Erro de ligação ao servidor.");
    } finally {
      setUpdatingStatus(false);
    }
  }

  async function quickAdvance(id: string, status: BookingStatus) {
    setQuickBusyId(id);
    setNotice(null);
    try {
      const res = await fetch(`/api/v1/business/bookings/${id}/status`, {
        method: "PATCH",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ status }),
      });
      if (res.ok) await Promise.all([loadDashboard(), loadAgenda(), pendingReload()]);
      else setNotice("Não foi possível atualizar a marcação. Atualize a agenda e tente novamente.");
    } catch {
      setNotice("Erro de ligação ao servidor.");
    } finally {
      setQuickBusyId(null);
    }
  }

  async function createProfessionalAccess(e: React.FormEvent) {
    e.preventDefault();
    if (!selectedProfessional) return;
    setCreatingAccess(true);
    setActionError(null);
    try {
      const res = await fetch(`/api/v1/business/professionals/${selectedProfessional.id}/access`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ email: newBarberEmail, password: newBarberPassword }),
      });
      if (!res.ok) {
        const data = (await res.json().catch(() => null)) as { error?: string } | null;
        setActionError(data?.error ?? "Não foi possível criar o acesso.");
        return;
      }
      setSelectedProfessional(null);
      setNewBarberEmail("");
      setNewBarberPassword("");
      setNotice("Acesso criado. O barbeiro já pode entrar com o seu email e palavra-passe.");
      await loadProfessionals();
    } catch {
      setActionError("Erro de ligação ao servidor.");
    } finally {
      setCreatingAccess(false);
    }
  }

  function openProfessionalForm(professional?: ProfessionalAccess) {
    setActionError(null);
    setEditingProfessional(professional ?? "new");
    setProfessionalName(professional?.name ?? "");
    setProfessionalSpecialty(professional?.specialty ?? "");
    setProfessionalActive(professional?.isActive ?? true);
  }

  async function saveProfessional(e: React.FormEvent) {
    e.preventDefault();
    if (!editingProfessional) return;
    setSavingProfessional(true);
    setActionError(null);
    try {
      const isNew = editingProfessional === "new";
      const res = await fetch(isNew ? "/api/v1/business/professionals" : `/api/v1/business/professionals/${editingProfessional.id}`, {
        method: isNew ? "POST" : "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ name: professionalName, specialty: professionalSpecialty, isActive: professionalActive }),
      });
      if (!res.ok) {
        const data = (await res.json().catch(() => null)) as { error?: string } | null;
        setActionError(data?.error ?? "Não foi possível guardar o profissional.");
        return;
      }
      setEditingProfessional(null);
      setNotice(isNew ? "Profissional criado. Defina os serviços e o horário para abrir marcações." : "Profissional atualizado.");
      await loadProfessionals();
    } catch {
      setActionError("Erro de ligação ao servidor.");
    } finally {
      setSavingProfessional(false);
    }
  }

  async function changePassword(e: React.FormEvent) {
    e.preventDefault();
    setSavingPassword(true);
    setActionError(null);
    try {
      const res = await fetch("/api/v1/auth/password", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ currentPassword, newPassword: nextPassword }),
      });
      if (!res.ok) {
        const data = (await res.json().catch(() => null)) as { error?: string } | null;
        setActionError(data?.error ?? "Não foi possível alterar a palavra-passe.");
        return;
      }
      setPasswordOpen(false);
      setCurrentPassword("");
      setNextPassword("");
      setNotice("Palavra-passe alterada com sucesso.");
    } catch {
      setActionError("Erro de ligação ao servidor.");
    } finally {
      setSavingPassword(false);
    }
  }

  if (checkingAuth) {
    return (
      <div className="mx-auto max-w-md space-y-4 p-6 pt-16">
        <Skeleton className="h-10 w-48" />
        <Skeleton className="h-32 w-full" />
      </div>
    );
  }

  if (!user && showReset) {
    return (
      <PasswordResetForm
        token={resetToken}
        initialEmail={email}
        onDone={() => { setShowReset(false); setResetToken(null); window.history.replaceState(null, "", window.location.pathname); }}
        onCancel={() => { setShowReset(false); setResetToken(null); window.history.replaceState(null, "", window.location.pathname); }}
      />
    );
  }

  if (!user && showSignup) {
    return <SignupForm onDone={(u) => { setUser(u); setShowSignup(false); setTab("home"); }} onCancel={() => setShowSignup(false)} />;
  }

  if (!user) {
    return (
      <main className="mx-auto flex min-h-dvh max-w-md flex-col justify-center px-6 py-10">
        <div className="mb-8">
          <VaagoLogo height={40} />
          <h1 className="mt-8 text-[28px] font-bold leading-tight tracking-[-0.03em]">Gestão da barbearia</h1>
          <p className="mt-1.5 text-[15px] text-[var(--color-text-secondary)]">Entre para ver a agenda do dia. O teu tempo. À tua maneira.</p>
        </div>
        <div className="rounded-[24px] bg-[var(--color-surface)] p-6 shadow-[var(--shadow-md)]">
          <form onSubmit={handleLogin} className="space-y-4">
            <div>
              <label htmlFor="biz-email" className="field-label">E-mail</label>
              <input id="biz-email" type="email" required autoComplete="username" value={email} onChange={(e) => setEmail(e.target.value)} className="field" />
            </div>
            <div>
              <label htmlFor="biz-password" className="field-label">Palavra-passe</label>
              <input id="biz-password" type="password" required autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} className="field" />
              <button type="button" onClick={() => { setResetToken(null); setShowReset(true); }} className="mt-2 min-h-[44px] text-[14px] font-semibold underline">
                Esqueci-me da palavra-passe
              </button>
            </div>
            {loginError ? (
              <p role="alert" className="text-[13px] text-[var(--color-error)]">{loginError}</p>
            ) : null}
            <Button type="submit" fullWidth size="lg" isLoading={loggingIn}>
              Entrar
            </Button>
          </form>
          {signupEnabled ? (
            <button type="button" onClick={() => setShowSignup(true)} className="mt-4 min-h-[44px] w-full text-center text-[14px] font-semibold underline">
              Ainda não tens conta? Cria a tua barbearia
            </button>
          ) : null}
        </div>
      </main>
    );
  }

  const tenantName = user.memberships[0]?.tenantName ?? "Barbearia";
  const timezone = dashboard?.timezone ?? "Europe/Lisbon";
  timezoneRef.current = timezone;

  if (isBarber && !user.memberships[0]?.professionalId) {
    return (
      <main className="mx-auto flex min-h-dvh max-w-md flex-col justify-center gap-4 px-6">
        <EmptyState title="Acesso por associar" description="Peça ao responsável da barbearia para associar a sua conta ao seu perfil profissional." />
        <Button variant="secondary" onClick={handleLogout}>Terminar sessão</Button>
      </main>
    );
  }

  return (
    <div className="mx-auto min-h-dvh max-w-2xl pb-32">
      <header className="sticky top-0 z-20 border-b border-[var(--color-border)] bg-[var(--color-surface)]/95 px-5 py-4 backdrop-blur-md">
        <div className="flex items-center justify-between">
          <div className="flex min-w-0 items-center gap-3">
          {logoUrl ? (
            // eslint-disable-next-line @next/next/no-img-element -- data URL pequeno
            <img src={logoUrl} alt="" className="h-10 w-10 shrink-0 rounded-[12px] border border-[var(--color-border)] bg-white object-contain" />
          ) : null}
          <div className="min-w-0">
            <p className="truncate text-[12px] font-medium text-[var(--color-text-secondary)]">
              {tenantName}
            </p>
            <h1 className="text-[20px] font-bold tracking-[-0.02em]">
              {tab === "home"
                ? "Resumo de hoje"
                : tab === "inbox"
                  ? "Mensagens"
                : tab === "agenda"
                  ? "Agenda"
                  : tab === "customers"
                    ? "Clientes"
                    : tab === "services"
                      ? "Serviços"
                      : tab === "team"
                        ? "Acesso da equipa"
                      : tab === "hours"
                        ? "Horários"
                      : tab === "reports"
                        ? "Relatórios"
                      : "Mais"}
            </h1>
          </div>
          </div>
          <div className="flex flex-none items-center gap-2">
            <button
              type="button"
              onClick={() => setTab("inbox")}
              aria-label={inbox.summary.unread > 0 ? `Mensagens, ${inbox.summary.unread} por ler` : "Mensagens"}
              className={`relative flex h-11 w-11 items-center justify-center rounded-full border ${tab === "inbox" ? "border-[var(--color-primary)] bg-[var(--color-primary)] text-[var(--color-on-primary)]" : "border-[var(--color-border)] bg-[var(--color-surface)]"}`}
            >
              <MessageCircle className="h-5 w-5" aria-hidden="true" />
              {inbox.summary.unread > 0 ? (
                <span className="absolute -right-1 -top-1 min-w-[20px] rounded-full bg-[var(--color-danger,#b3261e)] px-1 text-center text-[11px] font-bold leading-[20px] text-white">{inbox.summary.unread > 9 ? "9+" : inbox.summary.unread}</span>
              ) : null}
            </button>
            <StatusBadge tone="primary">{isBarber ? "Barbeiro" : role === "owner" ? "Gestão" : role ?? "equipa"}</StatusBadge>
          </div>
        </div>
      </header>

      {inbox.alert && !pending.alert ? (
        <NewMessageBanner count={inbox.alert.count} onView={() => { inbox.dismissAlert(); setTab("inbox"); }} onDismiss={inbox.dismissAlert} />
      ) : null}
      {pending.alert ? (
        <NewBookingBanner
          count={pending.alert.count}
          customerName={pending.alert.latest.customerName}
          when={formatDayTime(pending.alert.latest.startsAt, dashboard?.timezone ?? "Europe/Lisbon")}
          onView={() => { pending.dismissAlert(); setTab("agenda"); }}
          onDismiss={pending.dismissAlert}
        />
      ) : null}

      <main className="px-5 pt-5">
      <TabTransition tabKey={tab} order={["home","inbox","agenda","customers","services","more","team","hours","reports"].indexOf(tab)} className="space-y-5">
        {notice ? <p role="status" className="rounded-[12px] bg-[var(--color-surface)] p-3 text-[13px] text-[var(--color-success)]">{notice}</p> : null}
        {tab === "home" || tab === "agenda" ? (
          <PendingBookings
          items={pending.items}
          count={pending.count}
          timezone={dashboard?.timezone ?? "Europe/Lisbon"}
          canDecide={canManageTeam}
          busyId={quickBusyId}
          onAccept={(id) => void quickAdvance(id, "confirmed")}
          onDecline={(id) => void quickAdvance(id, "cancelled")}
          onOpen={(item) => { setActionError(null); setSelectedBooking(item); }}
        />
        ) : null}
        {tab === "home" && (inbox.summary.unread > 0 || inbox.summary.openRequests > 0) ? (
          <button type="button" onClick={() => setTab("inbox")} className="flex min-h-[64px] w-full items-center gap-3 rounded-[20px] bg-[var(--color-surface)] p-4 text-left shadow-[var(--shadow-sm)]">
            <MessageCircle className="h-6 w-6 flex-none text-[var(--color-primary)]" aria-hidden="true" />
            <span className="flex-1">
              <span className="block text-[15px] font-bold">
                {inbox.summary.unread > 0 ? `${inbox.summary.unread} ${inbox.summary.unread === 1 ? "conversa por ler" : "conversas por ler"}` : "Mensagens"}
              </span>
              {inbox.summary.openRequests > 0 ? (
                <span className="block text-[13px] text-[var(--color-text-secondary)]">{inbox.summary.openRequests} {inbox.summary.openRequests === 1 ? "pedido de horário por responder" : "pedidos de horário por responder"}</span>
              ) : null}
            </span>
            <span className="text-[13px] font-semibold">Abrir</span>
          </button>
        ) : null}
        {tab === "home" ? <PushNudge onOpen={() => setTab("more")} /> : null}
        {tab === "home" && canManageTeam ? (
          <OnboardingSection refreshKey={tab} onNavigate={setTab} onState={setOnboarding} />
        ) : null}
        {/* O convite para instalar só aparece depois da configuração inicial (ou a quem não a faz: barbeiros). */}
        {tab === "home" && (!canManageTeam || onboarding === "error" || (typeof onboarding === "object" && onboarding.coreDone)) ? (
          <InstallPrompt
            storageKey="vaago:install:business"
            title="Instala a Vaago Gestão"
            description="Fica no ecrã principal, como uma app."
            benefits={["Acesso imediato à agenda", "Notificações de novas marcações (ativas-as na aba Mais)", "Abre em ecrã inteiro, sem a barra do navegador", "Ícone no ecrã principal"]}
          />
        ) : null}
        {tab === "home" ? (
          <>
            <section className="grid grid-cols-2 gap-3">
              <div className="rounded-[20px] bg-[var(--color-ink)] p-4 text-[var(--color-on-ink)] shadow-[var(--shadow-md)]">
                <p className="text-[12px] font-medium opacity-70">
                  Marcações hoje
                </p>
                <p className="mt-1 tabular-nums text-[32px] font-bold leading-none text-[var(--color-accent)]">
                  <CountUp value={dashboard?.totalToday ?? 0} />
                </p>
              </div>
              <div className="rounded-[20px] bg-[var(--color-surface)] shadow-[var(--shadow-sm)] p-4">
                <p className="text-[12px] font-medium text-[var(--color-text-secondary)]">
                  Concluídos
                </p>
                <p className="mt-1 tabular-nums text-[32px] font-bold leading-none">
                  <CountUp value={dashboard?.completedToday ?? 0} />
                </p>
              </div>
              {!isBarber ? <div className="rounded-[20px] bg-[var(--color-surface)] shadow-[var(--shadow-sm)] p-4">
                <p className="text-[12px] font-medium text-[var(--color-text-secondary)]">
                  Receita prevista
                </p>
                <p className="mt-1 tabular-nums text-[20px] font-bold">
                  <CountUp value={dashboard?.expectedRevenueCents ?? 0} format={formatCurrency} />
                </p>
              </div> : null}
              {!isBarber ? <div className="rounded-[20px] bg-[var(--color-surface)] shadow-[var(--shadow-sm)] p-4">
                <p className="text-[12px] font-medium text-[var(--color-text-secondary)]">
                  Receita registada
                </p>
                <p className="mt-1 tabular-nums text-[20px] font-bold text-[var(--color-success)]">
                  <CountUp value={dashboard?.recordedRevenueCents ?? 0} format={formatCurrency} />
                </p>
              </div> : null}
            </section>

            {dashboard?.nextBooking ? (
              <section className="rounded-[20px] bg-[var(--color-surface)] shadow-[var(--shadow-sm)] p-4">
                <div className="flex items-center justify-between">
                  <h2 className="text-[14px] font-semibold">Próximo atendimento</h2>
                  <span className="tabular-nums text-[13px] font-semibold text-[var(--color-primary)]">
                    {formatTime(dashboard.nextBooking.startsAt, timezone)}
                  </span>
                </div>
                <p className="mt-2 text-[15px] font-semibold">
                  {dashboard.nextBooking.customerName}
                </p>
                <p className="text-[13px] text-[var(--color-text-secondary)]">
                  {formatDurationMinutes(dashboard.nextBooking.durationMinutes)}{isBarber ? "" : ` · ${dashboard.nextBooking.professionalName}`}
                </p>
              </section>
            ) : (
              <EmptyState
                title="Sem próximos atendimentos hoje"
                description="Novas marcações feitas pelos clientes aparecerão aqui."
              />
            )}
          </>
        ) : null}

        {tab === "agenda" ? (
          <div className="space-y-4">
            <div role="group" aria-label="Vista da agenda" className="grid grid-cols-3 gap-1 rounded-full bg-[var(--color-surface-secondary)] p-1">
              {([["day", "Dia"], ["week", "Semana"], ["month", "Mês"]] as const).map(([id, label]) => (
                <button
                  key={id}
                  type="button"
                  aria-pressed={agendaView === id}
                  onClick={() => setAgendaView(id)}
                  className={`min-h-[40px] rounded-full text-[14px] font-semibold transition-colors ${agendaView === id ? "bg-[var(--color-surface)] shadow-[var(--shadow-sm)]" : "text-[var(--color-text-secondary)]"}`}
                >
                  {label}
                </button>
              ))}
            </div>
            {agendaView === "day" ? (
              <AgendaPanel
                bookings={agenda}
                date={agendaDate}
                today={todayInTimezone(timezone)}
                timezone={timezone}
                isBarber={isBarber}
                loads={stripLoads}
                busyId={quickBusyId}
                onDateChange={setAgendaDate}
                onOpen={(item) => { setActionError(null); setSelectedBooking(item); }}
                onAdvance={(item) => { const q = QUICK_ACTION[item.status]; if (q) void quickAdvance(item.id, q.next); }}
              />
            ) : (
              <AgendaRange
                view={agendaView}
                date={agendaDate}
                today={todayInTimezone(timezone)}
                timezone={timezone}
                bookings={agenda}
                loading={agendaLoading}
                onDateChange={setAgendaDate}
                onOpenDay={(iso) => { setAgendaDate(iso); setAgendaView("day"); }}
                onOpen={(item) => { setActionError(null); setSelectedBooking(item); }}
              />
            )}
          </div>
        ) : null}

        {tab === "inbox" ? (
          <InboxPanel timezone={dashboard?.timezone ?? "Europe/Lisbon"} canBlock={canManageTeam} refreshKey={inboxKey} onChanged={() => void inboxReload()} />
        ) : null}
        {tab === "customers" && !isBarber ? <CustomersPanel customers={customers} onErased={() => { void loadCustomers(); void loadAgenda(); }} /> : null}

        {tab === "services" && canManageTeam ? (
          <ServicesPanel professionals={professionals.filter((p) => p.isActive)} />
        ) : null}

        {tab === "team" && canManageTeam ? (
          <div className="space-y-3">
            <p className="text-[13px] text-[var(--color-text-secondary)]">Crie perfis profissionais, configure os serviços e horários, e atribua um acesso individual a cada barbeiro.</p>
            <Button fullWidth onClick={() => openProfessionalForm()}>Adicionar profissional</Button>
            {professionals.map((professional) => (
              <div key={professional.id} className="flex items-center justify-between gap-3 rounded-[20px] bg-[var(--color-surface)] shadow-[var(--shadow-sm)] p-4">
                <div className="min-w-0">
                  <p className="text-[15px] font-semibold">{professional.name}{!professional.isActive ? <span className="ml-2 text-[12px] font-normal text-[var(--color-text-secondary)]">Inativo</span> : null}</p>
                  <p className="truncate text-[13px] text-[var(--color-text-secondary)]">{professional.email ?? "Sem acesso"}{professional.specialty ? ` · ${professional.specialty}` : ""}</p>
                </div>
                <div className="flex flex-col gap-2">
                  <Button size="md" variant="secondary" onClick={() => openProfessionalForm(professional)}>Editar</Button>
                  {professional.isActive && !professional.email ? <Button size="md" variant="secondary" onClick={() => { setActionError(null); setSelectedProfessional(professional); }}>Criar acesso</Button> : null}
                </div>
              </div>
            ))}
          </div>
        ) : null}

        {tab === "hours" && canManageTeam ? <SchedulePanel professionals={professionals.filter((p) => p.isActive)} timezone={timezone} /> : null}

        {tab === "reports" ? <ReportsPanel /> : null}
        {tab === "more" ? (
          <div className="space-y-4">
            <div className="rounded-[20px] bg-[var(--color-surface)] shadow-[var(--shadow-sm)] p-4">
              <p className="text-[15px] font-semibold">{user.fullName}</p>
              <p className="text-[13px] text-[var(--color-text-secondary)]">{user.email}</p>
            </div>
            {canManageTeam && requireApproval !== null ? (
              <section aria-label="Aprovação de marcações" className="rounded-[20px] bg-[var(--color-surface)] shadow-[var(--shadow-sm)] p-4 space-y-2">
                <label className="flex min-h-[44px] items-start gap-3 text-[14px]">
                  <input type="checkbox" className="mt-1" checked={requireApproval} disabled={approvalBusy} onChange={(e) => void saveApproval(e.target.checked)} />
                  <span>
                    <span className="block text-[15px] font-semibold">Aceitar marcações manualmente</span>
                    <span className="block text-[13px] text-[var(--color-text-secondary)]">As novas marcações ficam pendentes até as aceitares. O cliente recebe notificação e email quando aceitas.</span>
                  </span>
                </label>
                {approvalError ? <p role="alert" className="text-[13px] text-[var(--color-danger,#b3261e)]">{approvalError}</p> : null}
              </section>
            ) : null}
            {canManageTeam && messagesEnabled !== null ? (
              <section aria-label="Mensagens dos clientes" className="rounded-[20px] bg-[var(--color-surface)] shadow-[var(--shadow-sm)] p-4 space-y-2">
                <label className="flex min-h-[44px] items-start gap-3 text-[14px]">
                  <input type="checkbox" className="mt-1" checked={messagesEnabled} disabled={messagesBusy} onChange={(e) => void saveMessages(e.target.checked)} />
                  <span>
                    <span className="block text-[15px] font-semibold">Receber mensagens e pedidos de horário</span>
                    <span className="block text-[13px] text-[var(--color-text-secondary)]">Os clientes podem pedir um horário e falar contigo na app, em vez de usarem o WhatsApp. Desligado, deixam de poder escrever.</span>
                  </span>
                </label>
              </section>
            ) : null}
            {canManageTeam ? <ShopStatusSection /> : null}
            <NotificationsSection />
            {canManageTeam ? <ShareSection /> : null}
            {canManageTeam ? (
              <section aria-label="Logo da barbearia" className="rounded-[20px] bg-[var(--color-surface)] shadow-[var(--shadow-sm)] p-4 space-y-3">
                <p className="text-[15px] font-semibold">Logo da barbearia</p>
                <LogoUploader name={tenantName} logoUrl={logoUrl} busy={logoBusy} error={logoError} onUpload={saveLogo} onRemove={removeLogo} onError={setLogoError} />
              </section>
            ) : null}
            {canManageTeam ? <CoverSection /> : null}
            <Button fullWidth variant="secondary" onClick={() => setTab("reports")}><BarChart3 className="h-4 w-4" />Relatórios e avaliações</Button>
            {canManageTeam ? <Button fullWidth variant="secondary" onClick={() => setTab("team")}><Users className="h-4 w-4" />Gerir acesso dos barbeiros</Button> : null}
            {canManageTeam ? <Button fullWidth variant="secondary" onClick={() => setTab("hours")}><Calendar className="h-4 w-4" />Horários da equipa</Button> : null}
            <Button fullWidth variant="secondary" onClick={() => { setActionError(null); setPasswordOpen(true); }}><KeyRound className="h-4 w-4" />Alterar palavra-passe</Button>
            <Button fullWidth variant="secondary" onClick={handleLogout}>
              <LogOut className="h-4 w-4" />
              Terminar sessão
            </Button>
          </div>
        ) : null}
      </TabTransition>
      </main>

      <BottomSheet
        open={Boolean(selectedBooking)}
        onClose={() => { setSelectedBooking(null); setActionError(null); }}
        title={selectedBooking?.customerName ?? "Marcação"}
        subtitle={
          selectedBooking
            ? `${formatTime(selectedBooking.startsAt, timezone)} · ${selectedBooking.services.join(" + ")}`
            : ""
        }
      >
        {selectedBooking ? (
          <div className="space-y-2.5">
            {(NEXT_STATUSES[selectedBooking.status] ?? []).filter((status) => !isBarber || status !== "cancelled").map((status) => (
              <Button key={status} fullWidth variant={status === "cancelled" ? "danger" : status === "completed" ? "primary" : "secondary"} isLoading={updatingStatus} disabled={updatingStatus} onClick={() => void changeBookingStatus(selectedBooking.id, status)}>
                {status === "completed" ? <CheckCircle2 className="h-4 w-4" /> : null}
                {status === "checked_in" ? "Registar chegada" : status === "in_progress" ? "Iniciar atendimento" : status === "completed" ? "Concluir atendimento" : status === "no_show" ? "Assinalar falta" : status === "confirmed" ? "Confirmar marcação" : "Cancelar marcação"}
              </Button>
            ))}
            {actionError ? <p role="alert" className="text-[13px] text-[var(--color-error)]">{actionError}</p> : null}
          </div>
        ) : null}
      </BottomSheet>

      <BottomSheet open={Boolean(selectedProfessional)} onClose={() => { setSelectedProfessional(null); setActionError(null); }} title={`Criar acesso · ${selectedProfessional?.name ?? ""}`} subtitle="Defina um email e uma palavra-passe inicial para este barbeiro.">
        <form onSubmit={createProfessionalAccess} className="space-y-3">
          <label className="block text-[13px] font-semibold">Email<input type="email" required value={newBarberEmail} onChange={(e) => setNewBarberEmail(e.target.value)} className="mt-1 min-h-[48px] w-full rounded-[12px] border border-[var(--color-border)] bg-[var(--color-surface)] px-3" /></label>
          <label className="block text-[13px] font-semibold">Palavra-passe inicial<input type="password" required minLength={12} value={newBarberPassword} onChange={(e) => setNewBarberPassword(e.target.value)} className="mt-1 min-h-[48px] w-full rounded-[12px] border border-[var(--color-border)] bg-[var(--color-surface)] px-3" /></label>
          <p className="text-[12px] text-[var(--color-text-secondary)]">Mínimo de 12 caracteres. Partilhe a palavra-passe com o barbeiro por um canal seguro.</p>
          {actionError ? <p role="alert" className="text-[13px] text-[var(--color-error)]">{actionError}</p> : null}
          <Button type="submit" fullWidth isLoading={creatingAccess}>Criar acesso</Button>
        </form>
      </BottomSheet>

      <BottomSheet open={editingProfessional !== null} onClose={() => { setEditingProfessional(null); setActionError(null); }} title={editingProfessional === "new" ? "Novo profissional" : "Editar profissional"}>
        <form onSubmit={saveProfessional} className="space-y-3">
          <label className="block text-[13px] font-semibold">Nome<input required maxLength={120} value={professionalName} onChange={(e) => setProfessionalName(e.target.value)} className="mt-1 min-h-[48px] w-full rounded-[12px] border border-[var(--color-border)] bg-[var(--color-surface)] px-3" /></label>
          <label className="block text-[13px] font-semibold">Especialidade<input maxLength={160} value={professionalSpecialty} onChange={(e) => setProfessionalSpecialty(e.target.value)} className="mt-1 min-h-[48px] w-full rounded-[12px] border border-[var(--color-border)] bg-[var(--color-surface)] px-3" /></label>
          <label className="flex min-h-[44px] items-center gap-3 text-[14px]"><input type="checkbox" checked={professionalActive} onChange={(e) => setProfessionalActive(e.target.checked)} />Ativo para marcações</label>
          {actionError ? <p role="alert" className="text-[13px] text-[var(--color-error)]">{actionError}</p> : null}
          <Button type="submit" fullWidth isLoading={savingProfessional}>Guardar profissional</Button>
        </form>
      </BottomSheet>

      <BottomSheet open={passwordOpen} onClose={() => { setPasswordOpen(false); setActionError(null); }} title="Alterar palavra-passe">
        <form onSubmit={changePassword} className="space-y-3">
          <label className="block text-[13px] font-semibold">Palavra-passe atual<input type="password" required value={currentPassword} onChange={(e) => setCurrentPassword(e.target.value)} className="mt-1 min-h-[48px] w-full rounded-[12px] border border-[var(--color-border)] bg-[var(--color-surface)] px-3" /></label>
          <label className="block text-[13px] font-semibold">Nova palavra-passe<input type="password" required minLength={12} value={nextPassword} onChange={(e) => setNextPassword(e.target.value)} className="mt-1 min-h-[48px] w-full rounded-[12px] border border-[var(--color-border)] bg-[var(--color-surface)] px-3" /></label>
          {actionError ? <p role="alert" className="text-[13px] text-[var(--color-error)]">{actionError}</p> : null}
          <Button type="submit" fullWidth isLoading={savingPassword}>Guardar palavra-passe</Button>
        </form>
      </BottomSheet>

      <BottomNav
        items={[
          { id: "home", label: "Início", icon: <Home className="h-5 w-5" />, active: tab === "home", onClick: () => setTab("home") },
          { id: "agenda", label: "Agenda", icon: <Calendar className="h-5 w-5" />, active: tab === "agenda", badge: pending.count, onClick: () => setTab("agenda") },
          ...(!isBarber ? [
            { id: "customers", label: "Clientes", icon: <Users className="h-5 w-5" />, active: tab === "customers", onClick: () => setTab("customers") },
          ] : []),
          ...(canManageTeam ? [
            { id: "services", label: "Serviços", icon: <Scissors className="h-5 w-5" />, active: tab === "services", onClick: () => setTab("services") },
          ] : []),
          { id: "more", label: "Mais", icon: <MoreHorizontal className="h-5 w-5" />, active: tab === "more" || tab === "team" || tab === "hours" || tab === "reports", onClick: () => setTab("more") },
        ]}
      />
    </div>
  );
}
