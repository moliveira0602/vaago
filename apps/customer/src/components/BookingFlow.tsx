"use client";

import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import Image from "next/image";
import {
  ArrowLeft,
  Bell,
  CalendarPlus,
  Check,
  CheckCircle2,
  ChevronRight,
  Clock,
  MessageCircle,
  Sparkles,
  UserCheck,
  XCircle,
} from "lucide-react";
import {
  Avatar,
  BottomSheet,
  Button,
  EmptyState,
  Skeleton,
  TimeSlotChip,
  VaagoLogo,
  StepBars,
  GsapStagger,
  StaggerList,
  StaggerItem,
  InstallPrompt,
  currentSource,
  newFlowId,
  trackEvent,
  TabTransition,
  useOnline,
} from "@vaggo/ui";
import { formatCurrency, formatDurationMinutes } from "@vaggo/config";
import { ReviewCard } from "./ReviewCard";
import { createBookingSchema } from "@vaggo/validation";
import type {
  AvailabilitySlot,
  ProfessionalProfile,
  ServiceItem,
  TenantPublicProfile,
} from "@vaggo/types";
import {
  cancelPublicBooking,
  createPublicBooking,
  fetchAvailability,
  fetchPublicProfessionals,
  fetchPublicServices,
  fetchPublicTenant,
  fetchBookingByToken,
  fetchRescheduleAvailability,
  redeemBookingHandoff,
  requestPhoneRecovery,
  verifyPhoneRecovery,
  reschedulePublicBooking,
  type BookingCreatedResponse,
} from "../lib/api";
import { downloadBookingIcs } from "../lib/ics";
import { SmartInstallAssistant } from "./SmartInstallAssistant";
import { ShowcaseHome } from "./ShowcaseHome";
import { DesktopShell } from "./DesktopShell";
import { ShopStatusBanner } from "./ShopStatusBanner";
import { ChatSheet } from "./ChatSheet";
import { RequestSheet } from "./RequestSheet";
import { useChatThread } from "./useChatThread";
import { clearSavedRequest, consumeChatLink, loadSavedRequest, saveRequest, type SavedRequest } from "../lib/chatStorage";
import motionStyles from "./BookingFlow.module.css";

type Step = 1 | 2 | 3 | 4 | 5 | 6;

const bookingStorageKey = (tenantId: string) => `vaggo:booking:${tenantId}`;

function saveBookingAccess(tenantId: string, referenceCode: string, accessToken: string) {
  try {
    localStorage.setItem(bookingStorageKey(tenantId), JSON.stringify({ referenceCode, accessToken }));
  } catch {
    // O fluxo continua mesmo quando o browser bloqueia armazenamento local.
  }
}

function buildUpcomingDays(count = 14, timezone = "Europe/Lisbon") {
  const days: Array<{ iso: string; weekday: string; dayNum: string; label: string }> = [];
  const parts = new Intl.DateTimeFormat("en-GB", {
    timeZone: timezone, year: "numeric", month: "2-digit", day: "2-digit",
  }).formatToParts(new Date());
  const datePart = (type: string) => Number(parts.find((part) => part.type === type)?.value);
  const base = new Date(Date.UTC(datePart("year"), datePart("month") - 1, datePart("day")));
  for (let i = 0; i < count; i++) {
    const d = new Date(base);
    d.setUTCDate(base.getUTCDate() + i);
    const iso = d.toISOString().slice(0, 10);
    const weekday = new Intl.DateTimeFormat("pt-PT", { weekday: "short", timeZone: "UTC" })
      .format(d)
      .replace(".", "");
    const dayNum = String(d.getUTCDate());
    const label = i === 0 ? "Hoje" : i === 1 ? "Amanhã" : `${weekday} ${dayNum}`;
    days.push({ iso, weekday, dayNum, label });
  }
  return days;
}

const SERVICE_PHOTOS = ["/images/barber-card.png", "/images/barber-detail.png", "/images/barber-promo.png"];

function formatSlotTime(iso: string, timezone: string): string {
  return new Intl.DateTimeFormat("pt-PT", {
    hour: "2-digit",
    minute: "2-digit",
    timeZone: timezone,
  }).format(new Date(iso));
}

function formatFullDate(iso: string, timezone: string): string {
  const text = new Intl.DateTimeFormat("pt-PT", {
    weekday: "long",
    day: "numeric",
    month: "long",
    timeZone: timezone,
  }).format(new Date(iso));
  return text.charAt(0).toUpperCase() + text.slice(1);
}

// Aceita o código com espaços, minúsculas ou sem o prefixo "BK-".
function normalizeHandoffCode(raw: string): string {
  const code = raw.replace(/\s+/g, "").toUpperCase();
  return code.startsWith("BK-") ? code : `BK-${code.replace(/^BK/, "")}`;
}

