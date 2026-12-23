import * as React from "react";
import {
  BriefcaseBusinessIcon,
  ImagePlusIcon,
  LandmarkIcon,
  PackageIcon,
  PencilIcon,
  PlusIcon,
  TrashIcon,
  TriangleAlertIcon,
  XIcon,
} from "lucide-react";
import { LoadErrorAlert } from "@/components/load-error-alert";
import {
  ResponsiveDialog,
  ResponsiveDialogBody,
  ResponsiveDialogContent,
  ResponsiveDialogFooter,
  ResponsiveDialogHeader,
  ResponsiveDialogTitle,
} from "@/components/responsive-dialog";
import {
  Accordion,
  AccordionContent,
  AccordionItem,
  AccordionTrigger,
} from "@/components/ui/accordion";
import { Alert, AlertDescription } from "@/components/ui/alert";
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
import { Avatar, AvatarFallback, AvatarImage } from "@/components/ui/avatar";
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
import { Field, FieldGroup, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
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
import { Separator } from "@/components/ui/separator";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { toast } from "@/components/ui/toast";
import { useI18n } from "@/i18n/context";
import { formatNumber } from "@/i18n/formatters";
import { api } from "@/lib/api";
import {
  zaloApi,
  type ZaloAutoReplyDTO,
  type ZaloBankAccountDTO,
  type ZaloBankInfoDTO,
  type ZaloBusinessStateDTO,
  type ZaloCatalogDTO,
  type ZaloProductDTO,
} from "@/lib/api-zalo";

const MAX_IMAGE_BYTES = 10 * 1024 * 1024;
const ALLOWED_IMAGE_MIME = new Set(["image/jpeg", "image/png", "image/webp"]);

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

type DeleteConfirmTarget =
  | { kind: "bank"; item: ZaloBankAccountDTO }
  | { kind: "auto_reply"; item: ZaloAutoReplyDTO }
  | { kind: "catalog"; item: ZaloCatalogDTO }
  | { kind: "product"; item: ZaloProductDTO }
  | null;

export function ZaloBusinessTab({
  accountId,
  onCompositionEnd,
  blockImeEnter,
}: {
  accountId: string;
  onCompositionEnd: React.CompositionEventHandler<HTMLElement>;
  blockImeEnter: (e: React.KeyboardEvent<HTMLElement>) => void;
}) {
  const { locale, t } = useI18n();
  const productPhotoInputRef = React.useRef<HTMLInputElement | null>(null);

  const [loading, setLoading] = React.useState(true);
  const [loadError, setLoadError] = React.useState<string | null>(null);

  const [banks, setBanks] = React.useState<ZaloBankInfoDTO[]>([]);
  const [bankAccounts, setBankAccounts] = React.useState<ZaloBankAccountDTO[]>([]);
  const [business, setBusiness] = React.useState<ZaloBusinessStateDTO | null>(null);
  const [hasAutonomousScope, setHasAutonomousScope] = React.useState(false);

  // Bank dialog state
  const [bankDialogOpen, setBankDialogOpen] = React.useState(false);
  const [editingBank, setEditingBank] = React.useState<ZaloBankAccountDTO | null>(null);
  const [bankBin, setBankBin] = React.useState<string>("");
  const [bankNumber, setBankNumber] = React.useState("");
  const [bankHolder, setBankHolder] = React.useState("");
  const [bankIsDefault, setBankIsDefault] = React.useState(false);
  const [savingBank, setSavingBank] = React.useState(false);

  // Auto-reply dialog state
  const [arDialogOpen, setArDialogOpen] = React.useState(false);
  const [editingAr, setEditingAr] = React.useState<ZaloAutoReplyDTO | null>(null);
  const [arContent, setArContent] = React.useState("");
  const [arStartTime, setArStartTime] = React.useState("00:00");
  const [arEndTime, setArEndTime] = React.useState("23:59");
  const [arEnabled, setArEnabled] = React.useState(true);
  const [savingAr, setSavingAr] = React.useState(false);
  const [togglingArId, setTogglingArId] = React.useState<string | null>(null);

  // Catalog dialog state
  const [catalogDialogOpen, setCatalogDialogOpen] = React.useState(false);
  const [editingCatalog, setEditingCatalog] = React.useState<ZaloCatalogDTO | null>(null);
  const [catalogName, setCatalogName] = React.useState("");
  const [savingCatalog, setSavingCatalog] = React.useState(false);

  // Product dialog state
  const [productDialogOpen, setProductDialogOpen] = React.useState(false);
  const [editingProduct, setEditingProduct] = React.useState<ZaloProductDTO | null>(null);
  const [prodCatalogId, setProdCatalogId] = React.useState<string>("");
  const [prodName, setProdName] = React.useState("");
  const [prodPrice, setProdPrice] = React.useState("");
  const [prodDesc, setProdDesc] = React.useState("");
  const [prodPhotos, setProdPhotos] = React.useState<string[]>([]);
  const [uploadingPhoto, setUploadingPhoto] = React.useState(false);
  const [savingProduct, setSavingProduct] = React.useState(false);

  // Shared delete confirmation
  const [deleteTarget, setDeleteTarget] = React.useState<DeleteConfirmTarget>(null);
  const [deleting, setDeleting] = React.useState(false);

  const load = React.useCallback(async () => {
    setLoading(true);
    setLoadError(null);
    try {
      const [banksRes, bizRes, scopesRes] = await Promise.allSettled([
        zaloApi.account.listBanks(accountId),
        zaloApi.account.getBusiness(accountId),
        api.scopes.list(accountId),
      ]);

      if (banksRes.status === "rejected" && bizRes.status === "rejected") {
        throw banksRes.reason;
      }

      if (banksRes.status === "fulfilled") {
        setBanks(banksRes.value.banks);
        setBankAccounts(banksRes.value.accounts);
      }

      if (bizRes.status === "fulfilled") {
        setBusiness(bizRes.value);
      } else {
        setBusiness(null);
      }

      if (scopesRes.status === "fulfilled") {
        setHasAutonomousScope(
          scopesRes.value.some((s) => s.account_id === accountId && s.mode === "autonomous"),
        );
      } else {
        setHasAutonomousScope(false);
      }
    } catch (err) {
      setLoadError(err instanceof Error ? err.message : t.common.errorGeneric);
    } finally {
      setLoading(false);
    }
  }, [accountId, t.common.errorGeneric]);

  React.useEffect(() => {
    void load();
  }, [load]);

  const bankSelectItems = React.useMemo(
    () =>
      banks.map((b) => ({
        value: b.bin,
        label: b.short_name ? `${b.short_name} — ${b.name}` : b.name,
      })),
    [banks],
  );

  const catalogSelectItems = React.useMemo(
    () =>
      (business?.catalogs ?? []).map((c) => ({
        value: c.id,
        label: c.name,
      })),
    [business?.catalogs],
  );

  const bankMap = React.useMemo(() => {
    const map = new Map<string, ZaloBankInfoDTO>();
    for (const b of banks) {
      map.set(b.bin, b);
    }
    return map;
  }, [banks]);

  // Bank CRUD handlers
  const openCreateBank = () => {
    setEditingBank(null);
    setBankBin(banks[0]?.bin ?? "");
    setBankNumber("");
    setBankHolder("");
    setBankIsDefault(bankAccounts.length === 0);
    setBankDialogOpen(true);
  };

  const openEditBank = (acc: ZaloBankAccountDTO) => {
    setEditingBank(acc);
    setBankBin(acc.bin);
    setBankNumber(acc.bank_number);
    setBankHolder(acc.holder_name);
    setBankIsDefault(acc.is_default);
    setBankDialogOpen(true);
  };

  const handleSaveBank = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const num = bankNumber.trim();
    const holder = bankHolder.trim();
    if (!bankBin || !num || !holder) return;
    setSavingBank(true);
    try {
      if (editingBank) {
        const res = await zaloApi.account.updateBankAccount(accountId, editingBank.id, {
          bin: bankBin,
          bank_number: num,
          holder_name: holder,
          is_default: bankIsDefault,
        });
        setBankAccounts((prev) =>
          prev.map((item) => {
            if (item.id === editingBank.id) return res.bank_account;
            return bankIsDefault ? { ...item, is_default: false } : item;
          }),
        );
      } else {
        const res = await zaloApi.account.createBankAccount(accountId, {
          bin: bankBin,
          bank_number: num,
          holder_name: holder,
          is_default: bankIsDefault,
        });
        setBankAccounts((prev) => {
          const base = bankIsDefault ? prev.map((i) => ({ ...i, is_default: false })) : prev;
          return [...base, res.bank_account];
        });
      }
      setBankDialogOpen(false);
      toast.add({ title: t.connections.accountUpdatedToast, type: "success" });
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setSavingBank(false);
    }
  };

  // Auto-reply CRUD handlers
  const openCreateAr = () => {
    setEditingAr(null);
    setArContent("");
    setArStartTime("00:00");
    setArEndTime("23:59");
    setArEnabled(true);
    setArDialogOpen(true);
  };

  const openEditAr = (ar: ZaloAutoReplyDTO) => {
    setEditingAr(ar);
    setArContent(ar.content);
    setArStartTime(minutesToTimeInput(ar.start_time));
    setArEndTime(minutesToTimeInput(ar.end_time));
    setArEnabled(ar.enabled);
    setArDialogOpen(true);
  };

  const handleSaveAr = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const content = arContent.trim();
    if (!content) return;
    const startMin = timeInputToMinutes(arStartTime, 0);
    const endMin = timeInputToMinutes(arEndTime, 1439);

    setSavingAr(true);
    try {
      if (editingAr) {
        const res = await zaloApi.account.updateAutoReply(accountId, editingAr.id, {
          content,
          start_time: startMin,
          end_time: endMin,
          enabled: arEnabled,
        });
        setBusiness((prev) =>
          prev
            ? {
                ...prev,
                auto_replies: prev.auto_replies.map((item) =>
                  item.id === editingAr.id ? res.auto_reply : item,
                ),
              }
            : prev,
        );
      } else {
        const res = await zaloApi.account.createAutoReply(accountId, {
          content,
          start_time: startMin,
          end_time: endMin,
          scope: 0,
          enabled: arEnabled,
        });
        setBusiness((prev) =>
          prev ? { ...prev, auto_replies: [...prev.auto_replies, res.auto_reply] } : prev,
        );
      }
      setArDialogOpen(false);
      toast.add({ title: t.connections.accountUpdatedToast, type: "success" });
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setSavingAr(false);
    }
  };

  const handleToggleAr = async (ar: ZaloAutoReplyDTO, enabled: boolean) => {
    setTogglingArId(ar.id);
    try {
      const res = await zaloApi.account.updateAutoReply(accountId, ar.id, { enabled });
      setBusiness((prev) =>
        prev
          ? {
              ...prev,
              auto_replies: prev.auto_replies.map((item) =>
                item.id === ar.id ? res.auto_reply : item,
              ),
            }
          : prev,
      );
      toast.add({ title: t.connections.accountUpdatedToast, type: "success" });
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setTogglingArId(null);
    }
  };

  // Catalog CRUD handlers
  const openCreateCatalog = () => {
    setEditingCatalog(null);
    setCatalogName("");
    setCatalogDialogOpen(true);
  };

  const openEditCatalog = (cat: ZaloCatalogDTO) => {
    setEditingCatalog(cat);
    setCatalogName(cat.name);
    setCatalogDialogOpen(true);
  };

  const handleSaveCatalog = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const name = catalogName.trim();
    if (!name) return;
    setSavingCatalog(true);
    try {
      if (editingCatalog) {
        const res = await zaloApi.account.updateCatalog(accountId, editingCatalog.id, name);
        setBusiness((prev) =>
          prev
            ? {
                ...prev,
                catalogs: prev.catalogs.map((c) =>
                  c.id === editingCatalog.id ? res.catalog : c,
                ),
              }
            : prev,
        );
      } else {
        const res = await zaloApi.account.createCatalog(accountId, name);
        setBusiness((prev) =>
          prev ? { ...prev, catalogs: [...prev.catalogs, res.catalog] } : prev,
        );
      }
      setCatalogDialogOpen(false);
      toast.add({ title: t.connections.accountUpdatedToast, type: "success" });
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setSavingCatalog(false);
    }
  };

  // Product CRUD handlers
  const openCreateProduct = () => {
    setEditingProduct(null);
    setProdCatalogId(business?.catalogs[0]?.id ?? "");
    setProdName("");
    setProdPrice("");
    setProdDesc("");
    setProdPhotos([]);
    setProductDialogOpen(true);
  };

  const openEditProduct = (prod: ZaloProductDTO) => {
    setEditingProduct(prod);
    setProdCatalogId(prod.catalog_id);
    setProdName(prod.name);
    setProdPrice(prod.price);
    setProdDesc(prod.description);
    setProdPhotos(prod.photo_urls);
    setProductDialogOpen(true);
  };

  const handleProductPhotoSelected = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    e.target.value = "";
    if (!file) return;
    if (!ALLOWED_IMAGE_MIME.has(file.type) || file.size > MAX_IMAGE_BYTES) {
      toast.add({ title: t.common.errorGeneric, type: "error" });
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

  const handleSaveProduct = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const name = prodName.trim();
    const price = prodPrice.trim();
    if (!prodCatalogId || !name || !price) return;

    setSavingProduct(true);
    try {
      if (editingProduct) {
        const res = await zaloApi.account.updateProduct(accountId, editingProduct.id, {
          catalog_id: prodCatalogId,
          name,
          price,
          description: prodDesc.trim(),
          photo_urls: prodPhotos,
        });
        setBusiness((prev) =>
          prev
            ? {
                ...prev,
                products: prev.products.map((p) =>
                  p.id === editingProduct.id ? res.product : p,
                ),
              }
            : prev,
        );
      } else {
        const res = await zaloApi.account.createProduct(accountId, {
          catalog_id: prodCatalogId,
          name,
          price,
          ...(prodDesc.trim() ? { description: prodDesc.trim() } : {}),
          ...(prodPhotos.length > 0 ? { photo_urls: prodPhotos } : {}),
        });
        setBusiness((prev) =>
          prev
            ? {
                ...prev,
                products: [...prev.products, res.product],
              }
            : prev,
        );
      }
      setProductDialogOpen(false);
      toast.add({ title: t.connections.accountUpdatedToast, type: "success" });
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setSavingProduct(false);
    }
  };

  const confirmDelete = async () => {
    if (!deleteTarget) return;
    setDeleting(true);
    try {
      switch (deleteTarget.kind) {
        case "bank": {
          await zaloApi.account.deleteBankAccount(accountId, deleteTarget.item.id);
          setBankAccounts((prev) => prev.filter((item) => item.id !== deleteTarget.item.id));
          break;
        }
        case "auto_reply": {
          await zaloApi.account.deleteAutoReply(accountId, deleteTarget.item.id);
          setBusiness((prev) =>
            prev
              ? {
                  ...prev,
                  auto_replies: prev.auto_replies.filter((a) => a.id !== deleteTarget.item.id),
                }
              : prev,
          );
          break;
        }
        case "catalog": {
          await zaloApi.account.deleteCatalog(accountId, deleteTarget.item.id);
          setBusiness((prev) =>
            prev
              ? {
                  ...prev,
                  catalogs: prev.catalogs.filter((c) => c.id !== deleteTarget.item.id),
                  products: prev.products.filter((p) => p.catalog_id !== deleteTarget.item.id),
                }
              : prev,
          );
          break;
        }
        case "product": {
          await zaloApi.account.deleteProduct(
            accountId,
            deleteTarget.item.id,
            deleteTarget.item.catalog_id || (business?.catalogs[0]?.id ?? ""),
          );
          setBusiness((prev) =>
            prev
              ? {
                  ...prev,
                  products: prev.products.filter((p) => p.id !== deleteTarget.item.id),
                }
              : prev,
          );
          break;
        }
      }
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
      <div className="flex flex-col gap-4">
        <Skeleton className="h-32 w-full rounded-3xl" />
        <Skeleton className="h-44 w-full rounded-3xl" />
      </div>
    );
  }

  if (loadError) {
    return <LoadErrorAlert message={loadError} onRetry={() => void load()} />;
  }

  return (
    <div className="flex flex-col gap-6">
      {/* Section 1: Bank / VietQR accounts */}
      <section className="flex flex-col gap-3" aria-labelledby="zalo-banks-heading">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            <h3 id="zalo-banks-heading" className="font-heading text-sm font-medium">
              {t.connections.zaloSettings.banksHeading}
            </h3>
            <Badge variant="secondary" className="tabular-nums">
              {formatNumber(bankAccounts.length, locale)}
            </Badge>
          </div>
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={banks.length === 0}
            onClick={openCreateBank}
          >
            <PlusIcon data-icon="inline-start" aria-hidden="true" />
            <span>{t.connections.zaloSettings.addBankAccountAction}</span>
          </Button>
        </div>

        {bankAccounts.length === 0 ? (
          <Empty>
            <EmptyHeader>
              <EmptyMedia variant="icon">
                <LandmarkIcon aria-hidden="true" />
              </EmptyMedia>
              <EmptyTitle>{t.connections.zaloSettings.noBanksTitle}</EmptyTitle>
              <EmptyDescription>{t.connections.zaloSettings.noBanksDescription}</EmptyDescription>
            </EmptyHeader>
            {banks.length > 0 ? (
              <EmptyContent>
                <Button type="button" variant="outline" size="sm" onClick={openCreateBank}>
                  <PlusIcon data-icon="inline-start" aria-hidden="true" />
                  <span>{t.connections.zaloSettings.addBankAccountAction}</span>
                </Button>
              </EmptyContent>
            ) : null}
          </Empty>
        ) : (
          <ItemGroup className="gap-2">
            {bankAccounts.map((acc) => {
              const bankInfo = bankMap.get(acc.bin);
              const bankTitle = bankInfo?.short_name || acc.bank_name || acc.bin;
              return (
                <Item key={acc.id} variant="muted" size="sm">
                  <ItemMedia>
                    <Avatar className="size-9 shrink-0">
                      {bankInfo?.logo_url ? (
                        <AvatarImage src={bankInfo.logo_url} alt={bankTitle} />
                      ) : null}
                      <AvatarFallback>{bankTitle.slice(0, 2).toUpperCase()}</AvatarFallback>
                    </Avatar>
                  </ItemMedia>
                  <ItemContent>
                    <ItemTitle>
                      <span className="truncate">{bankTitle}</span>
                      {acc.is_default ? (
                        <Badge variant="secondary">
                          {t.connections.zaloSettings.bankDefaultBadge}
                        </Badge>
                      ) : null}
                    </ItemTitle>
                    <ItemDescription>
                      <span className="font-mono tabular-nums">{acc.bank_number}</span> ·{" "}
                      {acc.holder_name}
                    </ItemDescription>
                  </ItemContent>
                  <ItemActions>
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon-sm"
                      aria-label={t.common.edit}
                      onClick={() => openEditBank(acc)}
                    >
                      <PencilIcon aria-hidden="true" />
                    </Button>
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon-sm"
                      aria-label={t.common.delete}
                      onClick={() => setDeleteTarget({ kind: "bank", item: acc })}
                    >
                      <TrashIcon aria-hidden="true" />
                    </Button>
                  </ItemActions>
                </Item>
              );
            })}
          </ItemGroup>
        )}
      </section>

      <Separator />

      {/* Section 2: zBusiness */}
      <section className="flex flex-col gap-4" aria-labelledby="zalo-biz-heading">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex flex-wrap items-center gap-2">
            <h3 id="zalo-biz-heading" className="font-heading text-sm font-medium">
              {t.connections.zaloSettings.businessHeading}
            </h3>
            {business?.is_business ? (
              <Badge variant="secondary">
                {t.connections.zaloSettings.businessVerifiedBadge}
              </Badge>
            ) : null}
            {business?.is_business && business.package_name ? (
              <Badge variant="outline">{business.package_name}</Badge>
            ) : null}
          </div>
        </div>

        {!business?.is_business ? (
          <Alert>
            <BriefcaseBusinessIcon aria-hidden="true" />
            <AlertDescription>{t.connections.zaloSettings.businessInactiveNotice}</AlertDescription>
          </Alert>
        ) : (
          <div className="flex flex-col gap-4">
            {hasAutonomousScope ? (
              <Alert variant="destructive">
                <TriangleAlertIcon aria-hidden="true" />
                <AlertDescription>
                  {t.connections.zaloSettings.autonomousConflictWarning}
                </AlertDescription>
              </Alert>
            ) : null}

            <Accordion multiple defaultValue={["auto_replies", "catalogs", "products"]}>
              {/* Auto-Reply CRUD */}
              <AccordionItem value="auto_replies">
                <AccordionTrigger>
                  <span className="flex items-center gap-2">
                    <span>{t.connections.zaloSettings.autoRepliesHeading}</span>
                    <Badge variant="secondary" className="tabular-nums">
                      {formatNumber(business.auto_replies.length, locale)}
                    </Badge>
                  </span>
                </AccordionTrigger>
                <AccordionContent>
                  <div className="flex flex-col gap-3">
                    <div className="flex justify-end">
                      <Button type="button" variant="outline" size="sm" onClick={openCreateAr}>
                        <PlusIcon data-icon="inline-start" aria-hidden="true" />
                        <span>{t.connections.zaloSettings.addAutoReplyAction}</span>
                      </Button>
                    </div>

                    {business.auto_replies.length > 0 ? (
                      <ItemGroup className="gap-2">
                        {business.auto_replies.map((ar) => (
                          <Item key={ar.id} variant="muted" size="sm" className="items-start">
                            <ItemContent>
                              <ItemTitle className="whitespace-pre-wrap break-words font-normal">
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
                                disabled={togglingArId === ar.id}
                                aria-label={t.connections.zaloSettings.autoReplyEnabledLabel}
                                onCheckedChange={(checked) => void handleToggleAr(ar, checked)}
                              />
                              <Button
                                type="button"
                                variant="ghost"
                                size="icon-sm"
                                aria-label={t.common.edit}
                                onClick={() => openEditAr(ar)}
                              >
                                <PencilIcon aria-hidden="true" />
                              </Button>
                              <Button
                                type="button"
                                variant="ghost"
                                size="icon-sm"
                                aria-label={t.common.delete}
                                onClick={() => setDeleteTarget({ kind: "auto_reply", item: ar })}
                              >
                                <TrashIcon aria-hidden="true" />
                              </Button>
                            </ItemActions>
                          </Item>
                        ))}
                      </ItemGroup>
                    ) : null}
                  </div>
                </AccordionContent>
              </AccordionItem>

              {/* Catalogs CRUD */}
              <AccordionItem value="catalogs">
                <AccordionTrigger>
                  <span className="flex items-center gap-2">
                    <span>{t.connections.zaloSettings.catalogsHeading}</span>
                    <Badge variant="secondary" className="tabular-nums">
                      {formatNumber(business.catalogs.length, locale)}
                    </Badge>
                  </span>
                </AccordionTrigger>
                <AccordionContent>
                  <div className="flex flex-col gap-3">
                    <div className="flex justify-end">
                      <Button type="button" variant="outline" size="sm" onClick={openCreateCatalog}>
                        <PlusIcon data-icon="inline-start" aria-hidden="true" />
                        <span>{t.connections.zaloSettings.newCatalogAction}</span>
                      </Button>
                    </div>

                    {business.catalogs.length > 0 ? (
                      <ItemGroup className="gap-2">
                        {business.catalogs.map((cat) => (
                          <Item key={cat.id} variant="muted" size="sm">
                            <ItemContent>
                              <ItemTitle>
                                <span className="truncate">{cat.name}</span>
                                <Badge variant="outline" className="tabular-nums">
                                  {formatNumber(cat.total_products, locale)}
                                </Badge>
                              </ItemTitle>
                            </ItemContent>
                            <ItemActions>
                              <Button
                                type="button"
                                variant="ghost"
                                size="icon-sm"
                                aria-label={t.common.edit}
                                onClick={() => openEditCatalog(cat)}
                              >
                                <PencilIcon aria-hidden="true" />
                              </Button>
                              <Button
                                type="button"
                                variant="ghost"
                                size="icon-sm"
                                aria-label={t.common.delete}
                                onClick={() => setDeleteTarget({ kind: "catalog", item: cat })}
                              >
                                <TrashIcon aria-hidden="true" />
                              </Button>
                            </ItemActions>
                          </Item>
                        ))}
                      </ItemGroup>
                    ) : null}
                  </div>
                </AccordionContent>
              </AccordionItem>

              {/* Products CRUD */}
              <AccordionItem value="products">
                <AccordionTrigger>
                  <span className="flex items-center gap-2">
                    <span>{t.connections.zaloSettings.productsHeading}</span>
                    <Badge variant="secondary" className="tabular-nums">
                      {formatNumber(business.products.length, locale)}
                    </Badge>
                  </span>
                </AccordionTrigger>
                <AccordionContent>
                  <div className="flex flex-col gap-3">
                    <div className="flex justify-end">
                      <Button
                        type="button"
                        variant="outline"
                        size="sm"
                        disabled={business.catalogs.length === 0}
                        onClick={openCreateProduct}
                      >
                        <PlusIcon data-icon="inline-start" aria-hidden="true" />
                        <span>{t.connections.zaloSettings.newProductAction}</span>
                      </Button>
                    </div>

                    {business.products.length > 0 ? (
                      <ItemGroup className="gap-2">
                        {business.products.map((prod) => {
                          const cat = business.catalogs.find((c) => c.id === prod.catalog_id);
                          const thumb = prod.photo_urls[0];
                          return (
                            <Item key={prod.id} variant="muted" size="sm" className="items-start">
                              <ItemMedia variant="image" className="size-11 rounded-xl">
                                {thumb ? (
                                  <img
                                    src={thumb}
                                    alt={prod.name}
                                    loading="lazy"
                                    decoding="async"
                                    className="size-full object-cover"
                                  />
                                ) : (
                                  <PackageIcon aria-hidden="true" className="text-muted-foreground" />
                                )}
                              </ItemMedia>
                              <ItemContent>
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
                                <Button
                                  type="button"
                                  variant="ghost"
                                  size="icon-sm"
                                  aria-label={t.common.edit}
                                  onClick={() => openEditProduct(prod)}
                                >
                                  <PencilIcon aria-hidden="true" />
                                </Button>
                                <Button
                                  type="button"
                                  variant="ghost"
                                  size="icon-sm"
                                  aria-label={t.common.delete}
                                  onClick={() => setDeleteTarget({ kind: "product", item: prod })}
                                >
                                  <TrashIcon aria-hidden="true" />
                                </Button>
                              </ItemActions>
                            </Item>
                          );
                        })}
                      </ItemGroup>
                    ) : null}
                  </div>
                </AccordionContent>
              </AccordionItem>
            </Accordion>
          </div>
        )}
      </section>

      {/* Bank Account Dialog */}
      <ResponsiveDialog open={bankDialogOpen} onOpenChange={setBankDialogOpen}>
        <ResponsiveDialogContent closeLabel={t.common.close}>
          <ResponsiveDialogHeader>
            <ResponsiveDialogTitle>
              {editingBank ? t.common.edit : t.connections.zaloSettings.addBankAccountAction}
            </ResponsiveDialogTitle>
          </ResponsiveDialogHeader>
          <ResponsiveDialogBody>
            <form id="zalo-bank-form" onSubmit={(e) => void handleSaveBank(e)}>
              <FieldGroup>
                <Field>
                  <FieldLabel htmlFor="zalo-bank-bin">
                    {t.connections.zaloSettings.bankSelectLabel}
                  </FieldLabel>
                  <Select
                    items={bankSelectItems}
                    value={bankBin}
                    onValueChange={(val) => {
                      if (val !== null) setBankBin(val);
                    }}
                  >
                    <SelectTrigger id="zalo-bank-bin" className="w-full">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        {bankSelectItems.map((item) => (
                          <SelectItem key={item.value} value={item.value}>
                            {item.label}
                          </SelectItem>
                        ))}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </Field>

                <Field>
                  <FieldLabel htmlFor="zalo-bank-number">
                    {t.connections.zaloSettings.bankNumberLabel}
                  </FieldLabel>
                  <Input
                    id="zalo-bank-number"
                    required
                    inputMode="numeric"
                    autoCorrect="off"
                    autoCapitalize="none"
                    spellCheck={false}
                    className="font-mono"
                    value={bankNumber}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={blockImeEnter}
                    onChange={(e) => setBankNumber(e.target.value)}
                  />
                </Field>

                <Field>
                  <FieldLabel htmlFor="zalo-bank-holder">
                    {t.connections.zaloSettings.bankHolderLabel}
                  </FieldLabel>
                  <Input
                    id="zalo-bank-holder"
                    required
                    value={bankHolder}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={blockImeEnter}
                    onChange={(e) => setBankHolder(e.target.value)}
                  />
                </Field>

                <Field orientation="horizontal" className="items-center justify-between">
                  <FieldLabel htmlFor="zalo-bank-default">
                    {t.connections.zaloSettings.bankDefaultBadge}
                  </FieldLabel>
                  <Switch
                    id="zalo-bank-default"
                    checked={bankIsDefault}
                    onCheckedChange={setBankIsDefault}
                  />
                </Field>
              </FieldGroup>
            </form>
          </ResponsiveDialogBody>
          <ResponsiveDialogFooter showCloseButton closeLabel={t.common.cancel}>
            <Button type="submit" form="zalo-bank-form" variant="brand" disabled={savingBank}>
              {savingBank ? <Spinner data-icon="inline-start" /> : null}
              <span>{t.common.save}</span>
            </Button>
          </ResponsiveDialogFooter>
        </ResponsiveDialogContent>
      </ResponsiveDialog>

      {/* Auto-Reply Dialog */}
      <ResponsiveDialog open={arDialogOpen} onOpenChange={setArDialogOpen}>
        <ResponsiveDialogContent closeLabel={t.common.close}>
          <ResponsiveDialogHeader>
            <ResponsiveDialogTitle>
              {editingAr ? t.common.edit : t.connections.zaloSettings.addAutoReplyAction}
            </ResponsiveDialogTitle>
          </ResponsiveDialogHeader>
          <ResponsiveDialogBody>
            <form id="zalo-ar-form" onSubmit={(e) => void handleSaveAr(e)}>
              <FieldGroup>
                <Field>
                  <FieldLabel htmlFor="zalo-ar-content">
                    {t.connections.zaloSettings.autoReplyContentLabel}
                  </FieldLabel>
                  <Textarea
                    id="zalo-ar-content"
                    required
                    rows={4}
                    value={arContent}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={blockImeEnter}
                    onChange={(e) => setArContent(e.target.value)}
                  />
                </Field>

                <FieldSet>
                  <FieldLegend variant="label">{t.settings.auditColTime}</FieldLegend>
                  <div className="grid grid-cols-2 gap-3">
                    <Field>
                      <FieldLabel htmlFor="zalo-ar-start" className="sr-only">
                        {t.settings.auditColTime} 1
                      </FieldLabel>
                      <Input
                        id="zalo-ar-start"
                        type="time"
                        value={arStartTime}
                        onChange={(e) => setArStartTime(e.target.value)}
                      />
                    </Field>
                    <Field>
                      <FieldLabel htmlFor="zalo-ar-end" className="sr-only">
                        {t.settings.auditColTime} 2
                      </FieldLabel>
                      <Input
                        id="zalo-ar-end"
                        type="time"
                        value={arEndTime}
                        onChange={(e) => setArEndTime(e.target.value)}
                      />
                    </Field>
                  </div>
                </FieldSet>

                <Field orientation="horizontal" className="items-center justify-between">
                  <FieldLabel htmlFor="zalo-ar-enabled">
                    {t.connections.zaloSettings.autoReplyEnabledLabel}
                  </FieldLabel>
                  <Switch
                    id="zalo-ar-enabled"
                    checked={arEnabled}
                    onCheckedChange={setArEnabled}
                  />
                </Field>
              </FieldGroup>
            </form>
          </ResponsiveDialogBody>
          <ResponsiveDialogFooter showCloseButton closeLabel={t.common.cancel}>
            <Button type="submit" form="zalo-ar-form" variant="brand" disabled={savingAr}>
              {savingAr ? <Spinner data-icon="inline-start" /> : null}
              <span>{t.common.save}</span>
            </Button>
          </ResponsiveDialogFooter>
        </ResponsiveDialogContent>
      </ResponsiveDialog>

      {/* Catalog Dialog */}
      <ResponsiveDialog open={catalogDialogOpen} onOpenChange={setCatalogDialogOpen}>
        <ResponsiveDialogContent closeLabel={t.common.close}>
          <ResponsiveDialogHeader>
            <ResponsiveDialogTitle>
              {editingCatalog ? t.common.edit : t.connections.zaloSettings.newCatalogAction}
            </ResponsiveDialogTitle>
          </ResponsiveDialogHeader>
          <ResponsiveDialogBody>
            <form id="zalo-catalog-form" onSubmit={(e) => void handleSaveCatalog(e)}>
              <FieldGroup>
                <Field>
                  <FieldLabel htmlFor="zalo-catalog-name">
                    {t.connections.zaloSettings.catalogNameLabel}
                  </FieldLabel>
                  <Input
                    id="zalo-catalog-name"
                    required
                    value={catalogName}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={blockImeEnter}
                    onChange={(e) => setCatalogName(e.target.value)}
                  />
                </Field>
              </FieldGroup>
            </form>
          </ResponsiveDialogBody>
          <ResponsiveDialogFooter showCloseButton closeLabel={t.common.cancel}>
            <Button
              type="submit"
              form="zalo-catalog-form"
              variant="brand"
              disabled={savingCatalog}
            >
              {savingCatalog ? <Spinner data-icon="inline-start" /> : null}
              <span>{t.common.save}</span>
            </Button>
          </ResponsiveDialogFooter>
        </ResponsiveDialogContent>
      </ResponsiveDialog>

      {/* Product Dialog */}
      <ResponsiveDialog open={productDialogOpen} onOpenChange={setProductDialogOpen}>
        <ResponsiveDialogContent closeLabel={t.common.close}>
          <ResponsiveDialogHeader>
            <ResponsiveDialogTitle>
              {editingProduct ? t.common.edit : t.connections.zaloSettings.newProductAction}
            </ResponsiveDialogTitle>
          </ResponsiveDialogHeader>
          <ResponsiveDialogBody>
            <form id="zalo-product-form" onSubmit={(e) => void handleSaveProduct(e)}>
              <FieldGroup>
                <Field>
                  <FieldLabel htmlFor="zalo-prod-catalog">
                    {t.connections.zaloSettings.catalogsHeading}
                  </FieldLabel>
                  <Select
                    items={catalogSelectItems}
                    value={prodCatalogId}
                    onValueChange={(val) => {
                      if (val !== null) setProdCatalogId(val);
                    }}
                  >
                    <SelectTrigger id="zalo-prod-catalog" className="w-full">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        {catalogSelectItems.map((item) => (
                          <SelectItem key={item.value} value={item.value}>
                            {item.label}
                          </SelectItem>
                        ))}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </Field>

                <Field>
                  <FieldLabel htmlFor="zalo-prod-name">
                    {t.connections.zaloSettings.productNameLabel}
                  </FieldLabel>
                  <Input
                    id="zalo-prod-name"
                    required
                    value={prodName}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={blockImeEnter}
                    onChange={(e) => setProdName(e.target.value)}
                  />
                </Field>

                <Field>
                  <FieldLabel htmlFor="zalo-prod-price">
                    {t.connections.zaloSettings.productPriceLabel}
                  </FieldLabel>
                  <Input
                    id="zalo-prod-price"
                    required
                    className="tabular-nums"
                    value={prodPrice}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={blockImeEnter}
                    onChange={(e) => setProdPrice(e.target.value)}
                  />
                </Field>

                <Field>
                  <FieldLabel htmlFor="zalo-prod-desc">
                    {t.connections.zaloSettings.productDescLabel}
                  </FieldLabel>
                  <Textarea
                    id="zalo-prod-desc"
                    rows={3}
                    value={prodDesc}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={blockImeEnter}
                    onChange={(e) => setProdDesc(e.target.value)}
                  />
                </Field>

                <Field>
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <FieldLabel htmlFor="zalo-prod-photo-upload">
                      {t.connections.zaloSettings.uploadProductPhotoAction}
                    </FieldLabel>
                    <input
                      ref={productPhotoInputRef}
                      id="zalo-prod-photo-upload"
                      type="file"
                      accept="image/jpeg,image/png,image/webp"
                      className="sr-only"
                      onChange={(e) => void handleProductPhotoSelected(e)}
                    />
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      disabled={uploadingPhoto}
                      onClick={() => productPhotoInputRef.current?.click()}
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
                    <div className="flex flex-wrap gap-2 pt-2">
                      {prodPhotos.map((url, idx) => (
                        <div key={`${url}-${idx}`} className="relative">
                          <Avatar className="size-14 rounded-xl border border-border">
                            <AvatarImage src={url} alt={prodName || t.connections.zaloSettings.productNameLabel} />
                            <AvatarFallback className="rounded-xl">
                              <PackageIcon aria-hidden="true" />
                            </AvatarFallback>
                          </Avatar>
                          <Button
                            type="button"
                            variant="secondary"
                            size="icon-xs"
                            className="absolute -top-1.5 -end-1.5 rounded-full"
                            aria-label={t.common.delete}
                            onClick={() =>
                              setProdPhotos((prev) => prev.filter((_, i) => i !== idx))
                            }
                          >
                            <XIcon aria-hidden="true" />
                          </Button>
                        </div>
                      ))}
                    </div>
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
              disabled={savingProduct}
            >
              {savingProduct ? <Spinner data-icon="inline-start" /> : null}
              <span>{t.common.save}</span>
            </Button>
          </ResponsiveDialogFooter>
        </ResponsiveDialogContent>
      </ResponsiveDialog>

      {/* Delete Confirmation AlertDialog */}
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
