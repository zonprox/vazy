import * as React from "react";
import {
  BellRingIcon,
  CircleCheckIcon,
  EyeIcon,
  ListTodoIcon,
  LockIcon,
  MessageSquareIcon,
  MoreHorizontalIcon,
  PencilIcon,
  PlusIcon,
  SearchIcon,
  TrashIcon,
} from "lucide-react";
import { ContactName } from "@/components/contact-name";
import { LoadErrorAlert } from "@/components/load-error-alert";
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
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardAction, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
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
  ItemContent,
  ItemDescription,
  ItemGroup,
  ItemTitle,
} from "@/components/ui/item";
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
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import { interpolate, useI18n } from "@/i18n/context";
import { formatDateTime } from "@/i18n/formatters";
import { api, type TaskDTO, type TaskPriority, type TaskStatus } from "@/lib/api";
import { getCached, setCached } from "@/lib/swr-cache";
import { useWorkspace } from "@/lib/workspace-context";

const BOARD_STATUSES: TaskStatus[] = ["new", "in_progress", "waiting", "done", "overdue"];

function priorityBadgeVariant(priority: TaskPriority): "destructive" | "secondary" | "outline" {
  if (priority === "urgent") return "destructive";
  if (priority === "high") return "secondary";
  return "outline";
}

