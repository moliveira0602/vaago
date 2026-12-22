export class ApiError extends Error {
  constructor(
    message: string,
    public readonly status: number,
  ) {
    super(message);
  }
}

export async function api<T>(path: string, init: { method?: string; body?: unknown } = {}): Promise<T> {
  const init2: RequestInit = { method: init.method ?? "GET", cache: "no-store" };
  if (init.body !== undefined) {
    init2.headers = { "Content-Type": "application/json" };
    init2.body = JSON.stringify(init.body);
  }
  const res = await fetch(`/api/v1${path}`, init2);
  if (!res.ok) {
    let message = "Ocorreu um erro inesperado.";
    try {
      const data = (await res.json()) as { error?: string };
      if (data.error) message = data.error;
    } catch {
      // resposta sem corpo JSON
    }
    throw new ApiError(message, res.status);
  }
  if (res.status === 204) return undefined as T;
  return (await res.json()) as T;
}

export type TenantStatus = "onboarding" | "active" | "suspended";

export interface Overview {
  tenants: Record<TenantStatus, number>;
  bookingsToday: number;
  bookings30d: number;
  activeUsers: number;
  activePushSubscriptions: number;
  queue: Record<string, number>;
  failedJobs7d: number;
  stats: PlatformStats | null;
}

export interface PlatformStats {
  signups7d: number;
  signups30d: number;
  trialing: number;
  trialEndingSoon: number;
  trialExpired: number;
  customers: number;
  bookingsTotal: number;
  users: number;
  inactiveTenants: number;
  mrrCents: number;
  payingTenants: number;
  byPlan: Record<string, number>;
  recentSignups: { slug: string; name: string; status: TenantStatus; plan: string | null; ownerEmail: string | null; createdAt: string }[];
}

export interface TenantRow {
  id: string;
  slug: string;
  name: string;
  status: TenantStatus;
  timezone: string;
  createdAt: string;
  professionals: number;
  members: number;
  bookings30d: number;
  ownerEmail: string | null;
  plan: string | null;
  subscriptionStatus: string | null;
  trialEndsAt: string | null;
  customers: number;
  bookingsTotal: number;
  lastBookingAt: string | null;
}

export interface FlagRow {
  key: string;
  description: string;
  enabledGlobally: boolean;
  updatedAt: string;
}

export interface AuditEvent {
  id: string;
  action: string;
  resourceType: string;
  resourceId: string | null;
  actorEmail: string | null;
  tenantSlug: string | null;
  createdAt: string;
}

export const STATUS_LABEL: Record<TenantStatus, string> = {
  onboarding: "Em configuração",
  active: "Ativo",
  suspended: "Suspenso",
};

export function formatDateTime(iso: string): string {
  return new Intl.DateTimeFormat("pt-PT", { dateStyle: "short", timeStyle: "short" }).format(new Date(iso));
}

export function formatEuro(cents: number): string {
  return new Intl.NumberFormat("pt-PT", { style: "currency", currency: "EUR" }).format(cents / 100);
}

export const BOOKING_STATUS_LABEL: Record<string, string> = {
  pending: "Pendente",
  confirmed: "Confirmada",
  checked_in: "Chegou",
  in_progress: "Em curso",
  completed: "Concluída",
  cancelled: "Cancelada",
  no_show: "Faltou",
};

export interface TenantDetail {
  id: string;
  slug: string;
  name: string;
  status: TenantStatus;
  phone?: string;
  address?: string;
  city?: string;
  createdAt: string;
  domains: string[];
  owners: string[];
  logoUrl: string;
  services: { id: string; name: string; durationMinutes: number; priceCents: number; isActive: boolean }[];
  professionals: { id: string; name: string; specialty?: string; email?: string; isActive: boolean }[];
  recentBookings: { referenceCode: string; startsAt: string; status: string; customerName: string; professionalName: string; totalPriceCents: number }[];
  customers: { name: string; phone: string; bookings: number; spentCents: number }[];
  totals: { bookings30d: number; customers: number; revenue30dCents: number };
  members: { id: string; email: string; name: string; role: string; active: boolean; lastLoginAt: string | null }[];
}

export const ROLE_LABEL: Record<string, string> = { owner: "Dono", manager: "Gerente", barber: "Barbeiro", admin: "Admin" };
export const PLAN_LABEL: Record<string, string> = { solo: "Solo", studio: "Studio", business: "Business", legacy: "Interno" };

export interface Page { total: number; page: number; pageSize: number }
export interface UserRow {
  id: string; email: string; fullName: string; isSuperadmin: boolean; isActive: boolean;
  lastLoginAt: string | null; createdAt: string; activeSessions: number;
  memberships: { slug: string; name: string; role: string; active: boolean }[];
}
export interface CustomerRow {
  id: string; name: string; phone: string; email: string | null; marketingOptIn: boolean; erased: boolean;
  createdAt: string; tenantSlug: string; tenantName: string; bookings: number; lastBookingAt: string | null;
}
export interface BookingRow {
  id: string; referenceCode: string; status: string; startsAt: string; priceCents: number; source: string; createdAt: string;
  tenantSlug: string; tenantName: string; timezone: string; customerName: string; customerPhone: string; professional: string; services: string;
}
export interface DeliveryRow {
  id: string; event: string; channel: string; status: string; attempts: number; skipReason: string | null; lastError: string | null;
  createdAt: string; sentAt: string | null; recipient: string; tenantSlug: string;
}
export interface FailedJob {
  id: number; kind: string; state: string; attempt: number; maxAttempts: number; createdAt: string; finalizedAt: string | null; lastError: string | null;
}

/** Monta a query string sem valores vazios. */
export function qs(params: Record<string, string | number | undefined>): string {
  const sp = new URLSearchParams();
  for (const [k, v] of Object.entries(params)) if (v !== undefined && v !== "") sp.set(k, String(v));
  const out = sp.toString();
  return out ? `?${out}` : "";
}
