import * as React from "react";
import { CSPProvider } from "@base-ui/react/csp-provider";
import { LoadErrorAlert } from "@/components/load-error-alert";
import { SectionLoadingSkeleton } from "@/components/loading-state";
import { Toaster } from "@/components/ui/toast";
import { TooltipProvider } from "@/components/ui/tooltip";
import { I18nProvider, useI18n } from "@/i18n/context";
import type { Messages } from "@/i18n/schema";
import type { AuthStatusResponse, Locale } from "@/lib/api";
import { ROUTE_LOADERS } from "@/lib/route-loaders";
import { WorkspaceProvider, useWorkspace } from "@/lib/workspace-context";

const AuthViews = React.lazy(() =>
  import("@/features/auth/auth-views").then((m) => ({ default: m.AuthViews })),
);
const AppShell = React.lazy(() =>
  import("@/features/layout/app-shell").then((m) => ({ default: m.AppShell })),
);

const InboxView = React.lazy(ROUTE_LOADERS.inbox);
const ContactsView = React.lazy(ROUTE_LOADERS.contacts);
const ApprovalsView = React.lazy(ROUTE_LOADERS.approvals);
const TasksView = React.lazy(ROUTE_LOADERS.tasks);
const ScopesView = React.lazy(ROUTE_LOADERS.scopes);
const ConnectionsView = React.lazy(ROUTE_LOADERS.connections);
const AssistantView = React.lazy(ROUTE_LOADERS.assistant);
const StatusView = React.lazy(ROUTE_LOADERS.status);
const SettingsView = React.lazy(ROUTE_LOADERS.settings);

interface RouteErrorBoundaryProps {
  resetKey: string;
  fallbackMessage: string;
  children: React.ReactNode;
}

interface RouteErrorBoundaryState {
  error: Error | null;
}

class RouteErrorBoundary extends React.Component<
  RouteErrorBoundaryProps,
  RouteErrorBoundaryState
> {
  override state: RouteErrorBoundaryState = { error: null };

  static getDerivedStateFromError(error: Error): RouteErrorBoundaryState {
    return { error };
  }

  override componentDidUpdate(prevProps: RouteErrorBoundaryProps) {
    if (prevProps.resetKey !== this.props.resetKey && this.state.error !== null) {
      this.setState({ error: null });
    }
  }

  private handleRetry = () => {
    const msg = this.state.error?.message ?? "";
    const isChunkError =
      this.state.error?.name === "ChunkLoadError" ||
      /Failed to fetch dynamically imported module|Importing a module script failed|error loading dynamically imported module/i.test(
        msg,
      );
    if (isChunkError && typeof window !== "undefined") {
      window.location.reload();
      return;
    }
    this.setState({ error: null });
  };

  override render() {
    if (this.state.error !== null) {
      return (
        <div className="flex w-full min-w-0 flex-col gap-6 py-4">
          <LoadErrorAlert
            message={this.state.error.message || this.props.fallbackMessage}
            onRetry={this.handleRetry}
          />
        </div>
      );
    }
    return this.props.children;
  }
}

function FullScreenLoading() {
  return (
    <div className="flex min-h-dvh items-center justify-center bg-background text-foreground">
      <SectionLoadingSkeleton variant="inline" className="py-0" />
    </div>
  );
}

function RouteFallbackLoading() {
  return <SectionLoadingSkeleton variant="page" rows={4} />;
}

function RouteContent() {
  const { route } = useWorkspace();
  const { t } = useI18n();

  React.useEffect(() => {
    if (typeof window !== "undefined") {
      window.scrollTo({ top: 0, behavior: "instant" });
    }
  }, [route]);

  const view = (() => {
    switch (route) {
      case "inbox":
        return <InboxView />;
      case "contacts":
        return <ContactsView />;
      case "approvals":
        return <ApprovalsView />;
      case "tasks":
        return <TasksView />;
      case "scopes":
        return <ScopesView />;
      case "connections":
        return <ConnectionsView />;
      case "assistant":
        return <AssistantView />;
      case "status":
        return <StatusView />;
      case "settings":
        return <SettingsView />;
    }
  })();

  return (
    <RouteErrorBoundary resetKey={route} fallbackMessage={t.common.errorGeneric}>
      <React.Suspense fallback={<RouteFallbackLoading />}>
        {view}
      </React.Suspense>
    </RouteErrorBoundary>
  );
}

function RootRouter() {
  const { authStatus, authLoading, authError, refreshAuth } = useWorkspace();
  const { setLocale, t } = useI18n();

  const adminLocale = authStatus?.admin?.preferred_locale;
  React.useEffect(() => {
    if (adminLocale === "en" || adminLocale === "vi") {
      setLocale(adminLocale);
    }
  }, [adminLocale, setLocale]);

  if (authLoading && authStatus === null) {
    return <FullScreenLoading />;
  }

  if (authError && authStatus === null) {
    return (
      <div className="flex min-h-dvh items-center justify-center bg-background p-6 text-foreground">
        <div className="w-full max-w-md">
          <LoadErrorAlert message={authError} onRetry={() => void refreshAuth()} />
        </div>
      </div>
    );
  }

  if (!authStatus || !authStatus.initialized || !authStatus.authenticated) {
    return (
      <RouteErrorBoundary resetKey="auth" fallbackMessage={t.common.errorGeneric}>
        <React.Suspense fallback={<FullScreenLoading />}>
          <AuthViews />
        </React.Suspense>
      </RouteErrorBoundary>
    );
  }

  return (
    <RouteErrorBoundary resetKey="shell" fallbackMessage={t.common.errorGeneric}>
      <React.Suspense fallback={<FullScreenLoading />}>
        <AppShell>
          <RouteContent />
        </AppShell>
      </React.Suspense>
    </RouteErrorBoundary>
  );
}

export function App({
  initialLocale,
  initialMessages,
  initialAuthStatus = null,
}: {
  initialLocale: Locale;
  initialMessages: Messages;
  initialAuthStatus?: AuthStatusResponse | null | undefined;
}) {
  return (
    <CSPProvider disableStyleElements>
      <I18nProvider initialLocale={initialLocale} initialMessages={initialMessages}>
        <TooltipProvider>
          <WorkspaceProvider initialAuthStatus={initialAuthStatus}>
            <RootRouter />
            <Toaster />
          </WorkspaceProvider>
        </TooltipProvider>
      </I18nProvider>
    </CSPProvider>
  );
}

export default App;
