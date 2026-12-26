import * as React from "react";
import { cn } from "cn";
import {
  BellRingIcon,
  ChevronDownIcon,
  CircleCheckIcon,
  Columns3Icon,
  EyeIcon,
  ListChecksIcon,
  ListTodoIcon,
  LockIcon,
  MessageSquareIcon,
  MoreHorizontalIcon,
  PencilIcon,
  PlusIcon,
  RefreshCwIcon,
  SearchIcon,
  TableIcon,
  TrashIcon,
} from "lucide-react";
import { AccountBadge, AccountColorDot } from "@/components/account-badge";
import { BulkSelectionBar } from "@/components/bulk-selection-bar";
import { ConfirmAlertDialog } from "@/components/confirm-alert-dialog";
import { ContactName } from "@/components/contact-name";
import {
  DateTimePicker,
  epochToLocalDateTimeInput,
  localDateTimeInputToEpochSec,
} from "@/components/date-picker";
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
import { TaskPriorityBadge, TaskStatusBadge } from "@/components/status-badges";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardAction, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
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
import {
  Field,
  FieldError,
  FieldGroup,
  FieldLabel,
  FieldTitle,
} from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import {
  Item,
  ItemActions,
  ItemContent,
  ItemDescription,
  ItemGroup,
  ItemMedia,
  ItemTitle,
} from "@/components/ui/item";
import { Progress } from "@/components/ui/progress";
import { ScrollArea } from "@/components/ui/scroll-area";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Separator } from "@/components/ui/separator";
import { Slider } from "@/components/ui/slider";
import { Spinner } from "@/components/ui/spinner";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Textarea } from "@/components/ui/textarea";
import { toast } from "@/components/ui/toast";
import { Toggle } from "@/components/ui/toggle";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import { matchesSearchQuery } from "@/lib/search-normalize";
import { interpolate, useI18n } from "@/i18n/context";
import {
  formatDateTime,
  formatNumber,
  formatPercent,
  toIsoDateTime,
} from "@/i18n/formatters";
import { api, type TaskDTO, type TaskPriority, type TaskStatus } from "@/lib/api";
import { getCached, invalidateCache, setCached } from "@/lib/swr-cache";
import { useWorkspace } from "@/lib/workspace-context";

type TaskViewMode = "board" | "table";

const BOARD_STATUSES: TaskStatus[] = ["new", "in_progress", "waiting", "done", "overdue"];
const TABLE_PAGE_SIZE = 20;

