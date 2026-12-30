import * as React from "react";
import {
  PencilIcon,
  PlusIcon,
  ReplyIcon,
  TrashIcon,
} from "lucide-react";
import { ConfirmAlertDialog } from "@/components/confirm-alert-dialog";
import { ListPagination } from "@/components/list-pagination";
import {
  ResponsiveDialog,
  ResponsiveDialogBody,
  ResponsiveDialogContent,
  ResponsiveDialogDescription,
  ResponsiveDialogFooter,
  ResponsiveDialogHeader,
  ResponsiveDialogTitle,
} from "@/components/responsive-dialog";
import { TimeInput } from "@/components/time-input";
import { Button } from "@/components/ui/button";
import {
  ContextMenu,
  ContextMenuCheckboxItem,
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
  FieldLegend,
  FieldSet,
} from "@/components/ui/field";
import {
  Item,
  ItemActions,
  ItemContent,
  ItemDescription,
  ItemGroup,
  ItemTitle,
} from "@/components/ui/item";
import { Kbd, KbdGroup } from "@/components/ui/kbd";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { toast } from "@/components/ui/toast";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import { useMenuDialogFocusHandoff } from "@/hooks/use-menu-dialog-focus-handoff";
import { interpolate, useI18n } from "@/i18n/context";
import { zaloApi, type ZaloAutoReplyDTO } from "@/lib/api-zalo";
import { SUBMIT_SHORTCUT_KEYS } from "@/lib/shortcuts";

const PAGE_SIZE = 10;

function minutesToTimeInput(val: number): string {
  if (!Number.isFinite(val) || val < 0 || val > 1440) return "00:00";
  const clamped = Math.min(1439, Math.max(0, Math.floor(val)));
  const hh = String(Math.floor(clamped / 60)).padStart(2, "0");
  const mm = String(clamped % 60).padStart(2, "0");
  return `${hh}:${mm}`;
}

function timeInputToMinutes(raw: string, fallback: number): number {
  const m = /^(\d{2}):(\d{2})$/.exec(raw.trim());
  if (!m) return fallback;
  const hh = Number(m[1]);
  const mm = Number(m[2]);
  if (Number.isNaN(hh) || Number.isNaN(mm)) return fallback;
  return Math.min(1439, Math.max(0, hh * 60 + mm));
}

