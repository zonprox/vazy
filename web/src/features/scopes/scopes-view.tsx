import * as React from "react";
import { cn } from "cn";
import {
  RefreshCwIcon,
  ShieldCheckIcon,
  SlidersHorizontalIcon,
  SparklesIcon,
  UserCheckIcon,
  UserIcon,
  UsersIcon,
} from "lucide-react";
import { AccountBadge } from "@/components/account-badge";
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
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Avatar, AvatarFallback, AvatarImage } from "@/components/ui/avatar";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { ButtonGroup } from "@/components/ui/button-group";
import { Card } from "@/components/ui/card";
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
import { matchesSearchQuery } from "@/lib/search-normalize";
import { interpolate, useI18n } from "@/i18n/context";
import {
  api,
  type ScopeDTO,
  type TaskConfirmBy,
  type TaskCreationMode,
  type ThreadMode,
} from "@/lib/api";
import { getCached, invalidateCache, setCached } from "@/lib/swr-cache";
import { useSyncProgress, useWorkspace } from "@/lib/workspace-context";
import {
  ScopeReplyForm,
  buildScopeUpdatePayload,
  normalizeScopeForEdit,
} from "./scope-reply-form";
import { ScopeWizardDialog } from "./scope-wizard-dialog";

type ScopeFilter = "all" | "checked" | "user" | "group";

const SCOPES_PAGE_SIZE = 25;

