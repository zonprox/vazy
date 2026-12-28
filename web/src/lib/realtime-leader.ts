import type { WSEventEnvelope } from "./api";
import type { TransportKind } from "./ws-reconnect";

export const REALTIME_CHANNEL_NAME = "vazy-realtime-v1";
export const REALTIME_LOCK_NAME = "vazy-realtime-leader";

export type RealtimeChannelMessage =
  | { kind: "hello"; senderId: string }
  | {
      kind: "status";
      senderId: string;
      connected: boolean;
      transport: TransportKind | null;
      seq: number;
      epoch: string;
    }
  | { kind: "event"; senderId: string; event: WSEventEnvelope }
  | { kind: "heartbeat"; senderId: string; ts: number; seq: number; epoch: string }
  | { kind: "request_yield"; senderId: string };

export interface BroadcastChannelLike {
  postMessage: (message: unknown) => void;
  close: () => void;
  addEventListener: (type: "message", listener: (event: MessageEvent<unknown>) => void) => void;
  removeEventListener: (type: "message", listener: (event: MessageEvent<unknown>) => void) => void;
}

export interface LockManagerLike {
  request: (
    name: string,
    options: { mode?: "exclusive" | "shared"; ifAvailable?: boolean },
    callback: () => Promise<void>,
  ) => Promise<void>;
}

export interface RealtimeResumeCursor {
  seq: number;
  epoch: string;
}

export interface RealtimeLeaderStatus {
  connected: boolean;
  transport: TransportKind | null;
  seq: number;
  epoch: string;
}

export interface RealtimeCoordinatorOptions {
  onBecomeLeader: (resume: RealtimeResumeCursor) => void;
  onLoseLeader: () => void;
  onFollowerStatus: (status: RealtimeLeaderStatus) => void;
  onFollowerEvent: (event: WSEventEnvelope) => void;
  isVisible?: () => boolean;
  broadcastChannelFactory?: (name: string) => BroadcastChannelLike;
  locks?: LockManagerLike | null;
  channelName?: string;
  lockName?: string;
}

export interface RealtimeCoordinator {
  isLeader: () => boolean;
  isSharedMode: () => boolean;
  publishStatus: (
    connected: boolean,
    transport: TransportKind | null,
    seq: number,
    epoch: string,
  ) => void;
  publishEvent: (event: WSEventEnvelope) => void;
  sendHeartbeat: () => void;
  notifyVisibility: (visible: boolean) => void;
  yieldLeadership: () => void;
  stop: () => void;
}

function defaultIsVisible(): boolean {
  if (typeof document === "undefined") return true;
  return document.visibilityState !== "hidden";
}

function generateTabId(): string {
  if (typeof crypto !== "undefined" && typeof crypto.randomUUID === "function") {
    return crypto.randomUUID();
  }
  return `tab-${Math.random().toString(36).slice(2)}-${Date.now().toString(36)}`;
}

function isRealtimeChannelMessage(raw: unknown): raw is RealtimeChannelMessage {
  if (!raw || typeof raw !== "object") return false;
  const record = raw as Record<string, unknown>;
  return typeof record.kind === "string" && typeof record.senderId === "string";
}

