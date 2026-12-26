export const WS_BASE_RECONNECT_DELAY_MS = 1_000;
export const WS_MAX_RECONNECT_DELAY_MS = 60_000;
export const WS_RECONNECT_JITTER_MS = 500;
export const WS_AUTH_PROBE_THRESHOLD = 3;
export const WS_MAX_CONSECUTIVE_HANDSHAKE_FAILURES = 8;
export const SSE_HANDSHAKE_TIMEOUT_MS = 15_000;

export type TransportKind = "sse" | "ws";
export type RealtimeConnectionState = "connecting" | "live" | "reconnecting" | "offline";

export const PRIMARY_REALTIME_TRANSPORT: TransportKind = "sse";
export const FAILOVER_REALTIME_TRANSPORT: TransportKind = "ws";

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

export function alternateTransport(current: TransportKind): TransportKind {
  return current === "sse" ? "ws" : "sse";
}

export function shouldProbeAuthOnFailure(consecutiveFailures: number): boolean {
  return (
    consecutiveFailures > 0 &&
    consecutiveFailures % WS_AUTH_PROBE_THRESHOLD === 0
  );
}

export function nextTransportOnFailure(
  current: TransportKind,
  consecutiveFailures: number,
  options?: { immediateFailover?: boolean; allowSse?: boolean },
): { transport: TransportKind; consecutiveFailures: number; switched: boolean } {
  const allowSse = options?.allowSse ?? true;
  if (
    options?.immediateFailover ||
    consecutiveFailures >= WS_MAX_CONSECUTIVE_HANDSHAKE_FAILURES
  ) {
    const candidate = alternateTransport(current);
    if (candidate === "sse" && !allowSse) {
      return {
        transport: "ws",
        consecutiveFailures: 0,
        switched: current !== "ws",
      };
    }
    return {
      transport: candidate,
      consecutiveFailures: 0,
      switched: candidate !== current,
    };
  }
  return {
    transport: current,
    consecutiveFailures,
    switched: false,
  };
}

export interface BuildRealtimeUrlOptions {
  origin?: string;
  protocol?: string;
  host?: string;
  afterSeq?: number;
  epoch?: string;
}

export function buildRealtimeUrl(
  transport: TransportKind,
  options: BuildRealtimeUrlOptions = {},
): string {
  const params = new URLSearchParams();
  if (options.afterSeq !== undefined && options.afterSeq > 0) {
    params.set("after_seq", String(options.afterSeq));
  }
  if (options.epoch) {
    params.set("epoch", options.epoch);
  }
  if (transport === "ws") {
    params.set("hello", "1");
    const wsProtocol =
      options.protocol === "https:" || options.protocol === "wss:" ? "wss:" : "ws:";
    const qs = params.toString();
    const path = `/api/v1/events${qs ? `?${qs}` : ""}`;
    if (options.host) {
      return `${wsProtocol}//${options.host}${path}`;
    }
    return path;
  }

  const qs = params.toString();
  const path = `/api/v1/events/stream${qs ? `?${qs}` : ""}`;
  if (options.origin) {
    return `${options.origin}${path}`;
  }
  return path;
}
