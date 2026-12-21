import * as React from "react";
import {
  TriangleAlertIcon,
  CircleCheckIcon,
  EyeIcon,
  ListTodoIcon,
  LockIcon,
  MoreHorizontalIcon,
  PencilIcon,
  PlusIcon,
  RefreshCwIcon,
  SearchIcon,
  TrashIcon,
  XIcon,
} from "lucide-react";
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
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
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
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupInput,
} from "@/components/ui/input-group";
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
import { useWorkspace } from "@/lib/workspace-context";

const BOARD_STATUSES: TaskStatus[] = ["new", "in_progress", "waiting", "done", "overdue"];

export default function TasksView() {
  const { accounts, activeAccountId, subscribeEvents } = useWorkspace();
  const { locale, t } = useI18n();
  const { onCompositionEnd, isImeComposing } = useImeEnterGuard();
  const blockImeEnter = (e: React.KeyboardEvent<HTMLInputElement>) => {
    if (e.key === "Enter" && isImeComposing(e)) {
      e.preventDefault();
    }
  };

  const [tasks, setTasks] = React.useState<TaskDTO[]>([]);
  const [query, setQuery] = React.useState("");
  const [priorityFilter, setPriorityFilter] = React.useState<TaskPriority | null>(null);
  const [loading, setLoading] = React.useState(true);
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
    setLoading(true);
    setLoadError(null);
    try {
      const list = await api.tasks.list(activeAccountId);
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
      if (event.type === "task.upserted") {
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

  const filteredTasks = React.useMemo(() => {
    const q = query.trim().toLowerCase();
    return tasks.filter((item) => {
      if (priorityFilter && item.priority !== priorityFilter) return false;
      if (!q) return true;
      return (
        item.title.toLowerCase().includes(q) ||
        item.description.toLowerCase().includes(q) ||
        item.account_label.toLowerCase().includes(q)
      );
    });
  }, [tasks, query, priorityFilter]);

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
      } else {
        if (!accountId) return;
        await api.tasks.create({
          account_id: accountId,
          title: title.trim(),
          description: description.trim(),
          priority,
          visibility,
        });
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
        <Alert variant="destructive">
          <TriangleAlertIcon aria-hidden="true" />
          <AlertTitle>{t.common.loadFailedTitle}</AlertTitle>
          <AlertDescription className="flex flex-wrap items-center justify-between gap-2">
            <span>{loadError}</span>
            <Button type="button" variant="outline" size="xs" onClick={() => void loadTasks()}>
              <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
              <span>{t.common.retryAction}</span>
            </Button>
          </AlertDescription>
        </Alert>
      ) : null}

      <Tabs defaultValue="board">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <TabsList>
            <TabsTrigger value="board">{t.tasks.boardView}</TabsTrigger>
            <TabsTrigger value="table">{t.tasks.tableView}</TabsTrigger>
          </TabsList>

          {tasks.length > 0 ? (
            <div className="flex flex-wrap items-center gap-2">
              <search className="w-full sm:w-64">
                <InputGroup>
                  <InputGroupAddon align="inline-start">
                    <SearchIcon aria-hidden="true" />
                  </InputGroupAddon>
                  <InputGroupInput
                    type="search"
                    aria-label={t.tasks.searchPlaceholder}
                    placeholder={t.tasks.searchPlaceholder}
                    value={query}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={blockImeEnter}
                    onChange={(e) => setQuery(e.target.value)}
                  />
                  {query ? (
                    <InputGroupAddon align="inline-end">
                      <InputGroupButton
                        size="icon-xs"
                        aria-label={t.common.clear}
                        onClick={() => setQuery("")}
                      >
                        <XIcon aria-hidden="true" />
                      </InputGroupButton>
                    </InputGroupAddon>
                  ) : null}
                </InputGroup>
              </search>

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
                  <Button type="button" onClick={openCreate}>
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
                          <p className="rounded-2xl border border-dashed border-border/80 px-3 py-6 text-center text-xs text-muted-foreground">
                            {t.tasks.emptyColumn}
                          </p>
                        ) : (
                          colTasks.map((task) => (
                            <Card key={task.id} size="sm">
                              <CardHeader>
                                <div className="flex flex-wrap items-center gap-1.5">
                                  <Badge variant="outline">{task.account_label}</Badge>
                                  <Badge
                                    variant={
                                      task.priority === "urgent" ? "destructive" : "secondary"
                                    }
                                  >
                                    {t.tasks.priorities[task.priority]}
                                  </Badge>
                                </div>
                                <CardTitle className="text-sm leading-snug">
                                  <button
                                    type="button"
                                    onClick={() => openEdit(task)}
                                    className="cursor-pointer rounded-md text-start font-medium underline-offset-4 hover:underline focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
                                  >
                                    {task.title}
                                  </button>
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
                          <button
                            type="button"
                            onClick={() => openEdit(task)}
                            className="cursor-pointer rounded-md text-start font-medium underline-offset-4 hover:underline focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
                          >
                            {task.title}
                          </button>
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
                          <Badge variant={task.priority === "urgent" ? "destructive" : "outline"}>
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
          <ResponsiveDialogFooter showCloseButton closeLabel={t.common.close}>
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
