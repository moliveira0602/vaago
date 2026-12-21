import { NextRequest, NextResponse } from "next/server";
import { forwardToApi } from "../../lib/apiProxy";

const API_TARGET = process.env.API_INTERNAL_URL ?? process.env.NEXT_PUBLIC_API_URL ?? "http://localhost:8080";

export async function GET(req: NextRequest) {
  const host = req.headers.get("host") ?? "";
  const clean = host.split(":")[0]?.toLowerCase() ?? "";
  const parts = clean.split(".");
  const slug =
    parts.length >= 2 && parts[0] && parts[0] !== "localhost" && parts[0] !== "www"
      ? parts[0]
      : process.env.DEFAULT_DEV_TENANT_SLUG ?? "barbearia-central";

  const upstream = await forwardToApi(
    new URL("/api/v1/public/manifest.webmanifest", API_TARGET),
    "GET",
    host,
    { "x-tenant-slug": slug },
  );

  if (upstream.status < 200 || upstream.status >= 300) {
    return NextResponse.json({ error: "manifest indisponível" }, { status: upstream.status });
  }

  return new NextResponse(upstream.body, {
    status: 200,
    headers: { "content-type": "application/manifest+json" },
  });
}
