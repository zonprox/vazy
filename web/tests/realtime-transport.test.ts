import assert from "node:assert/strict";
import { describe, it } from "node:test";
import type { WSEventEnvelope } from "../src/lib/api.ts";
import {
  createRealtimeCoordinator,
  type BroadcastChannelLike,
  type LockManagerLike,
  type RealtimeLeaderStatus,
  type RealtimeResumeCursor,
} from "../src/lib/realtime-leader.ts";
import { yieldToMain } from "../src/lib/yield-task.ts";

class MockBroadcastHub {
  private readonly channels = new Map<string, Set<MockBroadcastChannel>>();

  createFactory(): (name: string) => BroadcastChannelLike {
    return (name: string) => new MockBroadcastChannel(this, name);
  }

  register(name: string, ch: MockBroadcastChannel): void {
    let set = this.channels.get(name);
    if (!set) {
      set = new Set();
      this.channels.set(name, set);
    }
    set.add(ch);
  }

  unregister(name: string, ch: MockBroadcastChannel): void {
    this.channels.get(name)?.delete(ch);
  }

  dispatch(name: string, sender: MockBroadcastChannel, data: unknown): void {
    const set = this.channels.get(name);
    if (!set) return;
    for (const target of set) {
      if (target !== sender) {
        target.emit(data);
      }
    }
  }
}

class MockBroadcastChannel implements BroadcastChannelLike {
  private readonly hub: MockBroadcastHub;
  private readonly name: string;
  private readonly listeners = new Set<(event: MessageEvent<unknown>) => void>();
  private closed = false;

  constructor(hub: MockBroadcastHub, name: string) {
    this.hub = hub;
    this.name = name;
    this.hub.register(name, this);
  }

  postMessage(message: unknown): void {
    if (this.closed) return;
    this.hub.dispatch(this.name, this, message);
  }

  close(): void {
    if (this.closed) return;
    this.closed = true;
    this.hub.unregister(this.name, this);
  }

  addEventListener(_type: "message", listener: (event: MessageEvent<unknown>) => void): void {
    this.listeners.add(listener);
  }

  removeEventListener(_type: "message", listener: (event: MessageEvent<unknown>) => void): void {
    this.listeners.delete(listener);
  }

  emit(data: unknown): void {
    if (this.closed) return;
    const ev = { data } as MessageEvent<unknown>;
    for (const listener of this.listeners) {
      listener(ev);
    }
  }
}

class MockLockManager implements LockManagerLike {
  private readonly queues = new Map<string, Array<() => Promise<void>>>();
  private readonly active = new Set<string>();

  async request(
    name: string,
    _options: { mode?: "exclusive" | "shared"; ifAvailable?: boolean },
    callback: () => Promise<void>,
  ): Promise<void> {
    if (!this.active.has(name)) {
      this.active.add(name);
      try {
        await callback();
      } finally {
        this.active.delete(name);
        this.pump(name);
      }
      return;
    }

    await new Promise<void>((resolve, reject) => {
      let queue = this.queues.get(name);
      if (!queue) {
        queue = [];
        this.queues.set(name, queue);
      }
      queue.push(async () => {
        try {
          await callback();
          resolve();
        } catch (err) {
          reject(err);
        }
      });
    });
  }

  private pump(name: string): void {
    if (this.active.has(name)) return;
    const queue = this.queues.get(name);
    if (!queue || queue.length === 0) return;
    const next = queue.shift();
    if (!next) return;
    this.active.add(name);
    void next().finally(() => {
      this.active.delete(name);
      this.pump(name);
    });
  }
}

async function flushMicrotasks(): Promise<void> {
  await new Promise<void>((resolve) => setTimeout(resolve, 0));
}

