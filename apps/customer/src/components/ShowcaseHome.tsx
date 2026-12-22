"use client";

import { useEffect, useRef, useState, type FormEvent } from "react";
import Image from "next/image";
import { ArrowLeft, BatteryFull, Bell, CalendarDays, ChevronRight, Heart, Home, MoreHorizontal, Plus, Scissors, Search, Signal, SlidersHorizontal, UserRound, Wifi, MessageCircle } from "lucide-react";
import { motion } from "framer-motion";
import { BottomSheet, Button, GsapStagger, InstallPrompt, TabTransition } from "@vaggo/ui";
import { formatCurrency } from "@vaggo/config";
import type { AvailabilitySlot, ProfessionalProfile, ServiceItem, TenantPublicProfile } from "@vaggo/types";
import { fetchAvailability } from "../lib/api";
import styles from "./ShowcaseHome.module.css";

type Day = { iso: string; weekday: string; dayNum: string; label: string };
type Screen = "intro" | "home" | "detail";
const screenOrder: Record<Screen, number> = { intro: 0, home: 1, detail: 2 };

/** Atalho para falar com a barbearia (pedir horário ou continuar a conversa). */
export interface MessageEntry {
  title: string;
  subtitle: string;
  unread: number;
  onClick: () => void;
}

interface ShowcaseHomeProps {
  messageEntry?: MessageEntry | undefined;
  tenant: TenantPublicProfile;
  services: ServiceItem[];
  professionals: ProfessionalProfile[];
  days: Day[];
  startAtHome: boolean;
  onEnterHome: () => void;
  lastBookingReference?: string | undefined;
  handoffInput: string;
  handoffError: string | null;
  redeemingHandoff: boolean;
  onHandoffInput: (value: string) => void;
  onRedeemHandoff: (event: FormEvent<HTMLFormElement>) => void;
  onRequestPhoneCode: (phone: string) => Promise<void>;
  onVerifyPhoneCode: (phone: string, code: string) => Promise<void>;
  onViewLastBooking: () => void;
  onStart: () => void;
  onReserveSlot: (serviceId: string, professionalId: string, slot: AvailabilitySlot) => void;
}

const categories = ["Todos", "Cabelo", "Barba", "Combos"] as const;

function categoryMatches(service: ServiceItem, category: (typeof categories)[number]) {
  const name = service.name.toLocaleLowerCase("pt-PT");
  if (category === "Cabelo") return name.includes("cabelo") || (name.includes("corte") && !name.includes("+"));
  if (category === "Barba") return name.includes("barba") && !name.includes("+");
  if (category === "Combos") return name.includes("+");
  return true;
}

function localTime(iso: string, timezone: string) {
  return new Intl.DateTimeFormat("pt-PT", {
    hour: "2-digit", minute: "2-digit", timeZone: timezone,
  }).format(new Date(iso));
}

// Aceita "912 345 678", "+351 912 345 678" ou "00351912345678" e devolve o formato internacional.
function normalizePhone(raw: string): string {
  const compact = raw.replace(/[\s().-]/g, "");
  if (compact.startsWith("+")) return compact;
  if (compact.startsWith("00")) return `+${compact.slice(2)}`;
  return /^\d{9}$/.test(compact) ? `+351${compact}` : compact;
}

function scrollBehavior(): ScrollBehavior {
  return window.matchMedia("(prefers-reduced-motion: reduce)").matches ? "auto" : "smooth";
}

function StatusBar({ light = false }: { light?: boolean }) {
  return (
    <div className={`${styles.statusBar} ${light ? styles.statusBarLight : ""}`} aria-hidden="true">
      <span>9:41</span>
      <span className={styles.statusIcons}><Signal size={11} fill="currentColor" /><Wifi size={12} /><BatteryFull size={14} /></span>
    </div>
  );
}

