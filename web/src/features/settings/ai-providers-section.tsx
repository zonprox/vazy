import * as React from "react";
import {
  GlobeIcon,
  KeyRoundIcon,
  MoreHorizontalIcon,
  PlugZapIcon,
  PlusIcon,
  SlidersHorizontalIcon,
  SparklesIcon,
  StarIcon,
  TrashIcon,
} from "lucide-react";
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
import { Card, CardContent } from "@/components/ui/card";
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
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { isBuiltinProvider, resolveProviderType } from "@/features/settings/ai-provider-helpers";
import { interpolate, useI18n } from "@/i18n/context";
import { api, type AIProviderDTO } from "@/lib/api";

const AIProviderDialog = React.lazy(() =>
  import("@/features/settings/ai-provider-dialog").then((m) => ({
    default: m.AIProviderDialog,
  })),
);

type ProviderFilter = "all" | "enabled" | "custom";

function isLocalEndpoint(rawUrl: string): boolean {
  if (!rawUrl) return false;
  try {
    const host = new URL(rawUrl).hostname.toLowerCase();
    return (
      host === "localhost" ||
      host === "127.0.0.1" ||
      host === "::1" ||
      host === "host.docker.internal" ||
      host.endsWith(".local") ||
      host.startsWith("192.168.") ||
      host.startsWith("10.")
    );
  } catch {
    return false;
  }
}

