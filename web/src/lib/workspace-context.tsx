import * as React from "react";
import { toast } from "@/components/ui/toast";
import { useWsEvents } from "@/hooks/use-ws-events";
import { interpolate, useI18n } from "@/i18n/context";
import { formatNumber } from "@/i18n/formatters";
import {
  api,
  type AccountStatus,
  type AdminUser,
  type AuthStatusResponse,
  type WSEventEnvelope,
  type ZaloAccountDTO,
} from "@/lib/api";
import { clearRecentStickers } from "@/lib/recent-stickers";
import { clearAllCache, invalidateCache, setCached } from "@/lib/swr-cache";

const AUTH_BROADCAST_CHANNEL = "vazy-auth";

export type AppRoute =
  | "inbox"
  | "contacts"
  | "approvals"
  | "tasks"
  | "scopes"
  | "connections"
  | "assistant"
  | "status"
  | "settings";

const ROUTE_PATHS: Record<AppRoute, string> = {
  inbox: "/inbox",
  contacts: "/contacts",
  approvals: "/approvals",
  tasks: "/tasks",
  scopes: "/scopes",
  connections: "/connections",
  assistant: "/assistant",
  status: "/status",
  settings: "/settings",
};

export function parseRouteFromPath(pathname: string): AppRoute {
  const clean = pathname.replace(/\/+$/, "") || "/";
  for (const [route, path] of Object.entries(ROUTE_PATHS) as [AppRoute, string][]) {
    if (clean === path) return route;
  }
  return "inbox";
}

export interface SyncProgressState {
  account_id: string;
  mode: "sync" | "history" | string;
  phase: string;
  synced_count: number;
  total_count: number;
  threads_synced: number;
  messages_synced: number;
  hydrated: number;
  done: boolean;
  error?: string;
  updated_at: number;
}

export interface InboxThreadTarget {
  accountId: string;
  threadId: string;
  msgId?: string;
  sentAt?: number;
  searchQuery?: string;
}

export interface PageShellState {
  route: AppRoute | null;
  subBreadcrumb: string | null;
  viewportLocked: boolean;
}

const DEFAULT_PAGE_SHELL: PageShellState = {
  route: null,
  subBreadcrumb: null,
  viewportLocked: false,
};

interface WorkspaceContextValue {
  authStatus: AuthStatusResponse | null;
  authLoading: boolean;
  authError: string | null;
  allowMicRecording: boolean;
  admin: AdminUser | null;
  accounts: ZaloAccountDTO[];
  accountsLoading: boolean;
  accountsError: string | null;
  activeAccountId: string | null;
  setActiveAccountId: (id: string | null) => void;
  pendingCount: number;
  wsConnected: boolean;
  subscribeEvents: (listener: (event: WSEventEnvelope) => void) => () => void;
  route: AppRoute;
  navigate: (next: AppRoute, options?: { replace?: boolean }) => void;
  pendingInboxTarget: InboxThreadTarget | null;
  openInboxThread: (
    accountId: string,
    threadId: string,
    options?: { msgId?: string; sentAt?: number; searchQuery?: string },
  ) => void;
  consumePendingInboxTarget: () => void;
  relinkAccountId: string | null;
  requestRelinkQR: (accountId: string) => void;
  clearRelinkQR: () => void;
  refreshAuth: () => Promise<AuthStatusResponse | null>;
  refreshAccounts: () => Promise<void>;
  refreshPendingCount: () => Promise<void>;
  startAccountSync: (accountIds: string[], mode: "sync" | "history") => Promise<void>;
  signOut: () => Promise<void>;
}

const WorkspaceContext = React.createContext<WorkspaceContextValue | null>(null);
const SyncProgressContext = React.createContext<Record<string, SyncProgressState>>({});
const PageShellStateContext = React.createContext<PageShellState>(DEFAULT_PAGE_SHELL);
const PageShellSetterContext = React.createContext<
  React.Dispatch<React.SetStateAction<PageShellState>> | null
>(null);

