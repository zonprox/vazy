import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { registerHooks } from "node:module";
import { resolve } from "node:path";
import { describe, it } from "node:test";
import { pathToFileURL } from "node:url";
import type { WSEventEnvelope } from "../src/lib/api.ts";
import {
  createRealtimeCoordinator,
  type BroadcastChannelLike,
  type LockManagerLike,
} from "../src/lib/realtime-leader.ts";

const WEB_ROOT = resolve(import.meta.dirname, "..");
const REPO_ROOT = resolve(WEB_ROOT, "..");

interface MockReactHarness {
  reset: () => void;
  useState: <T>(init: T | (() => T)) => [T, (next: T | ((prev: T) => T)) => void];
  useRef: <T>(init: T) => { current: T };
  useCallback: <T extends (...args: never[]) => unknown>(fn: T) => T;
  useMemo: <T>(fn: () => T) => T;
  useEffect: (fn: () => void | (() => void)) => void;
  useLayoutEffect: (fn: () => void | (() => void)) => void;
  useEffectEvent: <T extends (...args: never[]) => unknown>(fn: T) => T;
  runEffects: () => () => void;
}

function createMockReactHarness(): MockReactHarness {
  let stateSlots: unknown[] = [];
  let refSlots: Array<{ current: unknown }> = [];
  let stateIdx = 0;
  let refIdx = 0;
  let effects: Array<() => void | (() => void)> = [];

  return {
    reset() {
      stateSlots = [];
      refSlots = [];
      stateIdx = 0;
      refIdx = 0;
      effects = [];
    },
    useState<T>(init: T | (() => T)) {
      const i = stateIdx++;
      if (!(i in stateSlots)) {
        stateSlots[i] = typeof init === "function" ? (init as () => T)() : init;
      }
      const setter = (next: T | ((prev: T) => T)) => {
        stateSlots[i] =
          typeof next === "function" ? (next as (prev: T) => T)(stateSlots[i] as T) : next;
      };
      return [stateSlots[i] as T, setter];
    },
    useRef<T>(init: T) {
      const i = refIdx++;
      if (!(i in refSlots)) {
        refSlots[i] = { current: init };
      }
      return refSlots[i] as { current: T };
    },
    useCallback<T extends (...args: never[]) => unknown>(fn: T) {
      return fn;
    },
    useMemo<T>(fn: () => T) {
      return fn();
    },
    useEffect(fn: () => void | (() => void)) {
      effects.push(fn);
    },
    useLayoutEffect(fn: () => void | (() => void)) {
      effects.push(fn);
    },
    useEffectEvent<T extends (...args: never[]) => unknown>(fn: T) {
      return fn;
    },
    runEffects() {
      const cleanups: Array<() => void> = [];
      for (const eff of effects) {
        const c = eff();
        if (typeof c === "function") cleanups.push(c);
      }
      effects = [];
      return () => {
        for (const c of cleanups) c();
      };
    },
  };
}

const mockReact = createMockReactHarness();
(globalThis as Record<string, unknown>).__vazyChallengerReact = mockReact;

registerHooks({
  resolve(specifier, ctx, next) {
    if (specifier === "react") {
      return {
        shortCircuit: true,
        url:
          "data:text/javascript," +
          encodeURIComponent(
            "const R = globalThis.__vazyChallengerReact; export default R; export function useState(i){return R.useState(i);} export function useRef(i){return R.useRef(i);} export function useCallback(f){return R.useCallback(f);} export function useMemo(f){return R.useMemo(f);} export function useEffect(f){return R.useEffect(f);} export function useLayoutEffect(f){return R.useLayoutEffect(f);} export function useEffectEvent(f){return R.useEffectEvent(f);}",
          ),
      };
    }
    if (specifier.startsWith("@/")) {
      const target = `${resolve(WEB_ROOT, "src", specifier.slice(2))}.ts`;
      return { shortCircuit: true, url: pathToFileURL(target).href };
    }
    return next(specifier, ctx);
  },
});

const { useWsEvents } = await import("../src/hooks/use-ws-events.ts");
const { useVirtualList } = await import("../src/hooks/use-virtual-list.ts");

class MockBroadcastHub {
  private readonly channels = new Map<string, Set<MockBroadcastChannel>>();

  createFactory(): (name: string) => BroadcastChannelLike {
    return (name) => new MockBroadcastChannel(this, name);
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
      if (target !== sender) target.emit(data);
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
    for (const listener of this.listeners) listener(ev);
  }
}