export default function TasksView() {
  const { accounts, activeAccountId, openInboxThread, subscribeEvents } = useWorkspace();
  const { locale, t } = useI18n();
  const { onCompositionEnd, isImeComposing } = useImeEnterGuard();
  const titleInputRef = React.useRef<HTMLInputElement | null>(null);
  const blockImeEnter = (e: React.KeyboardEvent<HTMLInputElement>) => {
    if (e.key === "Enter" && isImeComposing(e)) {
      e.preventDefault();
    }
  };

  const tasksCacheKey = `tasks:${activeAccountId ?? "all"}`;
  const [tasks, setTasks] = React.useState<TaskDTO[]>(
    () => getCached<TaskDTO[]>(tasksCacheKey)?.data ?? [],
  );
  const [query, setQuery] = React.useState("");
  const [priorityFilter, setPriorityFilter] = React.useState<TaskPriority | null>(null);
  const [loading, setLoading] = React.useState(() => getCached<TaskDTO[]>(tasksCacheKey) === null);
  const [loadError, setLoadError] = React.useState<string | null>(null);
  const [dialogOpen, setDialogOpen] = React.useState(false);
  const [editing, setEditing] = React.useState<TaskDTO | null>(null);
  const [deleteId, setDeleteId] = React.useState<string | null>(null);
  const [saving, setSaving] = React.useState(false);
  const [titleError, setTitleError] = React.useState<string | null>(null);

  // Form fields
  const [accountId, setAccountId] = React.useState("");
  const [title, setTitle] = React.useState("");
  const [description, setDescription] = React.useState("");
  const [status, setStatus] = React.useState<TaskStatus>("new");
  const [priority, setPriority] = React.useState<TaskPriority>("medium");
  const [progressPct, setProgressPct] = React.useState(0);
  const [visibility, setVisibility] = React.useState<"private" | "shared">("private");
  const [note, setNote] = React.useState("");

  const loadTasks = React.useCallback(async () => {
    const key = `tasks:${activeAccountId ?? "all"}`;
    const cached = getCached<TaskDTO[]>(key);
    if (cached) {
      setTasks(cached.data);
      setLoading(false);
    } else {
      setLoading(true);
    }
    setLoadError(null);
    try {
      const list = await api.tasks.list(activeAccountId);
      setCached(key, list, 30_000);
      setTasks(list);
    } catch (err) {
      setLoadError(err instanceof Error ? err.message : t.common.errorGeneric);
    } finally {
      setLoading(false);
    }
  }, [activeAccountId, t.common.errorGeneric]);

  React.useEffect(() => {
    void loadTasks();
  }, [loadTasks]);

  React.useEffect(() => {
    return subscribeEvents((event) => {
      if (event.type === "task.upserted" || event.type === "zalo.board_updated") {
        void loadTasks();
      }
    });
  }, [subscribeEvents, loadTasks]);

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
    const q = deferredQuery.trim().toLowerCase();
    return tasks.filter((item) => {
      if (priorityFilter && item.priority !== priorityFilter) return false;
      if (!q) return true;
      return (
        item.title.toLowerCase().includes(q) ||
        item.description.toLowerCase().includes(q) ||
        item.account_label.toLowerCase().includes(q) ||
        (item.source_thread_name ?? "").toLowerCase().includes(q) ||
        (item.source_thread_alias ?? "").toLowerCase().includes(q) ||
        (item.source_thread_original_name ?? "").toLowerCase().includes(q)
      );
    });
  }, [tasks, deferredQuery, priorityFilter]);

  const openCreate = () => {
    setEditing(null);
    setAccountId(activeAccountId ?? accounts[0]?.id ?? "");
    setTitle("");
    setDescription("");
    setStatus("new");
    setPriority("medium");
    setProgressPct(0);
    setVisibility("private");
    setNote("");
    setTitleError(null);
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
    setNote("");
    setTitleError(null);
    setDialogOpen(true);
  };

  const handleSave = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (!title.trim()) {
      setTitleError(t.tasks.titleRequiredError);
      titleInputRef.current?.focus();
      return;
    }
    setTitleError(null);
    setSaving(true);
    try {
      if (editing) {
        await api.tasks.update(editing.id, {
          title: title.trim(),
          description: description.trim(),
          status,
          priority,
          progress_pct: progressPct,
          visibility,
          ...(note.trim() ? { note: note.trim() } : {}),
        });
        toast.add({ title: t.tasks.savedToast, type: "success" });
      } else {
        if (!accountId) return;
        await api.tasks.create({
          account_id: accountId,
          title: title.trim(),
          description: description.trim(),
          priority,
          visibility,
        });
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

  const handleMarkDone = async (task: TaskDTO) => {
    try {
      await api.tasks.update(task.id, {
        title: task.title,
        description: task.description,
        status: "done",
        priority: task.priority,
        progress_pct: 100,
        visibility: task.visibility,
      });
      toast.add({ title: t.tasks.markedDoneToast, type: "success" });
      await loadTasks();
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    }
  };

  const confirmDelete = async () => {
    if (!deleteId) return;
    try {
      await api.tasks.remove(deleteId);
      setTasks((prev) => prev.filter((item) => item.id !== deleteId));
      toast.add({ title: t.tasks.deletedToast, type: "success" });
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setDeleteId(null);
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

  const hasActiveFilters = query.trim().length > 0 || priorityFilter !== null;

  return (
    <div className="flex flex-col gap-6">
      <PageHeader
        eyebrow={t.tasks.eyebrow}
        title={t.tasks.title}
        subtitle={t.tasks.subtitle}
        actions={
          <>
            {tasks.length > 0 ? (
              <div className="hidden items-center gap-1.5 sm:flex">
                <Badge variant="secondary" className="tabular-nums">
                  {interpolate(t.tasks.summaryActive, { count: summary.active })}
                </Badge>
                {summary.overdue > 0 ? (
                  <Badge variant="destructive" className="tabular-nums">
                    {interpolate(t.tasks.summaryOverdue, { count: summary.overdue })}
                  </Badge>
                ) : null}
                <Badge variant="outline" className="tabular-nums">
                  {interpolate(t.tasks.summaryDone, { count: summary.done })}
                </Badge>
              </div>
            ) : null}
            <Button
              type="button"
              variant="brand"
              disabled={accounts.length === 0}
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

      <Tabs defaultValue="board">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <TabsList>
            <TabsTrigger value="board">{t.tasks.boardView}</TabsTrigger>
            <TabsTrigger value="table">{t.tasks.tableView}</TabsTrigger>
          </TabsList>

          {tasks.length > 0 ? (
            <div className="flex flex-wrap items-center gap-2">
              <SearchInput
                value={query}
                onValueChange={setQuery}
                placeholder={t.tasks.searchPlaceholder}
                className="w-full sm:w-64"
              />

              <Select
                items={priorityFilterItems}
                value={priorityFilter}
                onValueChange={(val) => setPriorityFilter((val ?? null) as TaskPriority | null)}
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
          ) : null}
        </div>

        {loading && tasks.length === 0 ? (
          <div
            role="status"
            aria-label={t.common.loading}
            className="grid gap-4 pt-4 md:grid-cols-2 xl:grid-cols-4"
          >
            {[0, 1, 2, 3].map((idx) => (
              <Card key={idx} size="sm" variant="surface">
                <CardHeader>
                  <Skeleton className="h-4 w-24" />
                </CardHeader>
                <CardContent className="flex flex-col gap-2.5">
                  <Skeleton className="h-24 w-full rounded-3xl" />
                  <Skeleton className="h-24 w-full rounded-3xl" />
                </CardContent>
              </Card>
            ))}
          </div>
        ) : tasks.length === 0 && !loadError ? (
          <div className="pt-4">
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
          </div>
        ) : filteredTasks.length === 0 && hasActiveFilters ? (
          <div className="pt-4">
            <Empty>
              <EmptyHeader>
                <EmptyMedia variant="icon">
                  <SearchIcon aria-hidden="true" />
                </EmptyMedia>
                <EmptyTitle>{t.tasks.noTasksTitle}</EmptyTitle>
                <EmptyDescription>{t.tasks.noTasksDescription}</EmptyDescription>
              </EmptyHeader>
              <EmptyContent>
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  onClick={() => {
                    setQuery("");
                    setPriorityFilter(null);
                  }}
                >
                  {t.common.clearFilters}
                </Button>
              </EmptyContent>
            </Empty>
          </div>
        ) : (
          <>
            <TabsContent value="board" className="pt-4">
              <div className="grid grid-flow-col auto-cols-[minmax(16.5rem,1fr)] gap-4 overflow-x-auto overscroll-x-contain pb-2">
                {BOARD_STATUSES.map((colStatus) => {
                  const colTasks = filteredTasks.filter((item) => item.status === colStatus);
                  return (
                    <Card key={colStatus} variant="surface" size="sm" className="min-w-0">
                      <CardHeader>
                        <CardTitle render={<h2 />} className="text-sm">
                          {t.tasks.statuses[colStatus]}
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
                            {colTasks.length}
                          </Badge>
                        </CardAction>
                      </CardHeader>
                      <CardContent className="flex flex-1 flex-col gap-2.5">
                        {colTasks.length === 0 ? (
                          <Empty className="border border-border/75 p-6">
                            <EmptyHeader>
                              <EmptyDescription className="text-xs">
                                {t.tasks.emptyColumn}
                              </EmptyDescription>
                            </EmptyHeader>
                          </Empty>
                        ) : (
                          colTasks.map((task) => (
                            <Card key={task.id} size="sm">
                              <CardHeader>
                                <div className="flex flex-wrap items-center gap-1.5">
                                  <Badge variant="outline">{task.account_label}</Badge>
                                  <Badge variant={priorityBadgeVariant(task.priority)}>
                                    {t.tasks.priorities[task.priority]}
                                  </Badge>
                                  {task.source_thread_id && (task.source_thread_name || task.source_thread_alias) ? (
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
                                <CardTitle className="text-sm leading-snug">
                                  <Button
                                    type="button"
                                    variant="link"
                                    size="xs"
                                    onClick={() => openEdit(task)}
                                    className="h-auto p-0 text-start text-sm font-medium whitespace-normal text-foreground"
                                  >
                                    {task.title}
                                  </Button>
                                </CardTitle>
                              </CardHeader>
                              <CardContent className="flex flex-col gap-2.5">
                                <Progress
                                  value={task.progress_pct}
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
                                  <span className="tabular-nums">{task.progress_pct}%</span>
                                </div>
                                {task.due_at > 0 ? (
                                  <time className="text-xs text-muted-foreground tabular-nums">
                                    {formatDateTime(task.due_at, locale)}
                                  </time>
                                ) : null}
                              </CardContent>
                            </Card>
                          ))
                        )}
                      </CardContent>
                    </Card>
                  );
                })}
              </div>
            </TabsContent>

            <TabsContent value="table" className="pt-4">
              <Card className="overflow-hidden py-0">
                <Table className="density-compact">
                  <TableHeader>
                    <TableRow>
                      <TableHead>{t.tasks.titleField}</TableHead>
                      <TableHead>{t.tasks.accountField}</TableHead>
                      <TableHead>{t.tasks.statusField}</TableHead>
                      <TableHead>{t.tasks.priorityField}</TableHead>
                      <TableHead>{t.tasks.progressField}</TableHead>
                      <TableHead>{t.tasks.visibilityField}</TableHead>
                      <TableHead className="text-end">{t.common.actions}</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {filteredTasks.map((task) => (
                      <TableRow key={task.id}>
                        <TableCell>
                          <div className="flex flex-wrap items-center gap-2">
                            <Button
                              type="button"
                              variant="link"
                              size="xs"
                              onClick={() => openEdit(task)}
                              className="h-auto p-0 text-start text-sm font-medium text-foreground"
                            >
                              {task.title}
                            </Button>
                            {task.source_thread_id && (task.source_thread_name || task.source_thread_alias) ? (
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
                          <Badge variant="outline">{task.account_label}</Badge>
                        </TableCell>
                        <TableCell>
                          <Badge variant={task.status === "overdue" ? "destructive" : "secondary"}>
                            {t.tasks.statuses[task.status]}
                          </Badge>
                        </TableCell>
                        <TableCell>
                          <Badge variant={priorityBadgeVariant(task.priority)}>
                            {t.tasks.priorities[task.priority]}
                          </Badge>
                        </TableCell>
                        <TableCell>
                          <div className="flex min-w-28 items-center gap-2">
                            <Progress
                              value={task.progress_pct}
                              aria-label={t.tasks.progressField}
                              className="flex-1"
                            />
                            <span className="text-xs text-muted-foreground tabular-nums">
                              {task.progress_pct}%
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
                          <DropdownMenu>
                            <DropdownMenuTrigger
                              render={
                                <Button
                                  type="button"
                                  variant="ghost"
                                  size="icon-sm"
                                  aria-label={t.common.actions}
                                />
                              }
                            >
                              <MoreHorizontalIcon aria-hidden="true" />
                            </DropdownMenuTrigger>
                            <DropdownMenuContent align="end">
                              <DropdownMenuGroup>
                                <DropdownMenuItem onClick={() => openEdit(task)}>
                                  <PencilIcon aria-hidden="true" />
                                  <span>{t.tasks.editTaskAction}</span>
                                </DropdownMenuItem>
                                {task.source_thread_id ? (
                                  <DropdownMenuItem
                                    onClick={() =>
                                      openInboxThread(task.account_id, task.source_thread_id)
                                    }
                                  >
                                    <MessageSquareIcon aria-hidden="true" />
                                    <span>{t.tasks.openThreadAction}</span>
                                  </DropdownMenuItem>
                                ) : null}
                                {task.status !== "done" ? (
                                  <DropdownMenuItem onClick={() => void handleMarkDone(task)}>
                                    <CircleCheckIcon aria-hidden="true" />
                                    <span>{t.tasks.markDoneAction}</span>
                                  </DropdownMenuItem>
                                ) : null}
                              </DropdownMenuGroup>
                              <DropdownMenuSeparator />
                              <DropdownMenuGroup>
                                <DropdownMenuItem
                                  variant="destructive"
                                  onClick={() => setDeleteId(task.id)}
                                >
                                  <TrashIcon aria-hidden="true" />
                                  <span>{t.common.delete}</span>
                                </DropdownMenuItem>
                              </DropdownMenuGroup>
                            </DropdownMenuContent>
                          </DropdownMenu>
                        </TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              </Card>
            </TabsContent>
          </>
        )}
      </Tabs>

      <ResponsiveDialog open={dialogOpen} onOpenChange={setDialogOpen}>
        <ResponsiveDialogContent closeLabel={t.common.close} className="sm:max-w-lg">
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
                  <Field>
                    <FieldLabel htmlFor="task-account">{t.tasks.accountField}</FieldLabel>
                    <Select
                      items={accountItems}
                      value={accountId}
                      onValueChange={(v) => v && setAccountId(v)}
                    >
                      <SelectTrigger id="task-account" className="w-full">
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectGroup>
                          {accountItems.map((item) => (
                            <SelectItem key={item.value} value={item.value}>
                              {item.label}
                            </SelectItem>
                          ))}
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                  </Field>
                ) : null}

                <Field data-invalid={titleError ? true : undefined}>
                  <FieldLabel htmlFor="task-title">{t.tasks.titleField}</FieldLabel>
                  <Input
                    ref={titleInputRef}
                    id="task-title"
                    required
                    value={title}
                    aria-invalid={Boolean(titleError)}
                    aria-describedby={titleError ? "task-title-error" : undefined}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={blockImeEnter}
                    onChange={(e) => {
                      setTitle(e.target.value);
                      if (titleError && e.target.value.trim()) setTitleError(null);
                    }}
                    onBlur={() => {
                      if (!title.trim()) setTitleError(t.tasks.titleRequiredError);
                    }}
                  />
                  {titleError ? <FieldError id="task-title-error">{titleError}</FieldError> : null}
                </Field>

                <Field>
                  <FieldLabel htmlFor="task-desc">{t.tasks.descriptionField}</FieldLabel>
                  <Textarea
                    id="task-desc"
                    rows={3}
                    value={description}
                    onCompositionEnd={onCompositionEnd}
                    onChange={(e) => setDescription(e.target.value)}
                  />
                </Field>

                {editing ? (
                  <Field>
                    <FieldLabel htmlFor="task-status">{t.tasks.statusField}</FieldLabel>
                    <Select
                      items={statusItems}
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

                <Field>
                  <FieldTitle id="task-priority-label">{t.tasks.priorityField}</FieldTitle>
                  <ToggleGroup
                    size="sm"
                    variant="outline"
                    spacing={0}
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
                  <Field>
                    <div className="flex items-center justify-between gap-2">
                      <FieldTitle id="task-progress-label">{t.tasks.progressField}</FieldTitle>
                      <Badge variant="secondary" className="tabular-nums">
                        {progressPct}%
                      </Badge>
                    </div>
                    <Slider
                      aria-labelledby="task-progress-label"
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

                <Field>
                  <FieldTitle id="task-visibility-label">{t.tasks.visibilityField}</FieldTitle>
                  <ToggleGroup
                    size="sm"
                    variant="outline"
                    spacing={0}
                    aria-labelledby="task-visibility-label"
                    value={[visibility]}
                    onValueChange={(vals) => {
                      const next = vals[0] as "private" | "shared" | undefined;
                      if (next) setVisibility(next);
                    }}
                  >
                    <ToggleGroupItem value="private">
                      <LockIcon aria-hidden="true" />
                      <span>{t.tasks.visibilityLabels.private}</span>
                    </ToggleGroupItem>
                    <ToggleGroupItem value="shared">
                      <EyeIcon aria-hidden="true" />
                      <span>{t.tasks.visibilityLabels.shared}</span>
                    </ToggleGroupItem>
                  </ToggleGroup>
                </Field>

                {editing ? (
                  <Field>
                    <FieldLabel htmlFor="task-note">{t.tasks.updateNoteField}</FieldLabel>
                    <Input
                      id="task-note"
                      value={note}
                      onCompositionEnd={onCompositionEnd}
                      onKeyDown={blockImeEnter}
                      onChange={(e) => setNote(e.target.value)}
                    />
                  </Field>
                ) : null}
              </FieldGroup>

              {editing?.zalo_reminder_id || editing?.source_thread_id || (editing?.due_at ?? 0) > 0 ? (
                <Item variant="muted" size="xs">
                  <ItemContent>
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <ItemTitle className="flex items-center gap-1.5 text-xs">
                        {editing?.zalo_reminder_id ? (
                          <>
                            <BellRingIcon aria-hidden="true" />
                            <span>{t.tasks.linkedReminderBadge}</span>
                          </>
                        ) : (
                          <span>{t.tasks.dueDateField}</span>
                        )}
                      </ItemTitle>
                      {editing?.source_thread_id ? (
                        <Button
                          type="button"
                          variant="outline"
                          size="xs"
                          onClick={() => {
                            setDialogOpen(false);
                            openInboxThread(editing.account_id, editing.source_thread_id);
                          }}
                        >
                          <MessageSquareIcon data-icon="inline-start" aria-hidden="true" />
                          <span>{t.tasks.openThreadAction}</span>
                        </Button>
                      ) : null}
                    </div>
                    {editing?.zalo_reminder_id ? (
                      <ItemDescription className="text-xs">
                        {t.tasks.syncReminderHint}
                      </ItemDescription>
                    ) : null}
                    {(editing?.due_at ?? 0) > 0 ? (
                      <time className="text-xs text-muted-foreground tabular-nums">
                        {formatDateTime(editing!.due_at, locale)}
                      </time>
                    ) : null}
                  </ItemContent>
                </Item>
              ) : null}

              {editing?.updates && editing.updates.length > 0 ? (
                <>
                  <Separator />
                  <div className="flex flex-col gap-2">
                    <p className="text-xs font-medium text-foreground">{t.tasks.historyHeading}</p>
                    <ItemGroup className="gap-1.5">
                      {editing.updates.map((upd) => (
                        <Item key={upd.id} role="listitem" variant="muted" size="xs">
                          <ItemContent>
                            <div className="flex w-full items-center justify-between gap-2">
                              <ItemTitle className="text-xs">
                                {t.tasks.authorRoles[upd.author_role]}
                              </ItemTitle>
                              <time className="shrink-0 text-xs text-muted-foreground tabular-nums">
                                {formatDateTime(upd.created_at, locale)}
                              </time>
                            </div>
                            <ItemDescription className="text-xs">
                              {upd.note} ({upd.progress_pct}%)
                            </ItemDescription>
                          </ItemContent>
                        </Item>
                      ))}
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

      <AlertDialog open={deleteId !== null} onOpenChange={(open) => !open && setDeleteId(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t.common.confirmDeleteTitle}</AlertDialogTitle>
            <AlertDialogDescription>{t.common.confirmDeleteDescription}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t.common.cancel}</AlertDialogCancel>
            <AlertDialogAction variant="destructive" onClick={() => void confirmDelete()}>
              {t.common.delete}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}