export function WorkspaceProvider({
  initialAuthStatus = null,
  children,
}: {
  initialAuthStatus?: AuthStatusResponse | null | undefined;
  children: React.ReactNode;
}) {
  const { locale, t } = useI18n();
  const [authStatus, setAuthStatus] = React.useState<AuthStatusResponse | null>(
    initialAuthStatus,
  );
  const [authLoading, setAuthLoading] = React.useState(initialAuthStatus === null);
  const [authError, setAuthError] = React.useState<string | null>(null);
  const [accounts, setAccounts] = React.useState<ZaloAccountDTO[]>([]);
  const [accountsLoading, setAccountsLoading] = React.useState(false);
  const [accountsError, setAccountsError] = React.useState<string | null>(null);
  const [activeAccountId, setActiveAccountId] = React.useState<string | null>(null);
  const [pendingInboxTarget, setPendingInboxTarget] = React.useState<InboxThreadTarget | null>(null);
  const [relinkAccountId, setRelinkAccountId] = React.useState<string | null>(null);
  const [pendingCount, setPendingCount] = React.useState(0);
  const [syncProgressByAccount, setSyncProgressByAccount] = React.useState<
    Record<string, SyncProgressState>
  >({});
  const [pageShell, setPageShell] = React.useState<PageShellState>(DEFAULT_PAGE_SHELL);
  const eventListenersRef = React.useRef<Set<(event: WSEventEnvelope) => void>>(new Set());
  const trackedSyncModeRef = React.useRef<Map<string, "sync" | "history">>(new Map());
  const accountsRefreshTimerRef = React.useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const pendingRefreshTimerRef = React.useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const [route, setRoute] = React.useState<AppRoute>(() =>
    typeof window !== "undefined" ? parseRouteFromPath(window.location.pathname) : "inbox",
  );

  const subscribeEvents = React.useCallback((listener: (event: WSEventEnvelope) => void) => {
    eventListenersRef.current.add(listener);
    return () => {
      eventListenersRef.current.delete(listener);
    };
  }, []);

  const navigate = React.useCallback((next: AppRoute, options?: { replace?: boolean }) => {
    React.startTransition(() => {
      setRoute(next);
    });
    if (typeof window !== "undefined") {
      const targetPath = ROUTE_PATHS[next];
      if (window.location.pathname !== targetPath) {
        if (options?.replace) {
          window.history.replaceState(null, "", targetPath);
        } else {
          window.history.pushState(null, "", targetPath);
        }
      }
    }
  }, []);

  const openInboxThread = React.useCallback(
    (
      accountId: string,
      threadId: string,
      options?: { msgId?: string; sentAt?: number; searchQuery?: string },
    ) => {
      setActiveAccountId(accountId);
      setPendingInboxTarget({
        accountId,
        threadId,
        ...(options?.msgId !== undefined ? { msgId: options.msgId } : {}),
        ...(options?.sentAt !== undefined ? { sentAt: options.sentAt } : {}),
        ...(options?.searchQuery !== undefined ? { searchQuery: options.searchQuery } : {}),
      });
      navigate("inbox");
    },
    [navigate],
  );

  const consumePendingInboxTarget = React.useCallback(() => {
    setPendingInboxTarget(null);
  }, []);

  const requestRelinkQR = React.useCallback((accountId: string) => {
    setRelinkAccountId(accountId);
  }, []);

  const clearRelinkQR = React.useCallback(() => {
    setRelinkAccountId(null);
  }, []);

  React.useEffect(() => {
    const onPopState = () => {
      React.startTransition(() => {
        setRoute(parseRouteFromPath(window.location.pathname));
      });
    };
    window.addEventListener("popstate", onPopState);
    return () => window.removeEventListener("popstate", onPopState);
  }, []);

  const pendingReqIdRef = React.useRef(0);
  const accountsRef = React.useRef<ZaloAccountDTO[]>(accounts);
  const activeAccountIdRef = React.useRef<string | null>(activeAccountId);
  const pendingIdsRef = React.useRef<Set<string> | null>(null);
  const errorGenericRef = React.useRef(t.common.errorGeneric);
  const hadInitialAuthRef = React.useRef(initialAuthStatus !== null);

  React.useEffect(() => {
    accountsRef.current = accounts;
  }, [accounts]);

  React.useEffect(() => {
    activeAccountIdRef.current = activeAccountId;
  }, [activeAccountId]);

  React.useEffect(() => {
    errorGenericRef.current = t.common.errorGeneric;
  }, [t.common.errorGeneric]);

  const refreshAuth = React.useCallback(async () => {
    setAuthLoading(true);
    setAuthError(null);
    try {
      const status = await api.auth.status();
      setAuthStatus(status);
      return status;
    } catch (err) {
      setAuthStatus(null);
      setAuthError(err instanceof Error ? err.message : errorGenericRef.current);
      return null;
    } finally {
      setAuthLoading(false);
    }
  }, []);

  const accountsReqIdRef = React.useRef(0);
  const refreshAccounts = React.useCallback(async () => {
    const reqId = ++accountsReqIdRef.current;
    if (accountsRef.current.length === 0) {
      setAccountsLoading(true);
    }
    setAccountsError(null);
    try {
      const list = await api.accounts.list();
      if (reqId !== accountsReqIdRef.current) return;
      setAccounts(list);
      setActiveAccountId((prev) => (prev && list.some((a) => a.id === prev) ? prev : null));
    } catch (err) {
      if (reqId !== accountsReqIdRef.current) return;
      setAccountsError(err instanceof Error ? err.message : errorGenericRef.current);
    } finally {
      if (reqId === accountsReqIdRef.current) {
        setAccountsLoading(false);
      }
    }
  }, []);

  const refreshPendingCount = React.useCallback(async () => {
    const reqId = ++pendingReqIdRef.current;
    try {
      const pending = await api.approvals.list(activeAccountId, "pending", { priority: "low" });
      if (reqId !== pendingReqIdRef.current) return;
      setCached(`approvals:${activeAccountId ?? "all"}`, pending, 30_000);
      pendingIdsRef.current = new Set(pending.map((item) => item.id));
      setPendingCount(pending.length);
    } catch {
      // Keep prior count
    }
  }, [activeAccountId]);

  const clearRefreshTimers = React.useCallback(() => {
    if (accountsRefreshTimerRef.current !== undefined) {
      clearTimeout(accountsRefreshTimerRef.current);
      accountsRefreshTimerRef.current = undefined;
    }
    if (pendingRefreshTimerRef.current !== undefined) {
      clearTimeout(pendingRefreshTimerRef.current);
      pendingRefreshTimerRef.current = undefined;
    }
  }, []);

  React.useEffect(() => clearRefreshTimers, [clearRefreshTimers]);

  const scheduleRefreshAccounts = React.useCallback(() => {
    if (accountsRefreshTimerRef.current !== undefined) return;
    accountsRefreshTimerRef.current = setTimeout(() => {
      accountsRefreshTimerRef.current = undefined;
      void refreshAccounts();
    }, 150);
  }, [refreshAccounts]);

  const scheduleRefreshPendingCount = React.useCallback(() => {
    if (pendingRefreshTimerRef.current !== undefined) return;
    pendingRefreshTimerRef.current = setTimeout(() => {
      pendingRefreshTimerRef.current = undefined;
      void refreshPendingCount();
    }, 150);
  }, [refreshPendingCount]);

  React.useEffect(() => {
    if (hadInitialAuthRef.current) {
      hadInitialAuthRef.current = false;
      return;
    }
    void refreshAuth();
  }, [refreshAuth]);

  const authenticated = Boolean(authStatus?.authenticated);

  React.useEffect(() => {
    if (!authenticated) {
      clearRefreshTimers();
      clearAllCache();
      clearRecentStickers();
      pendingIdsRef.current = null;
      accountsReqIdRef.current += 1;
      setAccounts([]);
      setAccountsLoading(false);
      setAccountsError(null);
      setActiveAccountId(null);
      setPendingCount(0);
      setSyncProgressByAccount({});
      setPendingInboxTarget(null);
      return;
    }
    void refreshAccounts();
  }, [authenticated, refreshAccounts, clearRefreshTimers]);

  React.useEffect(() => {
    if (typeof BroadcastChannel === "undefined") return;
    const channel = new BroadcastChannel(AUTH_BROADCAST_CHANNEL);
    channel.onmessage = (ev: MessageEvent) => {
      if (ev.data && typeof ev.data === "object" && (ev.data as { type?: string }).type === "logout") {
        clearRefreshTimers();
        trackedSyncModeRef.current.clear();
        clearAllCache();
        clearRecentStickers();
        setAccounts([]);
        setActiveAccountId(null);
        setPendingCount(0);
        setSyncProgressByAccount({});
        setPendingInboxTarget(null);
        setAuthStatus((prev) => {
          if (!prev) return null;
          return {
            initialized: prev.initialized,
            authenticated: false,
            requires_setup_code: prev.requires_setup_code,
            turnstile_site_key: prev.turnstile_site_key,
            allow_mic_recording: prev.allow_mic_recording,
          };
        });
      }
    };
    return () => {
      channel.close();
    };
  }, [clearRefreshTimers]);

  React.useEffect(() => {
    if (authenticated) {
      void refreshPendingCount();
    }
  }, [authenticated, refreshPendingCount]);

  const verifySessionOnWsFailure = React.useCallback(async (): Promise<boolean> => {
    try {
      const status = await api.auth.status();
      if (!status.authenticated) {
        setAuthStatus(status);
        return false;
      }
      return true;
    } catch {
      // Network/TLS error: preserve current UI state and let WS backoff handle recovery.
      return true;
    }
  }, []);

  const { connected: wsConnected } = useWsEvents(
    authenticated,
    (event) => {
    for (const listener of eventListenersRef.current) {
      listener(event);
    }
    switch (event.type) {
      case "zalo.account_status": {
        const accountId =
          event.account_id ??
          (typeof event.payload.account_id === "string" ? event.payload.account_id : "");
        const nextStatus =
          typeof event.payload.status === "string"
            ? (event.payload.status as AccountStatus)
            : undefined;
        const reasonText =
          typeof event.payload.reason === "string"
            ? event.payload.reason
            : typeof event.payload.last_error === "string"
              ? event.payload.last_error
              : undefined;
        const existingAcct = accountId
          ? accountsRef.current.find((a) => a.id === accountId)
          : undefined;
        if (!existingAcct || !nextStatus) {
          scheduleRefreshAccounts();
          break;
        }
        const needsProfileHydration = nextStatus === "connected" && !existingAcct.zalo_uid;
        setAccounts((prev) =>
          prev.map((acct) => {
            if (acct.id !== accountId) return acct;
            const nextLastError =
              reasonText !== undefined
                ? reasonText
                : nextStatus === "connected"
                  ? ""
                  : acct.last_error;
            return {
              ...acct,
              status: nextStatus,
              last_error: nextLastError,
              last_connected_at:
                nextStatus === "connected" && acct.status !== "connected"
                  ? Math.floor(event.timestamp / 1000)
                  : acct.last_connected_at,
              ...(nextStatus === "connected" ? { has_session: true } : {}),
            };
          }),
        );
        if (needsProfileHydration) {
          scheduleRefreshAccounts();
        }
        break;
      }
      case "approval.created":
      case "approval.resolved": {
        const approvalObj =
          event.payload.approval && typeof event.payload.approval === "object"
            ? (event.payload.approval as { id?: unknown; account_id?: unknown })
            : null;
        const approvalId =
          typeof approvalObj?.id === "string"
            ? approvalObj.id
            : typeof event.payload.id === "string"
              ? event.payload.id
              : "";
        const eventAccountId =
          event.account_id ??
          (typeof approvalObj?.account_id === "string" ? approvalObj.account_id : "");
        if (
          activeAccountIdRef.current &&
          eventAccountId &&
          eventAccountId !== activeAccountIdRef.current
        ) {
          break;
        }
        if (approvalId && pendingIdsRef.current) {
          if (event.type === "approval.created") {
            if (!pendingIdsRef.current.has(approvalId)) {
              pendingIdsRef.current.add(approvalId);
              setPendingCount(pendingIdsRef.current.size);
            }
          } else if (pendingIdsRef.current.delete(approvalId)) {
            setPendingCount(pendingIdsRef.current.size);
          }
        } else {
          scheduleRefreshPendingCount();
        }
        break;
      }
      case "zalo.sync_batch": {
        const accountId =
          event.account_id ??
          (typeof event.payload.account_id === "string" ? event.payload.account_id : "");
        if (!accountId) break;
        const mode =
          typeof event.payload.mode === "string"
            ? event.payload.mode
            : (trackedSyncModeRef.current.get(accountId) ?? "sync");
        const phase = typeof event.payload.phase === "string" ? event.payload.phase : "syncing";
        const deltaMessages =
          typeof event.payload.messages_synced === "number" ? event.payload.messages_synced : 0;
        const totalMessages =
          typeof event.payload.total_messages_synced === "number"
            ? event.payload.total_messages_synced
            : undefined;
        const threadsSynced =
          typeof event.payload.threads_synced === "number"
            ? event.payload.threads_synced
            : undefined;
        const hydrated =
          typeof event.payload.hydrated === "number" ? event.payload.hydrated : undefined;
        React.startTransition(() => {
          setSyncProgressByAccount((prev) => {
            const existing = prev[accountId];
            return {
              ...prev,
              [accountId]: {
                account_id: accountId,
                mode,
                phase,
                synced_count: existing?.synced_count ?? 0,
                total_count: existing?.total_count ?? 0,
                threads_synced: threadsSynced ?? existing?.threads_synced ?? 0,
                messages_synced:
                  totalMessages ?? (existing?.messages_synced ?? 0) + deltaMessages,
                hydrated: hydrated ?? existing?.hydrated ?? 0,
                done: false,
                updated_at: event.timestamp,
              },
            };
          });
        });
        break;
      }
      case "system.resync_required":
        invalidateCache("scopes:");
        invalidateCache("approvals:");
        invalidateCache("tasks:");
        invalidateCache("inbox:threads:");
        scheduleRefreshAccounts();
        void refreshPendingCount();
        break;
      case "zalo.sync_progress": {
        const accountId =
          event.account_id ??
          (typeof event.payload.account_id === "string" ? event.payload.account_id : "");
        if (!accountId) break;
        const mode =
          typeof event.payload.mode === "string"
            ? event.payload.mode
            : (trackedSyncModeRef.current.get(accountId) ?? "sync");
        const phase = typeof event.payload.phase === "string" ? event.payload.phase : "syncing";
        const syncedCount =
          typeof event.payload.synced_count === "number" ? event.payload.synced_count : 0;
        const totalCount =
          typeof event.payload.total_count === "number" ? event.payload.total_count : 0;
        const threadsSynced =
          typeof event.payload.threads_synced === "number" ? event.payload.threads_synced : 0;
        const messagesSynced =
          typeof event.payload.messages_synced === "number" ? event.payload.messages_synced : 0;
        const hydrated =
          typeof event.payload.hydrated === "number" ? event.payload.hydrated : 0;
        const errorText =
          typeof event.payload.error === "string" && event.payload.error
            ? event.payload.error
            : undefined;
        const done = Boolean(event.payload.done);
        setSyncProgressByAccount((prev) => ({
          ...prev,
          [accountId]: {
            account_id: accountId,
            mode,
            phase,
            synced_count: syncedCount,
            total_count: totalCount,
            threads_synced: threadsSynced,
            messages_synced: messagesSynced,
            hydrated,
            done,
            ...(errorText ? { error: errorText } : {}),
            updated_at: event.timestamp,
          },
        }));
        if (done) {
          invalidateCache("scopes:");
          invalidateCache("inbox:threads:");
          invalidateCache(`contacts:${accountId}:`);
          invalidateCache(`groups:${accountId}:`);
          const trackedMode = trackedSyncModeRef.current.get(accountId);
          if (trackedMode) {
            trackedSyncModeRef.current.delete(accountId);
            if (errorText) {
              toast.add({ title: errorText, type: "error" });
            } else if (trackedMode === "history") {
              toast.add({
                title: interpolate(t.inbox.syncOldMessagesSuccess, {
                  messages: formatNumber(messagesSynced, locale),
                  threads: formatNumber(threadsSynced, locale),
                }),
                type: "success",
              });
            } else {
              toast.add({
                title: interpolate(t.scopes.syncedToast, {
                  count: formatNumber(threadsSynced, locale),
                }),
                type: "success",
              });
            }
          }
        }
        break;
      }
      case "zalo.scopes_updated":
        invalidateCache("scopes:");
        break;
      case "zalo.conversation_updated":
        invalidateCache("inbox:threads:");
        break;
      case "zalo.friend_event":
        invalidateCache("contacts:");
        break;
      case "zalo.group_event":
        invalidateCache("groups:");
        break;
      case "task.followup": {
        invalidateCache("tasks:");
        const rawTask =
          event.payload.task && typeof event.payload.task === "object"
            ? (event.payload.task as { title?: unknown })
            : null;
        const taskTitle =
          typeof rawTask?.title === "string" && rawTask.title.trim()
            ? rawTask.title.trim()
            : t.tasks.title;
        toast.add({
          title: interpolate(t.tasks.followupToastTitle, { title: taskTitle }),
          type: "info",
          actionProps: {
            children: t.tasks.followupToastViewAction,
            onClick: () => navigate("tasks"),
          },
        });
        break;
      }
      case "task.deleted":
        invalidateCache("tasks:");
        break;
      case "zalo.message":
      case "zalo.message_updated":
      case "zalo.board_updated":
      case "zalo.typing":
      case "zalo.qr_update":
      case "task.upserted":
      case "bot.status":
        break;
    }
  },
  { onHandshakeFailure: verifySessionOnWsFailure });

  const startAccountSync = React.useCallback(
    async (accountIds: string[], mode: "sync" | "history") => {
      const uniqueIds = [...new Set(accountIds.filter(Boolean))];
      if (uniqueIds.length === 0) return;

      let anyStartedAsync = false;
      let anyAlreadyRunning = false;
      let syncCompletedThreads = 0;
      let syncCompletedMessages = 0;
      let anySyncImmediate = false;

      const results = await Promise.allSettled(
        uniqueIds.map(async (aid) => {
          trackedSyncModeRef.current.set(aid, mode);
          try {
            const res =
              mode === "history"
                ? await (await import("@/lib/api-zalo")).zaloApi.inbox.syncOldMessages(aid, {
                    async: true,
                  })
                : await api.accounts.sync(aid, { async: true });
            if (res.async || res.in_progress) {
              if (res.started === false) {
                anyAlreadyRunning = true;
              } else {
                anyStartedAsync = true;
                setSyncProgressByAccount((prev) => ({
                  ...prev,
                  [aid]: {
                    account_id: aid,
                    mode,
                    phase: mode === "history" ? "messages" : "directory",
                    synced_count: 0,
                    total_count: 0,
                    threads_synced: 0,
                    messages_synced: 0,
                    hydrated: 0,
                    done: false,
                    updated_at: Date.now(),
                  },
                }));
              }
            } else {
              // Synchronous response when sync completes inline without queuing a background job.
              trackedSyncModeRef.current.delete(aid);
              anySyncImmediate = true;
              syncCompletedThreads += res.threads_synced ?? 0;
              if ("messages_synced" in res && typeof res.messages_synced === "number") {
                syncCompletedMessages += res.messages_synced;
              }
              setSyncProgressByAccount((prev) => ({
                ...prev,
                [aid]: {
                  account_id: aid,
                  mode,
                  phase: "done",
                  synced_count: 0,
                  total_count: 0,
                  threads_synced: res.threads_synced ?? 0,
                  messages_synced:
                    "messages_synced" in res && typeof res.messages_synced === "number"
                      ? res.messages_synced
                      : 0,
                  hydrated: 0,
                  done: true,
                  updated_at: Date.now(),
                },
              }));
            }
          } catch (err) {
            trackedSyncModeRef.current.delete(aid);
            setSyncProgressByAccount((prev) => ({
              ...prev,
              [aid]: {
                account_id: aid,
                mode,
                phase: "error",
                synced_count: 0,
                total_count: 0,
                threads_synced: 0,
                messages_synced: 0,
                hydrated: 0,
                done: true,
                error: err instanceof Error ? err.message : t.common.errorGeneric,
                updated_at: Date.now(),
              },
            }));
            throw err;
          }
        }),
      );

      if (anySyncImmediate) {
        invalidateCache("scopes:");
        invalidateCache("inbox:threads:");
        invalidateCache("contacts:");
        invalidateCache("groups:");
      }

      const firstError = results.find((r) => r.status === "rejected");
      if (firstError && firstError.status === "rejected") {
        toast.add({
          title:
            firstError.reason instanceof Error
              ? firstError.reason.message
              : t.common.errorGeneric,
          type: "error",
        });
        return;
      }

      if (anySyncImmediate) {
        toast.add({
          title:
            mode === "history"
              ? interpolate(t.inbox.syncOldMessagesSuccess, {
                  messages: formatNumber(syncCompletedMessages, locale),
                  threads: formatNumber(syncCompletedThreads, locale),
                })
              : interpolate(t.scopes.syncedToast, {
                  count: formatNumber(syncCompletedThreads, locale),
                }),
          type: "success",
        });
        return;
      }

      if (anyStartedAsync) {
        toast.add({ title: t.scopes.syncStartedToast, type: "info" });
      } else if (anyAlreadyRunning) {
        toast.add({ title: t.scopes.syncAlreadyRunningToast, type: "info" });
      }
    },
    [
      locale,
      t.common.errorGeneric,
      t.inbox.syncOldMessagesSuccess,
      t.scopes.syncAlreadyRunningToast,
      t.scopes.syncStartedToast,
      t.scopes.syncedToast,
    ],
  );

  const signOut = React.useCallback(async () => {
    clearRefreshTimers();
    trackedSyncModeRef.current.clear();
    let logoutSucceeded = false;
    try {
      await api.auth.logout();
      logoutSucceeded = true;
    } catch (err: unknown) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    }

    if (logoutSucceeded) {
      clearAllCache();
      clearRecentStickers();
      if (typeof BroadcastChannel !== "undefined") {
        try {
          const ch = new BroadcastChannel(AUTH_BROADCAST_CHANNEL);
          ch.postMessage({ type: "logout" });
          ch.close();
        } catch {
          // Ignore cross-tab broadcast errors
        }
      }
      setAccounts([]);
      setActiveAccountId(null);
      setPendingCount(0);
      setSyncProgressByAccount({});
      setPendingInboxTarget(null);
      navigate("inbox", { replace: true });
    }
    await refreshAuth();
  }, [clearRefreshTimers, navigate, refreshAuth, t.common.errorGeneric]);

  const allowMicRecording = Boolean(authStatus?.allow_mic_recording);

  const value = React.useMemo<WorkspaceContextValue>(
    () => ({
      authStatus,
      authLoading,
      authError,
      allowMicRecording,
      admin: authStatus?.admin ?? null,
      accounts,
      accountsLoading,
      accountsError,
      activeAccountId,
      setActiveAccountId,
      pendingCount,
      wsConnected,
      subscribeEvents,
      route,
      navigate,
      pendingInboxTarget,
      openInboxThread,
      consumePendingInboxTarget,
      relinkAccountId,
      requestRelinkQR,
      clearRelinkQR,
      refreshAuth,
      refreshAccounts,
      refreshPendingCount,
      startAccountSync,
      signOut,
    }),
    [
      authStatus,
      authLoading,
      authError,
      allowMicRecording,
      accounts,
      accountsLoading,
      accountsError,
      activeAccountId,
      pendingCount,
      wsConnected,
      subscribeEvents,
      route,
      navigate,
      pendingInboxTarget,
      openInboxThread,
      consumePendingInboxTarget,
      relinkAccountId,
      requestRelinkQR,
      clearRelinkQR,
      refreshAuth,
      refreshAccounts,
      refreshPendingCount,
      startAccountSync,
      signOut,
    ],
  );

  return (
    <WorkspaceContext value={value}>
      <SyncProgressContext value={syncProgressByAccount}>
        <PageShellSetterContext value={setPageShell}>
          <PageShellStateContext value={pageShell}>
            {children}
          </PageShellStateContext>
        </PageShellSetterContext>
      </SyncProgressContext>
    </WorkspaceContext>
  );
}

export function useWorkspace(): WorkspaceContextValue {
  const ctx = React.useContext(WorkspaceContext);
  if (!ctx) {
    throw new Error("useWorkspace must be used inside WorkspaceProvider");
  }
  return ctx;
}

export function useSyncProgress(): Record<string, SyncProgressState> {
  return React.useContext(SyncProgressContext);
}

export function usePageShellState(): PageShellState {
  return React.useContext(PageShellStateContext);
}

export function usePageShell(options: {
  route: AppRoute;
  subBreadcrumb?: string | null | undefined;
  viewportLocked?: boolean | undefined;
}): void {
  const setPageShell = React.useContext(PageShellSetterContext);
  const { route, subBreadcrumb = null, viewportLocked = false } = options;

  React.useEffect(() => {
    if (!setPageShell) return;
    setPageShell({ route, subBreadcrumb, viewportLocked });
    return () => {
      setPageShell((prev) =>
        prev.route === route ? DEFAULT_PAGE_SHELL : prev,
      );
    };
  }, [setPageShell, route, subBreadcrumb, viewportLocked]);
}
