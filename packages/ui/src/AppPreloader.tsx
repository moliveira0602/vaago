"use client";

import { useEffect, useState } from "react";
import { AnimatePresence, motion, useReducedMotion } from "framer-motion";
import { EASE_OUT } from "./Motion";

const SEEN_KEY = "vaago:splash";
const MIN_MS = 900;

/**
 * Ecrã de arranque da marca: Forest com o símbolo Lime.
 * Está no HTML desde o primeiro pixel (sem flash de conteúdo), sai quando a página carregou
 * e uma vez por sessão do separador. Um CSS de segurança remove-o mesmo sem JavaScript.
 */
export function AppPreloader() {
  const reduce = useReducedMotion();
  const [open, setOpen] = useState(true);

  useEffect(() => {
    let seen = false;
    try {
      seen = sessionStorage.getItem(SEEN_KEY) === "1";
      sessionStorage.setItem(SEEN_KEY, "1");
    } catch {
      /* armazenamento indisponível: mostra sempre */
    }
    const started = performance.now();
    const wait = seen ? 0 : MIN_MS;
    const done = () => {
      const left = Math.max(0, wait - (performance.now() - started));
      window.setTimeout(() => setOpen(false), left);
    };
    if (document.readyState === "complete") done();
    else window.addEventListener("load", done, { once: true });
    return () => window.removeEventListener("load", done);
  }, []);

  return (
    <AnimatePresence>
      {open ? (
        <motion.div
          key="vaago-splash"
          className="vaago-splash"
          aria-hidden="true"
          initial={false}
          exit={reduce ? { opacity: 0 } : { opacity: 0, scale: 1.04 }}
          transition={{ duration: 0.5, ease: EASE_OUT }}
        >
          {/* eslint-disable-next-line @next/next/no-img-element -- SVG estático */}
          <img src="/brand/vaago-symbol-lime.svg" alt="" className="vaago-splash-mark" width={64} height={64} />
          <span className="vaago-splash-bar" />
        </motion.div>
      ) : null}
    </AnimatePresence>
  );
}
