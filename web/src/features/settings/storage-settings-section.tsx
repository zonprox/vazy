import * as React from "react";
import { cn } from "cn";
import {
  CalendarClockIcon,
  CopyIcon,
  DatabaseIcon,
  EraserIcon,
  EyeIcon,
  HardDriveIcon,
  HistoryIcon,
  RefreshCwIcon,
  SaveIcon,
  TrashIcon,
  TriangleAlertIcon,
} from "lucide-react";
import { ConfirmAlertDialog } from "@/components/confirm-alert-dialog";
import { useCopyToClipboard } from "@/components/copy-button";
import { FloatingActionBar } from "@/components/floating-action-bar";
import { ListPagination } from "@/components/list-pagination";
import { LoadErrorAlert } from "@/components/load-error-alert";
import { SectionLoadingSkeleton } from "@/components/loading-state";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { ButtonGroup } from "@/components/ui/button-group";
import type { ChartColorToken } from "@/components/ui/chart";
import {
  Card,
  CardAction,
  CardContent,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import {
  ContextMenu,
  ContextMenuContent,
  ContextMenuGroup,
  ContextMenuItem,
  ContextMenuLabel,
  ContextMenuSeparator,
  ContextMenuTrigger,
} from "@/components/ui/context-menu";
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
  FieldLegend,
  FieldSet,
} from "@/components/ui/field";
import { Progress } from "@/components/ui/progress";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Separator } from "@/components/ui/separator";
import { Skeleton } from "@/components/ui/skeleton";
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
import { toast } from "@/components/ui/toast";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { interpolate, useI18n } from "@/i18n/context";
import {
  formatDateTime,
  formatFileSize,
  formatNumber,
  formatPercent,
  toIsoDateTime,
} from "@/i18n/formatters";
import {
  api,
  type AntiRecallSettingsDTO,
  type CleanupCategory,
  type CleanupResultDTO,
  type CleanupTrigger,
  type MediaArchiveMode,
  type StorageSettingsDTO,
  type StorageStatsDTO,
} from "@/lib/api";
import { useWorkspace } from "@/lib/workspace-context";
import type { StorageBreakdownDatum } from "./storage-breakdown-chart";

const LazyStorageBreakdownChart = React.lazy(() => import("./storage-breakdown-chart"));

type SelectOption = { value: string; label: string };

const CLEANUP_CATEGORY_KEYS: readonly Exclude<CleanupCategory, "all" | "ram_cache">[] = [
  "images",
  "videos",
  "voices",
  "files",
  "stickers",
  "thumbs",
  "orphans",
  "system_logs",
  "deleted_messages",
  "old_messages",
];

const OVERVIEW_CATEGORY_KEYS = [
  "images",
  "videos",
  "voices",
  "files",
  "stickers",
  "thumbs",
  "recalled_pinned",
] as const;

const OVERVIEW_CATEGORY_TOKEN: Record<
  (typeof OVERVIEW_CATEGORY_KEYS)[number],
  ChartColorToken
> = {
  images: "chart-1",
  videos: "chart-4",
  voices: "chart-2",
  files: "chart-3",
  stickers: "chart-5",
  thumbs: "muted",
  recalled_pinned: "brand",
};

const OVERVIEW_CATEGORY_DOT_CLASS: Record<(typeof OVERVIEW_CATEGORY_KEYS)[number], string> = {
  images: "bg-chart-1",
  videos: "bg-chart-4",
  voices: "bg-chart-2",
  files: "bg-chart-3",
  stickers: "bg-chart-5",
  thumbs: "bg-muted-foreground",
  recalled_pinned: "bg-brand",
};

const OVERVIEW_CATEGORY_PROGRESS_VARIANT: Record<
  (typeof OVERVIEW_CATEGORY_KEYS)[number],
  React.ComponentProps<typeof Progress>["variant"]
> = {
  images: "chart-1",
  videos: "chart-4",
  voices: "chart-2",
  files: "chart-3",
  stickers: "chart-5",
  thumbs: "muted",
  recalled_pinned: "brand",
};

const RAM_LIMIT_PRESETS = [16, 32, 48, 64, 128, 256];
const RAM_TTL_PRESETS = [5, 10, 15, 30, 60];
const QUOTA_MB_PRESETS = [512, 1024, 2048, 5120, 10240, 20480, 51200];
const MAX_IMAGE_PRESETS = [5, 10, 15, 25, 50];
const MAX_VOICE_PRESETS = [5, 10, 16, 32, 50];
const MAX_VIDEO_PRESETS = [10, 25, 50, 100, 250, 500];
const MAX_FILE_PRESETS = [10, 25, 50, 100, 250, 500];
const RETENTION_DAY_PRESETS = [0, 2, 7, 14, 30, 90, 180, 365];
const NON_ZERO_RETENTION_PRESETS = [7, 14, 30, 90, 180, 365];
const CLEANUP_AGE_PRESETS = [0, 2, 7, 14, 30, 90];
const CLEANUP_INTERVAL_PRESETS = [1, 3, 6, 12, 24, 72, 168];
const RUNS_PAGE_SIZE = 10;

function buildNumericOptions(
  presets: readonly number[],
  current: number,
  formatLabel: (val: number) => string,
): SelectOption[] {
  const set = new Set<number>(presets);
  if (Number.isFinite(current)) {
    set.add(current);
  }
  return [...set]
    .sort((a, b) => a - b)
    .map((val) => ({
      value: String(val),
      label: formatLabel(val),
    }));
}

function isStorageResponseValid(data: unknown): data is {
  settings: StorageSettingsDTO;
  stats: StorageStatsDTO;
  anti_recall: AntiRecallSettingsDTO;
} {
  if (!data || typeof data !== "object") return false;
  const rec = data as Record<string, unknown>;
  return Boolean(
    rec.settings &&
      typeof rec.settings === "object" &&
      rec.stats &&
      typeof rec.stats === "object" &&
      rec.anti_recall &&
      typeof rec.anti_recall === "object",
  );
}

