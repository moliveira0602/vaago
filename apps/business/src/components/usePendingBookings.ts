"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import type { PendingBooking } from "./domain";

export interface NewBookingAlert {
  /** Quantas marcações novas chegaram desde o último aviso. */
  count: number;
  latest: PendingBooking;
}

/**
 * Marcações por confirmar (de qualquer dia), com deteção das que acabaram de chegar.
 * A primeira carga só regista o que já existia, para não alertar sobre marcações antigas ao abrir a app.
 */
export function usePendingBookings(enabled: boolean, extraCount = 0) {
  const [items, setItems] = useState<PendingBooking[]>([]);
  const [count, setCount] = useState(0);
  const [alert, setAlert] = useState<NewBookingAlert | null>(null);
  const known = useRef<Set<string> | null>(null);

  const load = useCallback(async () => {
    try {
      const res = await fetch("/api/v1/business/bookings/pending", { cache: "no-store" });
      if (!res.ok) return;
      const data = (await res.json()) as { count: number; bookings: PendingBooking[] };
      setItems(data.bookings);
      setCount(data.count);
      if (known.current === null) {
        known.current = new Set(data.bookings.map((b) => b.id));
        return;
      }
      const fresh = data.bookings.filter((b) => !known.current!.has(b.id));
      for (const b of data.bookings) known.current.add(b.id);
      const latest = fresh[fresh.length - 1];
      if (latest) {
        setAlert((prev) => ({ count: (prev?.count ?? 0) + fresh.length, latest }));
        try {
          navigator.vibrate?.([180, 90, 180]);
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
      known.current = null;
      setItems([]);
      setCount(0);
      setAlert(null);
      return;
    }
    void load();
  }, [enabled, load]);

  // O contador também aparece no título da página e, na app instalada, no ícone.
  // O badge do ícone só faz sentido na app instalada, por isso só se chama nesse modo.
  const badged = useRef(false);
  // O que se mostra no título e no ícone soma as mensagens por ler às marcações por confirmar.
  const total = count + extraCount;
  useEffect(() => {
    if (!enabled) return;
    const base = document.title.replace(/^\(\d+\)\s*/, "");
    document.title = total > 0 ? `(${total}) ${base}` : base;
    const nav = navigator as Navigator & { setAppBadge?: (n?: number) => Promise<void>; clearAppBadge?: () => Promise<void>; standalone?: boolean };
    const installed = window.matchMedia?.("(display-mode: standalone)").matches === true || nav.standalone === true;
    if (installed) {
      try {
        if (total > 0) {
          badged.current = true;
          void nav.setAppBadge?.(total)?.catch(() => undefined);
        } else if (badged.current) {
          badged.current = false;
          void nav.clearAppBadge?.()?.catch(() => undefined);
        }
      } catch {
        /* sem suporte a badges */
      }
    }
    return () => {
      document.title = base;
    };
  }, [enabled, total]);

  return { items, count, alert, dismissAlert: () => setAlert(null), reload: load };
}
