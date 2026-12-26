import * as React from "react";
import type { WSEventEnvelope } from "@/lib/api";
import {
  createRealtimeCoordinator,
  type RealtimeCoordinator,
} from "@/lib/realtime-leader";
import {
  PRIMARY_REALTIME_TRANSPORT,
  SSE_HANDSHAKE_TIMEOUT_MS,
  buildRealtimeUrl,
  canAttemptWsConnect,
  computeWsReconnectDelayMs,
  nextTransportOnFailure,
  shouldProbeAuthOnFailure,
  type TransportKind,
} from "@/lib/ws-reconnect";

const HEARTBEAT_INTERVAL_MS = 25_000;
const HEARTBEAT_TIMEOUT_MS = 12_000;
const LEADER_CHANNEL_HEARTBEAT_MS = 20_000;

export interface UseWsEventsOptions {
  /**
   * Called after repeated handshake failures (or 401/403 probe) to verify
   * whether the operator session is still active. Returning `false` pauses
   * retries until authentication state changes.
   */
  onHandshakeFailure?: () => Promise<boolean> | boolean;
  preferredTransport?: TransportKind;
}

export function useWsEvents(
  enabled: boolean,
  onEvent: (event: WSEventEnvelope) => void,
  options?: UseWsEventsOptions,
): { connected: boolean; transport: TransportKind | null } {
  const [connected, setConnected] = React.useState(false);
  const [transport, setTransport] = React.useState<TransportKind | null>(null);
  const lastSeqRef = React.useRef(0);
  const lastEpochRef = React.useRef("");
  const preferredTransport = options?.preferredTransport ?? PRIMARY_REALTIME_TRANSPORT;

  const handleEvent = React.useEffectEvent(onEvent);
  const handleHandshakeFailure = React.useEffectEvent(
    async (): Promise<boolean> => {
      if (!options?.onHandshakeFailure) return true;
      return options.onHandshakeFailure();
    },
  );

  React.useEffect(() => {
    if (!enabled || typeof window === "undefined") {
      lastSeqRef.current = 0;
      lastEpochRef.current = "";
      setConnected(false);
      setTransport(null);
      return;
    }

    let closed = false;
    let activeEs: EventSource | null = null;
    let activeWs: WebSocket | null = null;
    let probeAbort: AbortController | null = null;
    let reconnectTimer: ReturnType<typeof setTimeout> | undefined;
    let sseHandshakeTimer: ReturnType<typeof setTimeout> | undefined;
    let heartbeatTimer: ReturnType<typeof setInterval> | undefined;
    let pongTimeoutTimer: ReturnType<typeof setTimeout> | undefined;
    let leaderHeartbeatTimer: ReturnType<typeof setInterval> | undefined;

    let activeTransport: TransportKind =
      preferredTransport === "sse" && typeof EventSource === "undefined"
        ? "ws"
        : preferredTransport;
    let sseUnsupported = false;
    let attempt = 0;
    let consecutiveFailures = 0;
    let authPaused = false;
    let isActiveLeader = false;
    let coordinator: RealtimeCoordinator | null = null;

    const updateCursorFromReady = (payload: unknown) => {
      if (!payload || typeof payload !== "object") return;
      const record = payload as Record<string, unknown>;
      const nextEpoch = typeof record.epoch === "string" ? record.epoch : "";
      const latestSeq = typeof record.latest_seq === "number" ? record.latest_seq : 0;
      if (nextEpoch && nextEpoch !== lastEpochRef.current) {
        lastEpochRef.current = nextEpoch;
        lastSeqRef.current = latestSeq;
      } else if (lastSeqRef.current === 0 && latestSeq > 0) {
        lastSeqRef.current = latestSeq;
      }
    };

    const applyEnvelopeCursor = (envelope: WSEventEnvelope) => {
      if (typeof envelope.seq === "number" && envelope.seq > lastSeqRef.current) {
        lastSeqRef.current = envelope.seq;
      }
      if (envelope.type === "system.resync_required") {
        const resyncEpoch =
          typeof envelope.payload.epoch === "string" ? envelope.payload.epoch : "";
        const resyncLatest =
          typeof envelope.payload.latest_seq === "number" ? envelope.payload.latest_seq : 0;
        if (resyncEpoch) {
          lastEpochRef.current = resyncEpoch;
        }
        lastSeqRef.current = resyncLatest;
      }
    };

    const clearReconnectTimer = () => {
      if (reconnectTimer !== undefined) {
        clearTimeout(reconnectTimer);
        reconnectTimer = undefined;
      }
    };

    const clearSseHandshakeTimer = () => {
      if (sseHandshakeTimer !== undefined) {
        clearTimeout(sseHandshakeTimer);
        sseHandshakeTimer = undefined;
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

    const clearLeaderHeartbeat = () => {
      if (leaderHeartbeatTimer !== undefined) {
        clearInterval(leaderHeartbeatTimer);
        leaderHeartbeatTimer = undefined;
      }
    };

    const abortProbe = () => {
      if (probeAbort) {
        probeAbort.abort();
        probeAbort = null;
      }
    };

    const closeActiveSockets = () => {
      clearSseHandshakeTimer();
      clearHeartbeatTimers();
      abortProbe();
      if (activeEs) {
        activeEs.close();
        activeEs = null;
      }
      if (activeWs) {
        const ws = activeWs;
        activeWs = null;
        if (ws.readyState === WebSocket.OPEN || ws.readyState === WebSocket.CONNECTING) {
          ws.close();
        }
      }
    };

    const clearAllTimersAndSockets = () => {
      clearReconnectTimer();
      clearLeaderHeartbeat();
      closeActiveSockets();
    };

    const startWsHeartbeat = (socket: WebSocket) => {
      if (heartbeatTimer !== undefined) {
        clearInterval(heartbeatTimer);
      }
      heartbeatTimer = setInterval(() => {
        if (closed || activeWs !== socket || socket.readyState !== WebSocket.OPEN) return;
        try {
          socket.send('{"type":"ping"}');
        } catch {
          socket.close();
          return;
        }
        clearPongTimeout();
        pongTimeoutTimer = setTimeout(() => {
          if (!closed && activeWs === socket && socket.readyState === WebSocket.OPEN) {
            socket.close();
          }
        }, HEARTBEAT_TIMEOUT_MS);
      }, HEARTBEAT_INTERVAL_MS);
    };

    const scheduleReconnect = () => {
      if (
        closed ||
        authPaused ||
        !isActiveLeader ||
        reconnectTimer !== undefined
      ) {
        return;
      }
      if (!canAttemptWsConnect()) return;
      const delay = computeWsReconnectDelayMs(attempt);
      attempt += 1;
      reconnectTimer = setTimeout(() => {
        reconnectTimer = undefined;
        connect();
      }, delay);
    };

    const verifyAuthAndContinue = async (): Promise<boolean> => {
      try {
        const ok = await handleHandshakeFailure();
        if (closed || !isActiveLeader) return false;
        if (!ok) {
          authPaused = true;
          clearReconnectTimer();
          closeActiveSockets();
          return false;
        }
        return true;
      } catch {
        return !closed && isActiveLeader;
      }
    };

    const handlePreOpenFailure = (
      failedTransport: TransportKind,
      immediateFailover: boolean,
      immediateConnect = false,
    ) => {
      if (closed || authPaused || !isActiveLeader) return;
      consecutiveFailures += 1;
      const outcome = nextTransportOnFailure(failedTransport, consecutiveFailures, {
        immediateFailover,
        allowSse: typeof EventSource !== "undefined" && !sseUnsupported,
      });
      activeTransport = outcome.transport;
      consecutiveFailures = outcome.consecutiveFailures;

      if (outcome.switched) {
        if (immediateFailover && immediateConnect) {
          attempt = 0;
          connect();
          return;
        }
        scheduleReconnect();
        return;
      }

      if (shouldProbeAuthOnFailure(consecutiveFailures)) {
        void verifyAuthAndContinue().then((shouldContinue) => {
          if (shouldContinue && !activeEs && !activeWs) {
            scheduleReconnect();
          }
        });
        return;
      }

      scheduleReconnect();
    };

    const probeSseFailure = async (url: string) => {
      abortProbe();
      const ctrl = new AbortController();
      probeAbort = ctrl;
      let outcome: "auth" | "unsupported" | "transient" = "transient";
      try {
        const res = await fetch(url, {
          method: "GET",
          credentials: "same-origin",
          headers: { Accept: "text/event-stream" },
          signal: ctrl.signal,
        });
        const contentType = (res.headers.get("content-type") ?? "").toLowerCase();
        if (res.status === 401 || res.status === 403) {
          outcome = "auth";
        } else if (
          res.status === 404 ||
          res.status === 405 ||
          res.status === 501 ||
          (res.ok && !contentType.includes("text/event-stream"))
        ) {
          outcome = "unsupported";
        }
      } catch {
        outcome = "transient";
      } finally {
        ctrl.abort();
        if (probeAbort === ctrl) {
          probeAbort = null;
        }
      }

      if (closed || authPaused || !isActiveLeader) return;
      if (outcome === "auth") {
        const shouldContinue = await verifyAuthAndContinue();
        if (shouldContinue) {
          handlePreOpenFailure("sse", false);
        }
        return;
      }
      if (outcome === "unsupported") {
        sseUnsupported = true;
        handlePreOpenFailure("sse", true, true);
        return;
      }
      handlePreOpenFailure("sse", false);
    };

    const connectSSE = () => {
      if (typeof EventSource === "undefined") {
        activeTransport = "ws";
        connectWS();
        return;
      }
      const url = buildRealtimeUrl("sse", {
        afterSeq: lastSeqRef.current,
        epoch: lastEpochRef.current,
      });
      let es: EventSource;
      try {
        es = new EventSource(url, { withCredentials: true });
      } catch {
        handlePreOpenFailure("sse", true, true);
        return;
      }
      activeEs = es;
      let opened = false;

      const markOpen = () => {
        if (closed || activeEs !== es || !isActiveLeader) return;
        clearSseHandshakeTimer();
        opened = true;
        attempt = 0;
        consecutiveFailures = 0;
        authPaused = false;
        setConnected(true);
        setTransport("sse");
        coordinator?.publishStatus(true, "sse", lastSeqRef.current, lastEpochRef.current);
      };

      sseHandshakeTimer = setTimeout(() => {
        if (closed || activeEs !== es || opened) return;
        es.close();
        activeEs = null;
        setConnected(false);
        coordinator?.publishStatus(false, "sse", lastSeqRef.current, lastEpochRef.current);
        handlePreOpenFailure("sse", false);
      }, SSE_HANDSHAKE_TIMEOUT_MS);

      es.addEventListener("ready", (ev) => {
        if (closed || activeEs !== es || !isActiveLeader) return;
        if (typeof (ev as MessageEvent<unknown>).data === "string") {
          try {
            const readyPayload: unknown = JSON.parse((ev as MessageEvent<string>).data);
            updateCursorFromReady(readyPayload);
          } catch {
            // Ignore malformed ready frame
          }
        }
        markOpen();
      });

      es.addEventListener("open", () => {
        markOpen();
      });

      es.onmessage = (msg) => {
        if (closed || activeEs !== es || !isActiveLeader) return;
        if (typeof msg.data !== "string") return;
        try {
          const raw: unknown = JSON.parse(msg.data);
          if (!raw || typeof raw !== "object") return;
          const record = raw as Record<string, unknown>;
          if (typeof record.type !== "string") return;
          const envelope = raw as WSEventEnvelope;
          applyEnvelopeCursor(envelope);
          coordinator?.publishEvent(envelope);
          handleEvent(envelope);
        } catch {
          // Ignore malformed event frames
        }
      };

      es.onerror = () => {
        clearSseHandshakeTimer();
        if (activeEs === es) {
          es.close();
          activeEs = null;
        }
        if (closed || !isActiveLeader) return;
        setConnected(false);
        coordinator?.publishStatus(false, "sse", lastSeqRef.current, lastEpochRef.current);

        if (opened) {
          consecutiveFailures = 0;
          scheduleReconnect();
          return;
        }
        void probeSseFailure(url);
      };
    };

    const connectWS = () => {
      const url = buildRealtimeUrl("ws", {
        protocol: window.location.protocol,
        host: window.location.host,
        afterSeq: lastSeqRef.current,
        epoch: lastEpochRef.current,
      });
      let socket: WebSocket;
      try {
        socket = new WebSocket(url);
      } catch {
        handlePreOpenFailure("ws", false);
        return;
      }
      activeWs = socket;
      let opened = false;

      socket.addEventListener("open", () => {
        if (closed || activeWs !== socket || !isActiveLeader) return;
        opened = true;
        attempt = 0;
        consecutiveFailures = 0;
        authPaused = false;
        setConnected(true);
        setTransport("ws");
        coordinator?.publishStatus(true, "ws", lastSeqRef.current, lastEpochRef.current);
        startWsHeartbeat(socket);
      });

      socket.addEventListener("message", (msg) => {
        if (
          closed ||
          activeWs !== socket ||
          !isActiveLeader ||
          typeof msg.data !== "string"
        ) {
          return;
        }
        clearPongTimeout();
        try {
          const raw: unknown = JSON.parse(msg.data);
          if (!raw || typeof raw !== "object") return;
          const record = raw as Record<string, unknown>;
          if (typeof record.type !== "string") return;
          if (record.type === "ws.pong") {
            return;
          }
          if (record.type === "ws.connected") {
            updateCursorFromReady(record.payload);
            coordinator?.publishStatus(true, "ws", lastSeqRef.current, lastEpochRef.current);
            return;
          }
          const envelope = raw as WSEventEnvelope;
          applyEnvelopeCursor(envelope);
          coordinator?.publishEvent(envelope);
          handleEvent(envelope);
        } catch {
          // Ignore malformed event frames
        }
      });

      socket.addEventListener("close", () => {
        if (activeWs === socket) {
          activeWs = null;
        }
        clearHeartbeatTimers();
        if (closed || !isActiveLeader) return;
        setConnected(false);
        coordinator?.publishStatus(false, "ws", lastSeqRef.current, lastEpochRef.current);

        if (opened) {
          consecutiveFailures = 0;
          scheduleReconnect();
          return;
        }
        handlePreOpenFailure("ws", false);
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

    const connect = () => {
      if (closed || authPaused || !isActiveLeader) {
        return;
      }
      if (!canAttemptWsConnect()) {
        setConnected(false);
        coordinator?.publishStatus(false, activeTransport, lastSeqRef.current, lastEpochRef.current);
        return;
      }
      if (activeEs || activeWs) {
        return;
      }
      clearReconnectTimer();
      if (activeTransport === "sse") {
        connectSSE();
      } else {
        connectWS();
      }
    };

    const resumeConnection = (pingIfOpen: boolean) => {
      if (closed || !isActiveLeader || !canAttemptWsConnect()) return;
      if (activeEs && activeEs.readyState !== EventSource.CLOSED) {
        return;
      }
      if (activeWs && activeWs.readyState === WebSocket.OPEN) {
        if (pingIfOpen) {
          try {
            activeWs.send('{"type":"ping"}');
            clearPongTimeout();
            const current = activeWs;
            pongTimeoutTimer = setTimeout(() => {
              if (!closed && activeWs === current && current.readyState === WebSocket.OPEN) {
                current.close();
              }
            }, HEARTBEAT_TIMEOUT_MS);
          } catch {
            activeWs.close();
          }
        }
        return;
      }
      if (activeWs && activeWs.readyState === WebSocket.CONNECTING) {
        return;
      }
      attempt = 0;
      consecutiveFailures = 0;
      authPaused = false;
      connect();
    };

    coordinator = createRealtimeCoordinator({
      onBecomeLeader: (resume) => {
        if (closed) return;
        isActiveLeader = true;
        if (resume.epoch && resume.epoch !== lastEpochRef.current) {
          lastEpochRef.current = resume.epoch;
          lastSeqRef.current = resume.seq;
        } else if (resume.seq > lastSeqRef.current) {
          lastSeqRef.current = resume.seq;
        }
        clearLeaderHeartbeat();
        leaderHeartbeatTimer = setInterval(() => {
          coordinator?.sendHeartbeat();
        }, LEADER_CHANNEL_HEARTBEAT_MS);
        attempt = 0;
        consecutiveFailures = 0;
        authPaused = false;
        connect();
      },
      onLoseLeader: () => {
        isActiveLeader = false;
        clearAllTimersAndSockets();
      },
      onFollowerStatus: (status) => {
        if (closed) return;
        if (status.epoch && status.epoch !== lastEpochRef.current) {
          lastEpochRef.current = status.epoch;
          lastSeqRef.current = status.seq;
        } else if (status.seq > lastSeqRef.current) {
          lastSeqRef.current = status.seq;
        }
        setConnected(status.connected);
        setTransport(status.transport);
      },
      onFollowerEvent: (event) => {
        if (closed) return;
        applyEnvelopeCursor(event);
        handleEvent(event);
      },
    });

    const handleOnline = () => {
      if (closed) return;
      sseUnsupported = false;
      if (isActiveLeader) {
        resumeConnection(true);
      } else {
        coordinator?.notifyVisibility(document.visibilityState !== "hidden");
      }
    };

    const handleOffline = () => {
      clearAllTimersAndSockets();
      setConnected(false);
      coordinator?.publishStatus(false, activeTransport, lastSeqRef.current, lastEpochRef.current);
    };

    const handleVisibilityChange = () => {
      if (closed) return;
      const visible = document.visibilityState !== "hidden";
      coordinator?.notifyVisibility(visible);
      if (!visible) {
        clearReconnectTimer();
        return;
      }
      if (isActiveLeader) {
        resumeConnection(true);
      }
    };

    const handleFocus = () => {
      if (closed) return;
      if (isActiveLeader) {
        resumeConnection(false);
      } else {
        coordinator?.notifyVisibility(document.visibilityState !== "hidden");
      }
    };

    window.addEventListener("online", handleOnline);
    window.addEventListener("offline", handleOffline);
    window.addEventListener("focus", handleFocus);
    document.addEventListener("visibilitychange", handleVisibilityChange);

    return () => {
      closed = true;
      isActiveLeader = false;
      setConnected(false);
      setTransport(null);
      window.removeEventListener("online", handleOnline);
      window.removeEventListener("offline", handleOffline);
      window.removeEventListener("focus", handleFocus);
      document.removeEventListener("visibilitychange", handleVisibilityChange);
      clearAllTimersAndSockets();
      coordinator?.stop();
      coordinator = null;
    };
  }, [enabled, preferredTransport]);

  return { connected, transport };
}
