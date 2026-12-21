"use client";

import { useEffect, useRef, type ElementType, type ReactNode } from "react";
import { motion, useReducedMotion, type HTMLMotionProps } from "framer-motion";
import { gsap } from "gsap";

/** Curva usada em toda a plataforma: arranque rápido, assentamento suave (exponencial). */
export const EASE_OUT = [0.16, 1, 0.3, 1] as const;

function prefersReducedMotion(): boolean {
  return typeof window !== "undefined" && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
}

/* ───────────── Framer Motion ───────────── */

/** Revela o conteúdo quando entra no ecrã (uma só vez). */
export function Reveal({
  children,
  delay = 0,
  y = 24,
  className,
  ...rest
}: { children: ReactNode; delay?: number; y?: number; className?: string } & Omit<HTMLMotionProps<"div">, "children">) {
  const reduce = useReducedMotion();
  return (
    <motion.div
      className={className}
      initial={reduce ? false : { opacity: 0, y }}
      whileInView={{ opacity: 1, y: 0 }}
      viewport={{ once: true, margin: "0px 0px -8% 0px" }}
      transition={{ duration: 0.7, delay, ease: EASE_OUT }}
      {...rest}
    >
      {children}
    </motion.div>
  );
}

/** Lista cujos filhos (StaggerItem) entram em cascata. */
export function StaggerList({
  children,
  className,
  as = "ul",
  gap = 0.06,
}: { children: ReactNode; className?: string; as?: "ul" | "ol" | "div"; gap?: number }) {
  const reduce = useReducedMotion();
  const Tag = motion[as] as ElementType;
  return (
    <Tag
      className={className}
      initial={reduce ? false : "hidden"}
      animate="show"
      variants={{ hidden: {}, show: { transition: { staggerChildren: gap, delayChildren: 0.04 } } }}
    >
      {children}
    </Tag>
  );
}

export function StaggerItem({
  children,
  className,
  as = "li",
}: { children: ReactNode; className?: string; as?: "li" | "div" }) {
  const Tag = motion[as] as ElementType;
  return (
    <Tag
      className={className}
      variants={{ hidden: { opacity: 0, y: 16 }, show: { opacity: 1, y: 0, transition: { duration: 0.5, ease: EASE_OUT } } }}
    >
      {children}
    </Tag>
  );
}

/**
 * Troca de separador/painel: o conteúdo novo entra deslizando do lado para onde a navegação foi
 * (para a direita se o separador está mais à frente), com fade. Passe `order` (índice do separador).
 */
export function TabTransition({ tabKey, order, children, className }: { tabKey: string; order?: number; children: ReactNode; className?: string }) {
  const reduce = useReducedMotion();
  const prev = useRef(order);
  const dir = order === undefined || prev.current === undefined ? 0 : Math.sign(order - prev.current);
  useEffect(() => {
    prev.current = order;
  }, [order]);
  return (
    <motion.div
      key={tabKey}
      className={className}
      initial={reduce ? false : { opacity: 0, x: dir * 28, y: dir === 0 ? 14 : 0 }}
      animate={{ opacity: 1, x: 0, y: 0 }}
      transition={{ duration: 0.45, ease: EASE_OUT }}
    >
      {children}
    </motion.div>
  );
}

/** Barra de progresso por passos, com preenchimento animado. */
export function StepBars({ total, done, className, label }: { total: number; done: number; className?: string; label?: string }) {
  return (
    <div className={className} role="progressbar" aria-label={label} aria-valuemin={0} aria-valuemax={total} aria-valuenow={Math.min(done, total)}>
      {Array.from({ length: total }, (_, i) => (
        <span key={i} className="relative h-1 flex-1 overflow-hidden rounded-full bg-[var(--color-border)]">
          <motion.span
            className="absolute inset-0 origin-left rounded-full bg-[var(--color-primary)]"
            initial={false}
            animate={{ scaleX: i < done ? 1 : 0 }}
            transition={{ duration: 0.45, ease: EASE_OUT }}
          />
        </span>
      ))}
    </div>
  );
}

/* ───────────── GSAP ───────────── */

/** Anima os filhos diretos do contentor em cascata ao montar (GSAP). */
export function GsapStagger({
  children,
  className,
  y = 22,
  stagger = 0.09,
  delay = 0,
}: { children: ReactNode; className?: string | undefined; y?: number; stagger?: number; delay?: number }) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const el = ref.current;
    if (!el || prefersReducedMotion()) return;
    const ctx = gsap.context(() => {
      gsap.from(el.children, { y, opacity: 0, duration: 0.75, stagger, delay, ease: "power4.out", clearProps: "transform,opacity" });
    }, el);
    return () => ctx.revert();
  }, [y, stagger, delay]);
  return (
    <div ref={ref} className={className}>
      {children}
    </div>
  );
}

/** Número que conta até ao valor (GSAP). Mostra o valor final se o movimento estiver reduzido. */
export function CountUp({
  value,
  format = (n: number) => String(Math.round(n)),
  duration = 0.9,
  className,
}: { value: number; format?: (n: number) => string; duration?: number; className?: string }) {
  const ref = useRef<HTMLSpanElement>(null);
  const last = useRef(0);
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    if (prefersReducedMotion()) {
      el.textContent = format(value);
      last.current = value;
      return;
    }
    const state = { v: last.current };
    const tween = gsap.to(state, {
      v: value,
      duration,
      ease: "power3.out",
      onUpdate: () => {
        el.textContent = format(state.v);
      },
      onComplete: () => {
        last.current = value;
      },
    });
    return () => {
      tween.kill();
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps -- format é estável por chamada
  }, [value, duration]);
  return (
    <span ref={ref} className={className}>
      {format(value)}
    </span>
  );
}
