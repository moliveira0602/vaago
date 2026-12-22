// Política do convite de instalação: lógica pura (sem DOM), coberta por testes em scripts/test.

export const DAY_MS = 86_400_000;

export interface InstallState {
  dismissals: number;
  lastDismissedAt: number | null;
  installedAt: number | null;
}

export const EMPTY_INSTALL_STATE: InstallState = { dismissals: 0, lastDismissedAt: null, installedAt: null };

/** 1.ª vez: logo que o contexto o justifique. Depois de "Agora não": espera 14 dias, depois 60 e por fim não insiste. */
export function shouldOfferInstall(state: InstallState, now: number): boolean {
  if (state.installedAt !== null) return false;
  if (state.dismissals <= 0) return true;
  if (state.dismissals >= 3) return false;
  if (state.lastDismissedAt === null) return false;
  const wait = state.dismissals === 1 ? 14 * DAY_MS : 60 * DAY_MS;
  return now - state.lastDismissedAt >= wait;
}

export function withDismissal(state: InstallState, now: number): InstallState {
  return { ...state, dismissals: state.dismissals + 1, lastDismissedAt: now };
}

export function withInstalled(state: InstallState, now: number): InstallState {
  return { ...state, installedAt: now };
}

export function parseInstallState(raw: string | null): InstallState {
  if (!raw) return EMPTY_INSTALL_STATE;
  try {
    const v = JSON.parse(raw) as Partial<InstallState>;
    const num = (x: unknown) => (typeof x === "number" && Number.isFinite(x) ? x : null);
    return {
      dismissals: Math.max(0, Math.min(10, num(v.dismissals) ?? 0)),
      lastDismissedAt: num(v.lastDismissedAt),
      installedAt: num(v.installedAt),
    };
  } catch {
    return EMPTY_INSTALL_STATE;
  }
}

// Uma "visita" é uma sessão: só conta de novo passados 30 minutos desde a última.
export const VISIT_GAP_MS = 30 * 60_000;

export interface VisitState {
  count: number;
  lastAt: number;
}

export function nextVisitState(prev: VisitState | null, now: number): VisitState {
  if (!prev) return { count: 1, lastAt: now };
  if (now - prev.lastAt >= VISIT_GAP_MS) return { count: prev.count + 1, lastAt: now };
  return { count: prev.count, lastAt: now };
}

export function parseVisitState(raw: string | null): VisitState | null {
  if (!raw) return null;
  try {
    const v = JSON.parse(raw) as Partial<VisitState>;
    if (typeof v.count === "number" && typeof v.lastAt === "number" && v.count >= 1) return { count: Math.min(v.count, 1000), lastAt: v.lastAt };
  } catch {
    // ignorar
  }
  return null;
}