export function ZaloAutoRepliesSection({
  accountId,
  autoReplies,
  onAutoRepliesChange,
  onCompositionEnd,
  blockImeEnter,
}: {
  accountId: string;
  autoReplies: ZaloAutoReplyDTO[];
  onAutoRepliesChange: (updater: (prev: ZaloAutoReplyDTO[]) => ZaloAutoReplyDTO[]) => void;
  onCompositionEnd: React.CompositionEventHandler<HTMLElement>;
  blockImeEnter: (e: React.KeyboardEvent<HTMLElement>) => void;
}) {
  const { t } = useI18n();
  const { onCompositionEnd: onFormCompositionEnd, isImeComposing } = useImeEnterGuard();
  const { runDialogAction, menuFinalFocus } = useMenuDialogFocusHandoff();

  const [page, setPage] = React.useState(1);
  const [dialogOpen, setDialogOpen] = React.useState(false);
  const [editingAr, setEditingAr] = React.useState<ZaloAutoReplyDTO | null>(null);
  const [content, setContent] = React.useState("");
  const [contentTouched, setContentTouched] = React.useState(false);
  const [startTime, setStartTime] = React.useState("00:00");
  const [endTime, setEndTime] = React.useState("23:59");
  const [enabled, setEnabled] = React.useState(true);
  const [errors, setErrors] = React.useState<{ content?: string; timeRange?: string }>({});
  const [saving, setSaving] = React.useState(false);
  const [togglingId, setTogglingId] = React.useState<string | null>(null);
  const [deleteTarget, setDeleteTarget] = React.useState<ZaloAutoReplyDTO | null>(null);
  const [deleting, setDeleting] = React.useState(false);

  const contentRef = React.useRef<HTMLTextAreaElement | null>(null);
  const endTimeRef = React.useRef<HTMLInputElement | null>(null);
  const accountIdRef = React.useRef(accountId);
  React.useLayoutEffect(() => {
    accountIdRef.current = accountId;
  });

  React.useEffect(() => {
    setPage(1);
    setDialogOpen(false);
    setDeleteTarget(null);
  }, [accountId]);

  const totalPages = Math.max(1, Math.ceil(autoReplies.length / PAGE_SIZE));
  const safePage = Math.min(page, totalPages);

  React.useEffect(() => {
    if (page > totalPages) {
      setPage(totalPages);
    }
  }, [page, totalPages]);

  const paginatedAutoReplies = React.useMemo(() => {
    const start = (safePage - 1) * PAGE_SIZE;
    return autoReplies.slice(start, start + PAGE_SIZE);
  }, [autoReplies, safePage]);

  const openCreate = () => {
    setEditingAr(null);
    setContent("");
    setContentTouched(false);
    setStartTime("00:00");
    setEndTime("23:59");
    setEnabled(true);
    setErrors({});
    setDialogOpen(true);
  };

  const openEdit = (ar: ZaloAutoReplyDTO) => {
    setEditingAr(ar);
    setContent(ar.content);
    setContentTouched(false);
    setStartTime(minutesToTimeInput(ar.start_time));
    setEndTime(minutesToTimeInput(ar.end_time));
    setEnabled(ar.enabled);
    setErrors({});
    setDialogOpen(true);
  };

  const handleSave = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const targetAccountId = accountId;
    const trimmedContent = content.trim();
    const startMin = timeInputToMinutes(startTime, 0);
    const endMin = timeInputToMinutes(endTime, 1439);
    const nextErrors: { content?: string; timeRange?: string } = {};
    if (!trimmedContent) {
      nextErrors.content = t.common.fieldRequired;
    }
    if (startMin >= endMin) {
      nextErrors.timeRange = t.connections.zaloSettings.invalidTimeRange;
    }
    if (Object.keys(nextErrors).length > 0) {
      setErrors(nextErrors);
      if (nextErrors.content) contentRef.current?.focus();
      else if (nextErrors.timeRange) endTimeRef.current?.focus();
      return;
    }

    setErrors({});
    setSaving(true);
    try {
      if (editingAr) {
        const res = await zaloApi.account.updateAutoReply(targetAccountId, editingAr.id, {
          content: trimmedContent,
          start_time: startMin,
          end_time: endMin,
          scope: editingAr.scope,
          uids: editingAr.uids,
          enabled,
        });
        if (accountIdRef.current !== targetAccountId) return;
        onAutoRepliesChange((prev) =>
          prev.map((item) => (item.id === editingAr.id ? res.auto_reply : item)),
        );
      } else {
        const res = await zaloApi.account.createAutoReply(targetAccountId, {
          content: trimmedContent,
          start_time: startMin,
          end_time: endMin,
          scope: 0,
          enabled,
        });
        if (accountIdRef.current !== targetAccountId) return;
        onAutoRepliesChange((prev) => [...prev, res.auto_reply]);
      }
      setDialogOpen(false);
      toast.add({ title: t.connections.accountUpdatedToast, type: "success" });
    } catch (err) {
      if (accountIdRef.current !== targetAccountId) return;
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      if (accountIdRef.current === targetAccountId) {
        setSaving(false);
      }
    }
  };

  const handleToggle = async (ar: ZaloAutoReplyDTO, nextEnabled: boolean) => {
    setTogglingId(ar.id);
    try {
      const res = await zaloApi.account.updateAutoReply(accountId, ar.id, {
        content: ar.content,
        start_time: ar.start_time,
        end_time: ar.end_time,
        scope: ar.scope,
        uids: ar.uids,
        enabled: nextEnabled,
      });
      onAutoRepliesChange((prev) =>
        prev.map((item) => (item.id === ar.id ? res.auto_reply : item)),
      );
      toast.add({ title: t.connections.accountUpdatedToast, type: "success" });
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setTogglingId(null);
    }
  };

  const confirmDelete = async () => {
    if (!deleteTarget) return;
    setDeleting(true);
    try {
      await zaloApi.account.deleteAutoReply(accountId, deleteTarget.id);
      onAutoRepliesChange((prev) => prev.filter((item) => item.id !== deleteTarget.id));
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

  return (
    <div className="flex flex-col gap-3">
      {autoReplies.length > 0 ? (
        <div className="flex justify-end">
          <Button type="button" variant="outline" size="sm" onClick={openCreate}>
            <PlusIcon data-icon="inline-start" aria-hidden="true" />
            <span>{t.connections.zaloSettings.addAutoReplyAction}</span>
          </Button>
        </div>
      ) : null}

      {autoReplies.length > 0 ? (
        <div className="flex flex-col gap-3">
          <ItemGroup className="gap-2">
            {paginatedAutoReplies.map((ar) => {
              const ruleLabel = ar.content.slice(0, 48);
              return (
                <ContextMenu key={ar.id}>
                  <ContextMenuTrigger
                    className="select-text"
                    render={<Item variant="muted" size="sm" className="items-start" />}
                  >
                  <ItemContent className="min-w-0">
                    <ItemTitle className="line-clamp-none whitespace-pre-wrap wrap-break-word font-normal">
                      {ar.content}
                    </ItemTitle>
                    <ItemDescription className="tabular-nums">
                      {minutesToTimeInput(ar.start_time)} – {minutesToTimeInput(ar.end_time)}
                    </ItemDescription>
                  </ItemContent>
                  <ItemActions>
                    <Switch
                      size="sm"
                      checked={ar.enabled}
                      disabled={togglingId === ar.id}
                      aria-label={`${t.connections.zaloSettings.autoReplyEnabledLabel} — ${ruleLabel}`}
                      onCheckedChange={(checked) => void handleToggle(ar, checked)}
                    />
                    <Tooltip>
                      <TooltipTrigger
                        render={
                          <Button
                            type="button"
                            variant="ghost"
                            size="icon-sm"
                            aria-label={interpolate(t.common.editItemAria, { name: ruleLabel })}
                            onClick={() => openEdit(ar)}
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
                            aria-label={interpolate(t.common.deleteItemAria, { name: ruleLabel })}
                            onClick={() => setDeleteTarget(ar)}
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
                      <ContextMenuLabel className="truncate">{ruleLabel}</ContextMenuLabel>
                    </ContextMenuGroup>
                    <ContextMenuSeparator />
                    <ContextMenuGroup>
                      <ContextMenuCheckboxItem
                        checked={ar.enabled}
                        disabled={togglingId === ar.id}
                        onCheckedChange={(checked) => void handleToggle(ar, checked)}
                      >
                        {t.connections.zaloSettings.autoReplyEnabledLabel}
                      </ContextMenuCheckboxItem>
                      <ContextMenuItem onClick={() => runDialogAction(() => openEdit(ar))}>
                        <PencilIcon aria-hidden="true" />
                        <span>{t.common.edit}</span>
                      </ContextMenuItem>
                    </ContextMenuGroup>
                    <ContextMenuSeparator />
                    <ContextMenuGroup>
                      <ContextMenuItem
                        variant="destructive"
                        onClick={() => runDialogAction(() => setDeleteTarget(ar))}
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
            totalItems={autoReplies.length}
            onPageChange={setPage}
          />
        </div>
      ) : (
        <Empty size="sm">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <ReplyIcon aria-hidden="true" />
            </EmptyMedia>
            <EmptyTitle>
              {t.connections.zaloSettings.noAutoRepliesTitle}
            </EmptyTitle>
            <EmptyDescription>
              {t.connections.zaloSettings.noAutoRepliesDescription}
            </EmptyDescription>
          </EmptyHeader>
          <EmptyContent>
            <Button type="button" variant="outline" size="sm" onClick={openCreate}>
              <PlusIcon data-icon="inline-start" aria-hidden="true" />
              <span>{t.connections.zaloSettings.addAutoReplyAction}</span>
            </Button>
          </EmptyContent>
        </Empty>
      )}

      <ResponsiveDialog open={dialogOpen} busy={saving} onOpenChange={setDialogOpen}>
        <ResponsiveDialogContent initialFocus={contentRef}>
          <ResponsiveDialogHeader>
            <ResponsiveDialogTitle>
              {editingAr ? t.common.edit : t.connections.zaloSettings.addAutoReplyAction}
            </ResponsiveDialogTitle>
            <ResponsiveDialogDescription>
              {t.connections.zaloSettings.autoReplyDialogDescription}
            </ResponsiveDialogDescription>
          </ResponsiveDialogHeader>
          <ResponsiveDialogBody>
            <form
              id="zalo-ar-form"
              onCompositionEnd={onFormCompositionEnd}
              onKeyDown={(e) => {
                if (e.key === "Enter" && (e.metaKey || e.ctrlKey) && !isImeComposing(e) && !saving) {
                  e.preventDefault();
                  e.currentTarget.requestSubmit();
                }
              }}
              onSubmit={(e) => void handleSave(e)}
              noValidate
            >
              <FieldGroup>
                <Field
                  data-invalid={errors.content ? true : undefined}
                  data-disabled={saving || undefined}
                >
                  <FieldLabel htmlFor="zalo-ar-content">
                    {t.connections.zaloSettings.autoReplyContentLabel}
                  </FieldLabel>
                  <Textarea
                    ref={contentRef}
                    id="zalo-ar-content"
                    required
                    disabled={saving}
                    rows={4}
                    value={content}
                    aria-invalid={Boolean(errors.content)}
                    aria-describedby={errors.content ? "zalo-ar-content-error" : undefined}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={blockImeEnter}
                    onChange={(e) => {
                      setContent(e.target.value);
                      setContentTouched(true);
                      if (errors.content && e.target.value.trim()) {
                        setErrors((prev) => {
                          const next = { ...prev };
                          delete next.content;
                          return next;
                        });
                      }
                    }}
                    onBlur={() => {
                      if (contentTouched && !content.trim()) {
                        setErrors((prev) => ({ ...prev, content: t.common.fieldRequired }));
                      }
                    }}
                  />
                  {errors.content ? (
                    <FieldError id="zalo-ar-content-error">{errors.content}</FieldError>
                  ) : null}
                </Field>

                <FieldSet className="gap-3">
                  <FieldLegend variant="label">
                    {t.connections.zaloSettings.scheduleTimeLegend}
                  </FieldLegend>
                  <FieldGroup className="grid grid-cols-2 gap-3">
                    <Field
                      data-invalid={errors.timeRange ? true : undefined}
                      data-disabled={saving || undefined}
                    >
                      <FieldLabel htmlFor="zalo-ar-start">{t.common.startTime}</FieldLabel>
                      <TimeInput
                        id="zalo-ar-start"
                        disabled={saving}
                        value={startTime}
                        aria-invalid={Boolean(errors.timeRange)}
                        aria-describedby={errors.timeRange ? "zalo-ar-time-error" : undefined}
                        onChange={(e) => {
                          const nextStart = e.target.value;
                          setStartTime(nextStart);
                          if (
                            errors.timeRange &&
                            timeInputToMinutes(nextStart, 0) <= timeInputToMinutes(endTime, 1439)
                          ) {
                            setErrors((prev) => {
                              const next = { ...prev };
                              delete next.timeRange;
                              return next;
                            });
                          }
                        }}
                      />
                    </Field>
                    <Field
                      data-invalid={errors.timeRange ? true : undefined}
                      data-disabled={saving || undefined}
                    >
                      <FieldLabel htmlFor="zalo-ar-end">{t.common.endTime}</FieldLabel>
                      <TimeInput
                        ref={endTimeRef}
                        id="zalo-ar-end"
                        disabled={saving}
                        value={endTime}
                        aria-invalid={Boolean(errors.timeRange)}
                        aria-describedby={errors.timeRange ? "zalo-ar-time-error" : undefined}
                        onChange={(e) => {
                          const nextEnd = e.target.value;
                          setEndTime(nextEnd);
                          if (
                            errors.timeRange &&
                            timeInputToMinutes(startTime, 0) <= timeInputToMinutes(nextEnd, 1439)
                          ) {
                            setErrors((prev) => {
                              const next = { ...prev };
                              delete next.timeRange;
                              return next;
                            });
                          }
                        }}
                      />
                    </Field>
                  </FieldGroup>
                  {errors.timeRange ? (
                    <FieldError id="zalo-ar-time-error">{errors.timeRange}</FieldError>
                  ) : null}
                </FieldSet>

                <Field
                  orientation="horizontal"
                  data-disabled={saving || undefined}
                  className="items-center justify-between"
                >
                  <FieldLabel htmlFor="zalo-ar-enabled">
                    {t.connections.zaloSettings.autoReplyEnabledLabel}
                  </FieldLabel>
                  <Switch
                    id="zalo-ar-enabled"
                    disabled={saving}
                    checked={enabled}
                    onCheckedChange={setEnabled}
                  />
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
            <Button type="submit" form="zalo-ar-form" variant="brand" disabled={saving}>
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
                name: deleteTarget.content.slice(0, 48),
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
