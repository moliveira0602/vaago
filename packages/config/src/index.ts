export type SupportedLocale = "pt-PT" | "pt-BR" | "es-ES" | "en-GB";

export interface PlatformConfig {
  /** Nome provisório centralizado da plataforma (sem marca definitiva). */
  platformName: string;
  baseDomain: string;
  defaultLocale: SupportedLocale;
  supportedLocales: readonly SupportedLocale[];
  defaultTimezone: string;
  defaultCurrency: string;
  apiBaseUrl: string;
}

export const PLATFORM_CONFIG: PlatformConfig = {
  platformName: process.env.NEXT_PUBLIC_PLATFORM_NAME ?? "Vaago",
  baseDomain: process.env.NEXT_PUBLIC_BASE_DOMAIN ?? "localhost",
  defaultLocale: "pt-PT",
  supportedLocales: ["pt-PT", "pt-BR", "es-ES", "en-GB"],
  defaultTimezone: "Europe/Lisbon",
  defaultCurrency: "EUR",
  apiBaseUrl: process.env.NEXT_PUBLIC_API_URL ?? "http://localhost:8080",
};

export function formatCurrency(
  amountCents: number,
  currency = PLATFORM_CONFIG.defaultCurrency,
  locale: SupportedLocale = PLATFORM_CONFIG.defaultLocale,
): string {
  return new Intl.NumberFormat(locale, {
    style: "currency",
    currency,
    minimumFractionDigits: amountCents % 100 === 0 ? 0 : 2,
    maximumFractionDigits: 2,
  }).format(amountCents / 100);
}

export function formatDurationMinutes(minutes: number): string {
  if (minutes < 60) {
    return `${minutes} min`;
  }
  const hours = Math.floor(minutes / 60);
  const rem = minutes % 60;
  return rem === 0 ? `${hours} h` : `${hours} h ${rem} min`;
}
