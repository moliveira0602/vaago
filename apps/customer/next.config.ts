import type { NextConfig } from "next";
import { securityHeaders } from "../../packages/security-headers.mjs";

// STATIC_EXPORT=1 gera ficheiros estáticos para o VPS (ver scripts/build-static.sh): os cabeçalhos de
// segurança e o proxy da API passam para o Apache (.htaccess em deploy/vps).
const staticExport = process.env.STATIC_EXPORT === "1";

const nextConfig: NextConfig = {
  poweredByHeader: false,
  ...(staticExport
    ? { output: "export" as const, images: { unoptimized: true } }
    : {
        async headers() {
          return [{ source: "/:path*", headers: securityHeaders() }];
        },
      }),
  transpilePackages: [
    "@vaggo/config",
    "@vaggo/design-tokens",
    "@vaggo/types",
    "@vaggo/ui",
    "@vaggo/validation",
  ],
};

export default nextConfig;
