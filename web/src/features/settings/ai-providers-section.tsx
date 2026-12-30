import * as React from "react";
import {
  CircleMinusIcon,
  GlobeIcon,
  KeyRoundIcon,
  MoreHorizontalIcon,
  PlugZapIcon,
  PlusIcon,
  RefreshCwIcon,
  SearchIcon,
  SlidersHorizontalIcon,
  SparklesIcon,
  StarIcon,
  TrashIcon,
  TriangleAlertIcon,
} from "lucide-react";
import { ConfirmAlertDialog } from "@/components/confirm-alert-dialog";
import { ListPagination } from "@/components/list-pagination";
import { LoadErrorAlert } from "@/components/load-error-alert";
import { SectionLoadingSkeleton } from "@/components/loading-state";
import { SearchInput } from "@/components/search-input";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { ButtonGroup } from "@/components/ui/button-group";
import { Card, CardContent } from "@/components/ui/card";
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
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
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
import { toast } from "@/components/ui/toast";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { AIProviderDialog } from "@/features/settings/ai-provider-dialog";
import { isBuiltinProvider, resolveProviderType } from "@/features/settings/ai-provider-helpers";
import { interpolate, useI18n } from "@/i18n/context";
import { formatNumber } from "@/i18n/formatters";
import { api, type AIProviderDTO } from "@/lib/api";
import { useMenuDialogFocusHandoff } from "@/hooks/use-menu-dialog-focus-handoff";
import { matchesSearchQuery } from "@/lib/search-normalize";

type ProviderFilter = "all" | "enabled" | "custom";

type ProviderDialogState =
  | { open: boolean; mode: "create"; provider: null }
  | { open: boolean; mode: "edit"; provider: AIProviderDTO };

const PROVIDERS_PAGE_SIZE = 20;

function isLocalEndpoint(rawUrl: string): boolean {
  if (!rawUrl) return false;
  try {
    const host = new URL(rawUrl).hostname.toLowerCase();
    return (
      host === "localhost" ||
      host === "127.0.0.1" ||
      host === "::1" ||
      host === "[::1]" ||
      host === "host.docker.internal" ||
      host.endsWith(".local") ||
      host.startsWith("192.168.") ||
      host.startsWith("10.") ||
      /^172\.(1[6-9]|2\d|3[01])\./.test(host)
    );
  } catch {
    return false;
  }
}

