import * as React from "react";
import type { WSEventEnvelope } from "@/lib/api";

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
    let timer: ReturnType<typeof setTimeout> | undefined;
    let attempt = 0;

    const connect = () => {
      if (closed) return;
      const protocol = window.location.protocol === "https:" ? "wss:" : "ws:";
      const url = `${protocol}//${window.location.host}/api/v1/events`;
      try {
        ws = new WebSocket(url);
      } catch {
        scheduleReconnect();
        return;
      }

      ws.addEventListener("open", () => {
        if (closed) return;
        attempt = 0;
        setConnected(true);
      });

      ws.addEventListener("message", (msg) => {
        if (closed || typeof msg.data !== "string") return;
        try {
          const parsed = JSON.parse(msg.data) as WSEventEnvelope;
          if (parsed && typeof parsed.type === "string") {
            handleEvent(parsed);
          }
        } catch {
          // Ignore malformed event frames
        }
      });

      ws.addEventListener("close", () => {
        if (closed) return;
        setConnected(false);
        scheduleReconnect();
      });

      ws.addEventListener("error", () => {
        ws?.close();
      });
    };

    const scheduleReconnect = () => {
      if (closed) return;
      const delayMs = Math.min(30_000, 1000 * 2 ** Math.min(attempt, 5));
      attempt += 1;
      timer = setTimeout(connect, delayMs);
    };

    connect();

    return () => {
      closed = true;
      setConnected(false);
      if (timer !== undefined) {
        clearTimeout(timer);
      }
      ws?.close();
    };
  }, [enabled]);

  return { connected };
}
