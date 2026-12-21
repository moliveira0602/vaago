export interface VaagoLogoProps {
  /** primary: Forest sobre claro · white/lime: sobre fundos escuros */
  variant?: "primary" | "white" | "lime";
  /** Só o símbolo (o V). */
  symbol?: boolean;
  /** Altura em px. */
  height?: number;
  className?: string;
}

/** Logo oficial Vaago (ficheiros em public/brand de cada app, vindos de vaago-brandkit). */
export function VaagoLogo({ variant = "primary", symbol = false, height = 28, className = "" }: VaagoLogoProps) {
  const src = (v: string) => `/brand/vaago-${symbol ? "symbol" : "logo"}-${v}.svg`;
  const style = { height, width: "auto" } as const;
  if (variant !== "primary") {
    // eslint-disable-next-line @next/next/no-img-element -- SVG estático
    return <img src={src(variant)} alt="Vaago" height={height} className={className} style={style} />;
  }
  // Variante automática: Forest no tema claro, Lime no escuro (ver .vaago-logo-* em tokens.css).
  return (
    <>
      {/* eslint-disable-next-line @next/next/no-img-element -- SVG estático */}
      <img src={src("primary")} alt="Vaago" height={height} className={`vaago-logo-light ${className}`} style={style} />
      {/* eslint-disable-next-line @next/next/no-img-element -- SVG estático */}
      <img src={src("lime")} alt="" aria-hidden="true" height={height} className={`vaago-logo-dark ${className}`} style={style} />
    </>
  );
}