describe("realtime-leader multi-tab sharing and fallback", () => {
  it("falls back to local leader mode when BroadcastChannel or navigator.locks is unavailable", async () => {
    let becameLeader = 0;
    const coord = createRealtimeCoordinator({
      locks: null,
      onBecomeLeader: () => {
        becameLeader += 1;
      },
      onLoseLeader: () => {},
      onFollowerStatus: () => {},
      onFollowerEvent: () => {},
    });

    assert.equal(coord.isLeader(), true);
    assert.equal(coord.isSharedMode(), false);
    await flushMicrotasks();
    assert.equal(becameLeader, 1);
    coord.stop();
  });

  it("shares leader stream to followers, syncs hello->status, and yields when hidden+disconnected", async () => {
    const hub = new MockBroadcastHub();
    const locks = new MockLockManager();

    let tabAVisible = true;
    const tabALeaderResumes: RealtimeResumeCursor[] = [];
    let tabALoses = 0;
    const tabA = createRealtimeCoordinator({
      broadcastChannelFactory: hub.createFactory(),
      locks,
      isVisible: () => tabAVisible,
      onBecomeLeader: (resume) => tabALeaderResumes.push(resume),
      onLoseLeader: () => {
        tabALoses += 1;
      },
      onFollowerStatus: () => {},
      onFollowerEvent: () => {},
    });

    await flushMicrotasks();
    assert.equal(tabA.isSharedMode(), true);
    assert.equal(tabA.isLeader(), true);
    assert.equal(tabALeaderResumes.length, 1);

    tabA.publishStatus(true, "sse", 10, "epoch-1");

    const tabBStatuses: RealtimeLeaderStatus[] = [];
    const tabBEvents: WSEventEnvelope[] = [];
    const tabBLeaderResumes: RealtimeResumeCursor[] = [];
    const tabB = createRealtimeCoordinator({
      broadcastChannelFactory: hub.createFactory(),
      locks,
      isVisible: () => true,
      onBecomeLeader: (resume) => tabBLeaderResumes.push(resume),
      onLoseLeader: () => {},
      onFollowerStatus: (status) => tabBStatuses.push(status),
      onFollowerEvent: (ev) => tabBEvents.push(ev),
    });

    await flushMicrotasks();
    assert.equal(tabB.isLeader(), false);
    assert.deepEqual(tabBStatuses.at(-1), {
      connected: true,
      transport: "sse",
      seq: 10,
      epoch: "epoch-1",
    });

    const sampleEvent: WSEventEnvelope = {
      seq: 11,
      type: "zalo.message",
      account_id: "acc-1",
      timestamp: 1_735_000_000_000,
      payload: { thread_id: "thr-1", content_text: "hello" },
    };
    tabA.publishEvent(sampleEvent);
    assert.equal(tabBEvents.length, 1);
    assert.equal(tabBEvents[0]?.seq, 11);

    // Tab A goes hidden while disconnected -> yields leadership to visible Tab B
    tabAVisible = false;
    tabA.publishStatus(false, "sse", 11, "epoch-1");
    await flushMicrotasks();

    assert.equal(tabA.isLeader(), false);
    assert.equal(tabALoses, 1);
    assert.equal(tabB.isLeader(), true);
    assert.deepEqual(tabBLeaderResumes[0], { seq: 11, epoch: "epoch-1" });

    tabA.stop();
    tabB.stop();
  });

  it("yields leadership on request_yield when hidden and disconnected", async () => {
    const hub = new MockBroadcastHub();
    const locks = new MockLockManager();
    let tabAVisible = true;
    const tabBStatuses: RealtimeLeaderStatus[] = [];
    let tabBLed = false;

    const tabA = createRealtimeCoordinator({
      broadcastChannelFactory: hub.createFactory(),
      locks,
      isVisible: () => tabAVisible,
      onBecomeLeader: () => {},
      onLoseLeader: () => {},
      onFollowerStatus: () => {},
      onFollowerEvent: () => {},
    });
    await flushMicrotasks();
    tabA.publishStatus(false, "ws", 5, "ep-a");

    const tabB = createRealtimeCoordinator({
      broadcastChannelFactory: hub.createFactory(),
      locks,
      isVisible: () => true,
      onBecomeLeader: () => {
        tabBLed = true;
      },
      onLoseLeader: () => {},
      onFollowerStatus: (s) => tabBStatuses.push(s),
      onFollowerEvent: () => {},
    });
    await flushMicrotasks();
    assert.equal(tabBStatuses.at(-1)?.connected, false);
    assert.equal(tabBLed, false);

    // Tab A becomes hidden while still disconnected, then Tab B becomes visible
    tabAVisible = false;
    tabB.notifyVisibility(true);
    await flushMicrotasks();

    assert.equal(tabA.isLeader(), false);
    assert.equal(tabB.isLeader(), true);
    assert.equal(tabBLed, true);

    tabA.stop();
    tabB.stop();
  });
});

describe("yieldToMain cooperative scheduling helper", () => {
  it("resolves cleanly using scheduler.yield, scheduler.postTask, or setTimeout fallback", async () => {
    await yieldToMain();

    const g = globalThis as { scheduler?: unknown };
    const prev = g.scheduler;
    try {
      let called = "";
      g.scheduler = {
        yield: async () => {
          called = "yield";
        },
      };
      await yieldToMain();
      assert.equal(called, "yield");

      g.scheduler = {
        postTask: async (cb: () => void) => {
          called = "postTask";
          cb();
        },
      };
      await yieldToMain();
      assert.equal(called, "postTask");
    } finally {
      if (prev === undefined) {
        delete g.scheduler;
      } else {
        g.scheduler = prev;
      }
    }
  });
});
