import type {
  AvailabilitySlot,
  ProfessionalProfile,
  ServiceItem,
  TenantPublicProfile,
} from "@vaggo/types";

export interface ReviewInfo {
  rating: number;
  comment?: string;
  createdAt: string;
}

export interface BookingCreatedResponse {
  review?: ReviewInfo | undefined;
  id: string;
  referenceCode: string;
  accessToken: string;
  status: string;
  version: number;
  startsAt: string;
  endsAt: string;
  totalDurationMinutes: number;
  totalPriceCents: number;
  professionalId: string;
  professionalName: string;
}

export interface BookingDetails extends Omit<BookingCreatedResponse, "accessToken"> {
  customerName: string;
  services: string[];
}

async function parseJsonOrThrow<T>(res: Response): Promise<T> {
  if (!res.ok) {
    let msg = "Ocorreu um erro inesperado.";
    try {
      const err = (await res.json()) as { error?: string };
      if (err.error) msg = err.error;
    } catch {
      // ignorar
    }
    const error = new Error(msg) as Error & { status?: number };
    error.status = res.status;
    throw error;
  }
  return res.json() as Promise<T>;
}

export async function fetchPublicTenant(): Promise<TenantPublicProfile> {
  const res = await fetch("/api/v1/public/tenant", { cache: "no-store" });
  return parseJsonOrThrow<TenantPublicProfile>(res);
}

export async function fetchPublicServices(): Promise<ServiceItem[]> {
  const res = await fetch("/api/v1/public/services", { cache: "no-store" });
  const data = await parseJsonOrThrow<{ services: ServiceItem[] }>(res);
  return data.services;
}

export async function fetchPublicProfessionals(): Promise<ProfessionalProfile[]> {
  const res = await fetch("/api/v1/public/professionals", { cache: "no-store" });
  const data = await parseJsonOrThrow<{ professionals: ProfessionalProfile[] }>(res);
  return data.professionals;
}

export async function fetchAvailability(params: {
  date: string;
  serviceIds: string[];
  professionalId?: string | null;
}): Promise<AvailabilitySlot[]> {
  const qs = new URLSearchParams({
    date: params.date,
    serviceIds: params.serviceIds.join(","),
  });
  if (params.professionalId) {
    qs.set("professionalId", params.professionalId);
  }
  const res = await fetch(`/api/v1/public/availability?${qs.toString()}`, {
    cache: "no-store",
  });
  const data = await parseJsonOrThrow<{ slots: AvailabilitySlot[] }>(res);
  return data.slots;
}

export async function createPublicBooking(payload: {
  serviceIds: string[];
  professionalId: string | null;
  startsAt: string;
  customerName: string;
  customerPhone: string;
  customerEmail?: string;
  marketingOptIn: boolean;
}): Promise<BookingCreatedResponse> {
  const res = await fetch("/api/v1/public/bookings", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(payload),
  });
  return parseJsonOrThrow<BookingCreatedResponse>(res);
}

export async function cancelPublicBooking(
  referenceCode: string,
  token: string,
  reason = "Cancelado pelo cliente",
): Promise<void> {
  const res = await fetch(`/api/v1/public/bookings/${encodeURIComponent(referenceCode)}/cancel`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ token, reason }),
  });
  if (!res.ok) {
    await parseJsonOrThrow(res);
  }
}

export async function fetchRescheduleAvailability(referenceCode: string, token: string, date: string): Promise<AvailabilitySlot[]> {
  const qs = new URLSearchParams({ date });
  const res = await fetch(`/api/v1/public/bookings/${encodeURIComponent(referenceCode)}/availability?${qs}`, {
    cache: "no-store", headers: { Authorization: `Bearer ${token}` },
  });
  const data = await parseJsonOrThrow<{ slots: AvailabilitySlot[] }>(res);
  return data.slots;
}

export async function reschedulePublicBooking(referenceCode: string, token: string, startsAt: string, professionalId: string, expectedVersion: number): Promise<BookingDetails> {
  const res = await fetch(`/api/v1/public/bookings/${encodeURIComponent(referenceCode)}/reschedule`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ token, startsAt, professionalId, expectedVersion }),
  });
  return parseJsonOrThrow<BookingDetails>(res);
}