export default function TasksView() {
  const { accounts, activeAccountId, openInboxThread, subscribeEvents } = useWorkspace();
  const { locale, t } = useI18n();
  const { onCompositionEnd, blockImeEnter } = useImeEnterGuard();
  const titleInputRef = React.useRef<HTMLInputElement | null>(null);

  const tasksCacheKey = `tasks:${activeAccountId ?? "all"}`;
  const [tasks, setTasks] = React.useState<TaskDTO[]>(
    () => getCached<TaskDTO[]>(tasksCacheKey)?.data ?? [],
  );
  const [viewMode, setViewMode] = React.useState<TaskViewMode>("board");
  const [query, setQuery] = React.useState("");
  const [priorityFilter, setPriorityFilter] = React.useState<TaskPriority | null>(null);
  const [statusFilter, setStatusFilter] = React.useState<TaskStatus | null>(null);
  const [page, setPage] = React.useState(1);
  const [loading, setLoading] = React.useState(() => getCached<TaskDTO[]>(tasksCacheKey) === null);
  const [loadError, setLoadError] = React.useState<string | null>(null);
  const [dialogOpen, setDialogOpen] = React.useState(false);
  const [editing, setEditing] = React.useState<TaskDTO | null>(null);
  const [deleteId, setDeleteId] = React.useState<string | null>(null);
  const [deleting, setDeleting] = React.useState(false);
  const [saving, setSaving] = React.useState(false);
  const [busyTaskIds, setBusyTaskIds] = React.useState<Set<string>>(() => new Set());
  const [followupTaskIds, setFollowupTaskIds] = React.useState<Set<string>>(() => new Set());
  const [titleError, setTitleError] = React.useState(false);
  const [titleTouched, setTitleTouched] = React.useState(false);
  const [selectMode, setSelectMode] = React.useState(false);
  const [selectedIds, setSelectedIds] = React.useState<Set<string>>(() => new Set());
  const [bulkDeleteOpen, setBulkDeleteOpen] = React.useState(false);
  const [bulkBusy, setBulkBusy] = React.useState(false);

  const reqIdRef = React.useRef(0);
  const busyTaskIdsRef = React.useRef(new Set<string>());
  const lastSelectedIdRef = React.useRef<string | null>(null);

  const accountMap = React.useMemo(
    () => new Map(accounts.map((a) => [a.id, a])),
    [accounts],
  );

  // Form fields
  const [accountId, setAccountId] = React.useState("");
  const [title, setTitle] = React.useState("");
  const [description, setDescription] = React.useState("");
  const [status, setStatus] = React.useState<TaskStatus>("new");
  const [priority, setPriority] = React.useState<TaskPriority>("medium");
  const [progressPct, setProgressPct] = React.useState(0);
  const [visibility, setVisibility] = React.useState<"private" | "shared">("private");
  const [dueAtInput, setDueAtInput] = React.useState("");
  const [note, setNote] = React.useState("");

  const loadTasks = React.useCallback(
    async (opts?: { silent?: boolean }) => {
      const reqId = ++reqIdRef.current;
      const key = `tasks:${activeAccountId ?? "all"}`;
      const cached = getCached<TaskDTO[]>(key);
      if (cached) {
        setTasks(cached.data);
        setLoading(false);
      } else if (!opts?.silent) {
        setTasks([]);
        setLoading(true);
      }
      setLoadError(null);
      try {
        const list = await api.tasks.list(activeAccountId);
        if (reqId !== reqIdRef.current) return;
        setCached(key, list, 30_000);
        setTasks(list);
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
    void loadTasks();
  }, [loadTasks]);

  React.useEffect(() => {
    return subscribeEvents((event) => {
      if (event.type === "task.followup" || event.type === "task.upserted") {
        const rawTask = event.payload.task;
        if (
          rawTask &&
          typeof rawTask === "object" &&
          "id" in rawTask &&
          typeof rawTask.id === "string" &&
          rawTask.id
        ) {
          const taskObj = rawTask as TaskDTO;
          if (activeAccountId && taskObj.account_id && taskObj.account_id !== activeAccountId) {
            return;
          }
          if (event.type === "task.followup") {
            setFollowupTaskIds((prev) => {
              const next = new Set(prev);
              next.add(taskObj.id);
              return next;
            });
          }
          const cacheKey = `tasks:${activeAccountId ?? "all"}`;
          React.startTransition(() => {
            setTasks((prev) => {
              const exists = prev.some((item) => item.id === taskObj.id);
              const next = exists
                ? prev.map((item) => (item.id === taskObj.id ? taskObj : item))
                : [taskObj, ...prev];
              setCached(cacheKey, next, 30_000);
              return next;
            });
          });
          return;
        }
        invalidateCache("tasks:");
        void loadTasks();
        return;
      }
      if (event.type === "task.deleted") {
        const deletedTaskId =
          typeof event.payload.task_id === "string" ? event.payload.task_id : "";
        if (deletedTaskId) {
          const cacheKey = `tasks:${activeAccountId ?? "all"}`;
          React.startTransition(() => {
            setTasks((prev) => {
              const next = prev.filter((item) => item.id !== deletedTaskId);
              setCached(cacheKey, next, 30_000);
              return next;
            });
          });
          setSelectedIds((prev) => {
            if (!prev.has(deletedTaskId)) return prev;
            const next = new Set(prev);
            next.delete(deletedTaskId);
            return next;
          });
          return;
        }
        invalidateCache("tasks:");
        void loadTasks();
        return;
      }
      if (event.type === "zalo.board_updated" || event.type === "system.resync_required") {
        invalidateCache("tasks:");
        void loadTasks();
      }
    });
  }, [subscribeEvents, activeAccountId, loadTasks]);

  const summary = React.useMemo(() => {
    let active = 0;
    let overdue = 0;
    let done = 0;
    for (const item of tasks) {
      if (item.status === "done") done++;
      else if (item.status === "overdue") overdue++;
      else if (item.status !== "archived") active++;
    }
    return { active, overdue, done };
  }, [tasks]);

  const deferredQuery = React.useDeferredValue(query);
  const filteredTasks = React.useMemo(() => {
    return tasks.filter((item) => {
      if (statusFilter && item.status !== statusFilter) return false;
      if (priorityFilter && item.priority !== priorityFilter) return false;
      return matchesSearchQuery(
        deferredQuery,
        item.title,
        item.description,
        item.account_label,
        item.source_thread_name,
        item.source_thread_alias,
        item.source_thread_original_name,
      );
    });
  }, [tasks, deferredQuery, priorityFilter, statusFilter]);

  const archivedCount = React.useMemo(
    () => filteredTasks.filter((item) => item.status === "archived").length,
    [filteredTasks],
  );

  React.useEffect(() => {
    setPage(1);
  }, [deferredQuery, priorityFilter, statusFilter, activeAccountId]);

  React.useEffect(() => {
    setSelectMode(false);
    setSelectedIds(new Set());
    lastSelectedIdRef.current = null;
  }, [activeAccountId]);

  React.useEffect(() => {
    const present = new Set(tasks.map((item) => item.id));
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
    if (!loading && tasks.length === 0) {
      setSelectMode(false);
      lastSelectedIdRef.current = null;
    }
  }, [tasks, loading]);

  React.useEffect(() => {
    if (!selectMode) return;
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key !== "Escape" || event.defaultPrevented) return;
      if (dialogOpen || deleteId !== null || bulkDeleteOpen || bulkBusy) return;
      if (selectedIds.size > 0) {
        setSelectedIds(new Set());
        lastSelectedIdRef.current = null;
      } else {
        setSelectMode(false);
      }
    };
    window.addEventListener("keydown", handleKeyDown);
    return () => window.removeEventListener("keydown", handleKeyDown);
  }, [selectMode, dialogOpen, deleteId, bulkDeleteOpen, bulkBusy, selectedIds.size]);

  const totalTablePages = Math.max(1, Math.ceil(filteredTasks.length / TABLE_PAGE_SIZE));
  const safePage = Math.min(page, totalTablePages);
  const pagedTableTasks = React.useMemo(
    () => filteredTasks.slice((safePage - 1) * TABLE_PAGE_SIZE, safePage * TABLE_PAGE_SIZE),
    [filteredTasks, safePage],
  );
  const boardVisibleTasks = React.useMemo(
    () => filteredTasks.filter((item) => item.status !== "archived"),
    [filteredTasks],
  );
  const currentVisibleTasks = viewMode === "table" ? pagedTableTasks : boardVisibleTasks;
  const selectedCount = selectedIds.size;
  const visibleSelectedCount = React.useMemo(
    () => currentVisibleTasks.reduce((acc, item) => (selectedIds.has(item.id) ? acc + 1 : acc), 0),
    [currentVisibleTasks, selectedIds],
  );
  const allVisibleSelected =
    currentVisibleTasks.length > 0 && visibleSelectedCount === currentVisibleTasks.length;
  const someVisibleSelected = visibleSelectedCount > 0 && !allVisibleSelected;
  const allFilteredSelected =
    filteredTasks.length > 0 && filteredTasks.every((item) => selectedIds.has(item.id));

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

  const toggleTaskSelection = (id: string, orderedList: TaskDTO[], shiftKey = false) => {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (shiftKey && lastSelectedIdRef.current) {
        const startIdx = orderedList.findIndex((item) => item.id === lastSelectedIdRef.current);
        const endIdx = orderedList.findIndex((item) => item.id === id);
        if (startIdx !== -1 && endIdx !== -1) {
          const [from, to] = startIdx < endIdx ? [startIdx, endIdx] : [endIdx, startIdx];
          const shouldSelect = !prev.has(id);
          for (let idx = from; idx <= to; idx += 1) {
            const target = orderedList[idx];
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

  const handleToggleVisibleSelection = () => {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (allVisibleSelected) {
        for (const item of currentVisibleTasks) next.delete(item.id);
      } else {
        for (const item of currentVisibleTasks) next.add(item.id);
      }
      return next;
    });
  };

  const handleToggleColumnSelection = (colTasks: TaskDTO[]) => {
    if (colTasks.length === 0) return;
    const allColSelected = colTasks.every((item) => selectedIds.has(item.id));
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (allColSelected) {
        for (const item of colTasks) next.delete(item.id);
      } else {
        for (const item of colTasks) next.add(item.id);
      }
      return next;
    });
  };

  const handleSelectAllFiltered = () => {
    setSelectedIds(new Set(filteredTasks.map((item) => item.id)));
  };

  const handleClearSelection = () => {
    setSelectedIds(new Set());
    lastSelectedIdRef.current = null;
  };

  const handleBulkUpdateStatus = async (nextStatus: TaskStatus) => {
    if (bulkBusy || selectedIds.size === 0) return;
    const ids = [...selectedIds];
    setBulkBusy(true);
    try {
      const res = await api.tasks.bulk({
        action: "update_status",
        ids,
        status: nextStatus,
      });
      invalidateCache("tasks:");
      if (res.failed.length > 0) {
        toast.add({
          title: interpolate(t.tasks.bulkPartialToast, {
            succeeded: formatNumber(res.succeeded.length, locale),
            failed: formatNumber(res.failed.length, locale),
          }),
          type: "warning",
        });
      } else if (res.succeeded.length > 0) {
        toast.add({
          title: interpolate(t.tasks.bulkUpdatedToast, {
            count: formatNumber(res.succeeded.length, locale),
          }),
          type: "success",
        });
      }
      setSelectedIds(new Set());
      lastSelectedIdRef.current = null;
      await loadTasks({ silent: true });
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setBulkBusy(false);
    }
  };

  const handleBulkUpdatePriority = async (nextPriority: TaskPriority) => {
    if (bulkBusy || selectedIds.size === 0) return;
    const ids = [...selectedIds];
    setBulkBusy(true);
    try {
      const res = await api.tasks.bulk({
        action: "update_priority",
        ids,
        priority: nextPriority,
      });
      invalidateCache("tasks:");
      if (res.failed.length > 0) {
        toast.add({
          title: interpolate(t.tasks.bulkPartialToast, {
            succeeded: formatNumber(res.succeeded.length, locale),
            failed: formatNumber(res.failed.length, locale),
          }),
          type: "warning",
        });
      } else if (res.succeeded.length > 0) {
        toast.add({
          title: interpolate(t.tasks.bulkUpdatedToast, {
            count: formatNumber(res.succeeded.length, locale),
          }),
          type: "success",
        });
      }
      setSelectedIds(new Set());
      lastSelectedIdRef.current = null;
      await loadTasks({ silent: true });
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setBulkBusy(false);
    }
  };

  const handleConfirmBulkDelete = async () => {
    if (bulkBusy || selectedIds.size === 0) return;
    const ids = [...selectedIds];
    setBulkBusy(true);
    try {
      const res = await api.tasks.bulk({
        action: "delete",
        ids,
      });
      const succeededSet = new Set(res.succeeded);
      invalidateCache("tasks:");
      if (succeededSet.size > 0) {
        setTasks((prev) => prev.filter((item) => !succeededSet.has(item.id)));
        setSelectedIds((prev) => {
          const next = new Set(prev);
          for (const id of succeededSet) next.delete(id);
          return next;
        });
      }
      setBulkDeleteOpen(false);
      if (res.failed.length > 0) {
        toast.add({
          title: interpolate(t.tasks.bulkPartialToast, {
            succeeded: formatNumber(res.succeeded.length, locale),
            failed: formatNumber(res.failed.length, locale),
          }),
          type: "warning",
        });
        await loadTasks({ silent: true });
      } else if (res.succeeded.length > 0) {
        toast.add({
          title: interpolate(t.tasks.bulkDeletedToast, {
            count: formatNumber(res.succeeded.length, locale),
          }),
          type: "success",
        });
      }
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setBulkBusy(false);
    }
  };

  const openCreate = () => {
    setEditing(null);
    setAccountId(activeAccountId ?? accounts[0]?.id ?? "");
    setTitle("");
    setDescription("");
    setStatus("new");
    setPriority("medium");
    setProgressPct(0);
    setVisibility("private");
    setDueAtInput("");
    setNote("");
    setTitleError(false);
    setTitleTouched(false);
    setDialogOpen(true);
  };

  const openEdit = (task: TaskDTO) => {
    setEditing(task);
    setAccountId(task.account_id);
    setTitle(task.title);
    setDescription(task.description);
    setStatus(task.status);
    setPriority(task.priority);
    setProgressPct(task.progress_pct);
    setVisibility(task.visibility);
    setDueAtInput(epochToLocalDateTimeInput(task.due_at));
    setNote("");
    setTitleError(false);
    setTitleTouched(false);
    setDialogOpen(true);
  };

  const handleSave = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (saving) return;
    if (!title.trim()) {
      setTitleTouched(true);
      setTitleError(true);
      titleInputRef.current?.focus();
      return;
    }
    setTitleError(false);
    setSaving(true);
    try {
      const dueAtEpoch = localDateTimeInputToEpochSec(dueAtInput);
      if (editing) {
        await api.tasks.update(editing.id, {
          title: title.trim(),
          description: description.trim(),
          status,
          priority,
          progress_pct: progressPct,
          visibility,
          due_at: dueAtEpoch,
          ...(note.trim() ? { note: note.trim() } : {}),
        });
        invalidateCache("tasks:");
        toast.add({ title: t.tasks.savedToast, type: "success" });
      } else {
        const targetAccountId = accountId || accounts[0]?.id || "";
        if (!targetAccountId) {
          toast.add({ title: t.connections.noAccountsTitle, type: "error" });
          return;
        }
        await api.tasks.create({
          account_id: targetAccountId,
          title: title.trim(),
          description: description.trim(),
          priority,
          visibility,
          ...(dueAtEpoch > 0 ? { due_at: dueAtEpoch } : {}),
        });
        invalidateCache("tasks:");
        toast.add({ title: t.tasks.createdToast, type: "success" });
      }
      setDialogOpen(false);
      await loadTasks();
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setSaving(false);
    }
  };

  const handleQuickProgress = async (task: TaskDTO, nextPct: number) => {
    if (busyTaskIdsRef.current.has(task.id)) return;
    busyTaskIdsRef.current.add(task.id);
    setBusyTaskIds((prev) => new Set(prev).add(task.id));
    try {
      const nextStatus: TaskStatus =
        nextPct >= 100 ? "done" : task.status === "new" ? "in_progress" : task.status;
      await api.tasks.update(task.id, {
        title: task.title,
        description: task.description,
        status: nextStatus,
        priority: task.priority,
        progress_pct: nextPct,
        visibility: task.visibility,
      });
      invalidateCache("tasks:");
      setFollowupTaskIds((prev) => {
        if (!prev.has(task.id)) return prev;
        const next = new Set(prev);
        next.delete(task.id);
        return next;
      });
      toast.add({
        title:
          nextPct >= 100
            ? t.tasks.markedDoneToast
            : interpolate(t.tasks.progressUpdatedToast, {
                percent: formatPercent(nextPct / 100, locale),
              }),
        type: "success",
      });
      await loadTasks();
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      busyTaskIdsRef.current.delete(task.id);
      setBusyTaskIds((prev) => {
        const next = new Set(prev);
        next.delete(task.id);
        return next;
      });
    }
  };

  const handleMarkDone = async (task: TaskDTO) => handleQuickProgress(task, 100);

  const confirmDelete = async () => {
    if (!deleteId || deleting) return;
    setDeleting(true);
    try {
      await api.tasks.remove(deleteId);
      invalidateCache("tasks:");
      setTasks((prev) => prev.filter((item) => item.id !== deleteId));
      toast.add({ title: t.tasks.deletedToast, type: "success" });
      setDeleteId(null);
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setDeleting(false);
    }
  };

  const accountItems = React.useMemo(
    () => accounts.map((a) => ({ value: a.id, label: a.label })),
    [accounts],
  );

  const statusItems = React.useMemo(
    () =>
      (["new", "in_progress", "waiting", "done", "overdue", "archived"] as const).map((s) => ({
        value: s,
        label: t.tasks.statuses[s],
      })),
    [t],
  );

  const statusFilterItems = React.useMemo(
    () => [
      { value: null as TaskStatus | null, label: t.tasks.allStatuses },
      ...(["new", "in_progress", "waiting", "done", "overdue", "archived"] as const).map((s) => ({
        value: s as TaskStatus | null,
        label: t.tasks.statuses[s],
      })),
    ],
    [t],
  );

  const priorityFilterItems = React.useMemo(
    () => [
      { value: null as TaskPriority | null, label: t.tasks.allPriorities },
      ...(["urgent", "high", "medium", "low"] as const).map((p) => ({
        value: p as TaskPriority | null,
        label: t.tasks.priorities[p],
      })),
    ],
    [t],
  );

  const renderTaskActionsMenu = (task: TaskDTO) => {
    const isTaskBusy = busyTaskIds.has(task.id);
    return (
      <DropdownMenu>
        <DropdownMenuTrigger
          render={
            <Button
              type="button"
              variant="ghost"
              size="icon-sm"
              disabled={isTaskBusy}
              aria-label={interpolate(t.common.actionsForAria, { name: task.title })}
            />
          }
        >
          {isTaskBusy ? <Spinner /> : <MoreHorizontalIcon aria-hidden="true" />}
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          <DropdownMenuGroup>
            <DropdownMenuItem onClick={() => openEdit(task)}>
              <PencilIcon aria-hidden="true" />
              <span>{t.tasks.editTaskAction}</span>
            </DropdownMenuItem>
            {task.source_thread_id ? (
              <DropdownMenuItem
                onClick={() => openInboxThread(task.account_id, task.source_thread_id)}
              >
                <MessageSquareIcon aria-hidden="true" />
                <span>{t.tasks.openThreadAction}</span>
              </DropdownMenuItem>
            ) : null}
          </DropdownMenuGroup>
          {task.status !== "done" ? (
            <>
              <DropdownMenuSeparator />
              <DropdownMenuGroup>
                {([25, 50, 75] as const).map((pct) => (
                  <DropdownMenuItem
                    key={pct}
                    disabled={isTaskBusy}
                    onClick={() => void handleQuickProgress(task, pct)}
                  >
                    <RefreshCwIcon aria-hidden="true" />
                    <span>
                      {t.tasks.quickProgressLabel}: {formatPercent(pct / 100, locale)}
                    </span>
                  </DropdownMenuItem>
                ))}
                <DropdownMenuItem disabled={isTaskBusy} onClick={() => void handleMarkDone(task)}>
                  <CircleCheckIcon aria-hidden="true" />
                  <span>{t.tasks.markDoneAction}</span>
                </DropdownMenuItem>
              </DropdownMenuGroup>
            </>
          ) : null}
          <DropdownMenuSeparator />
          <DropdownMenuGroup>
            <DropdownMenuItem variant="destructive" onClick={() => setDeleteId(task.id)}>
              <TrashIcon aria-hidden="true" />
              <span>{t.common.delete}</span>
            </DropdownMenuItem>
          </DropdownMenuGroup>
        </DropdownMenuContent>
      </DropdownMenu>
    );
  };

  const renderTaskContextMenuContent = (task: TaskDTO) => {
    const isTaskBusy = busyTaskIds.has(task.id);
    return (
      <ContextMenuContent>
        <ContextMenuGroup>
          <ContextMenuItem onClick={() => openEdit(task)}>
            <PencilIcon aria-hidden="true" />
            <span>{t.tasks.editTaskAction}</span>
          </ContextMenuItem>
          {task.source_thread_id ? (
            <ContextMenuItem
              onClick={() => openInboxThread(task.account_id, task.source_thread_id)}
            >
              <MessageSquareIcon aria-hidden="true" />
              <span>{t.tasks.openThreadAction}</span>
            </ContextMenuItem>
          ) : null}
        </ContextMenuGroup>
        {task.status !== "done" ? (
          <>
            <ContextMenuSeparator />
            <ContextMenuGroup>
              {([25, 50, 75] as const).map((pct) => (
                <ContextMenuItem
                  key={pct}
                  disabled={isTaskBusy}
                  onClick={() => void handleQuickProgress(task, pct)}
                >
                  <RefreshCwIcon aria-hidden="true" />
                  <span>
                    {t.tasks.quickProgressLabel}: {formatPercent(pct / 100, locale)}
                  </span>
                </ContextMenuItem>
              ))}
              <ContextMenuItem disabled={isTaskBusy} onClick={() => void handleMarkDone(task)}>
                <CircleCheckIcon aria-hidden="true" />
                <span>{t.tasks.markDoneAction}</span>
              </ContextMenuItem>
            </ContextMenuGroup>
          </>
        ) : null}
        <ContextMenuSeparator />
        <ContextMenuGroup>
          <ContextMenuItem variant="destructive" onClick={() => setDeleteId(task.id)}>
            <TrashIcon aria-hidden="true" />
            <span>{t.common.delete}</span>
          </ContextMenuItem>
        </ContextMenuGroup>
      </ContextMenuContent>
    );
  };

  const hasActiveFilters =
    query.trim().length > 0 || priorityFilter !== null || statusFilter !== null;

  const clearAllFilters = () => {
    setQuery("");
    setPriorityFilter(null);
    setStatusFilter(null);
    setPage(1);
  };

  const renderNoFilterMatches = () => (
    <Empty>
      <EmptyHeader>
        <EmptyMedia variant="icon">
          <SearchIcon aria-hidden="true" />
        </EmptyMedia>
        <EmptyTitle>{t.tasks.noFilterMatchesTitle}</EmptyTitle>
        <EmptyDescription>{t.tasks.noFilterMatchesDescription}</EmptyDescription>
      </EmptyHeader>
      <EmptyContent>
        <Button type="button" variant="outline" size="sm" onClick={clearAllFilters}>
          {t.common.clearFilters}
        </Button>
      </EmptyContent>
    </Empty>
  );

  return (
    <div className="flex w-full min-w-0 flex-col gap-6">
      <PageHeader
        eyebrow={t.tasks.eyebrow}
        title={t.tasks.title}
        subtitle={t.tasks.subtitle}
        actions={
          <>
            {tasks.length > 0 ? (
              <div className="flex flex-wrap items-center gap-1.5">
                <Badge variant="secondary" className="tabular-nums">
                  {interpolate(t.tasks.summaryActive, {
                    count: formatNumber(summary.active, locale),
                  })}
                </Badge>
                {summary.overdue > 0 ? (
                  <Badge variant="destructive" className="tabular-nums">
                    {interpolate(t.tasks.summaryOverdue, {
                      count: formatNumber(summary.overdue, locale),
                    })}
                  </Badge>
                ) : null}
                <Badge variant="outline" className="tabular-nums">
                  {interpolate(t.tasks.summaryDone, {
                    count: formatNumber(summary.done, locale),
                  })}
                </Badge>
              </div>
            ) : null}
            {tasks.length > 0 ? (
              <Toggle
                variant="outline"
                size="sm"
                disabled={bulkBusy}
                pressed={selectMode}
                onPressedChange={toggleSelectMode}
              >
                <ListChecksIcon data-icon="inline-start" aria-hidden="true" />
                <span>
                  {selectMode ? t.tasks.exitSelectModeAction : t.tasks.selectModeAction}
                </span>
              </Toggle>
            ) : null}
            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={loading || bulkBusy}
              onClick={() => void loadTasks()}
            >
              {loading ? (
                <Spinner data-icon="inline-start" />
              ) : (
                <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
              )}
              <span>{t.common.refresh}</span>
            </Button>
            <Button
              type="button"
              variant="brand"
              size="sm"
              disabled={accounts.length === 0 || bulkBusy}
              onClick={openCreate}
            >
              <PlusIcon data-icon="inline-start" aria-hidden="true" />
              <span>{t.tasks.newTaskAction}</span>
            </Button>
          </>
        }
      />

      {loadError ? (
        <LoadErrorAlert message={loadError} onRetry={() => void loadTasks()} />
      ) : null}

      {loading && tasks.length === 0 ? (
        <SectionLoadingSkeleton variant={viewMode === "table" ? "table" : "board"} rows={5} />
      ) : loadError && tasks.length === 0 ? null : tasks.length === 0 ? (
        <Empty>
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <ListTodoIcon aria-hidden="true" />
            </EmptyMedia>
            <EmptyTitle>{t.tasks.noTasksTitle}</EmptyTitle>
            <EmptyDescription>{t.tasks.noTasksDescription}</EmptyDescription>
          </EmptyHeader>
          {accounts.length > 0 ? (
            <EmptyContent>
              <Button type="button" variant="brand" onClick={openCreate}>
                <PlusIcon data-icon="inline-start" aria-hidden="true" />
                <span>{t.tasks.newTaskAction}</span>
              </Button>
            </EmptyContent>
          ) : null}
        </Empty>
      ) : (
        <Tabs
          value={viewMode}
          onValueChange={(val) => {
            if (val === "board" || val === "table") {
              setViewMode(val);
            }
          }}
        >
          <div className="flex flex-wrap items-center justify-between gap-3">
            <TabsList>
              <TabsTrigger value="board">
                <Columns3Icon data-icon="inline-start" aria-hidden="true" />
                <span>{t.tasks.boardView}</span>
              </TabsTrigger>
              <TabsTrigger value="table">
                <TableIcon data-icon="inline-start" aria-hidden="true" />
                <span>{t.tasks.tableView}</span>
              </TabsTrigger>
            </TabsList>

            <div className="flex flex-wrap items-center gap-2">
              <SearchInput
                value={query}
                onValueChange={(next) => {
                  setQuery(next);
                  setPage(1);
                }}
                placeholder={t.tasks.searchPlaceholder}
                className="w-full sm:w-64"
              />

              <Select
                items={statusFilterItems}
                value={statusFilter}
                onValueChange={(val) => {
                  setStatusFilter((val ?? null) as TaskStatus | null);
                  setPage(1);
                }}
              >
                <SelectTrigger aria-label={t.tasks.statusField} className="w-40">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent alignItemWithTrigger={false}>
                  <SelectGroup>
                    {statusFilterItems.map((item) => (
                      <SelectItem key={item.value ?? "__all"} value={item.value}>
                        {item.label}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>

              <Select
                items={priorityFilterItems}
                value={priorityFilter}
                onValueChange={(val) => {
                  setPriorityFilter((val ?? null) as TaskPriority | null);
                  setPage(1);
                }}
              >
                <SelectTrigger aria-label={t.tasks.priorityField} className="w-40">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent alignItemWithTrigger={false}>
                  <SelectGroup>
                    {priorityFilterItems.map((item) => (
                      <SelectItem key={item.value ?? "__all"} value={item.value}>
                        {item.label}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            </div>
          </div>

          {selectMode && filteredTasks.length > 0 ? (
            <BulkSelectionBar
              className="mt-4"
              ariaLabel={t.tasks.selectionToolbarAria}
              selectAllAriaLabel={t.tasks.selectAllVisibleAria}
              allVisibleSelected={allVisibleSelected}
              someVisibleSelected={someVisibleSelected}
              selectedCount={selectedCount}
              selectedCountLabel={interpolate(t.tasks.selectedCountLabel, {
                count: formatNumber(selectedCount, locale),
              })}
              showSelectAllFiltered={
                allVisibleSelected &&
                filteredTasks.length > currentVisibleTasks.length &&
                !allFilteredSelected
              }
              selectAllFilteredLabel={interpolate(t.tasks.selectAllFilteredAction, {
                count: formatNumber(filteredTasks.length, locale),
              })}
              onSelectAllFiltered={handleSelectAllFiltered}
              clearSelectionLabel={t.tasks.clearSelectionAction}
              onToggleVisibleSelection={handleToggleVisibleSelection}
              onClearSelection={handleClearSelection}
              disabled={bulkBusy}
              actions={
                <>
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    disabled={selectedCount === 0 || bulkBusy}
                    onClick={() => void handleBulkUpdateStatus("done")}
                  >
                    {bulkBusy ? (
                      <Spinner data-icon="inline-start" />
                    ) : (
                      <CircleCheckIcon data-icon="inline-start" aria-hidden="true" />
                    )}
                    <span>{t.tasks.bulkMarkDoneAction}</span>
                  </Button>

                  <DropdownMenu>
                    <DropdownMenuTrigger
                      render={
                        <Button
                          type="button"
                          variant="outline"
                          size="sm"
                          disabled={selectedCount === 0 || bulkBusy}
                        />
                      }
                    >
                      <span>{t.tasks.bulkStatusAction}</span>
                      <ChevronDownIcon data-icon="inline-end" aria-hidden="true" />
                    </DropdownMenuTrigger>
                    <DropdownMenuContent align="end">
                      <DropdownMenuGroup>
                        {(
                          ["new", "in_progress", "waiting", "done", "overdue", "archived"] as const
                        ).map((st) => (
                          <DropdownMenuItem
                            key={st}
                            disabled={bulkBusy}
                            onClick={() => void handleBulkUpdateStatus(st)}
                          >
                            <span>{t.tasks.statuses[st]}</span>
                          </DropdownMenuItem>
                        ))}
                      </DropdownMenuGroup>
                    </DropdownMenuContent>
                  </DropdownMenu>

                  <DropdownMenu>
                    <DropdownMenuTrigger
                      render={
                        <Button
                          type="button"
                          variant="outline"
                          size="sm"
                          disabled={selectedCount === 0 || bulkBusy}
                        />
                      }
                    >
                      <span>{t.tasks.bulkPriorityAction}</span>
                      <ChevronDownIcon data-icon="inline-end" aria-hidden="true" />
                    </DropdownMenuTrigger>
                    <DropdownMenuContent align="end">
                      <DropdownMenuGroup>
                        {(["urgent", "high", "medium", "low"] as const).map((pr) => (
                          <DropdownMenuItem
                            key={pr}
                            disabled={bulkBusy}
                            onClick={() => void handleBulkUpdatePriority(pr)}
                          >
                            <span>{t.tasks.priorities[pr]}</span>
                          </DropdownMenuItem>
                        ))}
                      </DropdownMenuGroup>
                    </DropdownMenuContent>
                  </DropdownMenu>

                  <Button
                    type="button"
                    variant="destructive"
                    size="sm"
                    disabled={selectedCount === 0 || bulkBusy}
                    onClick={() => setBulkDeleteOpen(true)}
                  >
                    <TrashIcon data-icon="inline-start" aria-hidden="true" />
                    <span>{t.tasks.bulkDeleteAction}</span>
                  </Button>
                </>
              }
            />
          ) : null}

          <TabsContent value="board" className="flex flex-col gap-4 pt-4">
            {filteredTasks.length === 0 && hasActiveFilters ? (
              renderNoFilterMatches()
            ) : (
              <>
                {archivedCount > 0 ? (
                  <Item variant="muted" size="sm">
                    <ItemContent>
                      <ItemDescription className="tabular-nums">
                        {interpolate(t.tasks.archivedHiddenNotice, {
                          count: formatNumber(archivedCount, locale),
                        })}
                      </ItemDescription>
                    </ItemContent>
                    <ItemActions>
                      <Button
                        type="button"
                        variant="outline"
                        size="xs"
                        onClick={() => setViewMode("table")}
                      >
                        {t.tasks.viewInTableAction}
                      </Button>
                    </ItemActions>
                  </Item>
                ) : null}

                <ScrollArea orientation="horizontal" className="w-full">
                  <div className="grid w-full min-w-0 grid-flow-col auto-cols-[minmax(16.5rem,1fr)] gap-4 pb-3">
                  {BOARD_STATUSES.map((colStatus) => {
                    const colTasks = filteredTasks.filter((item) => item.status === colStatus);
                    const colSelectedCount = colTasks.reduce(
                      (acc, item) => (selectedIds.has(item.id) ? acc + 1 : acc),
                      0,
                    );
                    const allColSelected =
                      colTasks.length > 0 && colSelectedCount === colTasks.length;
                    const someColSelected = colSelectedCount > 0 && !allColSelected;
                    return (
                      <Card key={colStatus} variant="surface" size="sm" className="min-w-0">
                        <CardHeader>
                          <CardTitle render={<h2 />} className="flex items-center gap-2 text-sm">
                            {selectMode && colTasks.length > 0 ? (
                              <Checkbox
                                checked={allColSelected}
                                indeterminate={someColSelected}
                                disabled={bulkBusy}
                                aria-label={interpolate(t.tasks.selectColumnAria, {
                                  status: t.tasks.statuses[colStatus],
                                })}
                                onCheckedChange={() => handleToggleColumnSelection(colTasks)}
                              />
                            ) : null}
                            <span>{t.tasks.statuses[colStatus]}</span>
                          </CardTitle>
                          <CardAction>
                            <Badge
                              variant={
                                colStatus === "overdue" && colTasks.length > 0
                                  ? "destructive"
                                  : "outline"
                              }
                              className="tabular-nums"
                            >
                              {formatNumber(colTasks.length, locale)}
                            </Badge>
                          </CardAction>
                        </CardHeader>
                        <CardContent className="flex flex-1 flex-col gap-2.5">
                          {colTasks.length === 0 ? (
                            <Empty variant="outline" size="sm">
                              <EmptyHeader>
                                <EmptyMedia variant="icon">
                                  <ListTodoIcon aria-hidden="true" />
                                </EmptyMedia>
                                <EmptyTitle className="sr-only">
                                  {t.tasks.statuses[colStatus]}
                                </EmptyTitle>
                                <EmptyDescription>{t.tasks.emptyColumn}</EmptyDescription>
                              </EmptyHeader>
                            </Empty>
                          ) : (
                            colTasks.map((task) => {
                              const hasSourceThreadLabel = Boolean(
                                task.source_thread_id &&
                                  (task.source_thread_name ||
                                    task.source_thread_alias ||
                                    task.source_thread_original_name),
                              );
                              const followupCount = task.followup_count ?? 0;
                              const hasFollowup = followupCount > 0 || followupTaskIds.has(task.id);
                              const isSelected = selectMode && selectedIds.has(task.id);
                              return (
                                <ContextMenu key={task.id}>
                                  <ContextMenuTrigger
                                    className="select-text"
                                    render={
                                      <Card
                                        size="sm"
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
                                          toggleTaskSelection(task.id, colTasks, e.shiftKey);
                                        }}
                                      />
                                    }
                                  >
                                    <CardHeader>
                                      <CardTitle
                                        render={<h3 />}
                                        className="flex min-w-0 items-center gap-2 text-sm leading-snug"
                                      >
                                        {selectMode ? (
                                          <Checkbox
                                            checked={isSelected}
                                            disabled={bulkBusy}
                                            aria-label={interpolate(t.tasks.selectTaskAria, {
                                              title: task.title,
                                            })}
                                            onClick={(e) => {
                                              if (e.shiftKey) {
                                                e.preventDefault();
                                                toggleTaskSelection(task.id, colTasks, true);
                                              }
                                            }}
                                            onCheckedChange={() =>
                                              toggleTaskSelection(task.id, colTasks)
                                            }
                                          />
                                        ) : null}
                                        <Button
                                          type="button"
                                          variant="ghost"
                                          size="sm"
                                          onClick={(e) => {
                                            if (selectMode) {
                                              toggleTaskSelection(task.id, colTasks, e.shiftKey);
                                            } else {
                                              openEdit(task);
                                            }
                                          }}
                                          className="h-auto min-h-11 justify-start px-1.5 py-0.5 text-start whitespace-normal sm:min-h-0"
                                        >
                                          {task.title}
                                        </Button>
                                      </CardTitle>
                                      <CardAction>{renderTaskActionsMenu(task)}</CardAction>
                                    </CardHeader>
                                    <CardContent className="flex flex-col gap-2.5">
                                      <div className="flex flex-wrap items-center gap-1.5">
                                        <AccountBadge
                                          label={task.account_label}
                                          colorTag={accountMap.get(task.account_id)?.color_tag}
                                          account={accountMap.get(task.account_id)}
                                        />
                                        <TaskPriorityBadge priority={task.priority} />
                                        {hasFollowup && task.status !== "done" ? (
                                          <Badge variant="warning" className="tabular-nums">
                                            <BellRingIcon data-icon="inline-start" aria-hidden="true" />
                                            <span>
                                              {followupCount > 0
                                                ? interpolate(t.tasks.followupCountBadge, {
                                                    count: formatNumber(followupCount, locale),
                                                  })
                                                : t.tasks.followupBadge}
                                            </span>
                                          </Badge>
                                        ) : null}
                                        {hasSourceThreadLabel ? (
                                          <Badge variant="outline" className="max-w-52">
                                            <ContactName
                                              displayName={task.source_thread_name}
                                              alias={task.source_thread_alias}
                                              originalName={task.source_thread_original_name}
                                              fallback={task.source_thread_id}
                                            />
                                          </Badge>
                                        ) : null}
                                        {task.zalo_reminder_id ? (
                                          <Badge variant="secondary">
                                            <BellRingIcon data-icon="inline-start" aria-hidden="true" />
                                            <span>{t.tasks.linkedReminderBadge}</span>
                                          </Badge>
                                        ) : null}
                                      </div>
                                      <Progress
                                        value={task.progress_pct}
                                        size="sm"
                                        aria-label={t.tasks.progressField}
                                        className="gap-1.5"
                                      />
                                      <div className="flex items-center justify-between gap-2 text-xs text-muted-foreground">
                                        <Badge variant="outline">
                                          {task.visibility === "private" ? (
                                            <LockIcon data-icon="inline-start" aria-hidden="true" />
                                          ) : (
                                            <EyeIcon data-icon="inline-start" aria-hidden="true" />
                                          )}
                                          <span>{t.tasks.visibilityLabels[task.visibility]}</span>
                                        </Badge>
                                        <span className="tabular-nums">
                                          {formatPercent(task.progress_pct / 100, locale)}
                                        </span>
                                      </div>
                                      {hasFollowup && task.status !== "done" ? (
                                        <Button
                                          type="button"
                                          variant="outline"
                                          size="xs"
                                          onClick={() => openEdit(task)}
                                        >
                                          <PencilIcon data-icon="inline-start" aria-hidden="true" />
                                          <span>{t.tasks.followupQuickUpdateAction}</span>
                                        </Button>
                                      ) : null}
                                      {task.due_at > 0 ? (
                                        <time
                                          dateTime={toIsoDateTime(task.due_at)}
                                          className="text-xs text-muted-foreground tabular-nums"
                                        >
                                          {formatDateTime(task.due_at, locale)}
                                        </time>
                                      ) : null}
                                    </CardContent>
                                  </ContextMenuTrigger>
                                  {renderTaskContextMenuContent(task)}
                                </ContextMenu>
                              );
                            })
                          )}
                        </CardContent>
                      </Card>
                    );
                  })}
                  </div>
                </ScrollArea>
              </>
            )}
          </TabsContent>

          <TabsContent value="table" className="flex flex-col gap-4 pt-4">
            {filteredTasks.length === 0 && hasActiveFilters ? (
              renderNoFilterMatches()
            ) : (
              <>
                <Card className="py-0">
                  <Table aria-label={t.tasks.title} className="density-compact">
                    <TableHeader>
                      <TableRow>
                        {selectMode ? (
                          <TableHead className="w-10">
                            <Checkbox
                              checked={allVisibleSelected}
                              indeterminate={someVisibleSelected}
                              disabled={bulkBusy}
                              aria-label={t.tasks.selectAllVisibleAria}
                              onCheckedChange={handleToggleVisibleSelection}
                            />
                          </TableHead>
                        ) : null}
                        <TableHead>{t.tasks.titleField}</TableHead>
                        <TableHead>{t.tasks.accountField}</TableHead>
                        <TableHead>{t.tasks.statusField}</TableHead>
                        <TableHead>{t.tasks.priorityField}</TableHead>
                        <TableHead>{t.tasks.dueDateField}</TableHead>
                        <TableHead>{t.tasks.progressField}</TableHead>
                        <TableHead>{t.tasks.visibilityField}</TableHead>
                        <TableHead className="text-end">{t.common.actions}</TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {pagedTableTasks.map((task) => {
                        const hasSourceThreadLabel = Boolean(
                          task.source_thread_id &&
                            (task.source_thread_name ||
                              task.source_thread_alias ||
                              task.source_thread_original_name),
                        );
                        const followupCount = task.followup_count ?? 0;
                        const hasFollowup = followupCount > 0 || followupTaskIds.has(task.id);
                        const isSelected = selectMode && selectedIds.has(task.id);
                        return (
                          <ContextMenu key={task.id}>
                            <ContextMenuTrigger
                              className="select-text"
                              render={
                                <TableRow
                                  data-state={isSelected ? "selected" : undefined}
                                  className={cn(selectMode && "cursor-pointer")}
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
                                    toggleTaskSelection(task.id, pagedTableTasks, e.shiftKey);
                                  }}
                                />
                              }
                            >
                              {selectMode ? (
                                <TableCell>
                                  <Checkbox
                                    checked={isSelected}
                                    disabled={bulkBusy}
                                    aria-label={interpolate(t.tasks.selectTaskAria, {
                                      title: task.title,
                                    })}
                                    onClick={(e) => {
                                      if (e.shiftKey) {
                                        e.preventDefault();
                                        toggleTaskSelection(task.id, pagedTableTasks, true);
                                      }
                                    }}
                                    onCheckedChange={() =>
                                      toggleTaskSelection(task.id, pagedTableTasks)
                                    }
                                  />
                                </TableCell>
                              ) : null}
                              <TableCell>
                                <div className="flex flex-wrap items-center gap-2">
                                  <Button
                                    type="button"
                                    variant="ghost"
                                    size="sm"
                                    onClick={(e) => {
                                      if (selectMode) {
                                        toggleTaskSelection(task.id, pagedTableTasks, e.shiftKey);
                                      } else {
                                        openEdit(task);
                                      }
                                    }}
                                    className="h-auto min-h-11 justify-start px-1.5 py-0.5 text-start whitespace-normal sm:min-h-0"
                                  >
                                    {task.title}
                                  </Button>
                                  {hasFollowup && task.status !== "done" ? (
                                    <Badge variant="warning" className="tabular-nums">
                                      <BellRingIcon data-icon="inline-start" aria-hidden="true" />
                                      <span>
                                        {followupCount > 0
                                          ? interpolate(t.tasks.followupCountBadge, {
                                              count: formatNumber(followupCount, locale),
                                            })
                                          : t.tasks.followupBadge}
                                      </span>
                                    </Badge>
                                  ) : null}
                                  {hasSourceThreadLabel ? (
                                    <Badge variant="outline" className="max-w-52">
                                      <ContactName
                                        displayName={task.source_thread_name}
                                        alias={task.source_thread_alias}
                                        originalName={task.source_thread_original_name}
                                        fallback={task.source_thread_id}
                                      />
                                    </Badge>
                                  ) : null}
                                  {task.zalo_reminder_id ? (
                                    <Badge variant="secondary">
                                      <BellRingIcon data-icon="inline-start" aria-hidden="true" />
                                      <span>{t.tasks.linkedReminderBadge}</span>
                                    </Badge>
                                  ) : null}
                                </div>
                              </TableCell>
                              <TableCell>
                                <AccountBadge
                                  label={task.account_label}
                                  colorTag={accountMap.get(task.account_id)?.color_tag}
                                  account={accountMap.get(task.account_id)}
                                />
                              </TableCell>
                              <TableCell>
                                <TaskStatusBadge status={task.status} />
                              </TableCell>
                              <TableCell>
                                <TaskPriorityBadge priority={task.priority} />
                              </TableCell>
                              <TableCell className="whitespace-nowrap text-xs text-muted-foreground tabular-nums">
                                {task.due_at > 0 ? (
                                  <time dateTime={toIsoDateTime(task.due_at)}>
                                    {formatDateTime(task.due_at, locale)}
                                  </time>
                                ) : (
                                  "—"
                                )}
                              </TableCell>
                              <TableCell>
                                <div className="flex min-w-28 items-center gap-2">
                                  <Progress
                                    value={task.progress_pct}
                                    size="sm"
                                    aria-label={t.tasks.progressField}
                                    className="flex-1"
                                  />
                                  <span className="text-xs text-muted-foreground tabular-nums">
                                    {formatPercent(task.progress_pct / 100, locale)}
                                  </span>
                                </div>
                              </TableCell>
                              <TableCell>
                                <Badge variant="outline">
                                  {task.visibility === "private" ? (
                                    <LockIcon data-icon="inline-start" aria-hidden="true" />
                                  ) : (
                                    <EyeIcon data-icon="inline-start" aria-hidden="true" />
                                  )}
                                  <span>{t.tasks.visibilityLabels[task.visibility]}</span>
                                </Badge>
                              </TableCell>
                              <TableCell className="text-end">
                                {renderTaskActionsMenu(task)}
                              </TableCell>
                            </ContextMenuTrigger>
                            {renderTaskContextMenuContent(task)}
                          </ContextMenu>
                        );
                      })}
                    </TableBody>
                  </Table>
                </Card>

                <ListPagination
                  page={safePage}
                  pageSize={TABLE_PAGE_SIZE}
                  totalItems={filteredTasks.length}
                  onPageChange={setPage}
                />
              </>
            )}
          </TabsContent>
        </Tabs>
      )}

      <ResponsiveDialog open={dialogOpen} busy={saving} onOpenChange={setDialogOpen}>
        <ResponsiveDialogContent className="sm:max-w-lg">
          <ResponsiveDialogHeader>
            <ResponsiveDialogTitle>
              {editing ? t.tasks.taskDialogEditTitle : t.tasks.taskDialogCreateTitle}
            </ResponsiveDialogTitle>
            <ResponsiveDialogDescription>
              {t.tasks.taskDialogDescription}
            </ResponsiveDialogDescription>
          </ResponsiveDialogHeader>
          <ResponsiveDialogBody>
            <form id="task-form" onSubmit={handleSave} noValidate className="flex flex-col gap-5">
              <FieldGroup>
                {!editing ? (
                  <Field data-disabled={saving || undefined}>
                    <FieldLabel htmlFor="task-account">{t.tasks.accountField}</FieldLabel>
                    <Select
                      items={accountItems}
                      disabled={saving}
                      value={accountId}
                      onValueChange={(v) => v && setAccountId(v)}
                    >
                      <SelectTrigger id="task-account" className="w-full">
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectGroup>
                          {accounts.map((acc) => (
                            <SelectItem key={acc.id} value={acc.id}>
                              <AccountColorDot colorTag={acc.color_tag} />
                              <span className="truncate">{acc.label}</span>
                            </SelectItem>
                          ))}
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                  </Field>
                ) : null}

                <Field
                  data-invalid={titleError ? true : undefined}
                  data-disabled={saving || undefined}
                >
                  <FieldLabel htmlFor="task-title">{t.tasks.titleField}</FieldLabel>
                  <Input
                    ref={titleInputRef}
                    id="task-title"
                    required
                    disabled={saving}
                    value={title}
                    aria-invalid={titleError}
                    aria-describedby={titleError ? "task-title-error" : undefined}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={blockImeEnter}
                    onChange={(e) => {
                      const next = e.target.value;
                      setTitle(next);
                      setTitleTouched(true);
                      if (titleError && next.trim()) setTitleError(false);
                    }}
                    onBlur={() => {
                      if (titleTouched && !title.trim()) setTitleError(true);
                    }}
                  />
                  {titleError ? (
                    <FieldError id="task-title-error">{t.tasks.titleRequiredError}</FieldError>
                  ) : null}
                </Field>

                <Field data-disabled={saving || undefined}>
                  <FieldLabel htmlFor="task-desc">{t.tasks.descriptionField}</FieldLabel>
                  <Textarea
                    id="task-desc"
                    rows={3}
                    disabled={saving}
                    value={description}
                    onCompositionEnd={onCompositionEnd}
                    onChange={(e) => setDescription(e.target.value)}
                  />
                </Field>

                {editing ? (
                  <Field data-disabled={saving || undefined}>
                    <FieldLabel htmlFor="task-status">{t.tasks.statusField}</FieldLabel>
                    <Select
                      items={statusItems}
                      disabled={saving}
                      value={status}
                      onValueChange={(v) => v && setStatus(v as TaskStatus)}
                    >
                      <SelectTrigger id="task-status" className="w-full">
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectGroup>
                          {statusItems.map((item) => (
                            <SelectItem key={item.value} value={item.value}>
                              {item.label}
                            </SelectItem>
                          ))}
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                  </Field>
                ) : null}

                <Field data-disabled={saving || undefined}>
                  <FieldTitle id="task-priority-label">{t.tasks.priorityField}</FieldTitle>
                  <ToggleGroup
                    size="sm"
                    variant="outline"
                    spacing={1}
                    disabled={saving}
                    className="flex-wrap"
                    aria-labelledby="task-priority-label"
                    value={[priority]}
                    onValueChange={(vals) => {
                      const next = vals[0] as TaskPriority | undefined;
                      if (next) setPriority(next);
                    }}
                  >
                    {(["low", "medium", "high", "urgent"] as const).map((p) => (
                      <ToggleGroupItem key={p} value={p}>
                        {t.tasks.priorities[p]}
                      </ToggleGroupItem>
                    ))}
                  </ToggleGroup>
                </Field>

                {editing ? (
                  <Field data-disabled={saving || undefined}>
                    <div className="flex items-center justify-between gap-2">
                      <FieldTitle id="task-progress-label">{t.tasks.progressField}</FieldTitle>
                      <Badge variant="secondary" className="tabular-nums">
                        {formatPercent(progressPct / 100, locale)}
                      </Badge>
                    </div>
                    <Slider
                      aria-labelledby="task-progress-label"
                      disabled={saving}
                      min={0}
                      max={100}
                      step={5}
                      value={progressPct}
                      onValueChange={(val) =>
                        setProgressPct(Array.isArray(val) ? (val[0] ?? 0) : val)
                      }
                    />
                  </Field>
                ) : null}

                <Field data-disabled={saving || undefined}>
                  <FieldLabel htmlFor="task-due-at">{t.tasks.dueDateField}</FieldLabel>
                  <DateTimePicker
                    id="task-due-at"
                    value={dueAtInput}
                    onValueChange={setDueAtInput}
                    disabled={saving}
                  />
                </Field>

                <Field data-disabled={saving || undefined}>
                  <FieldTitle id="task-visibility-label">{t.tasks.visibilityField}</FieldTitle>
                  <ToggleGroup
                    size="sm"
                    variant="outline"
                    spacing={1}
                    disabled={saving}
                    className="flex-wrap"
                    aria-labelledby="task-visibility-label"
                    value={[visibility]}
                    onValueChange={(vals) => {
                      const next = vals[0] as "private" | "shared" | undefined;
                      if (next) setVisibility(next);
                    }}
                  >
                    <ToggleGroupItem value="private">
                      <LockIcon data-icon="inline-start" aria-hidden="true" />
                      <span>{t.tasks.visibilityLabels.private}</span>
                    </ToggleGroupItem>
                    <ToggleGroupItem value="shared">
                      <EyeIcon data-icon="inline-start" aria-hidden="true" />
                      <span>{t.tasks.visibilityLabels.shared}</span>
                    </ToggleGroupItem>
                  </ToggleGroup>
                </Field>

                {editing ? (
                  <Field data-disabled={saving || undefined}>
                    <FieldLabel htmlFor="task-note">{t.tasks.updateNoteField}</FieldLabel>
                    <Input
                      id="task-note"
                      disabled={saving}
                      value={note}
                      onCompositionEnd={onCompositionEnd}
                      onKeyDown={blockImeEnter}
                      onChange={(e) => setNote(e.target.value)}
                    />
                  </Field>
                ) : null}
              </FieldGroup>

              {editing && (editing.zalo_reminder_id || editing.source_thread_id || editing.due_at > 0) ? (
                <Item variant="muted" size="xs">
                  {editing.zalo_reminder_id ? (
                    <ItemMedia variant="icon" className="text-muted-foreground">
                      <BellRingIcon aria-hidden="true" />
                    </ItemMedia>
                  ) : null}
                  <ItemContent>
                    <ItemTitle>
                      {editing.zalo_reminder_id
                        ? t.tasks.linkedReminderBadge
                        : t.tasks.dueDateField}
                    </ItemTitle>
                    {editing.zalo_reminder_id ? (
                      <ItemDescription>{t.tasks.syncReminderHint}</ItemDescription>
                    ) : null}
                    {editing.due_at > 0 ? (
                      <time
                        dateTime={toIsoDateTime(editing.due_at)}
                        className="text-xs text-muted-foreground tabular-nums"
                      >
                        {formatDateTime(editing.due_at, locale)}
                      </time>
                    ) : null}
                  </ItemContent>
                  {editing.source_thread_id ? (
                    <ItemActions>
                      <Button
                        type="button"
                        variant="outline"
                        size="xs"
                        disabled={saving}
                        onClick={() => {
                          setDialogOpen(false);
                          openInboxThread(editing.account_id, editing.source_thread_id);
                        }}
                      >
                        <MessageSquareIcon data-icon="inline-start" aria-hidden="true" />
                        <span>{t.tasks.openThreadAction}</span>
                      </Button>
                    </ItemActions>
                  ) : null}
                </Item>
              ) : null}

              {editing?.updates && editing.updates.length > 0 ? (
                <>
                  <Separator />
                  <div className="flex flex-col gap-2">
                    <h3 className="text-xs font-medium text-foreground">
                      {t.tasks.historyHeading}
                    </h3>
                    <ItemGroup className="gap-1.5">
                      {editing.updates.map((upd) => {
                        const pctText = formatPercent(upd.progress_pct / 100, locale);
                        const trimmedNote = upd.note.trim();
                        return (
                          <Item key={upd.id} role="listitem" variant="muted" size="xs">
                            <ItemContent>
                              <div className="flex w-full items-center justify-between gap-2">
                                <ItemTitle>{t.tasks.authorRoles[upd.author_role]}</ItemTitle>
                                <time
                                  dateTime={toIsoDateTime(upd.created_at)}
                                  className="shrink-0 text-xs text-muted-foreground tabular-nums"
                                >
                                  {formatDateTime(upd.created_at, locale)}
                                </time>
                              </div>
                              <ItemDescription>
                                {trimmedNote ? `${trimmedNote} (${pctText})` : pctText}
                              </ItemDescription>
                            </ItemContent>
                          </Item>
                        );
                      })}
                    </ItemGroup>
                  </div>
                </>
              ) : null}
            </form>
          </ResponsiveDialogBody>
          <ResponsiveDialogFooter showCloseButton closeLabel={t.common.cancel}>
            {editing ? (
              <Button
                type="button"
                variant="destructive"
                disabled={saving}
                className="sm:me-auto"
                onClick={() => {
                  setDialogOpen(false);
                  setDeleteId(editing.id);
                }}
              >
                {t.common.delete}
              </Button>
            ) : null}
            <Button type="submit" form="task-form" variant="brand" disabled={saving}>
              {saving ? <Spinner data-icon="inline-start" /> : null}
              <span>{t.common.save}</span>
            </Button>
          </ResponsiveDialogFooter>
        </ResponsiveDialogContent>
      </ResponsiveDialog>

      <ConfirmAlertDialog
        open={deleteId !== null}
        onOpenChange={(open) => !open && setDeleteId(null)}
        title={t.common.confirmDeleteTitle}
        description={t.common.confirmDeleteDescription}
        busy={deleting}
        onConfirm={confirmDelete}
      />

      <ConfirmAlertDialog
        open={bulkDeleteOpen}
        onOpenChange={(open) => {
          if (!open && !bulkBusy) {
            setBulkDeleteOpen(false);
          }
        }}
        title={interpolate(t.tasks.bulkDeleteConfirmTitle, {
          count: formatNumber(selectedCount, locale),
        })}
        description={t.tasks.bulkDeleteConfirmDescription}
        confirmLabel={t.tasks.bulkDeleteAction}
        busy={bulkBusy}
        onConfirm={handleConfirmBulkDelete}
      />
    </div>
  );
}
