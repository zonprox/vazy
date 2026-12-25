import * as React from "react";
import {
  ImagePlusIcon,
  PackageIcon,
  PencilIcon,
  PlusIcon,
  TrashIcon,
  XIcon,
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
import {
  Attachment,
  AttachmentAction,
  AttachmentActions,
  AttachmentGroup,
  AttachmentMedia,
} from "@/components/ui/attachment";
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
import {
  Item,
  ItemActions,
  ItemContent,
  ItemDescription,
  ItemGroup,
  ItemMedia,
  ItemTitle,
} from "@/components/ui/item";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import { Textarea } from "@/components/ui/textarea";
import { toast } from "@/components/ui/toast";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { interpolate, useI18n } from "@/i18n/context";
import {
  zaloApi,
  type ZaloCatalogDTO,
  type ZaloProductDTO,
} from "@/lib/api-zalo";
import { sanitizeImageSrc } from "@/lib/media-url";

const PAGE_SIZE = 10;
const MAX_IMAGE_BYTES = 5 * 1024 * 1024;
const ALLOWED_IMAGE_MIME = new Set(["image/jpeg", "image/png", "image/webp"]);

export function ZaloProductsSection({
  accountId,
  catalogs,
  products,
  onProductCreated,
  onProductUpdated,
  onProductDeleted,
  onCompositionEnd,
  blockImeEnter,
}: {
  accountId: string;
  catalogs: ZaloCatalogDTO[];
  products: ZaloProductDTO[];
  onProductCreated: (product: ZaloProductDTO) => void;
  onProductUpdated: (previousCatalogId: string, product: ZaloProductDTO) => void;
  onProductDeleted: (product: ZaloProductDTO) => void;
  onCompositionEnd: React.CompositionEventHandler<HTMLElement>;
  blockImeEnter: (e: React.KeyboardEvent<HTMLElement>) => void;
}) {
  const { t } = useI18n();

  const [page, setPage] = React.useState(1);
  const [dialogOpen, setDialogOpen] = React.useState(false);
  const [editingProduct, setEditingProduct] = React.useState<ZaloProductDTO | null>(null);
  const [prodCatalogId, setProdCatalogId] = React.useState<string | null>(null);
  const [prodName, setProdName] = React.useState("");
  const [prodPrice, setProdPrice] = React.useState("");
  const [prodDesc, setProdDesc] = React.useState("");
  const [prodPhotos, setProdPhotos] = React.useState<string[]>([]);
  const [errors, setErrors] = React.useState<{
    catalog?: string;
    name?: string;
    price?: string;
  }>({});
  const [uploadingPhoto, setUploadingPhoto] = React.useState(false);
  const [saving, setSaving] = React.useState(false);
  const [deleteTarget, setDeleteTarget] = React.useState<ZaloProductDTO | null>(null);
  const [deleting, setDeleting] = React.useState(false);

  const photoInputRef = React.useRef<HTMLInputElement | null>(null);
  const catalogSelectRef = React.useRef<HTMLButtonElement | null>(null);
  const nameRef = React.useRef<HTMLInputElement | null>(null);
  const priceRef = React.useRef<HTMLInputElement | null>(null);

  React.useEffect(() => {
    setPage(1);
    setDialogOpen(false);
    setDeleteTarget(null);
  }, [accountId]);

  const totalPages = Math.max(1, Math.ceil(products.length / PAGE_SIZE));
  const safePage = Math.min(page, totalPages);

  React.useEffect(() => {
    if (page > totalPages) {
      setPage(totalPages);
    }
  }, [page, totalPages]);

  const paginatedProducts = React.useMemo(() => {
    const start = (safePage - 1) * PAGE_SIZE;
    return products.slice(start, start + PAGE_SIZE);
  }, [products, safePage]);

  const catalogSelectItems = React.useMemo(
    () => [
      { value: null as string | null, label: t.common.selectOptionPlaceholder },
      ...catalogs.map((c) => ({
        value: c.id,
        label: c.name,
      })),
    ],
    [catalogs, t.common.selectOptionPlaceholder],
  );

  const openCreate = () => {
    setEditingProduct(null);
    setProdCatalogId(catalogs[0]?.id ?? null);
    setProdName("");
    setProdPrice("");
    setProdDesc("");
    setProdPhotos([]);
    setErrors({});
    setDialogOpen(true);
  };

  const openEdit = (prod: ZaloProductDTO) => {
    setEditingProduct(prod);
    setProdCatalogId(prod.catalog_id || null);
    setProdName(prod.name);
    setProdPrice(prod.price);
    setProdDesc(prod.description);
    setProdPhotos(prod.photo_urls);
    setErrors({});
    setDialogOpen(true);
  };

  const handlePhotoSelected = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    e.target.value = "";
    if (!file) return;
    if (!ALLOWED_IMAGE_MIME.has(file.type) || file.size > MAX_IMAGE_BYTES) {
      toast.add({ title: t.common.invalidImageFile, type: "error" });
      return;
    }

    setUploadingPhoto(true);
    try {
      const fd = new FormData();
      fd.set("file", file);
      const res = await zaloApi.account.uploadProductPhoto(accountId, fd);
      setProdPhotos((prev) => [...prev, res.url]);
      toast.add({ title: t.connections.accountUpdatedToast, type: "success" });
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setUploadingPhoto(false);
    }
  };

  const handleSave = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const name = prodName.trim();
    const price = prodPrice.trim();
    const nextErrors: { catalog?: string; name?: string; price?: string } = {};
    if (!prodCatalogId) nextErrors.catalog = t.common.fieldRequired;
    if (!name) nextErrors.name = t.common.fieldRequired;
    if (!price) nextErrors.price = t.common.fieldRequired;
    if (Object.keys(nextErrors).length > 0 || !prodCatalogId) {
      setErrors(nextErrors);
      if (nextErrors.catalog) catalogSelectRef.current?.focus();
      else if (nextErrors.name) nameRef.current?.focus();
      else if (nextErrors.price) priceRef.current?.focus();
      return;
    }

    setErrors({});
    setSaving(true);
    try {
      if (editingProduct) {
        const res = await zaloApi.account.updateProduct(accountId, editingProduct.id, {
          catalog_id: prodCatalogId,
          name,
          price,
          description: prodDesc.trim(),
          photo_urls: prodPhotos,
        });
        onProductUpdated(editingProduct.catalog_id, res.product);
      } else {
        const res = await zaloApi.account.createProduct(accountId, {
          catalog_id: prodCatalogId,
          name,
          price,
          ...(prodDesc.trim() ? { description: prodDesc.trim() } : {}),
          ...(prodPhotos.length > 0 ? { photo_urls: prodPhotos } : {}),
        });
        onProductCreated(res.product);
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
      await zaloApi.account.deleteProduct(
        accountId,
        deleteTarget.id,
        deleteTarget.catalog_id || (catalogs[0]?.id ?? ""),
      );
      onProductDeleted(deleteTarget);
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
      {products.length > 0 ? (
        <div className="flex justify-end">
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={catalogs.length === 0}
            onClick={openCreate}
          >
            <PlusIcon data-icon="inline-start" aria-hidden="true" />
            <span>{t.connections.zaloSettings.newProductAction}</span>
          </Button>
        </div>
      ) : null}

      {products.length > 0 ? (
        <div className="flex flex-col gap-3">
          <ItemGroup className="gap-2">
            {paginatedProducts.map((prod) => {
              const cat = catalogs.find((c) => c.id === prod.catalog_id);
              const thumb = sanitizeImageSrc(prod.photo_urls[0]);
              return (
                <Item
                  key={prod.id}
                  role="listitem"
                  variant="muted"
                  size="sm"
                  className="items-start"
                >
                  {thumb ? (
                    <ItemMedia variant="image" className="size-11 rounded-xl">
                      <img
                        src={thumb}
                        alt={prod.name}
                        loading="lazy"
                        decoding="async"
                        className="size-full object-cover"
                      />
                    </ItemMedia>
                  ) : (
                    <ItemMedia variant="icon" className="size-11 rounded-xl bg-surface text-muted-foreground">
                      <PackageIcon aria-hidden="true" />
                    </ItemMedia>
                  )}
                  <ItemContent className="min-w-0">
                    <ItemTitle className="flex-wrap">
                      <span className="truncate">{prod.name}</span>
                      <Badge variant="secondary" className="tabular-nums">
                        {prod.price}
                      </Badge>
                      {cat ? <Badge variant="outline">{cat.name}</Badge> : null}
                    </ItemTitle>
                    {prod.description ? (
                      <ItemDescription className="line-clamp-2">
                        {prod.description}
                      </ItemDescription>
                    ) : null}
                  </ItemContent>
                  <ItemActions>
                    <Tooltip>
                      <TooltipTrigger
                        render={
                          <Button
                            type="button"
                            variant="ghost"
                            size="icon-sm"
                            aria-label={interpolate(t.common.editItemAria, { name: prod.name })}
                            onClick={() => openEdit(prod)}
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
                            aria-label={interpolate(t.common.deleteItemAria, { name: prod.name })}
                            onClick={() => setDeleteTarget(prod)}
                          />
                        }
                      >
                        <TrashIcon aria-hidden="true" />
                      </TooltipTrigger>
                      <TooltipContent>{t.common.delete}</TooltipContent>
                    </Tooltip>
                  </ItemActions>
                </Item>
              );
            })}
          </ItemGroup>
          <ListPagination
            page={safePage}
            pageSize={PAGE_SIZE}
            totalItems={products.length}
            onPageChange={setPage}
          />
        </div>
      ) : (
        <Empty size="sm">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <PackageIcon aria-hidden="true" />
            </EmptyMedia>
            <EmptyTitle className="text-sm">
              {t.connections.zaloSettings.noProductsTitle}
            </EmptyTitle>
            <EmptyDescription>
              {t.connections.zaloSettings.noProductsDescription}
            </EmptyDescription>
          </EmptyHeader>
          {catalogs.length > 0 ? (
            <EmptyContent>
              <Button type="button" variant="outline" size="sm" onClick={openCreate}>
                <PlusIcon data-icon="inline-start" aria-hidden="true" />
                <span>{t.connections.zaloSettings.newProductAction}</span>
              </Button>
            </EmptyContent>
          ) : null}
        </Empty>
      )}

      <ResponsiveDialog
        open={dialogOpen}
        busy={saving || uploadingPhoto}
        onOpenChange={setDialogOpen}
      >
        <ResponsiveDialogContent>
          <ResponsiveDialogHeader>
            <ResponsiveDialogTitle>
              {editingProduct ? t.common.edit : t.connections.zaloSettings.newProductAction}
            </ResponsiveDialogTitle>
            <ResponsiveDialogDescription>
              {t.connections.zaloSettings.productDialogDescription}
            </ResponsiveDialogDescription>
          </ResponsiveDialogHeader>
          <ResponsiveDialogBody>
            <form id="zalo-product-form" onSubmit={(e) => void handleSave(e)} noValidate>
              <FieldGroup>
                <Field
                  data-invalid={errors.catalog ? true : undefined}
                  data-disabled={saving || undefined}
                >
                  <FieldLabel htmlFor="zalo-prod-catalog">
                    {t.connections.zaloSettings.catalogsHeading}
                  </FieldLabel>
                  <Select
                    items={catalogSelectItems}
                    disabled={saving}
                    value={prodCatalogId}
                    onValueChange={(val) => {
                      setProdCatalogId(val ?? null);
                      if (errors.catalog && val) {
                        setErrors((prev) => {
                          const next = { ...prev };
                          delete next.catalog;
                          return next;
                        });
                      }
                    }}
                  >
                    <SelectTrigger
                      ref={catalogSelectRef}
                      id="zalo-prod-catalog"
                      className="w-full"
                      aria-invalid={Boolean(errors.catalog)}
                      aria-describedby={errors.catalog ? "zalo-prod-catalog-error" : undefined}
                    >
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        {catalogSelectItems.map((item) => (
                          <SelectItem key={item.value ?? "__none"} value={item.value}>
                            {item.label}
                          </SelectItem>
                        ))}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                  {errors.catalog ? (
                    <FieldError id="zalo-prod-catalog-error">{errors.catalog}</FieldError>
                  ) : null}
                </Field>

                <Field
                  data-invalid={errors.name ? true : undefined}
                  data-disabled={saving || undefined}
                >
                  <FieldLabel htmlFor="zalo-prod-name">
                    {t.connections.zaloSettings.productNameLabel}
                  </FieldLabel>
                  <Input
                    ref={nameRef}
                    id="zalo-prod-name"
                    required
                    disabled={saving}
                    value={prodName}
                    aria-invalid={Boolean(errors.name)}
                    aria-describedby={errors.name ? "zalo-prod-name-error" : undefined}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={blockImeEnter}
                    onChange={(e) => {
                      setProdName(e.target.value);
                      if (errors.name && e.target.value.trim()) {
                        setErrors((prev) => {
                          const next = { ...prev };
                          delete next.name;
                          return next;
                        });
                      }
                    }}
                  />
                  {errors.name ? (
                    <FieldError id="zalo-prod-name-error">{errors.name}</FieldError>
                  ) : null}
                </Field>

                <Field
                  data-invalid={errors.price ? true : undefined}
                  data-disabled={saving || undefined}
                >
                  <FieldLabel htmlFor="zalo-prod-price">
                    {t.connections.zaloSettings.productPriceLabel}
                  </FieldLabel>
                  <Input
                    ref={priceRef}
                    id="zalo-prod-price"
                    required
                    disabled={saving}
                    className="tabular-nums"
                    value={prodPrice}
                    aria-invalid={Boolean(errors.price)}
                    aria-describedby={errors.price ? "zalo-prod-price-error" : undefined}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={blockImeEnter}
                    onChange={(e) => {
                      setProdPrice(e.target.value);
                      if (errors.price && e.target.value.trim()) {
                        setErrors((prev) => {
                          const next = { ...prev };
                          delete next.price;
                          return next;
                        });
                      }
                    }}
                  />
                  {errors.price ? (
                    <FieldError id="zalo-prod-price-error">{errors.price}</FieldError>
                  ) : null}
                </Field>

                <Field data-disabled={saving || undefined}>
                  <FieldLabel htmlFor="zalo-prod-desc">
                    {t.connections.zaloSettings.productDescLabel}
                  </FieldLabel>
                  <Textarea
                    id="zalo-prod-desc"
                    disabled={saving}
                    rows={3}
                    value={prodDesc}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={blockImeEnter}
                    onChange={(e) => setProdDesc(e.target.value)}
                  />
                </Field>

                <Field>
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <FieldTitle>{t.connections.zaloSettings.uploadProductPhotoAction}</FieldTitle>
                    <input
                      ref={photoInputRef}
                      type="file"
                      accept="image/jpeg,image/png,image/webp"
                      tabIndex={-1}
                      aria-hidden="true"
                      className="sr-only"
                      onChange={(e) => void handlePhotoSelected(e)}
                    />
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      disabled={uploadingPhoto}
                      onClick={() => photoInputRef.current?.click()}
                    >
                      {uploadingPhoto ? (
                        <Spinner data-icon="inline-start" />
                      ) : (
                        <ImagePlusIcon data-icon="inline-start" aria-hidden="true" />
                      )}
                      <span>{t.connections.zaloSettings.uploadProductPhotoAction}</span>
                    </Button>
                  </div>

                  {prodPhotos.length > 0 ? (
                    <AttachmentGroup className="pt-2">
                      {prodPhotos.map((url, idx) => {
                        const safePhotoUrl = sanitizeImageSrc(url);
                        if (!safePhotoUrl) return null;
                        return (
                          <Attachment
                            key={`${safePhotoUrl}-${idx}`}
                            orientation="vertical"
                            size="sm"
                            state="done"
                          >
                            <AttachmentMedia variant="image">
                              <img
                                src={safePhotoUrl}
                                alt={`${prodName || t.connections.zaloSettings.productNameLabel} #${idx + 1}`}
                                loading="lazy"
                                decoding="async"
                              />
                            </AttachmentMedia>
                            <AttachmentActions>
                              <AttachmentAction
                                aria-label={interpolate(t.common.deleteItemAria, {
                                  name: `${prodName || t.connections.zaloSettings.productNameLabel} #${idx + 1}`,
                                })}
                                onClick={() =>
                                  setProdPhotos((prev) => prev.filter((_, i) => i !== idx))
                                }
                              >
                                <XIcon aria-hidden="true" />
                              </AttachmentAction>
                            </AttachmentActions>
                          </Attachment>
                        );
                      })}
                    </AttachmentGroup>
                  ) : null}
                </Field>
              </FieldGroup>
            </form>
          </ResponsiveDialogBody>
          <ResponsiveDialogFooter showCloseButton closeLabel={t.common.cancel}>
            <Button
              type="submit"
              form="zalo-product-form"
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
        title={t.common.confirmDeleteTitle}
        description={t.common.confirmDeleteDescription}
        busy={deleting}
        onConfirm={confirmDelete}
      />
    </div>
  );
}
