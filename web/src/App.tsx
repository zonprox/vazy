import * as React from "react";
import { CSPProvider } from "@base-ui/react/csp-provider";
import { TriangleAlertIcon, RefreshCwIcon } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Spinner } from "@/components/ui/spinner";
import { Toaster } from "@/components/ui/toast";
import { AuthViews } from "@/features/auth/auth-views";
import { AppShell } from "@/features/layout/app-shell";
import { I18nProvider, useI18n } from "@/i18n/context";
import { WorkspaceProvider, useWorkspace } from "@/lib/workspace-context";

const InboxView = React.lazy(() => import("@/features/inbox/inbox-view"));
const ApprovalsView = React.lazy(() => import("@/features/approvals/approvals-view"));
const TasksView = React.lazy(() => import("@/features/tasks/tasks-view"));
const ScopesView = React.lazy(() => import("@/features/scopes/scopes-view"));
const ConnectionsView = React.lazy(() => import("@/features/connections/connections-view"));
const AssistantView = React.lazy(() => import("@/features/assistant/assistant-view"));
const SettingsView = React.lazy(() => import("@/features/settings/settings-view"));

function RouteContent() {
  const { route } = useWorkspace();
  const { t } = useI18n();

  const view = (() => {
    switch (route) {
      case "inbox":
        return <InboxView />;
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
      case "settings":
        return <SettingsView />;
    }
  })();

  return (
    <React.Suspense
      fallback={
        <div className="flex items-center gap-2 py-12 text-sm text-muted-foreground">
          <Spinner />
          <span>{t.common.loading}</span>
        </div>
      }
    >
      {view}
    </React.Suspense>
  );
}

function RootRouter() {
  const { authStatus, authLoading, authError, refreshAuth } = useWorkspace();
  const { t, setLocale } = useI18n();

  const adminLocale = authStatus?.admin?.preferred_locale;
  React.useEffect(() => {
    if (adminLocale === "en" || adminLocale === "vi") {
      setLocale(adminLocale);
    }
  }, [adminLocale, setLocale]);

  if (authLoading && authStatus === null) {
    return (
      <div className="flex min-h-dvh items-center justify-center bg-background text-foreground">
        <div role="status" className="flex items-center gap-2 text-sm text-muted-foreground">
          <Spinner />
          <span>{t.common.loading}</span>
        </div>
      </div>
    );
  }

  if (authError && authStatus === null) {
    return (
      <div className="flex min-h-dvh items-center justify-center bg-background p-6 text-foreground">
        <div className="flex w-full max-w-md flex-col gap-4">
          <Alert variant="destructive">
            <TriangleAlertIcon aria-hidden="true" />
            <AlertTitle>{t.common.loadFailedTitle}</AlertTitle>
            <AlertDescription>{authError}</AlertDescription>
          </Alert>
          <Button type="button" variant="outline" onClick={() => void refreshAuth()}>
            <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
            <span>{t.common.retryAction}</span>
          </Button>
        </div>
      </div>
    );
  }

  if (!authStatus || !authStatus.initialized || !authStatus.authenticated) {
    return <AuthViews />;
  }

  return (
    <AppShell>
      <RouteContent />
    </AppShell>
  );
}

export function App() {
  return (
    <CSPProvider disableStyleElements>
      <I18nProvider>
        <WorkspaceProvider>
          <RootRouter />
          <Toaster />
        </WorkspaceProvider>
      </I18nProvider>
    </CSPProvider>
  );
}

export default App;
