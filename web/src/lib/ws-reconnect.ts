export const WS_BASE_RECONNECT_DELAY_MS = 1_000;
export const WS_MAX_RECONNECT_DELAY_MS = 60_000;
export const WS_RECONNECT_JITTER_MS = 500;
export const WS_AUTH_PROBE_THRESHOLD = 3;
export const WS_MAX_CONSECUTIVE_HANDSHAKE_FAILURES = 8;

export interface WsEnvironmentState {
  hasWindow: boolean;
  online: boolean;
  visibilityState: string;
}

export function computeWsReconnectDelayMs(
  attempt: number,
  randomValue = Math.random(),
): number {
  const clampedAttempt = Math.max(0, Math.min(attempt, 6));
  const baseDelay = Math.min(
    WS_MAX_RECONNECT_DELAY_MS,
    WS_BASE_RECONNECT_DELAY_MS * 2 ** clampedAttempt,
  );
  const clampedRandom = Math.max(0, Math.min(0.9999, randomValue));
  return baseDelay + Math.floor(clampedRandom * WS_RECONNECT_JITTER_MS);
}

export function canAttemptWsConnect(env?: WsEnvironmentState): boolean {
  if (env) {
    return env.hasWindow && env.online && env.visibilityState !== "hidden";
  }
  if (typeof window === "undefined") return false;
  if (typeof navigator !== "undefined" && navigator.onLine === false) return false;
  if (typeof document !== "undefined" && document.visibilityState === "hidden") return false;
  return true;
}
