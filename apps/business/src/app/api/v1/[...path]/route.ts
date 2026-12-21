import { NextRequest, NextResponse } from "next/server";

const API_TARGET = process.env.API_INTERNAL_URL ?? process.env.NEXT_PUBLIC_API_URL ?? "http://localhost:8080";

async function proxy(req: NextRequest, { params }: { params: Promise<{ path: string[] }> }) {
  const { path } = await params;
  const targetUrl = new URL(`/api/v1/${path.join("/")}`, API_TARGET);
  targetUrl.search = req.nextUrl.search;

  const headers = new Headers();
  const contentType = req.headers.get("content-type");
  if (contentType) headers.set("content-type", contentType);
  const cookie = req.headers.get("cookie");
  if (cookie) headers.set("cookie", cookie);
  const tenantId = req.headers.get("x-tenant-id");
  if (tenantId) headers.set("x-tenant-id", tenantId);

  const bodyText = req.method === "GET" || req.method === "HEAD" ? null : await req.text();

  const upstream = await fetch(targetUrl.toString(), {
    method: req.method,
    headers,
    body: bodyText,
    cache: "no-store",
  });

  const resHeaders = new Headers();
  const upType = upstream.headers.get("content-type");
  if (upType) resHeaders.set("content-type", upType);
  const setCookie = upstream.headers.get("set-cookie");
  if (setCookie) resHeaders.set("set-cookie", setCookie);

  if (upstream.status === 204) {
    return new NextResponse(null, { status: 204, headers: resHeaders });
  }

  return new NextResponse(upstream.body, {
    status: upstream.status,
    headers: resHeaders,
  });
}

export const GET = proxy;
export const POST = proxy;
export const PUT = proxy;
export const PATCH = proxy;
export const DELETE = proxy;
