import * as React from "react";
import {
  TriangleAlertIcon,
  RefreshCwIcon,
  SearchIcon,
  ShieldCheckIcon,
  SlidersHorizontalIcon,
  UserCheckIcon,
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
import { Avatar, AvatarFallback, AvatarImage } from "@/components/ui/avatar";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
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
  FieldContent,
  FieldDescription,
  FieldGroup,
  FieldLabel,
  FieldLegend,
  FieldSet,
  FieldTitle,
} from "@/components/ui/field";
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupInput,
} from "@/components/ui/input-group";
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
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import { interpolate, useI18n } from "@/i18n/context";
import { formatPercent } from "@/i18n/formatters";
import { api, type ScopeDTO, type ThreadMode } from "@/lib/api";
import { useWorkspace } from "@/lib/workspace-context";

type ScopeFilter = "all" | "checked" | "user" | "group";

export default function ScopesView() {
  const { accounts, activeAccountId, subscribeEvents } = useWorkspace();
  const { locale, t } = useI18n();
  const { onCompositionEnd, isImeComposing } = useImeEnterGuard();
  const blockImeEnter = (e: React.KeyboardEvent<HTMLInputElement>) => {
    if (e.key === "Enter" && isImeComposing(e)) {
      e.preventDefault();
    }
  };

  const [scopes, setScopes] = React.useState<ScopeDTO[]>([]);
  const [loading, setLoading] = React.useState(true);
  const [syncing, setSyncing] = React.useState(false);
  const [loadError, setLoadError] = React.useState<string | null>(null);
  const [query, setQuery] = React.useState("");
  const [filter, setFilter] = React.useState<ScopeFilter>("all");
  const [editing, setEditing] = React.useState<ScopeDTO | null>(null);
  const [saving, setSaving] = React.useState(false);
  const lastActiveModeRef = React.useRef<Map<string, Exclude<ThreadMode, "ignore">>>(new Map());

  const openEditPersona = (scope: ScopeDTO) => {
    setEditing({ ...scope });
  };

  const loadScopes = React.useCallback(async () => {
    setLoading(true);
    setLoadError(null);
    try {
      const list = await api.scopes.list(activeAccountId);
      setScopes(list);
    } catch (err) {
      setLoadError(err instanceof Error ? err.message : t.common.errorGeneric);
    } finally {
      setLoading(false);
    }
  }, [activeAccountId, t.common.errorGeneric]);

  React.useEffect(() => {
    void loadScopes();
  }, [loadScopes]);

  React.useEffect(() => {
    return subscribeEvents((event) => {
      if (event.type === "zalo.scopes_updated") {
        void loadScopes();
      }
    });
  }, [subscribeEvents, loadScopes]);

  const connectedTargetAccounts = React.useMemo(
    () =>
      accounts.filter(
        (a) =>
          a.status === "connected" && (activeAccountId === null || a.id === activeAccountId),
      ),
    [accounts, activeAccountId],
  );

  const handleSyncThreads = async () => {
    if (connectedTargetAccounts.length === 0 || syncing) return;
    setSyncing(true);
    let totalSynced = 0;
    try {
      for (const acc of connectedTargetAccounts) {
        const res = await api.accounts.sync(acc.id);
        totalSynced += res?.threads_synced ?? 0;
      }
      toast.add({
        title: interpolate(t.scopes.syncedToast, { count: totalSynced }),
        type: "success",
      });
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      if (totalSynced > 0) {
        await loadScopes();
      }
      setSyncing(false);
    }
  };

  const accountMap = React.useMemo(
    () => new Map(accounts.map((a) => [a.id, a.label])),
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

  const filtered = React.useMemo(() => {
    const q = query.trim().toLowerCase();
    return scopes.filter((s) => {
      if (filter === "checked" && s.mode === "ignore") return false;
      if (filter === "user" && s.thread_type !== "user") return false;
      if (filter === "group" && s.thread_type !== "group") return false;
      if (!q) return true;
      return (
        s.display_name.toLowerCase().includes(q) ||
        s.thread_id.toLowerCase().includes(q) ||
        (accountMap.get(s.account_id) ?? "").toLowerCase().includes(q)
      );
    });
  }, [scopes, query, filter, accountMap]);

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
      await api.scopes.update(scope.account_id, scope.thread_id, {
        ...scope,
        mode: nextMode,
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

  const handleSavePersona = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (!editing) return;
    const clampedConf = Math.min(1, Math.max(0.5, Number(editing.confidence_threshold.toFixed(2))));
    const payload: ScopeDTO = { ...editing, confidence_threshold: clampedConf };
    setSaving(true);
    try {
      await api.scopes.update(payload.account_id, payload.thread_id, payload);
      setScopes((prev) =>
        prev.map((item) =>
          item.account_id === payload.account_id && item.thread_id === payload.thread_id
            ? payload
            : item,
        ),
      );
      setEditing(null);
      toast.add({ title: t.common.save, type: "success" });
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setSaving(false);
    }
  };

  const roleItems = React.useMemo(
    () =>
      (["boss", "client", "colleague", "vendor", "partner", "personal", "contact"] as const).map(
        (key) => ({ value: key, label: t.scopes.roles[key] }),
      ),
    [t],
  );

  const pronounItems = React.useMemo(
    () =>
      (["anh_em", "chi_em", "em_anh", "minh_ban", "neutral"] as const).map((key) => ({
        value: key,
        label: t.scopes.pronouns[key],
      })),
    [t],
  );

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
              <span>{t.scopes.syncThreadsAction}</span>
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

          <search className="w-full sm:w-72">
            <InputGroup>
              <InputGroupAddon align="inline-start">
                <SearchIcon aria-hidden="true" />
              </InputGroupAddon>
              <InputGroupInput
                type="search"
                aria-label={t.scopes.searchPlaceholder}
                placeholder={t.scopes.searchPlaceholder}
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
        </div>
      ) : null}

      {loadError ? (
        <Alert variant="destructive">
          <TriangleAlertIcon aria-hidden="true" />
          <AlertTitle>{t.common.loadFailedTitle}</AlertTitle>
          <AlertDescription className="flex flex-wrap items-center justify-between gap-2">
            <span>{loadError}</span>
            <Button type="button" variant="outline" size="xs" onClick={() => void loadScopes()}>
              <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
              <span>{t.common.retryAction}</span>
            </Button>
          </AlertDescription>
        </Alert>
      ) : null}

      {loading && scopes.length === 0 ? (
        <Card role="status" aria-label={t.common.loading}>
          <CardContent className="flex flex-col gap-3">
            {[0, 1, 2, 3].map((idx) => (
              <Skeleton key={idx} className="h-11 w-full rounded-xl" />
            ))}
          </CardContent>
        </Card>
      ) : filtered.length === 0 && !loadError ? (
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
                <span>{t.scopes.syncThreadsAction}</span>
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
        <Card className="overflow-hidden py-0">
          <Table className="density-compact">
            <TableHeader>
              <TableRow>
                <TableHead className="w-16">{t.scopes.colRead}</TableHead>
                <TableHead>{t.scopes.colThread}</TableHead>
                <TableHead>{t.scopes.colAccount}</TableHead>
                <TableHead>{t.scopes.colMode}</TableHead>
                <TableHead>{t.scopes.colPersona}</TableHead>
                <TableHead>{t.scopes.colPermissions}</TableHead>
                <TableHead className="text-end">{t.common.edit}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {filtered.map((scope) => {
                const isChecked = scope.mode !== "ignore";
                const threadLabel = scope.display_name || scope.thread_id;
                const roleLabel =
                  t.scopes.roles[scope.relation_role as keyof typeof t.scopes.roles] ??
                  scope.relation_role;
                const pronounLabel =
                  t.scopes.pronouns[scope.pronouns_profile as keyof typeof t.scopes.pronouns] ??
                  scope.pronouns_profile;
                return (
                  <TableRow key={`${scope.account_id}:${scope.thread_id}`}>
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
                            {threadLabel.slice(0, 2).toUpperCase()}
                          </AvatarFallback>
                        </Avatar>
                        <div className="min-w-0">
                          <p className="truncate font-medium">{threadLabel}</p>
                          <p className="truncate font-mono text-xs text-muted-foreground">
                            {t.scopes.threadTypes[scope.thread_type]} · {scope.thread_id}
                          </p>
                        </div>
                      </div>
                    </TableCell>
                    <TableCell>
                      <Badge variant="outline">
                        {accountMap.get(scope.account_id) ?? scope.account_id}
                      </Badge>
                    </TableCell>
                    <TableCell>
                      {isChecked ? (
                        <ToggleGroup
                          size="sm"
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
                        <Badge variant="outline">{t.scopes.modeIgnore}</Badge>
                      )}
                    </TableCell>
                    <TableCell>
                      <div className="flex flex-wrap gap-1.5">
                        <Badge variant="secondary">{roleLabel}</Badge>
                        <Badge variant="outline">{pronounLabel}</Badge>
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
                      <Button
                        type="button"
                        variant="ghost"
                        size="sm"
                        aria-label={interpolate(t.scopes.editPersonaAria, { name: threadLabel })}
                        onClick={() => openEditPersona(scope)}
                      >
                        {t.scopes.editPersona}
                      </Button>
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        </Card>
      )}

      <ResponsiveDialog open={editing !== null} onOpenChange={(open) => !open && setEditing(null)}>
        <ResponsiveDialogContent closeLabel={t.common.close}>
          <ResponsiveDialogHeader>
            <ResponsiveDialogTitle>{t.scopes.personaDialogTitle}</ResponsiveDialogTitle>
            <ResponsiveDialogDescription>
              {t.scopes.personaDialogDescription}
            </ResponsiveDialogDescription>
          </ResponsiveDialogHeader>
          <ResponsiveDialogBody>
            {editing ? (
              <form id="edit-persona-form" onSubmit={handleSavePersona}>
                <FieldGroup>
                  <Field>
                    <FieldLabel htmlFor="persona-role">{t.scopes.relationRoleField}</FieldLabel>
                    <Select
                      items={roleItems}
                      value={editing.relation_role}
                      onValueChange={(v) => v && setEditing({ ...editing, relation_role: v })}
                    >
                      <SelectTrigger id="persona-role" className="w-full">
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectGroup>
                          {roleItems.map((item) => (
                            <SelectItem key={item.value} value={item.value}>
                              {item.label}
                            </SelectItem>
                          ))}
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                  </Field>

                  <Field>
                    <FieldLabel htmlFor="persona-pronouns">
                      {t.scopes.pronounsProfileField}
                    </FieldLabel>
                    <Select
                      items={pronounItems}
                      value={editing.pronouns_profile}
                      onValueChange={(v) => v && setEditing({ ...editing, pronouns_profile: v })}
                    >
                      <SelectTrigger id="persona-pronouns" className="w-full">
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectGroup>
                          {pronounItems.map((item) => (
                            <SelectItem key={item.value} value={item.value}>
                              {item.label}
                            </SelectItem>
                          ))}
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                  </Field>

                  <Field>
                    <div className="flex items-center justify-between gap-2">
                      <FieldTitle id="persona-confidence-label">
                        {t.scopes.confidenceThresholdField}
                      </FieldTitle>
                      <Badge variant="secondary" className="tabular-nums">
                        {formatPercent(editing.confidence_threshold, locale)}
                      </Badge>
                    </div>
                    <Slider
                      aria-labelledby="persona-confidence-label"
                      min={50}
                      max={100}
                      step={5}
                      value={Math.round(editing.confidence_threshold * 100)}
                      onValueChange={(val) => {
                        const pct = Array.isArray(val) ? (val[0] ?? 85) : val;
                        setEditing({ ...editing, confidence_threshold: pct / 100 });
                      }}
                    />
                  </Field>

                  <Separator />

                  <FieldSet>
                    <FieldLegend variant="label">{t.scopes.colPermissions}</FieldLegend>
                    <FieldGroup className="gap-3">
                      <Field orientation="horizontal" className="items-center justify-between">
                        <FieldLabel htmlFor="persona-auto-task">
                          {t.scopes.allowAutoTask}
                        </FieldLabel>
                        <Switch
                          id="persona-auto-task"
                          checked={editing.allow_auto_task}
                          onCheckedChange={(checked) =>
                            setEditing({ ...editing, allow_auto_task: checked })
                          }
                        />
                      </Field>

                      <Field orientation="horizontal" className="items-center justify-between">
                        <FieldContent>
                          <FieldLabel htmlFor="persona-status-query">
                            {t.scopes.allowStatusQuery}
                          </FieldLabel>
                          <FieldDescription>{t.scopes.allowStatusQueryHint}</FieldDescription>
                        </FieldContent>
                        <Switch
                          id="persona-status-query"
                          checked={editing.allow_status_query}
                          onCheckedChange={(checked) =>
                            setEditing({ ...editing, allow_status_query: checked })
                          }
                        />
                      </Field>
                    </FieldGroup>
                  </FieldSet>
                </FieldGroup>
              </form>
            ) : null}
          </ResponsiveDialogBody>
          <ResponsiveDialogFooter showCloseButton closeLabel={t.common.close}>
            <Button type="submit" form="edit-persona-form" variant="brand" disabled={saving}>
              {saving ? <Spinner data-icon="inline-start" /> : null}
              <span>{t.common.save}</span>
            </Button>
          </ResponsiveDialogFooter>
        </ResponsiveDialogContent>
      </ResponsiveDialog>
    </div>
  );
}
