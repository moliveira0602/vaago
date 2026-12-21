import { NextRequest, NextResponse } from "next/server";
import { forwardToApi } from "../../../../lib/apiProxy";

const API_TARGET = process.env.API_INTERNAL_URL ?? process.env.NEXT_PUBLIC_API_URL ?? "http://localhost:8080";

function resolveTenantSlug(req: NextRequest): string {
  const host = req.headers.get("host") ?? "";
  const clean = host.split(":")[0]?.toLowerCase() ?? "";
  const parts = clean.split(".");
  if (parts.length >= 2 && parts[0] && parts[0] !== "localhost" && parts[0] !== "www") {
    return parts[0];
  }
  return req.headers.get("x-tenant-slug") ?? process.env.DEFAULT_DEV_TENANT_SLUG ?? "barbearia-central";
}

async function proxy(req: NextRequest, { params }: { params: Promise<{ path: string[] }> }) {
  const { path } = await params;
  const targetUrl = new URL(`/api/v1/${path.join("/")}`, API_TARGET);
  targetUrl.search = req.nextUrl.search;

  const headers: Record<string, string> = {};
  const contentType = req.headers.get("content-type");
  if (contentType) headers["content-type"] = contentType;
  const authorization = req.headers.get("authorization");
  if (authorization) headers.authorization = authorization;
  headers["x-tenant-slug"] = resolveTenantSlug(req);

  const bodyText = req.method === "GET" || req.method === "HEAD" ? null : await req.text();

  const upstream = await forwardToApi(targetUrl, req.method, req.headers.get("host") ?? "", headers, bodyText);
  return new NextResponse(upstream.status === 204 ? null : upstream.body, {
    status: upstream.status,
    headers: {
      "content-type": upstream.contentType ?? "application/json",
    },
  });
}

export const GET = proxy;
export const POST = proxy;
export const PUT = proxy;
export const PATCH = proxy;
export const DELETE = proxy;
