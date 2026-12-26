import * as React from "react";
import { cn } from "cn";
import {
  CheckCheckIcon,
  CheckIcon,
  Link2Icon,
  ListChecksIcon,
  PencilIcon,
  RefreshCwIcon,
  SearchIcon,
  TrashIcon,
  XIcon,
} from "lucide-react";
import { AccountBadge } from "@/components/account-badge";
import { BulkSelectionBar } from "@/components/bulk-selection-bar";
import { ConfirmAlertDialog } from "@/components/confirm-alert-dialog";
import { ContactName } from "@/components/contact-name";
import { CopyButton } from "@/components/copy-button";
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
import {
  isTaskPriority,
  isTaskStatus,
  TaskPriorityBadge,
  TaskStatusBadge,
} from "@/components/status-badges";
import { Badge } from "@/components/ui/badge";
import { Bubble, BubbleContent } from "@/components/ui/bubble";
import { Button } from "@/components/ui/button";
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
  CodeBlock,
  CodeBlockActions,
  CodeBlockContent,
  CodeBlockCopyButton,
} from "@/components/ui/code-block";
import {
  Empty,
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field";
import {
  Item,
  ItemActions,
  ItemContent,
  ItemDescription,
  ItemMedia,
  ItemTitle,
} from "@/components/ui/item";
import { Kbd, KbdGroup } from "@/components/ui/kbd";
import { Separator } from "@/components/ui/separator";
import { Spinner } from "@/components/ui/spinner";
import { Textarea } from "@/components/ui/textarea";
import { toast } from "@/components/ui/toast";
import { Toggle } from "@/components/ui/toggle";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import { interpolate, useI18n } from "@/i18n/context";
import {
  formatDateTime,
  formatNumber,
  formatPercent,
  formatRelativeTime,
  toIsoDateTime,
} from "@/i18n/formatters";
import { ApiError, api, type ApprovalDTO, type BulkApprovalAction } from "@/lib/api";
import { ZALO_REACTIONS } from "@/lib/api-zalo";
import {
  extractApprovalDraftText as extractDraftText,
  getApprovalStringField as getStringField,
  getApprovalStringListField as getStringListField,
  isApprovalTextEditableAction as isTextEditableAction,
} from "@/lib/approval-utils";
import { matchesSearchQuery } from "@/lib/search-normalize";
import { getCached, invalidateCache, setCached } from "@/lib/swr-cache";
import { useWorkspace } from "@/lib/workspace-context";

type ActionFilter = "all" | ApprovalDTO["action_type"];
type BusyAction = "approve" | "reject";

const PAGE_SIZE = 12;

export default function ApprovalsView() {
  const { accounts, activeAccountId, refreshPendingCount, subscribeEvents } = useWorkspace();
  const { locale, t } = useI18n();
  const { onCompositionEnd, isImeComposing } = useImeEnterGuard();
  const accountMap = React.useMemo(
    () => new Map(accounts.map((a) => [a.id, a])),
    [accounts],
  );

  const cacheKey = `approvals:${activeAccountId ?? "all"}`;
  const [items, setItems] = React.useState<ApprovalDTO[]>(
    () => getCached<ApprovalDTO[]>(cacheKey)?.data ?? [],
  );
  const [actionFilter, setActionFilter] = React.useState<ActionFilter>("all");
  const [query, setQuery] = React.useState("");
  const [page, setPage] = React.useState(1);
  const [loading, setLoading] = React.useState(() => getCached<ApprovalDTO[]>(cacheKey) === null);
  const [loadError, setLoadError] = React.useState<string | null>(null);
  const [busyActions, setBusyActions] = React.useState<Record<string, BusyAction>>({});
  const [editing, setEditing] = React.useState<ApprovalDTO | null>(null);
  const [editedText, setEditedText] = React.useState("");
  const [selectMode, setSelectMode] = React.useState(false);
  const [selectedIds, setSelectedIds] = React.useState<Set<string>>(() => new Set());
  const [bulkConfirmAction, setBulkConfirmAction] = React.useState<BulkApprovalAction | null>(null);
  const [bulkBusy, setBulkBusy] = React.useState(false);

  const reqIdRef = React.useRef(0);
  const busyIdsRef = React.useRef(new Set<string>());
  const lastSelectedIdRef = React.useRef<string | null>(null);

  const loadApprovals = React.useCallback(
    async (opts?: { silent?: boolean }) => {
      const reqId = ++reqIdRef.current;
      const key = `approvals:${activeAccountId ?? "all"}`;
      const cached = getCached<ApprovalDTO[]>(key);
      if (cached) {
        setItems(cached.data);
        setLoading(false);
      } else if (!opts?.silent) {
        setItems([]);
        setLoading(true);
      }
      setLoadError(null);
      try {
        const list = await api.approvals.list(activeAccountId, "pending");
        if (reqId !== reqIdRef.current) return;
        setCached(key, list, 30_000);
        setItems(list);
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
    setActionFilter("all");
    setPage(1);
    setSelectMode(false);
    setSelectedIds(new Set());
    lastSelectedIdRef.current = null;
  }, [activeAccountId]);

  React.useEffect(() => {
    const present = new Set(items.map((item) => item.id));
    setSelectedIds((prev) => {
      if (prev.size === 0) return prev;
      let changed = false;
      const next = new Set<string>();
      for (const id of prev) {
        if (present.has(id)) {
          next.add(id);
        } else {
          changed = true;
        }
      }
      return changed ? next : prev;
    });
    if (!loading && items.length === 0) {
      setSelectMode(false);
      lastSelectedIdRef.current = null;
    }
  }, [items, loading]);

  React.useEffect(() => {
    if (!selectMode) return;
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key !== "Escape" || event.defaultPrevented) return;
      if (editing !== null || bulkConfirmAction !== null || bulkBusy) return;
      if (selectedIds.size > 0) {
        setSelectedIds(new Set());
        lastSelectedIdRef.current = null;
      } else {
        setSelectMode(false);
      }
    };
    window.addEventListener("keydown", handleKeyDown);
    return () => window.removeEventListener("keydown", handleKeyDown);
  }, [selectMode, editing, bulkConfirmAction, bulkBusy, selectedIds.size]);

  React.useEffect(() => {
    void loadApprovals();
  }, [loadApprovals]);

  React.useEffect(() => {
    return subscribeEvents((event) => {
      const key = `approvals:${activeAccountId ?? "all"}`;
      if (event.type === "approval.created") {
        const rawApproval = event.payload.approval;
        if (
          rawApproval &&
          typeof rawApproval === "object" &&
          "id" in rawApproval &&
          typeof rawApproval.id === "string" &&
          rawApproval.id
        ) {
          const appObj = rawApproval as ApprovalDTO;
          if (activeAccountId && appObj.account_id && appObj.account_id !== activeAccountId) {
            return;
          }
          React.startTransition(() => {
            setItems((prev) => {
              const exists = prev.some((item) => item.id === appObj.id);
              const next = exists
                ? prev.map((item) => (item.id === appObj.id ? appObj : item))
                : [appObj, ...prev];
              setCached(key, next, 30_000);
              return next;
            });
          });
          return;
        }
        invalidateCache("approvals:");
        void loadApprovals();
        return;
      }
      if (event.type === "approval.resolved") {
        const resolvedId =
          typeof event.payload.id === "string"
            ? event.payload.id
            : event.payload.approval &&
                typeof event.payload.approval === "object" &&
                typeof (event.payload.approval as { id?: unknown }).id === "string"
              ? (event.payload.approval as { id: string }).id
              : "";
        if (resolvedId) {
          setEditing((prev) => (prev?.id === resolvedId ? null : prev));
          React.startTransition(() => {
            setItems((prev) => {
              const next = prev.filter((item) => item.id !== resolvedId);
              setCached(key, next, 30_000);
              return next;
            });
          });
          return;
        }
        invalidateCache("approvals:");
        void loadApprovals();
        return;
      }
      if (event.type === "system.resync_required") {
        invalidateCache("approvals:");
        void loadApprovals();
      }
    });
  }, [subscribeEvents, activeAccountId, loadApprovals]);

  const presentTypes = React.useMemo(() => {
    const counts = new Map<ApprovalDTO["action_type"], number>();
    for (const item of items) {
      counts.set(item.action_type, (counts.get(item.action_type) ?? 0) + 1);
    }
    return [...counts.entries()];
  }, [items]);

  const presentTypeSet = React.useMemo(
    () => new Set(presentTypes.map(([actionType]) => actionType)),
    [presentTypes],
  );
  const effectiveFilter: ActionFilter =
    actionFilter !== "all" && presentTypeSet.has(actionFilter) ? actionFilter : "all";

  React.useEffect(() => {
    if (actionFilter !== "all" && !presentTypeSet.has(actionFilter)) {
      setActionFilter("all");
    }
  }, [actionFilter, presentTypeSet]);

  const deferredQuery = React.useDeferredValue(query);
  const filteredItems = React.useMemo(() => {
    return items.filter((item) => {
      if (effectiveFilter !== "all" && item.action_type !== effectiveFilter) return false;
      const draft = extractDraftText(item);
      const linkHref =
        item.action_type === "send_link" ? getStringField(item.payload, "url", "href") : "";
      return matchesSearchQuery(
        deferredQuery,
        item.short_code,
        `#${item.short_code}`,
        item.thread_name,
        item.thread_alias,
        item.thread_original_name,
        item.thread_id,
        item.account_label,
        item.source_quote,
        draft,
        linkHref,
      );
    });
  }, [items, effectiveFilter, deferredQuery]);

  React.useEffect(() => {
    setPage(1);
  }, [effectiveFilter, deferredQuery, activeAccountId]);

  const totalPages = Math.max(1, Math.ceil(filteredItems.length / PAGE_SIZE));
  const safePage = Math.min(page, totalPages);
  const pagedItems = React.useMemo(
    () => filteredItems.slice((safePage - 1) * PAGE_SIZE, safePage * PAGE_SIZE),
    [filteredItems, safePage],
  );

  const selectedCount = selectedIds.size;
  const pageSelectedCount = React.useMemo(
    () => pagedItems.reduce((acc, item) => (selectedIds.has(item.id) ? acc + 1 : acc), 0),
    [pagedItems, selectedIds],
  );
  const allPageSelected = pagedItems.length > 0 && pageSelectedCount === pagedItems.length;
  const somePageSelected = pageSelectedCount > 0 && !allPageSelected;
  const allFilteredSelected =
    filteredItems.length > 0 && filteredItems.every((item) => selectedIds.has(item.id));

  const toggleSelectMode = () => {
    if (bulkBusy) return;
    if (selectMode) {
      setSelectMode(false);
      setSelectedIds(new Set());
      lastSelectedIdRef.current = null;
    } else {
      setSelectMode(true);
    }
  };

  const toggleItemSelection = (id: string, shiftKey = false) => {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (shiftKey && lastSelectedIdRef.current) {
        const startIdx = pagedItems.findIndex((item) => item.id === lastSelectedIdRef.current);
        const endIdx = pagedItems.findIndex((item) => item.id === id);
        if (startIdx !== -1 && endIdx !== -1) {
          const [from, to] = startIdx < endIdx ? [startIdx, endIdx] : [endIdx, startIdx];
          const shouldSelect = !prev.has(id);
          for (let idx = from; idx <= to; idx += 1) {
            const target = pagedItems[idx];
            if (!target) continue;
            if (shouldSelect) next.add(target.id);
            else next.delete(target.id);
          }
          return next;
        }
      }
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
    lastSelectedIdRef.current = id;
  };

  const handleTogglePageSelection = () => {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (allPageSelected) {
        for (const item of pagedItems) next.delete(item.id);
      } else {
        for (const item of pagedItems) next.add(item.id);
      }
      return next;
    });
  };

  const handleSelectAllFiltered = () => {
    setSelectedIds(new Set(filteredItems.map((item) => item.id)));
  };

  const handleClearSelection = () => {
    setSelectedIds(new Set());
    lastSelectedIdRef.current = null;
  };

  const handleBulkConfirm = async () => {
    if (!bulkConfirmAction || bulkBusy || selectedIds.size === 0) return;
    const action = bulkConfirmAction;
    const ids = [...selectedIds];
    setBulkBusy(true);
    try {
      const res = await api.approvals.bulk(action, ids);
      const succeededSet = new Set(res.succeeded);
      invalidateCache("approvals:");
      if (succeededSet.size > 0) {
        setItems((prev) => prev.filter((item) => !succeededSet.has(item.id)));
        setSelectedIds((prev) => {
          const next = new Set(prev);
          for (const id of succeededSet) next.delete(id);
          return next;
        });
        setEditing((prev) => (prev && succeededSet.has(prev.id) ? null : prev));
      }
      await refreshPendingCount();
      setBulkConfirmAction(null);
      if (res.failed.length > 0) {
        toast.add({
          title: interpolate(t.approvals.bulkPartialToast, {
            succeeded: formatNumber(res.succeeded.length, locale),
            failed: formatNumber(res.failed.length, locale),
          }),
          type: "warning",
        });
        void loadApprovals({ silent: true });
      } else if (res.succeeded.length > 0) {
        const template =
          action === "approve"
            ? t.approvals.bulkApprovedToast
            : action === "reject"
              ? t.approvals.bulkRejectedToast
              : t.approvals.bulkDeletedToast;
        toast.add({
          title: interpolate(template, {
            count: formatNumber(res.succeeded.length, locale),
          }),
          type: action === "reject" ? "info" : "success",
        });
      }
    } catch (err) {
      handleResolveError(err);
    } finally {
      setBulkBusy(false);
    }
  };

  const handleResolveError = (err: unknown) => {
    if (err instanceof ApiError && err.status === 409) {
      invalidateCache("approvals:");
      toast.add({ title: t.approvals.conflictToast, type: "warning" });
      void loadApprovals();
      void refreshPendingCount();
      return;
    }
    toast.add({
      title: err instanceof Error ? err.message : t.common.errorGeneric,
      type: "error",
    });
  };

  const handleApprove = async (item: ApprovalDTO, customText?: string) => {
    if (busyIdsRef.current.has(item.id)) return;
    busyIdsRef.current.add(item.id);
    setBusyActions((prev) => ({ ...prev, [item.id]: "approve" }));
    try {
      await api.approvals.approve(item.id, customText);
      invalidateCache("approvals:");
      setItems((prev) => prev.filter((x) => x.id !== item.id));
      setEditing((prev) => (prev?.id === item.id ? null : prev));
      await refreshPendingCount();
      toast.add({ title: t.approvals.approvedToast, type: "success" });
    } catch (err) {
      handleResolveError(err);
    } finally {
      busyIdsRef.current.delete(item.id);
      setBusyActions((prev) => {
        const next = { ...prev };
        delete next[item.id];
        return next;
      });
    }
  };

  const handleReject = async (item: ApprovalDTO) => {
    if (busyIdsRef.current.has(item.id)) return;
    busyIdsRef.current.add(item.id);
    setBusyActions((prev) => ({ ...prev, [item.id]: "reject" }));
    try {
      await api.approvals.reject(item.id);
      invalidateCache("approvals:");
      setItems((prev) => prev.filter((x) => x.id !== item.id));
      setEditing((prev) => (prev?.id === item.id ? null : prev));
      await refreshPendingCount();
      toast.add({ title: t.approvals.rejectedToast, type: "info" });
    } catch (err) {
      handleResolveError(err);
    } finally {
      busyIdsRef.current.delete(item.id);
      setBusyActions((prev) => {
        const next = { ...prev };
        delete next[item.id];
        return next;
      });
    }
  };

  const isEditBusy = editing !== null && busyActions[editing.id] !== undefined;

  return (
    <div className="flex flex-col gap-6">
      <PageHeader
        eyebrow={t.approvals.eyebrow}
        title={t.approvals.title}
        subtitle={t.approvals.subtitle}
        actions={
          <>
            {items.length > 0 ? (
              <Toggle
                variant="outline"
                size="sm"
                disabled={bulkBusy}
                pressed={selectMode}
                onPressedChange={toggleSelectMode}
              >
                <ListChecksIcon data-icon="inline-start" aria-hidden="true" />
                <span>
                  {selectMode ? t.approvals.exitSelectModeAction : t.approvals.selectModeAction}
                </span>
              </Toggle>
            ) : null}
            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={loading || bulkBusy}
              onClick={() => void loadApprovals()}
            >
              {loading ? (
                <Spinner data-icon="inline-start" />
              ) : (
                <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
              )}
              <span>{t.common.refresh}</span>
            </Button>
          </>
        }
      />

      {items.length > 0 ? (
        <div className="flex flex-wrap items-center justify-between gap-3">
          <SearchInput
            value={query}
            onValueChange={(next) => {
              setQuery(next);
              setPage(1);
            }}
            placeholder={t.approvals.searchPlaceholder}
            className="w-full sm:w-72"
          />
          {presentTypes.length > 1 ? (
            <ToggleGroup
              size="sm"
              variant="outline"
              spacing={1}
              className="flex-wrap"
              aria-label={t.approvals.title}
              value={[effectiveFilter]}
              onValueChange={(vals) => {
                const next = vals[0] as ActionFilter | undefined;
                if (next) {
                  setActionFilter(next);
                  setPage(1);
                }
              }}
            >
              <ToggleGroupItem value="all" className="tabular-nums">
                {interpolate(t.approvals.filterAll, {
                  count: formatNumber(items.length, locale),
                })}
              </ToggleGroupItem>
              {presentTypes.map(([actionType, count]) => (
                <ToggleGroupItem key={actionType} value={actionType} className="tabular-nums">
                  {t.approvals.actionTypes[actionType]} ({formatNumber(count, locale)})
                </ToggleGroupItem>
              ))}
            </ToggleGroup>
          ) : null}
        </div>
      ) : null}

      {selectMode && filteredItems.length > 0 ? (
        <BulkSelectionBar
          ariaLabel={t.approvals.selectionToolbarAria}
          selectAllAriaLabel={t.approvals.selectAllPageAria}
          allVisibleSelected={allPageSelected}
          someVisibleSelected={somePageSelected}
          selectedCount={selectedCount}
          selectedCountLabel={interpolate(t.approvals.selectedCountLabel, {
            count: formatNumber(selectedCount, locale),
          })}
          showSelectAllFiltered={
            allPageSelected && filteredItems.length > pagedItems.length && !allFilteredSelected
          }
          selectAllFilteredLabel={interpolate(t.approvals.selectAllFilteredAction, {
            count: formatNumber(filteredItems.length, locale),
          })}
          onSelectAllFiltered={handleSelectAllFiltered}
          clearSelectionLabel={t.approvals.clearSelectionAction}
          onToggleVisibleSelection={handleTogglePageSelection}
          onClearSelection={handleClearSelection}
          disabled={bulkBusy}
          actions={
            <>
              <Button
                type="button"
                variant="brand"
                size="sm"
                disabled={selectedCount === 0 || bulkBusy}
                onClick={() => setBulkConfirmAction("approve")}
              >
                {bulkBusy && bulkConfirmAction === "approve" ? (
                  <Spinner data-icon="inline-start" />
                ) : (
                  <CheckIcon data-icon="inline-start" aria-hidden="true" />
                )}
                <span>{t.approvals.bulkApproveAction}</span>
              </Button>
              <Button
                type="button"
                variant="outline"
                size="sm"
                disabled={selectedCount === 0 || bulkBusy}
                onClick={() => setBulkConfirmAction("reject")}
              >
                {bulkBusy && bulkConfirmAction === "reject" ? (
                  <Spinner data-icon="inline-start" />
                ) : (
                  <XIcon data-icon="inline-start" aria-hidden="true" />
                )}
                <span>{t.approvals.bulkRejectAction}</span>
              </Button>
              <Button
                type="button"
                variant="destructive"
                size="sm"
                disabled={selectedCount === 0 || bulkBusy}
                onClick={() => setBulkConfirmAction("delete")}
              >
                {bulkBusy && bulkConfirmAction === "delete" ? (
                  <Spinner data-icon="inline-start" />
                ) : (
                  <TrashIcon data-icon="inline-start" aria-hidden="true" />
                )}
                <span>{t.approvals.bulkDeleteAction}</span>
              </Button>
            </>
          }
        />
      ) : null}

      {loadError ? (
        <LoadErrorAlert message={loadError} onRetry={() => void loadApprovals()} />
      ) : null}

      {loading && items.length === 0 ? (
        <SectionLoadingSkeleton variant="cards" rows={4} />
      ) : loadError && items.length === 0 ? null : items.length === 0 ? (
        <Empty>
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <CheckCheckIcon aria-hidden="true" />
            </EmptyMedia>
            <EmptyTitle>{t.approvals.noApprovalsTitle}</EmptyTitle>
            <EmptyDescription>{t.approvals.noApprovalsDescription}</EmptyDescription>
          </EmptyHeader>
        </Empty>
      ) : filteredItems.length === 0 ? (
        <Empty>
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <SearchIcon aria-hidden="true" />
            </EmptyMedia>
            <EmptyTitle>{t.approvals.noFilterMatchesTitle}</EmptyTitle>
            <EmptyDescription>{t.approvals.noFilterMatchesDescription}</EmptyDescription>
          </EmptyHeader>
          <EmptyContent>
            <Button
              type="button"
              variant="outline"
              size="sm"
              onClick={() => {
                setActionFilter("all");
                setQuery("");
                setPage(1);
              }}
            >
              {t.common.clearFilters}
            </Button>
          </EmptyContent>
        </Empty>
      ) : (
        <>
          <div className="grid gap-4 md:grid-cols-2">
            {pagedItems.map((item) => {
              const busyAction = busyActions[item.id];
              const isBusy = busyAction !== undefined;
              const draft = extractDraftText(item);
              const editable = isTextEditableAction(item.action_type);
              const quoteText = getStringField(item.payload, "quote_text", "qmsg");
              const pollOptions =
                item.action_type === "create_poll"
                  ? getStringListField(item.payload, "options")
                  : [];
              const linkHref =
                item.action_type === "send_link"
                  ? getStringField(item.payload, "url", "href")
                  : "";
              const startTime =
                typeof item.payload.start_time === "number"
                  ? item.payload.start_time
                  : typeof item.payload.due_at === "number"
                    ? item.payload.due_at
                    : 0;
              const reactionSpec =
                item.action_type === "add_reaction"
                  ? ZALO_REACTIONS.find((r) => r.code === draft)
                  : undefined;

              const isTaskAction =
                item.action_type === "create_task" || item.action_type === "update_task";
              const taskTitle = isTaskAction ? getStringField(item.payload, "title") : "";
              const taskDesc = isTaskAction
                ? getStringField(item.payload, "description", "note")
                : "";
              const taskStatusRaw = isTaskAction ? getStringField(item.payload, "status") : "";
              const taskPriorityRaw = isTaskAction ? getStringField(item.payload, "priority") : "";
              const taskProgress =
                isTaskAction && typeof item.payload.progress_pct === "number"
                  ? item.payload.progress_pct
                  : null;
              const taskStatusLabel =
                taskStatusRaw && taskStatusRaw in t.tasks.statuses
                  ? t.tasks.statuses[taskStatusRaw as keyof typeof t.tasks.statuses]
                  : taskStatusRaw;
              const taskPriorityLabel =
                taskPriorityRaw && taskPriorityRaw in t.tasks.priorities
                  ? t.tasks.priorities[taskPriorityRaw as keyof typeof t.tasks.priorities]
                  : taskPriorityRaw;
              const hasStructuredTask =
                isTaskAction &&
                Boolean(
                  taskTitle ||
                    taskDesc ||
                    taskStatusLabel ||
                    taskPriorityLabel ||
                    taskProgress !== null,
                );
              const showRawPayloadFallback =
                !isTaskAction &&
                item.action_type !== "add_reaction" &&
                draft.trim().length === 0 &&
                !linkHref &&
                pollOptions.length === 0;

              const createdIso = toIsoDateTime(item.created_at);
              const expiresIso = toIsoDateTime(item.expires_at);
              const startTimeIso = toIsoDateTime(startTime);
              const isSelected = selectMode && selectedIds.has(item.id);
              const cardBusy = isBusy || bulkBusy;

              return (
                <Card
                  key={item.id}
                  className={cn(
                    selectMode && "cursor-pointer",
                    isSelected && "border-primary ring-2 ring-primary/40",
                  )}
                  onClick={(e) => {
                    if (!selectMode || bulkBusy) return;
                    const target = e.target as HTMLElement | null;
                    if (
                      target?.closest(
                        "button, a, input, textarea, [role='checkbox'], [role='menuitem']",
                      )
                    ) {
                      return;
                    }
                    toggleItemSelection(item.id, e.shiftKey);
                  }}
                >
                  <CardHeader>
                    <CardTitle render={<h2 />} className="flex min-w-0 items-center gap-2.5">
                      {selectMode ? (
                        <Checkbox
                          checked={isSelected}
                          disabled={bulkBusy}
                          aria-label={interpolate(t.approvals.selectItemAria, {
                            code: item.short_code,
                          })}
                          onClick={(e) => {
                            if (e.shiftKey) {
                              e.preventDefault();
                              toggleItemSelection(item.id, true);
                            }
                          }}
                          onCheckedChange={() => toggleItemSelection(item.id)}
                        />
                      ) : null}
                      <span className="min-w-0 truncate">
                        <ContactName
                          displayName={item.thread_name}
                          alias={item.thread_alias}
                          originalName={item.thread_original_name}
                          fallback={item.thread_id}
                        />
                      </span>
                    </CardTitle>
                    <CardDescription className="tabular-nums">
                      {interpolate(t.approvals.confidenceLabel, {
                        pct: formatPercent(item.confidence, locale),
                      })}
                      {createdIso ? (
                        <>
                          {" "}
                          ·{" "}
                          <time dateTime={createdIso}>
                            {formatRelativeTime(item.created_at, locale)}
                          </time>
                        </>
                      ) : null}{" "}
                      ·{" "}
                      {expiresIso ? (
                        <time dateTime={expiresIso}>
                          {interpolate(t.approvals.expiresInLabel, {
                            time: formatRelativeTime(item.expires_at, locale),
                          })}
                        </time>
                      ) : (
                        interpolate(t.approvals.expiresInLabel, {
                          time: formatRelativeTime(item.expires_at, locale),
                        })
                      )}
                    </CardDescription>
                    <CardAction className="flex items-center gap-0.5">
                      <Badge variant="outline" className="font-mono">
                        #{item.short_code}
                      </Badge>
                      <CopyButton
                        value={`#${item.short_code}`}
                        label={t.approvals.copyCodeAction}
                      />
                    </CardAction>
                    <div className="col-span-full flex flex-wrap items-center gap-1.5 pt-1">
                      <AccountBadge
                        label={item.account_label}
                        colorTag={accountMap.get(item.account_id)?.color_tag}
                        account={accountMap.get(item.account_id)}
                      />
                      <Badge variant="secondary">{t.approvals.actionTypes[item.action_type]}</Badge>
                    </div>
                  </CardHeader>

                  <CardContent className="flex flex-1 flex-col gap-3">
                    {item.source_quote ? (
                      <Item variant="muted" size="xs">
                        <ItemContent>
                          <ItemTitle>{t.approvals.sourceQuoteLabel}</ItemTitle>
                          <ItemDescription className="line-clamp-3">
                            {item.source_quote}
                          </ItemDescription>
                        </ItemContent>
                      </Item>
                    ) : null}

                    {item.action_type === "quote_reply" && quoteText ? (
                      <Item variant="outline" size="xs">
                        <ItemContent>
                          <ItemTitle>{t.approvals.quoteTargetLabel}</ItemTitle>
                          <ItemDescription className="line-clamp-2">{quoteText}</ItemDescription>
                        </ItemContent>
                      </Item>
                    ) : null}

                    {item.action_type === "add_reaction" ? (
                      <Item variant="outline" size="xs">
                        <ItemMedia variant="default" aria-hidden="true">
                          {reactionSpec?.glyph ?? draft}
                        </ItemMedia>
                        <ItemContent>
                          <ItemTitle>{t.approvals.reactionTargetLabel}</ItemTitle>
                          <ItemDescription>
                            {reactionSpec
                              ? t.inbox.reactions[
                                  reactionSpec.labelKey as keyof typeof t.inbox.reactions
                                ]
                              : draft}
                          </ItemDescription>
                        </ItemContent>
                      </Item>
                    ) : isTaskAction ? (
                      hasStructuredTask ? (
                        <Item variant="outline" size="xs">
                          <ItemContent className="gap-1.5">
                            <ItemTitle>
                              {taskTitle || t.approvals.actionTypes[item.action_type]}
                            </ItemTitle>
                            {taskDesc ? (
                              <ItemDescription className="line-clamp-none whitespace-pre-wrap">
                                {taskDesc}
                              </ItemDescription>
                            ) : null}
                            {taskStatusLabel || taskPriorityLabel || taskProgress !== null ? (
                              <div className="flex flex-wrap items-center gap-1.5 pt-0.5">
                                {isTaskStatus(taskStatusRaw) ? (
                                  <TaskStatusBadge status={taskStatusRaw} />
                                ) : taskStatusLabel ? (
                                  <Badge variant="secondary">{taskStatusLabel}</Badge>
                                ) : null}
                                {isTaskPriority(taskPriorityRaw) ? (
                                  <TaskPriorityBadge priority={taskPriorityRaw} />
                                ) : taskPriorityLabel ? (
                                  <Badge variant="outline">{taskPriorityLabel}</Badge>
                                ) : null}
                                {taskProgress !== null ? (
                                  <Badge variant="outline" className="tabular-nums">
                                    {formatPercent(taskProgress / 100, locale)}
                                  </Badge>
                                ) : null}
                              </div>
                            ) : null}
                          </ItemContent>
                        </Item>
                      ) : (
                        <CodeBlock size="sm">
                          <CodeBlockActions>
                            <CodeBlockCopyButton value={JSON.stringify(item.payload, null, 2)} />
                          </CodeBlockActions>
                          <CodeBlockContent wrap className="max-h-48">
                            {JSON.stringify(item.payload, null, 2)}
                          </CodeBlockContent>
                        </CodeBlock>
                      )
                    ) : draft.trim().length > 0 ? (
                      <Bubble variant="outline" align="start" className="max-w-full">
                        <BubbleContent className="whitespace-pre-wrap">{draft}</BubbleContent>
                      </Bubble>
                    ) : showRawPayloadFallback ? (
                      <CodeBlock size="sm">
                        <CodeBlockActions>
                          <CodeBlockCopyButton value={JSON.stringify(item.payload, null, 2)} />
                        </CodeBlockActions>
                        <CodeBlockContent wrap className="max-h-48">
                          {JSON.stringify(item.payload, null, 2)}
                        </CodeBlockContent>
                      </CodeBlock>
                    ) : null}

                    {pollOptions.length > 0 ? (
                      <div className="flex flex-col gap-1.5">
                        <p className="text-xs font-medium text-muted-foreground">
                          {t.approvals.pollOptionsLabel}
                        </p>
                        <div className="flex flex-wrap gap-1.5">
                          {pollOptions.map((opt, idx) => (
                            <Badge key={`${item.id}-opt-${idx}`} variant="secondary">
                              {opt}
                            </Badge>
                          ))}
                        </div>
                      </div>
                    ) : null}

                    {linkHref ? (
                      <Item variant="muted" size="xs">
                        <ItemMedia variant="icon" className="text-muted-foreground">
                          <Link2Icon aria-hidden="true" />
                        </ItemMedia>
                        <ItemContent className="min-w-0">
                          <ItemTitle>{t.approvals.linkTargetLabel}</ItemTitle>
                          <ItemDescription className="line-clamp-none break-all font-mono">
                            {linkHref}
                          </ItemDescription>
                        </ItemContent>
                        <ItemActions>
                          <CopyButton value={linkHref} />
                        </ItemActions>
                      </Item>
                    ) : null}

                    {startTime > 0 ? (
                      <time
                        dateTime={startTimeIso}
                        className="text-xs text-muted-foreground tabular-nums"
                      >
                        {formatDateTime(startTime, locale)}
                      </time>
                    ) : null}

                    {!editable ? (
                      <p className="text-xs text-muted-foreground">{t.approvals.nonEditableHint}</p>
                    ) : null}
                  </CardContent>

                  <Separator />

                  <CardFooter className="flex flex-wrap gap-2">
                    <Button
                      type="button"
                      variant="brand"
                      size="sm"
                      disabled={cardBusy}
                      onClick={() => void handleApprove(item)}
                    >
                      {busyAction === "approve" ? (
                        <Spinner data-icon="inline-start" />
                      ) : (
                        <CheckIcon data-icon="inline-start" aria-hidden="true" />
                      )}
                      <span>{t.approvals.approveSend}</span>
                    </Button>

                    {editable ? (
                      <Button
                        type="button"
                        variant="outline"
                        size="sm"
                        disabled={cardBusy}
                        onClick={() => {
                          setEditing(item);
                          setEditedText(draft);
                        }}
                      >
                        <PencilIcon data-icon="inline-start" aria-hidden="true" />
                        <span>{t.approvals.editSend}</span>
                      </Button>
                    ) : null}

                    <Button
                      type="button"
                      variant="destructive"
                      size="sm"
                      disabled={cardBusy}
                      className="ms-auto"
                      onClick={() => void handleReject(item)}
                    >
                      {busyAction === "reject" ? (
                        <Spinner data-icon="inline-start" />
                      ) : (
                        <XIcon data-icon="inline-start" aria-hidden="true" />
                      )}
                      <span>{t.approvals.reject}</span>
                    </Button>
                  </CardFooter>
                </Card>
              );
            })}
          </div>

          <ListPagination
            page={safePage}
            pageSize={PAGE_SIZE}
            totalItems={filteredItems.length}
            onPageChange={setPage}
          />
        </>
      )}

      <ResponsiveDialog
        open={editing !== null}
        busy={isEditBusy}
        onOpenChange={(open) => {
          if (!open) {
            setEditing(null);
          }
        }}
      >
        <ResponsiveDialogContent>
          <ResponsiveDialogHeader>
            <ResponsiveDialogTitle>{t.approvals.editDialogTitle}</ResponsiveDialogTitle>
            <ResponsiveDialogDescription>
              {t.approvals.editDialogDescription}
            </ResponsiveDialogDescription>
          </ResponsiveDialogHeader>
          <ResponsiveDialogBody>
            <form
              id="edit-approval-form"
              noValidate
              onSubmit={(e) => {
                e.preventDefault();
                if (editing && !isEditBusy && editedText.trim()) {
                  void handleApprove(editing, editedText.trim());
                }
              }}
            >
              <FieldGroup>
                <Field data-disabled={isEditBusy || undefined}>
                  <FieldLabel htmlFor="approval-edit-text">{t.approvals.editDraftLabel}</FieldLabel>
                  <Textarea
                    id="approval-edit-text"
                    required
                    rows={5}
                    disabled={isEditBusy}
                    value={editedText}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={(e) => {
                      if (
                        e.key === "Enter" &&
                        (e.metaKey || e.ctrlKey) &&
                        !isImeComposing(e) &&
                        !isEditBusy &&
                        editing &&
                        editedText.trim()
                      ) {
                        e.preventDefault();
                        void handleApprove(editing, editedText.trim());
                      }
                    }}
                    onChange={(e) => setEditedText(e.target.value)}
                  />
                  <FieldDescription className="flex items-center justify-between gap-2 tabular-nums">
                    <span>
                      {interpolate(t.approvals.draftCharsCount, {
                        count: formatNumber(editedText.trim().length, locale),
                      })}
                    </span>
                    <KbdGroup className="hidden sm:inline-flex">
                      <Kbd>Ctrl/⌘</Kbd>
                      <Kbd>↵</Kbd>
                    </KbdGroup>
                  </FieldDescription>
                </Field>
              </FieldGroup>
            </form>
          </ResponsiveDialogBody>
          <ResponsiveDialogFooter showCloseButton closeLabel={t.common.cancel}>
            <Button
              type="submit"
              form="edit-approval-form"
              variant="brand"
              disabled={isEditBusy || editedText.trim().length === 0}
            >
              {isEditBusy ? (
                <Spinner data-icon="inline-start" />
              ) : (
                <CheckIcon data-icon="inline-start" aria-hidden="true" />
              )}
              <span>{t.approvals.approveSend}</span>
            </Button>
          </ResponsiveDialogFooter>
        </ResponsiveDialogContent>
      </ResponsiveDialog>
      <ConfirmAlertDialog
        open={bulkConfirmAction !== null}
        onOpenChange={(open) => {
          if (!open && !bulkBusy) {
            setBulkConfirmAction(null);
          }
        }}
        title={
          bulkConfirmAction === "approve"
            ? interpolate(t.approvals.bulkApproveConfirmTitle, {
                count: formatNumber(selectedCount, locale),
              })
            : bulkConfirmAction === "reject"
              ? interpolate(t.approvals.bulkRejectConfirmTitle, {
                  count: formatNumber(selectedCount, locale),
                })
              : interpolate(t.approvals.bulkDeleteConfirmTitle, {
                  count: formatNumber(selectedCount, locale),
                })
        }
        description={
          bulkConfirmAction === "approve"
            ? t.approvals.bulkApproveConfirmDescription
            : bulkConfirmAction === "reject"
              ? t.approvals.bulkRejectConfirmDescription
              : t.approvals.bulkDeleteConfirmDescription
        }
        confirmLabel={
          bulkConfirmAction === "approve"
            ? t.approvals.bulkApproveAction
            : bulkConfirmAction === "reject"
              ? t.approvals.bulkRejectAction
              : t.approvals.bulkDeleteAction
        }
        variant={bulkConfirmAction === "approve" ? "brand" : "destructive"}
        busy={bulkBusy}
        onConfirm={handleBulkConfirm}
      />
    </div>
  );
}
