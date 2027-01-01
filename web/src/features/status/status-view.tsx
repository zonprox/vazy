import * as React from "react";
import {
  ActivityIcon,
  BotIcon,
  CircleAlertIcon,
  CpuIcon,
  DatabaseIcon,
  EraserIcon,
  GaugeIcon,
  HardDriveIcon,
  LayersIcon,
  PlugIcon,
  RadioIcon,
  RefreshCwIcon,
  ScrollTextIcon,
  ServerIcon,
  ShieldAlertIcon,
  SmartphoneIcon,
  SparklesIcon,
  TerminalIcon,
  WifiIcon,
  WifiOffIcon,
} from "lucide-react";
import { AccountColorDot, AccountStatusBadge } from "@/components/account-badge";
import { AuditLogsTable } from "@/components/audit-logs-table";
import { CleanupRunsTable } from "@/components/cleanup-runs-table";
import { CopyButton } from "@/components/copy-button";
import { CopyableTableRow, FormattedTimestamp } from "@/components/copyable-table-row";
import { HighlightedCodeBlock } from "@/components/highlighted-code-block";
import { LoadErrorAlert } from "@/components/load-error-alert";
import { SectionLoadingSkeleton } from "@/components/loading-state";
import { MetricCard } from "@/components/metric-card";
import { PageHeader } from "@/components/page-header";
import { AvailabilityBadge, BotStatusBadge } from "@/components/status-badges";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardAction,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import type { ChartColorToken } from "@/components/ui/chart";
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import {
  Field,
  FieldContent,
  FieldDescription,
  FieldGroup,
  FieldLabel,
} from "@/components/ui/field";
import {
  Item,
  ItemActions,
  ItemContent,
  ItemDescription,
  ItemGroup,
  ItemMedia,
  ItemTitle,
} from "@/components/ui/item";
import { Progress, ProgressLabel, ProgressValue } from "@/components/ui/progress";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Separator } from "@/components/ui/separator";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { toast } from "@/components/ui/toast";
import { interpolate, useI18n } from "@/i18n/context";
import {
  formatDuration,
  formatFileSize,
  formatNumber,
  formatPercent,
  selectPluralCategory,
} from "@/i18n/formatters";
import {
  api,
  fetchSystemStatus,
  type DebugLogEntry,
  type DebugState,
  type LatencyProbeDTO,
  type Locale,
  type SystemStatusResult,
} from "@/lib/api";
import { clampProgress, usageProgressVariant } from "@/lib/task-utils";
import { usePageShell } from "@/lib/workspace-context";
import type { StatusLatencyDatum } from "./status-latency-chart";

const LazyStatusLatencyChart = React.lazy(() => import("./status-latency-chart"));

const LATENCY_CHART_TOKENS: readonly ChartColorToken[] = [
  "chart-1",
  "chart-2",
  "chart-3",
  "chart-4",
  "chart-5",
];

type LogsTab = "audit" | "cleanup" | "debug";
type DebugDurationMinutes = "15" | "30" | "60";

const DEFAULT_DEBUG_STATE: DebugState = {
  enabled: false,
  env_forced: false,
  expires_at: 0,
  remaining_sec: 0,
  buffered_count: 0,
};

function normalizeDebugState(raw: unknown): DebugState {
  if (!raw || typeof raw !== "object") {
    return DEFAULT_DEBUG_STATE;
  }
  const obj = raw as Partial<DebugState>;
  return {
    enabled: Boolean(obj.enabled),
    env_forced: Boolean(obj.env_forced),
    expires_at: typeof obj.expires_at === "number" && Number.isFinite(obj.expires_at) ? obj.expires_at : 0,
    remaining_sec:
      typeof obj.remaining_sec === "number" && Number.isFinite(obj.remaining_sec)
        ? obj.remaining_sec
        : 0,
    buffered_count:
      typeof obj.buffered_count === "number" && Number.isFinite(obj.buffered_count)
        ? obj.buffered_count
        : 0,
  };
}

function computeRemainingSeconds(state: DebugState): number {
  if (!state.enabled || state.env_forced) return 0;
  if (Number.isFinite(state.remaining_sec) && state.remaining_sec > 0) {
    return Math.ceil(state.remaining_sec);
  }
  if (Number.isFinite(state.expires_at) && state.expires_at > Date.now()) {
    return Math.max(0, Math.ceil((state.expires_at - Date.now()) / 1000));
  }
  return 0;
}

function formatCountdownMMSS(totalSeconds: number): string {
  const safe = Math.max(0, Math.floor(totalSeconds));
  const mins = Math.floor(safe / 60);
  const secs = safe % 60;
  return `${String(mins).padStart(2, "0")}:${String(secs).padStart(2, "0")}`;
}

function formatMs(ms: number | null, locale: Locale, unitTemplate: string): string {
  if (ms === null || !Number.isFinite(ms)) return "—";
  const rounded = ms < 10 ? Math.round(ms * 10) / 10 : Math.round(ms);
  return interpolate(unitTemplate, { ms: formatNumber(rounded, locale) });
}

