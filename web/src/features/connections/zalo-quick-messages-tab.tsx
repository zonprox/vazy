import * as React from "react";
import {
  PencilIcon,
  PlusIcon,
  TrashIcon,
  ZapIcon,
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
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { Textarea } from "@/components/ui/textarea";
import { toast } from "@/components/ui/toast";
import { useI18n } from "@/i18n/context";
import { zaloApi, type ZaloQuickMessageDTO } from "@/lib/api-zalo";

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

  const [loading, setLoading] = React.useState(true);
  const [loadError, setLoadError] = React.useState<string | null>(null);
  const [items, setItems] = React.useState<ZaloQuickMessageDTO[]>([]);

  const [dialogOpen, setDialogOpen] = React.useState(false);
  const [editing, setEditing] = React.useState<ZaloQuickMessageDTO | null>(null);
  const [keyword, setKeyword] = React.useState("");
  const [content, setContent] = React.useState("");
  const [errors, setErrors] = React.useState<{ keyword?: string; content?: string }>({});
  const [saving, setSaving] = React.useState(false);
  const keywordRef = React.useRef<HTMLInputElement | null>(null);
  const contentRef = React.useRef<HTMLTextAreaElement | null>(null);

  const [deleteTarget, setDeleteTarget] = React.useState<ZaloQuickMessageDTO | null>(null);
  const [deleting, setDeleting] = React.useState(false);

  const load = React.useCallback(async () => {
    setLoading(true);
    setLoadError(null);
    try {
      const list = await zaloApi.account.listQuickMessages(accountId);
      setItems(list);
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
    setEditing(null);
    setKeyword("");
    setContent("");
    setErrors({});
    setDialogOpen(true);
  };

  const openEdit = (qm: ZaloQuickMessageDTO) => {
    setEditing(qm);
    setKeyword(qm.keyword);
    setContent(qm.title);
    setErrors({});
    setDialogOpen(true);
  };

  const handleSave = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const cleanKeyword = keyword.trim().replace(/^\/+/, "");
    const cleanTitle = content.trim();
    const nextErrors: { keyword?: string; content?: string } = {};
    if (!cleanKeyword) nextErrors.keyword = t.connections.zaloSettings.keywordLabel;
    if (!cleanTitle) nextErrors.content = t.connections.zaloSettings.contentLabel;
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
    return (
      <div className="flex flex-col gap-3">
        <Skeleton className="h-20 w-full rounded-3xl" />
        <Skeleton className="h-20 w-full rounded-3xl" />
      </div>
    );
  }

  if (loadError) {
    return <LoadErrorAlert message={loadError} onRetry={() => void load()} />;
  }

  return (
    <div className="flex flex-col gap-4">
      <div className="flex justify-end">
        <Button type="button" variant="brand" size="sm" onClick={openCreate}>
          <PlusIcon data-icon="inline-start" aria-hidden="true" />
          <span>{t.connections.zaloSettings.newQuickMsgAction}</span>
        </Button>
      </div>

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
        <ItemGroup className="gap-2.5">
          {items.map((qm) => (
            <Item key={qm.id} role="listitem" variant="muted" size="sm" className="items-start">
              <ItemContent className="min-w-0">
                <ItemTitle>
                  <Badge variant="outline" className="font-mono">
                    /{qm.keyword}
                  </Badge>
                </ItemTitle>
                <ItemDescription className="line-clamp-none whitespace-pre-wrap break-words text-foreground">
                  {qm.title}
                </ItemDescription>
              </ItemContent>
              <ItemActions className="gap-1">
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-sm"
                  aria-label={t.common.edit}
                  onClick={() => openEdit(qm)}
                >
                  <PencilIcon aria-hidden="true" />
                </Button>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-sm"
                  aria-label={t.common.delete}
                  onClick={() => setDeleteTarget(qm)}
                >
                  <TrashIcon aria-hidden="true" />
                </Button>
              </ItemActions>
            </Item>
          ))}
        </ItemGroup>
      )}

      <ResponsiveDialog open={dialogOpen} onOpenChange={setDialogOpen}>
        <ResponsiveDialogContent closeLabel={t.common.close}>
          <ResponsiveDialogHeader>
            <ResponsiveDialogTitle>
              {editing ? t.common.edit : t.connections.zaloSettings.newQuickMsgAction}
            </ResponsiveDialogTitle>
            <ResponsiveDialogDescription>
              {t.connections.zaloSettings.quickMsgDialogDescription}
            </ResponsiveDialogDescription>
          </ResponsiveDialogHeader>
          <ResponsiveDialogBody>
            <form id="zalo-quick-msg-form" onSubmit={(e) => void handleSave(e)} noValidate>
              <FieldGroup>
                <Field data-invalid={errors.keyword ? true : undefined}>
                  <FieldLabel htmlFor="zalo-qm-keyword">
                    {t.connections.zaloSettings.keywordLabel}
                  </FieldLabel>
                  <InputGroup>
                    <InputGroupAddon align="inline-start">
                      <InputGroupText>/</InputGroupText>
                    </InputGroupAddon>
                    <InputGroupInput
                      ref={keywordRef}
                      id="zalo-qm-keyword"
                      required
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
                        if (errors.keyword && e.target.value.trim()) {
                          setErrors((prev) => {
                            const next = { ...prev };
                            delete next.keyword;
                            return next;
                          });
                        }
                      }}
                    />
                  </InputGroup>
                  {errors.keyword ? (
                    <FieldError id="zalo-qm-keyword-error">{errors.keyword}</FieldError>
                  ) : null}
                </Field>

                <Field data-invalid={errors.content ? true : undefined}>
                  <FieldLabel htmlFor="zalo-qm-content">
                    {t.connections.zaloSettings.contentLabel}
                  </FieldLabel>
                  <Textarea
                    ref={contentRef}
                    id="zalo-qm-content"
                    required
                    rows={4}
                    value={content}
                    aria-invalid={Boolean(errors.content)}
                    aria-describedby={errors.content ? "zalo-qm-content-error" : undefined}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={blockImeEnter}
                    onChange={(e) => {
                      setContent(e.target.value);
                      if (errors.content && e.target.value.trim()) {
                        setErrors((prev) => {
                          const next = { ...prev };
                          delete next.content;
                          return next;
                        });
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
            <Button type="submit" form="zalo-quick-msg-form" variant="brand" disabled={saving}>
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
