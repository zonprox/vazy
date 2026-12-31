import * as React from "react";
import {
  BotIcon,
  KeyRoundIcon,
  LogOutIcon,
  PlusIcon,
  QrCodeIcon,
  RefreshCwIcon,
  SmartphoneIcon,
  TrashIcon,
} from "lucide-react";
import { ConfirmAlertDialog } from "@/components/confirm-alert-dialog";
import { PageHeader } from "@/components/page-header";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { ButtonGroup } from "@/components/ui/button-group";
import { Spinner } from "@/components/ui/spinner";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { toast } from "@/components/ui/toast";
import { PersonalAccountsSection } from "@/features/connections/personal-accounts-section";
import {
  type WebhookDiagnostic,
  ZaloBotsSection,
} from "@/features/connections/zalo-bots-section";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import { interpolate, useI18n } from "@/i18n/context";
import { formatNumber } from "@/i18n/formatters";
import {
  ApiError,
  api,
  type QRStartResponse,
  type ZaloAccountDTO,
  type ZaloBotDTO,
} from "@/lib/api";
import { usePageShell, useWorkspace } from "@/lib/workspace-context";

const AddBotDialog = React.lazy(() =>
  import("@/features/connections/add-bot-dialog").then((m) => ({ default: m.AddBotDialog })),
);
const CookieImportDialog = React.lazy(() =>
  import("@/features/connections/cookie-import-dialog").then((m) => ({
    default: m.CookieImportDialog,
  })),
);
const EditAccountDialog = React.lazy(() =>
  import("@/features/connections/edit-account-dialog").then((m) => ({
    default: m.EditAccountDialog,
  })),
);
const QRLoginDialog = React.lazy(() =>
  import("@/features/connections/qr-login-dialog").then((m) => ({ default: m.QRLoginDialog })),
);
const ZaloAccountSettingsSheet = React.lazy(() =>
  import("@/features/connections/zalo-account-settings-sheet").then((m) => ({
    default: m.ZaloAccountSettingsSheet,
  })),
);

