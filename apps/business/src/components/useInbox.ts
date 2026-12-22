"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import type { InboxSummary } from "./domain";

export interface InboxAlert {
  /** Conversas com novidades desde o último aviso. */
  count: number;
}

/**
 * Contador de mensagens por ler e pedidos de horário em aberto. Deteta o que acabou de chegar
 * (a primeira carga só regista o que já existia, para não alertar ao abrir a app).
 */
export function useInbox(enabled: boolean) {
  const [summary, setSummary] = useState<InboxSummary>({ unread: 0, openRequests: 0 });
  const [alert, setAlert] = useState<InboxAlert | null>(null);
  const prev = useRef<InboxSummary | null>(null);

  const load = useCallback(async () => {
    try {
      const res = await fetch("/api/v1/business/inbox/summary", { cache: "no-store" });
      if (!res.ok) return;
      const data = (await res.json()) as InboxSummary;
      setSummary(data);
      const before = prev.current;
      prev.current = data;
      if (before === null) return;
      // Um pedido novo aparece nos dois contadores; conta-se uma vez só (o maior aumento).
      const fresh = Math.max(0, data.unread - before.unread, data.openRequests - before.openRequests);
      if (fresh > 0) {
        setAlert((a) => ({ count: (a?.count ?? 0) + fresh }));
        try {
          navigator.vibrate?.([120, 80, 120]);
        } catch {
          /* sem vibração neste dispositivo */
        }
      }
    } catch {
      /* sem ligação: mantém o que já tinha */
    }
  }, []);

  useEffect(() => {
    if (!enabled) {
      prev.current = null;
      setSummary({ unread: 0, openRequests: 0 });
      setAlert(null);
      return;
    }
    void load();
  }, [enabled, load]);

  return { summary, alert, dismissAlert: () => setAlert(null), reload: load };
}
