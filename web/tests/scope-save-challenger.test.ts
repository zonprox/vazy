import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { registerHooks } from "node:module";
import { resolve } from "node:path";
import { describe, it } from "node:test";
import { pathToFileURL } from "node:url";
import type { InboxThreadDTO, ScopeDTO } from "../src/lib/api.ts";

const WEB_ROOT = resolve(import.meta.dirname, "..");

registerHooks({
  resolve(specifier, ctx, next) {
    if (specifier.startsWith("@/")) {
      const target = `${resolve(WEB_ROOT, "src", specifier.slice(2))}.ts`;
      return { shortCircuit: true, url: pathToFileURL(target).href };
    }
    return next(specifier, ctx);
  },
});

const { buildScopeDefaults } = await import("../src/features/inbox/types.ts");

function makePersonalThread(overrides: Partial<InboxThreadDTO> = {}): InboxThreadDTO {
  return {
    account_id: "acc-1",
    account_label: "Personal",
    thread_id: "user+1/sub@zalo",
    thread_type: "user",
    display_name: "Lan Client",
    avatar_url: "",
    mode: "ignore",
    takeover_until: 0,
    last_message: "Chào em",
    last_sent_at: 1_700_000_000,
    pending_approvals: 0,
    labels: ["crm-label-1", "crm-label-2"],
    ...overrides,
  };
}