export default function StatusView() {
  const { locale, t } = useI18n();
  const st = t.status;

  usePageShell({ route: "status", subBreadcrumb: null });

  const [result, setResult] = React.useState<SystemStatusResult | null>(null);
  const [loading, setLoading] = React.useState(true);
  const [refreshing, setRefreshing] = React.useState(false);
  const [initialError, setInitialError] = React.useState<string | null>(null);
  const [refreshError, setRefreshError] = React.useState<string | null>(null);

  const [logsTab, setLogsTab] = React.useState<LogsTab>("audit");
  const [debugState, setDebugState] = React.useState<DebugState>(DEFAULT_DEBUG_STATE);
  const [debugDuration, setDebugDuration] = React.useState<DebugDurationMinutes>("30");
  const [countdownSec, setCountdownSec] = React.useState(0);
  const [debugEntries, setDebugEntries] = React.useState<DebugLogEntry[]>([]);
  const [debugLoading, setDebugLoading] = React.useState(true);
  const [debugSaving, setDebugSaving] = React.useState(false);
  const [debugLogsLoading, setDebugLogsLoading] = React.useState(false);
  const [debugLogsError, setDebugLogsError] = React.useState<string | null>(null);
  const [debugClearing, setDebugClearing] = React.useState(false);

  const reqIdRef = React.useRef(0);
  const activeAbortRef = React.useRef<AbortController | null>(null);
  const debugReqIdRef = React.useRef(0);
  const debugAbortRef = React.useRef<AbortController | null>(null);
  const countdownActiveRef = React.useRef(false);
  const hasDataRef = React.useRef(false);
  const errorGenericRef = React.useRef(t.common.errorGeneric);
  const refreshErrorTitleRef = React.useRef(st.refreshErrorTitle);

  React.useLayoutEffect(() => {
    hasDataRef.current = result !== null;
    errorGenericRef.current = t.common.errorGeneric;
    refreshErrorTitleRef.current = st.refreshErrorTitle;
  });

  const debugDurationItems = React.useMemo(
    () => [
      { value: "15", label: st.logs.debug.duration15m },
      { value: "30", label: st.logs.debug.duration30m },
      { value: "60", label: st.logs.debug.duration60m },
    ],
    [st.logs.debug.duration15m, st.logs.debug.duration30m, st.logs.debug.duration60m],
  );

  const debugEntriesJson = React.useMemo(
    () => (debugEntries.length > 0 ? JSON.stringify(debugEntries, null, 2) : ""),
    [debugEntries],
  );

  const resolveReason = React.useCallback(
    (reason?: string): string => {
      if (!reason) return "";
      const reasonsMap = st.reasons as Record<string, string>;
      return reasonsMap[reason] ?? reason;
    },
    [st.reasons],
  );

  const loadDebug = React.useCallback(async () => {
    debugAbortRef.current?.abort();
    const controller = new AbortController();
    debugAbortRef.current = controller;
    const reqId = ++debugReqIdRef.current;

    setDebugLogsLoading(true);
    setDebugLogsError(null);

    try {
      const [stateRes, logsRes] = await Promise.all([
        api.settings.getDebug({ signal: controller.signal }),
        api.system.listDebugLogs({ limit: 200, signal: controller.signal }),
      ]);
      if (controller.signal.aborted || debugReqIdRef.current !== reqId) return;

      const nextState = normalizeDebugState(stateRes?.debug);
      const nextRemaining = computeRemainingSeconds(nextState);
      countdownActiveRef.current = nextState.enabled && !nextState.env_forced && nextRemaining > 0;
      setDebugState(nextState);
      setCountdownSec(nextRemaining);
      setDebugEntries(logsRes.entries);
    } catch (err) {
      if (
        controller.signal.aborted ||
        (err instanceof DOMException && err.name === "AbortError")
      ) {
        return;
      }
      if (debugReqIdRef.current !== reqId) return;
      const message = err instanceof Error ? err.message : errorGenericRef.current;
      setDebugLogsError(message);
    } finally {
      if (!controller.signal.aborted && debugReqIdRef.current === reqId) {
        setDebugLoading(false);
        setDebugLogsLoading(false);
      }
    }
  }, []);

  const loadStatus = React.useCallback(
    async (opts?: { refresh?: boolean }) => {
      activeAbortRef.current?.abort();
      const controller = new AbortController();
      activeAbortRef.current = controller;
      const reqId = ++reqIdRef.current;

      if (opts?.refresh || hasDataRef.current) {
        setRefreshing(true);
        setRefreshError(null);
      } else {
        setLoading(true);
        setInitialError(null);
      }

      if (opts?.refresh) {
        void loadDebug();
      }

      try {
        const next = await fetchSystemStatus(controller.signal);
        if (controller.signal.aborted || reqIdRef.current !== reqId) return;
        setResult(next);
        setInitialError(null);
        setRefreshError(null);
      } catch (err) {
        if (
          controller.signal.aborted ||
          (err instanceof DOMException && err.name === "AbortError")
        ) {
          return;
        }
        if (reqIdRef.current !== reqId) return;
        const message = err instanceof Error ? err.message : errorGenericRef.current;
        if (hasDataRef.current) {
          setRefreshError(message);
          toast.add({
            title: refreshErrorTitleRef.current,
            description: message,
            type: "error",
          });
        } else {
          setInitialError(message);
        }
      } finally {
        if (!controller.signal.aborted && reqIdRef.current === reqId) {
          setLoading(false);
          setRefreshing(false);
        }
      }
    },
    [loadDebug],
  );

  React.useEffect(() => {
    void loadStatus();
    void loadDebug();
    return () => {
      activeAbortRef.current?.abort();
      debugAbortRef.current?.abort();
    };
  }, [loadStatus, loadDebug]);

  React.useEffect(() => {
    if (!debugState.enabled || debugState.env_forced || countdownSec <= 0) {
      return;
    }
    countdownActiveRef.current = true;
    const timer = window.setInterval(() => {
      setCountdownSec((prev) => (prev <= 1 ? 0 : prev - 1));
    }, 1000);
    return () => {
      window.clearInterval(timer);
    };
  }, [debugState.enabled, debugState.env_forced, countdownSec > 0]);

  React.useEffect(() => {
    if (countdownSec === 0 && countdownActiveRef.current) {
      countdownActiveRef.current = false;
      void loadDebug();
    }
  }, [countdownSec, loadDebug]);

  const handleToggleDebug = async (checked: boolean) => {
    if (debugSaving || debugState.env_forced) return;
    setDebugSaving(true);
    try {
      const res = await api.settings.setDebug(
        checked
          ? { enabled: true, duration_minutes: Number(debugDuration) }
          : { enabled: false },
      );
      const nextState = normalizeDebugState(res?.debug);
      const nextRemaining = computeRemainingSeconds(nextState);
      countdownActiveRef.current = nextState.enabled && !nextState.env_forced && nextRemaining > 0;
      setDebugState(nextState);
      setCountdownSec(nextRemaining);

      if (nextState.enabled) {
        toast.add({ title: st.logs.debug.enabledToast, type: "success" });
        void loadDebug();
      } else {
        setDebugEntries([]);
        setDebugLogsError(null);
        toast.add({ title: st.logs.debug.disabledToast, type: "info" });
      }
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setDebugSaving(false);
    }
  };

  const handleClearDebugLogs = async () => {
    if (debugClearing) return;
    setDebugClearing(true);
    try {
      await api.system.clearDebugLogs();
      setDebugEntries([]);
      setDebugState((prev) => ({ ...prev, buffered_count: 0 }));
      setDebugLogsError(null);
      toast.add({ title: st.logs.debug.clearedToast, type: "success" });
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setDebugClearing(false);
    }
  };

  const handleLogsTabChange = (nextTab: LogsTab) => {
    setLogsTab(nextTab);
    if (nextTab === "debug") {
      void loadDebug();
    }
  };

  const collectedAt = result?.status.runtime.collected_at ?? 0;

  const pageHeader = (
    <PageHeader
      eyebrow={st.eyebrow}
      title={st.title}
      subtitle={st.subtitle}
      actions={
        <div className="flex flex-wrap items-center gap-3">
          {collectedAt > 0 ? (
            <FormattedTimestamp
              value={collectedAt}
              locale={locale}
              formatLabel={(time) => interpolate(st.lastUpdated, { time })}
              className="text-xs text-muted-foreground"
            />
          ) : null}
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={loading || refreshing}
            onClick={() => void loadStatus({ refresh: Boolean(result) })}
          >
            {loading || refreshing ? (
              <Spinner data-icon="inline-start" />
            ) : (
              <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
            )}
            <span>{loading || refreshing ? st.refreshing : t.common.refresh}</span>
          </Button>
        </div>
      }
    />
  );

  if (loading && result === null) {
    return (
      <div className="flex w-full min-w-0 flex-col gap-6">
        {pageHeader}
        <SectionLoadingSkeleton variant="overview" rows={5} />
      </div>
    );
  }

  if (initialError && result === null) {
    return (
      <div className="flex w-full min-w-0 flex-col gap-6">
        {pageHeader}
        <LoadErrorAlert
          message={initialError}
          retryDisabled={refreshing}
          onRetry={() => void loadStatus()}
        />
      </div>
    );
  }

  if (!result) return null;

  const { status, clientRoundTripMs } = result;
  const {
    runtime,
    logs,
    cache,
    queue,
    quota,
    token_metrics: tokenMetrics,
    connection_status: conn,
    ping_latency: pingLatency,
  } = status;

  const connectedAccounts = conn.zalo_accounts.accounts.filter(
    (acc) => acc.status === "connected",
  ).length;
  const runningBots = conn.zalo_bots.bots.filter((bot) => bot.status === "running").length;
  const totalQueuedDepth =
    queue.bounded_queues.reduce(
      (sum, q) => (q.status === "available" ? sum + q.depth : sum),
      0,
    ) +
    queue.persisted_queues.approvals.pending +
    queue.persisted_queues.media_blobs.pending +
    queue.persisted_queues.media_blobs.downloading;

  const ramCache = cache.caches.find((entry) => entry.name === "media_proxy_ram");
  const ramCacheHitRateText =
    ramCache && ramCache.instrumented && ramCache.hit_rate !== null
      ? formatPercent(ramCache.hit_rate, locale)
      : st.availability.unavailable;

  const dbPingProbe = pingLatency.probes.find((p) => p.id === "database_ping");
  const dbPingText =
    dbPingProbe && dbPingProbe.status === "available" && dbPingProbe.latency_ms !== null
      ? formatMs(dbPingProbe.latency_ms, locale, st.ping.msUnit)
      : st.availability[dbPingProbe?.status ?? "unavailable"];

  const allProbes: LatencyProbeDTO[] = [
    {
      id: "client_round_trip",
      status: "available",
      latency_ms: clientRoundTripMs,
    },
    ...pingLatency.probes,
  ];

  const probeTitle = (id: string): string => {
    const map = st.ping.probeNames as Record<string, string>;
    return map[id] ?? id;
  };

  const cacheTitle = (name: string): string => {
    const map = st.cache.cacheNames as Record<string, string>;
    return map[name] ?? name;
  };

  const queueTitle = (name: string): string => {
    const map = st.queue.queueNames as Record<string, string>;
    return map[name] ?? name;
  };

  const syncModeLabel = (mode: string): string => {
    const map = st.connections.syncModes as Record<string, string>;
    return map[mode] ?? mode;
  };

  const breakerStateLabel = (state: string): string => {
    if (!state) return "—";
    const map = st.connections.breakerStates as Record<string, string>;
    return map[state] ?? state;
  };

  const archiveModeLabel = (mode: string): string => {
    const map = st.quota.archiveModes as Record<string, string>;
    return map[mode] ?? mode;
  };

  const isSingularClientCount =
    selectPluralCategory(conn.realtime_hub.active_clients, locale) === "one";

  const ramUsagePct =
    ramCache && ramCache.max_bytes > 0
      ? Math.round(clampProgress((ramCache.used_bytes / ramCache.max_bytes) * 100))
      : 0;

  const latencyChartItems: StatusLatencyDatum[] = allProbes.flatMap((probe, index) => {
    if (
      probe.status !== "available" ||
      probe.latency_ms === null ||
      !Number.isFinite(probe.latency_ms)
    ) {
      return [];
    }
    return [
      {
        key: probe.id,
        label: probeTitle(probe.id),
        latencyMs: probe.latency_ms,
        token: LATENCY_CHART_TOKENS[index % LATENCY_CHART_TOKENS.length] ?? "chart-1",
      },
    ];
  });

  return (
    <div className="flex w-full min-w-0 flex-col gap-6">
      {pageHeader}

      {refreshError ? (
        <LoadErrorAlert
          title={st.refreshErrorTitle}
          message={refreshError}
          retryDisabled={refreshing}
          onRetry={() => void loadStatus({ refresh: true })}
        />
      ) : null}

      {/* Summary KPI Strip */}
      <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
        <MetricCard
          icon={ActivityIcon}
          label={st.summary.runtimeTitle}
          badge={<AvailabilityBadge status={conn.database.status} />}
          value={interpolate(st.summary.uptimeValue, {
            duration: formatDuration(runtime.uptime_seconds, locale),
          })}
          meta={interpolate(st.summary.runtimeMeta, {
            goroutines: formatNumber(runtime.goroutines, locale),
            memory: formatFileSize(runtime.memory_alloc_bytes, locale),
            sessions: formatNumber(runtime.active_operator_sessions, locale),
          })}
        />

        <MetricCard
          icon={PlugIcon}
          label={st.summary.connectionsTitle}
          value={interpolate(st.summary.connectionsValue, {
            accounts: `${formatNumber(connectedAccounts, locale)}/${formatNumber(conn.zalo_accounts.accounts.length, locale)}`,
            bots: `${formatNumber(runningBots, locale)}/${formatNumber(conn.zalo_bots.bots.length, locale)}`,
          })}
          meta={
            isSingularClientCount
              ? interpolate(t.status.summary.connectionsMetaOne, {
                  clients: formatNumber(conn.realtime_hub.active_clients, locale),
                })
              : interpolate(t.status.summary.connectionsMeta, {
                  clients: formatNumber(conn.realtime_hub.active_clients, locale),
                })
          }
        />

        <MetricCard
          icon={LayersIcon}
          label={st.summary.queuesCacheTitle}
          value={interpolate(st.summary.queuesCacheValue, {
            depth: formatNumber(totalQueuedDepth, locale),
          })}
          meta={interpolate(st.summary.queuesCacheMeta, {
            hitRate: ramCacheHitRateText,
          })}
        />

        <MetricCard
          icon={GaugeIcon}
          label={st.summary.latencyMeteringTitle}
          value={interpolate(st.summary.latencyMeteringValue, {
            dbMs: dbPingText,
            rttMs: formatMs(clientRoundTripMs, locale, st.ping.msUnit),
          })}
          meta={interpolate(st.summary.latencyMeteringMeta, {
            state: st.availability[tokenMetrics.usage_metering.status],
          })}
        />
      </div>

      {/* 1. Connection Status */}
      <Card>
        <CardHeader>
          <CardTitle
            id="status-connections-heading"
            render={<h2 />}
            className="flex items-center gap-2"
          >
            <PlugIcon className="text-muted-foreground" aria-hidden="true" />
            <span>{st.connections.title}</span>
          </CardTitle>
          <CardDescription>{st.connections.description}</CardDescription>
        </CardHeader>
        <CardContent>
          <Tabs defaultValue="accounts">
            <TabsList>
              <TabsTrigger value="accounts">
                <SmartphoneIcon data-icon="inline-start" aria-hidden="true" />
                <span>{st.connections.tabs.accounts}</span>
                <Badge variant="secondary" className="tabular-nums">
                  {formatNumber(conn.zalo_accounts.accounts.length, locale)}
                </Badge>
              </TabsTrigger>
              <TabsTrigger value="bots">
                <BotIcon data-icon="inline-start" aria-hidden="true" />
                <span>{st.connections.tabs.bots}</span>
                <Badge variant="secondary" className="tabular-nums">
                  {formatNumber(conn.zalo_bots.bots.length, locale)}
                </Badge>
              </TabsTrigger>
              <TabsTrigger value="services">
                <ServerIcon data-icon="inline-start" aria-hidden="true" />
                <span>{st.connections.tabs.services}</span>
              </TabsTrigger>
            </TabsList>

            <TabsContent value="accounts" className="pt-4">
              {conn.zalo_accounts.status === "unavailable" ||
              conn.zalo_accounts.status === "error" ? (
                <Alert variant={conn.zalo_accounts.status === "error" ? "destructive" : "default"}>
                  <CircleAlertIcon aria-hidden="true" />
                  <AlertTitle>{st.connections.accountsUnavailableTitle}</AlertTitle>
                  <AlertDescription>
                    {resolveReason(conn.zalo_accounts.reason || "zalo_manager_unavailable")}
                  </AlertDescription>
                </Alert>
              ) : conn.zalo_accounts.accounts.length === 0 ? (
                <Empty variant="outline" size="sm">
                  <EmptyHeader>
                    <EmptyMedia variant="icon">
                      <PlugIcon aria-hidden="true" />
                    </EmptyMedia>
                    <EmptyTitle>{st.connections.noAccountsTitle}</EmptyTitle>
                    <EmptyDescription>{st.connections.noAccountsDescription}</EmptyDescription>
                  </EmptyHeader>
                </Empty>
              ) : (
                <Card variant="surface" padding="none">
                  <CardContent padding="none">
                    <Table
                      aria-label={st.connections.tabs.accounts}
                      className="density-compact"
                    >
                      <TableHeader>
                        <TableRow>
                          <TableHead>{st.connections.accountsColLabel}</TableHead>
                          <TableHead>{st.connections.accountsColStatus}</TableHead>
                          <TableHead>{st.connections.accountsColLink}</TableHead>
                          <TableHead>{st.connections.accountsColBreaker}</TableHead>
                          <TableHead>{st.connections.accountsColLastConnected}</TableHead>
                        </TableRow>
                      </TableHeader>
                      <TableBody>
                        {conn.zalo_accounts.accounts.map((acc) => (
                          <CopyableTableRow
                            key={acc.id}
                            label={acc.label}
                            copyText={`${acc.label} (${acc.status}) · ${acc.ws_connected ? st.connections.wsConnected : st.connections.wsDisconnected} · ${breakerStateLabel(acc.breaker_state)}`}
                          >
                            <TableCell>
                              <div className="flex flex-col gap-0.5">
                                <div className="flex items-center gap-2">
                                  <AccountColorDot colorTag={acc.color_tag} />
                                  <span className="font-medium">{acc.label}</span>
                                  {!acc.enabled ? (
                                    <Badge variant="muted">{st.connections.disabledTag}</Badge>
                                  ) : null}
                                </div>
                                {acc.display_name ? (
                                  <span className="text-xs text-muted-foreground">
                                    {acc.display_name}
                                  </span>
                                ) : null}
                                {acc.last_error ? (
                                  <span className="max-w-md whitespace-normal wrap-break-word text-xs text-destructive-text xl:max-w-xl">
                                    {acc.last_error}
                                  </span>
                                ) : null}
                              </div>
                            </TableCell>
                            <TableCell>
                              <AccountStatusBadge status={acc.status} />
                            </TableCell>
                            <TableCell>
                              <div className="flex flex-wrap items-center gap-1.5">
                                <Badge variant={acc.ws_connected ? "success" : "muted"}>
                                  {acc.ws_connected ? (
                                    <WifiIcon data-icon="inline-start" aria-hidden="true" />
                                  ) : (
                                    <WifiOffIcon data-icon="inline-start" aria-hidden="true" />
                                  )}
                                  <span>
                                    {acc.ws_connected
                                      ? st.connections.wsConnected
                                      : st.connections.wsDisconnected}
                                  </span>
                                </Badge>
                                <Badge variant="outline">
                                  {acc.has_proxy
                                    ? st.connections.proxyTag
                                    : st.connections.directTag}
                                </Badge>
                                <Badge variant="outline">
                                  {acc.has_session
                                    ? st.connections.sessionPresent
                                    : st.connections.sessionMissing}
                                </Badge>
                                {acc.sync_in_flight ? (
                                  <Badge variant="brand">
                                    {interpolate(st.connections.syncingState, {
                                      mode: syncModeLabel(acc.sync_mode || "sync"),
                                    })}
                                  </Badge>
                                ) : (
                                  <Badge variant="muted">{st.connections.syncIdle}</Badge>
                                )}
                              </div>
                            </TableCell>
                            <TableCell>
                              <Badge variant={acc.breaker_state === "closed" ? "outline" : "warning"}>
                                {breakerStateLabel(acc.breaker_state)}
                              </Badge>
                            </TableCell>
                            <TableCell className="whitespace-nowrap">
                              <FormattedTimestamp value={acc.last_connected_at} locale={locale} />
                            </TableCell>
                          </CopyableTableRow>
                        ))}
                      </TableBody>
                    </Table>
                  </CardContent>
                </Card>
              )}
            </TabsContent>

            <TabsContent value="bots" className="pt-4">
              {conn.zalo_bots.status === "unavailable" ||
              conn.zalo_bots.status === "error" ? (
                <Alert variant={conn.zalo_bots.status === "error" ? "destructive" : "default"}>
                  <CircleAlertIcon aria-hidden="true" />
                  <AlertTitle>{st.connections.botsUnavailableTitle}</AlertTitle>
                  <AlertDescription>
                    {resolveReason(conn.zalo_bots.reason || "bot_manager_unavailable")}
                  </AlertDescription>
                </Alert>
              ) : conn.zalo_bots.bots.length === 0 ? (
                <Empty variant="outline" size="sm">
                  <EmptyHeader>
                    <EmptyMedia variant="icon">
                      <BotIcon aria-hidden="true" />
                    </EmptyMedia>
                    <EmptyTitle>{st.connections.noBotsTitle}</EmptyTitle>
                    <EmptyDescription>{st.connections.noBotsDescription}</EmptyDescription>
                  </EmptyHeader>
                </Empty>
              ) : (
                <Card variant="surface" padding="none">
                  <CardContent padding="none">
                    <Table
                      aria-label={st.connections.tabs.bots}
                      className="density-compact"
                    >
                      <TableHeader>
                        <TableRow>
                          <TableHead>{st.connections.botsColLabel}</TableHead>
                          <TableHead>{st.connections.botsColMode}</TableHead>
                          <TableHead>{st.connections.botsColStatus}</TableHead>
                          <TableHead className="text-end">{st.connections.botsColOwners}</TableHead>
                          <TableHead>{st.connections.botsColWebhook}</TableHead>
                        </TableRow>
                      </TableHeader>
                      <TableBody>
                        {conn.zalo_bots.bots.map((bot) => (
                          <CopyableTableRow
                            key={bot.id}
                            label={bot.label}
                            copyText={`${bot.label}${bot.username ? ` (@${bot.username})` : ""} · ${bot.mode} · ${bot.status}`}
                          >
                            <TableCell>
                              <div className="flex flex-col gap-0.5">
                                <div className="flex items-center gap-2">
                                  <span className="font-medium">{bot.label}</span>
                                  {!bot.enabled ? (
                                    <Badge variant="muted">{st.connections.disabledTag}</Badge>
                                  ) : null}
                                </div>
                                {bot.username ? (
                                  <span className="font-mono text-xs text-muted-foreground">
                                    @{bot.username}
                                  </span>
                                ) : null}
                                {bot.last_error ? (
                                  <span className="max-w-md whitespace-normal wrap-break-word text-xs text-destructive-text xl:max-w-xl">
                                    {bot.last_error}
                                  </span>
                                ) : null}
                              </div>
                            </TableCell>
                            <TableCell>
                              <Badge variant="outline">
                                {bot.mode === "webhook"
                                  ? t.connections.botModeWebhook
                                  : t.connections.botModePolling}
                              </Badge>
                            </TableCell>
                            <TableCell>
                              <BotStatusBadge status={bot.status} />
                            </TableCell>
                            <TableCell className="text-end tabular-nums">
                              {formatNumber(bot.owner_count, locale)}
                            </TableCell>
                            <TableCell>
                              <Badge variant={bot.webhook_configured ? "secondary" : "muted"}>
                                {bot.webhook_configured
                                  ? st.connections.webhookConfigured
                                  : st.connections.webhookUnset}
                              </Badge>
                            </TableCell>
                          </CopyableTableRow>
                        ))}
                      </TableBody>
                    </Table>
                  </CardContent>
                </Card>
              )}
            </TabsContent>

            <TabsContent value="services" className="flex flex-col gap-4 pt-4">
              <ItemGroup className="grid gap-3 md:grid-cols-2">
                <Item variant="surface" size="sm">
                  <ItemMedia variant="icon" tone="brand">
                    <DatabaseIcon aria-hidden="true" />
                  </ItemMedia>
                  <ItemContent>
                    <ItemTitle>{st.connections.databaseTitle}</ItemTitle>
                    <ItemDescription className="line-clamp-none tabular-nums">
                      {conn.database.status === "available"
                        ? interpolate(st.connections.databaseDescription, {
                            messages: formatNumber(conn.database.message_count, locale),
                            recalled: formatNumber(conn.database.recalled_count, locale),
                            epoch: formatNumber(conn.database.write_epoch, locale),
                          })
                        : resolveReason(conn.database.reason || "database_ping_failed")}
                    </ItemDescription>
                  </ItemContent>
                  <ItemActions>
                    <AvailabilityBadge status={conn.database.status} />
                  </ItemActions>
                </Item>

                <Item variant="surface" size="sm">
                  <ItemMedia variant="icon" tone="brand">
                    <RadioIcon aria-hidden="true" />
                  </ItemMedia>
                  <ItemContent>
                    <ItemTitle>{st.connections.realtimeHubTitle}</ItemTitle>
                    <ItemDescription className="line-clamp-none tabular-nums">
                      {conn.realtime_hub.status === "available"
                        ? interpolate(st.connections.realtimeHubDescription, {
                            clients: formatNumber(conn.realtime_hub.active_clients, locale),
                            seq: formatNumber(conn.realtime_hub.latest_seq, locale),
                          })
                        : resolveReason("realtime_hub_unavailable")}
                    </ItemDescription>
                  </ItemContent>
                  <ItemActions>
                    <AvailabilityBadge status={conn.realtime_hub.status} />
                  </ItemActions>
                </Item>
              </ItemGroup>

              <Separator />

              <div className="flex flex-col gap-3">
                <h3 className="font-heading text-sm font-semibold">{st.runtimeDetails.title}</h3>
                <ItemGroup className="grid gap-2 sm:grid-cols-2 lg:grid-cols-3 2xl:grid-cols-6">
                  <Item variant="outline" size="xs">
                    <ItemContent>
                      <ItemTitle>{st.runtimeDetails.startedAt}</ItemTitle>
                      <ItemDescription>
                        <FormattedTimestamp value={runtime.started_at} locale={locale} />
                      </ItemDescription>
                    </ItemContent>
                  </Item>
                  <Item variant="outline" size="xs">
                    <ItemContent>
                      <ItemTitle>{st.runtimeDetails.goVersion}</ItemTitle>
                      <ItemDescription className="font-mono">{runtime.go_version}</ItemDescription>
                    </ItemContent>
                  </Item>
                  <Item variant="outline" size="xs">
                    <ItemContent>
                      <ItemTitle>{st.runtimeDetails.timezone}</ItemTitle>
                      <ItemDescription className="font-mono">{runtime.timezone}</ItemDescription>
                    </ItemContent>
                  </Item>
                  <Item variant="outline" size="xs">
                    <ItemContent>
                      <ItemTitle>{st.runtimeDetails.memorySys}</ItemTitle>
                      <ItemDescription className="tabular-nums">
                        {formatFileSize(runtime.memory_sys_bytes, locale)}
                      </ItemDescription>
                    </ItemContent>
                  </Item>
                  <Item variant="outline" size="xs">
                    <ItemContent>
                      <ItemTitle>{st.runtimeDetails.activeSessions}</ItemTitle>
                      <ItemDescription className="tabular-nums">
                        {formatNumber(runtime.active_operator_sessions, locale)}
                      </ItemDescription>
                    </ItemContent>
                  </Item>
                  <Item variant="outline" size="xs">
                    <ItemContent>
                      <ItemTitle>{st.runtimeDetails.snapshotTime}</ItemTitle>
                      <ItemDescription className="tabular-nums">
                        {formatMs(runtime.collected_in_ms, locale, st.ping.msUnit)}
                      </ItemDescription>
                    </ItemContent>
                  </Item>
                </ItemGroup>

                <div className="flex flex-wrap gap-2">
                  {(
                    [
                      [st.connections.cloudSyncFlag, runtime.deployment.r2_sync_configured],
                      [st.connections.cloudBlobsFlag, runtime.deployment.r2_blobs_configured],
                      [st.connections.aiGatewayFlag, runtime.deployment.ai_gateway_configured],
                      [st.connections.turnstileFlag, runtime.deployment.turnstile_enabled],
                      [st.connections.setupCodeFlag, runtime.deployment.setup_code_required],
                    ] as const
                  ).map(([flagLabel, active]) => (
                    <Badge key={flagLabel} variant={active ? "secondary" : "muted"}>
                      <span>
                        {flagLabel}:{" "}
                        {active ? st.connections.configuredBadge : st.connections.notConfiguredBadge}
                      </span>
                    </Badge>
                  ))}
                </div>
              </div>
            </TabsContent>
          </Tabs>
        </CardContent>
      </Card>

      {/* 2. Ping & Latency */}
      <Card>
        <CardHeader>
          <CardTitle
            id="status-ping-heading"
            render={<h2 />}
            className="flex items-center gap-2"
          >
            <GaugeIcon className="text-muted-foreground" aria-hidden="true" />
            <span>{st.ping.title}</span>
          </CardTitle>
          <CardDescription>{st.ping.description}</CardDescription>
        </CardHeader>
        <CardContent>
          <div
            className={
              latencyChartItems.length > 0
                ? "grid gap-4 xl:grid-cols-2 xl:items-start"
                : "flex flex-col gap-4"
            }
          >
            {latencyChartItems.length > 0 ? (
              <Card variant="surface" size="sm">
                <CardHeader>
                  <CardTitle render={<h3 />}>{st.ping.colLatency}</CardTitle>
                </CardHeader>
                <CardContent>
                  <React.Suspense fallback={<SectionLoadingSkeleton variant="chart" />}>
                    <LazyStatusLatencyChart
                      items={latencyChartItems}
                      ariaLabel={st.ping.chartAriaLabel}
                      latencyColumnLabel={st.ping.colLatency}
                      unitTemplate={st.ping.msUnit}
                    />
                  </React.Suspense>
                </CardContent>
              </Card>
            ) : null}
            <Card variant="surface" padding="none">
              <CardContent padding="none">
                <Table aria-labelledby="status-ping-heading" className="density-compact">
                  <TableHeader>
                    <TableRow>
                      <TableHead>{st.ping.colProbe}</TableHead>
                      <TableHead>{st.ping.colStatus}</TableHead>
                      <TableHead className="text-end">{st.ping.colLatency}</TableHead>
                      <TableHead>{st.ping.colNotes}</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {allProbes.map((probe) => {
                      const title = probeTitle(probe.id);
                      const latencyText =
                        probe.status === "available"
                          ? formatMs(probe.latency_ms, locale, st.ping.msUnit)
                          : "—";
                      return (
                        <CopyableTableRow
                          key={probe.id}
                          label={title}
                          copyText={`${title}: ${latencyText} (${probe.status})`}
                        >
                          <TableCell className="font-medium">{title}</TableCell>
                          <TableCell>
                            <AvailabilityBadge status={probe.status} />
                          </TableCell>
                          <TableCell className="text-end tabular-nums">{latencyText}</TableCell>
                          <TableCell className="text-muted-foreground">
                            {probe.id === "client_round_trip"
                              ? st.ping.measuredLive
                              : probe.reason
                                ? resolveReason(probe.reason)
                                : "—"}
                          </TableCell>
                        </CopyableTableRow>
                      );
                    })}
                  </TableBody>
                </Table>
              </CardContent>
            </Card>
          </div>
        </CardContent>
      </Card>

      {/* 3. Cache & Connection Pool */}
      <Card>
        <CardHeader>
          <CardTitle
            id="status-cache-heading"
            render={<h2 />}
            className="flex items-center gap-2"
          >
            <ServerIcon className="text-muted-foreground" aria-hidden="true" />
            <span>{st.cache.title}</span>
          </CardTitle>
          <CardDescription>{st.cache.description}</CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          {cache.status === "unavailable" ? (
            <Alert>
              <CircleAlertIcon aria-hidden="true" />
              <AlertTitle>{st.cache.cacheUnavailableTitle}</AlertTitle>
              <AlertDescription>
                {resolveReason(cache.reason || "manager_unavailable")}
              </AlertDescription>
            </Alert>
          ) : (
            <>
              {ramCache && ramCache.enabled && ramCache.max_bytes > 0 ? (
                <Progress
                  value={ramUsagePct}
                  variant={usageProgressVariant(ramUsagePct, { warningAt: 75, destructiveAt: 90 })}
                  aria-valuetext={`${formatFileSize(ramCache.used_bytes, locale)} / ${formatFileSize(ramCache.max_bytes, locale)} (${ramUsagePct}%)`}
                >
                  <ProgressLabel>{st.cache.ramUsageLabel}</ProgressLabel>
                  <ProgressValue>
                    {() =>
                      `${formatFileSize(ramCache.used_bytes, locale)} / ${formatFileSize(ramCache.max_bytes, locale)} (${ramUsagePct}%)`
                    }
                  </ProgressValue>
                </Progress>
              ) : null}

              <Card variant="surface" padding="none">
                <CardContent padding="none">
                  <Table aria-labelledby="status-cache-heading" className="density-compact">
                    <TableHeader>
                      <TableRow>
                        <TableHead>{st.cache.colCache}</TableHead>
                        <TableHead>{st.cache.colState}</TableHead>
                        <TableHead className="text-end">{st.cache.colEntries}</TableHead>
                        <TableHead className="text-end">{st.cache.colUsage}</TableHead>
                        <TableHead className="text-end">{st.cache.colHitsMisses}</TableHead>
                        <TableHead className="text-end">{st.cache.colHitRate}</TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {cache.caches.map((entry) => {
                        const title = cacheTitle(entry.name);
                        const usageText = entry.instrumented
                          ? entry.max_bytes > 0
                            ? `${formatFileSize(entry.used_bytes, locale)} / ${formatFileSize(entry.max_bytes, locale)}`
                            : formatFileSize(entry.used_bytes, locale)
                          : "—";
                        return (
                          <CopyableTableRow
                            key={entry.name}
                            label={title}
                            copyText={`${title}: ${entry.instrumented ? `${formatNumber(entry.entries, locale)} · ${usageText}` : st.cache.flushOnlyBadge}`}
                          >
                            <TableCell>
                              <div className="flex flex-col gap-0.5">
                                <span className="font-medium">{title}</span>
                                {entry.ttl_seconds > 0 ? (
                                  <span className="text-xs text-muted-foreground tabular-nums">
                                    {interpolate(st.cache.ttlLabel, {
                                      seconds: formatNumber(entry.ttl_seconds, locale),
                                    })}
                                  </span>
                                ) : null}
                              </div>
                            </TableCell>
                            <TableCell>
                              <div className="flex flex-wrap items-center gap-1.5">
                                <Badge variant={entry.enabled ? "success" : "muted"}>
                                  {entry.enabled ? st.cache.enabledLabel : st.cache.disabledLabel}
                                </Badge>
                                {!entry.instrumented ? (
                                  <Badge variant="muted">{st.cache.flushOnlyBadge}</Badge>
                                ) : null}
                              </div>
                            </TableCell>
                            <TableCell className="text-end tabular-nums">
                              {entry.instrumented ? formatNumber(entry.entries, locale) : "—"}
                            </TableCell>
                            <TableCell className="text-end tabular-nums">{usageText}</TableCell>
                            <TableCell className="text-end tabular-nums">
                              {entry.instrumented
                                ? `${formatNumber(entry.hits, locale)} / ${formatNumber(entry.misses, locale)}`
                                : st.cache.flushOnlyHint}
                            </TableCell>
                            <TableCell className="text-end tabular-nums">
                              {entry.instrumented && entry.hit_rate !== null
                                ? formatPercent(entry.hit_rate, locale)
                                : "—"}
                            </TableCell>
                          </CopyableTableRow>
                        );
                      })}
                    </TableBody>
                  </Table>
                </CardContent>
              </Card>
            </>
          )}

          <ItemGroup className="grid gap-3 md:grid-cols-3">
            <Item variant="surface" size="sm">
              <ItemContent>
                <ItemTitle>{st.cache.eventReplayTitle}</ItemTitle>
                <ItemDescription className="line-clamp-none tabular-nums">
                  {cache.event_replay_ring.status === "available"
                    ? interpolate(st.cache.eventReplayDetail, {
                        buffered: formatNumber(cache.event_replay_ring.buffered_count, locale),
                        capacity: formatNumber(cache.event_replay_ring.capacity, locale),
                        oldest: formatNumber(cache.event_replay_ring.oldest_seq, locale),
                        latest: formatNumber(cache.event_replay_ring.latest_seq, locale),
                      })
                    : resolveReason(cache.event_replay_ring.reason)}
                </ItemDescription>
              </ItemContent>
              <ItemActions>
                <AvailabilityBadge status={cache.event_replay_ring.status} />
              </ItemActions>
            </Item>

            <Item variant="surface" size="sm">
              <ItemContent>
                <ItemTitle>{st.cache.dbPoolTitle}</ItemTitle>
                <ItemDescription className="line-clamp-none tabular-nums">
                  {interpolate(st.cache.dbPoolDetail, {
                    open: formatNumber(cache.sqlite_pool.open_connections, locale),
                    inUse: formatNumber(cache.sqlite_pool.in_use, locale),
                    idle: formatNumber(cache.sqlite_pool.idle, locale),
                    waits: formatNumber(cache.sqlite_pool.wait_count, locale),
                    waitMs: formatNumber(cache.sqlite_pool.wait_duration_ms, locale),
                  })}
                </ItemDescription>
              </ItemContent>
            </Item>

            <Item variant="surface" size="sm">
              <ItemContent>
                <ItemTitle>{st.cache.hotCacheTitle}</ItemTitle>
                <ItemDescription className="line-clamp-none tabular-nums">
                  {cache.local_hot_cache.status === "available" &&
                  cache.local_hot_cache.bytes !== null
                    ? formatFileSize(cache.local_hot_cache.bytes, locale)
                    : resolveReason(
                        cache.local_hot_cache.reason || "storage_service_unavailable",
                      )}
                </ItemDescription>
              </ItemContent>
              <ItemActions>
                <AvailabilityBadge status={cache.local_hot_cache.status} />
              </ItemActions>
            </Item>
          </ItemGroup>
        </CardContent>
      </Card>

      {/* 4. Queues & Background Workers */}
      <Card>
        <CardHeader>
          <CardTitle
            id="status-queue-heading"
            render={<h2 />}
            className="flex items-center gap-2"
          >
            <LayersIcon className="text-muted-foreground" aria-hidden="true" />
            <span>{st.queue.title}</span>
          </CardTitle>
          <CardDescription>{st.queue.description}</CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          {queue.status === "error" || queue.status === "unavailable" ? (
            <Alert variant={queue.status === "error" ? "destructive" : "default"}>
              <CircleAlertIcon aria-hidden="true" />
              <AlertTitle>{t.common.errorTitle}</AlertTitle>
              <AlertDescription>
                {resolveReason(queue.reason || "manager_unavailable")}
              </AlertDescription>
            </Alert>
          ) : null}
          <Card variant="surface" padding="none">
            <CardContent padding="none">
              <Table aria-labelledby="status-queue-heading" className="density-compact">
                <TableHeader>
                  <TableRow>
                    <TableHead>{st.queue.colQueue}</TableHead>
                    <TableHead>{st.queue.colStatus}</TableHead>
                    <TableHead>{st.queue.colDepth}</TableHead>
                    <TableHead className="text-end">{st.queue.colWorkers}</TableHead>
                    <TableHead>{st.queue.colNotes}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {queue.bounded_queues.map((q) => {
                    const hasCapacity =
                      q.status === "available" && q.capacity !== null && q.capacity > 0;
                    const pct =
                      hasCapacity && q.capacity
                        ? Math.round(clampProgress((q.depth / q.capacity) * 100))
                        : 0;
                    const barVariant = usageProgressVariant(pct, {
                      warningAt: 60,
                      destructiveAt: 85,
                    });
                    const title = queueTitle(q.name);
                    return (
                      <CopyableTableRow
                        key={q.name}
                        label={title}
                        copyText={`${title}: ${formatNumber(q.depth, locale)}${q.capacity !== null ? ` / ${formatNumber(q.capacity, locale)}` : ""} (${q.status})`}
                      >
                        <TableCell className="font-medium">{title}</TableCell>
                        <TableCell>
                          <AvailabilityBadge status={q.status} />
                        </TableCell>
                        <TableCell>
                          {hasCapacity && q.capacity !== null ? (
                            <Progress
                              value={pct}
                              size="sm"
                              variant={barVariant}
                              aria-label={title}
                              aria-valuetext={`${formatNumber(q.depth, locale)} / ${formatNumber(q.capacity, locale)}`}
                              className="min-w-36"
                            >
                              <ProgressValue>
                                {() =>
                                  `${formatNumber(q.depth, locale)} / ${formatNumber(q.capacity ?? 0, locale)}`
                                }
                              </ProgressValue>
                            </Progress>
                          ) : q.status === "available" ? (
                            <div className="flex items-center gap-2 tabular-nums">
                              <span>{formatNumber(q.depth, locale)}</span>
                              {q.capacity === null ? (
                                <Badge variant="muted">{st.queue.unboundedCapacity}</Badge>
                              ) : null}
                            </div>
                          ) : (
                            <span className="text-muted-foreground">—</span>
                          )}
                        </TableCell>
                        <TableCell className="text-end tabular-nums">
                          {q.status !== "available" ? (
                            <span className="text-muted-foreground">—</span>
                          ) : q.name === "ai_coalescer" || q.name === "ai_recall_notify" ? (
                            <span className="text-muted-foreground">{st.queue.timerDriven}</span>
                          ) : q.workers === 0 && q.in_flight === null ? (
                            <span className="text-muted-foreground">—</span>
                          ) : (
                            <div className="inline-flex items-center gap-1.5">
                              <span>{formatNumber(q.workers, locale)}</span>
                              {q.in_flight !== null ? (
                                <Badge variant="outline">
                                  {interpolate(st.queue.inFlightLabel, {
                                    count: formatNumber(q.in_flight, locale),
                                  })}
                                </Badge>
                              ) : null}
                            </div>
                          )}
                        </TableCell>
                        <TableCell className="text-muted-foreground">
                          {q.reason ? resolveReason(q.reason) : q.note ? resolveReason(q.note) : "—"}
                        </TableCell>
                      </CopyableTableRow>
                    );
                  })}
                </TableBody>
              </Table>
            </CardContent>
          </Card>

          <ItemGroup className="grid gap-3 md:grid-cols-3">
            <Item variant="surface" size="sm">
              <ItemContent>
                <ItemTitle>{st.queue.persistedApprovalsTitle}</ItemTitle>
                <ItemDescription className="line-clamp-none tabular-nums">
                  {interpolate(st.queue.persistedApprovalsDetail, {
                    pending: formatNumber(queue.persisted_queues.approvals.pending, locale),
                    approved: formatNumber(queue.persisted_queues.approvals.approved, locale),
                    rejected: formatNumber(queue.persisted_queues.approvals.rejected, locale),
                    expired: formatNumber(queue.persisted_queues.approvals.expired, locale),
                    failed: formatNumber(queue.persisted_queues.approvals.failed, locale),
                  })}
                </ItemDescription>
              </ItemContent>
            </Item>

            <Item variant="surface" size="sm">
              <ItemContent>
                <ItemTitle>{st.queue.persistedTasksTitle}</ItemTitle>
                <ItemDescription className="line-clamp-none tabular-nums">
                  {interpolate(st.queue.persistedTasksDetail, {
                    newCount: formatNumber(queue.persisted_queues.tasks.new, locale),
                    inProgress: formatNumber(queue.persisted_queues.tasks.in_progress, locale),
                    waiting: formatNumber(queue.persisted_queues.tasks.waiting, locale),
                    overdue: formatNumber(queue.persisted_queues.tasks.overdue, locale),
                    confirmations: formatNumber(
                      queue.persisted_queues.tasks.pending_confirmations,
                      locale,
                    ),
                  })}
                </ItemDescription>
              </ItemContent>
            </Item>

            <Item variant="surface" size="sm">
              <ItemContent>
                <ItemTitle>{st.queue.persistedMediaTitle}</ItemTitle>
                <ItemDescription className="line-clamp-none tabular-nums">
                  {interpolate(st.queue.persistedMediaDetail, {
                    pending: formatNumber(queue.persisted_queues.media_blobs.pending, locale),
                    downloading: formatNumber(
                      queue.persisted_queues.media_blobs.downloading,
                      locale,
                    ),
                    stored: formatNumber(queue.persisted_queues.media_blobs.stored, locale),
                    failed: formatNumber(queue.persisted_queues.media_blobs.failed, locale),
                    tooLarge: formatNumber(queue.persisted_queues.media_blobs.too_large, locale),
                  })}
                </ItemDescription>
              </ItemContent>
            </Item>
          </ItemGroup>
        </CardContent>
      </Card>

      {/* 5. Quotas & Rate Limits */}
      <Card>
        <CardHeader>
          <CardTitle
            id="status-quota-heading"
            render={<h2 />}
            className="flex items-center gap-2"
          >
            <HardDriveIcon className="text-muted-foreground" aria-hidden="true" />
            <span>{st.quota.title}</span>
          </CardTitle>
          <CardDescription>{st.quota.description}</CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-5">
          <Alert>
            <ShieldAlertIcon aria-hidden="true" />
            <AlertTitle>{st.quota.aiQuotaUnavailableTitle}</AlertTitle>
            <AlertDescription>{st.quota.aiQuotaUnavailableBody}</AlertDescription>
          </Alert>

          <div className="grid gap-4 md:grid-cols-2">
            <Card variant="surface" size="sm">
              <CardHeader>
                <CardTitle render={<h3 />}>{st.quota.mediaStorageLabel}</CardTitle>
                <CardAction>
                  <AvailabilityBadge status={quota.media_storage.status} />
                </CardAction>
              </CardHeader>
              <CardContent className="flex flex-col gap-3">
                {quota.media_storage.status === "available" ? (
                  <>
                    <Progress
                      value={Math.round(clampProgress(quota.media_storage.utilization_pct))}
                      aria-label={st.quota.mediaStorageLabel}
                      aria-valuetext={`${formatFileSize(quota.media_storage.used_bytes, locale)} / ${formatFileSize(quota.media_storage.quota_bytes, locale)}`}
                      variant={usageProgressVariant(quota.media_storage.utilization_pct, {
                        warningAt: quota.media_storage.low_watermark_pct,
                        destructiveAt: quota.media_storage.high_watermark_pct,
                      })}
                    >
                      <ProgressValue>
                        {() =>
                          `${formatFileSize(quota.media_storage.used_bytes, locale)} / ${formatFileSize(quota.media_storage.quota_bytes, locale)} (${Math.round(clampProgress(quota.media_storage.utilization_pct))}%)`
                        }
                      </ProgressValue>
                    </Progress>
                    <p className="text-xs text-muted-foreground tabular-nums">
                      {interpolate(st.quota.mediaWatermarkMeta, {
                        low: formatNumber(quota.media_storage.low_watermark_pct, locale),
                        high: formatNumber(quota.media_storage.high_watermark_pct, locale),
                        mode: quota.media_storage.archive_enabled
                          ? archiveModeLabel(quota.media_storage.archive_mode)
                          : st.quota.archiveDisabled,
                      })}
                    </p>
                  </>
                ) : (
                  <p className="text-xs text-muted-foreground">
                    {resolveReason(
                      quota.media_storage.reason || "storage_service_unavailable",
                    )}
                  </p>
                )}
              </CardContent>
            </Card>

            <Card variant="surface" size="sm">
              <CardHeader>
                <CardTitle render={<h3 />}>{st.quota.r2SnapshotLabel}</CardTitle>
                <CardAction>
                  <AvailabilityBadge status={quota.r2_snapshot.status} />
                </CardAction>
              </CardHeader>
              <CardContent className="flex flex-col gap-3">
                {quota.r2_snapshot.status === "available" ||
                quota.r2_snapshot.status === "unconfigured" ? (
                  <>
                    <Progress
                      value={Math.round(clampProgress(quota.r2_snapshot.utilization_pct))}
                      aria-label={st.quota.r2SnapshotLabel}
                      aria-valuetext={`${formatFileSize(quota.r2_snapshot.db_bytes, locale)} / ${formatFileSize(quota.r2_snapshot.limit_bytes, locale)}`}
                      variant={
                        quota.r2_snapshot.status === "unconfigured"
                          ? "muted"
                          : usageProgressVariant(quota.r2_snapshot.utilization_pct, {
                              warningAt: 85,
                              destructiveAt: 95,
                            })
                      }
                    >
                      <ProgressValue>
                        {() =>
                          `${formatFileSize(quota.r2_snapshot.db_bytes, locale)} / ${formatFileSize(quota.r2_snapshot.limit_bytes, locale)} (${Math.round(clampProgress(quota.r2_snapshot.utilization_pct))}%)`
                        }
                      </ProgressValue>
                    </Progress>
                    <p className="text-xs text-muted-foreground">
                      {quota.r2_snapshot.status === "unconfigured"
                        ? resolveReason(quota.r2_snapshot.reason || "r2_sync_url_not_configured")
                        : interpolate(st.quota.r2SnapshotMeta, {
                            used: formatFileSize(quota.r2_snapshot.db_bytes, locale),
                            limit: formatFileSize(quota.r2_snapshot.limit_bytes, locale),
                          })}
                    </p>
                  </>
                ) : (
                  <p className="text-xs text-muted-foreground">
                    {resolveReason(quota.r2_snapshot.reason || "storage_service_unavailable")}
                  </p>
                )}
              </CardContent>
            </Card>
          </div>

          <div className="grid gap-6 2xl:grid-cols-2 2xl:items-start">
          <div className="flex min-w-0 flex-col gap-3">
            <h3 className="font-heading text-sm font-semibold">{st.quota.antibanHeading}</h3>
            {quota.zalo_antiban_hourly.status === "unavailable" ||
            quota.zalo_antiban_hourly.status === "error" ? (
              <Alert
                variant={quota.zalo_antiban_hourly.status === "error" ? "destructive" : "default"}
              >
                <CircleAlertIcon aria-hidden="true" />
                <AlertTitle>{st.quota.antibanHeading}</AlertTitle>
                <AlertDescription>
                  {resolveReason(quota.zalo_antiban_hourly.reason || "zalo_manager_unavailable")}
                </AlertDescription>
              </Alert>
            ) : quota.zalo_antiban_hourly.accounts.length === 0 ? (
              <Empty variant="outline" size="sm">
                <EmptyHeader>
                  <EmptyMedia variant="icon">
                    <PlugIcon aria-hidden="true" />
                  </EmptyMedia>
                  <EmptyTitle>{st.connections.noAccountsTitle}</EmptyTitle>
                  <EmptyDescription>{st.connections.noAccountsDescription}</EmptyDescription>
                </EmptyHeader>
              </Empty>
            ) : (
              <Card variant="surface" padding="none">
                <CardContent padding="none">
                  <Table aria-label={st.quota.antibanHeading} className="density-compact">
                    <TableHeader>
                      <TableRow>
                        <TableHead>{st.quota.colAccount}</TableHead>
                        <TableHead className="text-end">{st.quota.colWritesHour}</TableHead>
                        <TableHead className="text-end">{st.quota.colDestructiveHour}</TableHead>
                        <TableHead className="text-end">{st.quota.colTokens}</TableHead>
                        <TableHead>{st.quota.colBreaker}</TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {quota.zalo_antiban_hourly.accounts.map((item) => (
                        <CopyableTableRow
                          key={item.account_id}
                          label={item.label}
                          copyText={`${item.label}: ${item.writes_last_hour}/${item.max_writes_per_hour} · ${breakerStateLabel(item.breaker_state)}`}
                        >
                          <TableCell className="font-medium">{item.label}</TableCell>
                          <TableCell className="text-end tabular-nums">
                            {formatNumber(item.writes_last_hour, locale)} /{" "}
                            {formatNumber(item.max_writes_per_hour, locale)}
                          </TableCell>
                          <TableCell className="text-end tabular-nums">
                            {formatNumber(item.destructive_last_hour, locale)} /{" "}
                            {formatNumber(item.max_destructive_per_hour, locale)}
                          </TableCell>
                          <TableCell className="text-end tabular-nums">
                            {formatNumber(Math.round(item.bucket_tokens * 10) / 10, locale)} /{" "}
                            {formatNumber(item.bucket_capacity, locale)}
                          </TableCell>
                          <TableCell>
                            <Badge
                              variant={item.breaker_state === "closed" ? "outline" : "warning"}
                            >
                              {breakerStateLabel(item.breaker_state)}
                            </Badge>
                          </TableCell>
                        </CopyableTableRow>
                      ))}
                    </TableBody>
                  </Table>
                </CardContent>
              </Card>
            )}
          </div>

          <div className="flex min-w-0 flex-col gap-3">
            <h3 className="font-heading text-sm font-semibold">{st.quota.botMonthlyHeading}</h3>
            {quota.zalobot_monthly.status === "unavailable" ||
            quota.zalobot_monthly.status === "error" ? (
              <Alert
                variant={quota.zalobot_monthly.status === "error" ? "destructive" : "default"}
              >
                <CircleAlertIcon aria-hidden="true" />
                <AlertTitle>{st.quota.botMonthlyHeading}</AlertTitle>
                <AlertDescription>
                  {resolveReason(quota.zalobot_monthly.reason || "bot_manager_unavailable")}
                </AlertDescription>
              </Alert>
            ) : quota.zalobot_monthly.bots.length === 0 ? (
              <Empty variant="outline" size="sm">
                <EmptyHeader>
                  <EmptyMedia variant="icon">
                    <BotIcon aria-hidden="true" />
                  </EmptyMedia>
                  <EmptyTitle>{st.connections.noBotsTitle}</EmptyTitle>
                  <EmptyDescription>{st.connections.noBotsDescription}</EmptyDescription>
                </EmptyHeader>
              </Empty>
            ) : (
              <Card variant="surface" padding="none">
                <CardContent padding="none">
                  <Table aria-label={st.quota.botMonthlyHeading} className="density-compact">
                    <TableHeader>
                      <TableRow>
                        <TableHead>{st.quota.colBot}</TableHead>
                        <TableHead>{st.quota.colMonth}</TableHead>
                        <TableHead className="text-end">{st.quota.colSent}</TableHead>
                        <TableHead>{st.quota.colLimit}</TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {quota.zalobot_monthly.bots.map((bot) => (
                        <CopyableTableRow
                          key={bot.bot_id}
                          label={bot.label}
                          copyText={`${bot.label} (${bot.quota_month || "—"}): ${formatNumber(bot.monthly_sent_count, locale)}`}
                        >
                          <TableCell className="font-medium">{bot.label}</TableCell>
                          <TableCell className="font-mono tabular-nums">
                            {bot.quota_month || "—"}
                          </TableCell>
                          <TableCell className="text-end tabular-nums">
                            {formatNumber(bot.monthly_sent_count, locale)}
                          </TableCell>
                          <TableCell className="text-muted-foreground">
                            {bot.limit !== null
                              ? formatNumber(bot.limit, locale)
                              : st.quota.noFixedLimit}
                          </TableCell>
                        </CopyableTableRow>
                      ))}
                    </TableBody>
                  </Table>
                </CardContent>
              </Card>
            )}
          </div>
          </div>
        </CardContent>
      </Card>

      {/* 6. Token Metrics & Index */}
      <Card>
        <CardHeader>
          <CardTitle
            id="status-tokens-heading"
            render={<h2 />}
            className="flex items-center gap-2"
          >
            <CpuIcon className="text-muted-foreground" aria-hidden="true" />
            <span>{st.tokenMetrics.title}</span>
          </CardTitle>
          <CardDescription>{st.tokenMetrics.description}</CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          {tokenMetrics.status === "error" ? (
            <Alert variant="destructive">
              <CircleAlertIcon aria-hidden="true" />
              <AlertTitle>{t.common.errorTitle}</AlertTitle>
              <AlertDescription>
                {resolveReason(tokenMetrics.reason) || t.common.errorGeneric}
              </AlertDescription>
            </Alert>
          ) : null}
          <Alert>
            <SparklesIcon aria-hidden="true" />
            <AlertTitle>{st.tokenMetrics.meteringUnavailableTitle}</AlertTitle>
            <AlertDescription>{st.tokenMetrics.meteringUnavailableBody}</AlertDescription>
          </Alert>

          {tokenMetrics.configured_providers.length === 0 ? (
            <Empty variant="outline" size="sm">
              <EmptyHeader>
                <EmptyMedia variant="icon">
                  <CpuIcon aria-hidden="true" />
                </EmptyMedia>
                <EmptyTitle>{st.tokenMetrics.noProvidersTitle}</EmptyTitle>
                <EmptyDescription>{st.tokenMetrics.noProvidersDescription}</EmptyDescription>
              </EmptyHeader>
            </Empty>
          ) : (
            <Card variant="surface" padding="none">
              <CardContent padding="none">
                <Table aria-labelledby="status-tokens-heading" className="density-compact">
                  <TableHeader>
                    <TableRow>
                      <TableHead>{st.tokenMetrics.colProvider}</TableHead>
                      <TableHead>{st.tokenMetrics.colType}</TableHead>
                      <TableHead>{st.tokenMetrics.colModels}</TableHead>
                      <TableHead>{st.tokenMetrics.colKey}</TableHead>
                      <TableHead>{st.tokenMetrics.colState}</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {tokenMetrics.configured_providers.map((provider) => {
                      const modelsSummary = [
                        provider.triage_model,
                        provider.reasoner_model,
                        provider.embedding_model,
                      ]
                        .filter(Boolean)
                        .join(", ");
                      return (
                        <CopyableTableRow
                          key={provider.id}
                          label={provider.display_name}
                          copyText={`${provider.display_name} (${provider.provider_type})${modelsSummary ? ` · ${modelsSummary}` : ""}`}
                        >
                          <TableCell>
                            <div className="flex items-center gap-2">
                              <span className="font-medium">{provider.display_name}</span>
                              {provider.is_default ? (
                                <Badge variant="brand">{st.tokenMetrics.defaultTag}</Badge>
                              ) : null}
                            </div>
                          </TableCell>
                          <TableCell>
                            <Badge variant="outline">
                              {t.settings.providerTypes[
                                provider.provider_type as keyof typeof t.settings.providerTypes
                              ] ?? provider.provider_type}
                            </Badge>
                          </TableCell>
                          <TableCell>
                            <div className="flex flex-wrap gap-1 font-mono text-xs">
                              {provider.triage_model ? (
                                <Badge variant="secondary">
                                  {t.settings.modelFastShort}: {provider.triage_model}
                                </Badge>
                              ) : null}
                              {provider.reasoner_model ? (
                                <Badge variant="secondary">
                                  {t.settings.modelMainShort}: {provider.reasoner_model}
                                </Badge>
                              ) : null}
                              {provider.embedding_model ? (
                                <Badge variant="outline">
                                  {t.settings.modelEmbedShort}: {provider.embedding_model}
                                </Badge>
                              ) : null}
                            </div>
                          </TableCell>
                          <TableCell>
                            <Badge variant={provider.has_api_key ? "secondary" : "muted"}>
                              {provider.has_api_key
                                ? t.settings.apiKeyConfiguredBadge
                                : t.settings.apiKeyMissingBadge}
                            </Badge>
                          </TableCell>
                          <TableCell>
                            <Badge variant={provider.enabled ? "success" : "muted"}>
                              {provider.enabled ? t.settings.enabledLabel : t.settings.disabledLabel}
                            </Badge>
                          </TableCell>
                        </CopyableTableRow>
                      );
                    })}
                  </TableBody>
                </Table>
              </CardContent>
            </Card>
          )}

          <ItemGroup>
            <Item variant="surface" size="sm">
              <ItemMedia variant="icon" tone="brand">
                <DatabaseIcon aria-hidden="true" />
              </ItemMedia>
              <ItemContent>
                <ItemTitle>{st.tokenMetrics.vectorIndexTitle}</ItemTitle>
                <ItemDescription className="line-clamp-none tabular-nums">
                  {interpolate(st.tokenMetrics.vectorIndexDetail, {
                    messages: formatNumber(tokenMetrics.vector_index.message_vectors, locale),
                    kbVectors: formatNumber(tokenMetrics.vector_index.kb_vectors, locale),
                    kbDocs: formatNumber(tokenMetrics.vector_index.kb_documents, locale),
                  })}
                </ItemDescription>
              </ItemContent>
            </Item>
          </ItemGroup>
        </CardContent>
      </Card>

      {/* 7. Logs & Operational History */}
      <Card>
        <CardHeader>
          <CardTitle
            id="status-logs-heading"
            render={<h2 />}
            className="flex items-center gap-2"
          >
            <ScrollTextIcon className="text-muted-foreground" aria-hidden="true" />
            <span>{st.logs.title}</span>
          </CardTitle>
          <CardDescription>{st.logs.description}</CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          <Card variant="surface" size="sm">
            <CardContent>
              <FieldGroup className="gap-4 lg:flex-row lg:items-center lg:justify-between">
                <Field
                  orientation="horizontal"
                  data-disabled={debugLoading || debugSaving || debugState.env_forced ? "true" : undefined}
                  className="items-start justify-between gap-4 lg:flex-1"
                >
                  <FieldContent>
                    <div className="flex flex-wrap items-center gap-2">
                      <FieldLabel htmlFor="status-debug-toggle">
                        {st.logs.debug.toggleLabel}
                      </FieldLabel>
                      {debugState.env_forced ? (
                        <Badge variant="brand">{st.logs.debug.envForcedBadge}</Badge>
                      ) : debugState.enabled ? (
                        <Badge variant="success">{st.logs.debug.enabledBadge}</Badge>
                      ) : (
                        <Badge variant="muted">{st.logs.debug.disabledBadge}</Badge>
                      )}
                      {debugState.enabled || debugEntries.length > 0 ? (
                        <Badge variant="secondary" className="tabular-nums">
                          {interpolate(st.logs.debug.bufferedCount, {
                            count: formatNumber(
                              debugEntries.length > 0 ? debugEntries.length : debugState.buffered_count,
                              locale,
                            ),
                          })}
                        </Badge>
                      ) : null}
                      {debugState.enabled && !debugState.env_forced && countdownSec > 0 ? (
                        <Badge variant="outline" className="font-mono tabular-nums">
                          {interpolate(st.logs.debug.remainingLabel, {
                            time: formatCountdownMMSS(countdownSec),
                          })}
                        </Badge>
                      ) : null}
                    </div>
                    <FieldDescription>
                      {debugState.env_forced
                        ? st.logs.debug.envForcedHint
                        : st.logs.debug.toggleDescription}
                    </FieldDescription>
                  </FieldContent>
                  <Switch
                    id="status-debug-toggle"
                    checked={debugState.enabled}
                    disabled={debugLoading || debugSaving || debugState.env_forced}
                    onCheckedChange={(checked) => void handleToggleDebug(checked)}
                  />
                </Field>

                <Field
                  data-disabled={
                    debugLoading || debugSaving || debugState.env_forced || debugState.enabled
                      ? "true"
                      : undefined
                  }
                  className="shrink-0 sm:w-48"
                >
                  <FieldLabel htmlFor="status-debug-duration">
                    {st.logs.debug.durationLabel}
                  </FieldLabel>
                  <Select<string>
                    items={debugDurationItems}
                    value={debugDuration}
                    disabled={
                      debugLoading || debugSaving || debugState.env_forced || debugState.enabled
                    }
                    onValueChange={(val) => {
                      if (val === "15" || val === "30" || val === "60") {
                        setDebugDuration(val);
                      }
                    }}
                  >
                    <SelectTrigger id="status-debug-duration" size="sm" className="w-full">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        {debugDurationItems.map((item) => (
                          <SelectItem key={item.value} value={item.value}>
                            {item.label}
                          </SelectItem>
                        ))}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </Field>
              </FieldGroup>
            </CardContent>
          </Card>

          <Tabs<LogsTab> value={logsTab} onValueChange={handleLogsTabChange}>
            <TabsList>
              <TabsTrigger value="audit">
                <ScrollTextIcon data-icon="inline-start" aria-hidden="true" />
                <span>{st.logs.tabs.audit}</span>
                <Badge variant="secondary" className="tabular-nums">
                  {formatNumber(logs.audit_logs.total_count, locale)}
                </Badge>
              </TabsTrigger>
              <TabsTrigger value="cleanup">
                <EraserIcon data-icon="inline-start" aria-hidden="true" />
                <span>{st.logs.tabs.cleanup}</span>
                <Badge variant="secondary" className="tabular-nums">
                  {formatNumber(logs.cleanup_runs.recent.length, locale)}
                </Badge>
              </TabsTrigger>
              <TabsTrigger value="debug">
                <TerminalIcon data-icon="inline-start" aria-hidden="true" />
                <span>{st.logs.tabs.debug}</span>
                <Badge variant="secondary" className="tabular-nums">
                  {formatNumber(debugEntries.length, locale)}
                </Badge>
              </TabsTrigger>
            </TabsList>

            <TabsContent value="audit" className="pt-4">
              {logs.audit_logs.status === "error" ? (
                <Alert variant="destructive">
                  <CircleAlertIcon aria-hidden="true" />
                  <AlertTitle>{t.common.errorTitle}</AlertTitle>
                  <AlertDescription>
                    {resolveReason(logs.audit_logs.reason) || t.common.errorGeneric}
                  </AlertDescription>
                </Alert>
              ) : (
                <AuditLogsTable
                  entries={logs.audit_logs.recent}
                  ariaLabel={st.logs.auditTableLabel}
                  cardVariant="surface"
                  emptyVariant="outline"
                  emptySize="sm"
                />
              )}
            </TabsContent>

            <TabsContent value="cleanup" className="pt-4">
              {logs.cleanup_runs.status === "unavailable" ||
              logs.cleanup_runs.status === "error" ? (
                <Alert variant={logs.cleanup_runs.status === "error" ? "destructive" : "default"}>
                  <CircleAlertIcon aria-hidden="true" />
                  <AlertTitle>{st.logs.tabs.cleanup}</AlertTitle>
                  <AlertDescription>
                    {resolveReason(
                      logs.cleanup_runs.reason || "storage_service_unavailable",
                    )}
                  </AlertDescription>
                </Alert>
              ) : (
                <CleanupRunsTable
                  runs={logs.cleanup_runs.recent}
                  ariaLabel={st.logs.cleanupTableLabel}
                  cardVariant="surface"
                  emptyVariant="outline"
                  emptySize="sm"
                />
              )}
            </TabsContent>

            <TabsContent value="debug" className="flex flex-col gap-4 pt-4">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex flex-wrap items-center gap-2">
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    disabled={debugLogsLoading || debugClearing}
                    onClick={() => void loadDebug()}
                  >
                    {debugLogsLoading ? (
                      <Spinner data-icon="inline-start" />
                    ) : (
                      <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
                    )}
                    <span>{st.logs.debug.refreshAction}</span>
                  </Button>
                  <CopyButton
                    value={debugEntriesJson}
                    label={st.logs.debug.copyAction}
                    iconOnly={false}
                    variant="outline"
                    size="sm"
                    disabled={debugEntries.length === 0}
                  />
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    disabled={debugClearing || debugEntries.length === 0}
                    onClick={() => void handleClearDebugLogs()}
                  >
                    {debugClearing ? (
                      <Spinner data-icon="inline-start" />
                    ) : (
                      <EraserIcon data-icon="inline-start" aria-hidden="true" />
                    )}
                    <span>{st.logs.debug.clearAction}</span>
                  </Button>
                </div>
              </div>

              {debugLogsError ? (
                <Alert variant="destructive">
                  <CircleAlertIcon aria-hidden="true" />
                  <AlertTitle>{t.common.errorTitle}</AlertTitle>
                  <AlertDescription>{debugLogsError}</AlertDescription>
                </Alert>
              ) : null}

              {debugEntries.length === 0 ? (
                <Empty variant="outline" size="sm">
                  <EmptyHeader>
                    <EmptyMedia variant="icon">
                      <TerminalIcon aria-hidden="true" />
                    </EmptyMedia>
                    <EmptyTitle>
                      {debugState.enabled
                        ? st.logs.debug.emptyActiveTitle
                        : st.logs.debug.emptyDisabledTitle}
                    </EmptyTitle>
                    <EmptyDescription>
                      {debugState.enabled
                        ? st.logs.debug.emptyActiveDescription
                        : st.logs.debug.emptyDisabledDescription}
                    </EmptyDescription>
                  </EmptyHeader>
                </Empty>
              ) : (
                <HighlightedCodeBlock
                  code={debugEntriesJson}
                  language="json"
                  title={st.logs.debug.tableLabel}
                  titleIcon={<TerminalIcon aria-hidden="true" />}
                  contentClassName="max-h-96"
                />
              )}
            </TabsContent>
          </Tabs>
        </CardContent>
      </Card>
    </div>
  );
}
