import assert from "node:assert/strict";
import { describe, it } from "node:test";
import {
  WS_MAX_RECONNECT_DELAY_MS,
  canAttemptWsConnect,
  computeWsReconnectDelayMs,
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
});
