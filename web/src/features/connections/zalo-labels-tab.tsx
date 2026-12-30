import * as React from "react";
import { cn } from "cn";
import {
  PencilIcon,
  PlusIcon,
  TagIcon,
  TrashIcon,
} from "lucide-react";
import { ConfirmAlertDialog } from "@/components/confirm-alert-dialog";
import { ListPagination } from "@/components/list-pagination";
import { LoadErrorAlert } from "@/components/load-error-alert";
import { SectionLoadingSkeleton } from "@/components/loading-state";
import {
  ResponsiveDialog,
  ResponsiveDialogBody,
  ResponsiveDialogContent,
  ResponsiveDialogDescription,
  ResponsiveDialogFooter,
  ResponsiveDialogHeader,
  ResponsiveDialogTitle,
} from "@/components/responsive-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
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
  ItemGroup,
  ItemMedia,
  ItemTitle,
} from "@/components/ui/item";
import { Kbd, KbdGroup } from "@/components/ui/kbd";
import { Spinner } from "@/components/ui/spinner";
import { toast } from "@/components/ui/toast";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import { useMenuDialogFocusHandoff } from "@/hooks/use-menu-dialog-focus-handoff";
import { interpolate, useI18n } from "@/i18n/context";
import { formatNumber } from "@/i18n/formatters";
import { zaloApi, type ZaloLabelDTO } from "@/lib/api-zalo";
import {
  getLabelWireHex,
  LABEL_COLOR_PALETTE,
  resolveLabelColorToken,
} from "@/lib/label-colors";
import { SUBMIT_SHORTCUT_KEYS } from "@/lib/shortcuts";

const PAGE_SIZE = 16;