export function ShowcaseHome({ messageEntry,
  tenant, services, professionals, days, startAtHome, onEnterHome, lastBookingReference,
  handoffInput, handoffError, redeemingHandoff, onHandoffInput,
  onRedeemHandoff, onRequestPhoneCode, onVerifyPhoneCode, onViewLastBooking, onStart, onReserveSlot,
}: ShowcaseHomeProps) {
  const [screen, setScreen] = useState<Screen>(startAtHome ? "home" : "intro");
  const [category, setCategory] = useState<(typeof categories)[number]>("Todos");
  const [search, setSearch] = useState("");
  const [handoffOpen, setHandoffOpen] = useState(false);
  const [recoveryMode, setRecoveryMode] = useState<"phone" | "code" | "handoff">("phone");
  const [recoveryPhone, setRecoveryPhone] = useState("");
  const [smsCode, setSmsCode] = useState("");
  const [recoveryBusy, setRecoveryBusy] = useState(false);
  const [recoveryError, setRecoveryError] = useState<string | null>(null);

  function closeRecovery() {
    setHandoffOpen(false);
    setRecoveryMode("phone");
    setSmsCode("");
    setRecoveryError(null);
  }

  async function submitPhone(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setRecoveryError(null);
    setRecoveryBusy(true);
    try {
      await onRequestPhoneCode(normalizePhone(recoveryPhone));
      setRecoveryMode("code");
    } catch (err) {
      setRecoveryError(err instanceof Error ? err.message : "Não foi possível enviar o código.");
    } finally {
      setRecoveryBusy(false);
    }
  }

  async function submitSmsCode(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setRecoveryError(null);
    setRecoveryBusy(true);
    try {
      await onVerifyPhoneCode(normalizePhone(recoveryPhone), smsCode.trim());
      closeRecovery();
    } catch {
      setRecoveryError("Código incorreto ou expirado. Confirme-o ou peça um novo.");
    } finally {
      setRecoveryBusy(false);
    }
  }
  const [filterOpen, setFilterOpen] = useState(false);
  const [serviceMenuOpen, setServiceMenuOpen] = useState(false);
  const [favoriteIds, setFavoriteIds] = useState<string[]>([]);
  const [favoritesOnly, setFavoritesOnly] = useState(false);
  const [activeNav, setActiveNav] = useState<"home" | "search" | "favorites">("home");
  const [detailTab, setDetailTab] = useState<"booking" | "about">("booking");
  const [selectedServiceId, setSelectedServiceId] = useState<string | null>(null);
  const [previewDate, setPreviewDate] = useState(days[1]?.iso ?? days[0]?.iso ?? "");
  const [previewSlots, setPreviewSlots] = useState<AvailabilitySlot[]>([]);
  const [selectedPreviewSlot, setSelectedPreviewSlot] = useState<AvailabilitySlot | null>(null);
  const [loadingPreview, setLoadingPreview] = useState(false);
  const searchRef = useRef<HTMLInputElement>(null);
  const homeScrollRef = useRef<HTMLDivElement>(null);
  const servicesRef = useRef<HTMLDivElement>(null);

  const featuredService = services.find((service) => service.id === selectedServiceId) ?? services[0];
  const featuredProfessional = professionals.find((professional) => featuredService && professional.serviceIds.includes(featuredService.id));
  const favorite = featuredService ? favoriteIds.includes(featuredService.id) : false;
  const filteredServices = services.filter((service) =>
    categoryMatches(service, category)
    && service.name.toLocaleLowerCase("pt-PT").includes(search.toLocaleLowerCase("pt-PT"))
    && (!favoritesOnly || favoriteIds.includes(service.id)),
  );
  const monthLabel = previewDate
    ? new Intl.DateTimeFormat("pt-PT", { month: "long", year: "numeric", timeZone: "UTC" }).format(new Date(`${previewDate}T12:00:00Z`))
    : "";

  useEffect(() => {
    try {
      const saved = JSON.parse(localStorage.getItem(`vaggo:favorites:${tenant.id}`) ?? "[]") as unknown;
      if (Array.isArray(saved)) setFavoriteIds(saved.filter((item): item is string => typeof item === "string"));
    } catch { setFavoriteIds([]); }
  }, [tenant.id]);

  useEffect(() => {
    if (screen !== "detail" || !featuredService || !featuredProfessional || !previewDate) return;
    let active = true;
    setLoadingPreview(true);
    setSelectedPreviewSlot(null);
    fetchAvailability({
      date: previewDate,
      serviceIds: [featuredService.id],
      professionalId: featuredProfessional.id,
    })
      .then((slots) => {
        if (!active) return;
        setPreviewSlots(slots);
        setSelectedPreviewSlot(slots[0] ?? null);
      })
      .catch(() => { if (active) setPreviewSlots([]); })
      .finally(() => { if (active) setLoadingPreview(false); });
    return () => { active = false; };
  }, [screen, featuredService?.id, featuredProfessional?.id, previewDate]);

  function reserveSelectedSlot() {
    if (featuredService && featuredProfessional && selectedPreviewSlot) {
      onReserveSlot(featuredService.id, featuredProfessional.id, selectedPreviewSlot);
    }
  }

  function openService(serviceId: string) {
    setSelectedServiceId(serviceId);
    setDetailTab("booking");
    setSelectedPreviewSlot(null);
    setPreviewSlots([]);
    setLoadingPreview(true);
    setServiceMenuOpen(false);
    setScreen("detail");
  }

  function toggleFavorite() {
    if (!featuredService) return;
    const next = favorite
      ? favoriteIds.filter((id) => id !== featuredService.id)
      : [...favoriteIds, featuredService.id];
    setFavoriteIds(next);
    try { localStorage.setItem(`vaggo:favorites:${tenant.id}`, JSON.stringify(next)); } catch { /* armazenamento opcional */ }
  }

  function showAllServices() {
    setFavoritesOnly(false);
    setActiveNav("home");
    setCategory("Todos");
    setSearch("");
    servicesRef.current?.scrollIntoView({ behavior: scrollBehavior(), block: "start" });
  }

  function showHome() {
    setFavoritesOnly(false);
    setActiveNav("home");
    setCategory("Todos");
    setSearch("");
    homeScrollRef.current?.scrollTo({ top: 0, behavior: scrollBehavior() });
  }

  function screenClass(view: Screen) {
    return view === screen ? styles.activePhone : screenOrder[view] < screenOrder[screen] ? styles.beforePhone : styles.afterPhone;
  }

  return (
    <main className={styles.stage}>
      <div className={styles.gallery}>
        <section className={`${styles.phone} ${styles.introPhone} ${screenClass("intro")}`} aria-label="Descubra a barbearia" aria-hidden={screen !== "intro"} inert={screen !== "intro"}>
          <Image src="/images/barber-hero.png" alt="Barbeiro a cuidar do corte de um cliente" fill priority sizes="260px" className={styles.introPhoto} />
          <div className={styles.introShade} />
          <StatusBar light />
          <div className={styles.introContent}>
            <h1>Descubra o seu melhor estilo hoje</h1>
            <p>Um bom corte começa com o profissional certo. Escolha o seu horário em poucos passos.</p>
            <button type="button" className={styles.introAction} onClick={() => { onEnterHome(); setScreen("home"); }}>
              <span className={styles.introActionIcon}><Scissors size={15} /></span>
              <span>Começar</span>
              <span className={styles.introChevrons} aria-hidden="true">›››</span>
            </button>
          </div>
        </section>

        <section className={`${styles.phone} ${styles.homePhone} ${screenClass("home")}`} aria-label="Página inicial da barbearia" aria-hidden={screen !== "home"} inert={screen !== "home"}>
          <StatusBar />
          <div className={styles.homeTop}>
            <div className={styles.greeting}>
              <div className={styles.avatar}>
                {tenant.branding?.logoUrl
                  // eslint-disable-next-line @next/next/no-img-element -- logo em data URL, já reduzido
                  ? <img src={tenant.branding.logoUrl} alt={`Logo de ${tenant.name}`} className={styles.avatarLogo} />
                  : <Image src="/images/barber-card.png" alt="" fill sizes="38px" />}
              </div>
              <div><span>Bem-vindo à</span><strong>{tenant.name}</strong>{tenant.rating && tenant.rating.count > 0 ? <em className={styles.rating} aria-label={`Nota ${tenant.rating.average.toFixed(1).replace(".", ",")} de 5, ${tenant.rating.count} avaliações`}>★ {tenant.rating.average.toFixed(1).replace(".", ",")} · {tenant.rating.count} {tenant.rating.count === 1 ? "avaliação" : "avaliações"}</em> : null}</div>
            </div>
            <button type="button" className={styles.roundIcon} aria-label="Ver a última marcação ou recuperar uma reserva" onClick={lastBookingReference ? onViewLastBooking : () => setHandoffOpen(true)}>
              <Bell size={16} />
            </button>
          </div>

          <div className={styles.searchRow}>
            <label className={styles.searchBox}>
              <Search size={16} />
              <input ref={searchRef} value={search} onChange={(event) => { setSearch(event.target.value); setActiveNav("search"); setFavoritesOnly(false); }} placeholder="Pesquisar serviços" aria-label="Pesquisar serviços" />
            </label>
            <button type="button" className={styles.filterButton} aria-label="Filtrar serviços" onClick={() => setFilterOpen(true)}><SlidersHorizontal size={16} /></button>
          </div>

          <div className={styles.homeScroll} ref={homeScrollRef}>
            {messageEntry ? (
              <button type="button" className={styles.messageEntry} onClick={messageEntry.onClick}>
                <span className={styles.messageEntryIcon} aria-hidden="true"><MessageCircle size={17} /></span>
                <span className={styles.messageEntryText}><strong>{messageEntry.title}</strong><small>{messageEntry.subtitle}</small></span>
                {messageEntry.unread > 0 ? <span className={styles.messageBadge} aria-label={`${messageEntry.unread} por ler`}>{messageEntry.unread}</span> : null}
              </button>
            ) : null}
            <InstallPrompt className="mb-3" storageKey="vaago:install:customer" minVisits={3} title="Torna a próxima marcação ainda mais rápida." description="Adiciona a Vaago ao teu ecrã principal." />
            <div className={styles.promo}>
              {tenant.branding?.coverPhotoUrl
                // eslint-disable-next-line @next/next/no-img-element -- fotografia da barbearia, servida pela API
                ? <img src={tenant.branding.coverPhotoUrl} alt={`Fotografia de ${tenant.name}`} className={styles.promoPhoto} style={{ position: "absolute", inset: 0, width: "100%", height: "100%", objectFit: "cover" }} />
                : <Image src="/images/barber-promo.png" alt="Barbeiro a tratar de um cliente" fill priority sizes="260px" className={styles.promoPhoto} />}
              <div className={styles.promoShade} />
              <div className={styles.promoCopy}>
                <strong>O próximo corte começa aqui.</strong>
                <button type="button" onClick={() => featuredService && openService(featuredService.id)} disabled={!featuredService}>Marcar agora</button>
              </div>
            </div>

            <div className={styles.sectionTitle}><h2>Categorias</h2></div>
            <div className={styles.categories} role="group" aria-label="Categorias de serviços">
              {categories.map((item) => (
                <button key={item} type="button" className={item === category ? styles.categoryActive : ""} aria-pressed={item === category} onClick={() => { setCategory(item); setFavoritesOnly(false); setActiveNav("home"); }}>{item}</button>
              ))}
            </div>

            <TabTransition tabKey={`${activeNav}-${favoritesOnly}-${category}`} order={["home","search","favorites"].indexOf(activeNav)}>
            <div className={styles.sectionTitle} ref={servicesRef}>
              <h2>Serviços</h2>
              <button type="button" onClick={showAllServices}>Ver todos</button>
            </div>
            {filteredServices.length > 0 ? (
              <GsapStagger className={styles.serviceGrid} y={26} stagger={0.1} delay={0.15}>
                {filteredServices.map((service, index) => (
                  <button type="button" className={styles.serviceCard} key={service.id} onClick={() => openService(service.id)}>
                    <span className={styles.serviceImage}>
                      {service.imageUrl
                        // eslint-disable-next-line @next/next/no-img-element -- fotografia do serviço, servida pela API
                        ? <img src={service.imageUrl} alt="" style={{ position: "absolute", inset: 0, width: "100%", height: "100%", objectFit: "cover" }} />
                        : <Image src={index === 0 ? "/images/barber-card.png" : "/images/barber-detail.png"} alt="" fill sizes="120px" />}
                    </span>
                    <span className={styles.serviceName}>{service.name}</span>
                    <span className={styles.serviceBottom}>
                      <strong>{formatCurrency(service.priceCents, tenant.currency)}</strong>
                      <span className={styles.plusIcon}><Plus size={14} /></span>
                    </span>
                  </button>
                ))}
              </GsapStagger>
            ) : <div className={styles.noServices}><p>{favoritesOnly ? "Ainda não guardou serviços favoritos." : "Nenhum serviço encontrado."}</p><button type="button" onClick={showAllServices}>Explorar serviços</button></div>}
            </TabTransition>

            <button type="button" className={styles.secondaryButton} onClick={onStart}><Plus size={15} aria-hidden="true" />Escolher vários serviços</button>

            {lastBookingReference ? (
              <button type="button" className={styles.lastBooking} onClick={onViewLastBooking}>Ver última marcação <strong>{lastBookingReference}</strong><ChevronRight size={14} /></button>
            ) : (
              <button type="button" className={styles.redeemLink} onClick={() => setHandoffOpen(true)}>Recuperar uma marcação</button>
            )}
          </div>

          <nav className={styles.homeNav} aria-label="Navegação rápida">
            {([
              { id: "home", label: "Início", icon: <Home size={19} />, onClick: showHome },
              { id: "search", label: "Pesquisar", icon: <Search size={19} />, onClick: () => { setActiveNav("search"); setFavoritesOnly(false); searchRef.current?.focus({ preventScroll: true }); } },
              { id: "favorites", label: "Favoritos", icon: <Heart size={19} fill={favoritesOnly ? "currentColor" : "none"} />, onClick: () => { setFavoritesOnly(true); setActiveNav("favorites"); setCategory("Todos"); setSearch(""); servicesRef.current?.scrollIntoView({ behavior: scrollBehavior(), block: "start" }); } },
              { id: "booking", label: "Marcação", icon: <UserRound size={19} />, onClick: lastBookingReference ? onViewLastBooking : () => setHandoffOpen(true) },
            ] as const).map((item) => {
              const active = item.id === activeNav;
              return (
                <button key={item.id} type="button" className={active ? styles.navActive : ""} aria-current={active ? "page" : undefined} onClick={item.onClick}>
                  {active ? <motion.span layoutId="showcase-nav-pill" className={styles.navPill} transition={{ type: "spring", stiffness: 420, damping: 34 }} aria-hidden="true" /> : null}
                  <span className={styles.navIcon}>{item.icon}</span>
                  <span className={styles.navLabel}>{item.label}</span>
                </button>
              );
            })}
          </nav>
        </section>

        <section className={`${styles.phone} ${styles.detailPhone} ${screenClass("detail")}`} aria-label="Escolha de horário" aria-hidden={screen !== "detail"} inert={screen !== "detail"}>
          <div className={styles.detailPhotoWrap}>
            {featuredService?.imageUrl ?? tenant.branding?.coverPhotoUrl
              // eslint-disable-next-line @next/next/no-img-element -- fotografia da barbearia, servida pela API
              ? <img src={featuredService?.imageUrl ?? tenant.branding?.coverPhotoUrl ?? ""} alt="" className={styles.detailPhoto} style={{ position: "absolute", inset: 0, width: "100%", height: "100%", objectFit: "cover" }} />
              : <Image src="/images/barber-detail.png" alt="Barbeiro a cuidar da barba de um cliente" fill sizes="260px" className={styles.detailPhoto} />}
            <StatusBar light />
            <div className={styles.detailPhotoActions}>
              <button type="button" aria-label="Voltar ao catálogo" onClick={() => setScreen("home")}><ArrowLeft size={17} /></button>
              <button type="button" aria-label="Mais opções" onClick={() => setServiceMenuOpen(true)}><MoreHorizontal size={18} /></button>
            </div>
          </div>
          <div className={styles.detailBody}>
            <div className={styles.profileRow}>
              <div><h2>{featuredProfessional?.name ?? "O seu barbeiro"}</h2><p>{featuredService?.name ?? "Serviço"} · {tenant.name}</p></div>
              <button type="button" aria-label={favorite ? "Remover dos favoritos" : "Adicionar aos favoritos"} aria-pressed={favorite} onClick={toggleFavorite}><Heart size={17} fill={favorite ? "currentColor" : "none"} /></button>
            </div>
            <div className={styles.detailTabs} role="group" aria-label="Informação da reserva">
              <button type="button" className={detailTab === "booking" ? styles.detailTabActive : ""} aria-pressed={detailTab === "booking"} onClick={() => setDetailTab("booking")}>Marcar</button>
              <button type="button" onClick={() => setScreen("home")}>Serviços</button>
              <button type="button" className={detailTab === "about" ? styles.detailTabActive : ""} aria-pressed={detailTab === "about"} onClick={() => setDetailTab("about")}>Sobre</button>
            </div>
            {detailTab === "booking" ? (
              <>
                <div className={styles.calendarHead}><strong>{monthLabel}</strong></div>
                <div className={styles.dateStrip}>
                  {days.map((day) => (
                    <button key={day.iso} type="button" className={day.iso === previewDate ? styles.dateActive : ""} aria-pressed={day.iso === previewDate} onClick={() => { setPreviewDate(day.iso); setSelectedPreviewSlot(null); setPreviewSlots([]); setLoadingPreview(true); }}>
                      <span>{day.weekday}</span><strong>{day.dayNum}</strong>
                    </button>
                  ))}
                </div>
                <div className={styles.timeTitle}>Horário</div>
                <div className={styles.timeStrip}>
                  {loadingPreview ? <span className={styles.timeHint}>A carregar horários…</span>
                    : previewSlots.length === 0 ? <span className={styles.timeHint}>Sem horários neste dia</span>
                      : previewSlots.map((slot) => (
                        <button key={`${slot.startsAt}-${slot.professionalId}`} type="button" className={selectedPreviewSlot?.startsAt === slot.startsAt ? styles.timeActive : ""} aria-pressed={selectedPreviewSlot?.startsAt === slot.startsAt} onClick={() => setSelectedPreviewSlot(slot)}>{localTime(slot.startsAt, tenant.timezone)}</button>
                      ))}
                </div>
                <div className={styles.bookingSummary}><CalendarDays size={13} /><span>{previewDate ? new Intl.DateTimeFormat("pt-PT", { weekday: "short", day: "numeric", month: "short", timeZone: "UTC" }).format(new Date(`${previewDate}T12:00:00Z`)) : "Escolha uma data"}</span><span>{selectedPreviewSlot ? localTime(selectedPreviewSlot.startsAt, tenant.timezone) : "—"}</span></div>
                <button type="button" className={styles.bookButton} onClick={reserveSelectedSlot} disabled={!selectedPreviewSlot || loadingPreview}>{loadingPreview ? "A procurar horários…" : selectedPreviewSlot ? "Reservar horário" : "Escolha outro dia"}</button>
                <button type="button" className={styles.secondaryButton} onClick={onStart}><Plus size={15} aria-hidden="true" />Escolher vários serviços</button>
              </>
            ) : (
              <>
                <div className={styles.aboutPanel}>
                  <strong>{featuredProfessional?.specialty ?? "Cuidado personalizado"}</strong>
                  <p>{tenant.name} · {tenant.address}{tenant.city ? `, ${tenant.city}` : ""}</p>
                  <p>Escolha o serviço e um horário disponível para a sua próxima visita.</p>
                </div>
                <button type="button" className={styles.bookButton} onClick={() => setDetailTab("booking")}>Ver horários</button>
              </>
            )}
          </div>
        </section>
      </div>

      <BottomSheet
        open={handoffOpen}
        onClose={closeRecovery}
        title="Recuperar marcação"
        subtitle={recoveryMode === "phone" ? "Indique o telemóvel que usou ao marcar. Enviamos-lhe um código por SMS." : recoveryMode === "code" ? `Enviámos um código para ${normalizePhone(recoveryPhone)}.` : "Escreva o código que viu ao marcar (começa por BK-)."}
      >
        {recoveryMode === "phone" ? (
          <form onSubmit={submitPhone} className={styles.handoffForm}>
            <input type="tel" inputMode="tel" autoComplete="tel" autoFocus required aria-label="Telemóvel" value={recoveryPhone} onChange={(event) => setRecoveryPhone(event.target.value)} placeholder="912 345 678" />
            {recoveryError ? <p role="alert">{recoveryError}</p> : null}
            <Button type="submit" fullWidth isLoading={recoveryBusy}>Enviar código por SMS</Button>
            <button type="button" className={styles.redeemLink} onClick={() => { setRecoveryError(null); setRecoveryMode("handoff"); }}>Tenho um código BK-…</button>
          </form>
        ) : null}
        {recoveryMode === "code" ? (
          <form onSubmit={submitSmsCode} className={styles.handoffForm}>
            <input type="text" inputMode="numeric" pattern="[0-9]{6}" maxLength={6} autoComplete="one-time-code" autoFocus required aria-label="Código recebido por SMS" value={smsCode} onChange={(event) => setSmsCode(event.target.value.replace(/\D/g, ""))} placeholder="000000" />
            {recoveryError ? <p role="alert">{recoveryError}</p> : null}
            <Button type="submit" fullWidth isLoading={recoveryBusy} disabled={smsCode.length !== 6}>Recuperar</Button>
            <button type="button" className={styles.redeemLink} onClick={() => { setRecoveryError(null); setSmsCode(""); setRecoveryMode("phone"); }}>Usar outro número ou pedir novo código</button>
          </form>
        ) : null}
        {recoveryMode === "handoff" ? (
          <form onSubmit={onRedeemHandoff} className={styles.handoffForm}>
            <input type="text" autoComplete="off" autoCapitalize="characters" autoCorrect="off" spellCheck={false} autoFocus required aria-label="Código da marcação" value={handoffInput} onChange={(event) => onHandoffInput(event.target.value.toUpperCase())} placeholder="BK-XXXXXX" />
            {handoffError ? <p role="alert">{handoffError}</p> : null}
            <Button type="submit" fullWidth isLoading={redeemingHandoff}>Recuperar</Button>
            <button type="button" className={styles.redeemLink} onClick={() => setRecoveryMode("phone")}>Recuperar com o telemóvel</button>
          </form>
        ) : null}
      </BottomSheet>

      <BottomSheet open={filterOpen} onClose={() => setFilterOpen(false)} title="Filtrar serviços" subtitle="Escolha uma categoria para encontrar o serviço certo.">
        <div className={styles.sheetOptions}>
          {categories.map((item) => <button key={item} type="button" className={item === category ? styles.sheetOptionActive : ""} aria-pressed={item === category} onClick={() => { setCategory(item); setFavoritesOnly(false); setActiveNav("home"); setFilterOpen(false); servicesRef.current?.scrollIntoView({ behavior: scrollBehavior(), block: "start" }); }}>{item}<ChevronRight size={16} /></button>)}
        </div>
      </BottomSheet>

      <BottomSheet open={serviceMenuOpen} onClose={() => setServiceMenuOpen(false)} title="Escolher serviço" subtitle="Veja outros serviços disponíveis nesta barbearia.">
        <div className={styles.sheetOptions}>
          {services.map((service) => <button key={service.id} type="button" onClick={() => openService(service.id)}>{service.name}<strong>{formatCurrency(service.priceCents, tenant.currency)}</strong></button>)}
          <button type="button" onClick={() => { setServiceMenuOpen(false); onStart(); }}>Marcar vários serviços<ChevronRight size={16} /></button>
        </div>
      </BottomSheet>
    </main>
  );
}
