import * as React from "react";
import {
  CopyIcon,
  LandmarkIcon,
  PencilIcon,
  PlusIcon,
  TrashIcon,
} from "lucide-react";
import { ConfirmAlertDialog } from "@/components/confirm-alert-dialog";
import { CopyButton, useCopyToClipboard } from "@/components/copy-button";
import { ListPagination } from "@/components/list-pagination";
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
  SearchableCombobox,
  type SearchableComboboxOption,
} from "@/components/searchable-combobox";
import { Avatar, AvatarFallback, AvatarImage } from "@/components/ui/avatar";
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
  ItemDescription,
  ItemGroup,
  ItemMedia,
  ItemTitle,
} from "@/components/ui/item";
import { Kbd, KbdGroup } from "@/components/ui/kbd";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { toast } from "@/components/ui/toast";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import { useMenuDialogFocusHandoff } from "@/hooks/use-menu-dialog-focus-handoff";
import { interpolate, useI18n } from "@/i18n/context";
import { formatNumber } from "@/i18n/formatters";
import {
  zaloApi,
  type ZaloBankAccountDTO,
  type ZaloBankInfoDTO,
} from "@/lib/api-zalo";
import { initialsFromName } from "@/lib/initials";
import { sanitizeImageSrc } from "@/lib/media-url";
import { SUBMIT_SHORTCUT_KEYS } from "@/lib/shortcuts";

const PAGE_SIZE = 10;

