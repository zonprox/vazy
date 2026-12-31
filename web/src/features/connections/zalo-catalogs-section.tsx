import * as React from "react";
import {
  FolderIcon,
  PencilIcon,
  PlusIcon,
  SparklesIcon,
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
import { Input } from "@/components/ui/input";
import {
  Item,
  ItemActions,
  ItemContent,
  ItemGroup,
  ItemTitle,
} from "@/components/ui/item";
import { Kbd, KbdGroup } from "@/components/ui/kbd";
import { Spinner } from "@/components/ui/spinner";
import { toast } from "@/components/ui/toast";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import { useMenuDialogFocusHandoff } from "@/hooks/use-menu-dialog-focus-handoff";
import { interpolate, useI18n } from "@/i18n/context";
import { formatNumber } from "@/i18n/formatters";
import { zaloApi, type ZaloCatalogDTO } from "@/lib/api-zalo";
import { SUBMIT_SHORTCUT_KEYS } from "@/lib/shortcuts";

const PAGE_SIZE = 10;

export function ZaloCatalogsSection({
  accountId,
  catalogs,
  onCatalogsChange,
  onCatalogDeleted,
  onActivateCatalogs,
  activatingCatalogs = false,
  onCompositionEnd,
  blockImeEnter,
}: {
  accountId: string;
  catalogs: ZaloCatalogDTO[];
  onCatalogsChange: (updater: (prev: ZaloCatalogDTO[]) => ZaloCatalogDTO[]) => void;
  onCatalogDeleted: (catalogId: string) => void;
  onActivateCatalogs?: (() => Promise<void>) | undefined;
  activatingCatalogs?: boolean | undefined;
  onCompositionEnd: React.CompositionEventHandler<HTMLElement>;
  blockImeEnter: (e: React.KeyboardEvent<HTMLElement>) => void;
}) {
  const { locale, t } = useI18n();
  const { onCompositionEnd: onFormCompositionEnd, isImeComposing } = useImeEnterGuard();
  const { runDialogAction, menuFinalFocus } = useMenuDialogFocusHandoff();

  const [page, setPage] = React.useState(1);
  const [dialogOpen, setDialogOpen] = React.useState(false);
  const [editingCatalog, setEditingCatalog] = React.useState<ZaloCatalogDTO | null>(null);
  const [catalogName, setCatalogName] = React.useState("");
  const [catalogTouched, setCatalogTouched] = React.useState(false);
  const [catalogError, setCatalogError] = React.useState<string | null>(null);
  const [saving, setSaving] = React.useState(false);
  const [deleteTarget, setDeleteTarget] = React.useState<ZaloCatalogDTO | null>(null);
  const [deleting, setDeleting] = React.useState(false);

  const catalogNameRef = React.useRef<HTMLInputElement | null>(null);
  const accountIdRef = React.useRef(accountId);
  React.useLayoutEffect(() => {
    accountIdRef.current = accountId;
  });

  React.useEffect(() => {
    setPage(1);
    setDialogOpen(false);
    setDeleteTarget(null);
  }, [accountId]);

  const totalPages = Math.max(1, Math.ceil(catalogs.length / PAGE_SIZE));
  const safePage = Math.min(page, totalPages);

  React.useEffect(() => {
    if (page > totalPages) {
      setPage(totalPages);
    }
  }, [page, totalPages]);

  const paginatedCatalogs = React.useMemo(() => {
    const start = (safePage - 1) * PAGE_SIZE;
    return catalogs.slice(start, start + PAGE_SIZE);
  }, [catalogs, safePage]);

  const openCreate = () => {
    setEditingCatalog(null);
    setCatalogName("");
    setCatalogTouched(false);
    setCatalogError(null);
    setDialogOpen(true);
  };

  const openEdit = (cat: ZaloCatalogDTO) => {
    setEditingCatalog(cat);
    setCatalogName(cat.name);
    setCatalogTouched(false);
    setCatalogError(null);
    setDialogOpen(true);
  };

  const handleSave = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const targetAccountId = accountId;
    const name = catalogName.trim();
    if (!name) {
      setCatalogError(t.common.fieldRequired);
      catalogNameRef.current?.focus();
      return;
    }
    setCatalogError(null);
    setSaving(true);
    try {
      if (editingCatalog) {
        const res = await zaloApi.account.updateCatalog(targetAccountId, editingCatalog.id, name);
        if (accountIdRef.current !== targetAccountId) return;
        const updated: ZaloCatalogDTO = {
          ...res.catalog,
          total_products: editingCatalog.total_products,
        };
        onCatalogsChange((prev) =>
          prev.map((c) => (c.id === editingCatalog.id ? updated : c)),
        );
      } else {
        const res = await zaloApi.account.createCatalog(targetAccountId, name);
        if (accountIdRef.current !== targetAccountId) return;
        onCatalogsChange((prev) => [...prev, res.catalog]);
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

  const confirmDelete = async () => {
    if (!deleteTarget) return;
    setDeleting(true);
    try {
      await zaloApi.account.deleteCatalog(accountId, deleteTarget.id);
      onCatalogDeleted(deleteTarget.id);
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
      {catalogs.length > 0 ? (
        <div className="flex justify-end">
          <Button type="button" variant="outline" size="sm" onClick={openCreate}>
            <PlusIcon data-icon="inline-start" aria-hidden="true" />
            <span>{t.connections.zaloSettings.newCatalogAction}</span>
          </Button>
        </div>
      ) : null}

      {catalogs.length > 0 ? (
        <div className="flex flex-col gap-3">
          <ItemGroup className="gap-2">
            {paginatedCatalogs.map((cat) => (
              <ContextMenu key={cat.id}>
                <ContextMenuTrigger
                  className="select-text"
                  render={<Item variant="muted" size="sm" />}
                >
                <ItemContent className="min-w-0">
                  <ItemTitle>
                    <span className="truncate">{cat.name}</span>
                    <Badge variant="outline" className="tabular-nums">
                      {formatNumber(cat.total_products, locale)}
                    </Badge>
                  </ItemTitle>
                </ItemContent>
                <ItemActions>
                  <Tooltip>
                    <TooltipTrigger
                      render={
                        <Button
                          type="button"
                          variant="ghost"
                          size="icon-sm"
                          aria-label={interpolate(t.common.editItemAria, { name: cat.name })}
                          onClick={() => openEdit(cat)}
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
                          aria-label={interpolate(t.common.deleteItemAria, { name: cat.name })}
                          onClick={() => setDeleteTarget(cat)}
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
                    <ContextMenuLabel className="truncate">{cat.name}</ContextMenuLabel>
                  </ContextMenuGroup>
                  <ContextMenuSeparator />
                  <ContextMenuGroup>
                    <ContextMenuItem onClick={() => runDialogAction(() => openEdit(cat))}>
                      <PencilIcon aria-hidden="true" />
                      <span>{t.common.edit}</span>
                    </ContextMenuItem>
                  </ContextMenuGroup>
                  <ContextMenuSeparator />
                  <ContextMenuGroup>
                    <ContextMenuItem
                      variant="destructive"
                      onClick={() => runDialogAction(() => setDeleteTarget(cat))}
                    >
                      <TrashIcon aria-hidden="true" />
                      <span>{t.common.delete}</span>
                    </ContextMenuItem>
                  </ContextMenuGroup>
                </ContextMenuContent>
              </ContextMenu>
            ))}
          </ItemGroup>
          <ListPagination
            page={safePage}
            pageSize={PAGE_SIZE}
            totalItems={catalogs.length}
            onPageChange={setPage}
          />
        </div>
      ) : (
        <Empty size="sm">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <FolderIcon aria-hidden="true" />
            </EmptyMedia>
            <EmptyTitle>
              {t.connections.zaloSettings.noCatalogsTitle}
            </EmptyTitle>
            <EmptyDescription>
              {t.connections.zaloSettings.noCatalogsDescription}
            </EmptyDescription>
          </EmptyHeader>
          <EmptyContent className="flex-row flex-wrap justify-center gap-2">
            <Button type="button" variant="outline" size="sm" onClick={openCreate}>
              <PlusIcon data-icon="inline-start" aria-hidden="true" />
              <span>{t.connections.zaloSettings.newCatalogAction}</span>
            </Button>
            {onActivateCatalogs ? (
              <Button
                type="button"
                variant="outline"
                size="sm"
                disabled={activatingCatalogs}
                onClick={() => void onActivateCatalogs()}
              >
                {activatingCatalogs ? (
                  <Spinner data-icon="inline-start" />
                ) : (
                  <SparklesIcon data-icon="inline-start" aria-hidden="true" />
                )}
                <span>{t.connections.zaloSettings.activateCatalogsAction}</span>
              </Button>
            ) : null}
          </EmptyContent>
        </Empty>
      )}

      <ResponsiveDialog open={dialogOpen} busy={saving} onOpenChange={setDialogOpen}>
        <ResponsiveDialogContent initialFocus={catalogNameRef}>
          <ResponsiveDialogHeader>
            <ResponsiveDialogTitle>
              {editingCatalog ? t.common.edit : t.connections.zaloSettings.newCatalogAction}
            </ResponsiveDialogTitle>
            <ResponsiveDialogDescription>
              {t.connections.zaloSettings.catalogDialogDescription}
            </ResponsiveDialogDescription>
          </ResponsiveDialogHeader>
          <ResponsiveDialogBody>
            <form
              id="zalo-catalog-form"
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
                  data-invalid={catalogError ? true : undefined}
                  data-disabled={saving || undefined}
                >
                  <FieldLabel htmlFor="zalo-catalog-name">
                    {t.connections.zaloSettings.catalogNameLabel}
                  </FieldLabel>
                  <Input
                    ref={catalogNameRef}
                    id="zalo-catalog-name"
                    required
                    disabled={saving}
                    value={catalogName}
                    aria-invalid={Boolean(catalogError)}
                    aria-describedby={catalogError ? "zalo-catalog-name-error" : undefined}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={blockImeEnter}
                    onChange={(e) => {
                      setCatalogName(e.target.value);
                      setCatalogTouched(true);
                      if (catalogError && e.target.value.trim()) setCatalogError(null);
                    }}
                    onBlur={() => {
                      if (catalogTouched && !catalogName.trim()) setCatalogError(t.common.fieldRequired);
                    }}
                  />
                  {catalogError ? (
                    <FieldError id="zalo-catalog-name-error">{catalogError}</FieldError>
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
            <Button
              type="submit"
              form="zalo-catalog-form"
              variant="brand"
              disabled={saving}
            >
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
                name: deleteTarget.name,
              })
            : t.common.confirmDeleteTitle
        }
        description={t.connections.zaloSettings.deleteCatalogWarning}
        confirmIcon={<TrashIcon data-icon="inline-start" aria-hidden="true" />}
        busy={deleting}
        onConfirm={confirmDelete}
      />
    </div>
  );
}