class MockLockManager implements LockManagerLike {
  private readonly active = new Set<string>();
  private readonly queues = new Map<string, Array<() => Promise<void>>>();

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

    await new Promise<void>((resolvePromise, rejectPromise) => {
      let queue = this.queues.get(name);
      if (!queue) {
        queue = [];
        this.queues.set(name, queue);
      }
      queue.push(async () => {
        try {
          await callback();
          resolvePromise();
        } catch (err) {
          rejectPromise(err);
        }
      });
    });
  }

  private pump(name: string): void {
    if (this.active.has(name)) return;
    const queue = this.queues.get(name);
    const next = queue?.shift();
    if (!next) return;
    this.active.add(name);
    void next().finally(() => {
      this.active.delete(name);
      this.pump(name);
    });
  }
}

async function flushMicrotasks(): Promise<void> {
  await new Promise<void>((r) => setTimeout(r, 0));
}

describe("Realtime Transport & Multi-Tab Challenger Probes", () => {
  it("useWsEvents connects immediately on mount when BroadcastChannel or navigator.locks is absent", async () => {
    const g = globalThis as Record<string, unknown>;
    const prevWindow = g.window;
    const prevDocument = g.document;
    const prevNavigator = Object.getOwnPropertyDescriptor(globalThis, "navigator");
    const prevBC = g.BroadcastChannel;
    const prevES = g.EventSource;
    const prevWS = g.WebSocket;

    let esOpened = 0;
    let wsOpened = 0;

    try {
      g.window = {
        location: { protocol: "https:", host: "vazy.example.com" },
        addEventListener: () => {},
        removeEventListener: () => {},
      };
      g.document = {
        visibilityState: "visible",
        addEventListener: () => {},
        removeEventListener: () => {},
      };
      Object.defineProperty(globalThis, "navigator", {
        value: { onLine: true },
        configurable: true,
      });
      delete g.BroadcastChannel;
      g.EventSource = class {
        static CLOSED = 2;
        readyState = 0;
        constructor() {
          esOpened += 1;
        }
        addEventListener() {}
        close() {
          this.readyState = 2;
        }
      };
      g.WebSocket = class {
        static CONNECTING = 0;
        static OPEN = 1;
        readyState = 0;
        constructor() {
          wsOpened += 1;
        }
        addEventListener() {}
        close() {
          this.readyState = 3;
        }
      };

      mockReact.reset();
      useWsEvents(true, () => {});
      const cleanup = mockReact.runEffects();
      await flushMicrotasks();
      cleanup();

      assert.ok(
        esOpened + wsOpened > 0,
        `Expected useWsEvents to open SSE/WS in local fallback mode without BroadcastChannel/navigator.locks, got esOpened=${esOpened} wsOpened=${wsOpened}`,
      );
    } finally {
      g.window = prevWindow;
      g.document = prevDocument;
      if (prevNavigator) {
        Object.defineProperty(globalThis, "navigator", prevNavigator);
      }
      g.BroadcastChannel = prevBC;
      g.EventSource = prevES;
      g.WebSocket = prevWS;
    }
  });

  it("useWsEvents cycles SSE<->WS across 16+ consecutive failures without locking Offline and stops cleanly when auth probe returns false", async () => {
    const g = globalThis as Record<string, unknown>;
    const prevWindow = g.window;
    const prevDocument = g.document;
    const prevNavigator = Object.getOwnPropertyDescriptor(globalThis, "navigator");
    const prevBC = g.BroadcastChannel;
    const prevES = g.EventSource;
    const prevWS = g.WebSocket;
    const prevFetch = globalThis.fetch;
    const prevSetTimeout = globalThis.setTimeout;
    const prevClearTimeout = globalThis.clearTimeout;

    const trace: string[] = [];
    const timers = new Map<number, { fn: () => void; ms: number }>();
    let nextTimerId = 1;
    let authResult = true;

    try {
      g.window = {
        location: { protocol: "https:", host: "vazy.example.com" },
        addEventListener: () => {},
        removeEventListener: () => {},
      };
      g.document = {
        visibilityState: "visible",
        addEventListener: () => {},
        removeEventListener: () => {},
      };
      g.BroadcastChannel = class {
        postMessage() {}
        close() {}
        addEventListener() {}
        removeEventListener() {}
      };
      Object.defineProperty(globalThis, "navigator", {
        value: {
          onLine: true,
          locks: { request: () => Promise.reject(new Error("locks disabled")) },
        },
        configurable: true,
      });

      g.setTimeout = ((fn: () => void, ms = 0) => {
        const id = nextTimerId++;
        timers.set(id, { fn, ms });
        return id;
      }) as unknown as typeof setTimeout;
      g.clearTimeout = ((id: number) => {
        timers.delete(id);
      }) as unknown as typeof clearTimeout;

      globalThis.fetch = (async () => new Response("", { status: 503 })) as typeof fetch;

      g.EventSource = class {
        static CLOSED = 2;
        readyState = 0;
        onerror: ((ev: Event) => void) | null = null;
        constructor(url: string) {
          trace.push(`sse:${url}`);
          queueMicrotask(() => {
            if (this.readyState !== 2 && this.onerror) {
              this.onerror(new Event("error"));
            }
          });
        }
        addEventListener() {}
        close() {
          this.readyState = 2;
        }
      };

      g.WebSocket = class {
        static CONNECTING = 0;
        static OPEN = 1;
        readyState = 0;
        private listeners = new Map<string, Array<() => void>>();
        constructor(url: string) {
          trace.push(`ws:${url}`);
          queueMicrotask(() => {
            this.readyState = 3;
            for (const fn of this.listeners.get("close") ?? []) fn();
          });
        }
        addEventListener(type: string, fn: () => void) {
          const list = this.listeners.get(type) ?? [];
          list.push(fn);
          this.listeners.set(type, list);
        }
        close() {
          this.readyState = 3;
        }
      };

      mockReact.reset();
      useWsEvents(true, () => {}, {
        onHandshakeFailure: async () => authResult,
      });
      const cleanup = mockReact.runEffects();

      const stepShortestTimer = async () => {
        for (let i = 0; i < 6; i += 1) await Promise.resolve();
        let bestId: number | null = null;
        let best: { fn: () => void; ms: number } | null = null;
        for (const [id, entry] of timers.entries()) {
          if (!best || entry.ms < best.ms) {
            best = entry;
            bestId = id;
          }
        }
        if (best && bestId !== null) {
          timers.delete(bestId);
          best.fn();
        }
      };

      for (let i = 0; i < 18; i += 1) {
        await stepShortestTimer();
      }

      const transports = trace.map((item) => item.split(":")[0]);
      assert.equal(transports.slice(0, 8).every((x) => x === "sse"), true);
      assert.equal(transports.slice(8, 16).every((x) => x === "ws"), true);
      assert.equal(transports[16], "sse");

      authResult = false;
      for (let i = 0; i < 5; i += 1) {
        await stepShortestTimer();
      }
      const stoppedCount = trace.length;
      for (let i = 0; i < 5; i += 1) {
        await stepShortestTimer();
      }
      assert.equal(trace.length, stoppedCount, "Must stop retrying once auth check returns false");
      assert.equal(timers.size, 0, "No pending reconnect timers after auth pause");
      cleanup();
    } finally {
      g.window = prevWindow;
      g.document = prevDocument;
      if (prevNavigator) {
        Object.defineProperty(globalThis, "navigator", prevNavigator);
      }
      g.BroadcastChannel = prevBC;
      g.EventSource = prevES;
      g.WebSocket = prevWS;
      globalThis.fetch = prevFetch;
      globalThis.setTimeout = prevSetTimeout;
      globalThis.clearTimeout = prevClearTimeout;
    }
  });

  it("hidden follower inheriting lock after connected leader closes resets connected state and yields to visible tab", async () => {
    const hub = new MockBroadcastHub();
    const locks = new MockLockManager();

    const tabA = createRealtimeCoordinator({
      broadcastChannelFactory: hub.createFactory(),
      locks,
      isVisible: () => true,
      onBecomeLeader: () => {},
      onLoseLeader: () => {},
      onFollowerStatus: () => {},
      onFollowerEvent: () => {},
    });
    await flushMicrotasks();
    tabA.publishStatus(true, "sse", 5, "ep-1");

    const tabB = createRealtimeCoordinator({
      broadcastChannelFactory: hub.createFactory(),
      locks,
      isVisible: () => false,
      onBecomeLeader: () => {},
      onLoseLeader: () => {},
      onFollowerStatus: () => {},
      onFollowerEvent: () => {},
    });
    await flushMicrotasks();

    // Leader tab closes while connected; hidden tabB inherits lock.
    tabA.stop();
    await flushMicrotasks();
    assert.equal(tabB.isLeader(), true);

    // Visible tabC opens and requests yield -> hidden tabB has no active connection and must yield.
    const tabC = createRealtimeCoordinator({
      broadcastChannelFactory: hub.createFactory(),
      locks,
      isVisible: () => true,
      onBecomeLeader: () => {},
      onLoseLeader: () => {},
      onFollowerStatus: () => {},
      onFollowerEvent: () => {},
    });
    tabC.notifyVisibility(true);
    await flushMicrotasks();

    assert.equal(tabB.isLeader(), false, "Hidden leader without active stream must yield");
    assert.equal(tabC.isLeader(), true, "Visible tab must acquire leadership");

    tabB.stop();
    tabC.stop();
  });

  it("handles synchronous throws from navigator.locks.request during notifyVisibility without uncaught errors", async () => {
    const hub = new MockBroadcastHub();
    const baseLocks = new MockLockManager();
    let shouldThrowSync = false;

    const tab = createRealtimeCoordinator({
      broadcastChannelFactory: hub.createFactory(),
      locks: {
        request: (name, options, callback) => {
          if (shouldThrowSync) {
            throw new Error("SecurityError: lock request denied");
          }
          return baseLocks.request(name, options, callback);
        },
      },
      isVisible: () => true,
      onBecomeLeader: () => {},
      onLoseLeader: () => {},
      onFollowerStatus: () => {},
      onFollowerEvent: () => {},
    });
    await flushMicrotasks();
    assert.equal(tab.isLeader(), true);

    // Release leadership so lockPending is false, then simulate synchronous SecurityError on re-request.
    tab.yieldLeadership();
    assert.equal(tab.isLeader(), false);

    shouldThrowSync = true;
    assert.doesNotThrow(() => tab.notifyVisibility(true));
    assert.equal(tab.isLeader(), true, "Must fall back to local leader if locks.request throws");

    tab.stop();
  });
});

