import * as React from "react";
import { cn } from "cn";
import {
  CheckCheckIcon,
  CheckIcon,
  CopyIcon,
  Link2Icon,
  ListChecksIcon,
  MoreHorizontalIcon,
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
import { CopyButton, useCopyToClipboard } from "@/components/copy-button";
import { FormattedMessageContent } from "@/components/formatted-message-content";
import { HighlightedCodeBlock } from "@/components/highlighted-code-block";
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
import { ButtonGroup } from "@/components/ui/button-group";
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
  ContextMenuSeparator,
  ContextMenuTrigger,
} from "@/components/ui/context-menu";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import {
  Empty,
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import { Field, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
import {
  InputGroup,
  InputGroupAddon,
  InputGroupText,
  InputGroupTextarea,
} from "@/components/ui/input-group";
import {
  Item,
  ItemActions,
  ItemContent,
  ItemDescription,
  ItemMedia,
  ItemTitle,
} from "@/components/ui/item";
import { Kbd, KbdGroup } from "@/components/ui/kbd";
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
import { Spinner } from "@/components/ui/spinner";
import { toast } from "@/components/ui/toast";
import { Toggle } from "@/components/ui/toggle";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import { useMenuDialogFocusHandoff } from "@/hooks/use-menu-dialog-focus-handoff";
import { interpolate, useI18n } from "@/i18n/context";
import {
  formatDateTime,
  formatNumber,
  formatPercent,
  formatRelativeTime,
  toIsoDateTime,
} from "@/i18n/formatters";
import {
  ApiError,
  api,
  type ApprovalDTO,
  type BulkApprovalAction,
  type BulkFailureDTO,
} from "@/lib/api";
import { ZALO_REACTIONS } from "@/lib/api-zalo";
import {
  extractApprovalDraftText as extractDraftText,
  getApprovalStringField as getStringField,
  getApprovalStringListField as getStringListField,
  isApprovalTextEditableAction as isTextEditableAction,
} from "@/lib/approval-utils";
import { matchesSearchQuery } from "@/lib/search-normalize";
import { SUBMIT_SHORTCUT_KEYS } from "@/lib/shortcuts";
import { getCached, invalidateCache, setCached } from "@/lib/swr-cache";
import { chunkIds, clampProgress, taskProgressVariant } from "@/lib/task-utils";
import { useWorkspace } from "@/lib/workspace-context";

type ActionFilter = "all" | ApprovalDTO["action_type"];
type BusyAction = "approve" | "reject";

const PAGE_SIZE = 12;
const APPROVAL_BULK_CHUNK_SIZE = 200;

export default function ApprovalsView() {
  const { accounts, activeAccountId, refreshPendingCount, subscribeEvents } = useWorkspace();
  const { locale, t } = useI18n();
  const { onCompositionEnd, isImeComposing, blockImeEnter } = useImeEnterGuard();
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
  const [initialLoading, setInitialLoading] = React.useState(
    () => getCached<ApprovalDTO[]>(cacheKey) === null,
  );
  const [refreshing, setRefreshing] = React.useState(false);
  const [loadError, setLoadError] = React.useState<string | null>(null);
  const [busyActions, setBusyActions] = React.useState<Record<string, BusyAction>>({});
  const [editing, setEditing] = React.useState<ApprovalDTO | null>(null);
  const [editedText, setEditedText] = React.useState("");
  const [editDraftError, setEditDraftError] = React.useState(false);
  const [editDraftTouched, setEditDraftTouched] = React.useState(false);
  const [selectMode, setSelectMode] = React.useState(false);
  const [selectedIds, setSelectedIds] = React.useState<Set<string>>(() => new Set());
  const [bulkConfirm, setBulkConfirm] = React.useState<{
    open: boolean;
    action: BulkApprovalAction;
  }>({ open: false, action: "approve" });
  const bulkConfirmAction = bulkConfirm.open ? bulkConfirm.action : null;
  const [bulkBusy, setBulkBusy] = React.useState(false);
  const { copy } = useCopyToClipboard();

  const reqIdRef = React.useRef(0);
  const busyIdsRef = React.useRef(new Set<string>());
  const lastSelectedIdRef = React.useRef<string | null>(null);
  const { runDialogAction, menuFinalFocus } = useMenuDialogFocusHandoff();
  const editTextareaRef = React.useRef<HTMLTextAreaElement | null>(null);
  const errorGenericRef = React.useRef(t.common.errorGeneric);

  React.useLayoutEffect(() => {
    errorGenericRef.current = t.common.errorGeneric;
  }, [t.common.errorGeneric]);

  const openEditDraft = React.useCallback((item: ApprovalDTO, draft: string) => {
    setEditing(item);
    setEditedText(draft);
    setEditDraftError(false);
    setEditDraftTouched(false);
  }, []);

  const loadApprovals = React.useCallback(
    async (opts?: { silent?: boolean; refresh?: boolean }) => {
      const reqId = ++reqIdRef.current;
      const key = `approvals:${activeAccountId ?? "all"}`;
      const cached = getCached<ApprovalDTO[]>(key);
      if (opts?.refresh) {
        setRefreshing(true);
      } else if (!opts?.silent) {
        if (cached) {
          setItems(cached.data);
          setInitialLoading(false);
        } else {
          setItems([]);
          setInitialLoading(true);
        }
      }
      setLoadError(null);
      try {
        const list = await api.approvals.list(activeAccountId, "pending");
        if (reqId !== reqIdRef.current) return;
        setCached(key, list, 30_000);
        setItems(list);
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
    setActionFilter("all");
    setPage(1);
    setSelectMode(false);
    setSelectedIds(new Set());
    lastSelectedIdRef.current = null;
  }, [activeAccountId]);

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
          invalidateCache("approvals:");
          if (activeAccountId && appObj.account_id && appObj.account_id !== activeAccountId) {
            return;
          }
          React.startTransition(() => {
            setItems((prev) => {
              const exists = prev.some((item) => item.id === appObj.id);
              return exists
                ? prev.map((item) => (item.id === appObj.id ? appObj : item))
                : [appObj, ...prev];
            });
          });
          return;
        }
        invalidateCache("approvals:");
        void loadApprovals({ silent: true });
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
          invalidateCache("approvals:");
          setEditing((prev) => (prev?.id === resolvedId ? null : prev));
          React.startTransition(() => {
            setItems((prev) => prev.filter((item) => item.id !== resolvedId));
          });
          return;
        }
        invalidateCache("approvals:");
        void loadApprovals({ silent: true });
        return;
      }
      if (event.type === "system.resync_required") {
        invalidateCache("approvals:");
        void loadApprovals({ silent: true });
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

  const actionFilterItems = React.useMemo(
    () => [
      {
        value: "all" as const,
        label: interpolate(t.approvals.filterAll, {
          count: formatNumber(items.length, locale),
        }),
      },
      ...presentTypes.map(([actionType, count]) => ({
        value: actionType,
        label: `${t.approvals.actionTypes[actionType]} (${formatNumber(count, locale)})`,
      })),
    ],
    [items.length, locale, presentTypes, t.approvals.actionTypes, t.approvals.filterAll],
  );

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
    const present = new Set(filteredItems.map((item) => item.id));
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
    if (lastSelectedIdRef.current && !present.has(lastSelectedIdRef.current)) {
      lastSelectedIdRef.current = null;
    }
    if (!initialLoading && items.length === 0) {
      setSelectMode(false);
      lastSelectedIdRef.current = null;
    }
  }, [filteredItems, items.length, initialLoading]);

  React.useEffect(() => {
    if (selectedIds.size === 0 && !bulkBusy) {
      setBulkConfirm((prev) => (prev.open ? { ...prev, open: false } : prev));
    }
  }, [selectedIds.size, bulkBusy]);

  React.useEffect(() => {
    setPage(1);
  }, [effectiveFilter, deferredQuery, activeAccountId]);

  const totalPages = Math.max(1, Math.ceil(filteredItems.length / PAGE_SIZE));
  const safePage = Math.min(page, totalPages);

  React.useEffect(() => {
    if (page > totalPages) setPage(totalPages);
  }, [page, totalPages]);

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

  const handleResolveError = (err: unknown) => {
    if (err instanceof ApiError && err.status === 409) {
      invalidateCache("approvals:");
      toast.add({ title: t.approvals.conflictToast, type: "warning" });
      void loadApprovals({ silent: true });
      void refreshPendingCount();
      return;
    }
    toast.add({
      title: err instanceof Error ? err.message : t.common.errorGeneric,
      type: "error",
    });
  };

  const handleBulkConfirm = async () => {
    if (!bulkConfirm.open || bulkBusy || selectedIds.size === 0) return;
    const action = bulkConfirm.action;
    const ids = [...selectedIds];
    setBulkBusy(true);
    const allSucceeded: string[] = [];
    const allFailed: BulkFailureDTO[] = [];
    let fatalError: unknown = null;
    try {
      for (const chunk of chunkIds(ids, APPROVAL_BULK_CHUNK_SIZE)) {
        try {
          const res = await api.approvals.bulk(action, chunk);
          allSucceeded.push(...res.succeeded);
          allFailed.push(...res.failed);
        } catch (err) {
          fatalError = err;
          break;
        }
      }
      const succeededSet = new Set(allSucceeded);
      if (succeededSet.size > 0) {
        invalidateCache("approvals:");
        setItems((prev) => prev.filter((item) => !succeededSet.has(item.id)));
        setSelectedIds((prev) => {
          const next = new Set(prev);
          for (const id of succeededSet) next.delete(id);
          return next;
        });
        setEditing((prev) => (prev && succeededSet.has(prev.id) ? null : prev));
        await refreshPendingCount();
      }
      if (fatalError !== null) {
        handleResolveError(fatalError);
        if (succeededSet.size > 0) {
          void loadApprovals({ silent: true });
        }
        return;
      }
      setBulkConfirm((prev) => ({ ...prev, open: false }));
      if (allFailed.length > 0) {
        toast.add({
          title: interpolate(t.approvals.bulkPartialToast, {
            succeeded: formatNumber(allSucceeded.length, locale),
            failed: formatNumber(allFailed.length, locale),
          }),
          type: "warning",
        });
        void loadApprovals({ silent: true });
      } else if (allSucceeded.length > 0) {
        const template =
          action === "approve"
            ? t.approvals.bulkApprovedToast
            : action === "reject"
              ? t.approvals.bulkRejectedToast
              : t.approvals.bulkDeletedToast;
        toast.add({
          title: interpolate(template, {
            count: formatNumber(allSucceeded.length, locale),
          }),
          type: action === "reject" ? "info" : "success",
        });
      }
    } finally {
      setBulkBusy(false);
    }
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
    <div className="flex w-full min-w-0 flex-col gap-6">
      <PageHeader
        eyebrow={t.approvals.eyebrow}
        title={t.approvals.title}
        subtitle={t.approvals.subtitle}
        actions={
          <ButtonGroup>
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
              disabled={initialLoading || refreshing || bulkBusy}
              onClick={() => void loadApprovals({ refresh: true })}
            >
              {refreshing ? (
                <Spinner data-icon="inline-start" />
              ) : (
                <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
              )}
              <span>{t.common.refresh}</span>
            </Button>
          </ButtonGroup>
        }
      />

      {items.length > 0 ? (
        <div className="flex flex-wrap items-center justify-between gap-3">
          {presentTypes.length > 1 && presentTypes.length <= 5 ? (
            <ToggleGroup
              size="sm"
              variant="outline"
              spacing={0}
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

          <div
            className={cn(
              "flex w-full flex-wrap items-center gap-2 sm:w-auto",
              !(presentTypes.length > 1 && presentTypes.length <= 5) && "sm:ms-auto",
            )}
          >
            <SearchInput
              value={query}
              onValueChange={(next) => {
                setQuery(next);
                setPage(1);
              }}
              placeholder={t.approvals.searchPlaceholder}
              className="w-full sm:w-72"
            />
            {presentTypes.length > 5 ? (
              <Select
                items={actionFilterItems}
                value={effectiveFilter}
                onValueChange={(next) => {
                  if (next) {
                    setActionFilter(next as ActionFilter);
                    setPage(1);
                  }
                }}
              >
                <SelectTrigger aria-label={t.approvals.title} className="w-full sm:w-56">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent alignItemWithTrigger={false}>
                  <SelectGroup>
                    {actionFilterItems.map((opt) => (
                      <SelectItem key={opt.value} value={opt.value}>
                        {opt.label}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            ) : null}
          </div>
        </div>
      ) : null}

      {loadError ? (
        <LoadErrorAlert
          message={loadError}
          onRetry={() => void loadApprovals(items.length > 0 ? { refresh: true } : undefined)}
        />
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
                onClick={() => setBulkConfirm({ open: true, action: "approve" })}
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
                onClick={() => setBulkConfirm({ open: true, action: "reject" })}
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
                onClick={() => setBulkConfirm({ open: true, action: "delete" })}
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

      {initialLoading && items.length === 0 ? (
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
                  ? clampProgress(item.payload.progress_pct)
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
              const rawPayloadJson =
                (isTaskAction && !hasStructuredTask) || showRawPayloadFallback
                  ? JSON.stringify(item.payload, null, 2)
                  : "";

              return (
                <ContextMenu key={item.id}>
                  <ContextMenuTrigger
                    className="select-text"
                    render={
                      <Card
                        selected={isSelected}
                        className={cn(selectMode && "cursor-pointer")}
                        onClick={(e) => {
                          if (!selectMode || bulkBusy) return;
                          if (window.getSelection()?.toString()) return;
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
                      />
                    }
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
                              e.preventBaseUIHandler();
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
                          <Tooltip>
                            <TooltipTrigger
                              render={
                                <time
                                  dateTime={createdIso}
                                  tabIndex={0}
                                  className="rounded-sm outline-none focus-visible:ring-3 focus-visible:ring-ring/30"
                                />
                              }
                            >
                              {formatRelativeTime(item.created_at, locale)}
                            </TooltipTrigger>
                            <TooltipContent>{formatDateTime(item.created_at, locale)}</TooltipContent>
                          </Tooltip>
                        </>
                      ) : null}{" "}
                      ·{" "}
                      {expiresIso ? (
                        <Tooltip>
                          <TooltipTrigger
                            render={
                              <time
                                dateTime={expiresIso}
                                tabIndex={0}
                                className="rounded-sm outline-none focus-visible:ring-3 focus-visible:ring-ring/30"
                              />
                            }
                          >
                            {interpolate(t.approvals.expiresInLabel, {
                              time: formatRelativeTime(item.expires_at, locale),
                            })}
                          </TooltipTrigger>
                          <TooltipContent>{formatDateTime(item.expires_at, locale)}</TooltipContent>
                        </Tooltip>
                      ) : (
                        interpolate(t.approvals.expiresInLabel, {
                          time: formatRelativeTime(item.expires_at, locale),
                        })
                      )}
                    </CardDescription>
                    <CardAction className="flex items-center gap-0.5">
                      <Badge variant="outline" className="gap-0 font-mono">
                        <span aria-hidden="true">#</span>
                        <span>{item.short_code}</span>
                      </Badge>
                      <CopyButton
                        value={`#${item.short_code}`}
                        label={t.approvals.copyCodeAction}
                      />
                      <DropdownMenu>
                        <Tooltip>
                          <TooltipTrigger
                            render={
                              <DropdownMenuTrigger
                                render={
                                  <Button
                                    type="button"
                                    variant="ghost"
                                    size="icon-xs"
                                    disabled={cardBusy}
                                    aria-label={interpolate(t.common.actionsForAria, {
                                      name: `#${item.short_code}`,
                                    })}
                                  />
                                }
                              />
                            }
                          >
                            <MoreHorizontalIcon aria-hidden="true" />
                          </TooltipTrigger>
                          <TooltipContent>{t.common.actions}</TooltipContent>
                        </Tooltip>
                        <DropdownMenuContent align="end" finalFocus={menuFinalFocus}>
                          <DropdownMenuGroup>
                            <DropdownMenuItem
                              disabled={cardBusy}
                              onClick={() => void handleApprove(item)}
                            >
                              <CheckIcon aria-hidden="true" />
                              <span>{t.approvals.approveSend}</span>
                            </DropdownMenuItem>
                            {editable ? (
                              <DropdownMenuItem
                                disabled={cardBusy}
                                onClick={() => runDialogAction(() => openEditDraft(item, draft))}
                              >
                                <PencilIcon aria-hidden="true" />
                                <span>{t.approvals.editSend}</span>
                              </DropdownMenuItem>
                            ) : null}
                            <DropdownMenuItem onClick={() => void copy(`#${item.short_code}`)}>
                              <CopyIcon aria-hidden="true" />
                              <span>{t.approvals.copyCodeAction}</span>
                            </DropdownMenuItem>
                            {draft.trim() ? (
                              <DropdownMenuItem onClick={() => void copy(draft)}>
                                <CopyIcon aria-hidden="true" />
                                <span>{t.common.copy}</span>
                              </DropdownMenuItem>
                            ) : null}
                          </DropdownMenuGroup>
                          <DropdownMenuSeparator />
                          <DropdownMenuGroup>
                            <DropdownMenuItem
                              variant="destructive"
                              disabled={cardBusy}
                              onClick={() => void handleReject(item)}
                            >
                              <XIcon aria-hidden="true" />
                              <span>{t.approvals.reject}</span>
                            </DropdownMenuItem>
                          </DropdownMenuGroup>
                        </DropdownMenuContent>
                      </DropdownMenu>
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
                            {taskProgress !== null ? (
                              <Progress
                                value={taskProgress}
                                size="sm"
                                variant={taskProgressVariant(taskStatusRaw, taskProgress)}
                                aria-label={t.tasks.progressField}
                              />
                            ) : null}
                          </ItemContent>
                        </Item>
                      ) : (
                        <HighlightedCodeBlock
                          code={rawPayloadJson}
                          language="json"
                          title={null}
                          size="sm"
                          wrap
                          contentClassName="max-h-48"
                        />
                      )
                    ) : draft.trim().length > 0 ? (
                      <Bubble variant="outline" align="start" className="max-w-full">
                        <BubbleContent>
                          <FormattedMessageContent text={draft} />
                        </BubbleContent>
                      </Bubble>
                    ) : showRawPayloadFallback ? (
                      <HighlightedCodeBlock
                        code={rawPayloadJson}
                        language="json"
                        title={null}
                        size="sm"
                        wrap
                        contentClassName="max-h-48"
                      />
                    ) : null}

                    {pollOptions.length > 0 ? (
                      <Item variant="outline" size="xs">
                        <ItemContent className="gap-1.5">
                          <ItemTitle>{t.approvals.pollOptionsLabel}</ItemTitle>
                          <div className="flex flex-wrap gap-1.5">
                            {pollOptions.map((opt, idx) => (
                              <Badge key={`${item.id}-opt-${idx}`} variant="secondary">
                                {opt}
                              </Badge>
                            ))}
                          </div>
                        </ItemContent>
                      </Item>
                    ) : null}

                    {linkHref ? (
                      <Item variant="muted" size="xs">
                        <ItemMedia variant="icon" tone="muted">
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
                      variant="default"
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
                        onClick={() => openEditDraft(item, draft)}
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
                  </ContextMenuTrigger>
                  <ContextMenuContent className="min-w-48" finalFocus={menuFinalFocus}>
                    <ContextMenuGroup>
                      <ContextMenuItem
                        disabled={cardBusy}
                        onClick={() => void handleApprove(item)}
                      >
                        <CheckIcon aria-hidden="true" />
                        <span>{t.approvals.approveSend}</span>
                      </ContextMenuItem>
                      {editable ? (
                        <ContextMenuItem
                          disabled={cardBusy}
                          onClick={() => runDialogAction(() => openEditDraft(item, draft))}
                        >
                          <PencilIcon aria-hidden="true" />
                          <span>{t.approvals.editSend}</span>
                        </ContextMenuItem>
                      ) : null}
                      <ContextMenuItem
                        onClick={() => void copy(`#${item.short_code}`)}
                      >
                        <CopyIcon aria-hidden="true" />
                        <span>{t.approvals.copyCodeAction}</span>
                      </ContextMenuItem>
                      {draft.trim() ? (
                        <ContextMenuItem onClick={() => void copy(draft)}>
                          <CopyIcon aria-hidden="true" />
                          <span>{t.common.copy}</span>
                        </ContextMenuItem>
                      ) : null}
                    </ContextMenuGroup>
                    <ContextMenuSeparator />
                    <ContextMenuGroup>
                      <ContextMenuItem
                        variant="destructive"
                        disabled={cardBusy}
                        onClick={() => void handleReject(item)}
                      >
                        <XIcon aria-hidden="true" />
                        <span>{t.approvals.reject}</span>
                      </ContextMenuItem>
                    </ContextMenuGroup>
                  </ContextMenuContent>
                </ContextMenu>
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
            setEditDraftError(false);
            setEditDraftTouched(false);
          }
        }}
      >
        <ResponsiveDialogContent initialFocus={editTextareaRef}>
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
              onCompositionEnd={onCompositionEnd}
              onKeyDown={(e) => {
                blockImeEnter(e);
                if (
                  e.key === "Enter" &&
                  (e.metaKey || e.ctrlKey) &&
                  !isImeComposing(e) &&
                  !isEditBusy
                ) {
                  e.preventDefault();
                  e.currentTarget.requestSubmit();
                }
              }}
              onSubmit={(e) => {
                e.preventDefault();
                if (!editing || isEditBusy) return;
                if (!editedText.trim()) {
                  setEditDraftTouched(true);
                  setEditDraftError(true);
                  editTextareaRef.current?.focus();
                  return;
                }
                setEditDraftError(false);
                void handleApprove(editing, editedText.trim());
              }}
            >
              <FieldGroup>
                <Field
                  data-invalid={editDraftError || undefined}
                  data-disabled={isEditBusy || undefined}
                >
                  <FieldLabel htmlFor="approval-edit-text">{t.approvals.editDraftLabel}</FieldLabel>
                  <InputGroup data-disabled={isEditBusy ? "true" : undefined}>
                    <InputGroupTextarea
                      ref={editTextareaRef}
                      id="approval-edit-text"
                      required
                      rows={5}
                      className="max-h-48 overflow-y-auto"
                      disabled={isEditBusy}
                      value={editedText}
                      aria-invalid={editDraftError}
                      aria-describedby={editDraftError ? "approval-edit-error" : undefined}
                      onChange={(e) => {
                        const next = e.target.value;
                        setEditedText(next);
                        setEditDraftTouched(true);
                        if (editDraftError && next.trim()) {
                          setEditDraftError(false);
                        }
                      }}
                      onBlur={() => {
                        if (editDraftTouched && !editedText.trim()) {
                          setEditDraftError(true);
                        }
                      }}
                    />
                    <InputGroupAddon align="block-end" className="justify-between pt-0">
                      <InputGroupText className="text-xs tabular-nums">
                        {interpolate(t.approvals.draftCharsCount, {
                          count: formatNumber(editedText.trim().length, locale),
                        })}
                      </InputGroupText>
                    </InputGroupAddon>
                  </InputGroup>
                  {editDraftError ? (
                    <FieldError id="approval-edit-error">{t.common.fieldRequired}</FieldError>
                  ) : null}
                </Field>
              </FieldGroup>
            </form>
          </ResponsiveDialogBody>
          <ResponsiveDialogFooter showCloseButton closeLabel={t.common.cancel}>
            <KbdGroup className="me-auto hidden self-center sm:inline-flex">
              {SUBMIT_SHORTCUT_KEYS.map((key) => (
                <Kbd key={key}>{key}</Kbd>
              ))}
            </KbdGroup>
            <Button
              type="submit"
              form="edit-approval-form"
              variant="brand"
              disabled={isEditBusy}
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
        open={bulkConfirm.open}
        onOpenChange={(open) => {
          if (!open && !bulkBusy) {
            setBulkConfirm((prev) => ({ ...prev, open: false }));
          }
        }}
        title={
          bulkConfirm.action === "approve"
            ? interpolate(t.approvals.bulkApproveConfirmTitle, {
                count: formatNumber(selectedCount, locale),
              })
            : bulkConfirm.action === "reject"
              ? interpolate(t.approvals.bulkRejectConfirmTitle, {
                  count: formatNumber(selectedCount, locale),
                })
              : interpolate(t.approvals.bulkDeleteConfirmTitle, {
                  count: formatNumber(selectedCount, locale),
                })
        }
        description={
          bulkConfirm.action === "approve"
            ? t.approvals.bulkApproveConfirmDescription
            : bulkConfirm.action === "reject"
              ? t.approvals.bulkRejectConfirmDescription
              : t.approvals.bulkDeleteConfirmDescription
        }
        confirmLabel={
          bulkConfirm.action === "approve"
            ? t.approvals.bulkApproveAction
            : bulkConfirm.action === "reject"
              ? t.approvals.bulkRejectAction
              : t.approvals.bulkDeleteAction
        }
        confirmIcon={
          bulkConfirm.action === "approve" ? (
            <CheckIcon data-icon="inline-start" aria-hidden="true" />
          ) : bulkConfirm.action === "reject" ? (
            <XIcon data-icon="inline-start" aria-hidden="true" />
          ) : (
            <TrashIcon data-icon="inline-start" aria-hidden="true" />
          )
        }
        variant={bulkConfirm.action === "approve" ? "brand" : "destructive"}
        busy={bulkBusy}
        onConfirm={handleBulkConfirm}
      />
    </div>
  );
}
