import type { Metadata, Viewport } from "next";
import { Plus_Jakarta_Sans } from "next/font/google";
import { AppPreloader } from "@vaggo/ui";
import "./globals.css";

const jakarta = Plus_Jakarta_Sans({ subsets: ["latin"], weight: ["400", "500", "600", "700", "800"], variable: "--font-jakarta", display: "swap" });

export const metadata: Metadata = {
  title: "Marcações · Vaago",
  description: "Marque o seu corte em menos de 30 segundos, sem instalar aplicação nem criar conta.",
  // Em hospedagem estática não há rota Next: o manifesto vem da API (resolvido pelo anfitrião da barbearia).
  manifest: process.env.STATIC_EXPORT === "1" ? "/api/v1/public/manifest.webmanifest" : "/manifest.webmanifest",
  appleWebApp: { capable: true, title: "Vaago", statusBarStyle: "default" },
  icons: {
    icon: [
      { url: "/favicon.ico?v=2", sizes: "any" },
      { url: "/icons/vaago-icon-32.png?v=2", sizes: "32x32", type: "image/png" },
      { url: "/icons/vaago-icon-16.png?v=2", sizes: "16x16", type: "image/png" },
    ],
    shortcut: [{ url: "/favicon.ico?v=2" }],
    apple: [{ url: "/icons/vaago-icon-180.png?v=2", sizes: "180x180" }],
  },
};

export const viewport: Viewport = {
  width: "device-width",
  initialScale: 1,
  viewportFit: "cover",
  themeColor: "#142C24",
};

export default function RootLayout({ children }: { children: React.ReactNode }) {
  return (
    <html lang="pt-PT" className={jakarta.variable}>
      <body className="min-h-dvh bg-[var(--color-background)] text-[var(--color-text-primary)]">
        <AppPreloader />
        {children}
      </body>
    </html>
  );
}
