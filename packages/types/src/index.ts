export type BookingStatus =
  | "pending"
  | "confirmed"
  | "checked_in"
  | "in_progress"
  | "completed"
  | "cancelled"
  | "no_show";

export type UserRole =
  | "superadmin"
  | "owner"
  | "manager"
  | "receptionist"
  | "barber";

export type TenantStatus = "active" | "suspended" | "onboarding";

export interface TenantBranding {
  logoUrl?: string;
  coverPhotoUrl?: string;
  primaryColor: string;
  primaryDarkColor: string;
  primaryLightColor: string;
  backgroundColor: string;
  surfaceColor: string;
}

export interface TenantPublicProfile {
  id: string;
  slug: string;
  name: string;
  status: TenantStatus;
  timezone: string;
  locale: string;
  currency: string;
  address?: string;
  city?: string;
  phone?: string;
  cancellationNoticeHours: number;
  cancellationPolicyText?: string;
  branding: TenantBranding;
  rating?: { average: number; count: number };
  /** Aviso manual da barbearia (Aberta/Fechada + nota). Só informa: não bloqueia marcações. */
  shopStatus?: ShopStatus;
  /** Mensagens e pedidos de horário ligados (a barbearia pode desligá-los). Ausente = ligado. */
  messagesEnabled?: boolean;
}

export interface ShopStatus {
  mode: "open" | "closed";
  message?: string;
  /** Fim do aviso (ISO). Ausente = até a barbearia o mudar. */
  until?: string;
}

export interface ServiceItem {
  id: string;
  categoryId?: string;
  name: string;
  description?: string;
  durationMinutes: number;
  bufferAfterMinutes: number;
  priceCents: number;
  imageUrl?: string;
  professionalIds: string[];
}

export interface ProfessionalProfile {
  id: string;
  name: string;
  specialty?: string;
  avatarUrl?: string;
  serviceIds: string[];
}

export interface AvailabilitySlot {
  startsAt: string;
  endsAt: string;
  professionalId: string;
  period: "morning" | "afternoon" | "evening";
}

export interface BookingSummary {
  id: string;
  referenceCode: string;
  status: BookingStatus;
  startsAt: string;
  endsAt: string;
  totalDurationMinutes: number;
  totalPriceCents: number;
  professional: {
    id: string;
    name: string;
    avatarUrl?: string;
  };
  services: Array<{
    id: string;
    name: string;
    durationMinutes: number;
    priceCents: number;
  }>;
  customer: {
    name: string;
    phoneE164: string;
  };
  cancellationPolicyText?: string;
}

export interface AuthUser {
  id: string;
  email: string;
  fullName: string;
  isSuperadmin: boolean;
  isDemo?: boolean;
  memberships: Array<{
    tenantId: string;
    tenantSlug: string;
    tenantName: string;
    role: UserRole;
    professionalId?: string;
  }>;
}