export function AIProvidersSection({
  providers,
  loading,
  onReload,
  onCompositionEnd,
  blockImeEnter,
}: {
  providers: AIProviderDTO[];
  loading: boolean;
  onReload: () => Promise<void>;
  onCompositionEnd: React.CompositionEventHandler<HTMLElement>;
  blockImeEnter: (e: React.KeyboardEvent<HTMLInputElement>) => void;
}) {
  const { t } = useI18n();

  const [filter, setFilter] = React.useState<ProviderFilter>("all");
  const [query, setQuery] = React.useState("");
  const [busyId, setBusyId] = React.useState<string | null>(null);
  const [dialogState, setDialogState] = React.useState<
    { open: true; mode: "create"; provider: null } | { open: true; mode: "edit"; provider: AIProviderDTO } | { open: false; mode: "create"; provider: null }
  >({ open: false, mode: "create", provider: null });
  const [deleteTarget, setDeleteTarget] = React.useState<AIProviderDTO | null>(null);

  const counts = React.useMemo(() => {
    let enabled = 0;
    let custom = 0;
    for (const p of providers) {
      if (p.enabled) enabled++;
      if (!isBuiltinProvider(p) || resolveProviderType(p) === "openai_compatible") custom++;
    }
    return { all: providers.length, enabled, custom };
  }, [providers]);

  const filtered = React.useMemo(() => {
    const q = query.trim().toLowerCase();
    return providers.filter((p) => {
      const pType = resolveProviderType(p);
      if (filter === "enabled" && !p.enabled) return false;
      if (filter === "custom" && isBuiltinProvider(p) && pType !== "openai_compatible") {
        return false;
      }
      if (!q) return true;
      return (
        p.display_name.toLowerCase().includes(q) ||
        p.id.toLowerCase().includes(q) ||
        p.base_url.toLowerCase().includes(q) ||
        p.triage_model.toLowerCase().includes(q) ||
        p.reasoner_model.toLowerCase().includes(q) ||
        p.embedding_model.toLowerCase().includes(q) ||
        t.settings.providerTypes[pType].toLowerCase().includes(q)
      );
    });
  }, [providers, filter, query, t.settings.providerTypes]);

  const handleQuickUpdate = async (
    provider: AIProviderDTO,
    patch: { enabled?: boolean; is_default?: boolean },
  ) => {
    setBusyId(provider.id);
    try {
      const nextDefault = patch.is_default ?? provider.is_default;
      const nextEnabled = patch.enabled ?? (patch.is_default ? true : provider.enabled);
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
      setBusyId(null);
    }
  };

  const handleTestProvider = async (provider: AIProviderDTO) => {
    setBusyId(provider.id);
    try {
      const res = await api.settings.testProvider({ provider_id: provider.id });
      if (res.ok) {
        toast.add({
          title: interpolate(t.settings.connectionCheckToastOk, {
            name: provider.display_name,
            ms: res.latency_ms,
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
      setBusyId(null);
    }
  };

  const confirmDelete = async () => {
    if (!deleteTarget) return;
    setBusyId(deleteTarget.id);
    try {
      await api.settings.deleteProvider(deleteTarget.id);
      toast.add({ title: t.settings.providerDeletedToast, type: "success" });
      await onReload();
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setBusyId(null);
      setDeleteTarget(null);
    }
  };

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <ToggleGroup
          size="sm"
          variant="outline"
          spacing={0}
          aria-label={t.settings.colProvider}
          value={[filter]}
          onValueChange={(vals) => {
            const next = vals[0] as ProviderFilter | undefined;
            if (next) setFilter(next);
          }}
        >
          <ToggleGroupItem value="all" className="tabular-nums">
            {interpolate(t.settings.providerFilterAll, { count: counts.all })}
          </ToggleGroupItem>
          <ToggleGroupItem value="enabled" className="tabular-nums">
            {interpolate(t.settings.providerFilterEnabled, { count: counts.enabled })}
          </ToggleGroupItem>
          <ToggleGroupItem value="custom" className="tabular-nums">
            {interpolate(t.settings.providerFilterCustom, { count: counts.custom })}
          </ToggleGroupItem>
        </ToggleGroup>

        <div className="flex w-full flex-wrap items-center gap-2 sm:w-auto">
          <SearchInput
            value={query}
            onValueChange={setQuery}
            placeholder={t.settings.providerSearchPlaceholder}
            className="flex-1 sm:w-64 sm:flex-none"
          />

          <Button
            type="button"
            variant="brand"
            size="sm"
            onClick={() => setDialogState({ open: true, mode: "create", provider: null })}
          >
            <PlusIcon data-icon="inline-start" aria-hidden="true" />
            <span>{t.settings.addCustomProviderAction}</span>
          </Button>
        </div>
      </div>

      {loading && providers.length === 0 ? (
        <Card role="status" aria-label={t.common.loading}>
          <CardContent className="flex flex-col gap-3">
            {[0, 1, 2, 3].map((idx) => (
              <Skeleton key={idx} className="h-12 w-full rounded-xl" />
            ))}
          </CardContent>
        </Card>
      ) : filtered.length === 0 ? (
        <Empty>
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <SparklesIcon aria-hidden="true" />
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
                onClick={() => setDialogState({ open: true, mode: "create", provider: null })}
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
        <Card className="overflow-hidden py-0">
          <Table className="density-compact">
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
              {filtered.map((provider) => {
                const pType = resolveProviderType(provider);
                const builtin = isBuiltinProvider(provider);
                const isBusy = busyId === provider.id;
                const keyOptional =
                  pType === "ollama" ||
                  (pType === "openai_compatible" && isLocalEndpoint(provider.base_url));

                return (
                  <TableRow key={provider.id}>
                    <TableCell>
                      <div className="flex flex-col gap-1">
                        <div className="flex items-center gap-2">
                          <span className="max-w-44 truncate font-medium text-foreground">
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
                                className="inline-flex max-w-52 items-center gap-1.5 font-mono text-xs text-foreground"
                              />
                            }
                          >
                            <GlobeIcon className="size-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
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
                      <div className="flex flex-col gap-0.5 text-xs">
                        <div className="flex items-center gap-1.5">
                          <span className="text-muted-foreground">{t.settings.modelMainShort}:</span>
                          <span className="max-w-44 truncate font-mono text-foreground">
                            {provider.reasoner_model || "—"}
                          </span>
                        </div>
                        <div className="flex items-center gap-1.5 text-muted-foreground">
                          <span>{t.settings.modelFastShort}:</span>
                          <span className="max-w-40 truncate font-mono">
                            {provider.triage_model || "—"}
                          </span>
                          {provider.embedding_model ? (
                            <>
                              <span>·</span>
                              <span>{t.settings.modelEmbedShort}:</span>
                              <span className="max-w-36 truncate font-mono">
                                {provider.embedding_model}
                              </span>
                            </>
                          ) : null}
                        </div>
                      </div>
                    </TableCell>

                    <TableCell>
                      {provider.has_api_key ? (
                        <Badge variant="secondary">
                          <KeyRoundIcon data-icon="inline-start" aria-hidden="true" />
                          <span>{t.settings.apiKeyConfiguredBadge}</span>
                        </Badge>
                      ) : keyOptional ? (
                        <Badge variant="outline">{t.settings.apiKeyOptionalBadge}</Badge>
                      ) : (
                        <Badge variant="outline">{t.settings.apiKeyMissingBadge}</Badge>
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
                      <div className="inline-flex items-center justify-end gap-1.5">
                        <Button
                          type="button"
                          variant="outline"
                          size="sm"
                          disabled={isBusy}
                          onClick={() =>
                            setDialogState({ open: true, mode: "edit", provider })
                          }
                        >
                          <SlidersHorizontalIcon data-icon="inline-start" aria-hidden="true" />
                          <span>{t.settings.configureAction}</span>
                        </Button>

                        <DropdownMenu>
                          <DropdownMenuTrigger
                            render={
                              <Button
                                type="button"
                                variant="ghost"
                                size="icon-sm"
                                disabled={isBusy}
                                aria-label={interpolate(t.settings.providerActionsAria, {
                                  name: provider.display_name,
                                })}
                              />
                            }
                          >
                            {isBusy ? <Spinner /> : <MoreHorizontalIcon aria-hidden="true" />}
                          </DropdownMenuTrigger>
                          <DropdownMenuContent align="end" className="min-w-48">
                            <DropdownMenuGroup>
                              <DropdownMenuItem
                                onClick={() => void handleTestProvider(provider)}
                              >
                                <PlugZapIcon aria-hidden="true" />
                                <span>{t.settings.testConnectionAction}</span>
                              </DropdownMenuItem>
                              <DropdownMenuItem
                                onClick={() =>
                                  setDialogState({ open: true, mode: "edit", provider })
                                }
                              >
                                <SlidersHorizontalIcon aria-hidden="true" />
                                <span>{t.settings.configureAction}</span>
                              </DropdownMenuItem>
                              <DropdownMenuItem
                                disabled={provider.is_default}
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
                                    onClick={() => setDeleteTarget(provider)}
                                  >
                                    <TrashIcon aria-hidden="true" />
                                    <span>{t.settings.deleteProviderAction}</span>
                                  </DropdownMenuItem>
                                </DropdownMenuGroup>
                              </>
                            ) : null}
                          </DropdownMenuContent>
                        </DropdownMenu>
                      </div>
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        </Card>
      )}

      {dialogState.open ? (
        <React.Suspense fallback={null}>
          <AIProviderDialog
            open={dialogState.open}
            mode={dialogState.mode}
            provider={dialogState.provider}
            onOpenChange={(open) => {
              if (!open) setDialogState({ open: false, mode: "create", provider: null });
            }}
            onSaved={onReload}
            onCompositionEnd={onCompositionEnd}
            blockImeEnter={blockImeEnter}
          />
        </React.Suspense>
      ) : null}

      <AlertDialog
        open={deleteTarget !== null}
        onOpenChange={(open) => !open && setDeleteTarget(null)}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {deleteTarget
                ? interpolate(t.settings.confirmDeleteProviderTitle, {
                    name: deleteTarget.display_name,
                  })
                : t.common.confirmDeleteTitle}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {t.settings.confirmDeleteProviderDescription}
            </AlertDialogDescription>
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
