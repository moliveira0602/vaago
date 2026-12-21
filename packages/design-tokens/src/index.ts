export const DEFAULT_LIGHT_PALETTE = {
  primary: "#124D40",
  primaryDark: "#0B362D",
  primaryLight: "#E5EFE8",
  onPrimary: "#FFFFFF",
  background: "#F7F7F5",
  surface: "#FFFFFF",
  surfaceSecondary: "#F0F1EE",
  textPrimary: "#171917",
  textSecondary: "#717671",
  border: "#E3E5E1",
  success: "#27864A",
  warning: "#D99A36",
  error: "#C94C4C",
} as const;

export const DEFAULT_DARK_PALETTE = {
  primary: "#2E8B75",
  primaryDark: "#1E6B59",
  primaryLight: "#132B25",
  onPrimary: "#FFFFFF",
  background: "#0F1110",
  surface: "#181B19",
  surfaceSecondary: "#222624",
  textPrimary: "#F3F4F2",
  textSecondary: "#9CA39C",
  border: "#2C312E",
  success: "#39A862",
  warning: "#E5AD4B",
  error: "#E06666",
} as const;

function hexToRgb(hex: string): [number, number, number] {
  const clean = hex.replace("#", "");
  if (clean.length !== 6) {
    throw new Error(`Cor hexadecimal inválida: ${hex}`);
  }
  const r = parseInt(clean.slice(0, 2), 16);
  const g = parseInt(clean.slice(2, 4), 16);
  const b = parseInt(clean.slice(4, 6), 16);
  return [r, g, b];
}

function relativeLuminance(hex: string): number {
  const [r, g, b] = hexToRgb(hex).map((channel) => {
    const c = channel / 255;
    return c <= 0.03928 ? c / 12.92 : Math.pow((c + 0.055) / 1.055, 2.4);
  }) as [number, number, number];
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

/**
 * Calcula o rácio de contraste WCAG 2.2 entre duas cores hexadecimais.
 */
export function getContrastRatio(foregroundHex: string, backgroundHex: string): number {
  const l1 = relativeLuminance(foregroundHex);
  const l2 = relativeLuminance(backgroundHex);
  const lighter = Math.max(l1, l2);
  const darker = Math.min(l1, l2);
  return (lighter + 0.05) / (darker + 0.05);
}

/**
 * Valida conformidade WCAG 2.2 AA (4.5:1 para texto normal, 3.0:1 para UI/texto grande).
 */
export function meetsWcagAA(
  foregroundHex: string,
  backgroundHex: string,
  largeTextOrUi = false,
): boolean {
  const ratio = getContrastRatio(foregroundHex, backgroundHex);
  return ratio >= (largeTextOrUi ? 3.0 : 4.5);
}

/**
 * Escolhe automaticamente texto branco ou escuro sobre uma cor primária personalizada.
 */
export function pickAccessibleOnColor(backgroundHex: string): "#FFFFFF" | "#171917" {
  const whiteContrast = getContrastRatio("#FFFFFF", backgroundHex);
  const darkContrast = getContrastRatio("#171917", backgroundHex);
  return whiteContrast >= darkContrast ? "#FFFFFF" : "#171917";
}
