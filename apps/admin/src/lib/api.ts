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
}
