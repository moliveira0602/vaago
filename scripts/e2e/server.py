#!/usr/bin/env python3
"""Servidor dos testes E2E: serve uma app estática (export do Next) e encaminha /api/ para a API real.

Faz o papel do Apache + _api.php de produção: acrescenta o cabeçalho de barbearia (a API só o aceita em
desenvolvimento) e deixa passar respostas em fluxo contínuo (SSE) sem as guardar em memória.
Uso: server.py <pasta> <porta> <api_host:porta> [slug]
"""
import http.client, os, sys, threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

ROOT, PORT, UPSTREAM = os.path.abspath(sys.argv[1]), int(sys.argv[2]), sys.argv[3]
SLUG = sys.argv[4] if len(sys.argv) > 4 else ""
HOP = {"connection", "keep-alive", "transfer-encoding", "content-length", "te", "trailer", "upgrade", "proxy-authorization", "proxy-authenticate"}
TYPES = {".html": "text/html; charset=utf-8", ".js": "text/javascript", ".css": "text/css", ".json": "application/json", ".webmanifest": "application/manifest+json",
         ".svg": "image/svg+xml", ".png": "image/png", ".jpg": "image/jpeg", ".webp": "image/webp", ".woff2": "font/woff2", ".ico": "image/x-icon", ".txt": "text/plain"}


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.0"  # sem chunked: o corpo acaba quando a ligação fecha (serve o SSE)

    def log_message(self, *a): pass

    def do_GET(self): self.route()
    def do_POST(self): self.route()
    def do_PUT(self): self.route()
    def do_PATCH(self): self.route()
    def do_DELETE(self): self.route()
    def do_HEAD(self): self.route()

    def route(self):
        if self.path.startswith("/api/"):
            return self.proxy()
        return self.static()

    def static(self):
        path = self.path.split("?")[0].split("#")[0]
        rel = os.path.normpath(path.lstrip("/"))
        if rel.startswith(".."):
            return self.send_error(400)
        for cand in (rel, rel + ".html", os.path.join(rel, "index.html")):
            full = os.path.join(ROOT, cand)
            if os.path.isfile(full):
                break
        else:
            full, status = os.path.join(ROOT, "404.html"), 404
        status = 200 if "status" not in locals() else status
        try:
            data = open(full, "rb").read()
        except OSError:
            return self.send_error(404)
        self.send_response(status)
        self.send_header("Content-Type", TYPES.get(os.path.splitext(full)[1], "application/octet-stream"))
        self.send_header("Content-Length", str(len(data)))
        self.send_header("Cache-Control", "no-store")
        self.end_headers()
        if self.command != "HEAD":
            self.wfile.write(data)

    def proxy(self):
        body = None
        n = int(self.headers.get("Content-Length") or 0)
        if n:
            body = self.rfile.read(n)
        headers = {k: v for k, v in self.headers.items() if k.lower() not in HOP and k.lower() not in ("host", "x-tenant-slug")}
        if SLUG:
            headers["X-Tenant-Slug"] = SLUG
        # Os testes dão a cada «cliente» o seu IP (X-E2E-Client), para os limites por IP da API não se
        # misturarem entre testes. Em produção quem define o IP é o Apache; isto só existe nos testes.
        headers = {k: v for k, v in headers.items() if k.lower() not in ("x-forwarded-for", "x-real-ip")}
        client = next((v for k, v in headers.items() if k.lower() == "x-e2e-client"), "")
        headers = {k: v for k, v in headers.items() if k.lower() != "x-e2e-client"}
        headers["X-Forwarded-For"] = client or "127.0.0.1"
        host, _, port = UPSTREAM.partition(":")
        conn = http.client.HTTPConnection(host, int(port), timeout=120)
        try:
            conn.request(self.command, self.path, body=body, headers=headers)
            res = conn.getresponse()
        except Exception:
            return self.send_error(502)
        self.send_response(res.status)
        for k, v in res.getheaders():
            if k.lower() not in HOP:
                self.send_header(k, v)
        self.send_header("Connection", "close")
        self.end_headers()
        if self.command == "HEAD":
            return
        try:
            while True:
                chunk = res.read1(4096) if hasattr(res, "read1") else res.read(4096)
                if not chunk:
                    break
                self.wfile.write(chunk)
                self.wfile.flush()
        except (BrokenPipeError, ConnectionResetError):
            pass
        finally:
            conn.close()


if __name__ == "__main__":
    ThreadingHTTPServer.daemon_threads = True
    ThreadingHTTPServer.allow_reuse_address = True
    ThreadingHTTPServer(("127.0.0.1", PORT), Handler).serve_forever()