export function createRealtimeCoordinator(
  options: RealtimeCoordinatorOptions,
): RealtimeCoordinator {
  const senderId = generateTabId();
  const isVisible = options.isVisible ?? defaultIsVisible;
  const channelName = options.channelName ?? REALTIME_CHANNEL_NAME;
  const lockName = options.lockName ?? REALTIME_LOCK_NAME;

  const resolvedChannelFactory =
    options.broadcastChannelFactory ??
    (typeof BroadcastChannel !== "undefined"
      ? (name: string): BroadcastChannelLike => new BroadcastChannel(name)
      : null);

  const resolvedLocks: LockManagerLike | null =
    options.locks !== undefined
      ? options.locks
      : typeof navigator !== "undefined" && navigator.locks
        ? (navigator.locks as unknown as LockManagerLike)
        : null;

  let disposed = false;
  let leader = false;
  let lockPending = false;
  let releaseCurrentLock: (() => void) | null = null;
  let channel: BroadcastChannelLike | null = null;
  let sharedMode = false;

  let latestSeq = 0;
  let latestEpoch = "";
  let currentConnected = false;
  let currentTransport: TransportKind | null = null;

  const updateCursor = (seq: number, epoch: string) => {
    if (seq > latestSeq) {
      latestSeq = seq;
    }
    if (epoch) {
      if (epoch !== latestEpoch) {
        latestEpoch = epoch;
        latestSeq = seq;
      }
    }
  };

  const postMessage = (msg: RealtimeChannelMessage) => {
    if (!channel || disposed) return;
    try {
      channel.postMessage(msg);
    } catch {
      // Ignore closed channel races
    }
  };

  const yieldLeadership = () => {
    if (!leader || !releaseCurrentLock) return;
    const release = releaseCurrentLock;
    releaseCurrentLock = null;
    leader = false;
    currentConnected = false;
    currentTransport = null;
    options.onLoseLeader();
    release();
  };

  const fallbackToLocalLeader = () => {
    if (channel) {
      channel.removeEventListener("message", handleChannelMessage);
      try {
        channel.close();
      } catch {
        // Ignore close error
      }
      channel = null;
    }
    sharedMode = false;
    leader = true;
    currentConnected = false;
    currentTransport = null;
    const resume: RealtimeResumeCursor = { seq: latestSeq, epoch: latestEpoch };
    queueMicrotask(() => {
      if (!disposed && leader) {
        options.onBecomeLeader(resume);
      }
    });
  };

  const ensureLockRequested = () => {
    if (disposed || !sharedMode || !resolvedLocks || leader || lockPending) {
      return;
    }
    lockPending = true;
    let reqPromise: Promise<void>;
    try {
      reqPromise = resolvedLocks.request(
        lockName,
        { mode: "exclusive", ifAvailable: false },
        async () => {
          lockPending = false;
          if (disposed) return;

          // If this tab is hidden while another visible tab might want the lock, still
          // acquire cleanly unless yielded; if it stays disconnected while hidden it yields.
          await new Promise<void>((resolve) => {
            let resolved = false;
            const finish = () => {
              if (resolved) return;
              resolved = true;
              resolve();
            };
            releaseCurrentLock = finish;
            leader = true;
            currentConnected = false;
            currentTransport = null;
            options.onBecomeLeader({ seq: latestSeq, epoch: latestEpoch });
          });

          if (leader) {
            leader = false;
            releaseCurrentLock = null;
            currentConnected = false;
            currentTransport = null;
            if (!disposed) {
              options.onLoseLeader();
            }
          }
        },
      );
    } catch {
      lockPending = false;
      if (!disposed) {
        fallbackToLocalLeader();
      }
      return;
    }

    void reqPromise.catch(() => {
      lockPending = false;
      if (disposed) return;
      // Fallback cleanly to local leader mode if lock API fails in sandboxed context.
      fallbackToLocalLeader();
    });
  };

  const handleChannelMessage = (ev: MessageEvent<unknown>) => {
    if (disposed || !isRealtimeChannelMessage(ev.data)) return;
    const msg = ev.data;
    if (msg.senderId === senderId) return;

    switch (msg.kind) {
      case "hello":
        if (leader) {
          postMessage({
            kind: "status",
            senderId,
            connected: currentConnected,
            transport: currentTransport,
            seq: latestSeq,
            epoch: latestEpoch,
          });
        }
        break;
      case "status":
        if (!leader) {
          updateCursor(msg.seq, msg.epoch);
          currentConnected = msg.connected;
          currentTransport = msg.transport;
          options.onFollowerStatus({
            connected: msg.connected,
            transport: msg.transport,
            seq: latestSeq,
            epoch: latestEpoch,
          });
        }
        break;
      case "event":
        if (!leader) {
          if (msg.event.type === "system.resync_required") {
            const payload = msg.event.payload as { latest_seq?: unknown; epoch?: unknown } | undefined;
            const nextSeq = typeof payload?.latest_seq === "number" ? payload.latest_seq : (typeof msg.event.seq === "number" ? msg.event.seq : latestSeq);
            const nextEpoch = typeof payload?.epoch === "string" ? payload.epoch : latestEpoch;
            updateCursor(nextSeq, nextEpoch);
          } else if (typeof msg.event.seq === "number" && msg.event.seq > latestSeq) {
            latestSeq = msg.event.seq;
          }
          options.onFollowerEvent(msg.event);
        }
        break;
      case "heartbeat":
        if (!leader) {
          updateCursor(msg.seq, msg.epoch);
        }
        break;
      case "request_yield":
        if (leader && !isVisible() && !currentConnected) {
          yieldLeadership();
        }
        break;
    }
  };

  if (resolvedChannelFactory && resolvedLocks) {
    try {
      channel = resolvedChannelFactory(channelName);
      sharedMode = true;
      channel.addEventListener("message", handleChannelMessage);
      postMessage({ kind: "hello", senderId });
      ensureLockRequested();
    } catch {
      fallbackToLocalLeader();
    }
  } else {
    fallbackToLocalLeader();
  }

  return {
    isLeader: () => leader,
    isSharedMode: () => sharedMode,
    publishStatus: (connected, transport, seq, epoch) => {
      updateCursor(seq, epoch);
      currentConnected = connected;
      currentTransport = transport;
      if (!leader) return;
      if (sharedMode) {
        postMessage({
          kind: "status",
          senderId,
          connected,
          transport,
          seq: latestSeq,
          epoch: latestEpoch,
        });
        if (!connected && !isVisible()) {
          yieldLeadership();
        }
      }
    },
    publishEvent: (event) => {
      if (event.type === "system.resync_required") {
        const payload = event.payload as { latest_seq?: unknown; epoch?: unknown } | undefined;
        const nextSeq = typeof payload?.latest_seq === "number" ? payload.latest_seq : (typeof event.seq === "number" ? event.seq : latestSeq);
        const nextEpoch = typeof payload?.epoch === "string" ? payload.epoch : latestEpoch;
        updateCursor(nextSeq, nextEpoch);
      } else if (typeof event.seq === "number" && event.seq > latestSeq) {
        latestSeq = event.seq;
      }
      if (!leader || !sharedMode) return;
      postMessage({
        kind: "event",
        senderId,
        event,
      });
    },
    sendHeartbeat: () => {
      if (!leader || !sharedMode) return;
      postMessage({
        kind: "heartbeat",
        senderId,
        ts: Date.now(),
        seq: latestSeq,
        epoch: latestEpoch,
      });
    },
    notifyVisibility: (visible) => {
      if (disposed || !sharedMode) return;
      if (leader) {
        if (!visible && !currentConnected) {
          yieldLeadership();
        }
        return;
      }
      if (visible) {
        postMessage({ kind: "hello", senderId });
        ensureLockRequested();
        if (!currentConnected) {
          postMessage({ kind: "request_yield", senderId });
        }
      }
    },
    yieldLeadership,
    stop: () => {
      if (disposed) return;
      disposed = true;
      const release = releaseCurrentLock;
      releaseCurrentLock = null;
      leader = false;
      if (release) {
        release();
      }
      if (channel) {
        channel.removeEventListener("message", handleChannelMessage);
        try {
          channel.close();
        } catch {
          // Ignore close error
        }
        channel = null;
      }
    },
  };
}