export function BookingFlow() {
  const [step, setStep] = useState<Step>(1);
  const [loadingInitial, setLoadingInitial] = useState(true);
  const [loadError, setLoadError] = useState<string | null>(null);

  const [tenant, setTenant] = useState<TenantPublicProfile | null>(null);
  const [services, setServices] = useState<ServiceItem[]>([]);
  const [professionals, setProfessionals] = useState<ProfessionalProfile[]>([]);

  // Estado do fluxo de marcação
  const [selectedServiceIds, setSelectedServiceIds] = useState<string[]>([]);
  const [selectedProfId, setSelectedProfId] = useState<string | null>(null); // null = qualquer disponível
  const upcomingDays = useMemo(() => buildUpcomingDays(14, tenant?.timezone), [tenant?.timezone]);
  const [selectedDate, setSelectedDate] = useState<string>("");
  const [slots, setSlots] = useState<AvailabilitySlot[]>([]);
  const [loadingSlots, setLoadingSlots] = useState(false);
  const [selectedSlot, setSelectedSlot] = useState<AvailabilitySlot | null>(null);

  // Dados do cliente (Ecrã 05)
  const [customerName, setCustomerName] = useState("");
  const [customerPhone, setCustomerPhone] = useState("+351");
  const [customerEmail, setCustomerEmail] = useState("");
  const [marketingOptIn, setMarketingOptIn] = useState(false);
  const [formError, setFormError] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);

  // Confirmação (Ecrã 06)
  const online = useOnline();
  // Medição do funil, sem dados pessoais: o identificador do fluxo só existe em memória (ver @vaggo/ui analytics).
  const flowIdRef = useRef("");
  const flowStartRef = useRef<number | null>(null);
  const prevStepRef = useRef<Step>(1);
  useEffect(() => {
    const prev = prevStepRef.current;
    prevStepRef.current = step;
    if (!flowIdRef.current || (step === 1 && prev === 6)) {
      flowIdRef.current = newFlowId(); // nova marcação na mesma visita = novo fluxo
      flowStartRef.current = null;
    }
    if (step >= 2 && step <= 5 && flowStartRef.current === null) flowStartRef.current = Date.now();
    if (step <= 5) trackEvent("booking_step", { step, flowId: flowIdRef.current, source: currentSource() });
  }, [step]);

  const [confirmed, setConfirmed] = useState<BookingCreatedResponse | null>(null);
  const [confirmedServiceNames, setConfirmedServiceNames] = useState<string[]>([]);
  const [handoffInput, setHandoffInput] = useState("");
  const [handoffError, setHandoffError] = useState<string | null>(null);
  const [redeemingHandoff, setRedeemingHandoff] = useState(false);
  const [manageOpen, setManageOpen] = useState(false);
  const [pushAssistantOpen, setPushAssistantOpen] = useState(false);
  const [cancelling, setCancelling] = useState(false);
  const [cancelledDone, setCancelledDone] = useState(false);
  const [rescheduleOpen, setRescheduleOpen] = useState(false);
  const [rescheduleDate, setRescheduleDate] = useState("");
  const [rescheduleSlots, setRescheduleSlots] = useState<AvailabilitySlot[]>([]);
  const [rescheduleSlot, setRescheduleSlot] = useState<AvailabilitySlot | null>(null);
  const [loadingRescheduleSlots, setLoadingRescheduleSlots] = useState(false);
  const [savingReschedule, setSavingReschedule] = useState(false);
  const [rescheduleError, setRescheduleError] = useState<string | null>(null);
  const [rescheduledNotice, setRescheduledNotice] = useState(false);

  // Mensagens com a barbearia: pedido de horário (PD-…) e conversa da marcação (VG-…).
  const [savedRequest, setSavedRequest] = useState<SavedRequest | null>(null);
  const [requestOpen, setRequestOpen] = useState(false);
  const [chatOpen, setChatOpen] = useState<"request" | "booking" | null>(null);
  const messagesOn = tenant?.messagesEnabled !== false;
  const requestChat = useChatThread(messagesOn && savedRequest ? savedRequest.referenceCode : null, savedRequest?.accessToken ?? null);
  // Se o pedido guardado já não existe no servidor (por exemplo, dados eliminados), esquece-o.
  useEffect(() => {
    if (requestChat.gone && tenant) {
      clearSavedRequest(tenant.id);
      setSavedRequest(null);
      setChatOpen((c) => (c === "request" ? null : c));
    }
  }, [requestChat.gone, tenant]);
  const bookingChat = useChatThread(messagesOn && confirmed && !cancelledDone ? confirmed.referenceCode : null, confirmed?.accessToken ?? null, 30000);

  useEffect(() => {
    let active = true;
    async function load() {
      try {
        const [t, svcs, profs] = await Promise.all([
          fetchPublicTenant(),
          fetchPublicServices(),
          fetchPublicProfessionals(),
        ]);
        if (!active) return;
        setTenant(t);
        setServices(svcs);
        setProfessionals(profs);
        // Link vindo de um e-mail da barbearia (?c=REF&t=TOKEN): guarda o acesso e abre a conversa.
        const link = consumeChatLink();
        if (link?.referenceCode.startsWith("VG-")) saveBookingAccess(t.id, link.referenceCode, link.accessToken);
        if (link?.referenceCode.startsWith("PD-")) saveRequest(t.id, link);
        setSavedRequest(loadSavedRequest(t.id));
        if (link?.referenceCode.startsWith("PD-")) setChatOpen("request");
        try {
          const saved = localStorage.getItem(bookingStorageKey(t.id));
          if (saved) {
            const { referenceCode, accessToken } = JSON.parse(saved) as { referenceCode: string; accessToken: string };
            const details = await fetchBookingByToken(referenceCode, accessToken);
            if (active) {
              setConfirmed({ ...details, accessToken });
              setConfirmedServiceNames(details.services);
              setCancelledDone(details.status === "cancelled");
              if (link?.referenceCode.startsWith("VG-")) {
                setStep(6);
                setChatOpen("booking");
              }
            }
          }
        } catch {
          try {
            localStorage.removeItem(bookingStorageKey(t.id));
          } catch {
            // Armazenamento indisponível neste browser.
          }
        }
      } catch (err) {
        if (!active) return;
        setLoadError(err instanceof Error ? err.message : "Não foi possível carregar a barbearia.");
      } finally {
        if (active) setLoadingInitial(false);
      }
    }
    void load();
    return () => {
      active = false;
    };
  }, []);

  useEffect(() => {
    if (tenant) setSelectedDate(upcomingDays[0]?.iso ?? "");
  }, [tenant, upcomingDays]);

  const selectedServices = useMemo(
    () => services.filter((s) => selectedServiceIds.includes(s.id)),
    [services, selectedServiceIds],
  );

  const totalDuration = useMemo(
    () => selectedServices.reduce((acc, s) => acc + s.durationMinutes, 0),
    [selectedServices],
  );

  const totalPriceCents = useMemo(
    () => selectedServices.reduce((acc, s) => acc + s.priceCents, 0),
    [selectedServices],
  );

  const eligibleProfessionals = useMemo(() => {
    if (selectedServiceIds.length === 0) return professionals;
    return professionals.filter((p) =>
      selectedServiceIds.every((sid) => p.serviceIds.includes(sid)),
    );
  }, [professionals, selectedServiceIds]);

  // Carregar disponibilidade real ao entrar no Ecrã 04 ou mudar data
  useEffect(() => {
    if (step !== 4 || selectedServiceIds.length === 0 || !selectedDate) return;
    let active = true;
    setLoadingSlots(true);
    setSelectedSlot(null);
    fetchAvailability({
      date: selectedDate,
      serviceIds: selectedServiceIds,
      professionalId: selectedProfId,
    })
      .then((res) => {
        if (active) setSlots(res);
      })
      .catch(() => {
        if (active) setSlots([]);
      })
      .finally(() => {
        if (active) setLoadingSlots(false);
      });
    return () => {
      active = false;
    };
  }, [step, selectedDate, selectedServiceIds, selectedProfId]);

  useEffect(() => {
    if (!rescheduleOpen || !rescheduleDate || !confirmed) return;
    let active = true;
    setLoadingRescheduleSlots(true);
    setRescheduleSlot(null);
    setRescheduleError(null);
    fetchRescheduleAvailability(confirmed.referenceCode, confirmed.accessToken, rescheduleDate)
      .then((items) => { if (active) setRescheduleSlots(items); })
      .catch((err) => {
        if (active) {
          setRescheduleSlots([]);
          setRescheduleError(err instanceof Error ? err.message : "Não foi possível carregar horários.");
        }
      })
      .finally(() => { if (active) setLoadingRescheduleSlots(false); });
    return () => { active = false; };
  }, [rescheduleOpen, rescheduleDate, confirmed?.referenceCode, confirmed?.accessToken]);

  function toggleService(id: string) {
    setSelectedServiceIds((prev) =>
      prev.includes(id) ? prev.filter((item) => item !== id) : [...prev, id],
    );
  }

  function goFromServicesNext() {
    if (selectedServiceIds.length === 0) return;
    if (eligibleProfessionals.length <= 1) {
      setSelectedProfId(eligibleProfessionals[0]?.id ?? null);
      setStep(4);
    } else {
      setStep(3);
    }
  }

  async function handleConfirmBooking(e: React.FormEvent) {
    e.preventDefault();
    if (!selectedSlot) return;
    setFormError(null);
    if (!navigator.onLine) {
      setFormError("Sem ligação à internet. Volta a tentar quando tiveres rede: só confirmamos horários com o servidor.");
      return;
    }

    const parsed = createBookingSchema.safeParse({
      serviceIds: selectedServiceIds,
      professionalId: selectedProfId ?? selectedSlot.professionalId,
      startsAt: selectedSlot.startsAt,
      customerName,
      customerPhone,
      customerEmail,
      marketingOptIn,
    });

    if (!parsed.success) {
      setFormError(parsed.error.issues[0]?.message ?? "Verifique os dados introduzidos.");
      return;
    }

    setSubmitting(true);
    try {
      const res = await createPublicBooking({
        serviceIds: parsed.data.serviceIds,
        professionalId: parsed.data.professionalId,
        startsAt: parsed.data.startsAt,
        customerName: parsed.data.customerName,
        customerPhone: parsed.data.customerPhone,
        ...(parsed.data.customerEmail ? { customerEmail: parsed.data.customerEmail } : {}),
        marketingOptIn: parsed.data.marketingOptIn,
      });
      setConfirmed(res);
      trackEvent("booking_done", {
        flowId: flowIdRef.current,
        durationS: (Date.now() - (flowStartRef.current ?? Date.now())) / 1000,
        source: currentSource(),
      });
      setRescheduledNotice(false);
      setConfirmedServiceNames(selectedServices.map((service) => service.name));
      if (tenant) saveBookingAccess(tenant.id, res.referenceCode, res.accessToken);
      setCancelledDone(false);
      setStep(6);
    } catch (err) {
      const apiErr = err as Error & { status?: number };
      if (apiErr.status === 409) {
        setFormError("Este horário acabou de ser reservado. Escolha outro horário disponível.");
        setStep(4);
      } else {
        setFormError(apiErr.message || "Não foi possível confirmar a marcação.");
      }
    } finally {
      setSubmitting(false);
    }
  }

  async function openRecoveredBooking(referenceCode: string, accessToken: string) {
    const details = await fetchBookingByToken(referenceCode, accessToken);
    setConfirmed({ ...details, accessToken });
    setRescheduledNotice(false);
    setConfirmedServiceNames(details.services);
    setCancelledDone(details.status === "cancelled");
    if (tenant) saveBookingAccess(tenant.id, referenceCode, accessToken);
    setStep(6);
  }

  async function handleRedeemHandoff(e: React.FormEvent) {
    e.preventDefault();
    setHandoffError(null);
    setRedeemingHandoff(true);
    try {
      const { referenceCode, accessToken } = await redeemBookingHandoff(normalizeHandoffCode(handoffInput));
      await openRecoveredBooking(referenceCode, accessToken);
      setHandoffInput("");
    } catch {
      setHandoffError("Código não encontrado ou expirado. Confirme-o ou peça um novo à barbearia.");
    } finally {
      setRedeemingHandoff(false);
    }
  }

  async function handleVerifyPhone(phone: string, code: string) {
    const { referenceCode, accessToken } = await verifyPhoneRecovery(phone, code);
    await openRecoveredBooking(referenceCode, accessToken);
  }

  async function handleCancelBooking() {
    if (!confirmed) return;
    setCancelling(true);
    try {
      await cancelPublicBooking(confirmed.referenceCode, confirmed.accessToken);
      setCancelledDone(true);
      setManageOpen(false);
    } catch (err) {
      setFormError(err instanceof Error ? err.message : "Erro ao cancelar.");
    } finally {
      setCancelling(false);
    }
  }

  async function handleReschedule() {
    if (!confirmed || !rescheduleSlot) return;
    setSavingReschedule(true);
    setRescheduleError(null);
    try {
      const details = await reschedulePublicBooking(confirmed.referenceCode, confirmed.accessToken, rescheduleSlot.startsAt, rescheduleSlot.professionalId, confirmed.version);
      setConfirmed({ ...details, accessToken: confirmed.accessToken });
      setRescheduleOpen(false);
      setRescheduleSlot(null);
      setRescheduledNotice(true);
    } catch (err) {
      setRescheduleError(err instanceof Error ? err.message : "Não foi possível reagendar.");
    } finally {
      setSavingReschedule(false);
    }
  }

  // O cliente aceitou um horário proposto: a marcação já está confirmada; passa ao bilhete e mantém a conversa.
  async function handleProposalAccepted(booking: BookingCreatedResponse) {
    if (!tenant) return;
    saveBookingAccess(tenant.id, booking.referenceCode, booking.accessToken);
    clearSavedRequest(tenant.id);
    setSavedRequest(null);
    setChatOpen(null);
    setCancelledDone(false);
    setConfirmed(booking);
    try {
      const details = await fetchBookingByToken(booking.referenceCode, booking.accessToken);
      setConfirmed({ ...details, accessToken: booking.accessToken });
      setConfirmedServiceNames(details.services);
    } catch {
      setConfirmedServiceNames([]);
    }
    setStep(6);
  }

  const requestUnread = requestChat.thread?.unread ?? 0;
  const bookingUnread = bookingChat.thread?.unread ?? 0;
  const todayIso = upcomingDays[0]?.iso ?? "";

  const messageSheets =
    tenant && messagesOn ? (
      <>
        <RequestSheet
          open={requestOpen}
          onClose={() => setRequestOpen(false)}
          services={services}
          initialServiceIds={selectedServiceIds}
          today={todayIso}
          barbershopName={tenant.name}
          onCreated={(res) => {
            saveRequest(tenant.id, res);
            setSavedRequest(res);
            setRequestOpen(false);
            setChatOpen("request");
          }}
        />
        {savedRequest ? (
          <ChatSheet
            open={chatOpen === "request"}
            onClose={() => setChatOpen(null)}
            reference={savedRequest.referenceCode}
            token={savedRequest.accessToken}
            tz={tenant.timezone || "Europe/Lisbon"}
            barbershopName={tenant.name}
            thread={requestChat.thread}
            loadError={requestChat.error}
            gone={requestChat.gone}
            reload={requestChat.reload}
            onAccepted={(b) => void handleProposalAccepted(b)}
          />
        ) : null}
        {confirmed && !cancelledDone ? (
          <ChatSheet
            open={chatOpen === "booking"}
            onClose={() => setChatOpen(null)}
            reference={confirmed.referenceCode}
            token={confirmed.accessToken}
            tz={tenant.timezone || "Europe/Lisbon"}
            barbershopName={tenant.name}
            thread={bookingChat.thread}
            loadError={bookingChat.error}
            gone={bookingChat.gone}
            reload={bookingChat.reload}
            onAccepted={() => undefined}
          />
        ) : null}
      </>
    ) : null;

  const requestStrip =
    step === 1 && tenant && messagesOn ? (
      <div className="mx-auto max-w-lg px-4 pt-3">
        {savedRequest && requestChat.thread && !requestChat.gone ? (
          <button
            type="button"
            onClick={() => setChatOpen("request")}
            className="flex min-h-[56px] w-full items-center gap-3 rounded-[14px] border border-[var(--color-border)] bg-[var(--color-surface)] px-4 text-left"
          >
            <MessageCircle className="h-5 w-5 flex-none" aria-hidden="true" />
            <span className="flex-1">
              <span className="block text-[14px] font-bold">O teu pedido de horário</span>
              <span className="block text-[12px] text-[var(--color-text-secondary)]">
                {requestChat.thread.status === "open" ? (requestUnread > 0 ? "A barbearia respondeu. Toca para ver." : "À espera de resposta da barbearia.") : "Toca para ver a conversa."}
              </span>
            </span>
            {requestUnread > 0 ? <span aria-label={`${requestUnread} por ler`} className="min-w-[24px] rounded-full bg-[var(--color-primary)] px-2 py-0.5 text-center text-[12px] font-bold text-[var(--color-on-primary)]">{requestUnread}</span> : null}
          </button>
        ) : (
          <button
            type="button"
            onClick={() => setRequestOpen(true)}
            className="flex min-h-[48px] w-full items-center justify-center gap-2 rounded-[14px] border border-dashed border-[var(--color-border)] px-4 text-[14px] font-semibold text-[var(--color-text)]"
          >
            <MessageCircle className="h-4 w-4" aria-hidden="true" />
            Não encontras horário? Pede um horário
          </button>
        )}
      </div>
    ) : null;

  const inShell = (screen: ReactNode) => (
    <DesktopShell tenant={tenant} step={step}>
      {step !== 6 ? <ShopStatusBanner status={tenant?.shopStatus} /> : null}
      {requestStrip}
      {screen}
      {messageSheets}
    </DesktopShell>
  );

  if (loadingInitial) {
    return inShell(
      <main className="mx-auto max-w-lg space-y-4 p-5">
        <Skeleton className="h-48 w-full rounded-[16px]" />
        <Skeleton className="h-20 w-full rounded-[14px]" />
        <Skeleton className="h-20 w-full rounded-[14px]" />
        <Skeleton className="h-20 w-full rounded-[14px]" />
      </main>
    );
  }

  if (loadError || !tenant) {
    return inShell(
      <main className="mx-auto max-w-lg p-5 pt-16">
        <EmptyState
          title="Estabelecimento indisponível"
          description={loadError ?? "Não foi possível carregar os dados desta barbearia."}
          action={
            <Button fullWidth onClick={() => window.location.reload()}>
              Tentar novamente
            </Button>
          }
        />
      </main>
    );
  }

  const tz = tenant.timezone || "Europe/Lisbon";
  const currency = tenant.currency || "EUR";

  // =========================================================================
  // ECRÃ 01 — PÁGINA INICIAL INSPIRADA NA REFERÊNCIA VISUAL
  // =========================================================================
  if (step === 1) {
    return inShell(
      <ShowcaseHome
        tenant={tenant}
        services={services}
        professionals={professionals}
        days={upcomingDays}
        startAtHome
        onEnterHome={() => undefined}
        lastBookingReference={confirmed?.referenceCode}
        handoffInput={handoffInput}
        handoffError={handoffError}
        redeemingHandoff={redeemingHandoff}
        onHandoffInput={setHandoffInput}
        onRedeemHandoff={handleRedeemHandoff}
        onRequestPhoneCode={requestPhoneRecovery}
        onVerifyPhoneCode={handleVerifyPhone}
        onViewLastBooking={() => setStep(6)}
        onStart={() => {
          setSelectedServiceIds([]);
          setSelectedProfId(null);
          setStep(2);
        }}
        onReserveSlot={(serviceId, professionalId, slot) => {
          setSelectedServiceIds([serviceId]);
          setSelectedProfId(professionalId);
          setSelectedDate(new Intl.DateTimeFormat("en-CA", {
            timeZone: tz, year: "numeric", month: "2-digit", day: "2-digit",
          }).format(new Date(slot.startsAt)));
          setSelectedSlot(slot);
          setFormError(null);
          setStep(5);
        }}
      />
    );
  }

  // =========================================================================
  // ECRÃ 06 — MARCAÇÃO CONFIRMADA
  // =========================================================================
  if (step === 6 && confirmed) {
    const serviceNames = confirmedServiceNames.join(", ") || "Serviço";
    return inShell(
      <main className={`mx-auto min-h-dvh max-w-lg px-5 py-8 ${motionStyles.flowEnter}`}>
        <GsapStagger y={18} stagger={0.12} className="overflow-hidden rounded-[24px] bg-[var(--color-surface)] shadow-[var(--shadow-md)]">
          <div className={`px-6 pb-7 pt-8 text-center text-[var(--color-on-ink)] ${cancelledDone ? "bg-[var(--color-ink)]" : "bg-[var(--color-primary)] !text-[var(--color-on-primary)]"}`}>
            <div className={`mx-auto flex h-14 w-14 items-center justify-center rounded-full ${cancelledDone ? "bg-white/20" : "bg-[var(--color-on-primary)] text-[var(--color-primary)]"}`}>
              {cancelledDone ? <XCircle className="h-8 w-8" /> : <CheckCircle2 className={`h-8 w-8 ${motionStyles.checkPop}`} />}
            </div>
            <h1 className="mt-4 text-[22px] font-bold tracking-[-0.02em]">
              {cancelledDone ? "Marcação cancelada" : confirmed.status === "completed" ? "Atendimento concluído" : confirmed.status === "pending" ? "Pedido enviado" : "Marcação confirmada"}
            </h1>
            {confirmed.status === "pending" && !cancelledDone ? (
              <p role="status" className="mt-2 text-[13px] font-semibold opacity-90">
                A barbearia ainda tem de aceitar a marcação. Vais receber uma notificação e um email quando for confirmada.
              </p>
            ) : null}
            {rescheduledNotice ? <p role="status" className="mt-2 text-[13px] font-semibold opacity-90">Marcação reagendada com sucesso.</p> : null}
            <p className="mt-5 tabular-nums text-[44px] font-bold leading-none tracking-[-0.04em]">{formatSlotTime(confirmed.startsAt, tz)}</p>
            <p className="mt-2 text-[15px] font-medium opacity-90">{formatFullDate(confirmed.startsAt, tz)}</p>
          </div>

          <div className="relative">
            <span aria-hidden="true" className="absolute -left-3 -top-3 h-6 w-6 rounded-full bg-[var(--color-background)]" />
            <span aria-hidden="true" className="absolute -right-3 -top-3 h-6 w-6 rounded-full bg-[var(--color-background)]" />
            <dl className="space-y-3 border-t-2 border-dashed border-[var(--color-border)] px-6 py-5 text-[14px]">
              <div className="flex justify-between gap-4">
                <dt className="text-[var(--color-text-secondary)]">Serviço</dt>
                <dd className="text-right font-semibold">{serviceNames}</dd>
              </div>
              <div className="flex justify-between gap-4">
                <dt className="text-[var(--color-text-secondary)]">Profissional</dt>
                <dd className="font-semibold">{confirmed.professionalName}</dd>
              </div>
              <div className="flex justify-between gap-4">
                <dt className="text-[var(--color-text-secondary)]">Local</dt>
                <dd className="text-right font-semibold">{tenant.name}</dd>
              </div>
              <div className="flex justify-between gap-4 border-t border-[var(--color-border)] pt-3">
                <dt className="text-[var(--color-text-secondary)]">Valor a pagar no local</dt>
                <dd className="font-bold tabular-nums">{formatCurrency(confirmed.totalPriceCents, currency)}</dd>
              </div>
              <div className="flex justify-between gap-4">
                <dt className="text-[var(--color-text-secondary)]">Referência</dt>
                <dd className="font-semibold tabular-nums">{confirmed.referenceCode}</dd>
              </div>
            </dl>
          </div>

          <div className="px-6 pb-6">
          {!cancelledDone ? (
            <div className="space-y-2.5">
              <Button
                fullWidth
                variant="primary"
                onClick={() =>
                  downloadBookingIcs({
                    referenceCode: confirmed.referenceCode,
                    barbershopName: tenant.name,
                    serviceSummary: serviceNames,
                    professionalName: confirmed.professionalName,
                    startsAtIso: confirmed.startsAt,
                    endsAtIso: confirmed.endsAt,
                    ...(tenant.address ? { location: tenant.address } : {}),
                  })
                }
              >
                <CalendarPlus className="h-4 w-4" />
                Adicionar ao calendário
              </Button>
              <Button fullWidth variant="secondary" onClick={() => setPushAssistantOpen(true)}>
                <Bell className="h-4 w-4" />
                Receber lembretes
              </Button>
              {messagesOn ? (
                <Button fullWidth variant="secondary" onClick={() => setChatOpen("booking")}>
                  <MessageCircle className="h-4 w-4" />
                  Falar com a barbearia
                  {bookingUnread > 0 ? (
                    <span aria-label={`${bookingUnread} por ler`} className="ml-1 min-w-[22px] rounded-full bg-[var(--color-primary)] px-1.5 py-0.5 text-center text-[12px] font-bold text-[var(--color-on-primary)]">{bookingUnread}</span>
                  ) : null}
                </Button>
              ) : null}
              <Button fullWidth variant="ghost" onClick={() => { setFormError(null); setManageOpen(true); }}>
                Gerir marcação
              </Button>
            </div>
          ) : null}

          <div className="mt-4">
            <Button
              fullWidth
              variant="ghost"
              onClick={() => {
                setSelectedServiceIds([]);
                setSelectedSlot(null);
                setStep(1);
              }}
            >
              Voltar à página inicial
            </Button>
          </div>
          </div>
        </GsapStagger>
        {confirmed.status === "completed" ? (
          <ReviewCard referenceCode={confirmed.referenceCode} token={confirmed.accessToken} existing={confirmed.review} />
        ) : null}
        {!cancelledDone ? (
          <InstallPrompt
            className="mt-5"
            storageKey="vaago:install:customer"
            title="Torna a próxima marcação ainda mais rápida."
            description="Adiciona a Vaago ao teu ecrã principal."
          />
        ) : null}
        <p className="mt-6 flex items-center justify-center gap-2 text-[12px] text-[var(--color-text-secondary)]">
          Marcação feita com <VaagoLogo height={16} />
        </p>

        <BottomSheet
          open={manageOpen}
          onClose={() => setManageOpen(false)}
          title="Gerir marcação"
          subtitle={`Referência ${confirmed.referenceCode}`}
        >
          <div className="space-y-3">
            <p className="text-[14px] text-[var(--color-text-secondary)]">
              {tenant.cancellationPolicyText ?? `Pode cancelar até ${tenant.cancellationNoticeHours} horas antes do horário marcado.`}
            </p>
            {formError ? <p className="text-[13px] text-[var(--color-error)]">{formError}</p> : null}
            <Button fullWidth variant="secondary" onClick={() => {
              setManageOpen(false);
              setRescheduleDate(upcomingDays[0]?.iso ?? "");
              setRescheduleError(null);
              setRescheduleOpen(true);
            }}>
              Escolher outro horário
            </Button>
            <Button fullWidth variant="danger" isLoading={cancelling} onClick={handleCancelBooking}>
              Cancelar marcação
            </Button>
          </div>
        </BottomSheet>

        <BottomSheet open={rescheduleOpen} onClose={() => setRescheduleOpen(false)} title="Reagendar marcação" subtitle="Escolha uma nova data e horário disponíveis.">
          <div className="space-y-4 pb-3">
            <label className="block text-[13px] font-semibold">Nova data
              <input type="date" min={upcomingDays[0]?.iso} value={rescheduleDate} onChange={(e) => setRescheduleDate(e.target.value)} className="mt-1 min-h-[48px] w-full rounded-[12px] border border-[var(--color-border)] bg-[var(--color-surface)] px-3 text-[15px]" />
            </label>
            {loadingRescheduleSlots ? <p className="text-[13px] text-[var(--color-text-secondary)]">A carregar horários…</p> : null}
            {!loadingRescheduleSlots && rescheduleSlots.length === 0 && !rescheduleError ? <p className="text-[13px] text-[var(--color-text-secondary)]">Sem horários disponíveis nesta data.</p> : null}
            <div className="grid grid-cols-3 gap-2.5">
              {rescheduleSlots.map((slot) => (
                <TimeSlotChip key={`${slot.startsAt}-${slot.professionalId}`} label={formatSlotTime(slot.startsAt, tz)} selected={rescheduleSlot?.startsAt === slot.startsAt && rescheduleSlot?.professionalId === slot.professionalId} onClick={() => { setRescheduleSlot(slot); setRescheduleError(null); }} />
              ))}
            </div>
            {rescheduleSlot ? <p className="text-[13px] text-[var(--color-text-secondary)]">{professionals.find((p) => p.id === rescheduleSlot.professionalId)?.name ?? "Profissional disponível"} · {formatFullDate(rescheduleSlot.startsAt, tz)} às {formatSlotTime(rescheduleSlot.startsAt, tz)}</p> : null}
            {rescheduleError ? <p role="alert" className="text-[13px] text-[var(--color-error)]">{rescheduleError}</p> : null}
            <Button fullWidth disabled={!rescheduleSlot || loadingRescheduleSlots} isLoading={savingReschedule} onClick={() => void handleReschedule()}>Confirmar novo horário</Button>
          </div>
        </BottomSheet>

        <SmartInstallAssistant
          open={pushAssistantOpen}
          onClose={() => setPushAssistantOpen(false)}
          referenceCode={confirmed.referenceCode}
          accessToken={confirmed.accessToken}
        />
      </main>
    );
  }

  // =========================================================================
  // CABEÇALHO COMPACTO DOS PASSOS 02–05
  // =========================================================================
  const stepTitles: Record<Step, string> = {
    1: tenant.name,
    2: "O que vai fazer?",
    3: "Com quem prefere?",
    4: "Data e horário",
    5: "Confirmar dados",
    6: confirmed?.status === "completed" ? "Atendimento concluído" : confirmed?.status === "pending" ? "Pedido enviado" : "Marcação confirmada",
  };

  function handleBack() {
    if (step === 2) setStep(1);
    else if (step === 3) setStep(2);
    else if (step === 4) setStep(eligibleProfessionals.length <= 1 ? 2 : 3);
    else if (step === 5) setStep(4);
  }

  const morningSlots = slots.filter((s) => s.period === "morning");
  const afternoonSlots = slots.filter((s) => s.period === "afternoon");
  const eveningSlots = slots.filter((s) => s.period === "evening");

  return inShell(
    <div key={step} className={`mx-auto min-h-dvh max-w-lg pb-32 ${motionStyles.flowEnter}`}>
      <header className="sticky top-0 z-20 border-b border-[var(--color-border)] bg-[var(--color-background)]/95 px-4 pb-3 pt-3 backdrop-blur-md">
        <div className="flex items-center gap-3">
          <button
            type="button"
            onClick={handleBack}
            aria-label="Voltar"
            className="flex h-11 w-11 items-center justify-center rounded-full bg-[var(--color-surface)] shadow-[var(--shadow-sm)]"
          >
            <ArrowLeft className="h-5 w-5" />
          </button>
          <div className="min-w-0 flex-1">
            <p className="truncate text-[12px] text-[var(--color-text-secondary)]">{tenant.name}</p>
            <h1 className="text-[18px] font-bold leading-tight tracking-[-0.02em]">{stepTitles[step]}</h1>
          </div>
          <p className="tabular-nums text-[12px] font-semibold text-[var(--color-text-secondary)]">
            {Math.min(Math.max(step - 1, 1), 4)} de 4
          </p>
        </div>
        <StepBars total={4} done={Math.max(step - 1, 0)} label="Progresso da marcação" className="mt-3 flex gap-1.5" />
      </header>

      <main className="px-5 pt-5">
        <TabTransition tabKey={`step-${step}`} order={step}>
        {/* ECRÃ 02 — ESCOLHA DO SERVIÇO */}
        {step === 2 ? (
          <div>
            <p className="mb-4 text-[14px] text-[var(--color-text-secondary)]">Pode juntar vários serviços na mesma marcação.</p>
            <StaggerList className="space-y-3">
              {services.map((service, index) => {
                const selected = selectedServiceIds.includes(service.id);
                return (
                  <StaggerItem key={service.id}>
                    <button
                      type="button"
                      onClick={() => toggleService(service.id)}
                      aria-pressed={selected}
                      className={[
                        "flex w-full items-center gap-4 rounded-[22px] p-3 text-left transition-all",
                        selected
                          ? "bg-[var(--color-primary-light)] shadow-[0_0_0_2px_var(--color-primary)]"
                          : "bg-[var(--color-surface)] shadow-[var(--shadow-sm)]",
                      ].join(" ")}
                    >
                      <span className="relative h-[84px] w-[84px] shrink-0 overflow-hidden rounded-[16px] bg-[var(--color-surface-secondary)]">
                        <Image src={SERVICE_PHOTOS[index % SERVICE_PHOTOS.length] ?? SERVICE_PHOTOS[0]!} alt="" fill sizes="84px" className="object-cover" />
                      </span>
                      <span className="min-w-0 flex-1">
                        <span className="block text-[16px] font-semibold leading-snug">{service.name}</span>
                        {service.description ? (
                          <span className="mt-0.5 line-clamp-2 block text-[13px] leading-snug text-[var(--color-text-secondary)]">{service.description}</span>
                        ) : null}
                        <span className="mt-2 flex items-center gap-3 text-[13px] tabular-nums">
                          <span className="inline-flex items-center gap-1 text-[var(--color-text-secondary)]">
                            <Clock className="h-3.5 w-3.5" aria-hidden="true" />
                            {formatDurationMinutes(service.durationMinutes)}
                          </span>
                          <span className="font-bold">{formatCurrency(service.priceCents, currency)}</span>
                        </span>
                      </span>
                      <span
                        aria-hidden="true"
                        className={[
                          "flex h-8 w-8 shrink-0 items-center justify-center rounded-full transition-colors",
                          selected ? "bg-[var(--color-accent)] text-[var(--color-on-accent)]" : "border-2 border-[var(--color-border)]",
                        ].join(" ")}
                      >
                        {selected ? <Check className="h-4 w-4" strokeWidth={3} /> : null}
                      </span>
                    </button>
                  </StaggerItem>
                );
              })}
            </StaggerList>
          </div>
        ) : null}

        {/* ECRÃ 03 — ESCOLHA DO PROFISSIONAL */}
        {step === 3 ? (
          <div>
            <p className="mb-4 text-[14px] text-[var(--color-text-secondary)]">
              {selectedServices.map((s) => s.name).join(" + ")} · {formatDurationMinutes(totalDuration)}
            </p>
            <ul className="space-y-3">
              <li>
                <button
                  type="button"
                  onClick={() => {
                    setSelectedProfId(null);
                    setStep(4);
                  }}
                  className="flex w-full items-center gap-4 rounded-[22px] bg-[var(--color-ink)] p-4 text-left text-[var(--color-on-ink)] shadow-[var(--shadow-md)]"
                >
                  <span className="flex h-14 w-14 shrink-0 items-center justify-center rounded-full bg-[var(--color-accent)] text-[var(--color-on-accent)]">
                    <Sparkles className="h-6 w-6" aria-hidden="true" />
                  </span>
                  <span className="min-w-0 flex-1">
                    <span className="block text-[16px] font-semibold">Quem estiver livre</span>
                    <span className="mt-0.5 block text-[13px] opacity-70">Mostra todos os horários disponíveis</span>
                  </span>
                  <ChevronRight className="h-5 w-5 opacity-70" aria-hidden="true" />
                </button>
              </li>
              {eligibleProfessionals.map((prof) => (
                <li key={prof.id}>
                  <button
                    type="button"
                    onClick={() => {
                      setSelectedProfId(prof.id);
                      setStep(4);
                    }}
                    className="flex w-full items-center gap-4 rounded-[22px] bg-[var(--color-surface)] p-4 text-left shadow-[var(--shadow-sm)] transition-shadow hover:shadow-[var(--shadow-md)]"
                  >
                    <Avatar size="lg" name={prof.name} {...(prof.avatarUrl ? { src: prof.avatarUrl } : {})} />
                    <span className="min-w-0 flex-1">
                      <span className="block text-[16px] font-semibold">{prof.name}</span>
                      <span className="mt-0.5 block text-[13px] text-[var(--color-text-secondary)]">{prof.specialty ?? "Barbeiro"}</span>
                    </span>
                    <span className="flex h-9 w-9 items-center justify-center rounded-full bg-[var(--color-surface-secondary)]">
                      <ChevronRight className="h-4 w-4" aria-hidden="true" />
                    </span>
                  </button>
                </li>
              ))}
            </ul>
          </div>
        ) : null}

        {/* ECRÃ 04 — ESCOLHA DE DATA E HORÁRIO */}
        {step === 4 ? (
          <div className="space-y-6">
            {/* Seletor horizontal de datas */}
            <div className="-mx-5 flex gap-2 overflow-x-auto px-5 pb-1">
              {upcomingDays.map((d) => {
                const active = d.iso === selectedDate;
                return (
                  <button
                    key={d.iso}
                    type="button"
                    onClick={() => setSelectedDate(d.iso)}
                    aria-pressed={active}
                    aria-label={`${d.weekday} ${d.dayNum}`}
                    className={[
                      "flex min-h-[72px] min-w-[60px] shrink-0 flex-col items-center justify-center rounded-[18px] px-3 py-2 transition-all",
                      active
                        ? "bg-[var(--color-accent)] text-[var(--color-on-accent)] shadow-[var(--shadow-md)]"
                        : "bg-[var(--color-surface)] text-[var(--color-text-primary)] shadow-[var(--shadow-sm)]",
                    ].join(" ")}
                  >
                    <span className="text-[11px] font-medium opacity-80">
                      {d.weekday}
                    </span>
                    <span className="mt-0.5 tabular-nums text-[18px] font-bold">{d.dayNum}</span>
                  </button>
                );
              })}
            </div>

            {formError ? (
              <div role="alert" className="rounded-[12px] border border-[var(--color-error)]/30 bg-[var(--color-error)]/10 p-3 text-[13px] text-[var(--color-error)]">
                {formError}
              </div>
            ) : null}

            {loadingSlots ? (
              <div className="grid grid-cols-3 gap-2.5">
                {Array.from({ length: 9 }).map((_, idx) => (
                  <Skeleton key={idx} className="h-11 w-full rounded-[12px]" />
                ))}
              </div>
            ) : slots.length === 0 ? (
              <EmptyState
                title="Sem horários neste dia"
                description="Experimente selecionar outra data acima ou escolher qualquer profissional disponível."
                action={
                  selectedProfId || messagesOn ? (
                    <div className="w-full space-y-2.5">
                      {selectedProfId ? (
                        <Button fullWidth variant="secondary" onClick={() => setSelectedProfId(null)}>
                          Ver qualquer profissional
                        </Button>
                      ) : null}
                      {messagesOn ? (
                        <Button fullWidth variant={selectedProfId ? "ghost" : "secondary"} onClick={() => setRequestOpen(true)}>
                          <MessageCircle className="h-4 w-4" />
                          Pedir um horário à barbearia
                        </Button>
                      ) : null}
                    </div>
                  ) : undefined
                }
              />
            ) : (
              <div className="space-y-5">
                {[
                  { title: "Manhã", items: morningSlots },
                  { title: "Tarde", items: afternoonSlots },
                  { title: "Noite", items: eveningSlots },
                ]
                  .filter((group) => group.items.length > 0)
                  .map((group) => (
                    <section key={group.title}>
                      <h2 className="mb-2.5 text-[13px] font-semibold text-[var(--color-text-secondary)]">
                        {group.title}
                      </h2>
                      <div className="grid grid-cols-3 gap-2.5">
                        {group.items.map((slot) => (
                          <TimeSlotChip
                            key={`${slot.startsAt}-${slot.professionalId}`}
                            label={formatSlotTime(slot.startsAt, tz)}
                            selected={selectedSlot?.startsAt === slot.startsAt}
                            onClick={() => {
                              setSelectedSlot(slot);
                              setFormError(null);
                              setStep(5);
                            }}
                          />
                        ))}
                      </div>
                    </section>
                  ))}
              </div>
            )}
          </div>
        ) : null}

        {/* ECRÃ 05 — CONFIRMAÇÃO DE DADOS */}
        {step === 5 && selectedSlot ? (
          <form onSubmit={handleConfirmBooking} className="space-y-6">
            <section aria-label="Resumo da marcação" className="overflow-hidden rounded-[20px] bg-[var(--color-ink)] p-5 text-[var(--color-on-ink)] shadow-[var(--shadow-md)]">
              <p className="text-[13px] opacity-70">{formatFullDate(selectedSlot.startsAt, tz)}</p>
              <p className="mt-1 tabular-nums text-[34px] font-bold leading-none tracking-[-0.03em]">
                {formatSlotTime(selectedSlot.startsAt, tz)}
              </p>
              <p className="mt-4 text-[15px] font-semibold">{selectedServices.map((s) => s.name).join(" + ")}</p>
              <p className="mt-1 tabular-nums text-[13px] opacity-70">
                {formatDurationMinutes(totalDuration)} · {formatCurrency(totalPriceCents, currency)}
              </p>
            </section>

            <div className="space-y-4">
              <div>
                <label htmlFor="customer-name" className="field-label">Nome</label>
                <input
                  id="customer-name"
                  type="text"
                  required
                  autoComplete="name"
                  value={customerName}
                  onChange={(e) => setCustomerName(e.target.value)}
                  placeholder="O seu nome"
                  className="field"
                />
              </div>

              <div>
                <label htmlFor="customer-phone" className="field-label">Telemóvel</label>
                <input
                  id="customer-phone"
                  type="tel"
                  inputMode="tel"
                  autoComplete="tel"
                  required
                  value={customerPhone}
                  onChange={(e) => setCustomerPhone(e.target.value)}
                  placeholder="+351912345678"
                  className="field tabular-nums"
                  aria-describedby="customer-phone-help"
                />
                <p id="customer-phone-help" className="mt-1.5 text-[12px] text-[var(--color-text-secondary)]">
                  Com indicativo (+351). Serve para recuperar a marcação por SMS.
                </p>
              </div>

              <div>
                <label htmlFor="customer-email" className="field-label">
                  E-mail <span className="font-normal text-[var(--color-text-secondary)]">(opcional)</span>
                </label>
                <input
                  id="customer-email"
                  type="email"
                  autoComplete="email"
                  value={customerEmail}
                  onChange={(e) => setCustomerEmail(e.target.value)}
                  placeholder="nome@exemplo.pt"
                  className="field"
                />
              </div>

              <label className="flex min-h-[44px] items-start gap-3 rounded-[14px] bg-[var(--color-surface-secondary)] p-3.5 text-[13px] leading-snug text-[var(--color-text-secondary)]">
                <input
                  type="checkbox"
                  checked={marketingOptIn}
                  onChange={(e) => setMarketingOptIn(e.target.checked)}
                  className="mt-0.5 h-5 w-5 shrink-0 accent-[var(--color-primary)]"
                />
                <span>Quero receber lembretes para o próximo corte e vantagens da barbearia.</span>
              </label>
            </div>

            {formError ? (
              <div role="alert" className="rounded-[12px] border border-[var(--color-error)]/30 bg-[var(--color-error)]/10 p-3 text-[13px] text-[var(--color-error)]">
                {formError}
              </div>
            ) : null}

            <div className="sticky bottom-0 -mx-5 border-t border-[var(--color-border)] bg-[var(--color-surface)]/95 px-5 pb-[max(14px,env(safe-area-inset-bottom))] pt-3 backdrop-blur-md">
              <Button type="submit" fullWidth size="lg" isLoading={submitting} disabled={!online}>
                Confirmar marcação · {formatCurrency(totalPriceCents, currency)}
              </Button>
              <p className="mt-2 text-center text-[12px] text-[var(--color-text-secondary)]">
                Pagamento no local. Pagamento online em breve. Pode cancelar até {tenant.cancellationNoticeHours} h antes.
              </p>
            </div>
          </form>
        ) : null}
              </TabTransition>
      </main>

      {/* Barra inferior flutuante no Ecrã 02 */}
      {step === 2 ? (
        <div className="fixed inset-x-0 bottom-0 z-30 px-4 pb-[max(14px,var(--safe-bottom))]">
          <div className="mx-auto flex max-w-lg items-center justify-between gap-3 rounded-full bg-[var(--color-ink)] p-2 pl-6 text-[var(--color-on-ink)] shadow-[0_12px_32px_rgba(29,27,26,0.28)]">
            <div className="min-w-0" aria-live="polite">
              {selectedServiceIds.length === 0 ? (
                <p className="text-[14px] opacity-70">Escolha um serviço</p>
              ) : (
                <>
                  <p className="text-[12px] opacity-70">
                    {selectedServiceIds.length} {selectedServiceIds.length === 1 ? "serviço" : "serviços"} · {formatDurationMinutes(totalDuration)}
                  </p>
                  <p className="tabular-nums text-[18px] font-bold leading-tight">{formatCurrency(totalPriceCents, currency)}</p>
                </>
              )}
            </div>
            <Button size="lg" variant="accent" disabled={selectedServiceIds.length === 0} onClick={goFromServicesNext} className="!rounded-full">
              Continuar
            </Button>
          </div>
        </div>
      ) : null}
    </div>
  );
}