export default function ScopesView() {
  const { accounts, activeAccountId, subscribeEvents, startAccountSync } = useWorkspace();
  const { onCompositionEnd, blockImeEnter } = useImeEnterGuard();
  const syncProgressByAccount = useSyncProgress();
  const { t } = useI18n();

  const scopesCacheKey = `scopes:${activeAccountId ?? "all"}`;
  const [scopes, setScopes] = React.useState<ScopeDTO[]>(
    () => getCached<ScopeDTO[]>(scopesCacheKey)?.data ?? [],
  );
  const [loading, setLoading] = React.useState(
    () => getCached<ScopeDTO[]>(scopesCacheKey) === null,
  );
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
  const lastActiveModeRef = React.useRef<Map<string, Exclude<ThreadMode, "ignore">>>(new Map());
  const wsReloadTimerRef = React.useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const reqIdRef = React.useRef(0);

  const openEditPersona = (scope: ScopeDTO) => {
    setEditing(normalizeScopeForEdit(scope));
  };

  const loadScopes = React.useCallback(
    async (opts?: { silent?: boolean }) => {
      const reqId = ++reqIdRef.current;
      const cacheKey = `scopes:${activeAccountId ?? "all"}`;
      const cached = getCached<ScopeDTO[]>(cacheKey);
      if (cached) {
        setScopes(cached.data);
        if (!opts?.silent) setLoading(false);
      } else if (!opts?.silent) {
        setScopes([]);
        setLoading(true);
      }
      setLoadError(null);
      try {
        const list = await api.scopes.list(activeAccountId);
        setCached(cacheKey, list, 60_000);
        if (reqId !== reqIdRef.current) return;
        setScopes(list);
      } catch (err) {
        if (reqId !== reqIdRef.current) return;
        setLoadError(err instanceof Error ? err.message : t.common.errorGeneric);
      } finally {
        if (reqId === reqIdRef.current) {
          setLoading(false);
        }
      }
    },
    [activeAccountId, t.common.errorGeneric],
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
          if (activeAccountId && payloadScope.account_id !== activeAccountId) return;
          const key = `scopes:${activeAccountId ?? "all"}`;
          React.startTransition(() => {
            setScopes((prev) => {
              const exists = prev.some(
                (s) =>
                  s.account_id === payloadScope.account_id &&
                  s.thread_id === payloadScope.thread_id,
              );
              const next = exists
                ? prev.map((s) =>
                    s.account_id === payloadScope.account_id &&
                    s.thread_id === payloadScope.thread_id
                      ? payloadScope
                      : s,
                  )
                : [payloadScope, ...prev];
              setCached(key, next, 60_000);
              return next;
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
          if (activeAccountId && evAid !== activeAccountId) return;
          const key = `scopes:${activeAccountId ?? "all"}`;
          React.startTransition(() => {
            setScopes((prev) => {
              const next = prev.map((s) =>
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
              );
              setCached(key, next, 60_000);
              return next;
            });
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

  const paginatedScopes = React.useMemo(() => {
    const start = (safePage - 1) * SCOPES_PAGE_SIZE;
    return filtered.slice(start, start + SCOPES_PAGE_SIZE);
  }, [filtered, safePage]);

  const handleModeChange = async (scope: ScopeDTO, nextMode: ThreadMode) => {
    const key = `${scope.account_id}:${scope.thread_id}`;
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
      setScopes((prev) => {
        const next = prev.map((item) =>
          item.account_id === res.scope.account_id && item.thread_id === res.scope.thread_id
            ? res.scope
            : item,
        );
        setCached(scopesCacheKey, next, 60_000);
        return next;
      });
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
      void loadScopes();
    }
  };

  const handleToggleRead = (scope: ScopeDTO, checked: boolean) => {
    const key = `${scope.account_id}:${scope.thread_id}`;
    const nextMode: ThreadMode = checked
      ? (lastActiveModeRef.current.get(key) ?? "observe")
      : "ignore";
    void handleModeChange(scope, nextMode);
  };

  const persistScopeUpdate = async (nextScope: ScopeDTO): Promise<boolean> => {
    const payload = buildScopeUpdatePayload(nextScope);
    setSaving(true);
    try {
      const res = await api.scopes.update(nextScope.account_id, nextScope.thread_id, payload);
      invalidateCache("scopes:");
      setScopes((prev) => {
        const next = prev.map((item) =>
          item.account_id === res.scope.account_id && item.thread_id === res.scope.thread_id
            ? res.scope
            : item,
        );
        setCached(scopesCacheKey, next, 60_000);
        return next;
      });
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
    const ok = await persistScopeUpdate(nextScope);
    if (ok) {
      setWizardTarget(null);
    }
  };

  return (
    <div className="flex flex-col gap-6">
      <PageHeader
        eyebrow={t.scopes.eyebrow}
        title={t.scopes.title}
        subtitle={t.scopes.subtitle}
        actions={
          connectedTargetAccounts.length > 0 ? (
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
                <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
              )}
              <span>{syncButtonLabel}</span>
            </Button>
          ) : undefined
        }
      />

      <Alert>
        <ShieldCheckIcon aria-hidden="true" />
        <AlertDescription>{t.scopes.optInNotice}</AlertDescription>
      </Alert>

      {scopes.length > 0 ? (
        <div className="flex flex-wrap items-center justify-between gap-3">
          <ToggleGroup
            size="sm"
            variant="outline"
            spacing={0}
            aria-label={t.scopes.colThread}
            value={[filter]}
            onValueChange={(vals) => {
              const next = vals[0] as ScopeFilter | undefined;
              if (next) setFilter(next);
            }}
          >
            <ToggleGroupItem value="all" className="tabular-nums">
              {interpolate(t.scopes.filterAll, { count: counts.all })}
            </ToggleGroupItem>
            <ToggleGroupItem value="checked" className="tabular-nums">
              {interpolate(t.scopes.filterChecked, { count: counts.checked })}
            </ToggleGroupItem>
            <ToggleGroupItem value="user" className="tabular-nums">
              {interpolate(t.scopes.filterDirect, { count: counts.direct })}
            </ToggleGroupItem>
            <ToggleGroupItem value="group" className="tabular-nums">
              {interpolate(t.scopes.filterGroups, { count: counts.groups })}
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

      {loadError ? (
        <LoadErrorAlert message={loadError} onRetry={() => void loadScopes()} />
      ) : null}

      {loading && scopes.length === 0 ? (
        <SectionLoadingSkeleton variant="table" rows={4} />
      ) : loadError && scopes.length === 0 ? null : filtered.length === 0 ? (
        <Empty>
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <SlidersHorizontalIcon aria-hidden="true" />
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
                  <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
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
        <Card className="py-0">
          <Table aria-label={t.scopes.title} className="density-compact">
            <TableHeader>
              <TableRow>
                <TableHead className="w-12">{t.scopes.colRead}</TableHead>
                <TableHead>{t.scopes.colThread}</TableHead>
                <TableHead>{t.scopes.colAccount}</TableHead>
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
                return (
                  <ContextMenu key={`${scope.account_id}:${scope.thread_id}`}>
                    <ContextMenuTrigger className="select-text" render={<TableRow />}>
                    <TableCell>
                      <Checkbox
                        checked={isChecked}
                        aria-label={interpolate(t.scopes.toggleReadAria, { name: threadLabel })}
                        onCheckedChange={(nextChecked) => handleToggleRead(scope, nextChecked)}
                      />
                    </TableCell>
                    <TableCell>
                      <div className="flex items-center gap-2.5">
                        <Avatar className="size-8 shrink-0">
                          {scope.avatar_url ? (
                            <AvatarImage src={scope.avatar_url} alt="" />
                          ) : null}
                          <AvatarFallback>
                            {hasResolvedName ? (
                              threadLabel.slice(0, 2).toUpperCase()
                            ) : scope.thread_type === "group" ? (
                              <UsersIcon aria-hidden="true" />
                            ) : (
                              <UserIcon aria-hidden="true" />
                            )}
                          </AvatarFallback>
                        </Avatar>
                        <div className="max-w-36 min-w-0">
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
                    <TableCell>
                      <AccountBadge
                        label={accountMap.get(scope.account_id)?.label ?? scope.account_id}
                        colorTag={accountMap.get(scope.account_id)?.color_tag}
                        account={accountMap.get(scope.account_id)}
                      />
                    </TableCell>
                    <TableCell>
                      {isChecked ? (
                        <ToggleGroup
                          size="xs"
                          variant="outline"
                          spacing={0}
                          aria-label={interpolate(t.scopes.modeAria, { name: threadLabel })}
                          value={[scope.mode]}
                          onValueChange={(vals) => {
                            const next = vals[0] as ThreadMode | undefined;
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
                                  className="cursor-default outline-none"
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
                    <ContextMenuContent>
                      <ContextMenuGroup>
                        <ContextMenuItem
                          onClick={() =>
                            setWizardTarget({
                              scope: normalizeScopeForEdit(scope),
                              label: threadLabel,
                            })
                          }
                        >
                          <SparklesIcon aria-hidden="true" />
                          <span>{t.scopes.guidedSetupAction}</span>
                        </ContextMenuItem>
                        <ContextMenuItem onClick={() => openEditPersona(scope)}>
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
                          <ContextMenuRadioItem value="ignore">
                            {t.scopes.modeIgnore}
                          </ContextMenuRadioItem>
                          <ContextMenuRadioItem value="observe">
                            {t.scopes.modeObserve}
                          </ContextMenuRadioItem>
                          <ContextMenuRadioItem value="copilot">
                            {t.scopes.modeCopilot}
                          </ContextMenuRadioItem>
                          <ContextMenuRadioItem value="autonomous">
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
        <ResponsiveDialogContent className="sm:max-w-xl">
          <ResponsiveDialogHeader>
            <ResponsiveDialogTitle>{t.scopes.personaDialogTitle}</ResponsiveDialogTitle>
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
                onKeyDown={blockImeEnter}
                onSubmit={handleSavePersona}
              >
                <ScopeReplyForm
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