export async function redeemBookingHandoff(code: string): Promise<{ referenceCode: string; accessToken: string }> {
  const res = await fetch("/api/v1/public/handoff/redeem", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ code }),
  });
  return parseJsonOrThrow(res);
}

export async function requestPhoneRecovery(phone: string): Promise<void> {
  const res = await fetch("/api/v1/public/recovery/request", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ phone }),
  });
  await parseJsonOrThrow<unknown>(res);
}

export async function verifyPhoneRecovery(phone: string, code: string): Promise<{ referenceCode: string; accessToken: string }> {
  const res = await fetch("/api/v1/public/recovery/verify", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ phone, code }),
  });
  return parseJsonOrThrow(res);
}

export async function fetchBookingByToken(referenceCode: string, token: string): Promise<BookingDetails> {
  const res = await fetch(`/api/v1/public/bookings/${encodeURIComponent(referenceCode)}`, {
    cache: "no-store",
    headers: { Authorization: `Bearer ${token}` },
  });
  return parseJsonOrThrow(res);
}

export async function submitReview(referenceCode: string, token: string, rating: number, comment: string): Promise<void> {
  const res = await fetch(`/api/v1/public/bookings/${encodeURIComponent(referenceCode)}/review`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ token, rating, comment }),
  });
  await parseJsonOrThrow<unknown>(res);
}

// ---------------------------------------------------------------------------
// Mensagens com a barbearia e pedidos de horário (sem conta: referência + token)
// ---------------------------------------------------------------------------

export interface ProposalView {
  id: string;
  professionalId: string;
  professionalName: string;
  startsAt: string;
  status: "open" | "accepted" | "expired" | "withdrawn";
  expiresAt: string;
}

export interface ChatMessage {
  id: string;
  sender: "customer" | "staff" | "system";
  kind: "request" | "text" | "quick" | "proposal" | "system";
  body: string;
  createdAt: string;
  proposals?: ProposalView[];
}

export interface ChatThread {
  reference: string;
  kind: "request" | "booking";
  status: "open" | "booked" | "declined" | "closed";
  unread: number;
  messages: ChatMessage[];
  booking?: { referenceCode: string; status: string; startsAt: string };
  canWrite: boolean;
  quickActions?: Array<"late_10" | "late_20" | "arriving">;
}

export interface TimeRequestPayload {
  serviceIds: string[];
  preferredDate?: string;
  preferredPart: "any" | "morning" | "afternoon" | "evening";
  note: string;
  customerName: string;
  customerPhone: string;
  customerEmail: string;
  /** Campo-isco: tem de seguir vazio. */
  website: string;
}

const authHeaders = (token: string) => ({ Authorization: `Bearer ${token}` });
const convUrl = (reference: string) => `/api/v1/public/conversations/${encodeURIComponent(reference)}`;

export async function createTimeRequest(payload: TimeRequestPayload): Promise<{ id: string; referenceCode: string; accessToken: string }> {
  const res = await fetch("/api/v1/public/requests", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(payload),
  });
  return parseJsonOrThrow(res);
}

export async function fetchChatThread(reference: string, token: string): Promise<ChatThread> {
  const res = await fetch(convUrl(reference), { cache: "no-store", headers: authHeaders(token) });
  return parseJsonOrThrow<ChatThread>(res);
}

async function postChat(reference: string, token: string, path: string, body: Record<string, unknown>): Promise<Response> {
  const res = await fetch(`${convUrl(reference)}${path}`, {
    method: "POST",
    headers: { "Content-Type": "application/json", ...authHeaders(token) },
    body: JSON.stringify(body),
  });
  if (!res.ok) await parseJsonOrThrow(res);
  return res;
}

export async function sendChatMessage(reference: string, token: string, body: string): Promise<void> {
  await postChat(reference, token, "/messages", { body });
}

export async function sendChatQuick(reference: string, token: string, action: string): Promise<void> {
  await postChat(reference, token, "/quick", { action });
}

export async function markChatRead(reference: string, token: string): Promise<void> {
  await postChat(reference, token, "/read", {});
}

export async function acceptChatProposal(reference: string, token: string, proposalId: string): Promise<{ booking: BookingCreatedResponse }> {
  const res = await postChat(reference, token, `/proposals/${encodeURIComponent(proposalId)}/accept`, {});
  return res.json() as Promise<{ booking: BookingCreatedResponse }>;
}