export function AIProvidersSection({
  providers,
  loading,
  loadError,
  onRetry,
  onReload,
  onCompositionEnd,
  blockImeEnter,
}: {
  providers: AIProviderDTO[];
  loading: boolean;
  loadError?: string | null;
  onRetry?: () => void;
  onReload: () => Promise<void>;
  onCompositionEnd: React.CompositionEventHandler<HTMLElement>;
  blockImeEnter: (e: React.KeyboardEvent<HTMLInputElement>) => void;
}) {
  const { locale, t } = useI18n();
  const { runDialogAction, menuFinalFocus } = useMenuDialogFocusHandoff();

  const [filter, setFilter] = React.useState<ProviderFilter>("all");
  const [query, setQuery] = React.useState("");
  const [page, setPage] = React.useState(1);
  const [busyIds, setBusyIds] = React.useState<Set<string>>(() => new Set());
  const [dialogState, setDialogState] = React.useState<ProviderDialogState>({
    open: false,
    mode: "create",
    provider: null,
  });
  const [deleteDialog, setDeleteDialog] = React.useState<{
    open: boolean;
    target: AIProviderDTO | null;
  }>({ open: false, target: null });
  const deleteTarget = deleteDialog.target;

  const setRowBusy = React.useCallback((id: string, busy: boolean) => {
    setBusyIds((prev) => {
      const next = new Set(prev);
      if (busy) next.add(id);
      else next.delete(id);
      return next;
    });
  }, []);

  const openCreateDialog = () => {
    setDialogState({ open: true, mode: "create", provider: null });
  };

  const openEditDialog = (provider: AIProviderDTO) => {
    setDialogState({ open: true, mode: "edit", provider });
  };

  const counts = React.useMemo(() => {
    let enabled = 0;
    let custom = 0;
    for (const p of providers) {
      if (p.enabled) enabled++;
      if (!isBuiltinProvider(p) || resolveProviderType(p) === "openai_compatible") custom++;
    }
    return { all: providers.length, enabled, custom };
  }, [providers]);

  const deferredQuery = React.useDeferredValue(query);
  const filtered = React.useMemo(() => {
    return providers.filter((p) => {
      const pType = resolveProviderType(p);
      if (filter === "enabled" && !p.enabled) return false;
      if (filter === "custom" && isBuiltinProvider(p) && pType !== "openai_compatible") {
        return false;
      }
      return matchesSearchQuery(
        deferredQuery,
        p.display_name,
        p.id,
        p.base_url,
        p.triage_model,
        p.reasoner_model,
        p.embedding_model,
        t.settings.providerTypes[pType],
      );
    });
  }, [providers, filter, deferredQuery, t.settings.providerTypes]);

  React.useEffect(() => {
    setPage(1);
  }, [filter, deferredQuery]);

  const totalPages = Math.max(1, Math.ceil(filtered.length / PROVIDERS_PAGE_SIZE));
  const safePage = Math.min(page, totalPages);

  React.useEffect(() => {
    if (page > totalPages) {
      setPage(totalPages);
    }
  }, [page, totalPages]);

  const paginatedProviders = React.useMemo(() => {
    const start = (safePage - 1) * PROVIDERS_PAGE_SIZE;
    return filtered.slice(start, start + PROVIDERS_PAGE_SIZE);
  }, [filtered, safePage]);

  const handleQuickUpdate = async (
    provider: AIProviderDTO,
    patch: { enabled?: boolean; is_default?: boolean },
  ) => {
    if (busyIds.has(provider.id)) return;
    setRowBusy(provider.id, true);
    try {
      const nextEnabled = patch.enabled ?? (patch.is_default ? true : provider.enabled);
      const nextDefault = nextEnabled ? (patch.is_default ?? provider.is_default) : false;
      await api.settings.updateProvider(provider.id, {
        ...(!isBuiltinProvider(provider) ? { display_name: provider.display_name } : {}),
        base_url: provider.base_url,
        triage_model: provider.triage_model,
        reasoner_model: provider.reasoner_model,
        embedding_model: provider.embedding_model,
        enabled: nextEnabled,
        is_default: nextDefault,
      });
      toast.add({ title: t.settings.providerUpdatedToast, type: "success" });
      await onReload();
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setRowBusy(provider.id, false);
    }
  };

  const handleTestProvider = async (provider: AIProviderDTO) => {
    if (busyIds.has(provider.id)) return;
    setRowBusy(provider.id, true);
    try {
      const res = await api.settings.testProvider({ provider_id: provider.id });
      if (res.ok) {
        toast.add({
          title: interpolate(t.settings.connectionCheckToastOk, {
            name: provider.display_name,
            ms: formatNumber(res.latency_ms, locale),
          }),
          type: "success",
        });
      } else {
        toast.add({
          title: interpolate(t.settings.connectionCheckToastFail, {
            name: provider.display_name,
            message: res.message,
          }),
          type: "error",
        });
      }
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setRowBusy(provider.id, false);
    }
  };

  const confirmDelete = async () => {
    if (!deleteTarget || busyIds.has(deleteTarget.id)) return;
    const targetId = deleteTarget.id;
    setRowBusy(targetId, true);
    try {
      await api.settings.deleteProvider(targetId);
      setDeleteDialog((prev) => ({ ...prev, open: false }));
      toast.add({ title: t.settings.providerDeletedToast, type: "success" });
      await onReload();
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setRowBusy(targetId, false);
    }
  };

  return (
    <div className="flex flex-col gap-4">
      {loadError ? (
        <LoadErrorAlert message={loadError} {...(onRetry ? { onRetry } : {})} />
      ) : null}

      <div className="flex flex-wrap items-center justify-between gap-3">
        {providers.length > 0 ? (
          <ToggleGroup<ProviderFilter>
            size="sm"
            variant="outline"
            spacing={0}
            aria-label={t.settings.colProvider}
            value={[filter]}
            onValueChange={(vals) => {
              const next = vals[0];
              if (next) setFilter(next);
            }}
          >
            <ToggleGroupItem value="all" className="tabular-nums">
              {interpolate(t.settings.providerFilterAll, {
                count: formatNumber(counts.all, locale),
              })}
            </ToggleGroupItem>
            <ToggleGroupItem value="enabled" className="tabular-nums">
              {interpolate(t.settings.providerFilterEnabled, {
                count: formatNumber(counts.enabled, locale),
              })}
            </ToggleGroupItem>
            <ToggleGroupItem value="custom" className="tabular-nums">
              {interpolate(t.settings.providerFilterCustom, {
                count: formatNumber(counts.custom, locale),
              })}
            </ToggleGroupItem>
          </ToggleGroup>
        ) : null}

        <div className="ms-auto flex w-full flex-wrap items-center justify-end gap-2 sm:w-auto">
          {providers.length > 0 ? (
            <SearchInput
              value={query}
              onValueChange={setQuery}
              placeholder={t.settings.providerSearchPlaceholder}
              className="w-full sm:w-72"
            />
          ) : null}

          {onRetry ? (
            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={loading}
              onClick={onRetry}
            >
              {loading ? (
                <Spinner data-icon="inline-start" />
              ) : (
                <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
              )}
              <span>{t.common.refresh}</span>
            </Button>
          ) : null}

          <Button
            type="button"
            variant="brand"
            size="sm"
            onClick={openCreateDialog}
          >
            <PlusIcon data-icon="inline-start" aria-hidden="true" />
            <span>{t.settings.addCustomProviderAction}</span>
          </Button>
        </div>
      </div>

      {loading && providers.length === 0 ? (
        <SectionLoadingSkeleton variant="table" rows={4} />
      ) : loadError && providers.length === 0 ? null : providers.length === 0 ? (
        <Empty>
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <SparklesIcon aria-hidden="true" />
            </EmptyMedia>
            <EmptyTitle>{t.settings.noProvidersTitle}</EmptyTitle>
            <EmptyDescription>{t.settings.noProvidersDescription}</EmptyDescription>
          </EmptyHeader>
          <EmptyContent>
            <Button type="button" variant="brand" size="sm" onClick={openCreateDialog}>
              <PlusIcon data-icon="inline-start" aria-hidden="true" />
              <span>{t.settings.addCustomProviderAction}</span>
            </Button>
          </EmptyContent>
        </Empty>
      ) : filtered.length === 0 ? (
        <Empty>
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <SearchIcon aria-hidden="true" />
            </EmptyMedia>
            <EmptyTitle>{t.settings.noProviderMatchesTitle}</EmptyTitle>
            <EmptyDescription>{t.settings.noProviderMatchesDescription}</EmptyDescription>
          </EmptyHeader>
          <EmptyContent className="flex flex-wrap justify-center gap-2">
            {filter === "custom" ? (
              <Button
                type="button"
                variant="brand"
                size="sm"
                onClick={openCreateDialog}
              >
                <PlusIcon data-icon="inline-start" aria-hidden="true" />
                <span>{t.settings.addCustomProviderAction}</span>
              </Button>
            ) : null}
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
        </Empty>
      ) : (
        <div className="flex flex-col gap-4">
          <Card padding="none">
            <CardContent padding="none">
              <Table aria-label={t.settings.aiProvidersTab} className="density-compact">
              <TableHeader>
                <TableRow>
                  <TableHead>{t.settings.colProvider}</TableHead>
                  <TableHead>{t.settings.colEndpoint}</TableHead>
                  <TableHead>{t.settings.colModels}</TableHead>
                  <TableHead>{t.settings.colApiKey}</TableHead>
                  <TableHead>{t.settings.colStatus}</TableHead>
                  <TableHead className="text-end">{t.common.actions}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {paginatedProviders.map((provider) => {
                  const pType = resolveProviderType(provider);
                  const builtin = isBuiltinProvider(provider);
                  const isBusy = busyIds.has(provider.id);
                  const keyOptional =
                    pType === "ollama" ||
                    (pType === "openai_compatible" && isLocalEndpoint(provider.base_url));

                  return (
                    <ContextMenu key={provider.id}>
                      <ContextMenuTrigger className="select-text" render={<TableRow />}>
                      <TableCell>
                        <div className="flex flex-col gap-1">
                          <div className="flex items-center gap-2">
                            <span className="max-w-56 truncate font-medium text-foreground lg:max-w-80 xl:max-w-md 2xl:max-w-xl">
                              {provider.display_name}
                            </span>
                            {provider.is_default ? (
                              <Badge variant="secondary">
                                <StarIcon data-icon="inline-start" aria-hidden="true" />
                                <span>{t.settings.defaultProviderLabel}</span>
                              </Badge>
                            ) : null}
                          </div>
                          <div className="flex items-center gap-1.5">
                            <Badge variant="outline">{t.settings.providerTypes[pType]}</Badge>
                          </div>
                        </div>
                      </TableCell>

                      <TableCell>
                        {provider.base_url ? (
                          <Tooltip>
                            <TooltipTrigger
                              render={
                                <span
                                  tabIndex={0}
                                  className="inline-flex max-w-52 items-center gap-1.5 rounded-sm font-mono text-xs text-foreground outline-none focus-visible:ring-3 focus-visible:ring-ring/30 lg:max-w-80 xl:max-w-md 2xl:max-w-xl"
                                />
                              }
                            >
                              <GlobeIcon
                                className="size-3.5 shrink-0 text-muted-foreground"
                                aria-hidden="true"
                              />
                              <span className="truncate">{provider.base_url}</span>
                            </TooltipTrigger>
                            <TooltipContent side="bottom" className="max-w-sm font-mono text-xs">
                              {provider.base_url}
                            </TooltipContent>
                          </Tooltip>
                        ) : (
                          <span className="text-xs text-muted-foreground">
                            {t.settings.defaultEndpointLabel}
                          </span>
                        )}
                      </TableCell>

                      <TableCell>
                        <div className="flex items-center gap-1.5 text-xs">
                          <span className="max-w-52 truncate font-mono text-foreground lg:max-w-80 xl:max-w-md 2xl:max-w-xl">
                            {provider.reasoner_model || "—"}
                          </span>
                          {provider.triage_model || provider.embedding_model ? (
                            <Popover>
                              <PopoverTrigger
                                render={
                                  <Button
                                    type="button"
                                    variant="secondary"
                                    size="xs"
                                    className="font-mono tabular-nums"
                                    aria-label={`${t.settings.colModels} (+${formatNumber(
                                      (provider.triage_model ? 1 : 0) +
                                        (provider.embedding_model ? 1 : 0),
                                      locale,
                                    )})`}
                                  />
                                }
                              >
                                +
                                {formatNumber(
                                  (provider.triage_model ? 1 : 0) +
                                    (provider.embedding_model ? 1 : 0),
                                  locale,
                                )}
                              </PopoverTrigger>
                              <PopoverContent align="start" side="bottom" className="w-72">
                                <div className="flex flex-col gap-2 text-xs">
                                  <p className="font-medium text-foreground">
                                    {t.settings.colModels}
                                  </p>
                                  <Separator />
                                  <div className="flex items-center justify-between gap-2">
                                    <span className="text-muted-foreground">
                                      {t.settings.modelMainShort}
                                    </span>
                                    <span className="truncate font-mono text-foreground">
                                      {provider.reasoner_model || "—"}
                                    </span>
                                  </div>
                                  <div className="flex items-center justify-between gap-2">
                                    <span className="text-muted-foreground">
                                      {t.settings.modelFastShort}
                                    </span>
                                    <span className="truncate font-mono text-foreground">
                                      {provider.triage_model || "—"}
                                    </span>
                                  </div>
                                  {provider.embedding_model ? (
                                    <div className="flex items-center justify-between gap-2">
                                      <span className="text-muted-foreground">
                                        {t.settings.modelEmbedShort}
                                      </span>
                                      <span className="truncate font-mono text-foreground">
                                        {provider.embedding_model}
                                      </span>
                                    </div>
                                  ) : null}
                                </div>
                              </PopoverContent>
                            </Popover>
                          ) : null}
                        </div>
                      </TableCell>

                      <TableCell>
                        {provider.has_api_key ? (
                          <Badge variant="success" data-status-indicator="">
                            <KeyRoundIcon data-icon="inline-start" aria-hidden="true" />
                            <span>{t.settings.apiKeyConfiguredBadge}</span>
                          </Badge>
                        ) : keyOptional ? (
                          <Badge variant="muted" data-status-indicator="">
                            <CircleMinusIcon data-icon="inline-start" aria-hidden="true" />
                            <span>{t.settings.apiKeyOptionalBadge}</span>
                          </Badge>
                        ) : (
                          <Badge variant="warning" data-status-indicator="">
                            <TriangleAlertIcon data-icon="inline-start" aria-hidden="true" />
                            <span>{t.settings.apiKeyMissingBadge}</span>
                          </Badge>
                        )}
                      </TableCell>

                      <TableCell>
                        <div className="flex items-center gap-2">
                          <Switch
                            size="sm"
                            disabled={isBusy}
                            checked={provider.enabled}
                            aria-label={interpolate(t.settings.toggleProviderAria, {
                              name: provider.display_name,
                            })}
                            onCheckedChange={(checked) =>
                              void handleQuickUpdate(provider, { enabled: checked })
                            }
                          />
                          <span className="text-xs text-muted-foreground">
                            {provider.enabled ? t.settings.enabledLabel : t.settings.disabledLabel}
                          </span>
                        </div>
                      </TableCell>

                      <TableCell className="text-end">
                        <ButtonGroup className="ms-auto">
                          <Button
                            type="button"
                            variant="outline"
                            size="xs"
                            disabled={isBusy}
                            onClick={() => openEditDialog(provider)}
                          >
                            <SlidersHorizontalIcon data-icon="inline-start" aria-hidden="true" />
                            <span>{t.settings.configureAction}</span>
                          </Button>

                          <DropdownMenu>
                            <Tooltip>
                              <TooltipTrigger
                                render={
                                  <DropdownMenuTrigger
                                    render={
                                      <Button
                                        type="button"
                                        variant="outline"
                                        size="icon-xs"
                                        disabled={isBusy}
                                        aria-label={interpolate(t.settings.providerActionsAria, {
                                          name: provider.display_name,
                                        })}
                                      />
                                    }
                                  />
                                }
                              >
                                {isBusy ? <Spinner /> : <MoreHorizontalIcon aria-hidden="true" />}
                              </TooltipTrigger>
                              <TooltipContent>{t.common.actions}</TooltipContent>
                            </Tooltip>
                            <DropdownMenuContent
                              align="end"
                              className="min-w-48"
                              finalFocus={menuFinalFocus}
                            >
                              <DropdownMenuGroup>
                                <DropdownMenuItem
                                  disabled={isBusy}
                                  onClick={() => void handleTestProvider(provider)}
                                >
                                  <PlugZapIcon aria-hidden="true" />
                                  <span>{t.settings.testConnectionAction}</span>
                                </DropdownMenuItem>
                                <DropdownMenuItem
                                  disabled={isBusy}
                                  onClick={() => runDialogAction(() => openEditDialog(provider))}
                                >
                                  <SlidersHorizontalIcon aria-hidden="true" />
                                  <span>{t.settings.configureAction}</span>
                                </DropdownMenuItem>
                                <DropdownMenuItem
                                  disabled={isBusy || provider.is_default}
                                  onClick={() =>
                                    void handleQuickUpdate(provider, {
                                      is_default: true,
                                      enabled: true,
                                    })
                                  }
                                >
                                  <StarIcon aria-hidden="true" />
                                  <span>{t.settings.setDefaultAction}</span>
                                </DropdownMenuItem>
                              </DropdownMenuGroup>

                              {!builtin ? (
                                <>
                                  <DropdownMenuSeparator />
                                  <DropdownMenuGroup>
                                    <DropdownMenuItem
                                      variant="destructive"
                                      disabled={isBusy}
                                      onClick={() =>
                                        runDialogAction(() =>
                                          setDeleteDialog({ open: true, target: provider }),
                                        )
                                      }
                                    >
                                      <TrashIcon aria-hidden="true" />
                                      <span>{t.settings.deleteProviderAction}</span>
                                    </DropdownMenuItem>
                                  </DropdownMenuGroup>
                                </>
                              ) : null}
                            </DropdownMenuContent>
                          </DropdownMenu>
                        </ButtonGroup>
                      </TableCell>
                      </ContextMenuTrigger>
                      <ContextMenuContent finalFocus={menuFinalFocus}>
                        <ContextMenuGroup>
                          <ContextMenuLabel className="truncate">
                            {provider.display_name}
                          </ContextMenuLabel>
                        </ContextMenuGroup>
                        <ContextMenuSeparator />
                        <ContextMenuGroup>
                          <ContextMenuItem
                            disabled={isBusy}
                            onClick={() => void handleTestProvider(provider)}
                          >
                            <PlugZapIcon aria-hidden="true" />
                            <span>{t.settings.testConnectionAction}</span>
                          </ContextMenuItem>
                          <ContextMenuItem
                            disabled={isBusy}
                            onClick={() => runDialogAction(() => openEditDialog(provider))}
                          >
                            <SlidersHorizontalIcon aria-hidden="true" />
                            <span>{t.settings.configureAction}</span>
                          </ContextMenuItem>
                          <ContextMenuItem
                            disabled={isBusy || provider.is_default}
                            onClick={() =>
                              void handleQuickUpdate(provider, {
                                is_default: true,
                                enabled: true,
                              })
                            }
                          >
                            <StarIcon aria-hidden="true" />
                            <span>{t.settings.setDefaultAction}</span>
                          </ContextMenuItem>
                        </ContextMenuGroup>
                        {!builtin ? (
                          <>
                            <ContextMenuSeparator />
                            <ContextMenuGroup>
                              <ContextMenuItem
                                variant="destructive"
                                disabled={isBusy}
                                onClick={() =>
                                  runDialogAction(() =>
                                    setDeleteDialog({ open: true, target: provider }),
                                  )
                                }
                              >
                                <TrashIcon aria-hidden="true" />
                                <span>{t.settings.deleteProviderAction}</span>
                              </ContextMenuItem>
                            </ContextMenuGroup>
                          </>
                        ) : null}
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
            pageSize={PROVIDERS_PAGE_SIZE}
            totalItems={filtered.length}
            onPageChange={setPage}
          />
        </div>
      )}

      <AIProviderDialog
        open={dialogState.open}
        mode={dialogState.mode}
        provider={dialogState.provider}
        onOpenChange={(open) => {
          if (!open) {
            setDialogState((prev) => ({ ...prev, open: false }));
          }
        }}
        onSaved={onReload}
        onCompositionEnd={onCompositionEnd}
        blockImeEnter={blockImeEnter}
      />

      <ConfirmAlertDialog
        open={deleteDialog.open}
        onOpenChange={(open) => {
          if (!open && !(deleteTarget && busyIds.has(deleteTarget.id))) {
            setDeleteDialog((prev) => ({ ...prev, open: false }));
          }
        }}
        title={
          deleteTarget
            ? interpolate(t.settings.confirmDeleteProviderTitle, {
                name: deleteTarget.display_name,
              })
            : t.common.confirmDeleteTitle
        }
        description={t.settings.confirmDeleteProviderDescription}
        confirmIcon={<TrashIcon data-icon="inline-start" aria-hidden="true" />}
        busy={deleteTarget !== null && busyIds.has(deleteTarget.id)}
        onConfirm={confirmDelete}
      />
    </div>
  );
}
