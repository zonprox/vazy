import * as React from "react";
import {
  CopyIcon,
  PencilIcon,
  PlusIcon,
  TrashIcon,
  ZapIcon,
} from "lucide-react";
import { ConfirmAlertDialog } from "@/components/confirm-alert-dialog";
import { CopyButton, useCopyToClipboard } from "@/components/copy-button";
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
import { Field, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
import {
  InputGroup,
  InputGroupAddon,
  InputGroupInput,
  InputGroupText,
} from "@/components/ui/input-group";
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
import { Textarea } from "@/components/ui/textarea";
import { toast } from "@/components/ui/toast";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import { interpolate, useI18n } from "@/i18n/context";
import { useMenuDialogFocusHandoff } from "@/hooks/use-menu-dialog-focus-handoff";
import { zaloApi, type ZaloQuickMessageDTO } from "@/lib/api-zalo";
import { SUBMIT_SHORTCUT_KEYS } from "@/lib/shortcuts";

const PAGE_SIZE = 16;

export function ZaloQuickMessagesTab({
  accountId,
  onCompositionEnd,
  blockImeEnter,
}: {
  accountId: string;
  onCompositionEnd: React.CompositionEventHandler<HTMLElement>;
  blockImeEnter: (e: React.KeyboardEvent<HTMLElement>) => void;
}) {
  const { t } = useI18n();
  const { onCompositionEnd: onFormCompositionEnd, isImeComposing } = useImeEnterGuard();
  const { runDialogAction, menuFinalFocus } = useMenuDialogFocusHandoff();
  const { copy } = useCopyToClipboard();

  const [loading, setLoading] = React.useState(true);
  const [loadError, setLoadError] = React.useState<string | null>(null);
  const [items, setItems] = React.useState<ZaloQuickMessageDTO[]>([]);
  const [page, setPage] = React.useState(1);

  const [dialogOpen, setDialogOpen] = React.useState(false);
  const [editing, setEditing] = React.useState<ZaloQuickMessageDTO | null>(null);
  const [keyword, setKeyword] = React.useState("");
  const [content, setContent] = React.useState("");
  const [touched, setTouched] = React.useState<{ keyword?: boolean; content?: boolean }>({});
  const [errors, setErrors] = React.useState<{ keyword?: string; content?: string }>({});
  const [saving, setSaving] = React.useState(false);
  const keywordRef = React.useRef<HTMLInputElement | null>(null);
  const contentRef = React.useRef<HTMLTextAreaElement | null>(null);
  const reqIdRef = React.useRef(0);

  const [deleteTarget, setDeleteTarget] = React.useState<ZaloQuickMessageDTO | null>(null);
  const [deleting, setDeleting] = React.useState(false);

  const load = React.useCallback(async () => {
    const reqId = ++reqIdRef.current;
    setLoading(true);
    setLoadError(null);
    try {
      const list = await zaloApi.account.listQuickMessages(accountId);
      if (reqIdRef.current !== reqId) return;
      setItems(list);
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

  const totalPages = Math.max(1, Math.ceil(items.length / PAGE_SIZE));
  const safePage = Math.min(page, totalPages);

  React.useEffect(() => {
    if (page > totalPages) {
      setPage(totalPages);
    }
  }, [page, totalPages]);

  const paginatedItems = React.useMemo(() => {
    const start = (safePage - 1) * PAGE_SIZE;
    return items.slice(start, start + PAGE_SIZE);
  }, [items, safePage]);

  const openCreate = () => {
    setEditing(null);
    setKeyword("");
    setContent("");
    setTouched({});
    setErrors({});
    setDialogOpen(true);
  };

  const openEdit = (qm: ZaloQuickMessageDTO) => {
    setEditing(qm);
    setKeyword(qm.keyword);
    setContent(qm.title);
    setTouched({});
    setErrors({});
    setDialogOpen(true);
  };

  const handleSave = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const cleanKeyword = keyword.trim().replace(/^\/+/, "");
    const cleanTitle = content.trim();
    const nextErrors: { keyword?: string; content?: string } = {};
    if (!cleanKeyword) nextErrors.keyword = t.common.fieldRequired;
    if (!cleanTitle) nextErrors.content = t.common.fieldRequired;
    if (Object.keys(nextErrors).length > 0) {
      setErrors(nextErrors);
      if (nextErrors.keyword) keywordRef.current?.focus();
      else if (nextErrors.content) contentRef.current?.focus();
      return;
    }
    setErrors({});

    setSaving(true);
    try {
      if (editing) {
        const res = await zaloApi.account.updateQuickMessage(accountId, editing.id, {
          keyword: cleanKeyword,
          title: cleanTitle,
          ...(editing.media ? { media: editing.media } : {}),
        });
        setItems((prev) =>
          prev.map((item) => (item.id === editing.id ? res.quick_message : item)),
        );
      } else {
        const res = await zaloApi.account.createQuickMessage(accountId, {
          keyword: cleanKeyword,
          title: cleanTitle,
        });
        setItems((prev) => [...prev, res.quick_message]);
      }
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
      await zaloApi.account.deleteQuickMessage(accountId, deleteTarget.id);
      setItems((prev) => prev.filter((item) => item.id !== deleteTarget.id));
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
      {items.length > 0 ? (
        <div className="flex justify-end">
          <Button type="button" variant="brand" size="sm" onClick={openCreate}>
            <PlusIcon data-icon="inline-start" aria-hidden="true" />
            <span>{t.connections.zaloSettings.newQuickMsgAction}</span>
          </Button>
        </div>
      ) : null}

      {items.length === 0 ? (
        <Empty>
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <ZapIcon aria-hidden="true" />
            </EmptyMedia>
            <EmptyTitle>{t.connections.zaloSettings.noQuickMsgTitle}</EmptyTitle>
            <EmptyDescription>{t.connections.zaloSettings.noQuickMsgDescription}</EmptyDescription>
          </EmptyHeader>
          <EmptyContent>
            <Button type="button" variant="brand" size="sm" onClick={openCreate}>
              <PlusIcon data-icon="inline-start" aria-hidden="true" />
              <span>{t.connections.zaloSettings.newQuickMsgAction}</span>
            </Button>
          </EmptyContent>
        </Empty>
      ) : (
        <div className="flex flex-col gap-4">
          <ItemGroup className="gap-2.5">
            {paginatedItems.map((qm) => {
              const hasMedia = Boolean(qm.media && Object.keys(qm.media).length > 0);
              const shortcutLabel = `/${qm.keyword}`;
              return (
                <ContextMenu key={qm.id}>
                  <ContextMenuTrigger
                    className="select-text"
                    render={<Item variant="muted" size="sm" className="items-start" />}
                  >
                  <ItemContent className="min-w-0">
                    <ItemTitle>
                      <Badge variant="outline" className="font-mono">
                        {shortcutLabel}
                      </Badge>
                      {hasMedia ? (
                        <Badge variant="secondary">{t.connections.zaloSettings.hasMediaBadge}</Badge>
                      ) : null}
                    </ItemTitle>
                    <ItemDescription className="line-clamp-none whitespace-pre-wrap wrap-break-word text-foreground">
                      {qm.title}
                    </ItemDescription>
                  </ItemContent>
                  <ItemActions className="gap-1">
                    <CopyButton value={qm.title} label={t.common.copy} size="icon-sm" />
                    <Tooltip>
                      <TooltipTrigger
                        render={
                          <Button
                            type="button"
                            variant="ghost"
                            size="icon-sm"
                            aria-label={interpolate(t.common.editItemAria, { name: shortcutLabel })}
                            onClick={() => openEdit(qm)}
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
                            aria-label={interpolate(t.common.deleteItemAria, { name: shortcutLabel })}
                            onClick={() => setDeleteTarget(qm)}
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
                      <ContextMenuLabel className="truncate font-mono">
                        {shortcutLabel}
                      </ContextMenuLabel>
                    </ContextMenuGroup>
                    <ContextMenuSeparator />
                    <ContextMenuGroup>
                      <ContextMenuItem onClick={() => void copy(qm.title)}>
                        <CopyIcon aria-hidden="true" />
                        <span>{t.common.copy}</span>
                      </ContextMenuItem>
                      <ContextMenuItem onClick={() => runDialogAction(() => openEdit(qm))}>
                        <PencilIcon aria-hidden="true" />
                        <span>{t.common.edit}</span>
                      </ContextMenuItem>
                    </ContextMenuGroup>
                    <ContextMenuSeparator />
                    <ContextMenuGroup>
                      <ContextMenuItem
                        variant="destructive"
                        onClick={() => runDialogAction(() => setDeleteTarget(qm))}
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
            totalItems={items.length}
            onPageChange={setPage}
          />
        </div>
      )}

      <ResponsiveDialog open={dialogOpen} busy={saving} onOpenChange={setDialogOpen}>
        <ResponsiveDialogContent initialFocus={keywordRef}>
          <ResponsiveDialogHeader>
            <ResponsiveDialogTitle>
              {editing ? t.common.edit : t.connections.zaloSettings.newQuickMsgAction}
            </ResponsiveDialogTitle>
            <ResponsiveDialogDescription>
              {t.connections.zaloSettings.quickMsgDialogDescription}
            </ResponsiveDialogDescription>
          </ResponsiveDialogHeader>
          <ResponsiveDialogBody>
            <form
              id="zalo-quick-msg-form"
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
                  data-invalid={errors.keyword ? true : undefined}
                  data-disabled={saving || undefined}
                >
                  <FieldLabel htmlFor="zalo-qm-keyword">
                    {t.connections.zaloSettings.keywordLabel}
                  </FieldLabel>
                  <InputGroup data-disabled={saving ? "true" : undefined}>
                    <InputGroupAddon align="inline-start">
                      <InputGroupText>/</InputGroupText>
                    </InputGroupAddon>
                    <InputGroupInput
                      ref={keywordRef}
                      id="zalo-qm-keyword"
                      required
                      disabled={saving}
                      autoCorrect="off"
                      autoCapitalize="none"
                      spellCheck={false}
                      placeholder={t.connections.zaloSettings.keywordPlaceholder}
                      value={keyword}
                      aria-invalid={Boolean(errors.keyword)}
                      aria-describedby={errors.keyword ? "zalo-qm-keyword-error" : undefined}
                      onCompositionEnd={onCompositionEnd}
                      onKeyDown={blockImeEnter}
                      onChange={(e) => {
                        setKeyword(e.target.value);
                        setTouched((prev) => (prev.keyword ? prev : { ...prev, keyword: true }));
                        if (errors.keyword && e.target.value.trim().replace(/^\/+/, "")) {
                          setErrors((prev) => {
                            const next = { ...prev };
                            delete next.keyword;
                            return next;
                          });
                        }
                      }}
                      onBlur={() => {
                        if (touched.keyword && !keyword.trim().replace(/^\/+/, "")) {
                          setErrors((prev) => ({ ...prev, keyword: t.common.fieldRequired }));
                        }
                      }}
                    />
                  </InputGroup>
                  {errors.keyword ? (
                    <FieldError id="zalo-qm-keyword-error">{errors.keyword}</FieldError>
                  ) : null}
                </Field>

                <Field
                  data-invalid={errors.content ? true : undefined}
                  data-disabled={saving || undefined}
                >
                  <FieldLabel htmlFor="zalo-qm-content">
                    {t.connections.zaloSettings.contentLabel}
                  </FieldLabel>
                  <Textarea
                    ref={contentRef}
                    id="zalo-qm-content"
                    required
                    disabled={saving}
                    rows={4}
                    value={content}
                    aria-invalid={Boolean(errors.content)}
                    aria-describedby={errors.content ? "zalo-qm-content-error" : undefined}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={blockImeEnter}
                    onChange={(e) => {
                      setContent(e.target.value);
                      setTouched((prev) => (prev.content ? prev : { ...prev, content: true }));
                      if (errors.content && e.target.value.trim()) {
                        setErrors((prev) => {
                          const next = { ...prev };
                          delete next.content;
                          return next;
                        });
                      }
                    }}
                    onBlur={() => {
                      if (touched.content && !content.trim()) {
                        setErrors((prev) => ({ ...prev, content: t.common.fieldRequired }));
                      }
                    }}
                  />
                  {errors.content ? (
                    <FieldError id="zalo-qm-content-error">{errors.content}</FieldError>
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
            <Button type="submit" form="zalo-quick-msg-form" variant="brand" disabled={saving}>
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
                name: `/${deleteTarget.keyword}`,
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