export function StorageSettingsSection() {
  const { locale, t } = useI18n();
  const { copy } = useCopyToClipboard();
  const { subscribeEvents } = useWorkspace();
  const stCopy = t.settings.storage;

  const [loading, setLoading] = React.useState(true);
  const [refreshing, setRefreshing] = React.useState(false);
  const [loadError, setLoadError] = React.useState<string | null>(null);
  const [settings, setSettings] = React.useState<StorageSettingsDTO | null>(null);
  const [antiRecall, setAntiRecall] = React.useState<AntiRecallSettingsDTO | null>(null);
  const [stats, setStats] = React.useState<StorageStatsDTO | null>(null);
  const [dirty, setDirty] = React.useState(false);
  const dirtyRef = React.useRef(false);
  const errorGenericRef = React.useRef(t.common.errorGeneric);
  React.useLayoutEffect(() => {
    dirtyRef.current = dirty;
    errorGenericRef.current = t.common.errorGeneric;
  });
  const loadReqIdRef = React.useRef(0);
  const savedSnapshotRef = React.useRef<{
    settings: StorageSettingsDTO;
    antiRecall: AntiRecallSettingsDTO;
  } | null>(null);
  const cleanupDefaultsInitializedRef = React.useRef(false);
  const [saving, setSaving] = React.useState(false);
  const [runsPage, setRunsPage] = React.useState(1);

  const totalRunsCount = stats?.recent_runs?.length ?? 0;
  const clampedTotalRunsPages = Math.max(1, Math.ceil(totalRunsCount / RUNS_PAGE_SIZE));
  React.useEffect(() => {
    if (runsPage > clampedTotalRunsPages) {
      setRunsPage(clampedTotalRunsPages);
    }
  }, [runsPage, clampedTotalRunsPages]);

  // Quick cleanup form state
  const [selectedCategories, setSelectedCategories] = React.useState<
    Exclude<CleanupCategory, "all" | "ram_cache">[]
  >(["images", "videos", "voices", "files", "thumbs", "orphans", "system_logs", "deleted_messages"]);
  const [olderThanDays, setOlderThanDays] = React.useState<number>(0);
  const [protectRecalled, setProtectRecalled] = React.useState<boolean>(true);
  const [protectPinned, setProtectPinned] = React.useState<boolean>(true);
  const [compactDb, setCompactDb] = React.useState<boolean>(false);
  const [clearingCache, setClearingCache] = React.useState(false);
  const [previewingCleanup, setPreviewingCleanup] = React.useState(false);
  const [runningCleanup, setRunningCleanup] = React.useState(false);
  const [previewResult, setPreviewResult] = React.useState<CleanupResultDTO | null>(null);
  const [confirmCleanupOpen, setConfirmCleanupOpen] = React.useState(false);

  const loadStorage = React.useCallback(
    async (mode: "initial" | "refresh" | "silent" = "initial") => {
      const reqId = ++loadReqIdRef.current;
      if (mode === "initial") {
        setLoading(true);
        setLoadError(null);
      } else if (mode === "refresh") {
        setRefreshing(true);
      }
      try {
        const res = await api.settings.getStorageSettings();
        if (loadReqIdRef.current !== reqId) return;
        if (!isStorageResponseValid(res)) {
          throw new Error(errorGenericRef.current);
        }
        savedSnapshotRef.current = {
          settings: res.settings,
          antiRecall: res.anti_recall,
        };
        setStats(res.stats);
        if (mode === "initial" || !dirtyRef.current) {
          setSettings(res.settings);
          setAntiRecall(res.anti_recall);
          setDirty(false);
        }
        if (!cleanupDefaultsInitializedRef.current) {
          cleanupDefaultsInitializedRef.current = true;
          setProtectRecalled(res.settings.protect_recalled_media);
          setProtectPinned(res.settings.protect_pinned_media);
        }
      } catch (err) {
        if (loadReqIdRef.current !== reqId) return;
        const message = err instanceof Error ? err.message : errorGenericRef.current;
        if (mode === "initial") {
          setLoadError(message);
        } else if (mode === "refresh") {
          toast.add({ title: message, type: "error" });
        }
      } finally {
        if (loadReqIdRef.current === reqId) {
          if (mode === "initial") {
            setLoading(false);
          } else if (mode === "refresh") {
            setRefreshing(false);
          }
        }
      }
    },
    [],
  );

  React.useEffect(() => {
    void loadStorage("initial");
    return () => {
      loadReqIdRef.current += 1;
    };
  }, [loadStorage]);

  React.useEffect(() => {
    return subscribeEvents((event) => {
      if (event.type === "settings.storage_updated") {
        void loadStorage("silent");
      }
    });
  }, [subscribeEvents, loadStorage]);

  const categoryLabel = React.useCallback(
    (cat: string): string => {
      switch (cat) {
        case "images":
          return stCopy.catImages;
        case "videos":
          return stCopy.catVideos;
        case "voices":
          return stCopy.catVoices;
        case "files":
          return stCopy.catFiles;
        case "stickers":
          return stCopy.catStickers;
        case "thumbs":
          return stCopy.catThumbs;
        case "recalled_pinned":
          return stCopy.catRecalledPinned;
        case "orphans":
          return stCopy.catOrphans;
        case "system_logs":
          return stCopy.catSystemLogs;
        case "deleted_messages":
          return stCopy.catDeletedMessages;
        case "old_messages":
          return stCopy.catOldMessages;
        case "ram_cache":
          return stCopy.catRamCache;
        default:
          return cat;
      }
    },
    [stCopy],
  );

  const triggerLabel = React.useCallback(
    (trigger: CleanupTrigger): string => {
      switch (trigger) {
        case "scheduled":
          return stCopy.triggerScheduled;
        case "quota_watermark":
          return stCopy.triggerQuotaWatermark;
        case "manual_ui":
          return stCopy.triggerManualUi;
        case "bot_command":
          return stCopy.triggerBotCommand;
      }
    },
    [stCopy],
  );

  const updateSettingsDraft = <K extends keyof StorageSettingsDTO>(
    key: K,
    value: StorageSettingsDTO[K],
  ) => {
    setSettings((prev) => (prev ? { ...prev, [key]: value } : prev));
    setDirty(true);
  };

  const updateAntiRecallDraft = <K extends keyof AntiRecallSettingsDTO>(
    key: K,
    value: AntiRecallSettingsDTO[K],
  ) => {
    setAntiRecall((prev) => (prev ? { ...prev, [key]: value } : prev));
    setDirty(true);
  };

  const handleSaveSettings = async () => {
    if (!settings || !antiRecall || saving) return;
    setSaving(true);
    try {
      const res = await api.settings.updateStorageSettings({
        settings,
        anti_recall: antiRecall,
      });
      if (!isStorageResponseValid(res)) {
        throw new Error(t.common.errorGeneric);
      }
      savedSnapshotRef.current = {
        settings: res.settings,
        antiRecall: res.anti_recall,
      };
      setSettings(res.settings);
      setAntiRecall(res.anti_recall);
      setStats(res.stats);
      setDirty(false);
      toast.add({ title: stCopy.settingsSavedToast, type: "success" });
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setSaving(false);
    }
  };

  const handleDiscardChanges = () => {
    const snap = savedSnapshotRef.current;
    if (!snap || saving) return;
    setSettings(snap.settings);
    setAntiRecall(snap.antiRecall);
    setDirty(false);
  };

  const handleClearRamCache = async () => {
    if (clearingCache) return;
    setClearingCache(true);
    try {
      const res = await api.settings.runStorageCleanup({
        trigger: "manual_ui",
        categories: ["ram_cache"],
        dry_run: false,
      });
      setStats(res.stats);
      const entries = res.result.cache_entries_cleared ?? 0;
      const freed = res.result.cache_bytes_freed ?? res.result.bytes_freed ?? 0;
      toast.add({
        title: interpolate(stCopy.memoryCacheClearedToast, {
          entries: formatNumber(entries, locale),
          size: formatFileSize(freed, locale),
        }),
        type: "success",
      });
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setClearingCache(false);
    }
  };

  const handlePreviewCleanup = async () => {
    if (previewingCleanup || selectedCategories.length === 0) return;
    setPreviewingCleanup(true);
    try {
      const res = await api.settings.runStorageCleanup({
        trigger: "manual_ui",
        categories: selectedCategories,
        older_than_days: olderThanDays,
        dry_run: true,
        include_recalled: !protectRecalled,
        include_pinned: !protectPinned,
        compact_db: compactDb,
      });
      setPreviewResult(res.result);
      setStats(res.stats);
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setPreviewingCleanup(false);
    }
  };

  const handleExecuteCleanup = async () => {
    if (runningCleanup || selectedCategories.length === 0) return;
    setRunningCleanup(true);
    try {
      const res = await api.settings.runStorageCleanup({
        trigger: "manual_ui",
        categories: selectedCategories,
        older_than_days: olderThanDays,
        dry_run: false,
        include_recalled: !protectRecalled,
        include_pinned: !protectPinned,
        compact_db: compactDb,
      });
      setConfirmCleanupOpen(false);
      setPreviewResult(null);
      setStats(res.stats);
      toast.add({
        title: interpolate(stCopy.cleanupCompletedToast, {
          size: formatFileSize(res.result.bytes_freed, locale),
          files: formatNumber(res.result.files_removed, locale),
          rows: formatNumber(res.result.rows_removed, locale),
        }),
        type: "success",
      });
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setRunningCleanup(false);
    }
  };

  const toggleCategory = (cat: Exclude<CleanupCategory, "all" | "ram_cache">, checked: boolean) => {
    setPreviewResult(null);
    setSelectedCategories((prev) => {
      if (checked) {
        return prev.includes(cat) ? prev : [...prev, cat];
      }
      return prev.filter((c) => c !== cat);
    });
  };

  const overviewChartItems = React.useMemo<StorageBreakdownDatum[]>(() => {
    const categories = stats?.media_categories ?? {};
    return OVERVIEW_CATEGORY_KEYS.map((cat) => {
      const usage = categories[cat] ?? { count: 0, bytes: 0 };
      return {
        key: cat,
        label: categoryLabel(cat),
        bytes: usage.bytes,
        count: usage.count,
        token: OVERVIEW_CATEGORY_TOKEN[cat],
      };
    });
  }, [stats?.media_categories, categoryLabel]);

  if (loading) {
    return <SectionLoadingSkeleton variant="form" rows={3} className="max-w-4xl" />;
  }

  if (loadError || !settings || !stats || !antiRecall) {
    return (
      <div className="max-w-4xl">
        <LoadErrorAlert
          message={loadError ?? t.common.errorGeneric}
          onRetry={() => void loadStorage("initial")}
        />
      </div>
    );
  }

  const hasMediaQuota = stats.quota_bytes > 0;
  const mediaRatio = hasMediaQuota ? stats.total_media_bytes / stats.quota_bytes : 0;
  const mediaPct = hasMediaQuota ? Math.min(100, Math.round(mediaRatio * 100)) : 0;
  const nearQuota = hasMediaQuota && mediaPct >= settings.evict_high_watermark_pct;

  const hasRamQuota = stats.ram_cache.max_bytes > 0;
  const ramRatio = hasRamQuota ? stats.ram_cache.used_bytes / stats.ram_cache.max_bytes : 0;
  const ramPct = hasRamQuota ? Math.min(100, Math.round(ramRatio * 100)) : 0;
  const totalLookups = stats.ram_cache.hits + stats.ram_cache.misses;
  const hitRate = totalLookups > 0 ? stats.ram_cache.hits / totalLookups : 0;

  const mediaCategories = stats.media_categories ?? {};
  const recentRuns = stats.recent_runs ?? [];
  const totalRunsPages = Math.max(1, Math.ceil(recentRuns.length / RUNS_PAGE_SIZE));
  const safeRunsPage = Math.min(runsPage, totalRunsPages);
  const paginatedRuns = recentRuns.slice(
    (safeRunsPage - 1) * RUNS_PAGE_SIZE,
    safeRunsPage * RUNS_PAGE_SIZE,
  );

  const formatMiB = (mib: number) => formatFileSize(mib * 1024 * 1024, locale);

  const formatDaysLabel = (days: number) =>
    days === 0
      ? stCopy.retentionForever
      : interpolate(stCopy.retentionDays, { days: formatNumber(days, locale) });

  const ageItems: SelectOption[] = CLEANUP_AGE_PRESETS.map((days) => ({
    value: String(days),
    label:
      days === 0
        ? stCopy.ageAll
        : interpolate(stCopy.ageDays, { days: formatNumber(days, locale) }),
  }));

  const ramLimitItems = buildNumericOptions(
    RAM_LIMIT_PRESETS,
    settings.ram_cache_max_mb,
    formatMiB,
  );
  const ramTtlItems = buildNumericOptions(RAM_TTL_PRESETS, settings.ram_cache_ttl_minutes, (m) =>
    interpolate(stCopy.unitMinutes, { minutes: formatNumber(m, locale) }),
  );
  const archiveModeItems: SelectOption[] = [
    { value: "recall_window", label: stCopy.modeRecallWindow },
    { value: "archive_all", label: stCopy.modeArchiveAll },
  ];
  const quotaItems = buildNumericOptions(QUOTA_MB_PRESETS, settings.media_quota_mb, formatMiB);
  const maxImageItems = buildNumericOptions(MAX_IMAGE_PRESETS, settings.max_image_mb, formatMiB);
  const maxVoiceItems = buildNumericOptions(MAX_VOICE_PRESETS, settings.max_voice_mb, formatMiB);
  const maxVideoItems = buildNumericOptions(MAX_VIDEO_PRESETS, settings.max_video_mb, formatMiB);
  const maxFileItems = buildNumericOptions(MAX_FILE_PRESETS, settings.max_file_mb, formatMiB);

  const imageRetentionItems = buildNumericOptions(
    RETENTION_DAY_PRESETS,
    settings.image_retention_days,
    formatDaysLabel,
  );
  const videoRetentionItems = buildNumericOptions(
    RETENTION_DAY_PRESETS,
    settings.video_retention_days,
    formatDaysLabel,
  );
  const voiceRetentionItems = buildNumericOptions(
    RETENTION_DAY_PRESETS,
    settings.voice_retention_days,
    formatDaysLabel,
  );
  const fileRetentionItems = buildNumericOptions(
    RETENTION_DAY_PRESETS,
    settings.file_retention_days,
    formatDaysLabel,
  );
  const stickerRetentionItems = buildNumericOptions(
    RETENTION_DAY_PRESETS,
    settings.sticker_retention_days,
    formatDaysLabel,
  );
  const recalledRetentionItems = buildNumericOptions(
    RETENTION_DAY_PRESETS,
    settings.recalled_media_retention_days,
    formatDaysLabel,
  );
  const messageRetentionItems = buildNumericOptions(
    RETENTION_DAY_PRESETS,
    settings.message_retention_days,
    formatDaysLabel,
  );
  const deletedPurgeItems = buildNumericOptions(
    RETENTION_DAY_PRESETS,
    settings.deleted_message_purge_days,
    formatDaysLabel,
  );
  const approvalRetentionItems = buildNumericOptions(
    NON_ZERO_RETENTION_PRESETS,
    settings.approval_history_retention_days,
    formatDaysLabel,
  );
  const auditRetentionItems = buildNumericOptions(
    NON_ZERO_RETENTION_PRESETS,
    settings.audit_log_retention_days,
    formatDaysLabel,
  );
  const cleanupIntervalItems = buildNumericOptions(
    CLEANUP_INTERVAL_PRESETS,
    settings.auto_cleanup_interval_hours,
    (h) => interpolate(stCopy.intervalHours, { hours: formatNumber(h, locale) }),
  );

  const previewBreakdownRows = previewResult
    ? Object.entries(previewResult.category_breakdown ?? {}).filter(
        ([, usage]) => usage.count > 0 || usage.bytes > 0,
      )
    : [];

  const ramDisabled = !settings.ram_cache_enabled || saving;
  const archiveDisabled = !settings.media_archive_enabled || saving;
  const autoCleanupDisabled = !settings.auto_cleanup_enabled || saving;
  const cleanupBusy = previewingCleanup || runningCleanup;

  return (
    <div className="flex max-w-4xl flex-col gap-6">
      {/* 1. Storage Overview Card */}
      <Card>
        <CardHeader>
          <CardTitle id="storage-overview-heading" render={<h2 />} className="flex items-center gap-2">
            <HardDriveIcon className="text-muted-foreground" aria-hidden="true" />
            <span>{stCopy.overviewTitle}</span>
          </CardTitle>
          <CardDescription>{stCopy.overviewDescription}</CardDescription>
          <CardAction className="flex items-center gap-2">
            {nearQuota ? (
              <Badge variant="destructive">
                <TriangleAlertIcon data-icon="inline-start" aria-hidden="true" />
                <span>{stCopy.quotaWarningBadge}</span>
              </Badge>
            ) : null}
            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={refreshing}
              onClick={() => void loadStorage("refresh")}
            >
              {refreshing ? (
                <Spinner data-icon="inline-start" />
              ) : (
                <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
              )}
              <span>{stCopy.refreshAction}</span>
            </Button>
          </CardAction>
        </CardHeader>

        <CardContent className="flex flex-col gap-6">
          <div className="grid gap-4 md:grid-cols-2">
            <Card variant="surface" size="sm">
              <CardHeader>
                <CardTitle
                  id="storage-media-quota-heading"
                  render={<h3 />}
                  className="text-sm font-medium"
                >
                  {stCopy.mediaQuotaLabel}
                </CardTitle>
                <CardAction className="text-xs text-muted-foreground tabular-nums">
                  {`${formatFileSize(stats.total_media_bytes, locale)} / ${formatFileSize(stats.quota_bytes, locale)}`}
                </CardAction>
              </CardHeader>
              <CardContent className="flex flex-col gap-2">
                <Progress
                  value={mediaPct}
                  variant={nearQuota ? "destructive" : mediaPct >= 70 ? "warning" : "brand"}
                  aria-labelledby="storage-media-quota-heading"
                  aria-valuetext={`${formatFileSize(stats.total_media_bytes, locale)} / ${formatFileSize(stats.quota_bytes, locale)}`}
                />
                <p className="text-xs text-muted-foreground tabular-nums">
                  {formatPercent(mediaRatio, locale)}
                </p>
              </CardContent>
            </Card>

            <Card variant="surface" size="sm">
              <CardHeader>
                <CardTitle
                  id="storage-memory-cache-heading"
                  render={<h3 />}
                  className="text-sm font-medium"
                >
                  {stCopy.memoryCacheLabel}
                </CardTitle>
                <CardAction className="text-xs text-muted-foreground tabular-nums">
                  {`${formatFileSize(stats.ram_cache.used_bytes, locale)} / ${formatFileSize(stats.ram_cache.max_bytes, locale)}`}
                </CardAction>
              </CardHeader>
              <CardContent className="flex flex-col gap-2">
                <Progress
                  value={ramPct}
                  variant={ramPct >= 90 ? "destructive" : ramPct >= 75 ? "warning" : "brand"}
                  aria-labelledby="storage-memory-cache-heading"
                  aria-valuetext={`${formatFileSize(stats.ram_cache.used_bytes, locale)} / ${formatFileSize(stats.ram_cache.max_bytes, locale)}`}
                />
                <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-muted-foreground tabular-nums">
                  <span>
                    {interpolate(stCopy.cacheEntriesLabel, {
                      count: formatNumber(stats.ram_cache.entries, locale),
                    })}
                  </span>
                  <span>
                    {interpolate(stCopy.cacheHitRateLabel, {
                      rate: formatPercent(hitRate, locale),
                    })}
                  </span>
                </div>
              </CardContent>
            </Card>
          </div>

          <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
            <Card variant="surface" size="sm">
              <CardHeader>
                <CardDescription>{stCopy.databaseSizeLabel}</CardDescription>
                <CardTitle className="text-base font-semibold tabular-nums">
                  {formatFileSize(stats.db_bytes, locale)}
                </CardTitle>
              </CardHeader>
            </Card>
            <Card variant="surface" size="sm">
              <CardHeader>
                <CardDescription>{stCopy.totalMessagesLabel}</CardDescription>
                <CardTitle className="text-base font-semibold tabular-nums">
                  {formatNumber(stats.message_count, locale)}
                </CardTitle>
              </CardHeader>
            </Card>
            <Card variant="surface" size="sm">
              <CardHeader>
                <CardDescription>{stCopy.recalledMessagesLabel}</CardDescription>
                <CardTitle className="text-base font-semibold tabular-nums">
                  {formatNumber(stats.recalled_count, locale)}
                </CardTitle>
              </CardHeader>
            </Card>
            <Card variant="surface" size="sm">
              <CardHeader>
                <CardDescription>{stCopy.localHotCacheLabel}</CardDescription>
                <CardTitle className="text-base font-semibold tabular-nums">
                  {formatFileSize(stats.local_hot_cache_bytes, locale)}
                </CardTitle>
              </CardHeader>
            </Card>
          </div>

          {stats.total_media_bytes > 0 ? (
            <Card variant="surface" size="sm">
              <CardHeader>
                <CardTitle render={<h3 />} className="text-sm font-medium">
                  {stCopy.categoryColSize}
                </CardTitle>
                <CardAction className="text-xs text-muted-foreground tabular-nums">
                  {formatFileSize(stats.total_media_bytes, locale)}
                </CardAction>
              </CardHeader>
              <CardContent>
                <React.Suspense fallback={<Skeleton className="h-52 w-full rounded-xl" />}>
                  <LazyStorageBreakdownChart
                    ariaLabel={stCopy.overviewTitle}
                    sizeColumnLabel={stCopy.categoryColSize}
                    countColumnLabel={stCopy.categoryColCount}
                    items={overviewChartItems}
                  />
                </React.Suspense>
              </CardContent>
            </Card>
          ) : null}

          <Card variant="surface" padding="none">
            <Table aria-labelledby="storage-overview-heading" className="density-compact">
              <TableHeader>
                <TableRow>
                  <TableHead>{stCopy.categoryColName}</TableHead>
                  <TableHead className="text-end">{stCopy.categoryColCount}</TableHead>
                  <TableHead className="text-end">{stCopy.categoryColSize}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {OVERVIEW_CATEGORY_KEYS.map((cat) => {
                  const usage = mediaCategories[cat] ?? { count: 0, bytes: 0 };
                  const sharePct =
                    stats.total_media_bytes > 0
                      ? Math.min(100, Math.round((usage.bytes / stats.total_media_bytes) * 100))
                      : 0;
                  return (
                    <TableRow key={cat}>
                      <TableCell className="font-medium">
                        <div className="flex items-center gap-2.5">
                          <span
                            aria-hidden="true"
                            className={cn(
                              "size-2 shrink-0 rounded-full",
                              OVERVIEW_CATEGORY_DOT_CLASS[cat],
                            )}
                          />
                          <span className="min-w-0 truncate">{categoryLabel(cat)}</span>
                          {stats.total_media_bytes > 0 ? (
                            <Progress
                              value={sharePct}
                              size="sm"
                              variant={OVERVIEW_CATEGORY_PROGRESS_VARIANT[cat]}
                              aria-hidden="true"
                              className="ms-auto hidden w-20 sm:flex"
                            />
                          ) : null}
                        </div>
                      </TableCell>
                      <TableCell className="text-end tabular-nums">
                        {formatNumber(usage.count, locale)}
                      </TableCell>
                      <TableCell className="text-end tabular-nums">
                        {formatFileSize(usage.bytes, locale)}
                      </TableCell>
                    </TableRow>
                  );
                })}
              </TableBody>
            </Table>
          </Card>
        </CardContent>
      </Card>

      {/* 2. Quick Cleanup Card */}
      <Card>
        <CardHeader>
          <CardTitle render={<h2 />} className="flex items-center gap-2">
            <EraserIcon className="text-muted-foreground" aria-hidden="true" />
            <span>{stCopy.cleanupTitle}</span>
          </CardTitle>
          <CardDescription>{stCopy.cleanupDescription}</CardDescription>
          <CardAction>
            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={clearingCache || cleanupBusy}
              onClick={() => void handleClearRamCache()}
            >
              {clearingCache ? (
                <Spinner data-icon="inline-start" />
              ) : (
                <EraserIcon data-icon="inline-start" aria-hidden="true" />
              )}
              <span>
                {clearingCache ? stCopy.clearingMemoryCache : stCopy.clearMemoryCacheAction}
              </span>
            </Button>
          </CardAction>
        </CardHeader>

        <CardContent className="flex flex-col gap-5">
          <FieldSet className="gap-3" disabled={cleanupBusy}>
            <FieldLegend variant="label">{stCopy.cleanupCategoriesLegend}</FieldLegend>
            <ButtonGroup>
              <Button
                type="button"
                variant="outline"
                size="xs"
                disabled={cleanupBusy || selectedCategories.length === CLEANUP_CATEGORY_KEYS.length}
                onClick={() => {
                  setSelectedCategories([...CLEANUP_CATEGORY_KEYS]);
                  setPreviewResult(null);
                }}
              >
                {stCopy.selectAllCategories}
              </Button>
              <Button
                type="button"
                variant="outline"
                size="xs"
                disabled={cleanupBusy || selectedCategories.length === 0}
                onClick={() => {
                  setSelectedCategories([]);
                  setPreviewResult(null);
                }}
              >
                {stCopy.clearCategories}
              </Button>
            </ButtonGroup>
            <FieldGroup className="grid gap-2.5 sm:grid-cols-2 lg:grid-cols-3">
              {CLEANUP_CATEGORY_KEYS.map((cat) => {
                const checked = selectedCategories.includes(cat);
                const id = `cleanup-cat-${cat}`;
                return (
                  <Field
                    key={cat}
                    orientation="horizontal"
                    data-disabled={cleanupBusy || undefined}
                    className="items-center gap-2.5"
                  >
                    <Checkbox
                      id={id}
                      disabled={cleanupBusy}
                      checked={checked}
                      onCheckedChange={(val) => toggleCategory(cat, Boolean(val))}
                    />
                    <FieldLabel htmlFor={id} className="cursor-pointer font-normal">
                      {categoryLabel(cat)}
                    </FieldLabel>
                  </Field>
                );
              })}
            </FieldGroup>
            {selectedCategories.length === 0 ? (
              <FieldDescription>{stCopy.selectCategoryHint}</FieldDescription>
            ) : null}
          </FieldSet>

          <Separator />

          <FieldGroup className="gap-4">
            <Field className="max-w-xs" data-disabled={cleanupBusy || undefined}>
              <FieldLabel htmlFor="cleanup-age-filter">{stCopy.cleanupAgeLabel}</FieldLabel>
              <Select
                items={ageItems}
                disabled={cleanupBusy}
                value={String(olderThanDays)}
                onValueChange={(val) => {
                  if (val !== null) {
                    setOlderThanDays(Number(val));
                    setPreviewResult(null);
                  }
                }}
              >
                <SelectTrigger id="cleanup-age-filter" className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {ageItems.map((item) => (
                      <SelectItem key={item.value} value={item.value}>
                        {item.label}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            </Field>

            <FieldSet className="gap-4" disabled={cleanupBusy}>
              <FieldLegend variant="label">{stCopy.cleanupOptionsLegend}</FieldLegend>
              <FieldGroup className="gap-4">
                <Field
                  orientation="horizontal"
                  data-disabled={cleanupBusy || undefined}
                  className="items-start justify-between gap-4"
                >
                  <FieldContent>
                    <FieldLabel htmlFor="cleanup-protect-recalled">
                      {stCopy.protectRecalledToggle}
                    </FieldLabel>
                    <FieldDescription>{stCopy.protectRecalledHint}</FieldDescription>
                  </FieldContent>
                  <Switch
                    id="cleanup-protect-recalled"
                    disabled={cleanupBusy}
                    checked={protectRecalled}
                    onCheckedChange={(checked) => {
                      setProtectRecalled(checked);
                      setPreviewResult(null);
                    }}
                  />
                </Field>

                <Field
                  orientation="horizontal"
                  data-disabled={cleanupBusy || undefined}
                  className="items-start justify-between gap-4"
                >
                  <FieldContent>
                    <FieldLabel htmlFor="cleanup-protect-pinned">
                      {stCopy.protectPinnedToggle}
                    </FieldLabel>
                    <FieldDescription>{stCopy.protectPinnedHint}</FieldDescription>
                  </FieldContent>
                  <Switch
                    id="cleanup-protect-pinned"
                    disabled={cleanupBusy}
                    checked={protectPinned}
                    onCheckedChange={(checked) => {
                      setProtectPinned(checked);
                      setPreviewResult(null);
                    }}
                  />
                </Field>

                <Field
                  orientation="horizontal"
                  data-disabled={cleanupBusy || undefined}
                  className="items-start justify-between gap-4"
                >
                  <FieldContent>
                    <FieldLabel htmlFor="cleanup-compact-db">{stCopy.compactDbToggle}</FieldLabel>
                    <FieldDescription>{stCopy.compactDbHint}</FieldDescription>
                  </FieldContent>
                  <Switch
                    id="cleanup-compact-db"
                    disabled={cleanupBusy}
                    checked={compactDb}
                    onCheckedChange={(checked) => {
                      setCompactDb(checked);
                      setPreviewResult(null);
                    }}
                  />
                </Field>
              </FieldGroup>
            </FieldSet>
          </FieldGroup>

          {previewResult ? (
            <Alert>
              <EyeIcon aria-hidden="true" />
              <AlertTitle>{stCopy.previewSummaryTitle}</AlertTitle>
              <AlertDescription className="flex flex-col gap-2">
                <span>
                  {interpolate(stCopy.previewSummaryBody, {
                    files: formatNumber(
                      previewResult.files_to_remove ?? previewResult.files_removed,
                      locale,
                    ),
                    rows: formatNumber(
                      previewResult.rows_to_remove ?? previewResult.rows_removed,
                      locale,
                    ),
                    size: formatFileSize(
                      previewResult.bytes_to_free ?? previewResult.bytes_freed,
                      locale,
                    ),
                  })}
                </span>
                {previewBreakdownRows.length > 0 ? (
                  <div className="flex flex-wrap gap-1.5">
                    {previewBreakdownRows.map(([cat, usage]) => (
                      <Badge key={cat} variant="outline" className="tabular-nums">
                        {`${categoryLabel(cat)}: ${formatNumber(usage.count, locale)} (${formatFileSize(usage.bytes, locale)})`}
                      </Badge>
                    ))}
                  </div>
                ) : null}
              </AlertDescription>
            </Alert>
          ) : null}
        </CardContent>

        <Separator />

        <CardFooter className="flex flex-wrap items-center justify-end gap-2">
          <Button
            type="button"
            variant="outline"
            disabled={selectedCategories.length === 0 || previewingCleanup || runningCleanup}
            onClick={() => void handlePreviewCleanup()}
          >
            {previewingCleanup ? (
              <Spinner data-icon="inline-start" />
            ) : (
              <EyeIcon data-icon="inline-start" aria-hidden="true" />
            )}
            <span>
              {previewingCleanup ? stCopy.previewingCleanup : stCopy.previewCleanupAction}
            </span>
          </Button>
          <Button
            type="button"
            variant="destructive"
            disabled={selectedCategories.length === 0 || runningCleanup || previewingCleanup}
            onClick={() => setConfirmCleanupOpen(true)}
          >
            <TrashIcon data-icon="inline-start" aria-hidden="true" />
            <span>{stCopy.runCleanupAction}</span>
          </Button>
        </CardFooter>
      </Card>

      <div className="flex flex-col gap-6">
        {/* 3. Cache & Capacity Card */}
        <Card>
          <CardHeader>
            <CardTitle render={<h2 />} className="flex items-center gap-2">
              <DatabaseIcon className="text-muted-foreground" aria-hidden="true" />
              <span>{stCopy.cacheCapacityTitle}</span>
            </CardTitle>
            <CardDescription>{stCopy.cacheCapacityDescription}</CardDescription>
          </CardHeader>
        <CardContent>
          <FieldGroup className="gap-5">
            <Field
              orientation="horizontal"
              className="items-start justify-between gap-4"
              data-disabled={saving || undefined}
            >
              <FieldContent>
                <FieldLabel htmlFor="storage-ram-enabled">
                  {stCopy.ramCacheEnabledLabel}
                </FieldLabel>
                <FieldDescription>{stCopy.ramCacheEnabledHint}</FieldDescription>
              </FieldContent>
              <Switch
                id="storage-ram-enabled"
                disabled={saving}
                checked={settings.ram_cache_enabled}
                onCheckedChange={(checked) => updateSettingsDraft("ram_cache_enabled", checked)}
              />
            </Field>

            <FieldGroup className="grid gap-4 sm:grid-cols-2">
              <Field data-disabled={ramDisabled || undefined}>
                <FieldLabel htmlFor="storage-ram-limit">{stCopy.ramCacheLimitLabel}</FieldLabel>
                <Select
                  items={ramLimitItems}
                  disabled={ramDisabled}
                  value={String(settings.ram_cache_max_mb)}
                  onValueChange={(val) => {
                    if (val !== null) updateSettingsDraft("ram_cache_max_mb", Number(val));
                  }}
                >
                  <SelectTrigger id="storage-ram-limit" className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      {ramLimitItems.map((item) => (
                        <SelectItem key={item.value} value={item.value}>
                          {item.label}
                        </SelectItem>
                      ))}
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </Field>

              <Field data-disabled={ramDisabled || undefined}>
                <FieldLabel htmlFor="storage-ram-ttl">{stCopy.ramCacheTtlLabel}</FieldLabel>
                <Select
                  items={ramTtlItems}
                  disabled={ramDisabled}
                  value={String(settings.ram_cache_ttl_minutes)}
                  onValueChange={(val) => {
                    if (val !== null) updateSettingsDraft("ram_cache_ttl_minutes", Number(val));
                  }}
                >
                  <SelectTrigger id="storage-ram-ttl" className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      {ramTtlItems.map((item) => (
                        <SelectItem key={item.value} value={item.value}>
                          {item.label}
                        </SelectItem>
                      ))}
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </Field>
            </FieldGroup>

            <Separator />

            <Field
              orientation="horizontal"
              className="items-start justify-between gap-4"
              data-disabled={saving || undefined}
            >
              <FieldContent>
                <FieldLabel htmlFor="storage-archive-enabled">
                  {stCopy.mediaArchiveEnabledLabel}
                </FieldLabel>
                <FieldDescription>{stCopy.mediaArchiveEnabledHint}</FieldDescription>
              </FieldContent>
              <Switch
                id="storage-archive-enabled"
                disabled={saving}
                checked={settings.media_archive_enabled}
                onCheckedChange={(checked) => updateSettingsDraft("media_archive_enabled", checked)}
              />
            </Field>

            <FieldGroup className="grid gap-4 sm:grid-cols-2">
              <Field data-disabled={archiveDisabled || undefined}>
                <FieldLabel htmlFor="storage-archive-mode">
                  {stCopy.mediaArchiveModeLabel}
                </FieldLabel>
                <Select
                  items={archiveModeItems}
                  disabled={archiveDisabled}
                  value={settings.media_archive_mode}
                  onValueChange={(val) => {
                    if (val === "recall_window" || val === "archive_all") {
                      updateSettingsDraft("media_archive_mode", val as MediaArchiveMode);
                    }
                  }}
                >
                  <SelectTrigger id="storage-archive-mode" className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      {archiveModeItems.map((item) => (
                        <SelectItem key={item.value} value={item.value}>
                          {item.label}
                        </SelectItem>
                      ))}
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </Field>

              <Field data-disabled={archiveDisabled || undefined}>
                <FieldLabel htmlFor="storage-media-quota">{stCopy.mediaQuotaFieldLabel}</FieldLabel>
                <Select
                  items={quotaItems}
                  disabled={archiveDisabled}
                  value={String(settings.media_quota_mb)}
                  onValueChange={(val) => {
                    if (val !== null) updateSettingsDraft("media_quota_mb", Number(val));
                  }}
                >
                  <SelectTrigger id="storage-media-quota" className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      {quotaItems.map((item) => (
                        <SelectItem key={item.value} value={item.value}>
                          {item.label}
                        </SelectItem>
                      ))}
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </Field>
            </FieldGroup>

            <FieldGroup className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
              <Field data-disabled={archiveDisabled || undefined}>
                <FieldLabel htmlFor="storage-max-image">{stCopy.maxImageSizeLabel}</FieldLabel>
                <Select
                  items={maxImageItems}
                  disabled={archiveDisabled}
                  value={String(settings.max_image_mb)}
                  onValueChange={(val) => {
                    if (val !== null) updateSettingsDraft("max_image_mb", Number(val));
                  }}
                >
                  <SelectTrigger id="storage-max-image" className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      {maxImageItems.map((item) => (
                        <SelectItem key={item.value} value={item.value}>
                          {item.label}
                        </SelectItem>
                      ))}
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </Field>

              <Field data-disabled={archiveDisabled || undefined}>
                <FieldLabel htmlFor="storage-max-voice">{stCopy.maxVoiceSizeLabel}</FieldLabel>
                <Select
                  items={maxVoiceItems}
                  disabled={archiveDisabled}
                  value={String(settings.max_voice_mb)}
                  onValueChange={(val) => {
                    if (val !== null) updateSettingsDraft("max_voice_mb", Number(val));
                  }}
                >
                  <SelectTrigger id="storage-max-voice" className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      {maxVoiceItems.map((item) => (
                        <SelectItem key={item.value} value={item.value}>
                          {item.label}
                        </SelectItem>
                      ))}
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </Field>

              <Field data-disabled={archiveDisabled || undefined}>
                <FieldLabel htmlFor="storage-max-video">{stCopy.maxVideoSizeLabel}</FieldLabel>
                <Select
                  items={maxVideoItems}
                  disabled={archiveDisabled}
                  value={String(settings.max_video_mb)}
                  onValueChange={(val) => {
                    if (val !== null) updateSettingsDraft("max_video_mb", Number(val));
                  }}
                >
                  <SelectTrigger id="storage-max-video" className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      {maxVideoItems.map((item) => (
                        <SelectItem key={item.value} value={item.value}>
                          {item.label}
                        </SelectItem>
                      ))}
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </Field>

              <Field data-disabled={archiveDisabled || undefined}>
                <FieldLabel htmlFor="storage-max-file">{stCopy.maxFileSizeLabel}</FieldLabel>
                <Select
                  items={maxFileItems}
                  disabled={archiveDisabled}
                  value={String(settings.max_file_mb)}
                  onValueChange={(val) => {
                    if (val !== null) updateSettingsDraft("max_file_mb", Number(val));
                  }}
                >
                  <SelectTrigger id="storage-max-file" className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      {maxFileItems.map((item) => (
                        <SelectItem key={item.value} value={item.value}>
                          {item.label}
                        </SelectItem>
                      ))}
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </Field>
            </FieldGroup>

            <Separator />

            <Field
              orientation="horizontal"
              className="items-start justify-between gap-4"
              data-disabled={saving || undefined}
            >
              <FieldContent>
                <FieldLabel htmlFor="storage-notify-bot">{stCopy.notifyViaBotLabel}</FieldLabel>
                <FieldDescription>{stCopy.notifyViaBotHint}</FieldDescription>
              </FieldContent>
              <Switch
                id="storage-notify-bot"
                disabled={saving}
                checked={antiRecall.notify_via_bot}
                onCheckedChange={(checked) => updateAntiRecallDraft("notify_via_bot", checked)}
              />
            </Field>
          </FieldGroup>
        </CardContent>
      </Card>

      {/* 4. Retention & Auto-Cleanup Card */}
      <Card>
        <CardHeader>
          <CardTitle render={<h2 />} className="flex items-center gap-2">
            <CalendarClockIcon className="text-muted-foreground" aria-hidden="true" />
            <span>{stCopy.retentionTitle}</span>
          </CardTitle>
          <CardDescription>{stCopy.retentionDescription}</CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-6">
          <FieldGroup className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
            <Field data-disabled={saving || undefined}>
              <FieldLabel htmlFor="ret-images">{stCopy.imageRetentionLabel}</FieldLabel>
              <Select
                items={imageRetentionItems}
                disabled={saving}
                value={String(settings.image_retention_days)}
                onValueChange={(val) => {
                  if (val !== null) updateSettingsDraft("image_retention_days", Number(val));
                }}
              >
                <SelectTrigger id="ret-images" className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {imageRetentionItems.map((item) => (
                      <SelectItem key={item.value} value={item.value}>
                        {item.label}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            </Field>

            <Field data-disabled={saving || undefined}>
              <FieldLabel htmlFor="ret-videos">{stCopy.videoRetentionLabel}</FieldLabel>
              <Select
                items={videoRetentionItems}
                disabled={saving}
                value={String(settings.video_retention_days)}
                onValueChange={(val) => {
                  if (val !== null) updateSettingsDraft("video_retention_days", Number(val));
                }}
              >
                <SelectTrigger id="ret-videos" className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {videoRetentionItems.map((item) => (
                      <SelectItem key={item.value} value={item.value}>
                        {item.label}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            </Field>

            <Field data-disabled={saving || undefined}>
              <FieldLabel htmlFor="ret-voices">{stCopy.voiceRetentionLabel}</FieldLabel>
              <Select
                items={voiceRetentionItems}
                disabled={saving}
                value={String(settings.voice_retention_days)}
                onValueChange={(val) => {
                  if (val !== null) updateSettingsDraft("voice_retention_days", Number(val));
                }}
              >
                <SelectTrigger id="ret-voices" className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {voiceRetentionItems.map((item) => (
                      <SelectItem key={item.value} value={item.value}>
                        {item.label}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            </Field>

            <Field data-disabled={saving || undefined}>
              <FieldLabel htmlFor="ret-files">{stCopy.fileRetentionLabel}</FieldLabel>
              <Select
                items={fileRetentionItems}
                disabled={saving}
                value={String(settings.file_retention_days)}
                onValueChange={(val) => {
                  if (val !== null) updateSettingsDraft("file_retention_days", Number(val));
                }}
              >
                <SelectTrigger id="ret-files" className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {fileRetentionItems.map((item) => (
                      <SelectItem key={item.value} value={item.value}>
                        {item.label}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            </Field>

            <Field data-disabled={saving || undefined}>
              <FieldLabel htmlFor="ret-stickers">{stCopy.stickerRetentionLabel}</FieldLabel>
              <Select
                items={stickerRetentionItems}
                disabled={saving}
                value={String(settings.sticker_retention_days)}
                onValueChange={(val) => {
                  if (val !== null) updateSettingsDraft("sticker_retention_days", Number(val));
                }}
              >
                <SelectTrigger id="ret-stickers" className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {stickerRetentionItems.map((item) => (
                      <SelectItem key={item.value} value={item.value}>
                        {item.label}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            </Field>

            <Field data-disabled={saving || undefined}>
              <FieldLabel htmlFor="ret-recalled">{stCopy.recalledRetentionLabel}</FieldLabel>
              <Select
                items={recalledRetentionItems}
                disabled={saving}
                value={String(settings.recalled_media_retention_days)}
                onValueChange={(val) => {
                  if (val !== null) {
                    updateSettingsDraft("recalled_media_retention_days", Number(val));
                  }
                }}
              >
                <SelectTrigger id="ret-recalled" className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {recalledRetentionItems.map((item) => (
                      <SelectItem key={item.value} value={item.value}>
                        {item.label}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            </Field>

            <Field data-disabled={saving || undefined}>
              <FieldLabel htmlFor="ret-messages">{stCopy.messageRetentionLabel}</FieldLabel>
              <Select
                items={messageRetentionItems}
                disabled={saving}
                value={String(settings.message_retention_days)}
                onValueChange={(val) => {
                  if (val !== null) {
                    updateSettingsDraft("message_retention_days", Number(val));
                  }
                }}
              >
                <SelectTrigger id="ret-messages" className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {messageRetentionItems.map((item) => (
                      <SelectItem key={item.value} value={item.value}>
                        {item.label}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            </Field>

            <Field data-disabled={saving || undefined}>
              <FieldLabel htmlFor="ret-deleted">{stCopy.deletedPurgeLabel}</FieldLabel>
              <Select
                items={deletedPurgeItems}
                disabled={saving}
                value={String(settings.deleted_message_purge_days)}
                onValueChange={(val) => {
                  if (val !== null) updateSettingsDraft("deleted_message_purge_days", Number(val));
                }}
              >
                <SelectTrigger id="ret-deleted" className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {deletedPurgeItems.map((item) => (
                      <SelectItem key={item.value} value={item.value}>
                        {item.label}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            </Field>

            <Field data-disabled={saving || undefined}>
              <FieldLabel htmlFor="ret-approvals">{stCopy.approvalHistoryRetentionLabel}</FieldLabel>
              <Select
                items={approvalRetentionItems}
                disabled={saving}
                value={String(settings.approval_history_retention_days)}
                onValueChange={(val) => {
                  if (val !== null) {
                    updateSettingsDraft("approval_history_retention_days", Number(val));
                  }
                }}
              >
                <SelectTrigger id="ret-approvals" className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {approvalRetentionItems.map((item) => (
                      <SelectItem key={item.value} value={item.value}>
                        {item.label}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            </Field>

            <Field data-disabled={saving || undefined}>
              <FieldLabel htmlFor="ret-audit">{stCopy.auditRetentionLabel}</FieldLabel>
              <Select
                items={auditRetentionItems}
                disabled={saving}
                value={String(settings.audit_log_retention_days)}
                onValueChange={(val) => {
                  if (val !== null) updateSettingsDraft("audit_log_retention_days", Number(val));
                }}
              >
                <SelectTrigger id="ret-audit" className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {auditRetentionItems.map((item) => (
                      <SelectItem key={item.value} value={item.value}>
                        {item.label}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            </Field>
          </FieldGroup>

          <Separator />

          <FieldSet className="gap-4">
            <FieldLegend variant="label">{stCopy.retentionProtectionLegend}</FieldLegend>
            <FieldGroup className="gap-4">
              <Field
                orientation="horizontal"
                className="items-start justify-between gap-4"
                data-disabled={saving || undefined}
              >
                <FieldContent>
                  <FieldLabel htmlFor="storage-protect-recalled">
                    {stCopy.protectRecalledMediaLabel}
                  </FieldLabel>
                  <FieldDescription>{stCopy.protectRecalledMediaHint}</FieldDescription>
                </FieldContent>
                <Switch
                  id="storage-protect-recalled"
                  disabled={saving}
                  checked={settings.protect_recalled_media}
                  onCheckedChange={(checked) => updateSettingsDraft("protect_recalled_media", checked)}
                />
              </Field>

              <Field
                orientation="horizontal"
                className="items-start justify-between gap-4"
                data-disabled={saving || undefined}
              >
                <FieldContent>
                  <FieldLabel htmlFor="storage-protect-pinned">
                    {stCopy.protectPinnedMediaLabel}
                  </FieldLabel>
                  <FieldDescription>{stCopy.protectPinnedMediaHint}</FieldDescription>
                </FieldContent>
                <Switch
                  id="storage-protect-pinned"
                  disabled={saving}
                  checked={settings.protect_pinned_media}
                  onCheckedChange={(checked) => updateSettingsDraft("protect_pinned_media", checked)}
                />
              </Field>

              <Field
                orientation="horizontal"
                className="items-start justify-between gap-4"
                data-disabled={saving || undefined}
              >
                <FieldContent>
                  <FieldLabel htmlFor="storage-auto-cleanup">
                    {stCopy.autoCleanupEnabledLabel}
                  </FieldLabel>
                  <FieldDescription>{stCopy.autoCleanupEnabledHint}</FieldDescription>
                </FieldContent>
                <Switch
                  id="storage-auto-cleanup"
                  disabled={saving}
                  checked={settings.auto_cleanup_enabled}
                  onCheckedChange={(checked) => updateSettingsDraft("auto_cleanup_enabled", checked)}
                />
              </Field>

              <Field className="max-w-xs" data-disabled={autoCleanupDisabled || undefined}>
                <FieldLabel htmlFor="storage-auto-interval">
                  {stCopy.autoCleanupIntervalLabel}
                </FieldLabel>
                <Select
                  items={cleanupIntervalItems}
                  disabled={autoCleanupDisabled}
                  value={String(settings.auto_cleanup_interval_hours)}
                  onValueChange={(val) => {
                    if (val !== null) {
                      updateSettingsDraft("auto_cleanup_interval_hours", Number(val));
                    }
                  }}
                >
                  <SelectTrigger id="storage-auto-interval" className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      {cleanupIntervalItems.map((item) => (
                        <SelectItem key={item.value} value={item.value}>
                          {item.label}
                        </SelectItem>
                      ))}
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </Field>
            </FieldGroup>
          </FieldSet>
        </CardContent>
      </Card>

      {dirty || saving ? (
        <FloatingActionBar ariaLabel={stCopy.saveSettingsAction}>
          {dirty ? (
            <>
              <Badge variant="warning" className="me-auto">
                {stCopy.unsavedChangesBadge}
              </Badge>
              <Button
                type="button"
                variant="outline"
                disabled={saving}
                onClick={handleDiscardChanges}
              >
                {t.common.discardChanges}
              </Button>
            </>
          ) : null}
          <Button
            type="button"
            variant="brand"
            disabled={!dirty || saving}
            onClick={() => void handleSaveSettings()}
          >
            {saving ? (
              <Spinner data-icon="inline-start" />
            ) : (
              <SaveIcon data-icon="inline-start" aria-hidden="true" />
            )}
            <span>{saving ? stCopy.savingSettings : stCopy.saveSettingsAction}</span>
          </Button>
        </FloatingActionBar>
      ) : (
        <div className="flex justify-end">
          <Button
            type="button"
            variant="brand"
            disabled
            onClick={() => void handleSaveSettings()}
          >
            <SaveIcon data-icon="inline-start" aria-hidden="true" />
            <span>{stCopy.saveSettingsAction}</span>
          </Button>
        </div>
      )}
      </div>

      {/* 5. Recent Cleanup Runs Card */}
      <Card>
        <CardHeader>
          <CardTitle id="storage-recent-runs-heading" render={<h2 />} className="flex items-center gap-2">
            <HistoryIcon className="text-muted-foreground" aria-hidden="true" />
            <span>{stCopy.recentRunsTitle}</span>
          </CardTitle>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          {recentRuns.length === 0 ? (
            <Empty>
              <EmptyHeader>
                <EmptyMedia variant="icon">
                  <HistoryIcon aria-hidden="true" />
                </EmptyMedia>
                <EmptyTitle>{stCopy.noRunsTitle}</EmptyTitle>
                <EmptyDescription>{stCopy.noRunsDescription}</EmptyDescription>
              </EmptyHeader>
            </Empty>
          ) : (
            <>
              <Card variant="surface" padding="none">
                <Table aria-labelledby="storage-recent-runs-heading" className="density-compact">
                  <TableHeader>
                    <TableRow>
                      <TableHead>{stCopy.recentRunsColTime}</TableHead>
                      <TableHead>{stCopy.recentRunsColTrigger}</TableHead>
                      <TableHead>{stCopy.recentRunsColCategories}</TableHead>
                      <TableHead className="text-end">{stCopy.recentRunsColRemoved}</TableHead>
                      <TableHead className="text-end">{stCopy.recentRunsColFreed}</TableHead>
                      <TableHead className="text-end">{stCopy.recentRunsColDuration}</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {paginatedRuns.map((run) => {
                      const categoriesText = (run.categories ?? [])
                        .map((c) => categoryLabel(c))
                        .join(", ");
                      const summaryText = `${formatDateTime(run.created_at, locale)} · ${triggerLabel(run.trigger)} · ${formatFileSize(run.bytes_freed, locale)}${categoriesText ? ` (${categoriesText})` : ""}`;
                      return (
                        <ContextMenu key={run.id}>
                          <ContextMenuTrigger className="select-text" render={<TableRow />}>
                            <TableCell className="whitespace-nowrap tabular-nums">
                              <time dateTime={toIsoDateTime(run.created_at)}>
                                {formatDateTime(run.created_at, locale)}
                              </time>
                            </TableCell>
                            <TableCell>
                              <Badge variant="outline">{triggerLabel(run.trigger)}</Badge>
                            </TableCell>
                            <TableCell>
                              {categoriesText ? (
                                <Tooltip>
                                  <TooltipTrigger
                                    render={
                                      <span
                                        tabIndex={0}
                                        className="block max-w-52 truncate rounded-sm outline-none focus-visible:ring-3 focus-visible:ring-ring/30"
                                      />
                                    }
                                  >
                                    {categoriesText}
                                  </TooltipTrigger>
                                  <TooltipContent side="bottom" className="max-w-sm">
                                    {categoriesText}
                                  </TooltipContent>
                                </Tooltip>
                              ) : (
                                <span className="text-muted-foreground">—</span>
                              )}
                            </TableCell>
                            <TableCell className="text-end tabular-nums">
                              {interpolate(stCopy.removedSummary, {
                                files: formatNumber(run.files_removed, locale),
                                rows: formatNumber(run.rows_removed, locale),
                              })}
                            </TableCell>
                            <TableCell className="text-end tabular-nums">
                              {formatFileSize(run.bytes_freed, locale)}
                            </TableCell>
                            <TableCell className="text-end tabular-nums">
                              {interpolate(stCopy.unitMs, {
                                ms: formatNumber(run.duration_ms, locale),
                              })}
                            </TableCell>
                          </ContextMenuTrigger>
                          <ContextMenuContent className="min-w-48">
                            <ContextMenuGroup>
                              <ContextMenuLabel className="truncate tabular-nums">
                                {formatDateTime(run.created_at, locale)}
                              </ContextMenuLabel>
                            </ContextMenuGroup>
                            <ContextMenuSeparator />
                            <ContextMenuGroup>
                              <ContextMenuItem onClick={() => void copy(summaryText)}>
                                <CopyIcon aria-hidden="true" />
                                <span>{t.common.copy}</span>
                              </ContextMenuItem>
                            </ContextMenuGroup>
                          </ContextMenuContent>
                        </ContextMenu>
                      );
                    })}
                  </TableBody>
                </Table>
              </Card>
              <ListPagination
                page={safeRunsPage}
                pageSize={RUNS_PAGE_SIZE}
                totalItems={recentRuns.length}
                onPageChange={setRunsPage}
              />
            </>
          )}
        </CardContent>
      </Card>

      {/* Cleanup Confirmation AlertDialog */}
      <ConfirmAlertDialog
        open={confirmCleanupOpen}
        onOpenChange={setConfirmCleanupOpen}
        title={stCopy.confirmCleanupTitle}
        description={stCopy.confirmCleanupDescription}
        confirmLabel={runningCleanup ? stCopy.runningCleanup : stCopy.runCleanupAction}
        confirmIcon={<TrashIcon data-icon="inline-start" aria-hidden="true" />}
        busy={runningCleanup}
        onConfirm={handleExecuteCleanup}
      >
        <div className="flex flex-wrap gap-1.5">
          {selectedCategories.map((cat) => (
            <Badge key={cat} variant="secondary">
              {categoryLabel(cat)}
            </Badge>
          ))}
        </div>
      </ConfirmAlertDialog>
    </div>
  );
}
