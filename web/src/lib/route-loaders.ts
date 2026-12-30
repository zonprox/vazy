import type { AppRoute } from "@/lib/workspace-context";

export const ROUTE_LOADERS: Record<AppRoute, () => Promise<{ default: React.ComponentType }>> = {
  inbox: () => import("@/features/inbox/inbox-view"),
  contacts: () => import("@/features/contacts/contacts-view"),
  approvals: () => import("@/features/approvals/approvals-view"),
  tasks: () => import("@/features/tasks/tasks-view"),
  scopes: () => import("@/features/scopes/scopes-view"),
  connections: () => import("@/features/connections/connections-view"),
  assistant: () => import("@/features/assistant/assistant-view"),
  status: () => import("@/features/status/status-view"),
  settings: () => import("@/features/settings/settings-view"),
};

const prefetchedRoutes = new Set<AppRoute>();

export function prefetchRoute(route: AppRoute): void {
  if (prefetchedRoutes.has(route)) return;
  prefetchedRoutes.add(route);
  void ROUTE_LOADERS[route]().catch(() => {
    prefetchedRoutes.delete(route);
  });
}
