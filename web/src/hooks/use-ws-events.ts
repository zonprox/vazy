import * as React from "react";
import type { WSEventEnvelope } from "@/lib/api";
import {
  WS_AUTH_PROBE_THRESHOLD,
  WS_MAX_CONSECUTIVE_HANDSHAKE_FAILURES,
  canAttemptWsConnect,
  computeWsReconnectDelayMs,
} from "@/lib/ws-reconnect";

const HEARTBEAT_INTERVAL_MS = 25_000;
const HEARTBEAT_TIMEOUT_MS = 12_000;

export interface UseWsEventsOptions {
  /**
   * Called after repeated handshake failures (closing before `open`) to verify
   * whether the operator session is still active. Returning `false` pauses
   * retries until authentication state changes.
   */
  onHandshakeFailure?: () => Promise<boolean> | boolean;
}

export function useWsEvents(
  enabled: boolean,
  onEvent: (event: WSEventEnvelope) => void,
  options?: UseWsEventsOptions,
): { connected: boolean } {
  const [connected, setConnected] = React.useState(false);
  const handleEvent = React.useEffectEvent(onEvent);
  const handleHandshakeFailure = React.useEffectEvent(
    async (): Promise<boolean> => {
      if (!options?.onHandshakeFailure) return true;
      return options.onHandshakeFailure();
    },
  );

  React.useEffect(() => {
    if (!enabled || typeof window === "undefined") {
      setConnected(false);
      return;
    }

    let closed = false;
    let ws: WebSocket | null = null;
    let reconnectTimer: ReturnType<typeof setTimeout> | undefined;
    let heartbeatTimer: ReturnType<typeof setInterval> | undefined;
    let pongTimeoutTimer: ReturnType<typeof setTimeout> | undefined;
    let attempt = 0;
    let consecutiveHandshakeFailures = 0;
    let authProbedInStreak = false;
    let pausedForFailures = false;

    const clearReconnectTimer = () => {
      if (reconnectTimer !== undefined) {
        clearTimeout(reconnectTimer);
        reconnectTimer = undefined;
      }
    };

    const clearPongTimeout = () => {
      if (pongTimeoutTimer !== undefined) {
        clearTimeout(pongTimeoutTimer);
        pongTimeoutTimer = undefined;
      }
    };

    const clearHeartbeatTimers = () => {
      clearPongTimeout();
      if (heartbeatTimer !== undefined) {
        clearInterval(heartbeatTimer);
        heartbeatTimer = undefined;
      }
    };

    const clearTimers = () => {
      clearReconnectTimer();
      clearHeartbeatTimers();
    };

    const startHeartbeat = (socket: WebSocket) => {
      if (heartbeatTimer !== undefined) {
        clearInterval(heartbeatTimer);
      }
      heartbeatTimer = setInterval(() => {
        if (closed || socket.readyState !== WebSocket.OPEN) return;
        try {
          socket.send('{"type":"ping"}');
        } catch {
          socket.close();
          return;
        }
        clearPongTimeout();
        pongTimeoutTimer = setTimeout(() => {
          if (!closed && socket.readyState === WebSocket.OPEN) {
            socket.close();
          }
        }, HEARTBEAT_TIMEOUT_MS);
      }, HEARTBEAT_INTERVAL_MS);
    };

    const scheduleReconnect = () => {
      if (closed || pausedForFailures || reconnectTimer !== undefined) return;
      if (!canAttemptWsConnect()) return;
      const delay = computeWsReconnectDelayMs(attempt);
      attempt += 1;
      reconnectTimer = setTimeout(() => {
        reconnectTimer = undefined;
        connect();
      }, delay);
    };

    const connect = () => {
      if (closed || pausedForFailures || !canAttemptWsConnect()) return;
      if (ws && (ws.readyState === WebSocket.OPEN || ws.readyState === WebSocket.CONNECTING)) {
        return;
      }
      clearReconnectTimer();

      const protocol = window.location.protocol === "https:" ? "wss:" : "ws:";
      const url = `${protocol}//${window.location.host}/api/v1/events`;
      let socket: WebSocket;
      try {
        socket = new WebSocket(url);
      } catch {
        consecutiveHandshakeFailures += 1;
        if (consecutiveHandshakeFailures >= WS_MAX_CONSECUTIVE_HANDSHAKE_FAILURES) {
          pausedForFailures = true;
          return;
        }
        scheduleReconnect();
        return;
      }
      ws = socket;
      let opened = false;

      socket.addEventListener("open", () => {
        if (closed || ws !== socket) return;
        opened = true;
        attempt = 0;
        consecutiveHandshakeFailures = 0;
        authProbedInStreak = false;
        pausedForFailures = false;
        setConnected(true);
        startHeartbeat(socket);
      });

      socket.addEventListener("message", (msg) => {
        if (closed || ws !== socket || typeof msg.data !== "string") return;
        clearPongTimeout();
        try {
          const raw: unknown = JSON.parse(msg.data);
          if (!raw || typeof raw !== "object") return;
          const record = raw as Record<string, unknown>;
          if (typeof record.type !== "string") return;
          if (record.type === "ws.connected" || record.type === "ws.pong") {
            return;
          }
          handleEvent(raw as WSEventEnvelope);
        } catch {
          // Ignore malformed event frames
        }
      });

      socket.addEventListener("close", () => {
        if (ws === socket) {
          ws = null;
        }
        clearHeartbeatTimers();
        if (closed) return;
        setConnected(false);

        if (opened) {
          consecutiveHandshakeFailures = 0;
          authProbedInStreak = false;
          scheduleReconnect();
          return;
        }

        consecutiveHandshakeFailures += 1;
        if (consecutiveHandshakeFailures >= WS_MAX_CONSECUTIVE_HANDSHAKE_FAILURES) {
          pausedForFailures = true;
          return;
        }

        if (consecutiveHandshakeFailures === WS_AUTH_PROBE_THRESHOLD && !authProbedInStreak) {
          authProbedInStreak = true;
          void handleHandshakeFailure()
            .then((shouldContinue) => {
              if (closed) return;
              if (!shouldContinue) {
                pausedForFailures = true;
                clearTimers();
                return;
              }
              if (!ws) {
                scheduleReconnect();
              }
            })
            .catch(() => {
              if (!closed && !ws) {
                scheduleReconnect();
              }
            });
          return;
        }

        scheduleReconnect();
      });

      socket.addEventListener("error", () => {
        if (
          socket.readyState === WebSocket.OPEN ||
          socket.readyState === WebSocket.CONNECTING
        ) {
          socket.close();
        }
      });
    };

    const resumeConnection = (pingIfOpen: boolean) => {
      if (closed || !canAttemptWsConnect()) return;
      if (ws && ws.readyState === WebSocket.OPEN) {
        if (pingIfOpen) {
          // Verify socket liveness immediately upon tab wake / network resume.
          try {
            ws.send('{"type":"ping"}');
            clearPongTimeout();
            const current = ws;
            pongTimeoutTimer = setTimeout(() => {
              if (!closed && current.readyState === WebSocket.OPEN) {
                current.close();
              }
            }, HEARTBEAT_TIMEOUT_MS);
          } catch {
            ws.close();
          }
        }
        return;
      }
      if (ws && ws.readyState === WebSocket.CONNECTING) {
        return;
      }
      attempt = 0;
      consecutiveHandshakeFailures = 0;
      authProbedInStreak = false;
      pausedForFailures = false;
      connect();
    };

    const handleOnline = () => {
      resumeConnection(true);
    };

    const handleOffline = () => {
      clearTimers();
      if (ws && (ws.readyState === WebSocket.OPEN || ws.readyState === WebSocket.CONNECTING)) {
        ws.close();
      }
      setConnected(false);
    };

    const handleVisibilityChange = () => {
      if (closed) return;
      if (document.visibilityState === "hidden") {
        // Stop background reconnect churn while disconnected; keep healthy OPEN sockets live.
        clearReconnectTimer();
        return;
      }
      resumeConnection(true);
    };

    const handleFocus = () => {
      resumeConnection(false);
    };

    window.addEventListener("online", handleOnline);
    window.addEventListener("offline", handleOffline);
    window.addEventListener("focus", handleFocus);
    document.addEventListener("visibilitychange", handleVisibilityChange);
    connect();

    return () => {
      closed = true;
      setConnected(false);
      window.removeEventListener("online", handleOnline);
      window.removeEventListener("offline", handleOffline);
      window.removeEventListener("focus", handleFocus);
      document.removeEventListener("visibilitychange", handleVisibilityChange);
      clearTimers();
      if (ws && (ws.readyState === WebSocket.OPEN || ws.readyState === WebSocket.CONNECTING)) {
        ws.close();
      }
      ws = null;
    };
  }, [enabled]);

  return { connected };
}