describe("R3 Personal-Chat Scope Challenger Probes", () => {
  it("buildScopeDefaults keeps labels empty (no Zalo CRM label contamination) and defaults task_creation_mode=auto + task_confirm_by=assignee", () => {
    const thread = makePersonalThread({ labels: ["101", "102"] });
    const defaults = buildScopeDefaults(thread);
    assert.deepEqual(defaults.labels, []);
    assert.equal(defaults.task_creation_mode, "auto");
    assert.equal(defaults.task_confirm_by, "assignee");
    assert.equal(defaults.thread_type, "user");
    assert.equal(defaults.account_id, thread.account_id);
    assert.equal(defaults.thread_id, thread.thread_id);
  });

  it("api.scopes encodes account_id and thread_id with special characters via encodeURIComponent", async () => {
    const requestedUrls: Array<{ url: string; method: string; body: string | undefined }> = [];
    const origFetch = globalThis.fetch;
    globalThis.fetch = (async (input: string | URL | Request, init?: RequestInit) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.href : input.url;
      requestedUrls.push({
        url,
        method: init?.method ?? "GET",
        body: typeof init?.body === "string" ? init.body : undefined,
      });
      return new Response(
        JSON.stringify({
          scope: buildScopeDefaults(makePersonalThread()),
          found: true,
        }),
        { status: 200, headers: { "Content-Type": "application/json" } },
      );
    }) as typeof fetch;

    try {
      const { api } = await import("../src/lib/api.ts");
      const specialAccount = "acc+1/a b";
      const specialThread = "user+1/sub?x=1#frag";
      await api.scopes.getOne(specialAccount, specialThread);
      await api.scopes.update(specialAccount, specialThread, {
        thread_type: "user",
        mode: "copilot",
        task_creation_mode: "confirm",
        task_confirm_by: "requester",
      });

      const expectedPrefix = `/api/v1/scopes/${encodeURIComponent(specialAccount)}/${encodeURIComponent(specialThread)}`;
      assert.equal(requestedUrls[0]?.url, expectedPrefix);
      assert.equal(requestedUrls[0]?.method, "GET");
      assert.equal(requestedUrls[1]?.url, expectedPrefix);
      assert.equal(requestedUrls[1]?.method, "PUT");
    } finally {
      globalThis.fetch = origFetch;
    }
  });

  it("InfoDrawer scopeDraft sync effect must be StrictMode-pure (no ref mutation inside setScopeDraft updater)", () => {
    const infoDrawerSrc = readFileSync(
      resolve(WEB_ROOT, "src/features/inbox/info-drawer.tsx"),
      "utf8",
    );
    const mainSrc = readFileSync(resolve(WEB_ROOT, "src/main.tsx"), "utf8");
    assert.match(mainSrc, /<StrictMode>/, "App is mounted inside React <StrictMode>");

    // Extract setScopeDraft((currentDraft) => { ... }) block to verify whether prevBaselineRef is mutated inside the updater.
    const updaterMatch = infoDrawerSrc.match(
      /setScopeDraft\(\(currentDraft\)\s*=>\s*\{([\s\S]*?)\}\);/,
    );
    assert.ok(updaterMatch, "Expected setScopeDraft functional updater in info-drawer.tsx");
    const updaterBody = updaterMatch[1] ?? "";

    // Demonstrate empirically what happens in React <StrictMode> when prevBaselineRef is mutated inside the updater:
    const defaults: ScopeDTO = buildScopeDefaults(makePersonalThread());
    const loadedFromServer: ScopeDTO = {
      ...defaults,
      mode: "copilot",
      allow_auto_task: true,
      task_creation_mode: "confirm",
      custom_prompt: "Always reply concisely",
    };

    if (updaterBody.includes("prevBaselineRef.current = baselineScope")) {
      // Simulate React 19 <StrictMode> double-invocation of the state updater when scope transitions null -> ScopeDTO:
      let prevBaseline = defaults;
      const updater = (currentDraft: ScopeDTO): ScopeDTO => {
        const hadUserEdits = JSON.stringify(currentDraft) !== JSON.stringify(prevBaseline);
        prevBaseline = loadedFromServer;
        return hadUserEdits ? currentDraft : loadedFromServer;
      };
      const firstCallResult = updater(defaults);
      const secondCallResult = updater(defaults); // React StrictMode re-invokes with same currentDraft!
      assert.equal(firstCallResult.custom_prompt, "Always reply concisely");
      assert.equal(
        secondCallResult.custom_prompt,
        "Always reply concisely",
        `StrictMode double-invocation kept stale defaults (${JSON.stringify(secondCallResult.custom_prompt)}) because prevBaselineRef.current was mutated inside setScopeDraft updater`,
      );
    }
  });

  it("InfoDrawer.handleSaveScopeDraft and InboxView.handleScopeSynced must guard against thread switching while PUT is in-flight", () => {
    const infoDrawerSrc = readFileSync(
      resolve(WEB_ROOT, "src/features/inbox/info-drawer.tsx"),
      "utf8",
    );
    const inboxViewSrc = readFileSync(
      resolve(WEB_ROOT, "src/features/inbox/inbox-view.tsx"),
      "utf8",
    );

    const saveMatch = infoDrawerSrc.match(
      /const handleSaveScopeDraft = async[\s\S]*?finally\s*\{[\s\S]*?setSavingScope\(false\);[\s\S]*?\}\s*\};/,
    );
    assert.ok(saveMatch, "Expected handleSaveScopeDraft in info-drawer.tsx");
    const saveFnBody = saveMatch[0];
    const hasSaveThreadGuard =
      saveFnBody.includes("loadedThreadKeyRef.current") ||
      saveFnBody.includes("expectedThreadKey") ||
      saveFnBody.includes("savingThreadKey");
    assert.ok(
      hasSaveThreadGuard,
      "handleSaveScopeDraft does not check whether the active thread changed while api.scopes.update was in-flight, allowing thread A's resolved scope to overwrite thread B's scopeDraft",
    );

    const syncedMatch = inboxViewSrc.match(
      /const handleScopeSynced = React\.useCallback\(\(nextScope: ScopeDTO\)\s*=>\s*\{([\s\S]*?)\},\s*\[\]\);/,
    );
    assert.ok(syncedMatch, "Expected handleScopeSynced in inbox-view.tsx");
    const syncedBody = syncedMatch[1] ?? "";
    const hasActiveThreadCheck =
      syncedBody.includes("activeThreadKeyRef.current") ||
      (syncedBody.includes("selectedAccountId") && syncedBody.includes("selectedThreadId"));
    assert.ok(
      hasActiveThreadCheck,
      "handleScopeSynced unconditionally calls setActiveScope(nextScope) without verifying activeThreadKeyRef.current matches nextScope",
    );
  });

  it("tasks-view.tsx and workspace-context.tsx handle task.followup state sync without outbound contact messaging", () => {
    const tasksViewSrc = readFileSync(
      resolve(WEB_ROOT, "src/features/tasks/tasks-view.tsx"),
      "utf8",
    );
    const workspaceSrc = readFileSync(
      resolve(WEB_ROOT, "src/lib/workspace-context.tsx"),
      "utf8",
    );

    assert.match(tasksViewSrc, /event\.type === "task\.followup"/);
    assert.match(tasksViewSrc, /setFollowupTaskIds/);
    assert.match(tasksViewSrc, /invalidateCache\("tasks:"\)/);
    assert.match(workspaceSrc, /case "task\.followup":/);
    assert.match(workspaceSrc, /toast\.add\(/);
  });
});
