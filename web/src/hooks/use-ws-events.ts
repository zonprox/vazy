import * as React from "react";
import type { WSEventEnvelope } from "@/lib/api";

const HEARTBEAT_INTERVAL_MS = 25_000;
const HEARTBEAT_TIMEOUT_MS = 12_000;
const MAX_RECONNECT_DELAY_MS = 15_000;

export function useWsEvents(
  enabled: boolean,
  onEvent: (event: WSEventEnvelope) => void,
): { connected: boolean } {
  const [connected, setConnected] = React.useState(false);
  const handleEvent = React.useEffectEvent(onEvent);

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

    const clearTimers = () => {
      if (reconnectTimer !== undefined) {
        clearTimeout(reconnectTimer);
        reconnectTimer = undefined;
      }
      if (heartbeatTimer !== undefined) {
        clearInterval(heartbeatTimer);
        heartbeatTimer = undefined;
      }
      if (pongTimeoutTimer !== undefined) {
        clearTimeout(pongTimeoutTimer);
        pongTimeoutTimer = undefined;
      }
    };

    const clearPongTimeout = () => {
      if (pongTimeoutTimer !== undefined) {
        clearTimeout(pongTimeoutTimer);
        pongTimeoutTimer = undefined;
      }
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
      if (closed || reconnectTimer !== undefined) return;
      const baseDelay = Math.min(MAX_RECONNECT_DELAY_MS, 1000 * 2 ** Math.min(attempt, 4));
      const jitter = Math.floor(Math.random() * 400);
      attempt += 1;
      reconnectTimer = setTimeout(() => {
        reconnectTimer = undefined;
        connect();
      }, baseDelay + jitter);
    };

    const connect = () => {
      if (closed) return;
      if (ws && (ws.readyState === WebSocket.OPEN || ws.readyState === WebSocket.CONNECTING)) {
        return;
      }
      if (reconnectTimer !== undefined) {
        clearTimeout(reconnectTimer);
        reconnectTimer = undefined;
      }

      const protocol = window.location.protocol === "https:" ? "wss:" : "ws:";
      const url = `${protocol}//${window.location.host}/api/v1/events`;
      let socket: WebSocket;
      try {
        socket = new WebSocket(url);
      } catch {
        scheduleReconnect();
        return;
      }
      ws = socket;

      socket.addEventListener("open", () => {
        if (closed || ws !== socket) return;
        attempt = 0;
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
        clearPongTimeout();
        if (heartbeatTimer !== undefined) {
          clearInterval(heartbeatTimer);
          heartbeatTimer = undefined;
        }
        if (closed) return;
        setConnected(false);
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

    const handleWakeup = () => {
      if (closed) return;
      if (document.visibilityState === "hidden") return;
      if (ws && ws.readyState === WebSocket.OPEN) {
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
        return;
      }
      attempt = 0;
      connect();
    };

    window.addEventListener("online", handleWakeup);
    document.addEventListener("visibilitychange", handleWakeup);
    connect();

    return () => {
      closed = true;
      setConnected(false);
      window.removeEventListener("online", handleWakeup);
      document.removeEventListener("visibilitychange", handleWakeup);
      clearTimers();
      if (ws && (ws.readyState === WebSocket.OPEN || ws.readyState === WebSocket.CONNECTING)) {
        ws.close();
      }
      ws = null;
    };
  }, [enabled]);

  return { connected };
}
