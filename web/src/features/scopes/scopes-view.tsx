import * as React from "react";
import { cn } from "cn";
import {
  CloudDownloadIcon,
  RefreshCwIcon,
  SearchIcon,
  ShieldCheckIcon,
  SlidersHorizontalIcon,
  SparklesIcon,
  UserCheckIcon,
  UserIcon,
  UsersIcon,
} from "lucide-react";
import { AccountInlineIndicator } from "@/components/account-badge";
import { ContactName, formatContactNameText } from "@/components/contact-name";
import { ListPagination } from "@/components/list-pagination";
import { LoadErrorAlert } from "@/components/load-error-alert";
import { SectionLoadingSkeleton } from "@/components/loading-state";
import { PageHeader } from "@/components/page-header";
import {
  ResponsiveDialog,
  ResponsiveDialogBody,
  ResponsiveDialogContent,
  ResponsiveDialogDescription,
  ResponsiveDialogFooter,
  ResponsiveDialogHeader,
  ResponsiveDialogTitle,
} from "@/components/responsive-dialog";
import { SearchInput } from "@/components/search-input";
import { ScopeModeBadge } from "@/components/status-badges";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Avatar, AvatarFallback, AvatarImage } from "@/components/ui/avatar";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { ButtonGroup } from "@/components/ui/button-group";
import { Card, CardContent } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import {
  ContextMenu,
  ContextMenuContent,
  ContextMenuGroup,
  ContextMenuItem,
  ContextMenuLabel,
  ContextMenuRadioGroup,
  ContextMenuRadioItem,
  ContextMenuSeparator,
  ContextMenuTrigger,
} from "@/components/ui/context-menu";
import {
  Empty,
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import { HoverCard, HoverCardContent, HoverCardTrigger } from "@/components/ui/hover-card";
import { Kbd, KbdGroup } from "@/components/ui/kbd";
import { Separator } from "@/components/ui/separator";
import { Spinner } from "@/components/ui/spinner";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { toast } from "@/components/ui/toast";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import { useMenuDialogFocusHandoff } from "@/hooks/use-menu-dialog-focus-handoff";
import { formatNumber } from "@/i18n/formatters";
import { initialsFromName } from "@/lib/initials";
import { sanitizeImageSrc } from "@/lib/media-url";
import { matchesSearchQuery } from "@/lib/search-normalize";
import { SUBMIT_SHORTCUT_KEYS } from "@/lib/shortcuts";
import { interpolate, useI18n } from "@/i18n/context";
import {
  api,
  type ScopeDTO,
  type TaskConfirmBy,
  type TaskCreationMode,
  type ThreadMode,
} from "@/lib/api";
import { getCached, invalidateCache, setCached } from "@/lib/swr-cache";
import { usePageShell, useSyncProgress, useWorkspace } from "@/lib/workspace-context";
import {
  ScopeReplyForm,
  type ScopeReplyFormHandle,
  buildScopeUpdatePayload,
  normalizeScopeForEdit,
} from "./scope-reply-form";
import { ScopeWizardDialog } from "./scope-wizard-dialog";

type ScopeFilter = "all" | "checked" | "user" | "group";

const SCOPES_PAGE_SIZE = 25;

export default function ScopesView() {
  const { accounts, activeAccountId, subscribeEvents, startAccountSync } = useWorkspace();
  const { onCompositionEnd, isImeComposing, blockImeEnter } = useImeEnterGuard();
  const syncProgressByAccount = useSyncProgress();
  const { locale, t } = useI18n();

  const scopesCacheKey = `scopes:${activeAccountId ?? "all"}`;
  const [scopes, setScopes] = React.useState<ScopeDTO[]>(
    () => getCached<ScopeDTO[]>(scopesCacheKey)?.data ?? [],
  );
  const [initialLoading, setInitialLoading] = React.useState(
    () => getCached<ScopeDTO[]>(scopesCacheKey) === null,
  );
  const [refreshing, setRefreshing] = React.useState(false);
  const [loadError, setLoadError] = React.useState<string | null>(null);
  const [query, setQuery] = React.useState("");
  const [filter, setFilter] = React.useState<ScopeFilter>("all");
  const [page, setPage] = React.useState(1);
  const [editing, setEditing] = React.useState<ScopeDTO | null>(null);
  const [wizardTarget, setWizardTarget] = React.useState<{
    scope: ScopeDTO;
    label: string;
  } | null>(null);
  const [saving, setSaving] = React.useState(false);
  const scopeFormRef = React.useRef<ScopeReplyFormHandle | null>(null);
  const lastActiveModeRef = React.useRef<Map<string, Exclude<ThreadMode, "ignore">>>(new Map());
  const wsReloadTimerRef = React.useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const reqIdRef = React.useRef(0);
  const activeAccountIdRef = React.useRef(activeAccountId);
  const errorGenericRef = React.useRef(t.common.errorGeneric);

  React.useLayoutEffect(() => {
    activeAccountIdRef.current = activeAccountId;
    errorGenericRef.current = t.common.errorGeneric;
  }, [activeAccountId, t.common.errorGeneric]);

  const openEditPersona = (scope: ScopeDTO) => {
    setEditing(normalizeScopeForEdit(scope));
  };

  const loadScopes = React.useCallback(
    async (opts?: { silent?: boolean; refresh?: boolean }) => {
      const reqId = ++reqIdRef.current;
      const cacheKey = `scopes:${activeAccountId ?? "all"}`;
      const cached = getCached<ScopeDTO[]>(cacheKey);
      if (opts?.refresh) {
        setRefreshing(true);
      } else if (!opts?.silent) {
        if (cached) {
          setScopes(cached.data);
          setInitialLoading(false);
        } else {
          setScopes([]);
          setInitialLoading(true);
        }
      }
      setLoadError(null);
      try {
        const list = await api.scopes.list(activeAccountId);
        if (reqId !== reqIdRef.current) return;
        setCached(cacheKey, list, 60_000);
        setScopes(list);
      } catch (err) {
        if (reqId !== reqIdRef.current) return;
        setLoadError(err instanceof Error ? err.message : errorGenericRef.current);
      } finally {
        if (reqId === reqIdRef.current) {
          setInitialLoading(false);
          setRefreshing(false);
        }
      }
    },
    [activeAccountId],
  );

  React.useEffect(() => {
    void loadScopes();
  }, [loadScopes]);

  React.useEffect(() => {
    return () => {
      if (wsReloadTimerRef.current !== undefined) {
        clearTimeout(wsReloadTimerRef.current);
      }
    };
  }, []);

  React.useEffect(() => {
    return subscribeEvents((event) => {
      if (event.type === "zalo.scopes_updated") {
        const evAid =
          event.account_id ??
          (typeof event.payload.account_id === "string" ? event.payload.account_id : "");
        const evTid = typeof event.payload.thread_id === "string" ? event.payload.thread_id : "";
        const payloadScope =
          event.payload.scope && typeof event.payload.scope === "object"
            ? (event.payload.scope as ScopeDTO)
            : null;
        const evMode =
          typeof event.payload.mode === "string" ? (event.payload.mode as ThreadMode) : null;
        const hasValidMode =
          evMode === "ignore" ||
          evMode === "observe" ||
          evMode === "copilot" ||
          evMode === "autonomous";
        const evTakeoverUntil =
          typeof event.payload.takeover_until === "number"
            ? event.payload.takeover_until
            : null;
        const evAllowAutoTask =
          typeof event.payload.allow_auto_task === "boolean"
            ? event.payload.allow_auto_task
            : null;
        const evTaskCreationMode: TaskCreationMode | null =
          event.payload.task_creation_mode === "auto" ||
          event.payload.task_creation_mode === "confirm"
            ? event.payload.task_creation_mode
            : null;
        const evTaskConfirmBy: TaskConfirmBy | null =
          event.payload.task_confirm_by === "assignee" ||
          event.payload.task_confirm_by === "requester"
            ? event.payload.task_confirm_by
            : null;

        if (payloadScope && payloadScope.account_id && payloadScope.thread_id) {
          invalidateCache("scopes:");
          if (activeAccountId && payloadScope.account_id !== activeAccountId) return;
          React.startTransition(() => {
            setScopes((prev) => {
              const exists = prev.some(
                (s) =>
                  s.account_id === payloadScope.account_id &&
                  s.thread_id === payloadScope.thread_id,
              );
              return exists
                ? prev.map((s) =>
                    s.account_id === payloadScope.account_id &&
                    s.thread_id === payloadScope.thread_id
                      ? payloadScope
                      : s,
                  )
                : [payloadScope, ...prev];
            });
          });
          return;
        }
        if (
          evAid &&
          evTid &&
          (hasValidMode ||
            evTakeoverUntil !== null ||
            evAllowAutoTask !== null ||
            evTaskCreationMode !== null ||
            evTaskConfirmBy !== null)
        ) {
          invalidateCache("scopes:");
          if (activeAccountId && evAid !== activeAccountId) return;
          React.startTransition(() => {
            setScopes((prev) =>
              prev.map((s) =>
                s.account_id === evAid && s.thread_id === evTid
                  ? {
                      ...s,
                      ...(hasValidMode ? { mode: evMode } : {}),
                      ...(evTakeoverUntil !== null ? { takeover_until: evTakeoverUntil } : {}),
                      ...(evAllowAutoTask !== null ? { allow_auto_task: evAllowAutoTask } : {}),
                      ...(evTaskCreationMode !== null
                        ? { task_creation_mode: evTaskCreationMode }
                        : {}),
                      ...(evTaskConfirmBy !== null
                        ? { task_confirm_by: evTaskConfirmBy }
                        : {}),
                    }
                  : s,
              ),
            );
          });
          return;
        }
      }

      if (
        event.type === "zalo.scopes_updated" ||
        (event.type === "zalo.sync_progress" && event.payload.done === true) ||
        event.type === "system.resync_required"
      ) {
        if (wsReloadTimerRef.current !== undefined) {
          clearTimeout(wsReloadTimerRef.current);
        }
        wsReloadTimerRef.current = setTimeout(() => {
          wsReloadTimerRef.current = undefined;
          void loadScopes({ silent: true });
        }, 180);
      }
    });
  }, [subscribeEvents, activeAccountId, loadScopes]);

  const connectedTargetAccounts = React.useMemo(
    () =>
      accounts.filter(
        (a) =>
          a.status === "connected" && (activeAccountId === null || a.id === activeAccountId),
      ),
    [accounts, activeAccountId],
  );

  const activeSyncState = React.useMemo(() => {
    for (const acc of connectedTargetAccounts) {
      const state = syncProgressByAccount[acc.id];
      if (state && !state.done) {
        return state;
      }
    }
    return null;
  }, [connectedTargetAccounts, syncProgressByAccount]);

  const syncing = activeSyncState !== null;
  const syncButtonLabel = activeSyncState
    ? (t.scopes.syncPhases[activeSyncState.phase as keyof typeof t.scopes.syncPhases] ??
      t.scopes.syncingLabel)
    : t.scopes.syncThreadsAction;

  const handleSyncThreads = async () => {
    if (connectedTargetAccounts.length === 0 || syncing) return;
    await startAccountSync(
      connectedTargetAccounts.map((a) => a.id),
      "sync",
    );
  };

  const accountMap = React.useMemo(
    () => new Map(accounts.map((a) => [a.id, a])),
    [accounts],
  );
  const showAccountIndicator = accounts.length > 1 && activeAccountId === null;

  const counts = React.useMemo(() => {
    let checked = 0;
    let direct = 0;
    let groups = 0;
    for (const s of scopes) {
      if (s.mode !== "ignore") checked++;
      if (s.thread_type === "group") groups++;
      else direct++;
    }
    return { all: scopes.length, checked, direct, groups };
  }, [scopes]);

  const activeFilterBreadcrumb = React.useMemo(() => {
    switch (filter) {
      case "checked":
        return interpolate(t.scopes.filterChecked, { count: formatNumber(counts.checked, locale) });
      case "user":
        return interpolate(t.scopes.filterDirect, { count: formatNumber(counts.direct, locale) });
      case "group":
        return interpolate(t.scopes.filterGroups, { count: formatNumber(counts.groups, locale) });
      default:
        return null;
    }
  }, [filter, counts.checked, counts.direct, counts.groups, locale, t.scopes]);

  usePageShell({ route: "scopes", subBreadcrumb: activeFilterBreadcrumb });

  const deferredQuery = React.useDeferredValue(query);
  const filtered = React.useMemo(() => {
    return scopes.filter((s) => {
      if (filter === "checked" && s.mode === "ignore") return false;
      if (filter === "user" && s.thread_type !== "user") return false;
      if (filter === "group" && s.thread_type !== "group") return false;
      return matchesSearchQuery(
        deferredQuery,
        s.display_name,
        s.alias,
        s.original_name,
        s.thread_id,
        accountMap.get(s.account_id)?.label,
      );
    });
  }, [scopes, deferredQuery, filter, accountMap]);

  React.useEffect(() => {
    setPage(1);
  }, [filter, deferredQuery, activeAccountId]);

  const totalPages = Math.max(1, Math.ceil(filtered.length / SCOPES_PAGE_SIZE));
  const safePage = Math.min(page, totalPages);

  React.useEffect(() => {
    if (page > totalPages) setPage(totalPages);
  }, [page, totalPages]);

  const [busyModeKeys, setBusyModeKeys] = React.useState<Set<string>>(() => new Set());
  const modeSeqByKeyRef = React.useRef<Map<string, number>>(new Map());
  const { runDialogAction, menuFinalFocus } = useMenuDialogFocusHandoff();

  const paginatedScopes = React.useMemo(() => {
    const start = (safePage - 1) * SCOPES_PAGE_SIZE;
    return filtered.slice(start, start + SCOPES_PAGE_SIZE);
  }, [filtered, safePage]);

  const handleModeChange = async (scope: ScopeDTO, nextMode: ThreadMode) => {
    const key = `${scope.account_id}:${scope.thread_id}`;
    const reqAccountId = activeAccountIdRef.current;
    const seq = (modeSeqByKeyRef.current.get(key) ?? 0) + 1;
    modeSeqByKeyRef.current.set(key, seq);
    setBusyModeKeys((prev) => {
      const next = new Set(prev);
      next.add(key);
      return next;
    });
    if (nextMode !== "ignore") {
      lastActiveModeRef.current.set(key, nextMode);
    } else if (scope.mode !== "ignore") {
      lastActiveModeRef.current.set(key, scope.mode);
    }
    setScopes((prev) =>
      prev.map((item) =>
        item.account_id === scope.account_id && item.thread_id === scope.thread_id
          ? { ...item, mode: nextMode }
          : item,
      ),
    );
    try {
      const res = await api.scopes.update(scope.account_id, scope.thread_id, {
        mode: nextMode,
        thread_type: scope.thread_type,
      });
      invalidateCache("scopes:");
      if (modeSeqByKeyRef.current.get(key) !== seq) return;
      if (activeAccountIdRef.current !== reqAccountId) return;
      setScopes((prev) =>
        prev.map((item) =>
          item.account_id === res.scope.account_id && item.thread_id === res.scope.thread_id
            ? res.scope
            : item,
        ),
      );
    } catch (err) {
      if (modeSeqByKeyRef.current.get(key) !== seq) return;
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
      if (activeAccountIdRef.current === reqAccountId) {
        void loadScopes({ silent: true });
      }
    } finally {
      if (modeSeqByKeyRef.current.get(key) === seq) {
        setBusyModeKeys((prev) => {
          const next = new Set(prev);
          next.delete(key);
          return next;
        });
      }
    }
  };

  const handleToggleRead = (scope: ScopeDTO, checked: boolean) => {
    const key = `${scope.account_id}:${scope.thread_id}`;
    const nextMode: ThreadMode = checked
      ? (lastActiveModeRef.current.get(key) ?? "observe")
      : "ignore";
    void handleModeChange(scope, nextMode);
  };

  const persistScopeUpdate = async (
    nextScope: ScopeDTO,
    opts?: { fromWizard?: boolean },
  ): Promise<boolean> => {
    const scopeToSave = nextScope;
    if (
      scopeToSave.quiet_hours?.enabled &&
      (scopeToSave.quiet_hours.start || "22:00") === (scopeToSave.quiet_hours.end || "07:00")
    ) {
      toast.add({ title: t.scopes.quietHoursSameTimeError, type: "warning" });
      if (!opts?.fromWizard) {
        scopeFormRef.current?.focusQuietStart();
      }
      return false;
    }
    const reqAccountId = activeAccountIdRef.current;
    const payload = buildScopeUpdatePayload(scopeToSave);
    setSaving(true);
    try {
      const res = await api.scopes.update(scopeToSave.account_id, scopeToSave.thread_id, payload);
      invalidateCache("scopes:");
      if (activeAccountIdRef.current === reqAccountId) {
        setScopes((prev) =>
          prev.map((item) =>
            item.account_id === res.scope.account_id && item.thread_id === res.scope.thread_id
              ? res.scope
              : item,
          ),
        );
      }
      toast.add({ title: t.common.savedToast, type: "success" });
      return true;
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
      return false;
    } finally {
      setSaving(false);
    }
  };

  const handleSavePersona = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (!editing) return;
    const ok = await persistScopeUpdate(editing);
    if (ok) {
      setEditing(null);
    }
  };

  const handleSaveWizard = async (nextScope: ScopeDTO) => {
    const ok = await persistScopeUpdate(nextScope, { fromWizard: true });
    if (ok) {
      setWizardTarget(null);
    }
  };

  return (
    <div className="flex w-full min-w-0 flex-col gap-6">
      <PageHeader
        eyebrow={t.scopes.eyebrow}
        title={t.scopes.title}
        subtitle={t.scopes.subtitle}
        actions={
          <ButtonGroup>
            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={initialLoading || refreshing}
              onClick={() => void loadScopes({ refresh: true })}
            >
              {refreshing ? (
                <Spinner data-icon="inline-start" />
              ) : (
                <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
              )}
              <span>{t.common.refresh}</span>
            </Button>
            {connectedTargetAccounts.length > 0 ? (
              <Button
                type="button"
                variant="outline"
                size="sm"
                disabled={syncing}
                onClick={() => void handleSyncThreads()}
              >
                {syncing ? (
                  <Spinner data-icon="inline-start" />
                ) : (
                  <CloudDownloadIcon data-icon="inline-start" aria-hidden="true" />
                )}
                <span>{syncButtonLabel}</span>
              </Button>
            ) : null}
          </ButtonGroup>
        }
      />

      <Alert>
        <ShieldCheckIcon aria-hidden="true" />
        <AlertTitle>{t.scopes.optInTitle}</AlertTitle>
        <AlertDescription>{t.scopes.optInNotice}</AlertDescription>
      </Alert>

      {loadError ? (
        <LoadErrorAlert
          message={loadError}
          onRetry={() => void loadScopes(scopes.length > 0 ? { refresh: true } : undefined)}
        />
      ) : null}

      {scopes.length > 0 ? (
        <div className="flex flex-wrap items-center justify-between gap-3">
          <ToggleGroup<ScopeFilter>
            size="sm"
            variant="outline"
            spacing={0}
            aria-label={t.scopes.colThread}
            value={[filter]}
            onValueChange={(vals) => {
              const next = vals[0];
              if (next) setFilter(next);
            }}
          >
            <ToggleGroupItem value="all" className="tabular-nums">
              {interpolate(t.scopes.filterAll, { count: formatNumber(counts.all, locale) })}
            </ToggleGroupItem>
            <ToggleGroupItem value="checked" className="tabular-nums">
              {interpolate(t.scopes.filterChecked, { count: formatNumber(counts.checked, locale) })}
            </ToggleGroupItem>
            <ToggleGroupItem value="user" className="tabular-nums">
              {interpolate(t.scopes.filterDirect, { count: formatNumber(counts.direct, locale) })}
            </ToggleGroupItem>
            <ToggleGroupItem value="group" className="tabular-nums">
              {interpolate(t.scopes.filterGroups, { count: formatNumber(counts.groups, locale) })}
            </ToggleGroupItem>
          </ToggleGroup>

          <SearchInput
            value={query}
            onValueChange={setQuery}
            placeholder={t.scopes.searchPlaceholder}
            className="w-full sm:w-72"
          />
        </div>
      ) : null}

      {initialLoading && scopes.length === 0 ? (
        <SectionLoadingSkeleton variant="table" rows={4} />
      ) : loadError && scopes.length === 0 ? null : filtered.length === 0 ? (
        <Empty>
          <EmptyHeader>
            <EmptyMedia variant="icon">
              {scopes.length === 0 ? (
                <SlidersHorizontalIcon aria-hidden="true" />
              ) : (
                <SearchIcon aria-hidden="true" />
              )}
            </EmptyMedia>
            <EmptyTitle>
              {scopes.length === 0 ? t.scopes.noScopesTitle : t.scopes.noFilterMatchesTitle}
            </EmptyTitle>
            <EmptyDescription>
              {scopes.length === 0
                ? t.scopes.noScopesDescription
                : t.scopes.noFilterMatchesDescription}
            </EmptyDescription>
          </EmptyHeader>
          {scopes.length === 0 && connectedTargetAccounts.length > 0 ? (
            <EmptyContent>
              <Button
                type="button"
                variant="outline"
                size="sm"
                disabled={syncing}
                onClick={() => void handleSyncThreads()}
              >
                {syncing ? (
                  <Spinner data-icon="inline-start" />
                ) : (
                  <CloudDownloadIcon data-icon="inline-start" aria-hidden="true" />
                )}
                <span>{syncButtonLabel}</span>
              </Button>
            </EmptyContent>
          ) : scopes.length > 0 ? (
            <EmptyContent>
              <Button
                type="button"
                variant="outline"
                size="sm"
                onClick={() => {
                  setFilter("all");
                  setQuery("");
                }}
              >
                {t.common.clearFilters}
              </Button>
            </EmptyContent>
          ) : null}
        </Empty>
      ) : (
        <div className="flex flex-col gap-4">
        <Card padding="none">
          <CardContent padding="none">
            <Table aria-label={t.scopes.title} className="density-compact">
            <TableHeader>
              <TableRow>
                <TableHead className="w-12">{t.scopes.colRead}</TableHead>
                <TableHead>{t.scopes.colThread}</TableHead>
                {showAccountIndicator ? (
                  <TableHead>{t.scopes.colAccount}</TableHead>
                ) : null}
                <TableHead>{t.scopes.colMode}</TableHead>
                <TableHead>{t.scopes.colPersona}</TableHead>
                <TableHead>{t.scopes.colPermissions}</TableHead>
                <TableHead className="text-end">{t.common.actions}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {paginatedScopes.map((scope) => {
                const isChecked = scope.mode !== "ignore";
                const threadLabel =
                  scope.thread_type === "user"
                    ? formatContactNameText({
                        displayName: scope.display_name,
                        alias: scope.alias,
                        originalName: scope.original_name,
                        fallback: scope.thread_id,
                      })
                    : scope.display_name || scope.thread_id;
                const hasResolvedName =
                  threadLabel.trim() !== "" && threadLabel.trim() !== scope.thread_id;
                const roleLabel =
                  t.scopes.roles[scope.relation_role as keyof typeof t.scopes.roles] ??
                  scope.relation_role;
                const pronounLabel =
                  t.scopes.pronouns[scope.pronouns_profile as keyof typeof t.scopes.pronouns] ??
                  scope.pronouns_profile;
                const hasCustomPrompt = Boolean(scope.custom_prompt && scope.custom_prompt.trim() !== "");
                const toneLabel =
                  scope.reply_tone && scope.reply_tone in t.scopes.replyTones
                    ? t.scopes.replyTones[scope.reply_tone as keyof typeof t.scopes.replyTones]
                    : null;
                const lengthLabel =
                  scope.reply_length && scope.reply_length in t.scopes.replyLengths
                    ? t.scopes.replyLengths[scope.reply_length as keyof typeof t.scopes.replyLengths]
                    : null;
                const rowKey = `${scope.account_id}:${scope.thread_id}`;
                const rowBusy = busyModeKeys.has(rowKey);
                const safeAvatarUrl = sanitizeImageSrc(scope.avatar_url);
                return (
                  <ContextMenu key={rowKey}>
                    <ContextMenuTrigger className="select-text" render={<TableRow />}>
                    <TableCell>
                      <Checkbox
                        checked={isChecked}
                        disabled={rowBusy}
                        aria-label={interpolate(t.scopes.toggleReadAria, { name: threadLabel })}
                        onCheckedChange={(nextChecked) => handleToggleRead(scope, nextChecked)}
                      />
                    </TableCell>
                    <TableCell>
                      <div className="flex items-center gap-2.5">
                        <Avatar>
                          {safeAvatarUrl ? <AvatarImage src={safeAvatarUrl} alt="" /> : null}
                          <AvatarFallback>
                            {hasResolvedName ? (
                              initialsFromName(threadLabel)
                            ) : scope.thread_type === "group" ? (
                              <UsersIcon aria-hidden="true" />
                            ) : (
                              <UserIcon aria-hidden="true" />
                            )}
                          </AvatarFallback>
                        </Avatar>
                        <div className="max-w-56 min-w-0 lg:max-w-80 xl:max-w-md 2xl:max-w-xl">
                          <p
                            className={cn(
                              "truncate font-medium",
                              !hasResolvedName && "font-mono text-sm",
                            )}
                          >
                            {scope.thread_type === "user" ? (
                              <ContactName
                                displayName={scope.display_name}
                                alias={scope.alias}
                                originalName={scope.original_name}
                                fallback={scope.thread_id}
                              />
                            ) : (
                              threadLabel
                            )}
                          </p>
                          <p className="truncate font-mono text-xs text-muted-foreground">
                            {hasResolvedName
                              ? `${t.scopes.threadTypes[scope.thread_type]} · ${scope.thread_id}`
                              : t.scopes.threadTypes[scope.thread_type]}
                          </p>
                        </div>
                      </div>
                    </TableCell>
                    {showAccountIndicator ? (
                      <TableCell>
                        {(() => {
                          const scopeAccount = accountMap.get(scope.account_id);
                          return scopeAccount ? (
                            <AccountInlineIndicator account={scopeAccount} />
                          ) : (
                            <span className="truncate text-xs text-muted-foreground">
                              {scope.account_id}
                            </span>
                          );
                        })()}
                      </TableCell>
                    ) : null}
                    <TableCell>
                      {isChecked ? (
                        <ToggleGroup<ThreadMode>
                          size="xs"
                          variant="outline"
                          spacing={0}
                          disabled={rowBusy}
                          aria-label={interpolate(t.scopes.modeAria, { name: threadLabel })}
                          value={[scope.mode]}
                          onValueChange={(vals) => {
                            const next = vals[0];
                            if (next) void handleModeChange(scope, next);
                          }}
                        >
                          <Tooltip>
                            <TooltipTrigger render={<ToggleGroupItem value="observe" />}>
                              {t.scopes.modeObserve}
                            </TooltipTrigger>
                            <TooltipContent>{t.scopes.modeHints.observe}</TooltipContent>
                          </Tooltip>
                          <Tooltip>
                            <TooltipTrigger render={<ToggleGroupItem value="copilot" />}>
                              {t.scopes.modeCopilot}
                            </TooltipTrigger>
                            <TooltipContent>{t.scopes.modeHints.copilot}</TooltipContent>
                          </Tooltip>
                          <Tooltip>
                            <TooltipTrigger render={<ToggleGroupItem value="autonomous" />}>
                              {t.scopes.modeAutonomous}
                            </TooltipTrigger>
                            <TooltipContent>{t.scopes.modeHints.autonomous}</TooltipContent>
                          </Tooltip>
                        </ToggleGroup>
                      ) : (
                        <ScopeModeBadge mode="ignore" />
                      )}
                    </TableCell>
                    <TableCell>
                      <div className="flex flex-wrap gap-1">
                        <Badge variant="secondary">{roleLabel}</Badge>
                        <Badge variant="outline">{pronounLabel}</Badge>
                        {hasCustomPrompt ? (
                          <HoverCard>
                            <HoverCardTrigger
                              render={
                                <Badge
                                  variant="outline"
                                  tabIndex={0}
                                  className="cursor-default"
                                />
                              }
                            >
                              <SparklesIcon data-icon="inline-start" aria-hidden="true" />
                              <span>{t.scopes.customPromptBadge}</span>
                            </HoverCardTrigger>
                            <HoverCardContent align="start" className="flex flex-col gap-2">
                              <p className="text-xs font-medium text-foreground">
                                {t.scopes.customPromptBadge}
                              </p>
                              <p className="line-clamp-4 text-xs whitespace-pre-wrap text-muted-foreground">
                                {scope.custom_prompt}
                              </p>
                              {toneLabel || lengthLabel ? (
                                <>
                                  <Separator />
                                  <div className="flex flex-wrap gap-1">
                                    {toneLabel ? (
                                      <Badge variant="secondary">{toneLabel}</Badge>
                                    ) : null}
                                    {lengthLabel ? (
                                      <Badge variant="outline">{lengthLabel}</Badge>
                                    ) : null}
                                  </div>
                                </>
                              ) : null}
                            </HoverCardContent>
                          </HoverCard>
                        ) : null}
                      </div>
                    </TableCell>
                    <TableCell>
                      {scope.allow_status_query ? (
                        <Badge variant="secondary">
                          <UserCheckIcon data-icon="inline-start" aria-hidden="true" />
                          <span>{t.scopes.aclBadge}</span>
                        </Badge>
                      ) : (
                        <span className="text-muted-foreground">—</span>
                      )}
                    </TableCell>
                    <TableCell className="text-end">
                      <ButtonGroup className="ms-auto">
                        <Tooltip>
                          <TooltipTrigger
                            render={
                              <Button
                                type="button"
                                variant="outline"
                                size="icon-xs"
                                aria-label={interpolate(t.scopes.guidedSetupAria, {
                                  name: threadLabel,
                                })}
                                onClick={() =>
                                  setWizardTarget({
                                    scope: normalizeScopeForEdit(scope),
                                    label: threadLabel,
                                  })
                                }
                              />
                            }
                          >
                            <SparklesIcon aria-hidden="true" />
                          </TooltipTrigger>
                          <TooltipContent>{t.scopes.guidedSetupAction}</TooltipContent>
                        </Tooltip>
                        <Button
                          type="button"
                          variant="outline"
                          size="xs"
                          aria-label={interpolate(t.scopes.editPersonaAria, { name: threadLabel })}
                          onClick={() => openEditPersona(scope)}
                        >
                          <SlidersHorizontalIcon data-icon="inline-start" aria-hidden="true" />
                          <span>{t.scopes.editPersona}</span>
                        </Button>
                      </ButtonGroup>
                    </TableCell>
                    </ContextMenuTrigger>
                    <ContextMenuContent finalFocus={menuFinalFocus}>
                      <ContextMenuGroup>
                        <ContextMenuItem
                          onClick={() =>
                            runDialogAction(() =>
                              setWizardTarget({
                                scope: normalizeScopeForEdit(scope),
                                label: threadLabel,
                              }),
                            )
                          }
                        >
                          <SparklesIcon aria-hidden="true" />
                          <span>{t.scopes.guidedSetupAction}</span>
                        </ContextMenuItem>
                        <ContextMenuItem
                          onClick={() => runDialogAction(() => openEditPersona(scope))}
                        >
                          <SlidersHorizontalIcon aria-hidden="true" />
                          <span>{t.scopes.editPersona}</span>
                        </ContextMenuItem>
                      </ContextMenuGroup>
                      <ContextMenuSeparator />
                      <ContextMenuGroup>
                        <ContextMenuLabel>{t.scopes.colMode}</ContextMenuLabel>
                        <ContextMenuRadioGroup<ThreadMode>
                          value={scope.mode}
                          onValueChange={(nextMode) => {
                            void handleModeChange(scope, nextMode);
                          }}
                        >
                          <ContextMenuRadioItem value="ignore" disabled={rowBusy}>
                            {t.scopes.modeIgnore}
                          </ContextMenuRadioItem>
                          <ContextMenuRadioItem value="observe" disabled={rowBusy}>
                            {t.scopes.modeObserve}
                          </ContextMenuRadioItem>
                          <ContextMenuRadioItem value="copilot" disabled={rowBusy}>
                            {t.scopes.modeCopilot}
                          </ContextMenuRadioItem>
                          <ContextMenuRadioItem value="autonomous" disabled={rowBusy}>
                            {t.scopes.modeAutonomous}
                          </ContextMenuRadioItem>
                        </ContextMenuRadioGroup>
                      </ContextMenuGroup>
                    </ContextMenuContent>
                  </ContextMenu>
                );
              })}
            </TableBody>
            </Table>
          </CardContent>
        </Card>
        <ListPagination
          page={safePage}
          pageSize={SCOPES_PAGE_SIZE}
          totalItems={filtered.length}
          onPageChange={setPage}
        />
        </div>
      )}

      <ResponsiveDialog
        open={editing !== null}
        busy={saving}
        onOpenChange={(open) => !open && setEditing(null)}
      >
        <ResponsiveDialogContent
          className="sm:max-w-xl"
          initialFocus={() => {
            scopeFormRef.current?.focusPrimary();
            return false;
          }}
        >
          <ResponsiveDialogHeader>
            <div className="flex flex-wrap items-center gap-2">
              <ResponsiveDialogTitle>{t.scopes.personaDialogTitle}</ResponsiveDialogTitle>
              {editing ? (
                <Badge variant="secondary" className="max-w-52">
                  <span className="truncate">{editing.display_name || editing.thread_id}</span>
                </Badge>
              ) : null}
            </div>
            <ResponsiveDialogDescription>
              {t.scopes.personaDialogDescription}
            </ResponsiveDialogDescription>
          </ResponsiveDialogHeader>
          <ResponsiveDialogBody>
            {editing ? (
              <form
                id="edit-persona-form"
                noValidate
                onCompositionEnd={onCompositionEnd}
                onKeyDown={(e) => {
                  blockImeEnter(e);
                  if (
                    e.key === "Enter" &&
                    (e.metaKey || e.ctrlKey) &&
                    !isImeComposing(e) &&
                    !saving
                  ) {
                    e.preventDefault();
                    e.currentTarget.requestSubmit();
                  }
                }}
                onSubmit={handleSavePersona}
              >
                <ScopeReplyForm
                  ref={scopeFormRef}
                  value={editing}
                  onChange={setEditing}
                  idPrefix="scope-dialog"
                  layout="dialog"
                  showMode
                  disabled={saving}
                />
              </form>
            ) : null}
          </ResponsiveDialogBody>
          <ResponsiveDialogFooter showCloseButton closeLabel={t.common.cancel}>
            <KbdGroup className="me-auto hidden self-center sm:inline-flex">
              {SUBMIT_SHORTCUT_KEYS.map((key) => (
                <Kbd key={key}>{key}</Kbd>
              ))}
            </KbdGroup>
            <Button type="submit" form="edit-persona-form" variant="brand" disabled={saving}>
              {saving ? <Spinner data-icon="inline-start" /> : null}
              <span>{t.common.save}</span>
            </Button>
          </ResponsiveDialogFooter>
        </ResponsiveDialogContent>
      </ResponsiveDialog>

      <ScopeWizardDialog
        scope={wizardTarget?.scope ?? null}
        threadLabel={wizardTarget?.label ?? ""}
        saving={saving}
        onClose={() => setWizardTarget(null)}
        onSave={handleSaveWizard}
        onOpenFullForm={(nextScope) => {
          setWizardTarget(null);
          openEditPersona(nextScope);
        }}
      />
    </div>
  );
}