export function ZaloLabelsTab({
  accountId,
  onCompositionEnd,
  blockImeEnter,
}: {
  accountId: string;
  onCompositionEnd: React.CompositionEventHandler<HTMLElement>;
  blockImeEnter: (e: React.KeyboardEvent<HTMLElement>) => void;
}) {
  const { locale, t } = useI18n();
  const { onCompositionEnd: onFormCompositionEnd, isImeComposing } = useImeEnterGuard();
  const { runDialogAction, menuFinalFocus } = useMenuDialogFocusHandoff();

  const [loading, setLoading] = React.useState(true);
  const [loadError, setLoadError] = React.useState<string | null>(null);
  const [labels, setLabels] = React.useState<ZaloLabelDTO[]>([]);
  const [page, setPage] = React.useState(1);

  const [dialogOpen, setDialogOpen] = React.useState(false);
  const [editingLabel, setEditingLabel] = React.useState<ZaloLabelDTO | null>(null);
  const [labelText, setLabelText] = React.useState("");
  const [labelTouched, setLabelTouched] = React.useState(false);
  const [labelError, setLabelError] = React.useState<string | null>(null);
  const [labelColorId, setLabelColorId] = React.useState("blue");
  const [saving, setSaving] = React.useState(false);
  const labelInputRef = React.useRef<HTMLInputElement | null>(null);
  const reqIdRef = React.useRef(0);

  const [deleteTarget, setDeleteTarget] = React.useState<ZaloLabelDTO | null>(null);
  const [deleting, setDeleting] = React.useState(false);

  const load = React.useCallback(async () => {
    const reqId = ++reqIdRef.current;
    setLoading(true);
    setLoadError(null);
    try {
      const list = await zaloApi.conversations.listLabels(accountId);
      if (reqIdRef.current !== reqId) return;
      setLabels(list);
    } catch (err) {
      if (reqIdRef.current !== reqId) return;
      setLoadError(err instanceof Error ? err.message : t.common.errorGeneric);
    } finally {
      if (reqIdRef.current === reqId) {
        setLoading(false);
      }
    }
  }, [accountId, t.common.errorGeneric]);

  React.useEffect(() => {
    setPage(1);
    setDialogOpen(false);
    setDeleteTarget(null);
    void load();
    return () => {
      reqIdRef.current += 1;
    };
  }, [load]);

  const totalPages = Math.max(1, Math.ceil(labels.length / PAGE_SIZE));
  const safePage = Math.min(page, totalPages);

  React.useEffect(() => {
    if (page > totalPages) {
      setPage(totalPages);
    }
  }, [page, totalPages]);

  const paginatedLabels = React.useMemo(() => {
    const start = (safePage - 1) * PAGE_SIZE;
    return labels.slice(start, start + PAGE_SIZE);
  }, [labels, safePage]);

  const openCreate = () => {
    setEditingLabel(null);
    setLabelText("");
    setLabelTouched(false);
    setLabelError(null);
    setLabelColorId(LABEL_COLOR_PALETTE[0]?.id ?? "blue");
    setDialogOpen(true);
  };

  const openEdit = (label: ZaloLabelDTO) => {
    setEditingLabel(label);
    setLabelText(label.text);
    setLabelTouched(false);
    setLabelError(null);
    setLabelColorId(resolveLabelColorToken(label.color).id);
    setDialogOpen(true);
  };

  const handleSave = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const trimmed = labelText.trim();
    if (!trimmed) {
      setLabelError(t.common.fieldRequired);
      labelInputRef.current?.focus();
      return;
    }
    setLabelError(null);

    setSaving(true);
    try {
      const wireColor = getLabelWireHex(labelColorId);
      let nextLabels: ZaloLabelDTO[];
      if (editingLabel) {
        nextLabels = labels.map((item) =>
          item.id === editingLabel.id
            ? {
                ...item,
                text: trimmed,
                color: wireColor,
              }
            : item,
        );
      } else {
        const maxId = labels.reduce((max, item) => (item.id > max ? item.id : max), 0);
        const maxVersion = labels.reduce(
          (max, item) => (item.version > max ? item.version : max),
          0,
        );
        const newItem: ZaloLabelDTO = {
          id: maxId + 1,
          text: trimmed,
          color: wireColor,
          emoji: "",
          offset: labels.length,
          conversations: [],
          version: maxVersion + 1,
        };
        nextLabels = [...labels, newItem];
      }

      const res = await zaloApi.conversations.updateLabels(accountId, nextLabels);
      setLabels(res.labels);
      setDialogOpen(false);
      toast.add({ title: t.connections.accountUpdatedToast, type: "success" });
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setSaving(false);
    }
  };

  const confirmDelete = async () => {
    if (!deleteTarget) return;
    setDeleting(true);
    try {
      const remaining = labels.filter((item) => item.id !== deleteTarget.id);
      const res = await zaloApi.conversations.updateLabels(accountId, remaining);
      setLabels(res.labels);
      toast.add({ title: t.connections.accountUpdatedToast, type: "success" });
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setDeleting(false);
      setDeleteTarget(null);
    }
  };

  if (loading) {
    return <SectionLoadingSkeleton variant="list" rows={4} />;
  }

  if (loadError) {
    return <LoadErrorAlert message={loadError} onRetry={() => void load()} />;
  }

  return (
    <div className="flex flex-col gap-4">
      {labels.length > 0 ? (
        <div className="flex items-center justify-end gap-2">
          <Button type="button" variant="brand" size="sm" onClick={openCreate}>
            <PlusIcon data-icon="inline-start" aria-hidden="true" />
            <span>{t.connections.zaloSettings.newLabelAction}</span>
          </Button>
        </div>
      ) : null}

      {labels.length === 0 ? (
        <Empty>
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <TagIcon aria-hidden="true" />
            </EmptyMedia>
            <EmptyTitle>{t.connections.zaloSettings.noLabelsTitle}</EmptyTitle>
            <EmptyDescription>{t.connections.zaloSettings.noLabelsDescription}</EmptyDescription>
          </EmptyHeader>
          <EmptyContent>
            <Button type="button" variant="brand" size="sm" onClick={openCreate}>
              <PlusIcon data-icon="inline-start" aria-hidden="true" />
              <span>{t.connections.zaloSettings.newLabelAction}</span>
            </Button>
          </EmptyContent>
        </Empty>
      ) : (
        <div className="flex flex-col gap-4">
          <ItemGroup className="gap-2.5">
            {paginatedLabels.map((label) => {
              const token = resolveLabelColorToken(label.color);
              return (
                <ContextMenu key={label.id}>
                  <ContextMenuTrigger
                    className="select-text"
                    render={<Item variant="muted" size="sm" />}
                  >
                  <ItemMedia>
                    <span
                      aria-hidden="true"
                      data-status-dot=""
                      className={cn("size-3 shrink-0 rounded-full", token.dotClass)}
                    />
                  </ItemMedia>
                  <ItemContent className="min-w-0">
                    <ItemTitle>
                      <Badge variant="outline" className="max-w-52">
                        <span className="truncate">
                          {label.emoji ? `${label.emoji} ${label.text}` : label.text}
                        </span>
                      </Badge>
                      <span className="text-xs font-normal text-muted-foreground tabular-nums">
                        {formatNumber(label.conversations.length, locale)}
                      </span>
                    </ItemTitle>
                  </ItemContent>
                  <ItemActions className="gap-1">
                    <Tooltip>
                      <TooltipTrigger
                        render={
                          <Button
                            type="button"
                            variant="ghost"
                            size="icon-sm"
                            aria-label={interpolate(t.common.editItemAria, { name: label.text })}
                            onClick={() => openEdit(label)}
                          />
                        }
                      >
                        <PencilIcon aria-hidden="true" />
                      </TooltipTrigger>
                      <TooltipContent>{t.common.edit}</TooltipContent>
                    </Tooltip>
                    <Tooltip>
                      <TooltipTrigger
                        render={
                          <Button
                            type="button"
                            variant="ghost"
                            size="icon-sm"
                            aria-label={interpolate(t.common.deleteItemAria, { name: label.text })}
                            onClick={() => setDeleteTarget(label)}
                          />
                        }
                      >
                        <TrashIcon aria-hidden="true" />
                      </TooltipTrigger>
                      <TooltipContent>{t.common.delete}</TooltipContent>
                    </Tooltip>
                  </ItemActions>
                  </ContextMenuTrigger>
                  <ContextMenuContent finalFocus={menuFinalFocus}>
                    <ContextMenuGroup>
                      <ContextMenuLabel className="truncate">{label.text}</ContextMenuLabel>
                    </ContextMenuGroup>
                    <ContextMenuSeparator />
                    <ContextMenuGroup>
                      <ContextMenuItem onClick={() => runDialogAction(() => openEdit(label))}>
                        <PencilIcon aria-hidden="true" />
                        <span>{t.common.edit}</span>
                      </ContextMenuItem>
                    </ContextMenuGroup>
                    <ContextMenuSeparator />
                    <ContextMenuGroup>
                      <ContextMenuItem
                        variant="destructive"
                        onClick={() => runDialogAction(() => setDeleteTarget(label))}
                      >
                        <TrashIcon aria-hidden="true" />
                        <span>{t.common.delete}</span>
                      </ContextMenuItem>
                    </ContextMenuGroup>
                  </ContextMenuContent>
                </ContextMenu>
              );
            })}
          </ItemGroup>
          <ListPagination
            page={safePage}
            pageSize={PAGE_SIZE}
            totalItems={labels.length}
            onPageChange={setPage}
          />
        </div>
      )}

      <ResponsiveDialog open={dialogOpen} busy={saving} onOpenChange={setDialogOpen}>
        <ResponsiveDialogContent initialFocus={labelInputRef}>
          <ResponsiveDialogHeader>
            <ResponsiveDialogTitle>
              {editingLabel ? t.common.edit : t.connections.zaloSettings.newLabelAction}
            </ResponsiveDialogTitle>
            <ResponsiveDialogDescription>
              {t.connections.zaloSettings.labelDialogDescription}
            </ResponsiveDialogDescription>
          </ResponsiveDialogHeader>
          <ResponsiveDialogBody>
            <form
              id="zalo-label-form"
              onCompositionEnd={onFormCompositionEnd}
              onKeyDown={(e) => {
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
              onSubmit={(e) => void handleSave(e)}
              noValidate
            >
              <FieldGroup>
                <Field
                  data-invalid={labelError ? true : undefined}
                  data-disabled={saving || undefined}
                >
                  <FieldLabel htmlFor="zalo-label-text">
                    {t.connections.zaloSettings.labelNameLabel}
                  </FieldLabel>
                  <Input
                    ref={labelInputRef}
                    id="zalo-label-text"
                    required
                    disabled={saving}
                    placeholder={t.connections.zaloSettings.labelNamePlaceholder}
                    value={labelText}
                    aria-invalid={Boolean(labelError)}
                    aria-describedby={labelError ? "zalo-label-text-error" : undefined}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={blockImeEnter}
                    onChange={(e) => {
                      setLabelText(e.target.value);
                      setLabelTouched(true);
                      if (labelError && e.target.value.trim()) setLabelError(null);
                    }}
                    onBlur={() => {
                      if (labelTouched && !labelText.trim()) setLabelError(t.common.fieldRequired);
                    }}
                  />
                  {labelError ? (
                    <FieldError id="zalo-label-text-error">{labelError}</FieldError>
                  ) : null}
                </Field>

                <Field data-disabled={saving || undefined}>
                  <FieldTitle id="zalo-label-color-title">
                    {t.connections.zaloSettings.labelColorLabel}
                  </FieldTitle>
                  <ToggleGroup
                    size="sm"
                    variant="outline"
                    spacing={1}
                    disabled={saving}
                    className="flex-wrap"
                    aria-labelledby="zalo-label-color-title"
                    value={[labelColorId]}
                    onValueChange={(vals) => {
                      const next = vals[0];
                      if (next) setLabelColorId(next);
                    }}
                  >
                    {LABEL_COLOR_PALETTE.map((token) => {
                      const colorLabel =
                        t.connections.zaloSettings.labelColors[
                          token.id as keyof typeof t.connections.zaloSettings.labelColors
                        ] ?? token.id;
                      return (
                        <Tooltip key={token.id}>
                          <TooltipTrigger
                            render={
                              <ToggleGroupItem
                                value={token.id}
                                aria-label={colorLabel}
                                className="px-2.5"
                              />
                            }
                          >
                            <span
                              aria-hidden="true"
                              data-status-dot=""
                              className={cn(
                                "size-3.5 rounded-full ring-2 ring-offset-1 ring-offset-background",
                                token.dotClass,
                                labelColorId === token.id ? token.ringClass : "ring-transparent",
                              )}
                            />
                          </TooltipTrigger>
                          <TooltipContent>{colorLabel}</TooltipContent>
                        </Tooltip>
                      );
                    })}
                  </ToggleGroup>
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
            <Button type="submit" form="zalo-label-form" variant="brand" disabled={saving}>
              {saving ? <Spinner data-icon="inline-start" /> : null}
              <span>{t.common.save}</span>
            </Button>
          </ResponsiveDialogFooter>
        </ResponsiveDialogContent>
      </ResponsiveDialog>

      <ConfirmAlertDialog
        open={deleteTarget !== null}
        onOpenChange={(open) => !open && setDeleteTarget(null)}
        title={
          deleteTarget
            ? interpolate(t.connections.zaloSettings.deleteItemConfirmTitle, {
                name: deleteTarget.text,
              })
            : t.common.confirmDeleteTitle
        }
        description={t.common.confirmDeleteDescription}
        confirmIcon={<TrashIcon data-icon="inline-start" aria-hidden="true" />}
        busy={deleting}
        onConfirm={confirmDelete}
      />
    </div>
  );
}
