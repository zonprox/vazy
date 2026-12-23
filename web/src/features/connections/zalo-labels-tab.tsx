import * as React from "react";
import { cn } from "cn";
import {
  PencilIcon,
  PlusIcon,
  TagIcon,
  TrashIcon,
} from "lucide-react";
import { LoadErrorAlert } from "@/components/load-error-alert";
import {
  ResponsiveDialog,
  ResponsiveDialogBody,
  ResponsiveDialogContent,
  ResponsiveDialogDescription,
  ResponsiveDialogFooter,
  ResponsiveDialogHeader,
  ResponsiveDialogTitle,
} from "@/components/responsive-dialog";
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
import { Item, ItemActions, ItemContent, ItemGroup } from "@/components/ui/item";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { toast } from "@/components/ui/toast";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { useI18n } from "@/i18n/context";
import { formatNumber } from "@/i18n/formatters";
import { zaloApi, type ZaloLabelDTO } from "@/lib/api-zalo";
import { LABEL_COLOR_PALETTE, resolveLabelColorToken } from "@/lib/label-colors";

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

  const [loading, setLoading] = React.useState(true);
  const [loadError, setLoadError] = React.useState<string | null>(null);
  const [labels, setLabels] = React.useState<ZaloLabelDTO[]>([]);

  const [dialogOpen, setDialogOpen] = React.useState(false);
  const [editingLabel, setEditingLabel] = React.useState<ZaloLabelDTO | null>(null);
  const [labelText, setLabelText] = React.useState("");
  const [labelError, setLabelError] = React.useState<string | null>(null);
  const [labelColorId, setLabelColorId] = React.useState("blue");
  const [saving, setSaving] = React.useState(false);
  const labelInputRef = React.useRef<HTMLInputElement | null>(null);

  const [deleteTarget, setDeleteTarget] = React.useState<ZaloLabelDTO | null>(null);
  const [deleting, setDeleting] = React.useState(false);

  const load = React.useCallback(async () => {
    setLoading(true);
    setLoadError(null);
    try {
      const list = await zaloApi.conversations.listLabels(accountId);
      setLabels(list);
    } catch (err) {
      setLoadError(err instanceof Error ? err.message : t.common.errorGeneric);
    } finally {
      setLoading(false);
    }
  }, [accountId, t.common.errorGeneric]);

  React.useEffect(() => {
    void load();
  }, [load]);

  const openCreate = () => {
    setEditingLabel(null);
    setLabelText("");
    setLabelError(null);
    setLabelColorId(LABEL_COLOR_PALETTE[0]?.id ?? "blue");
    setDialogOpen(true);
  };

  const openEdit = (label: ZaloLabelDTO) => {
    setEditingLabel(label);
    setLabelText(label.text);
    setLabelError(null);
    setLabelColorId(resolveLabelColorToken(label.color).id);
    setDialogOpen(true);
  };

  const handleSave = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const trimmed = labelText.trim();
    if (!trimmed) {
      setLabelError(t.connections.zaloSettings.labelNamePlaceholder);
      labelInputRef.current?.focus();
      return;
    }
    setLabelError(null);

    setSaving(true);
    try {
      let nextLabels: ZaloLabelDTO[];
      if (editingLabel) {
        nextLabels = labels.map((item) =>
          item.id === editingLabel.id
            ? {
                ...item,
                text: trimmed,
                color: labelColorId,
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
          color: labelColorId,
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
    return (
      <div className="flex flex-col gap-3">
        <Skeleton className="h-16 w-full rounded-3xl" />
        <Skeleton className="h-16 w-full rounded-3xl" />
      </div>
    );
  }

  if (loadError) {
    return <LoadErrorAlert message={loadError} onRetry={() => void load()} />;
  }

  return (
    <div className="flex flex-col gap-4">
      <div className="flex items-center justify-end gap-2">
        <Button type="button" variant="brand" size="sm" onClick={openCreate}>
          <PlusIcon data-icon="inline-start" aria-hidden="true" />
          <span>{t.connections.zaloSettings.newLabelAction}</span>
        </Button>
      </div>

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
        <ItemGroup className="gap-2.5">
          {labels.map((label) => {
            const token = resolveLabelColorToken(label.color);
            return (
              <Item key={label.id} role="listitem" variant="muted" size="sm">
                <ItemContent className="min-w-0 flex-row items-center gap-2.5">
                  <span
                    aria-hidden="true"
                    className={cn("size-3 shrink-0 rounded-full", token.dotClass)}
                  />
                  <Badge variant="outline" className={cn("max-w-52 truncate", token.badgeClass)}>
                    {label.emoji ? `${label.emoji} ${label.text}` : label.text}
                  </Badge>
                  <span className="text-xs text-muted-foreground tabular-nums">
                    {formatNumber(label.conversations.length, locale)}
                  </span>
                </ItemContent>
                <ItemActions className="gap-1">
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-sm"
                    aria-label={t.common.edit}
                    onClick={() => openEdit(label)}
                  >
                    <PencilIcon aria-hidden="true" />
                  </Button>
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-sm"
                    aria-label={t.common.delete}
                    onClick={() => setDeleteTarget(label)}
                  >
                    <TrashIcon aria-hidden="true" />
                  </Button>
                </ItemActions>
              </Item>
            );
          })}
        </ItemGroup>
      )}

      <ResponsiveDialog open={dialogOpen} onOpenChange={setDialogOpen}>
        <ResponsiveDialogContent closeLabel={t.common.close}>
          <ResponsiveDialogHeader>
            <ResponsiveDialogTitle>
              {editingLabel ? t.common.edit : t.connections.zaloSettings.newLabelAction}
            </ResponsiveDialogTitle>
            <ResponsiveDialogDescription>
              {t.connections.zaloSettings.labelDialogDescription}
            </ResponsiveDialogDescription>
          </ResponsiveDialogHeader>
          <ResponsiveDialogBody>
            <form id="zalo-label-form" onSubmit={(e) => void handleSave(e)} noValidate>
              <FieldGroup>
                <Field data-invalid={labelError ? true : undefined}>
                  <FieldLabel htmlFor="zalo-label-text">
                    {t.connections.zaloSettings.labelNamePlaceholder}
                  </FieldLabel>
                  <Input
                    ref={labelInputRef}
                    id="zalo-label-text"
                    required
                    placeholder={t.connections.zaloSettings.labelNamePlaceholder}
                    value={labelText}
                    aria-invalid={Boolean(labelError)}
                    aria-describedby={labelError ? "zalo-label-text-error" : undefined}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={blockImeEnter}
                    onChange={(e) => {
                      setLabelText(e.target.value);
                      if (labelError && e.target.value.trim()) setLabelError(null);
                    }}
                  />
                  {labelError ? (
                    <FieldError id="zalo-label-text-error">{labelError}</FieldError>
                  ) : null}
                </Field>

                <Field>
                  <FieldTitle id="zalo-label-color-title">
                    {t.connections.zaloSettings.labelColorLabel}
                  </FieldTitle>
                  <ToggleGroup
                    size="sm"
                    variant="outline"
                    spacing={1}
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
                        <ToggleGroupItem
                          key={token.id}
                          value={token.id}
                          aria-label={colorLabel}
                          className="px-2.5"
                        >
                          <span
                            aria-hidden="true"
                            className={cn(
                              "size-3.5 rounded-full ring-2 ring-offset-1 ring-offset-background",
                              token.dotClass,
                              labelColorId === token.id ? token.ringClass : "ring-transparent",
                            )}
                          />
                        </ToggleGroupItem>
                      );
                    })}
                  </ToggleGroup>
                </Field>
              </FieldGroup>
            </form>
          </ResponsiveDialogBody>
          <ResponsiveDialogFooter showCloseButton closeLabel={t.common.cancel}>
            <Button type="submit" form="zalo-label-form" variant="brand" disabled={saving}>
              {saving ? <Spinner data-icon="inline-start" /> : null}
              <span>{t.common.save}</span>
            </Button>
          </ResponsiveDialogFooter>
        </ResponsiveDialogContent>
      </ResponsiveDialog>

      <AlertDialog
        open={deleteTarget !== null}
        onOpenChange={(open) => !open && setDeleteTarget(null)}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t.common.confirmDeleteTitle}</AlertDialogTitle>
            <AlertDialogDescription>{t.common.confirmDeleteDescription}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={deleting}>{t.common.cancel}</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={deleting}
              onClick={() => void confirmDelete()}
            >
              {deleting ? <Spinner data-icon="inline-start" /> : null}
              <span>{t.common.delete}</span>
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}
