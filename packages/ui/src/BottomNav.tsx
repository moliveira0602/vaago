"use client";

import type { ReactNode } from "react";
import { motion } from "framer-motion";

export interface BottomNavItem {
  id: string;
  label: string;
  icon: ReactNode;
  active?: boolean;
  onClick?: () => void;
  href?: string;
}

export interface BottomNavProps {
  items: BottomNavItem[];
}

export function BottomNav({ items }: BottomNavProps) {
  return (
    <nav
      aria-label="Navegação principal"
      className="pointer-events-none fixed inset-x-0 bottom-0 z-40 px-4 pb-[max(12px,var(--safe-bottom))]"
    >
      <div className="pointer-events-auto mx-auto flex max-w-md items-center justify-around gap-1 rounded-full bg-[var(--color-ink)] p-1.5 shadow-[0_12px_32px_rgba(20,44,36,0.32)]">
        {items.map((item) => {
          const baseClasses = [
            "relative flex min-h-[48px] flex-1 items-center justify-center gap-2 rounded-full px-3 text-[13px] font-semibold transition-colors",
            item.active
              ? "text-[var(--color-on-accent)]"
              : "text-[var(--color-on-ink)]/65 hover:text-[var(--color-on-ink)]",
          ].join(" ");
          const content = (
            <>
              {item.active ? (
                <motion.span
                  layoutId="vaago-nav-pill"
                  aria-hidden="true"
                  className="absolute inset-0 rounded-full bg-[var(--color-accent)]"
                  transition={{ type: "spring", stiffness: 420, damping: 36 }}
                />
              ) : null}
              <span className="relative flex h-5 w-5 items-center justify-center">{item.icon}</span>
              {item.active ? <span className="relative">{item.label}</span> : <span className="sr-only">{item.label}</span>}
            </>
          );

          if (item.href) {
            return (
              <a key={item.id} href={item.href} className={baseClasses} aria-current={item.active ? "page" : undefined}>
                {content}
              </a>
            );
          }

          return (
            <button
              key={item.id}
              type="button"
              onClick={item.onClick}
              className={baseClasses}
              aria-current={item.active ? "page" : undefined}
            >
              {content}
            </button>
          );
        })}
      </div>
    </nav>
  );
}