export default function ConnectionsView() {
  const {
    accounts,
    accountsLoading,
    accountsError,
    activeAccountId,
    setActiveAccountId,
    refreshAccounts,
    subscribeEvents,
    startAccountSync,
  } = useWorkspace();
  const { locale, t } = useI18n();
  const { onCompositionEnd, blockImeEnter } = useImeEnterGuard();

  const [activeTab, setActiveTab] = React.useState<"personal" | "bots">("personal");

  usePageShell({
    route: "connections",
    subBreadcrumb: activeTab === "personal" ? t.connections.personalTab : t.connections.botsTab,
  });
  const [refreshing, setRefreshing] = React.useState(false);
  const [bots, setBots] = React.useState<ZaloBotDTO[]>([]);
  const [botsLoading, setBotsLoading] = React.useState(true);
  const [botsError, setBotsError] = React.useState<string | null>(null);
  const [busyIds, setBusyIds] = React.useState<Set<string>>(() => new Set());
  const [editTarget, setEditTarget] = React.useState<ZaloAccountDTO | null>(null);
  const [settingsTarget, setSettingsTarget] = React.useState<ZaloAccountDTO | null>(null);
  const [logoutTarget, setLogoutTarget] = React.useState<ZaloAccountDTO | null>(null);
  const [deleteTarget, setDeleteTarget] = React.useState<
    { kind: "account"; account: ZaloAccountDTO } | { kind: "bot"; bot: ZaloBotDTO } | null
  >(null);

  const markBusy = React.useCallback((id: string) => {
    setBusyIds((prev) => {
      const next = new Set(prev);
      next.add(id);
      return next;
    });
  }, []);

  const unmarkBusy = React.useCallback((id: string) => {
    setBusyIds((prev) => {
      if (!prev.has(id)) return prev;
      const next = new Set(prev);
      next.delete(id);
      return next;
    });
  }, []);

  // QR dialog state
  const [qrOpen, setQrOpen] = React.useState(false);
  const [qrIsRelink, setQrIsRelink] = React.useState(false);
  const [qrLabel, setQrLabel] = React.useState("");
  const [qrColor, setQrColor] = React.useState("blue");
  const [qrProxy, setQrProxy] = React.useState("");
  const [qrSession, setQrSession] = React.useState<QRStartResponse | null>(null);
  const [qrStatus, setQrStatus] = React.useState<string>("idle");
  const [qrStarting, setQrStarting] = React.useState(false);
  const [nowSec, setNowSec] = React.useState(() => Math.floor(Date.now() / 1000));
  const [qrInitialWindowSec, setQrInitialWindowSec] = React.useState(100);
  const qrOpenRef = React.useRef(false);
  const qrStartAbortRef = React.useRef<AbortController | null>(null);
  const confirmedSessionRef = React.useRef<string | null>(null);

  // Auxiliary dialog state
  const [cookieOpen, setCookieOpen] = React.useState(false);
  const [botOpen, setBotOpen] = React.useState(false);
  const [qrMounted, setQrMounted] = React.useState(false);
  const [cookieMounted, setCookieMounted] = React.useState(false);
  const [botMounted, setBotMounted] = React.useState(false);
  const [editMounted, setEditMounted] = React.useState(false);
  const [settingsMounted, setSettingsMounted] = React.useState(false);

  React.useEffect(() => {
    if (qrOpen) setQrMounted(true);
  }, [qrOpen]);
  React.useEffect(() => {
    if (cookieOpen) setCookieMounted(true);
  }, [cookieOpen]);
  React.useEffect(() => {
    if (botOpen) setBotMounted(true);
  }, [botOpen]);
  React.useEffect(() => {
    if (editTarget !== null) setEditMounted(true);
  }, [editTarget]);
  React.useEffect(() => {
    if (settingsTarget !== null) setSettingsMounted(true);
  }, [settingsTarget]);
  const [editBotTarget, setEditBotTarget] = React.useState<ZaloBotDTO | null>(null);
  const [webhookDiagnostic, setWebhookDiagnostic] = React.useState<WebhookDiagnostic | null>(null);

  React.useEffect(() => {
    qrOpenRef.current = qrOpen;
  }, [qrOpen]);

  React.useEffect(() => {
    return () => {
      qrStartAbortRef.current?.abort();
    };
  }, []);

  const botsReqIdRef = React.useRef(0);

  const loadBots = React.useCallback(async () => {
    const reqId = ++botsReqIdRef.current;
    setBotsLoading(true);
    setBotsError(null);
    try {
      const list = await api.bots.list();
      if (botsReqIdRef.current !== reqId) return;
      setBots(list);
    } catch (err) {
      if (botsReqIdRef.current !== reqId) return;
      setBotsError(err instanceof Error ? err.message : t.common.errorGeneric);
    } finally {
      if (botsReqIdRef.current === reqId) {
        setBotsLoading(false);
      }
    }
  }, [t.common.errorGeneric]);

  React.useEffect(() => {
    void loadBots();
    return () => {
      botsReqIdRef.current += 1;
    };
  }, [loadBots]);

  const qrSessionId = qrSession?.session_id ?? null;

  const applyQRUpdate = React.useCallback(
    (update: {
      status?: string;
      qr_png_data?: string;
      expires_at?: number;
      display_name?: string;
      avatar_url?: string;
      error_message?: string;
    }) => {
      const nextStatus = update.status;
      if (nextStatus) {
        setQrStatus((prev) => (prev === nextStatus ? prev : nextStatus));
      }
      setQrSession((prev) => {
        if (!prev) return prev;
        const nextPng = update.qr_png_data || prev.qr_png_data;
        const nextExpires =
          typeof update.expires_at === "number" && update.expires_at > 0
            ? update.expires_at
            : prev.expires_at;
        const nextDisplay = update.display_name || prev.display_name;
        const nextAvatar = update.avatar_url || prev.avatar_url;
        const nextError =
          update.status === "waiting_scan" ||
          update.status === "second_scan_required" ||
          update.status === "waiting_confirm"
            ? undefined
            : (update.error_message ?? prev.error_message);

        if (
          nextPng === prev.qr_png_data &&
          nextExpires === prev.expires_at &&
          nextDisplay === prev.display_name &&
          nextAvatar === prev.avatar_url &&
          nextError === prev.error_message
        ) {
          return prev;
        }
        return {
          ...prev,
          qr_png_data: nextPng,
          expires_at: nextExpires,
          ...(nextDisplay ? { display_name: nextDisplay } : {}),
          ...(nextAvatar ? { avatar_url: nextAvatar } : {}),
          ...(nextError ? { error_message: nextError } : {}),
        };
      });
    },
    [],
  );

  const resetQrFormFields = React.useCallback(() => {
    setQrLabel("");
    setQrColor("blue");
    setQrProxy("");
  }, []);

  const cleanupPendingQrAccount = React.useCallback(
    (accountId: string) => {
      void api.accounts
        .remove(accountId)
        .catch((err: unknown) => {
          if (err instanceof ApiError && err.status === 404) return;
          toast.add({
            title: err instanceof Error ? err.message : t.common.errorGeneric,
            type: "error",
          });
        })
        .finally(() => {
          void refreshAccounts();
        });
    },
    [refreshAccounts, t.common.errorGeneric],
  );

  const handleQrConfirmed = React.useCallback(
    (sessionId: string) => {
      if (confirmedSessionRef.current === sessionId) return;
      confirmedSessionRef.current = sessionId;
      setQrOpen(false);
      setQrSession(null);
      setQrIsRelink(false);
      resetQrFormFields();
      toast.add({ title: t.connections.statusLabels.connected, type: "success" });
      void refreshAccounts();
    },
    [refreshAccounts, resetQrFormFields, t.connections.statusLabels.connected],
  );

  React.useEffect(() => {
    return subscribeEvents((event) => {
      if (event.type === "bot.status") {
        void loadBots();
      } else if (
        event.type === "zalo.qr_update" &&
        qrSessionId &&
        event.payload.session_id === qrSessionId
      ) {
        const nextStatus = typeof event.payload.status === "string" ? event.payload.status : "";
        const nextPng =
          typeof event.payload.qr_png_data === "string" ? event.payload.qr_png_data : "";
        const nextExpires =
          typeof event.payload.expires_at === "number" ? event.payload.expires_at : 0;
        const nextDisplay =
          typeof event.payload.display_name === "string" ? event.payload.display_name : "";
        const nextAvatar =
          typeof event.payload.avatar_url === "string" ? event.payload.avatar_url : "";
        const nextError =
          typeof event.payload.error_message === "string" ? event.payload.error_message : "";

        applyQRUpdate({
          ...(nextStatus ? { status: nextStatus } : {}),
          ...(nextPng ? { qr_png_data: nextPng } : {}),
          ...(nextExpires > 0 ? { expires_at: nextExpires } : {}),
          ...(nextDisplay ? { display_name: nextDisplay } : {}),
          ...(nextAvatar ? { avatar_url: nextAvatar } : {}),
          ...(nextError ? { error_message: nextError } : {}),
        });

        if (nextStatus === "confirmed") {
          handleQrConfirmed(qrSessionId);
        } else if (
          nextStatus === "expired" ||
          nextStatus === "declined" ||
          nextStatus === "error"
        ) {
          void refreshAccounts();
        }
      }
    });
  }, [subscribeEvents, qrSessionId, applyQRUpdate, loadBots, refreshAccounts, handleQrConfirmed]);

  const isQrTerminal =
    qrStatus === "confirmed" ||
    qrStatus === "expired" ||
    qrStatus === "declined" ||
    qrStatus === "error";

  React.useEffect(() => {
    if (!qrOpen || !qrSessionId || isQrTerminal) return;

    let cancelled = false;
    let inFlight = false;
    let pollAbort: AbortController | null = null;

    const interval = setInterval(async () => {
      if (cancelled || inFlight) return;
      inFlight = true;
      pollAbort = new AbortController();
      try {
        const res = await api.accounts.pollQR(qrSessionId, { signal: pollAbort.signal });
        if (cancelled) return;
        applyQRUpdate({
          status: res.status,
          ...(res.qr_png_data ? { qr_png_data: res.qr_png_data } : {}),
          ...(res.expires_at > 0 ? { expires_at: res.expires_at } : {}),
          ...(res.display_name ? { display_name: res.display_name } : {}),
          ...(res.avatar_url ? { avatar_url: res.avatar_url } : {}),
          ...(res.error_message ? { error_message: res.error_message } : {}),
        });
        if (res.status === "confirmed") {
          handleQrConfirmed(qrSessionId);
        } else if (
          res.status === "expired" ||
          res.status === "declined" ||
          res.status === "error"
        ) {
          await refreshAccounts();
        }
      } catch (err) {
        if (cancelled) return;
        if (err instanceof ApiError && err.status === 404) {
          applyQRUpdate({
            status: "expired",
            error_message: err.message,
          });
          await refreshAccounts();
        }
      } finally {
        inFlight = false;
      }
    }, 2000);

    return () => {
      cancelled = true;
      pollAbort?.abort();
      clearInterval(interval);
    };
  }, [qrOpen, qrSessionId, isQrTerminal, applyQRUpdate, refreshAccounts, handleQrConfirmed]);

  React.useEffect(() => {
    if (!qrOpen || !qrSessionId || isQrTerminal) return;
    setNowSec(Math.floor(Date.now() / 1000));
    const timer = setInterval(() => {
      setNowSec(Math.floor(Date.now() / 1000));
    }, 1000);
    return () => clearInterval(timer);
  }, [qrOpen, qrSessionId, isQrTerminal]);

  const openNewQRDialog = () => {
    qrStartAbortRef.current?.abort();
    confirmedSessionRef.current = null;
    setQrIsRelink(false);
    setQrSession(null);
    setQrStatus("idle");
    resetQrFormFields();
    setQrOpen(true);
  };

  const handleQrDialogOpenChange = (open: boolean) => {
    if (!open) {
      qrStartAbortRef.current?.abort();
      qrStartAbortRef.current = null;
      if (qrSession && !qrIsRelink && qrStatus !== "confirmed") {
        cleanupPendingQrAccount(qrSession.account_id);
      }
      setQrSession(null);
      setQrStatus("idle");
      setQrIsRelink(false);
      resetQrFormFields();
    }
    setQrOpen(open);
  };

  const startNewQRSession = async (params?: {
    label: string;
    colorTag: string;
    proxyUrl: string;
  }) => {
    const labelValue = (params?.label ?? qrLabel).trim();
    const colorValue = params?.colorTag ?? qrColor;
    const proxyValue = (params?.proxyUrl ?? qrProxy).trim();
    if (!labelValue) return;
    qrStartAbortRef.current?.abort();
    const ctrl = new AbortController();
    qrStartAbortRef.current = ctrl;
    confirmedSessionRef.current = null;
    setQrStarting(true);
    try {
      const res = await api.accounts.startQR(
        {
          label: labelValue,
          color_tag: colorValue,
          ...(proxyValue ? { proxy_url: proxyValue } : {}),
        },
        { signal: ctrl.signal },
      );
      if (ctrl.signal.aborted || !qrOpenRef.current) {
        cleanupPendingQrAccount(res.account_id);
        return;
      }
      const now = Math.floor(Date.now() / 1000);
      setQrIsRelink(false);
      setQrSession(res);
      setQrStatus(res.status || "waiting_scan");
      setNowSec(now);
      setQrInitialWindowSec(Math.max(30, res.expires_at - now));
      await refreshAccounts();
    } catch (err) {
      if (ctrl.signal.aborted) return;
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      if (qrStartAbortRef.current === ctrl) {
        qrStartAbortRef.current = null;
        setQrStarting(false);
      }
    }
  };

  const handleStartQR = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    await startNewQRSession({
      label: qrLabel,
      colorTag: qrColor,
      proxyUrl: qrProxy,
    });
  };

  const handleRestartQRForAccount = async (
    accountId: string,
    opts?: { preserveNewFlag?: boolean },
  ) => {
    const existingAcc = accounts.find((a) => a.id === accountId);
    const fallbackLabel = existingAcc ? existingAcc.label : qrLabel;
    const fallbackColor = existingAcc ? existingAcc.color_tag || "blue" : qrColor || "blue";
    if (existingAcc && !opts?.preserveNewFlag) {
      setQrLabel(existingAcc.label);
      setQrColor(existingAcc.color_tag || "blue");
      setQrProxy("");
    }
    qrStartAbortRef.current?.abort();
    const ctrl = new AbortController();
    qrStartAbortRef.current = ctrl;
    confirmedSessionRef.current = null;
    if (!opts?.preserveNewFlag) {
      setQrIsRelink(true);
      setQrSession(null);
      setQrStatus("idle");
    }
    setQrStarting(true);
    setQrOpen(true);
    try {
      const res = await api.accounts.startQR({ account_id: accountId }, { signal: ctrl.signal });
      if (ctrl.signal.aborted || !qrOpenRef.current) return;
      const now = Math.floor(Date.now() / 1000);
      setQrSession(res);
      setQrStatus(res.status || "waiting_scan");
      setNowSec(now);
      setQrInitialWindowSec(Math.max(30, res.expires_at - now));
      await refreshAccounts();
    } catch (err) {
      if (ctrl.signal.aborted) return;
      if (err instanceof ApiError && err.status === 404 && fallbackLabel.trim()) {
        await startNewQRSession({
          label: fallbackLabel,
          colorTag: fallbackColor,
          proxyUrl: qrProxy,
        });
        return;
      }
      if (!opts?.preserveNewFlag) {
        setQrOpen(false);
        setQrIsRelink(false);
        resetQrFormFields();
      }
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      if (qrStartAbortRef.current === ctrl) {
        qrStartAbortRef.current = null;
        setQrStarting(false);
      }
    }
  };

  const handleRegenerateQR = async () => {
    if (qrSession) {
      await handleRestartQRForAccount(qrSession.account_id, {
        preserveNewFlag: !qrIsRelink,
      });
      return;
    }
    await startNewQRSession({
      label: qrLabel,
      colorTag: qrColor,
      proxyUrl: qrProxy,
    });
  };

  const handleAccountAction = async (
    account: ZaloAccountDTO,
    action: "reconnect" | "disconnect" | "sync",
  ) => {
    markBusy(account.id);
    try {
      if (action === "reconnect") {
        await api.accounts.reconnect(account.id);
        toast.add({ title: t.connections.accountReconnectedToast, type: "success" });
      } else if (action === "disconnect") {
        await api.accounts.disconnect(account.id);
        toast.add({ title: t.connections.accountDisconnectedToast, type: "info" });
      } else {
        await startAccountSync([account.id], "sync");
      }
      await refreshAccounts();
    } catch (err) {
      if (
        action === "reconnect" &&
        err instanceof ApiError &&
        err.code === "session_expired"
      ) {
        await refreshAccounts();
        void handleRestartQRForAccount(account.id);
        return;
      }
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      unmarkBusy(account.id);
    }
  };

  const handleTestWebhook = async (bot: ZaloBotDTO) => {
    markBusy(bot.id);
    try {
      const res = await api.bots.testWebhook(bot.id);
      setWebhookDiagnostic({
        botLabel: bot.label,
        ok: res.ok,
        statusCode: res.status_code,
        diagnostic: res.diagnostic,
      });
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      unmarkBusy(bot.id);
    }
  };

  const confirmLogout = async () => {
    if (!logoutTarget) return;
    const targetId = logoutTarget.id;
    markBusy(targetId);
    try {
      await api.accounts.logout(targetId);
      toast.add({ title: t.connections.accountLoggedOutToast, type: "success" });
      await refreshAccounts();
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      unmarkBusy(targetId);
      setLogoutTarget(null);
    }
  };

  const confirmDelete = async () => {
    if (!deleteTarget) return;
    const targetId =
      deleteTarget.kind === "account" ? deleteTarget.account.id : deleteTarget.bot.id;
    markBusy(targetId);
    try {
      if (deleteTarget.kind === "account") {
        await api.accounts.remove(targetId);
        toast.add({ title: t.connections.accountDeletedToast, type: "success" });
        await refreshAccounts();
      } else {
        await api.bots.remove(targetId);
        toast.add({ title: t.connections.botDeletedToast, type: "success" });
        await loadBots();
      }
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      unmarkBusy(targetId);
      setDeleteTarget(null);
    }
  };

  const handleRefreshAll = React.useCallback(async () => {
    setRefreshing(true);
    try {
      await Promise.all([refreshAccounts(), loadBots()]);
    } finally {
      setRefreshing(false);
    }
  }, [refreshAccounts, loadBots]);

  return (
    <div className="flex w-full min-w-0 flex-col gap-6">
      <PageHeader
        eyebrow={t.connections.eyebrow}
        title={t.connections.title}
        subtitle={t.connections.subtitle}
        actions={
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={refreshing}
            onClick={() => void handleRefreshAll()}
          >
            {refreshing ? (
              <Spinner data-icon="inline-start" />
            ) : (
              <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
            )}
            <span>{t.common.refresh}</span>
          </Button>
        }
      />

      <Tabs
        value={activeTab}
        onValueChange={(val) => setActiveTab(val)}
      >
        <div className="flex flex-wrap items-center justify-between gap-3">
          <TabsList>
            <TabsTrigger value="personal">
              <SmartphoneIcon data-icon="inline-start" aria-hidden="true" />
              <span>{t.connections.personalTab}</span>
              {accounts.length > 0 ? (
                <Badge variant="secondary" className="tabular-nums">
                  {formatNumber(accounts.length, locale)}
                </Badge>
              ) : null}
            </TabsTrigger>
            <TabsTrigger value="bots">
              <BotIcon data-icon="inline-start" aria-hidden="true" />
              <span>{t.connections.botsTab}</span>
              {bots.length > 0 ? (
                <Badge variant="secondary" className="tabular-nums">
                  {formatNumber(bots.length, locale)}
                </Badge>
              ) : null}
            </TabsTrigger>
          </TabsList>

          <div className="flex flex-wrap items-center gap-2">
            {activeTab === "personal" ? (
              <ButtonGroup>
                <Button type="button" variant="brand" size="sm" onClick={openNewQRDialog}>
                  <QrCodeIcon data-icon="inline-start" aria-hidden="true" />
                  <span>{t.connections.addQrAction}</span>
                </Button>
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  onClick={() => setCookieOpen(true)}
                >
                  <KeyRoundIcon data-icon="inline-start" aria-hidden="true" />
                  <span>{t.connections.importCookieAction}</span>
                </Button>
              </ButtonGroup>
            ) : (
              <Button
                type="button"
                variant="brand"
                size="sm"
                onClick={() => {
                  setEditBotTarget(null);
                  setBotOpen(true);
                }}
              >
                <PlusIcon data-icon="inline-start" aria-hidden="true" />
                <span>{t.connections.addBotAction}</span>
              </Button>
            )}
          </div>
        </div>

        <TabsContent value="personal" className="pt-4">
          <PersonalAccountsSection
            accounts={accounts}
            loading={accountsLoading}
            loadError={accountsError}
            onRetryLoad={() => void refreshAccounts()}
            activeAccountId={activeAccountId}
            busyIds={busyIds}
            qrStarting={qrStarting}
            onSelectWorkspaceAccount={setActiveAccountId}
            onOpenNewQR={openNewQRDialog}
            onOpenCookieImport={() => setCookieOpen(true)}
            onRestartQR={(id) => void handleRestartQRForAccount(id)}
            onEdit={setEditTarget}
            onManageSettings={setSettingsTarget}
            onAccountAction={(acc, action) => void handleAccountAction(acc, action)}
            onLogout={setLogoutTarget}
            onDelete={(account) => setDeleteTarget({ kind: "account", account })}
          />
        </TabsContent>

        <TabsContent value="bots" className="pt-4">
          <ZaloBotsSection
            bots={bots}
            accounts={accounts}
            loading={botsLoading}
            botsError={botsError}
            busyIds={busyIds}
            webhookDiagnostic={webhookDiagnostic}
            onRetryLoad={() => void loadBots()}
            onDismissDiagnostic={() => setWebhookDiagnostic(null)}
            onOpenAddBot={() => {
              setEditBotTarget(null);
              setBotOpen(true);
            }}
            onEditBot={(bot) => {
              setEditBotTarget(bot);
              setBotOpen(true);
            }}
            onTestWebhook={(bot) => void handleTestWebhook(bot)}
            onDelete={(id) => {
              const bot = bots.find((b) => b.id === id);
              if (bot) setDeleteTarget({ kind: "bot", bot });
            }}
          />
        </TabsContent>
      </Tabs>

      <React.Suspense fallback={null}>
        {qrMounted ? (
          <QRLoginDialog
            open={qrOpen}
            onOpenChange={handleQrDialogOpenChange}
            qrIsRelink={qrIsRelink}
            qrLabel={qrLabel}
            onQrLabelChange={setQrLabel}
            qrColor={qrColor}
            onQrColorChange={setQrColor}
            qrProxy={qrProxy}
            onQrProxyChange={setQrProxy}
            qrSession={qrSession}
            qrStatus={qrStatus}
            qrStarting={qrStarting}
            isQrTerminal={isQrTerminal}
            nowSec={nowSec}
            qrInitialWindowSec={qrInitialWindowSec}
            onStartQR={(e) => void handleStartQR(e)}
            onRegenerateQR={() => void handleRegenerateQR()}
            onCompositionEnd={onCompositionEnd}
            blockImeEnter={blockImeEnter}
          />
        ) : null}

        {cookieMounted ? (
          <CookieImportDialog
            open={cookieOpen}
            onOpenChange={setCookieOpen}
            onImported={refreshAccounts}
            onCompositionEnd={onCompositionEnd}
            blockImeEnter={blockImeEnter}
          />
        ) : null}

        {botMounted ? (
          <AddBotDialog
            open={botOpen}
            bot={editBotTarget}
            onOpenChange={(nextOpen) => {
              setBotOpen(nextOpen);
              if (!nextOpen) setEditBotTarget(null);
            }}
            accounts={accounts}
            onSaved={loadBots}
            onCompositionEnd={onCompositionEnd}
            blockImeEnter={blockImeEnter}
          />
        ) : null}

        {editMounted ? (
          <EditAccountDialog
            account={editTarget}
            onOpenChange={(open) => !open && setEditTarget(null)}
            onUpdated={refreshAccounts}
            onCompositionEnd={onCompositionEnd}
            blockImeEnter={blockImeEnter}
          />
        ) : null}

        {settingsMounted ? (
          <ZaloAccountSettingsSheet
            account={
              settingsTarget
                ? (accounts.find((a) => a.id === settingsTarget.id) ?? settingsTarget)
                : null
            }
            onOpenChange={(open) => !open && setSettingsTarget(null)}
            onAccountUpdated={refreshAccounts}
            onCompositionEnd={onCompositionEnd}
            blockImeEnter={blockImeEnter}
          />
        ) : null}
      </React.Suspense>

      <ConfirmAlertDialog
        open={logoutTarget !== null}
        onOpenChange={(open) => !open && setLogoutTarget(null)}
        title={
          logoutTarget
            ? interpolate(t.connections.confirmLogoutTitle, { name: logoutTarget.label })
            : t.connections.logoutAction
        }
        description={t.connections.confirmLogoutDescription}
        confirmLabel={t.connections.logoutAction}
        confirmIcon={<LogOutIcon data-icon="inline-start" aria-hidden="true" />}
        busy={logoutTarget ? busyIds.has(logoutTarget.id) : false}
        onConfirm={confirmLogout}
      />

      <ConfirmAlertDialog
        open={deleteTarget !== null}
        onOpenChange={(open) => !open && setDeleteTarget(null)}
        title={
          deleteTarget?.kind === "account"
            ? interpolate(t.connections.confirmDeleteAccountTitle, {
                name: deleteTarget.account.label,
              })
            : deleteTarget?.kind === "bot"
              ? interpolate(t.connections.deleteBotConfirmTitle, {
                  name: deleteTarget.bot.label,
                })
              : t.common.confirmDeleteTitle
        }
        description={
          deleteTarget?.kind === "account"
            ? t.connections.confirmDeleteAccountDescription
            : t.common.confirmDeleteDescription
        }
        confirmIcon={<TrashIcon data-icon="inline-start" aria-hidden="true" />}
        busy={
          deleteTarget
            ? busyIds.has(
                deleteTarget.kind === "account" ? deleteTarget.account.id : deleteTarget.bot.id,
              )
            : false
        }
        onConfirm={confirmDelete}
      />
    </div>
  );
}
