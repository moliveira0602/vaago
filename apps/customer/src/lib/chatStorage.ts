// Pedido de horário guardado neste dispositivo (sem conta): referência PD-… e o token de acesso.
// O token só dá acesso a essa conversa, nunca a dados de outros clientes.

export interface SavedRequest {
  referenceCode: string;
  accessToken: string;
}

const key = (tenantId: string) => `vaago:request:${tenantId}`;

export function loadSavedRequest(tenantId: string): SavedRequest | null {
  try {
    const raw = localStorage.getItem(key(tenantId));
    if (!raw) return null;
    const v = JSON.parse(raw) as Partial<SavedRequest>;
    return v.referenceCode && v.accessToken ? { referenceCode: v.referenceCode, accessToken: v.accessToken } : null;
  } catch {
    return null;
  }
}

export function saveRequest(tenantId: string, value: SavedRequest): void {
  try {
    localStorage.setItem(key(tenantId), JSON.stringify(value));
  } catch {
    // O browser pode bloquear o armazenamento: a conversa continua nesta visita.
  }
}

export function clearSavedRequest(tenantId: string): void {
  try {
    localStorage.removeItem(key(tenantId));
  } catch {
    // Armazenamento indisponível.
  }
}

/** Lê e remove da barra de endereço o link de uma conversa vindo de um e-mail (?c=REF&t=TOKEN). */
export function consumeChatLink(): SavedRequest | null {
  try {
    const url = new URL(window.location.href);
    const c = url.searchParams.get("c");
    const t = url.searchParams.get("t");
    if (!c || !t) return null;
    url.searchParams.delete("c");
    url.searchParams.delete("t");
    window.history.replaceState(null, "", `${url.pathname}${url.search}${url.hash}`);
    return /^(PD|VG)-[A-Z0-9]{4,20}$/.test(c) ? { referenceCode: c, accessToken: t } : null;
  } catch {
    return null;
  }
}