export function ZaloBanksSection({
  accountId,
  banks,
  bankAccounts,
  banksError,
  onRetry,
  onBankAccountsChange,
  onCompositionEnd,
  blockImeEnter,
}: {
  accountId: string;
  banks: ZaloBankInfoDTO[];
  bankAccounts: ZaloBankAccountDTO[];
  banksError: string | null;
  onRetry: () => void;
  onBankAccountsChange: React.Dispatch<React.SetStateAction<ZaloBankAccountDTO[]>>;
  onCompositionEnd: React.CompositionEventHandler<HTMLElement>;
  blockImeEnter: (e: React.KeyboardEvent<HTMLElement>) => void;
}) {
  const { locale, t } = useI18n();
  const { onCompositionEnd: onFormCompositionEnd, isImeComposing } = useImeEnterGuard();
  const { copy } = useCopyToClipboard();
  const { runDialogAction, menuFinalFocus } = useMenuDialogFocusHandoff();

  const [page, setPage] = React.useState(1);
  const [dialogOpen, setDialogOpen] = React.useState(false);
  const [editingBank, setEditingBank] = React.useState<ZaloBankAccountDTO | null>(null);
  const [bankBin, setBankBin] = React.useState<string | null>(null);
  const [bankNumber, setBankNumber] = React.useState("");
  const [bankHolder, setBankHolder] = React.useState("");
  const [bankIsDefault, setBankIsDefault] = React.useState(false);
  const [touched, setTouched] = React.useState<{ number?: boolean; holder?: boolean }>({});
  const [errors, setErrors] = React.useState<{
    bin?: string;
    number?: string;
    holder?: string;
  }>({});
  const [saving, setSaving] = React.useState(false);
  const [deleteTarget, setDeleteTarget] = React.useState<ZaloBankAccountDTO | null>(null);
  const [deleting, setDeleting] = React.useState(false);

  const bankSelectRef = React.useRef<HTMLInputElement | null>(null);
  const bankNumberRef = React.useRef<HTMLInputElement | null>(null);
  const bankHolderRef = React.useRef<HTMLInputElement | null>(null);

  React.useEffect(() => {
    setPage(1);
    setDialogOpen(false);
    setDeleteTarget(null);
  }, [accountId]);

  const totalPages = Math.max(1, Math.ceil(bankAccounts.length / PAGE_SIZE));
  const safePage = Math.min(page, totalPages);

  React.useEffect(() => {
    if (page > totalPages) {
      setPage(totalPages);
    }
  }, [page, totalPages]);

  const paginatedAccounts = React.useMemo(() => {
    const start = (safePage - 1) * PAGE_SIZE;
    return bankAccounts.slice(start, start + PAGE_SIZE);
  }, [bankAccounts, safePage]);

  const bankComboboxItems = React.useMemo<SearchableComboboxOption[]>(
    () =>
      banks.map((b) => ({
        value: b.bin,
        label: b.short_name ? `${b.short_name} — ${b.name}` : b.name,
        description: interpolate(t.connections.zaloSettings.bankBinLabel, { bin: b.bin }),
        keywords: `${b.short_name ?? ""} ${b.name} ${b.bin}`,
      })),
    [banks, t.connections.zaloSettings.bankBinLabel],
  );

  const bankMap = React.useMemo(() => {
    const map = new Map<string, ZaloBankInfoDTO>();
    for (const b of banks) {
      map.set(b.bin, b);
    }
    return map;
  }, [banks]);

  const openCreate = () => {
    setEditingBank(null);
    setBankBin(banks[0]?.bin ?? null);
    setBankNumber("");
    setBankHolder("");
    setBankIsDefault(bankAccounts.length === 0);
    setTouched({});
    setErrors({});
    setDialogOpen(true);
  };

  const openEdit = (acc: ZaloBankAccountDTO) => {
    setEditingBank(acc);
    setBankBin(acc.bin || null);
    setBankNumber(acc.bank_number);
    setBankHolder(acc.holder_name);
    setBankIsDefault(acc.is_default);
    setTouched({});
    setErrors({});
    setDialogOpen(true);
  };

  const handleSave = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const num = bankNumber.trim();
    const holder = bankHolder.trim();
    const nextErrors: { bin?: string; number?: string; holder?: string } = {};
    if (!bankBin) nextErrors.bin = t.common.fieldRequired;
    if (!num) nextErrors.number = t.common.fieldRequired;
    if (!holder) nextErrors.holder = t.common.fieldRequired;
    if (Object.keys(nextErrors).length > 0 || !bankBin) {
      setErrors(nextErrors);
      if (nextErrors.bin) bankSelectRef.current?.focus();
      else if (nextErrors.number) bankNumberRef.current?.focus();
      else if (nextErrors.holder) bankHolderRef.current?.focus();
      return;
    }

    setErrors({});
    setSaving(true);
    try {
      const resolvedBank = bankMap.get(bankBin);
      if (editingBank) {
        const res = await zaloApi.account.updateBankAccount(accountId, editingBank.id, {
          bin: bankBin,
          bank_number: num,
          holder_name: holder,
          is_default: bankIsDefault,
        });
        const merged: ZaloBankAccountDTO = {
          ...res.bank_account,
          bank_name:
            res.bank_account.bank_name ||
            resolvedBank?.short_name ||
            resolvedBank?.name ||
            editingBank.bank_name,
        };
        onBankAccountsChange((prev) =>
          prev.map((item) => {
            if (item.id === editingBank.id) return merged;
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
        const created: ZaloBankAccountDTO = {
          ...res.bank_account,
          bank_name:
            res.bank_account.bank_name ||
            resolvedBank?.short_name ||
            resolvedBank?.name ||
            "",
        };
        onBankAccountsChange((prev) => {
          const base = bankIsDefault ? prev.map((i) => ({ ...i, is_default: false })) : prev;
          return [...base, created];
        });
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
      await zaloApi.account.deleteBankAccount(accountId, deleteTarget.id);
      onBankAccountsChange((prev) => prev.filter((item) => item.id !== deleteTarget.id));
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
        {bankAccounts.length > 0 ? (
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={banks.length === 0}
            onClick={openCreate}
          >
            <PlusIcon data-icon="inline-start" aria-hidden="true" />
            <span>{t.connections.zaloSettings.addBankAccountAction}</span>
          </Button>
        ) : null}
      </div>

      {banksError ? (
        <LoadErrorAlert message={banksError} onRetry={onRetry} />
      ) : bankAccounts.length === 0 ? (
        <Empty size="sm">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <LandmarkIcon aria-hidden="true" />
            </EmptyMedia>
            <EmptyTitle>{t.connections.zaloSettings.noBanksTitle}</EmptyTitle>
            <EmptyDescription>{t.connections.zaloSettings.noBanksDescription}</EmptyDescription>
          </EmptyHeader>
          {banks.length > 0 ? (
            <EmptyContent>
              <Button type="button" variant="outline" size="sm" onClick={openCreate}>
                <PlusIcon data-icon="inline-start" aria-hidden="true" />
                <span>{t.connections.zaloSettings.addBankAccountAction}</span>
              </Button>
            </EmptyContent>
          ) : null}
        </Empty>
      ) : (
        <div className="flex flex-col gap-3">
          <ItemGroup className="gap-2">
            {paginatedAccounts.map((acc) => {
              const bankInfo = bankMap.get(acc.bin);
              const bankTitle = bankInfo?.short_name || acc.bank_name || acc.bin;
              const logoSrc = sanitizeImageSrc(bankInfo?.logo_url);
              return (
                <ContextMenu key={acc.id}>
                  <ContextMenuTrigger
                    className="select-text"
                    render={<Item variant="muted" size="sm" />}
                  >
                  <ItemMedia>
                    <Avatar size="lg">
                      {logoSrc ? <AvatarImage src={logoSrc} alt={bankTitle} /> : null}
                      <AvatarFallback>{initialsFromName(bankTitle)}</AvatarFallback>
                    </Avatar>
                  </ItemMedia>
                  <ItemContent className="min-w-0">
                    <ItemTitle>
                      <span className="truncate">{bankTitle}</span>
                      {acc.is_default ? (
                        <Badge variant="secondary">
                          {t.connections.zaloSettings.bankDefaultBadge}
                        </Badge>
                      ) : null}
                    </ItemTitle>
                    <ItemDescription className="flex flex-wrap items-center gap-1">
                      <span className="font-mono tabular-nums">{acc.bank_number}</span>
                      <CopyButton value={acc.bank_number} label={t.inbox.copyAccountNumber} />
                      <span aria-hidden="true">·</span>
                      <span>{acc.holder_name}</span>
                    </ItemDescription>
                  </ItemContent>
                  <ItemActions>
                    <Tooltip>
                      <TooltipTrigger
                        render={
                          <Button
                            type="button"
                            variant="ghost"
                            size="icon-sm"
                            aria-label={interpolate(t.common.editItemAria, { name: bankTitle })}
                            onClick={() => openEdit(acc)}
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
                            aria-label={interpolate(t.common.deleteItemAria, { name: bankTitle })}
                            onClick={() => setDeleteTarget(acc)}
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
                      <ContextMenuLabel className="truncate">{bankTitle}</ContextMenuLabel>
                    </ContextMenuGroup>
                    <ContextMenuSeparator />
                    <ContextMenuGroup>
                      <ContextMenuItem onClick={() => void copy(acc.bank_number)}>
                        <CopyIcon aria-hidden="true" />
                        <span>{t.inbox.copyAccountNumber}</span>
                      </ContextMenuItem>
                      <ContextMenuItem onClick={() => runDialogAction(() => openEdit(acc))}>
                        <PencilIcon aria-hidden="true" />
                        <span>{t.common.edit}</span>
                      </ContextMenuItem>
                    </ContextMenuGroup>
                    <ContextMenuSeparator />
                    <ContextMenuGroup>
                      <ContextMenuItem
                        variant="destructive"
                        onClick={() => runDialogAction(() => setDeleteTarget(acc))}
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
            totalItems={bankAccounts.length}
            onPageChange={setPage}
          />
        </div>
      )}

      <ResponsiveDialog open={dialogOpen} busy={saving} onOpenChange={setDialogOpen}>
        <ResponsiveDialogContent initialFocus={bankSelectRef}>
          <ResponsiveDialogHeader>
            <ResponsiveDialogTitle>
              {editingBank ? t.common.edit : t.connections.zaloSettings.addBankAccountAction}
            </ResponsiveDialogTitle>
            <ResponsiveDialogDescription>
              {t.connections.zaloSettings.bankDialogDescription}
            </ResponsiveDialogDescription>
          </ResponsiveDialogHeader>
          <ResponsiveDialogBody>
            <form
              id="zalo-bank-form"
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
                  data-invalid={errors.bin ? true : undefined}
                  data-disabled={saving || undefined}
                >
                  <FieldLabel htmlFor="zalo-bank-bin">
                    {t.connections.zaloSettings.bankSelectLabel}
                  </FieldLabel>
                  <SearchableCombobox
                    id="zalo-bank-bin"
                    inputRef={bankSelectRef}
                    items={bankComboboxItems}
                    value={bankBin}
                    disabled={saving}
                    invalid={Boolean(errors.bin)}
                    describedBy={errors.bin ? "zalo-bank-bin-error" : undefined}
                    placeholder={t.common.selectOptionPlaceholder}
                    onValueChange={(val) => {
                      setBankBin(val);
                      if (errors.bin && val) {
                        setErrors((prev) => {
                          const next = { ...prev };
                          delete next.bin;
                          return next;
                        });
                      }
                    }}
                  />
                  {errors.bin ? <FieldError id="zalo-bank-bin-error">{errors.bin}</FieldError> : null}
                </Field>

                <Field
                  data-invalid={errors.number ? true : undefined}
                  data-disabled={saving || undefined}
                >
                  <FieldLabel htmlFor="zalo-bank-number">
                    {t.connections.zaloSettings.bankNumberLabel}
                  </FieldLabel>
                  <Input
                    ref={bankNumberRef}
                    id="zalo-bank-number"
                    required
                    disabled={saving}
                    inputMode="numeric"
                    autoCorrect="off"
                    autoCapitalize="none"
                    spellCheck={false}
                    className="font-mono"
                    value={bankNumber}
                    aria-invalid={Boolean(errors.number)}
                    aria-describedby={errors.number ? "zalo-bank-number-error" : undefined}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={blockImeEnter}
                    onChange={(e) => {
                      setBankNumber(e.target.value);
                      setTouched((prev) => (prev.number ? prev : { ...prev, number: true }));
                      if (errors.number && e.target.value.trim()) {
                        setErrors((prev) => {
                          const next = { ...prev };
                          delete next.number;
                          return next;
                        });
                      }
                    }}
                    onBlur={() => {
                      if (touched.number && !bankNumber.trim()) {
                        setErrors((prev) => ({ ...prev, number: t.common.fieldRequired }));
                      }
                    }}
                  />
                  {errors.number ? (
                    <FieldError id="zalo-bank-number-error">{errors.number}</FieldError>
                  ) : null}
                </Field>

                <Field
                  data-invalid={errors.holder ? true : undefined}
                  data-disabled={saving || undefined}
                >
                  <FieldLabel htmlFor="zalo-bank-holder">
                    {t.connections.zaloSettings.bankHolderLabel}
                  </FieldLabel>
                  <Input
                    ref={bankHolderRef}
                    id="zalo-bank-holder"
                    required
                    disabled={saving}
                    value={bankHolder}
                    aria-invalid={Boolean(errors.holder)}
                    aria-describedby={errors.holder ? "zalo-bank-holder-error" : undefined}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={blockImeEnter}
                    onChange={(e) => {
                      setBankHolder(e.target.value);
                      setTouched((prev) => (prev.holder ? prev : { ...prev, holder: true }));
                      if (errors.holder && e.target.value.trim()) {
                        setErrors((prev) => {
                          const next = { ...prev };
                          delete next.holder;
                          return next;
                        });
                      }
                    }}
                    onBlur={() => {
                      if (touched.holder && !bankHolder.trim()) {
                        setErrors((prev) => ({ ...prev, holder: t.common.fieldRequired }));
                      }
                    }}
                  />
                  {errors.holder ? (
                    <FieldError id="zalo-bank-holder-error">{errors.holder}</FieldError>
                  ) : null}
                </Field>

                <Field
                  orientation="horizontal"
                  data-disabled={saving || undefined}
                  className="items-center justify-between"
                >
                  <FieldLabel htmlFor="zalo-bank-default">
                    {t.connections.zaloSettings.bankDefaultBadge}
                  </FieldLabel>
                  <Switch
                    id="zalo-bank-default"
                    disabled={saving}
                    checked={bankIsDefault}
                    onCheckedChange={setBankIsDefault}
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
            <Button type="submit" form="zalo-bank-form" variant="brand" disabled={saving}>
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
                name: deleteTarget.bank_name || deleteTarget.bin,
              })
            : t.common.confirmDeleteTitle
        }
        description={t.common.confirmDeleteDescription}
        confirmIcon={<TrashIcon data-icon="inline-start" aria-hidden="true" />}
        busy={deleting}
        onConfirm={confirmDelete}
      />
    </section>
  );
}