describe("Virtual List & Inbox State Challenger Probes", () => {
  it("useVirtualList handles empty list, 500+ threads, and pinned + regular boundary bounds", () => {
    type Entry = { kind: "heading" | "thread"; id: string };

    const renderList = (items: Entry[], scrollTop = 0) => {
      mockReact.reset();
      const origUseState = mockReact.useState;
      let slot = 0;
      mockReact.useState = (<T,>(init: T | (() => T)) => {
        const cur = slot++;
        if (cur === 0) {
          return [scrollTop as unknown as T, () => {}] as [T, (v: T | ((p: T) => T)) => void];
        }
        return origUseState(init);
      }) as typeof mockReact.useState;

      try {
        return useVirtualList({
          items,
          getItemKey: (it) => it.id,
          estimateSize: (it) => (it.kind === "heading" ? 28 : 78),
          gapPx: 4,
          overscan: 6,
          fallbackViewportHeight: 640,
        });
      } finally {
        mockReact.useState = origUseState;
      }
    };

    const empty = renderList([]);
    assert.equal(empty.startIndex, 0);
    assert.equal(empty.endIndex, 0);
    assert.equal(empty.totalHeight, 0);
    assert.equal(empty.offsetY, 0);
    assert.deepEqual(empty.visibleItems, []);

    const items: Entry[] = [
      { kind: "heading", id: "heading-pinned" },
      ...Array.from({ length: 5 }, (_, i) => ({ kind: "thread" as const, id: `pin-${i}` })),
      { kind: "heading", id: "heading-recent" },
      ...Array.from({ length: 500 }, (_, i) => ({ kind: "thread" as const, id: `reg-${i}` })),
    ];

    const top = renderList(items, 0);
    assert.equal(top.startIndex, 0);
    assert.equal(top.visibleItems[0]?.key, "heading-pinned");
    assert.ok(top.endIndex < 30, "Only visible window + overscan mounted at top");

    const mid = renderList(items, 20_000);
    assert.ok(mid.startIndex > 200 && mid.endIndex < 300);
    assert.ok(mid.offsetY > 18_000 && mid.offsetY <= 20_000);

    const bottom = renderList(items, top.totalHeight + 5_000);
    assert.equal(bottom.endIndex, items.length);
    assert.equal(bottom.visibleItems.at(-1)?.key, "reg-499");
    assert.equal(bottom.scrollTop, top.totalHeight - 640);
  });

  it("applyReactionPatchToMessage removes self UID '0' cleanly when NONE / -1 reaction update arrives", () => {
    const inboxSrc = readFileSync(
      resolve(WEB_ROOT, "src/features/inbox/inbox-view.tsx"),
      "utf8",
    );
    const fnMatch = inboxSrc.match(
      /function applyReactionPatchToMessage\([\s\S]*?\n\}\n/,
    );
    assert.ok(fnMatch, "Expected applyReactionPatchToMessage in inbox-view.tsx");
    const body = fnMatch[0];
    assert.ok(
      body.includes('"0"') || body.includes("'0'"),
      "applyReactionPatchToMessage must also treat '0' as self UID in matchesActor and remainingUids when isSelfReactor is true",
    );
  });

  it("zalo.conversation_updated inline archive/pin patch updates bucket consistency", () => {
    const inboxSrc = readFileSync(
      resolve(WEB_ROOT, "src/features/inbox/inbox-view.tsx"),
      "utf8",
    );
    const blockMatch = inboxSrc.match(
      /case "zalo\.conversation_updated":[\s\S]*?case "zalo\.sync_batch":/,
    );
    assert.ok(blockMatch, "Expected zalo.conversation_updated case in inbox-view.tsx");
    const block = blockMatch[0];
    assert.ok(
      block.includes("bucket"),
      "Inline zalo.conversation_updated patch must clear/recompute stale thread.bucket when is_archived or is_pinned changes",
    );
  });

  it("CSP _headers parity and EN/VI i18n zero-jargon hold", async () => {
    const pubHeaders = readFileSync(resolve(WEB_ROOT, "public/_headers"), "utf8");
    const distHeaders = readFileSync(resolve(WEB_ROOT, "dist/_headers"), "utf8");
    const goHeaders = readFileSync(
      resolve(REPO_ROOT, "internal/server/webdist/_headers"),
      "utf8",
    );
    assert.equal(pubHeaders, distHeaders);
    assert.equal(distHeaders, goHeaders);
    assert.match(pubHeaders, /connect-src 'self' https:\/\/challenges\.cloudflare\.com/);
    assert.equal(/\bwss:\s/.test(pubHeaders), false, "Static _headers must not allow wildcard wss:");
    const sharedSecurity = readFileSync(
      resolve(REPO_ROOT, "cloudflare/shared-security.ts"),
      "utf8",
    );
    const edgeWorker = readFileSync(resolve(REPO_ROOT, "cloudflare/edge-worker.ts"), "utf8");
    const fullWorker = readFileSync(resolve(REPO_ROOT, "cloudflare/worker.ts"), "utf8");
    assert.match(
      sharedSecurity,
      /connect-src 'self' \$\{wsOrigin\} https:\/\/challenges\.cloudflare\.com/,
    );
    assert.match(edgeWorker, /from "\.\/shared-security\.ts"/);
    assert.match(edgeWorker, /withSpaSecurityHeaders\(/);
    assert.match(fullWorker, /from "\.\/shared-security\.ts"/);
    assert.match(fullWorker, /withSpaSecurityHeaders\(/);

    const { en } = await import("../src/i18n/en.ts");
    const { vi } = await import("../src/i18n/vi.ts");
    const jargonPatterns = [
      /\bsse\b/i,
      /\bwebsocket\b/i,
      /ring.?buffer/i,
      /after_seq/i,
      /last-event-id/i,
      /broadcastchannel/i,
      /navigator\.locks/i,
      /\bsqlite\b/i,
      /\bhmac\b/i,
    ];
    for (const [lang, dict] of [
      ["en", en],
      ["vi", vi],
    ] as const) {
      const json = JSON.stringify(dict);
      for (const pat of jargonPatterns) {
        assert.equal(pat.test(json), false, `Forbidden jargon ${pat} found in ${lang}.ts`);
      }
    }
  });
});

describe("Placeholder check for WSEventEnvelope typing", () => {
  it("accepts typed WSEventEnvelope payloads", () => {
    const ev: WSEventEnvelope = {
      seq: 1,
      type: "zalo.message",
      account_id: "a1",
      timestamp: Date.now(),
      payload: { thread_id: "t1" },
    };
    assert.equal(ev.seq, 1);
  });
});
