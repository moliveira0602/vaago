import type { BookingStatus } from "@vaggo/types";

export interface AgendaBooking {
  id: string;
  referenceCode: string;
  status: BookingStatus;
  startsAt: string;
  endsAt: string;
  durationMinutes: number;
  priceCents: number;
  customerName: string;
  customerPhone: string;
  professionalId: string;
  professionalName: string;
  services: string[];
}

/** Marcação à espera de confirmação, de qualquer dia. */
export interface PendingBooking extends AgendaBooking {
  createdAt: string;
}

export function formatDayTime(iso: string, timezone: string): string {
  const day = new Intl.DateTimeFormat("pt-PT", { weekday: "short", day: "numeric", month: "short", timeZone: timezone }).format(new Date(iso)).replace(/\./g, "");
  return `${day} às ${formatTime(iso, timezone)}`;
}

export interface CustomerRow {
  id: string;
  fullName: string;
  phoneE164: string;
  email?: string;
  visitsCount: number;
  totalPaidCents: number;
}

export const STATUS_LABELS: Record<BookingStatus, string> = {
  pending: "Pendente",
  confirmed: "Confirmada",
  checked_in: "Chegou",
  in_progress: "Em curso",
  completed: "Concluída",
  cancelled: "Cancelada",
  no_show: "Falta",
};

export const STATUS_TONE: Record<BookingStatus, "neutral" | "success" | "warning" | "error" | "primary"> = {
  pending: "warning",
  confirmed: "primary",
  checked_in: "primary",
  in_progress: "warning",
  completed: "success",
  cancelled: "error",
  no_show: "error",
};

/** Próximo passo natural de cada marcação, para a ação rápida na agenda. */
export const QUICK_ACTION: Partial<Record<BookingStatus, { next: BookingStatus; label: string }>> = {
  pending: { next: "confirmed", label: "Confirmar" },
  confirmed: { next: "checked_in", label: "Registar chegada" },
  checked_in: { next: "in_progress", label: "Iniciar" },
  in_progress: { next: "completed", label: "Concluir" },
};

export function formatTime(iso: string, timezone: string): string {
  return new Intl.DateTimeFormat("pt-PT", { hour: "2-digit", minute: "2-digit", timeZone: timezone }).format(new Date(iso));
}
