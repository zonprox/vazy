import assert from "node:assert/strict";
import { describe, it } from "node:test";
import {
  WS_MAX_CONSECUTIVE_HANDSHAKE_FAILURES,
  WS_MAX_RECONNECT_DELAY_MS,
  alternateTransport,
  buildRealtimeUrl,
  canAttemptWsConnect,
  computeWsReconnectDelayMs,
  nextTransportOnFailure,
  shouldProbeAuthOnFailure,
} from "../src/lib/ws-reconnect.ts";

describe("ws-reconnect backoff and environment gating", () => {
  it("backs off exponentially from 1s up to 60s cap with bounded jitter", () => {
    assert.equal(computeWsReconnectDelayMs(0, 0), 1_000);
    assert.equal(computeWsReconnectDelayMs(1, 0), 2_000);
    assert.equal(computeWsReconnectDelayMs(2, 0), 4_000);
    assert.equal(computeWsReconnectDelayMs(3, 0), 8_000);
    assert.equal(computeWsReconnectDelayMs(4, 0), 16_000);
    assert.equal(computeWsReconnectDelayMs(5, 0), 32_000);
    assert.equal(computeWsReconnectDelayMs(6, 0), WS_MAX_RECONNECT_DELAY_MS);
    assert.equal(computeWsReconnectDelayMs(20, 0), WS_MAX_RECONNECT_DELAY_MS);
    assert.equal(computeWsReconnectDelayMs(0, 0.5), 1_250);
    assert.equal(computeWsReconnectDelayMs(6, 0.9999), 60_499);
  });

  it("blocks reconnect attempts when offline, hidden, or missing window", () => {
    assert.equal(
      canAttemptWsConnect({ hasWindow: true, online: true, visibilityState: "visible" }),
      true,
    );
    assert.equal(
      canAttemptWsConnect({ hasWindow: true, online: false, visibilityState: "visible" }),
      false,
    );
    assert.equal(
      canAttemptWsConnect({ hasWindow: true, online: true, visibilityState: "hidden" }),
      false,
    );
    assert.equal(
      canAttemptWsConnect({ hasWindow: false, online: true, visibilityState: "visible" }),
      false,
    );
  });

  it("fails over between sse and ws without permanent offline lock", () => {
    assert.equal(alternateTransport("sse"), "ws");
    assert.equal(alternateTransport("ws"), "sse");

    assert.equal(shouldProbeAuthOnFailure(0), false);
    assert.equal(shouldProbeAuthOnFailure(2), false);
    assert.equal(shouldProbeAuthOnFailure(3), true);
    assert.equal(shouldProbeAuthOnFailure(6), true);

    const staySse = nextTransportOnFailure("sse", WS_MAX_CONSECUTIVE_HANDSHAKE_FAILURES - 1);
    assert.deepEqual(staySse, {
      transport: "sse",
      consecutiveFailures: WS_MAX_CONSECUTIVE_HANDSHAKE_FAILURES - 1,
      switched: false,
    });

    const failoverToWs = nextTransportOnFailure("sse", WS_MAX_CONSECUTIVE_HANDSHAKE_FAILURES);
    assert.deepEqual(failoverToWs, {
      transport: "ws",
      consecutiveFailures: 0,
      switched: true,
    });

    const failoverBackToSse = nextTransportOnFailure("ws", WS_MAX_CONSECUTIVE_HANDSHAKE_FAILURES);
    assert.deepEqual(failoverBackToSse, {
      transport: "sse",
      consecutiveFailures: 0,
      switched: true,
    });

    const immediate = nextTransportOnFailure("sse", 1, { immediateFailover: true });
    assert.deepEqual(immediate, {
      transport: "ws",
      consecutiveFailures: 0,
      switched: true,
    });
  });

  it("builds SSE and WS replay URLs with after_seq, epoch, and hello=1", () => {
    assert.equal(buildRealtimeUrl("sse"), "/api/v1/events/stream");
    assert.equal(
      buildRealtimeUrl("sse", { afterSeq: 42, epoch: "ep-1" }),
      "/api/v1/events/stream?after_seq=42&epoch=ep-1",
    );
    assert.equal(
      buildRealtimeUrl("ws", { protocol: "https:", host: "vazy.example.com" }),
      "wss://vazy.example.com/api/v1/events?hello=1",
    );
    assert.equal(
      buildRealtimeUrl("ws", {
        protocol: "http:",
        host: "127.0.0.1:8080",
        afterSeq: 99,
        epoch: "ep-2",
      }),
      "ws://127.0.0.1:8080/api/v1/events?after_seq=99&epoch=ep-2&hello=1",
    );
  });
});
