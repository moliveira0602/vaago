"use client";

import { useEffect, useRef, type ReactNode } from "react";
import type { TenantPublicProfile } from "@vaggo/types";
import styles from "./DesktopShell.module.css";

// Em ecrãs largos centra a app numa coluna; em telemóvel não altera nada.
export function DesktopShell({ step, children }: { tenant?: TenantPublicProfile | null; step: number; children: ReactNode }) {
  const screenRef = useRef<HTMLDivElement>(null);
  useEffect(() => {
    screenRef.current?.scrollTo({ top: 0 });
  }, [step]);

  return (
    <div className={styles.shell}>
      <div className={styles.screen} ref={screenRef}>{children}</div>
    </div>
  );
}
