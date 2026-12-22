"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { fetchChatThread, type ChatThread } from "../lib/api";

/**
 * Mantém a conversa atualizada: lê ao abrir, de 15 em 15 s enquanto a página está visível,
 * e logo que o cliente volta à app ou recupera a rede. Falhas de rede não apagam o que já está no ecrã.
 */
export function useChatThread(reference: string | null, token: string | null, intervalMs = 15000) {
  const [thread, setThread] = useState<ChatThread | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [gone, setGone] = useState(false);
  const alive = useRef(true);

  const reload = useCallback(async () => {
    if (!reference || !token) return;
    try {
      const t = await fetchChatThread(reference, token);
      if (!alive.current) return;
      setThread(t);
      setError(null);
      setGone(false);
    } catch (err) {
      if (!alive.current) return;
      const status = (err as { status?: number }).status;
      if (status === 404) setGone(true); // link inválido ou conversa eliminada
      else setError(err instanceof Error ? err.message : "Sem ligação.");
    }
  }, [reference, token]);

  useEffect(() => {
    alive.current = true;
    setThread(null);
    setGone(false);
    void reload();
    const tick = () => {
      if (document.visibilityState === "visible") void reload();
    };
    const timer = window.setInterval(tick, intervalMs);
    document.addEventListener("visibilitychange", tick);
    window.addEventListener("online", tick);
    window.addEventListener("pageshow", tick);
    return () => {
      alive.current = false;
      window.clearInterval(timer);
      document.removeEventListener("visibilitychange", tick);
      window.removeEventListener("online", tick);
      window.removeEventListener("pageshow", tick);
    };
  }, [reload, intervalMs]);

  return { thread, error, gone, reload };
}
