import * as React from "react";
import { useWsEvents } from "@/hooks/use-ws-events";
import {
  api,
  type AdminUser,
  type AuthStatusResponse,
  type WSEventEnvelope,
  type ZaloAccountDTO,
} from "@/lib/api";

export type AppRoute =
  | "inbox"
  | "approvals"
  | "tasks"
  | "scopes"
  | "connections"
  | "assistant"
  | "settings";

const ROUTE_PATHS: Record<AppRoute, string> = {
  inbox: "/inbox",
  approvals: "/approvals",
  tasks: "/tasks",
  scopes: "/scopes",
  connections: "/connections",
  assistant: "/assistant",
  settings: "/settings",
};

export function parseRouteFromPath(pathname: string): AppRoute {
  const clean = pathname.replace(/\/+$/, "") || "/";
  for (const [route, path] of Object.entries(ROUTE_PATHS) as [AppRoute, string][]) {
    if (clean === path) return route;
  }
  return "inbox";
}

interface WorkspaceContextValue {
  authStatus: AuthStatusResponse | null;
  authLoading: boolean;
  authError: string | null;
  admin: AdminUser | null;
  accounts: ZaloAccountDTO[];
  activeAccountId: string | null;
  setActiveAccountId: (id: string | null) => void;
  pendingCount: number;
  wsConnected: boolean;
  subscribeEvents: (listener: (event: WSEventEnvelope) => void) => () => void;
  route: AppRoute;
  navigate: (next: AppRoute, options?: { replace?: boolean }) => void;
  refreshAuth: () => Promise<AuthStatusResponse | null>;
  refreshAccounts: () => Promise<void>;
  refreshPendingCount: () => Promise<void>;
  signOut: () => Promise<void>;
}

const WorkspaceContext = React.createContext<WorkspaceContextValue | null>(null);

export function WorkspaceProvider({ children }: { children: React.ReactNode }) {
  const [authStatus, setAuthStatus] = React.useState<AuthStatusResponse | null>(null);
  const [authLoading, setAuthLoading] = React.useState(true);
  const [authError, setAuthError] = React.useState<string | null>(null);
  const [accounts, setAccounts] = React.useState<ZaloAccountDTO[]>([]);
  const [activeAccountId, setActiveAccountId] = React.useState<string | null>(null);
  const [pendingCount, setPendingCount] = React.useState(0);
  const eventListenersRef = React.useRef<Set<(event: WSEventEnvelope) => void>>(new Set());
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
    setRoute(next);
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

  React.useEffect(() => {
    const onPopState = () => {
      setRoute(parseRouteFromPath(window.location.pathname));
    };
    window.addEventListener("popstate", onPopState);
    return () => window.removeEventListener("popstate", onPopState);
  }, []);

  const refreshAuth = React.useCallback(async () => {
    setAuthLoading(true);
    setAuthError(null);
    try {
      const status = await api.auth.status();
      setAuthStatus(status);
      return status;
    } catch (err) {
      setAuthStatus(null);
      setAuthError(err instanceof Error ? err.message : "Failed to reach Vazy backend");
      return null;
    } finally {
      setAuthLoading(false);
    }
  }, []);

  const refreshAccounts = React.useCallback(async () => {
    try {
      const list = await api.accounts.list();
      setAccounts(list);
      setActiveAccountId((prev) => (prev && list.some((a) => a.id === prev) ? prev : null));
    } catch {
      // Keep prior state on transient failure
    }
  }, []);

  const refreshPendingCount = React.useCallback(async () => {
    try {
      const pending = await api.approvals.list(activeAccountId, "pending");
      setPendingCount(pending.length);
    } catch {
      // Keep prior count
    }
  }, [activeAccountId]);

  React.useEffect(() => {
    void refreshAuth();
  }, [refreshAuth]);

  const authenticated = Boolean(authStatus?.authenticated);

  React.useEffect(() => {
    if (!authenticated) {
      setAccounts([]);
      setPendingCount(0);
      return;
    }
    void refreshAccounts();
  }, [authenticated, refreshAccounts]);

  React.useEffect(() => {
    if (authenticated) {
      void refreshPendingCount();
    }
  }, [authenticated, refreshPendingCount]);

  const { connected: wsConnected } = useWsEvents(authenticated, (event) => {
    for (const listener of eventListenersRef.current) {
      listener(event);
    }
    if (event.type === "zalo.account_status") {
      void refreshAccounts();
    } else if (event.type === "approval.created" || event.type === "approval.resolved") {
      void refreshPendingCount();
    }
  });

  const signOut = React.useCallback(async () => {
    try {
      await api.auth.logout();
    } finally {
      setAccounts([]);
      setPendingCount(0);
      navigate("inbox", { replace: true });
      await refreshAuth();
    }
  }, [navigate, refreshAuth]);

  const value = React.useMemo<WorkspaceContextValue>(
    () => ({
      authStatus,
      authLoading,
      authError,
      admin: authStatus?.admin ?? null,
      accounts,
      activeAccountId,
      setActiveAccountId,
      pendingCount,
      wsConnected,
      subscribeEvents,
      route,
      navigate,
      refreshAuth,
      refreshAccounts,
      refreshPendingCount,
      signOut,
    }),
    [
      authStatus,
      authLoading,
      authError,
      accounts,
      activeAccountId,
      pendingCount,
      wsConnected,
      subscribeEvents,
      route,
      navigate,
      refreshAuth,
      refreshAccounts,
      refreshPendingCount,
      signOut,
    ],
  );

  return <WorkspaceContext.Provider value={value}>{children}</WorkspaceContext.Provider>;
}

export function useWorkspace(): WorkspaceContextValue {
  const ctx = React.useContext(WorkspaceContext);
  if (!ctx) {
    throw new Error("useWorkspace must be used inside WorkspaceProvider");
  }
  return ctx;
}
