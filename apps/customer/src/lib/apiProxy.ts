import http from "node:http";
import https from "node:https";

export interface UpstreamResponse {
  status: number;
  body: string;
  contentType: string | null;
}

// Node fetch substitui Host pelo host do API_INTERNAL_URL. Usamos o cliente HTTP
// nativo para a API Go resolver o estabelecimento pela origem pública correta.
export function forwardToApi(
  target: URL,
  method: string,
  originalHost: string,
  headers: Record<string, string>,
  body: string | null = null,
): Promise<UpstreamResponse> {
  return new Promise((resolve, reject) => {
    const transport = target.protocol === "https:" ? https : http;
    const request = transport.request(
      target,
      {
        method,
        headers: { ...headers, host: originalHost || target.host },
        timeout: 30_000,
        // O Node usa o header Host como SNI; sem isto o TLS falha contra a API (host diferente).
        ...(target.protocol === "https:" ? { servername: target.hostname } : {}),
      },
      (response) => {
        response.setEncoding("utf8");
        let responseBody = "";
        response.on("data", (chunk: string) => { responseBody += chunk; });
        response.on("end", () => {
          resolve({
            status: response.statusCode ?? 502,
            body: responseBody,
            contentType: response.headers["content-type"] ?? null,
          });
        });
        response.on("error", reject);
      },
    );
    request.on("timeout", () => request.destroy(new Error("API timeout")));
    request.on("error", reject);
    request.end(body ?? undefined);
  });
}
