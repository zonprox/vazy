import * as React from "react";
import {
  CheckIcon,
  CreditCardIcon,
  DownloadIcon,
  EyeIcon,
  EyeOffIcon,
  ImageOffIcon,
  Link2Icon,
  LockIcon,
  PlusIcon,
  RefreshCwIcon,
  SearchIcon,
  ShieldAlertIcon,
  ShieldCheckIcon,
  StickerIcon,
  TrashIcon,
} from "lucide-react";
import { AccountColorDot } from "@/components/account-badge";
import { ConfirmAlertDialog } from "@/components/confirm-alert-dialog";
import { ContactName, formatContactNameText } from "@/components/contact-name";
import {
  DateTimePicker,
  epochToLocalDateTimeInput,
  localDateTimeInputToEpochSec,
} from "@/components/date-picker";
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
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import {
  Carousel,
  type CarouselApi,
  CarouselContent,
  CarouselItem,
  CarouselNext,
  CarouselPrevious,
} from "@/components/ui/carousel";
import { Checkbox } from "@/components/ui/checkbox";
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import {
  Field,
  FieldContent,
  FieldDescription,
  FieldError,
  FieldGroup,
  FieldLabel,
  FieldLegend,
  FieldSet,
  FieldTitle,
} from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupInput,
  InputGroupText,
} from "@/components/ui/input-group";
import {
  InputOTP,
  InputOTPGroup,
  InputOTPSlot,
  REGEXP_ONLY_DIGITS,
} from "@/components/ui/input-otp";
import { ItemButton, ItemContent, ItemDescription, ItemGroup, ItemMedia, ItemTitle } from "@/components/ui/item";
import { Kbd, KbdGroup } from "@/components/ui/kbd";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { ScrollArea } from "@/components/ui/scroll-area";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { SectionLoadingSkeleton } from "@/components/loading-state";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { toast } from "@/components/ui/toast";
import { Toggle } from "@/components/ui/toggle";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { SearchInput } from "@/components/search-input";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import { usePrefersReducedMotion } from "@/hooks/use-prefers-reduced-motion";
import { interpolate, useI18n } from "@/i18n/context";
import { formatFileSize, formatNumber } from "@/i18n/formatters";
import { api, type InboxThreadDTO, type TaskPriority, type ZaloAccountDTO } from "@/lib/api";
import {
  zaloApi,
  type CustomStickerPreviewDTO,
  type LinkPreviewDTO,
  type URLScanResultDTO,
  type ZaloBankAccountDTO,
  type ZaloBankInfoDTO,
  type ZaloContactDTO,
} from "@/lib/api-zalo";
import {
  validateCustomStickerUrl,
  type CustomStickerUrlErrorCode,
} from "@/lib/custom-sticker-url";
import { initialsFromName } from "@/lib/initials";
import { sanitizeImageSrc, sanitizeSameOriginMediaUrl } from "@/lib/media-url";
import { matchesSearchQuery } from "@/lib/search-normalize";
import { SUBMIT_SHORTCUT_KEYS } from "@/lib/shortcuts";
import { invalidateCache } from "@/lib/swr-cache";
import {
  contactDisplayName,
  resolveMyCloudDisplayName,
  type ComposerModalKind,
  type ConfirmActionState,
  type HiddenPinIntent,
  type MediaLightboxItem,
} from "./types";

// ============================================================================
// Hidden Chat PIN Modal (Memory-only PIN — zero browser/DB persistence)
// ============================================================================

export function HiddenPinDialog({
  intent,
  errorText,
  onClose,
  onSubmitPin,
  onResetPin,
}: {
  intent: HiddenPinIntent | null;
  errorText: string | null;
  onClose: () => void;
  onSubmitPin: (intent: HiddenPinIntent, pin: string) => Promise<void>;
  onResetPin: () => void;
}) {
  const { t } = useI18n();
  const [pinValue, setPinValue] = React.useState("");
  const [showPin, setShowPin] = React.useState(false);
  const [submitting, setSubmitting] = React.useState(false);

  React.useEffect(() => {
    if (!intent) {
      setPinValue("");
      setShowPin(false);
    }
  }, [intent]);

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!intent || pinValue.trim().length < 4 || submitting) return;
    setSubmitting(true);
    try {
      await onSubmitPin(intent, pinValue.trim());
      setPinValue("");
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <ResponsiveDialog
      open={intent !== null}
      busy={submitting}
      onOpenChange={(open) => !open && onClose()}
    >
      <ResponsiveDialogContent className="sm:max-w-sm">
        <ResponsiveDialogHeader>
          <ResponsiveDialogTitle className="flex items-center gap-2">
            <LockIcon aria-hidden="true" className="shrink-0 text-brand-text" />
            <span>{t.inbox.hiddenPinTitle}</span>
          </ResponsiveDialogTitle>
          <ResponsiveDialogDescription>{t.inbox.hiddenPinDescription}</ResponsiveDialogDescription>
        </ResponsiveDialogHeader>
        <ResponsiveDialogBody>
          <form id="hidden-chat-pin-form" noValidate onSubmit={(e) => void handleSubmit(e)}>
            <FieldGroup>
              <Field
                data-invalid={errorText ? true : undefined}
                data-disabled={submitting || undefined}
              >
                <FieldLabel htmlFor="hidden-chat-pin-input">{t.inbox.hiddenPinTitle}</FieldLabel>
                <div className="flex items-center gap-2">
                  <InputOTP
                    id="hidden-chat-pin-input"
                    maxLength={4}
                    pattern={REGEXP_ONLY_DIGITS}
                    type={showPin ? "text" : "password"}
                    inputMode="numeric"
                    autoComplete="off"
                    disabled={submitting}
                    placeholder={t.inbox.hiddenPinPlaceholder}
                    value={pinValue}
                    aria-invalid={Boolean(errorText)}
                    aria-describedby={errorText ? "hidden-chat-pin-error" : undefined}
                    onChange={setPinValue}
                  >
                    <InputOTPGroup>
                      <InputOTPSlot index={0} masked={!showPin} />
                      <InputOTPSlot index={1} masked={!showPin} />
                      <InputOTPSlot index={2} masked={!showPin} />
                      <InputOTPSlot index={3} masked={!showPin} />
                    </InputOTPGroup>
                  </InputOTP>
                  <Tooltip>
                    <TooltipTrigger
                      render={
                        <Toggle
                          variant="default"
                          size="sm"
                          disabled={submitting}
                          pressed={showPin}
                          onPressedChange={setShowPin}
                          aria-label={t.inbox.showPinLabel}
                        />
                      }
                    >
                      {showPin ? (
                        <EyeOffIcon aria-hidden="true" />
                      ) : (
                        <EyeIcon aria-hidden="true" />
                      )}
                    </TooltipTrigger>
                    <TooltipContent>
                      {showPin ? t.common.hideValue : t.common.showValue}
                    </TooltipContent>
                  </Tooltip>
                </div>
                {errorText ? <FieldError id="hidden-chat-pin-error">{errorText}</FieldError> : null}
              </Field>
            </FieldGroup>
          </form>
        </ResponsiveDialogBody>
        <ResponsiveDialogFooter showCloseButton closeLabel={t.common.cancel}>
          {intent?.mode === "unlock_filter" || intent?.mode === "set_pin" ? (
            <Button
              type="button"
              variant="ghost"
              disabled={submitting}
              className="sm:me-auto"
              onClick={onResetPin}
            >
              {t.inbox.hiddenPinResetAction}
            </Button>
          ) : null}
          <Button
            type="submit"
            form="hidden-chat-pin-form"
            variant="brand"
            disabled={submitting || pinValue.trim().length < 4}
          >
            {submitting ? <Spinner data-icon="inline-start" /> : null}
            <span>
              {intent?.mode === "set_pin"
                ? t.inbox.hiddenPinSetAction
                : t.inbox.hiddenPinUnlockAction}
            </span>
          </Button>
        </ResponsiveDialogFooter>
      </ResponsiveDialogContent>
    </ResponsiveDialog>
  );
}

// ============================================================================
// New Chat Dialog & New Group Dialog
// ============================================================================

export function NewChatDialog({
  open,
  accounts,
  defaultAccountId,
  friendsByAccount,
  onClose,
  onStartChat,
}: {
  open: boolean;
  accounts: ZaloAccountDTO[];
  defaultAccountId: string | null;
  friendsByAccount: Record<string, ZaloContactDTO[]>;
  onClose: () => void;
  onStartChat: (accountId: string, contact: ZaloContactDTO) => void;
}) {
  const { t } = useI18n();
  const [accountId, setAccountId] = React.useState(defaultAccountId ?? accounts[0]?.id ?? "");
  const [query, setQuery] = React.useState("");
  const [remoteResults, setRemoteResults] = React.useState<ZaloContactDTO[]>([]);
  const [searching, setSearching] = React.useState(false);
  const prevOpenRef = React.useRef(false);
  const lookupSeqRef = React.useRef(0);

  React.useEffect(() => {
    const justOpened = open && !prevOpenRef.current;
    prevOpenRef.current = open;
    if (justOpened) {
      lookupSeqRef.current += 1;
      setAccountId(defaultAccountId ?? accounts[0]?.id ?? "");
      setQuery("");
      setRemoteResults([]);
      setSearching(false);
    } else if (!open) {
      lookupSeqRef.current += 1;
      setSearching(false);
    }
  }, [open, defaultAccountId, accounts]);

  React.useEffect(() => {
    lookupSeqRef.current += 1;
    setRemoteResults([]);
    setSearching(false);
  }, [accountId]);

  const friends = friendsByAccount[accountId] ?? [];
  const filteredFriends = React.useMemo(() => {
    if (!query.trim()) return friends.slice(0, 40);
    return friends.filter((f) =>
      matchesSearchQuery(
        query,
        contactDisplayName(f),
        f.zalo_name,
        f.alias,
        f.phone_number,
        f.username,
        f.user_id,
      ),
    );
  }, [friends, query]);

  const handleLookup = async () => {
    const trimmed = query.trim();
    const targetAccountId = accountId;
    if (!trimmed || !targetAccountId || searching) return;
    const seq = ++lookupSeqRef.current;
    setSearching(true);
    try {
      const isPhone = /^[0-9+]{8,15}$/.test(trimmed);
      const res = await zaloApi.contacts.search(
        targetAccountId,
        isPhone ? { phone: trimmed } : { username: trimmed },
      );
      if (lookupSeqRef.current !== seq) return;
      setRemoteResults(res);
    } catch (err) {
      if (lookupSeqRef.current !== seq) return;
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      if (lookupSeqRef.current === seq) {
        setSearching(false);
      }
    }
  };

  const accountItems = React.useMemo(
    () => accounts.map((a) => ({ value: a.id, label: a.label || a.display_name || a.id })),
    [accounts],
  );

  const listToRender = remoteResults.length > 0 ? remoteResults : filteredFriends;

  return (
    <ResponsiveDialog open={open} onOpenChange={(v) => !v && onClose()}>
      <ResponsiveDialogContent className="sm:max-w-md">
        <ResponsiveDialogHeader>
          <ResponsiveDialogTitle>{t.inbox.newChatTitle}</ResponsiveDialogTitle>
          <ResponsiveDialogDescription>{t.inbox.selectContactsLabel}</ResponsiveDialogDescription>
        </ResponsiveDialogHeader>
        <ResponsiveDialogBody className="flex flex-col gap-3">
          {accounts.length > 1 ? (
            <FieldGroup>
              <Field>
                <FieldLabel htmlFor="new-chat-account-select">{t.tasks.accountField}</FieldLabel>
                <Select
                  items={accountItems}
                  value={accountId}
                  onValueChange={(val) => {
                    if (val) setAccountId(val);
                  }}
                >
                  <SelectTrigger id="new-chat-account-select" className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      {accounts.map((acc) => (
                        <SelectItem key={acc.id} value={acc.id}>
                          <AccountColorDot colorTag={acc.color_tag} />
                          <span className="truncate">{acc.label || acc.display_name || acc.id}</span>
                        </SelectItem>
                      ))}
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </Field>
            </FieldGroup>
          ) : null}

          <SearchInput
            value={query}
            onValueChange={(next) => {
              setQuery(next);
              if (!next.trim()) setRemoteResults([]);
            }}
            placeholder={t.contacts.phonePlaceholder}
            ariaLabel={t.common.search}
            onSubmitEnter={() => void handleLookup()}
            trailingAddon={
              <InputGroupAddon align="inline-end">
                <Tooltip>
                  <TooltipTrigger
                    render={
                      <InputGroupButton
                        type="button"
                        size="icon-xs"
                        aria-label={t.contacts.searchAction}
                        disabled={searching || !query.trim() || !accountId}
                        onClick={() => void handleLookup()}
                      />
                    }
                  >
                    {searching ? <Spinner /> : <SearchIcon aria-hidden="true" />}
                  </TooltipTrigger>
                  <TooltipContent>{t.contacts.searchAction}</TooltipContent>
                </Tooltip>
              </InputGroupAddon>
            }
          />

          <ScrollArea className="max-h-64" viewportClassName="scroll-fade-y">
            {listToRender.length === 0 ? (
              <Empty size="sm">
                <EmptyHeader>
                  <EmptyMedia variant="icon">
                    <SearchIcon aria-hidden="true" />
                  </EmptyMedia>
                  <EmptyTitle>{t.inbox.noMatchesTitle}</EmptyTitle>
                  <EmptyDescription>{t.inbox.noMatchesDescription}</EmptyDescription>
                </EmptyHeader>
              </Empty>
            ) : (
              <ItemGroup className="gap-1.5 pe-1">
                {listToRender.map((contact) => {
                  const safeAvatar = sanitizeImageSrc(contact.avatar_url);
                  const displayName = contactDisplayName(contact);
                  return (
                    <ItemButton
                      key={contact.user_id}
                      size="xs"
                      variant="outline"
                      onClick={() => {
                        onStartChat(accountId, contact);
                        onClose();
                      }}
                    >
                      <ItemMedia>
                        <Avatar size="sm">
                          {safeAvatar ? <AvatarImage src={safeAvatar} alt="" /> : null}
                          <AvatarFallback>{initialsFromName(displayName)}</AvatarFallback>
                        </Avatar>
                      </ItemMedia>
                      <ItemContent>
                        <ItemTitle className="truncate">
                          <ContactName
                            displayName={contact.display_name}
                            alias={contact.alias}
                            originalName={contact.original_name}
                            zaloName={contact.zalo_name}
                            fallback={contact.user_id}
                            focusable={false}
                          />
                        </ItemTitle>
                        {contact.phone_number ? (
                          <ItemDescription className="text-xs tabular-nums">
                            {contact.phone_number}
                          </ItemDescription>
                        ) : null}
                      </ItemContent>
                    </ItemButton>
                  );
                })}
              </ItemGroup>
            )}
          </ScrollArea>
        </ResponsiveDialogBody>
        <ResponsiveDialogFooter showCloseButton closeLabel={t.common.close} />
      </ResponsiveDialogContent>
    </ResponsiveDialog>
  );
}

export function NewGroupDialog({
  open,
  accounts,
  defaultAccountId,
  friendsByAccount,
  onClose,
  onGroupCreated,
}: {
  open: boolean;
  accounts: ZaloAccountDTO[];
  defaultAccountId: string | null;
  friendsByAccount: Record<string, ZaloContactDTO[]>;
  onClose: () => void;
  onGroupCreated: (accountId: string, groupId: string) => void;
}) {
  const { t } = useI18n();
  const { onCompositionEnd, isImeComposing } = useImeEnterGuard();
  const [accountId, setAccountId] = React.useState(defaultAccountId ?? accounts[0]?.id ?? "");
  const [name, setName] = React.useState("");
  const [search, setSearch] = React.useState("");
  const [selectedIds, setSelectedIds] = React.useState<Set<string>>(new Set());
  const [creating, setCreating] = React.useState(false);
  const prevOpenRef = React.useRef(false);

  React.useEffect(() => {
    const justOpened = open && !prevOpenRef.current;
    prevOpenRef.current = open;
    if (justOpened) {
      setAccountId(defaultAccountId ?? accounts[0]?.id ?? "");
      setName("");
      setSearch("");
      setSelectedIds(new Set());
    }
  }, [open, defaultAccountId, accounts]);

  const friends = friendsByAccount[accountId] ?? [];
  const filteredFriends = React.useMemo(
    () =>
      friends.filter((f) =>
        matchesSearchQuery(
          search,
          contactDisplayName(f),
          f.zalo_name,
          f.alias,
          f.phone_number,
          f.user_id,
        ),
      ),
    [friends, search],
  );

  const accountItems = React.useMemo(
    () => accounts.map((a) => ({ value: a.id, label: a.label || a.display_name || a.id })),
    [accounts],
  );

  const toggleMember = (uid: string) => {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (next.has(uid)) next.delete(uid);
      else next.add(uid);
      return next;
    });
  };

  const handleCreate = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!accountId || !name.trim() || selectedIds.size === 0 || creating) return;
    setCreating(true);
    try {
      const res = await zaloApi.groups.create(accountId, {
        name: name.trim(),
        members: [...selectedIds],
      });
      onGroupCreated(accountId, res.group.group_id);
      onClose();
      toast.add({ title: t.inbox.createdToast, type: "success" });
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setCreating(false);
    }
  };

  return (
    <ResponsiveDialog open={open} busy={creating} onOpenChange={(v) => !v && onClose()}>
      <ResponsiveDialogContent className="sm:max-w-md">
        <ResponsiveDialogHeader>
          <ResponsiveDialogTitle>{t.inbox.newGroupTitle}</ResponsiveDialogTitle>
          <ResponsiveDialogDescription>{t.inbox.selectContactsLabel}</ResponsiveDialogDescription>
        </ResponsiveDialogHeader>
        <ResponsiveDialogBody>
          <form
            id="inbox-new-group-form"
            noValidate
            onCompositionEnd={onCompositionEnd}
            onKeyDown={(e) => {
              if (e.key === "Enter" && (e.metaKey || e.ctrlKey) && !isImeComposing(e) && !creating) {
                e.preventDefault();
                e.currentTarget.requestSubmit();
              }
            }}
            onSubmit={(e) => void handleCreate(e)}
            className="flex flex-col gap-4"
          >
            <FieldGroup className="gap-4">
              {accounts.length > 1 ? (
                <Field data-disabled={creating || undefined}>
                  <FieldLabel htmlFor="new-group-account-select">{t.tasks.accountField}</FieldLabel>
                  <Select
                    items={accountItems}
                    disabled={creating}
                    value={accountId}
                    onValueChange={(val) => {
                      if (val) {
                        setAccountId(val);
                        setSelectedIds(new Set());
                      }
                    }}
                  >
                    <SelectTrigger id="new-group-account-select" className="w-full">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        {accounts.map((acc) => (
                          <SelectItem key={acc.id} value={acc.id}>
                            <AccountColorDot colorTag={acc.color_tag} />
                            <span className="truncate">{acc.label || acc.display_name || acc.id}</span>
                          </SelectItem>
                        ))}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </Field>
              ) : null}

              <Field data-disabled={creating || undefined}>
                <FieldLabel htmlFor="new-group-name">{t.inbox.groupNameLabel}</FieldLabel>
                <Input
                  id="new-group-name"
                  disabled={creating}
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                  onCompositionEnd={onCompositionEnd}
                  onKeyDown={(e) => {
                    if (e.key === "Enter" && isImeComposing(e)) e.preventDefault();
                  }}
                />
              </Field>
            </FieldGroup>

            <FieldSet className="gap-3" disabled={creating}>
              <FieldLegend variant="label">{t.inbox.selectContactsLabel}</FieldLegend>
              <SearchInput
                value={search}
                onValueChange={setSearch}
                disabled={creating}
                placeholder={t.common.search}
              />
              {filteredFriends.length === 0 ? (
                <Empty size="sm">
                  <EmptyHeader>
                    <EmptyMedia variant="icon">
                      <SearchIcon aria-hidden="true" />
                    </EmptyMedia>
                    <EmptyTitle>{t.inbox.noMatchesTitle}</EmptyTitle>
                    <EmptyDescription>{t.inbox.noMatchesDescription}</EmptyDescription>
                  </EmptyHeader>
                </Empty>
              ) : (
                <ScrollArea className="max-h-52" viewportClassName="scroll-fade-y">
                  <FieldGroup className="gap-1.5 pe-1">
                    {filteredFriends.map((f) => {
                      const checked = selectedIds.has(f.user_id);
                      const cid = `inbox-new-grp-${f.user_id}`;
                      return (
                        <FieldLabel
                          key={f.user_id}
                          htmlFor={cid}
                          size="sm"
                          className="font-normal"
                        >
                          <Field
                            orientation="horizontal"
                            data-disabled={creating || undefined}
                            className="items-center"
                          >
                            <Checkbox
                              id={cid}
                              disabled={creating}
                              checked={checked}
                              onCheckedChange={() => toggleMember(f.user_id)}
                            />
                            <Avatar size="sm" className="shrink-0">
                              {sanitizeImageSrc(f.avatar_url) ? (
                                <AvatarImage src={sanitizeImageSrc(f.avatar_url)} alt="" />
                              ) : null}
                              <AvatarFallback>{initialsFromName(contactDisplayName(f))}</AvatarFallback>
                            </Avatar>
                            <ContactName
                              displayName={f.display_name}
                              alias={f.alias}
                              originalName={f.original_name}
                              zaloName={f.zalo_name}
                              fallback={f.user_id}
                              focusable={false}
                              className="min-w-0 flex-1 text-sm"
                            />
                          </Field>
                        </FieldLabel>
                      );
                    })}
                  </FieldGroup>
                </ScrollArea>
              )}
            </FieldSet>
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
            form="inbox-new-group-form"
            variant="brand"
            disabled={creating || !name.trim() || selectedIds.size === 0}
          >
            {creating ? <Spinner data-icon="inline-start" /> : null}
            <span>{t.inbox.createGroupAction}</span>
          </Button>
        </ResponsiveDialogFooter>
      </ResponsiveDialogContent>
    </ResponsiveDialog>
  );
}

// ============================================================================
// Composer Tool & Action Modals (Forward, Link, Card, BankCard, Poll, Note, Reminder, Task, Report)
// ============================================================================

export function ComposerToolsDialog({
  modal,
  thread,
  threads,
  friends,
  onClose,
  onSuccessRefresh,
  onMessageAppended,
  onSendCustomStickerUrl,
  onForwardComplete,
}: {
  modal: ComposerModalKind | null;
  thread: InboxThreadDTO | null;
  threads: InboxThreadDTO[];
  friends: ZaloContactDTO[];
  onClose: () => void;
  onSuccessRefresh: () => void;
  onMessageAppended: () => void;
  onSendCustomStickerUrl?: ((url: string) => Promise<void>) | undefined;
  onForwardComplete?: ((succeededIds: string[]) => void) | undefined;
}) {
  const { locale, t } = useI18n();
  const prefersReducedMotion = usePrefersReducedMotion();
  const { onCompositionEnd, isImeComposing } = useImeEnterGuard();
  const [submitting, setSubmitting] = React.useState(false);

  // Forward state
  const [forwardTargets, setForwardTargets] = React.useState<Set<string>>(new Set());
  const [forwardSearch, setForwardSearch] = React.useState("");
  const [forwardNote, setForwardNote] = React.useState("");

  // Link state
  const [linkUrl, setLinkUrl] = React.useState("");
  const [linkPreview, setLinkPreview] = React.useState<LinkPreviewDTO | null>(null);
  const [linkScan, setLinkScan] = React.useState<URLScanResultDTO | null>(null);
  const [checkingLink, setCheckingLink] = React.useState(false);
  const inspectSeqRef = React.useRef(0);
  const latestLinkUrlRef = React.useRef(linkUrl);
  React.useLayoutEffect(() => {
    latestLinkUrlRef.current = linkUrl;
  });

  // Custom sticker link state
  const [stickerLinkUrl, setStickerLinkUrl] = React.useState("");
  const [stickerLinkTouched, setStickerLinkTouched] = React.useState(false);
  const [stickerLinkPreview, setStickerLinkPreview] =
    React.useState<CustomStickerPreviewDTO | null>(null);
  const [stickerLinkPreviewError, setStickerLinkPreviewError] = React.useState<string | null>(null);
  const [checkingStickerLink, setCheckingStickerLink] = React.useState(false);
  const stickerPreviewSeqRef = React.useRef(0);
  const stickerPreviewAbortRef = React.useRef<AbortController | null>(null);

  React.useEffect(() => {
    return () => {
      stickerPreviewAbortRef.current?.abort();
    };
  }, []);

  // Contact card state
  const [cardUserId, setCardUserId] = React.useState<string | null>(null);

  // Bank / VietQR state
  const [banks, setBanks] = React.useState<ZaloBankInfoDTO[]>([]);
  const [savedBankAccounts, setSavedBankAccounts] = React.useState<ZaloBankAccountDTO[]>([]);
  const [banksLoading, setBanksLoading] = React.useState(false);
  const [banksError, setBanksError] = React.useState<string | null>(null);
  const [banksReloadTick, setBanksReloadTick] = React.useState(0);
  const [selectedSavedBankId, setSelectedSavedBankId] = React.useState<string | null>(null);
  const [selectedBin, setSelectedBin] = React.useState<string | null>(null);
  const [bankNumber, setBankNumber] = React.useState("");
  const [bankHolder, setBankHolder] = React.useState("");
  const [bankAmount, setBankAmount] = React.useState("");
  const [bankNote, setBankNote] = React.useState("");

  // Poll state (stable option IDs)
  const pollOptionIdRef = React.useRef(2);
  const [pollQuestion, setPollQuestion] = React.useState("");
  const [pollOptions, setPollOptions] = React.useState<Array<{ id: string; text: string }>>([
    { id: "opt-1", text: "" },
    { id: "opt-2", text: "" },
  ]);
  const [pollMulti, setPollMulti] = React.useState(true);
  const [pollAllowAdd, setPollAllowAdd] = React.useState(true);
  const [pollAnonymous, setPollAnonymous] = React.useState(false);

  // Note state
  const [noteTitle, setNoteTitle] = React.useState("");
  const [notePin, setNotePin] = React.useState(true);

  // Reminder state
  const [reminderTitle, setReminderTitle] = React.useState("");
  const [reminderTime, setReminderTime] = React.useState("");
  const [reminderRepeat, setReminderRepeat] = React.useState("0");

  // Task state
  const [taskTitle, setTaskTitle] = React.useState("");
  const [taskPriority, setTaskPriority] = React.useState<TaskPriority>("medium");
  const [taskDueAt, setTaskDueAt] = React.useState("");

  // Report state
  const [reportReason, setReportReason] = React.useState("1");
  const [reportContent, setReportContent] = React.useState("");
  const [bankAmountTouched, setBankAmountTouched] = React.useState(false);

  // Retain last rendered modal+thread across close transition so Base UI exit animations & focus return work cleanly.
  const [lastActive, setLastActive] = React.useState<{
    modal: ComposerModalKind;
    thread: InboxThreadDTO;
  } | null>(modal && thread ? { modal, thread } : null);

  React.useEffect(() => {
    if (modal && thread) {
      setLastActive({ modal, thread });
    }
  }, [modal, thread]);

  const modalIdentity = React.useMemo(() => {
    if (!modal) return null;
    switch (modal.kind) {
      case "forward": {
        const ids =
          modal.messages && modal.messages.length > 0
            ? modal.messages.map((m) => m.id).join(",")
            : (modal.message?.id ?? "");
        return `forward:${ids}`;
      }
      case "note":
        return "note";
      case "edit_note":
        return `edit_note:${modal.noteId}`;
      case "reminder":
        return `reminder:${modal.initialText ?? ""}`;
      case "edit_reminder":
        return `edit_reminder:${modal.reminderId}`;
      case "task":
        return `task:${modal.sourceThreadId}:${modal.initialText ?? ""}`;
      case "report":
        return `report:${modal.accountId}:${modal.userId}`;
      default:
        return modal.kind;
    }
  }, [modal]);

  const modalKind = modal?.kind ?? null;
  const modalInitialText =
    modal?.kind === "reminder" || modal?.kind === "task" ? (modal.initialText ?? "") : "";
  const threadAccountId = thread?.account_id ?? null;
  const threadId = thread?.thread_id ?? null;

  React.useEffect(() => {
    if (!modalIdentity || !modalKind) return;
    setSubmitting(false);
    setForwardTargets(new Set());
    setForwardSearch("");
    setForwardNote("");
    setLinkUrl("");
    latestLinkUrlRef.current = "";
    inspectSeqRef.current += 1;
    setCheckingLink(false);
    setLinkPreview(null);
    setLinkScan(null);
    stickerPreviewAbortRef.current?.abort();
    stickerPreviewAbortRef.current = null;
    stickerPreviewSeqRef.current += 1;
    setStickerLinkUrl("");
    setStickerLinkTouched(false);
    setStickerLinkPreview(null);
    setStickerLinkPreviewError(null);
    setCheckingStickerLink(false);
    setCardUserId(null);
    setBanksError(null);
    setBanksLoading(false);
    setSelectedSavedBankId(null);
    setSelectedBin(null);
    setBankNumber("");
    setBankHolder("");
    setBankAmount("");
    setBankAmountTouched(false);
    setBankNote("");
    setPollQuestion("");
    pollOptionIdRef.current += 2;
    setPollOptions([
      { id: `opt-${pollOptionIdRef.current - 1}`, text: "" },
      { id: `opt-${pollOptionIdRef.current}`, text: "" },
    ]);
    setPollMulti(true);
    setPollAllowAdd(true);
    setPollAnonymous(false);
    setNoteTitle(modal?.kind === "edit_note" ? modal.initialTitle : "");
    setNotePin(true);
    setReminderTitle(
      modalKind === "reminder"
        ? modalInitialText
        : modal?.kind === "edit_reminder"
          ? modal.initialTitle
          : "",
    );
    setReminderTime(
      modal?.kind === "edit_reminder" && modal.initialStartAt > 0
        ? epochToLocalDateTimeInput(modal.initialStartAt)
        : "",
    );
    setReminderRepeat(
      modal?.kind === "edit_reminder" && modal.initialRepeat !== undefined
        ? String(modal.initialRepeat)
        : "0",
    );
    setTaskTitle(modalKind === "task" ? modalInitialText : "");
    setTaskPriority("medium");
    setTaskDueAt("");
    setReportReason("1");
    setReportContent("");
  }, [modalIdentity, modalKind, modalInitialText, threadAccountId, threadId]);

  React.useEffect(() => {
    if (modalKind !== "bank_card" || !threadAccountId) return;
    let cancelled = false;
    setBanksLoading(true);
    setBanksError(null);
    void zaloApi.account
      .listBanks(threadAccountId)
      .then((res) => {
        if (cancelled) return;
        setBanks(res.banks);
        setSavedBankAccounts(res.accounts);
        const def = res.accounts.find((a) => a.is_default) ?? res.accounts[0];
        if (def) {
          setSelectedSavedBankId(def.id);
          setSelectedBin(def.bin);
          setBankNumber(def.bank_number);
          setBankHolder(def.holder_name);
        }
      })
      .catch((err) => {
        if (cancelled) return;
        const message = err instanceof Error ? err.message : t.common.errorGeneric;
        setBanksError(message);
        toast.add({ title: message, type: "error" });
      })
      .finally(() => {
        if (!cancelled) setBanksLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [modalKind, threadAccountId, banksReloadTick, t.common.errorGeneric]);

  const isOpen = Boolean(modal && thread);
  const activeModal = modal ?? lastActive?.modal ?? null;
  const activeThread = thread ?? lastActive?.thread ?? null;

  const accountThreads = React.useMemo(
    () => (activeThread ? threads.filter((th) => th.account_id === activeThread.account_id) : []),
    [threads, activeThread],
  );

  const filteredForwardThreads = React.useMemo(
    () =>
      accountThreads.filter((th) =>
        matchesSearchQuery(
          forwardSearch,
          th.is_my_cloud ? resolveMyCloudDisplayName(th, t.inbox.myCloudTitle) : undefined,
          th.display_name,
          th.alias,
          th.original_name,
          th.thread_id,
        ),
      ),
    [accountThreads, forwardSearch, t.inbox.myCloudTitle],
  );

  if (!activeModal || !activeThread) return null;

  const normalizeLinkInput = (raw: string): string => {
    const trimmed = raw.trim();
    if (!trimmed) return "";
    return /^https?:\/\//i.test(trimmed) ? trimmed : `https://${trimmed}`;
  };

  const handleInspectLink = async () => {
    const normalized = normalizeLinkInput(linkUrl);
    if (!normalized) return;
    const seq = ++inspectSeqRef.current;
    const targetAccountId = activeThread.account_id;
    setLinkUrl(normalized);
    latestLinkUrlRef.current = normalized;
    setCheckingLink(true);
    try {
      const [previewRes, scanRes] = await Promise.allSettled([
        zaloApi.inbox.parseLink(targetAccountId, normalized),
        zaloApi.inbox.scanURL(targetAccountId, normalized),
      ]);
      if (
        inspectSeqRef.current !== seq ||
        normalizeLinkInput(latestLinkUrlRef.current) !== normalized
      ) {
        return;
      }
      if (previewRes.status === "fulfilled") setLinkPreview(previewRes.value);
      if (scanRes.status === "fulfilled") setLinkScan(scanRes.value);
      if (previewRes.status === "rejected" && scanRes.status === "rejected") {
        const reason = previewRes.reason;
        toast.add({
          title: reason instanceof Error ? reason.message : t.common.errorGeneric,
          type: "error",
        });
      }
    } finally {
      if (inspectSeqRef.current === seq) {
        setCheckingLink(false);
      }
    }
  };

  const getStickerLinkErrorMessage = (code: CustomStickerUrlErrorCode | undefined): string | null => {
    switch (code) {
      case "empty":
        return t.inbox.customStickerLinkErrEmpty;
      case "too_long":
        return t.inbox.customStickerLinkErrTooLong;
      case "https_required":
        return t.inbox.customStickerLinkErrHttps;
      case "credentials_not_allowed":
        return t.inbox.customStickerLinkErrCredentials;
      case "port_not_allowed":
        return t.inbox.customStickerLinkErrPort;
      case "private_host_not_allowed":
        return t.inbox.customStickerLinkErrPrivateHost;
      case "invalid_format":
        return t.inbox.customStickerLinkErrInvalid;
      default:
        return null;
    }
  };

  const stickerLinkValidation = validateCustomStickerUrl(stickerLinkUrl);
  const stickerLinkClientError =
    stickerLinkTouched && !stickerLinkValidation.ok
      ? getStickerLinkErrorMessage(stickerLinkValidation.errorCode)
      : null;
  const stickerLinkErrorText = stickerLinkPreviewError ?? stickerLinkClientError;

  const handlePreviewStickerLink = async () => {
    setStickerLinkTouched(true);
    const validation = validateCustomStickerUrl(stickerLinkUrl);
    if (!validation.ok || !validation.normalizedUrl) {
      setStickerLinkPreview(null);
      setStickerLinkPreviewError(null);
      return;
    }
    stickerPreviewAbortRef.current?.abort();
    const controller = new AbortController();
    stickerPreviewAbortRef.current = controller;
    const seq = ++stickerPreviewSeqRef.current;
    const targetAccountId = activeThread.account_id;
    setCheckingStickerLink(true);
    setStickerLinkPreviewError(null);
    try {
      const preview = await zaloApi.inbox.previewCustomStickerUrl(
        targetAccountId,
        { url: validation.normalizedUrl },
        { signal: controller.signal },
      );
      if (stickerPreviewSeqRef.current !== seq) return;
      setStickerLinkPreview(preview);
      setStickerLinkPreviewError(null);
    } catch (err) {
      if (controller.signal.aborted || stickerPreviewSeqRef.current !== seq) return;
      setStickerLinkPreview(null);
      setStickerLinkPreviewError(
        err instanceof Error && err.message ? err.message : t.inbox.customStickerError,
      );
    } finally {
      if (stickerPreviewSeqRef.current === seq) {
        setCheckingStickerLink(false);
      }
    }
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (submitting || !isOpen) return;
    setSubmitting(true);
    try {
      switch (activeModal.kind) {
        case "forward": {
          if (forwardTargets.size === 0) return;
          const forwardList =
            activeModal.messages && activeModal.messages.length > 0
              ? activeModal.messages
              : activeModal.message
                ? [activeModal.message]
                : [];
          if (forwardList.length === 0) return;
          if (forwardList.length > 1) {
            const res = await zaloApi.inbox.forwardMessage(activeThread.account_id, {
              target_thread_ids: [...forwardTargets],
              msg_ids: forwardList.map((m) => m.zalo_msg_id || m.id),
              ...(forwardNote.trim() ? { message: forwardNote.trim() } : {}),
            });
            const succeededCount = res.forwarded_count ?? res.succeeded_ids?.length ?? forwardList.length;
            const failedCount = res.failed?.length ?? 0;
            if (failedCount > 0) {
              toast.add({
                title: interpolate(t.inbox.bulkPartialToast, {
                  succeeded: formatNumber(succeededCount, locale),
                  failed: formatNumber(failedCount, locale),
                }),
                type: "warning",
              });
            } else {
              toast.add({
                title: interpolate(t.inbox.bulkForwardedToast, {
                  count: formatNumber(succeededCount, locale),
                }),
                type: "success",
              });
            }
            onForwardComplete?.(res.succeeded_ids ?? []);
          } else {
            const single = forwardList[0]!;
            await zaloApi.inbox.forwardMessage(activeThread.account_id, {
              target_thread_ids: [...forwardTargets],
              msg_id: single.zalo_msg_id || single.id,
              ...(forwardNote.trim() ? { message: forwardNote.trim() } : {}),
            });
            toast.add({ title: t.inbox.forwardedToast, type: "success" });
            onForwardComplete?.([single.zalo_msg_id || single.id]);
          }
          onClose();
          break;
        }
        case "link": {
          const href = normalizeLinkInput(linkUrl);
          if (!href) return;
          await zaloApi.inbox.sendLink(activeThread.account_id, activeThread.thread_id, {
            href: linkPreview?.href || href,
            ...(linkPreview?.title ? { title: linkPreview.title } : {}),
            ...(linkPreview?.description ? { desc: linkPreview.description } : {}),
            ...(linkPreview?.thumb_url ? { thumb: linkPreview.thumb_url } : {}),
            ...(linkPreview?.src ? { src: linkPreview.src } : {}),
            ...(linkPreview?.media ? { media: linkPreview.media } : {}),
          });
          onMessageAppended();
          onClose();
          break;
        }
        case "custom_sticker_link": {
          setStickerLinkTouched(true);
          const validation = validateCustomStickerUrl(stickerLinkUrl);
          if (!validation.ok || !validation.normalizedUrl) return;
          const targetUrl = stickerLinkPreview?.resolved_url || validation.normalizedUrl;
          if (onSendCustomStickerUrl) {
            try {
              await onSendCustomStickerUrl(targetUrl);
              onClose();
            } catch (sendErr) {
              // onSendCustomStickerUrl already displays an error toast; mirror inline for clarity.
              setStickerLinkPreviewError(
                sendErr instanceof Error && sendErr.message
                  ? sendErr.message
                  : t.inbox.customStickerError,
              );
            }
          } else {
            await zaloApi.inbox.sendCustomStickerUrl(
              activeThread.account_id,
              activeThread.thread_id,
              { url: targetUrl },
            );
            toast.add({ title: t.inbox.customStickerSentToast, type: "success" });
            onMessageAppended();
            onClose();
          }
          break;
        }
        case "card": {
          if (!cardUserId) return;
          const contact = friends.find((f) => f.user_id === cardUserId);
          await zaloApi.inbox.sendCard(activeThread.account_id, activeThread.thread_id, {
            user_id: cardUserId,
            ...(contact?.phone_number ? { phone_number: contact.phone_number } : {}),
          });
          onMessageAppended();
          onClose();
          break;
        }
        case "bank_card": {
          if (!selectedBin || !bankNumber.trim() || !bankHolder.trim()) return;
          const parsedAmt = Number(bankAmount);
          await zaloApi.inbox.sendBankCard(activeThread.account_id, activeThread.thread_id, {
            bin: selectedBin,
            bank_number: bankNumber.trim(),
            holder_name: bankHolder.trim(),
            ...(Number.isFinite(parsedAmt) && parsedAmt > 0 ? { amount: parsedAmt } : {}),
            ...(bankNote.trim() ? { note: bankNote.trim() } : {}),
          });
          onMessageAppended();
          onClose();
          break;
        }
        case "poll": {
          const validOpts = pollOptions.map((o) => o.text.trim()).filter(Boolean);
          if (!pollQuestion.trim() || validOpts.length < 2) return;
          await zaloApi.boards.createPoll(activeThread.account_id, activeThread.thread_id, {
            question: pollQuestion.trim(),
            options: validOpts,
            allow_multi_choices: pollMulti,
            allow_add_new_option: pollAllowAdd,
            is_anonymous: pollAnonymous,
          });
          onSuccessRefresh();
          onMessageAppended();
          onClose();
          break;
        }
        case "note": {
          if (!noteTitle.trim()) return;
          await zaloApi.boards.createNote(activeThread.account_id, activeThread.thread_id, {
            title: noteTitle.trim(),
            pin_act: notePin,
          });
          onSuccessRefresh();
          onMessageAppended();
          onClose();
          break;
        }
        case "edit_note": {
          if (!noteTitle.trim()) return;
          await zaloApi.boards.editNote(
            activeThread.account_id,
            activeThread.thread_id,
            activeModal.noteId,
            {
              title: noteTitle.trim(),
              pin_act: notePin,
            },
          );
          toast.add({ title: t.inbox.boardUpdatedToast, type: "success" });
          onSuccessRefresh();
          onClose();
          break;
        }
        case "reminder": {
          if (!reminderTitle.trim()) return;
          const startEpochSec = localDateTimeInputToEpochSec(reminderTime);
          const startMs = startEpochSec > 0 ? startEpochSec * 1000 : Date.now() + 3_600_000;
          await zaloApi.boards.createReminder(activeThread.account_id, activeThread.thread_id, {
            title: reminderTitle.trim(),
            start_time: startMs,
            repeat: Number(reminderRepeat) || 0,
            thread_type: activeThread.thread_type,
          });
          onSuccessRefresh();
          onMessageAppended();
          onClose();
          break;
        }
        case "edit_reminder": {
          if (!reminderTitle.trim()) return;
          const startEpochSec = localDateTimeInputToEpochSec(reminderTime);
          const fallbackMs =
            activeModal.initialStartAt > 0
              ? activeModal.initialStartAt > 1_000_000_000_000
                ? activeModal.initialStartAt
                : activeModal.initialStartAt * 1000
              : Date.now() + 3_600_000;
          const startMs = startEpochSec > 0 ? startEpochSec * 1000 : fallbackMs;
          await zaloApi.boards.editReminder(
            activeThread.account_id,
            activeThread.thread_id,
            activeModal.reminderId,
            {
              title: reminderTitle.trim(),
              start_time: startMs,
              repeat: Number(reminderRepeat) || 0,
            },
          );
          toast.add({ title: t.inbox.boardUpdatedToast, type: "success" });
          onSuccessRefresh();
          onClose();
          break;
        }
        case "task": {
          if (!taskTitle.trim()) return;
          const dueAtEpoch = localDateTimeInputToEpochSec(taskDueAt);
          await api.tasks.create({
            account_id: activeThread.account_id,
            title: taskTitle.trim(),
            priority: taskPriority,
            source_thread_id: activeModal.sourceThreadId,
            ...(dueAtEpoch > 0 ? { due_at: dueAtEpoch } : {}),
          });
          invalidateCache("tasks:");
          toast.add({ title: t.tasks.createdToast, type: "success" });
          onClose();
          break;
        }
        case "report": {
          await zaloApi.contacts.reportUser(activeModal.accountId, activeModal.userId, {
            reason: Number(reportReason) || 1,
            ...(reportContent.trim() ? { content: reportContent.trim() } : {}),
          });
          toast.add({ title: t.common.savedToast, type: "success" });
          onClose();
          break;
        }
      }
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setSubmitting(false);
    }
  };

  const titleMap: Record<ComposerModalKind["kind"], string> = {
    forward: t.inbox.forwardedTitle,
    link: t.inbox.linkPreviewLabel,
    custom_sticker_link: t.inbox.customStickerLinkTitle,
    card: t.inbox.sendCardAction,
    bank_card: t.inbox.sendBankCardAction,
    poll: t.inbox.createPollTitle,
    note: t.inbox.createNoteTitle,
    edit_note: t.inbox.editNoteTitle,
    reminder: t.inbox.createReminderTitle,
    edit_reminder: t.inbox.editReminderTitle,
    task: t.tasks.taskDialogCreateTitle,
    report: `${t.inbox.reportUserAction}: ${activeModal.kind === "report" ? activeModal.name : ""}`,
  };

  const friendItems: SearchableComboboxOption[] = friends.map((f) => ({
    value: f.user_id,
    label: contactDisplayName(f),
    keywords: `${f.alias ?? ""} ${f.display_name ?? ""} ${f.zalo_name ?? ""} ${f.phone_number ?? ""}`,
  }));

  const bankItems: SearchableComboboxOption[] = banks.map((b) => ({
    value: b.bin,
    label: `${b.short_name || b.code} · ${b.name}`,
    description: `BIN ${b.bin}`,
    keywords: `${b.short_name ?? ""} ${b.code ?? ""} ${b.name} ${b.bin}`,
  }));

  const repeatItems = [
    { value: "0", label: t.inbox.repeatNone },
    { value: "1", label: t.inbox.repeatDaily },
    { value: "2", label: t.inbox.repeatWeekly },
    { value: "3", label: t.inbox.repeatMonthly },
  ];

  const priorityItems = [
    { value: "low", label: t.tasks.priorities.low },
    { value: "medium", label: t.tasks.priorities.medium },
    { value: "high", label: t.tasks.priorities.high },
    { value: "urgent", label: t.tasks.priorities.urgent },
  ];

  const reportReasonItems = [
    { value: "1", label: t.inbox.reportReasons.spam },
    { value: "2", label: t.inbox.reportReasons.scam },
    { value: "3", label: t.inbox.reportReasons.harassment },
    { value: "4", label: t.inbox.reportReasons.other },
  ];

  const submitLabelMap: Record<ComposerModalKind["kind"], string> = {
    forward: t.inbox.forwardAction,
    link: t.inbox.sendAction,
    custom_sticker_link: t.inbox.customStickerSendAction,
    card: t.inbox.sendCardAction,
    bank_card: t.inbox.sendBankCardAction,
    poll: t.common.create,
    note: t.common.create,
    edit_note: t.common.save,
    reminder: t.common.create,
    edit_reminder: t.common.save,
    task: t.common.create,
    report: t.inbox.reportUserAction,
  };

  const trimmedBankAmount = bankAmount.trim();
  const bankAmountInvalid =
    trimmedBankAmount.length > 0 &&
    (!/^\d+$/.test(trimmedBankAmount) || Number(trimmedBankAmount) <= 0);
  const showBankAmountError = bankAmountInvalid && bankAmountTouched;

  const canSubmit = (() => {
    switch (activeModal.kind) {
      case "forward":
        return forwardTargets.size > 0;
      case "link":
        return linkUrl.trim().length > 0;
      case "custom_sticker_link":
        return stickerLinkValidation.ok && !checkingStickerLink;
      case "card":
        return Boolean(cardUserId);
      case "bank_card":
        return Boolean(selectedBin && bankNumber.trim() && bankHolder.trim() && !bankAmountInvalid);
      case "poll":
        return (
          pollQuestion.trim().length > 0 &&
          pollOptions.filter((o) => o.text.trim().length > 0).length >= 2
        );
      case "note":
      case "edit_note":
        return noteTitle.trim().length > 0;
      case "reminder":
      case "edit_reminder":
        return reminderTitle.trim().length > 0;
      case "task":
        return taskTitle.trim().length > 0;
      case "report":
        return Boolean(reportReason);
    }
  })();

  return (
    <ResponsiveDialog open={isOpen} busy={submitting} onOpenChange={(v) => !v && onClose()}>
      <ResponsiveDialogContent className="sm:max-w-md">
        <ResponsiveDialogHeader>
          <ResponsiveDialogTitle>{titleMap[activeModal.kind]}</ResponsiveDialogTitle>
          <ResponsiveDialogDescription>
            {activeThread.is_my_cloud
              ? resolveMyCloudDisplayName(activeThread, t.inbox.myCloudTitle)
              : activeThread.thread_type === "user"
                ? formatContactNameText({
                    displayName: activeThread.display_name,
                    alias: activeThread.alias,
                    originalName: activeThread.original_name,
                    fallback: activeThread.thread_id,
                  })
                : activeThread.display_name || activeThread.thread_id}
          </ResponsiveDialogDescription>
        </ResponsiveDialogHeader>

        <ResponsiveDialogBody>
          <form
            id="composer-tools-form"
            noValidate
            onCompositionEnd={onCompositionEnd}
            onKeyDown={(e) => {
              if (
                e.key === "Enter" &&
                (e.metaKey || e.ctrlKey) &&
                !isImeComposing(e) &&
                !submitting &&
                canSubmit
              ) {
                e.preventDefault();
                e.currentTarget.requestSubmit();
              }
            }}
            onSubmit={(e) => void handleSubmit(e)}
            className="flex flex-col gap-4"
          >
            {activeModal.kind === "forward" ? (
              <>
                {activeModal.messages && activeModal.messages.length > 1 ? (
                  <div className="flex items-center justify-between gap-2">
                    <Badge variant="secondary" className="tabular-nums">
                      {interpolate(t.inbox.forwardMessagesSummary, {
                        count: formatNumber(activeModal.messages.length, locale),
                      })}
                    </Badge>
                    <span className="text-xs text-muted-foreground tabular-nums">
                      {formatNumber(forwardTargets.size, locale)} / 10
                    </span>
                  </div>
                ) : null}
                <FieldSet className="gap-2.5" disabled={submitting}>
                  <FieldLegend variant="label">{t.inbox.selectTargetThreads}</FieldLegend>
                  <FieldDescription>{t.inbox.forwardTargetLimitHint}</FieldDescription>
                  {accountThreads.length > 5 ? (
                    <SearchInput
                      value={forwardSearch}
                      onValueChange={setForwardSearch}
                      placeholder={t.inbox.searchPlaceholder}
                    />
                  ) : null}
                  {filteredForwardThreads.length === 0 ? (
                    <Empty size="sm">
                      <EmptyHeader>
                        <EmptyMedia variant="icon">
                          <SearchIcon aria-hidden="true" />
                        </EmptyMedia>
                        <EmptyTitle>{t.inbox.noMatchesTitle}</EmptyTitle>
                        <EmptyDescription>{t.inbox.noMatchesDescription}</EmptyDescription>
                      </EmptyHeader>
                    </Empty>
                  ) : (
                    <ScrollArea className="max-h-56" viewportClassName="scroll-fade-y">
                      <FieldGroup className="gap-1.5 pe-1">
                        {filteredForwardThreads.map((th) => {
                          const checked = forwardTargets.has(th.thread_id);
                          const targetDisabled = submitting || (!checked && forwardTargets.size >= 10);
                          const cid = `fwd-thread-${th.thread_id}`;
                          return (
                            <FieldLabel
                              key={th.thread_id}
                              htmlFor={cid}
                              size="sm"
                              className="font-normal"
                            >
                              <Field
                                orientation="horizontal"
                                data-disabled={targetDisabled || undefined}
                                className="items-center"
                              >
                                <Checkbox
                                  id={cid}
                                  disabled={targetDisabled}
                                  checked={checked}
                                  onCheckedChange={() =>
                                    setForwardTargets((prev) => {
                                      const next = new Set(prev);
                                      if (next.has(th.thread_id)) {
                                        next.delete(th.thread_id);
                                      } else if (next.size < 10) {
                                        next.add(th.thread_id);
                                      }
                                      return next;
                                    })
                                  }
                                />
                                <span className="min-w-0 flex-1 truncate text-sm">
                                  {th.is_my_cloud
                                    ? resolveMyCloudDisplayName(th, t.inbox.myCloudTitle)
                                    : th.thread_type === "user"
                                      ? formatContactNameText({
                                          displayName: th.display_name,
                                          alias: th.alias,
                                          originalName: th.original_name,
                                          fallback: th.thread_id,
                                        })
                                      : th.display_name || th.thread_id}
                                </span>
                              </Field>
                            </FieldLabel>
                          );
                        })}
                      </FieldGroup>
                    </ScrollArea>
                  )}
                </FieldSet>
                <FieldGroup>
                  <Field data-disabled={submitting || undefined}>
                    <FieldLabel htmlFor="forward-note-input" className="sr-only">
                      {t.inbox.composerPlaceholder}
                    </FieldLabel>
                    <Input
                      id="forward-note-input"
                      disabled={submitting}
                      value={forwardNote}
                      placeholder={t.inbox.composerPlaceholder}
                      onChange={(e) => setForwardNote(e.target.value)}
                      onCompositionEnd={onCompositionEnd}
                      onKeyDown={(e) => {
                        if (e.key === "Enter" && isImeComposing(e)) e.preventDefault();
                      }}
                    />
                  </Field>
                </FieldGroup>
              </>
            ) : null}

            {activeModal.kind === "link" ? (
              <FieldGroup className="gap-3">
                <Field data-disabled={submitting || undefined}>
                  <FieldLabel htmlFor="send-link-url">{t.inbox.linkUrlLabel}</FieldLabel>
                  <InputGroup data-disabled={submitting ? "true" : undefined}>
                    <InputGroupInput
                      id="send-link-url"
                      type="text"
                      inputMode="url"
                      autoCorrect="off"
                      autoCapitalize="none"
                      spellCheck={false}
                      disabled={submitting}
                      value={linkUrl}
                      placeholder={t.inbox.linkUrlPlaceholder}
                      onChange={(e) => {
                        inspectSeqRef.current += 1;
                        setCheckingLink(false);
                        setLinkUrl(e.target.value);
                        latestLinkUrlRef.current = e.target.value;
                        setLinkPreview(null);
                        setLinkScan(null);
                      }}
                      onCompositionEnd={onCompositionEnd}
                      onKeyDown={(e) => {
                        if (e.key === "Enter" && isImeComposing(e)) e.preventDefault();
                      }}
                    />
                    <InputGroupAddon align="inline-end">
                      <Tooltip>
                        <TooltipTrigger
                          render={
                            <InputGroupButton
                              type="button"
                              size="icon-xs"
                              aria-label={t.inbox.inspectLinkAction}
                              disabled={submitting || checkingLink || !linkUrl.trim()}
                              onClick={() => void handleInspectLink()}
                            />
                          }
                        >
                          {checkingLink ? <Spinner /> : <Link2Icon aria-hidden="true" />}
                        </TooltipTrigger>
                        <TooltipContent>{t.inbox.inspectLinkAction}</TooltipContent>
                      </Tooltip>
                    </InputGroupAddon>
                  </InputGroup>
                </Field>
                {linkScan && linkScan.risk_level !== "unknown" ? (
                  <Badge
                    variant={
                      linkScan.risk_level === "safe"
                        ? "success"
                        : linkScan.risk_level === "malicious"
                          ? "destructive"
                          : "warning"
                    }
                    className="self-start"
                  >
                    {linkScan.risk_level === "safe" ? (
                      <ShieldCheckIcon data-icon="inline-start" aria-hidden="true" />
                    ) : (
                      <ShieldAlertIcon data-icon="inline-start" aria-hidden="true" />
                    )}
                    <span>
                      {linkScan.risk_level === "safe"
                        ? t.inbox.linkSafeBadge
                        : linkScan.risk_level === "malicious"
                          ? t.inbox.linkUnsafeBadge
                          : t.inbox.linkCautionBadge}
                    </span>
                  </Badge>
                ) : null}
                {linkPreview ? (
                  <Card variant="surface" size="sm">
                    <CardHeader>
                      <CardTitle render={<h3 />}>
                        {linkPreview.title || linkPreview.href}
                      </CardTitle>
                      {linkPreview.description ? (
                        <CardDescription className="text-xs">
                          {linkPreview.description}
                        </CardDescription>
                      ) : null}
                    </CardHeader>
                  </Card>
                ) : null}
              </FieldGroup>
            ) : null}

            {activeModal.kind === "custom_sticker_link" ? (
              <FieldGroup className="gap-3">
                <Field
                  data-invalid={stickerLinkErrorText ? true : undefined}
                  data-disabled={submitting || undefined}
                >
                  <FieldLabel htmlFor="custom-sticker-link-url">
                    {t.inbox.customStickerLinkLabel}
                  </FieldLabel>
                  <InputGroup data-disabled={submitting ? "true" : undefined}>
                    <InputGroupInput
                      id="custom-sticker-link-url"
                      type="url"
                      inputMode="url"
                      autoComplete="off"
                      autoCorrect="off"
                      autoCapitalize="none"
                      spellCheck={false}
                      disabled={submitting}
                      value={stickerLinkUrl}
                      placeholder={t.inbox.customStickerLinkPlaceholder}
                      aria-invalid={Boolean(stickerLinkErrorText)}
                      aria-describedby={
                        stickerLinkErrorText
                          ? "custom-sticker-link-error"
                          : "custom-sticker-link-hint"
                      }
                      onChange={(e) => {
                        stickerPreviewAbortRef.current?.abort();
                        stickerPreviewSeqRef.current += 1;
                        setCheckingStickerLink(false);
                        setStickerLinkUrl(e.target.value);
                        setStickerLinkPreview(null);
                        setStickerLinkPreviewError(null);
                      }}
                      onBlur={() => {
                        if (stickerLinkUrl.trim().length > 0) {
                          setStickerLinkTouched(true);
                        }
                      }}
                      onPaste={() => {
                        setStickerLinkTouched(true);
                      }}
                      onCompositionEnd={onCompositionEnd}
                      onKeyDown={(e) => {
                        if (e.key === "Enter" && isImeComposing(e)) e.preventDefault();
                      }}
                    />
                    <InputGroupAddon align="inline-end">
                      <Tooltip>
                        <TooltipTrigger
                          render={
                            <InputGroupButton
                              type="button"
                              size="icon-xs"
                              aria-label={t.inbox.customStickerPreviewAction}
                              disabled={submitting || checkingStickerLink || !stickerLinkValidation.ok}
                              onClick={() => void handlePreviewStickerLink()}
                            />
                          }
                        >
                          {checkingStickerLink ? <Spinner /> : <EyeIcon aria-hidden="true" />}
                        </TooltipTrigger>
                        <TooltipContent>
                          {checkingStickerLink
                            ? t.inbox.customStickerPreviewing
                            : t.inbox.customStickerPreviewAction}
                        </TooltipContent>
                      </Tooltip>
                    </InputGroupAddon>
                  </InputGroup>
                  {stickerLinkErrorText ? (
                    <FieldError id="custom-sticker-link-error">{stickerLinkErrorText}</FieldError>
                  ) : (
                    <FieldDescription id="custom-sticker-link-hint">
                      {t.inbox.customStickerLinkHint}
                    </FieldDescription>
                  )}
                </Field>

                {stickerLinkPreview
                  ? (() => {
                      const safePreviewSrc = sanitizeImageSrc(
                        prefersReducedMotion
                          ? stickerLinkPreview.thumb_data_url
                          : stickerLinkPreview.preview_data_url,
                      );
                      return (
                        <Card variant="surface" size="sm">
                          <CardContent className="flex items-center gap-3">
                            <div className="flex size-20 shrink-0 items-center justify-center rounded-lg border border-border bg-background p-1.5">
                              {safePreviewSrc ? (
                                <img
                                  src={safePreviewSrc}
                                  alt={t.inbox.stickerLabel}
                                  width={72}
                                  height={72}
                                  decoding="async"
                                  className="size-full object-contain"
                                />
                              ) : (
                                <StickerIcon aria-hidden="true" className="text-muted-foreground" />
                              )}
                            </div>
                            <div className="flex min-w-0 flex-1 flex-col gap-1.5">
                              <div className="flex flex-wrap items-center gap-1.5">
                                <Badge variant="secondary">
                                  {stickerLinkPreview.animated
                                    ? t.inbox.customStickerPreviewAnimated
                                    : t.inbox.customStickerPreviewStatic}
                                </Badge>
                                <span className="truncate text-xs font-medium text-foreground">
                                  {stickerLinkPreview.source_host}
                                </span>
                              </div>
                              <div className="flex flex-wrap items-center gap-2 text-xs tabular-nums text-muted-foreground">
                                <span>
                                  {stickerLinkPreview.width}×{stickerLinkPreview.height}
                                </span>
                                {stickerLinkPreview.animated &&
                                stickerLinkPreview.frame_count > 1 ? (
                                  <span>
                                    {interpolate(t.inbox.customStickerPreviewFrames, {
                                      count: stickerLinkPreview.frame_count,
                                    })}
                                  </span>
                                ) : null}
                                <span>
                                  {formatFileSize(stickerLinkPreview.byte_size, locale)}
                                </span>
                              </div>
                            </div>
                          </CardContent>
                        </Card>
                      );
                    })()
                  : null}
              </FieldGroup>
            ) : null}

            {activeModal.kind === "card" ? (
              <FieldGroup>
                <Field data-disabled={submitting || undefined}>
                  <FieldLabel htmlFor="card-contact-select">{t.inbox.selectContactsLabel}</FieldLabel>
                  <SearchableCombobox
                    id="card-contact-select"
                    items={friendItems}
                    value={cardUserId}
                    disabled={submitting}
                    placeholder={t.inbox.selectContactsLabel}
                    onValueChange={(val) => setCardUserId(val)}
                  />
                </Field>
              </FieldGroup>
            ) : null}

            {activeModal.kind === "bank_card" ? (
              <FieldGroup className="gap-3">
                {banksLoading ? (
                  <SectionLoadingSkeleton variant="rows" rows={2} />
                ) : banksError ? (
                  <LoadErrorAlert
                    message={banksError}
                    onRetry={() => setBanksReloadTick((n) => n + 1)}
                  />
                ) : null}
                {savedBankAccounts.length > 0 ? (
                  <Field data-disabled={submitting || undefined}>
                    <FieldTitle id="bank-saved-accounts-label">
                      {t.connections.zaloSettings.banksHeading}
                    </FieldTitle>
                    <ToggleGroup
                      size="sm"
                      variant="outline"
                      spacing={1}
                      disabled={submitting}
                      aria-labelledby="bank-saved-accounts-label"
                      className="flex-wrap"
                      value={selectedSavedBankId ? [selectedSavedBankId] : []}
                      onValueChange={(vals) => {
                        const nextId = vals[0];
                        const acct = savedBankAccounts.find((a) => a.id === nextId);
                        if (acct) {
                          setSelectedSavedBankId(acct.id);
                          setSelectedBin(acct.bin);
                          setBankNumber(acct.bank_number);
                          setBankHolder(acct.holder_name);
                        }
                      }}
                    >
                      {savedBankAccounts.map((acct) => {
                        const selected = selectedSavedBankId === acct.id;
                        return (
                          <ToggleGroupItem key={acct.id} value={acct.id}>
                            {selected ? (
                              <CheckIcon data-icon="inline-start" aria-hidden="true" />
                            ) : null}
                            <span>{acct.bank_name}</span>
                          </ToggleGroupItem>
                        );
                      })}
                    </ToggleGroup>
                  </Field>
                ) : null}
                <Field data-disabled={submitting || undefined}>
                  <FieldLabel htmlFor="bank-select">{t.inbox.bankSelectLabel}</FieldLabel>
                  <SearchableCombobox
                    id="bank-select"
                    items={bankItems}
                    value={selectedBin}
                    disabled={submitting}
                    placeholder={t.inbox.bankSelectLabel}
                    onValueChange={(val) => {
                      setSelectedSavedBankId(null);
                      setSelectedBin(val);
                    }}
                  />
                </Field>
                <Field data-disabled={submitting || undefined}>
                  <FieldLabel htmlFor="bank-number-input">{t.inbox.bankNumberLabel}</FieldLabel>
                  <InputGroup data-disabled={submitting ? "true" : undefined}>
                    <InputGroupAddon align="inline-start">
                      <CreditCardIcon aria-hidden="true" />
                    </InputGroupAddon>
                    <InputGroupInput
                      id="bank-number-input"
                      disabled={submitting}
                      inputMode="numeric"
                      className="tabular-nums"
                      value={bankNumber}
                      onChange={(e) => {
                        setSelectedSavedBankId(null);
                        setBankNumber(e.target.value);
                      }}
                      onCompositionEnd={onCompositionEnd}
                      onKeyDown={(e) => {
                        if (e.key === "Enter" && isImeComposing(e)) e.preventDefault();
                      }}
                    />
                  </InputGroup>
                </Field>
                <Field data-disabled={submitting || undefined}>
                  <FieldLabel htmlFor="bank-holder-input">{t.inbox.bankHolderLabel}</FieldLabel>
                  <Input
                    id="bank-holder-input"
                    disabled={submitting}
                    value={bankHolder}
                    onChange={(e) => {
                      setSelectedSavedBankId(null);
                      setBankHolder(e.target.value);
                    }}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={(e) => {
                      if (e.key === "Enter" && isImeComposing(e)) e.preventDefault();
                    }}
                  />
                </Field>
                <Field
                  data-invalid={showBankAmountError || undefined}
                  data-disabled={submitting || undefined}
                >
                  <FieldLabel htmlFor="bank-amount-input">{t.inbox.amountLabel}</FieldLabel>
                  <InputGroup data-disabled={submitting ? "true" : undefined}>
                    <InputGroupInput
                      id="bank-amount-input"
                      disabled={submitting}
                      inputMode="numeric"
                      aria-invalid={showBankAmountError}
                      aria-describedby={showBankAmountError ? "bank-amount-error" : undefined}
                      className="tabular-nums"
                      value={bankAmount}
                      onChange={(e) => setBankAmount(e.target.value)}
                      onBlur={() => setBankAmountTouched(true)}
                      onCompositionEnd={onCompositionEnd}
                      onKeyDown={(e) => {
                        if (e.key === "Enter" && isImeComposing(e)) e.preventDefault();
                      }}
                    />
                    <InputGroupAddon align="inline-end">
                      <InputGroupText>VND</InputGroupText>
                    </InputGroupAddon>
                  </InputGroup>
                  {showBankAmountError ? (
                    <FieldError id="bank-amount-error">{t.inbox.invalidAmount}</FieldError>
                  ) : null}
                </Field>
                <Field data-disabled={submitting || undefined}>
                  <FieldLabel htmlFor="bank-note-input">{t.inbox.transferNoteLabel}</FieldLabel>
                  <Input
                    id="bank-note-input"
                    disabled={submitting}
                    value={bankNote}
                    onChange={(e) => setBankNote(e.target.value)}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={(e) => {
                      if (e.key === "Enter" && isImeComposing(e)) e.preventDefault();
                    }}
                  />
                </Field>
              </FieldGroup>
            ) : null}

            {activeModal.kind === "poll" ? (
              <FieldGroup className="gap-3">
                <Field data-disabled={submitting || undefined}>
                  <FieldLabel htmlFor="poll-question-input">{t.inbox.pollQuestionLabel}</FieldLabel>
                  <Input
                    id="poll-question-input"
                    disabled={submitting}
                    value={pollQuestion}
                    onChange={(e) => setPollQuestion(e.target.value)}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={(e) => {
                      if (e.key === "Enter" && isImeComposing(e)) e.preventDefault();
                    }}
                  />
                </Field>
                {pollOptions.map((opt, idx) => {
                  const inputId = `poll-option-input-${opt.id}`;
                  return (
                    <Field key={opt.id} data-disabled={submitting || undefined}>
                      <FieldLabel htmlFor={inputId}>
                        {interpolate(t.inbox.pollOptionLabel, { count: idx + 1 })}
                      </FieldLabel>
                      <InputGroup data-disabled={submitting ? "true" : undefined}>
                        <InputGroupInput
                          id={inputId}
                          disabled={submitting}
                          value={opt.text}
                          onChange={(e) =>
                            setPollOptions((prev) =>
                              prev.map((item) =>
                                item.id === opt.id ? { ...item, text: e.target.value } : item,
                              ),
                            )
                          }
                          onCompositionEnd={onCompositionEnd}
                          onKeyDown={(e) => {
                            if (e.key === "Enter" && isImeComposing(e)) e.preventDefault();
                          }}
                        />
                        {pollOptions.length > 2 ? (
                          <InputGroupAddon align="inline-end">
                            <Tooltip>
                              <TooltipTrigger
                                render={
                                  <InputGroupButton
                                    type="button"
                                    size="icon-xs"
                                    disabled={submitting}
                                    aria-label={t.common.delete}
                                    onClick={() =>
                                      setPollOptions((prev) =>
                                        prev.filter((item) => item.id !== opt.id),
                                      )
                                    }
                                  />
                                }
                              >
                                <TrashIcon aria-hidden="true" />
                              </TooltipTrigger>
                              <TooltipContent>{t.common.delete}</TooltipContent>
                            </Tooltip>
                          </InputGroupAddon>
                        ) : null}
                      </InputGroup>
                    </Field>
                  );
                })}
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  disabled={submitting}
                  onClick={() => {
                    pollOptionIdRef.current += 1;
                    const nextId = `opt-${pollOptionIdRef.current}`;
                    setPollOptions((prev) => [...prev, { id: nextId, text: "" }]);
                  }}
                >
                  <PlusIcon data-icon="inline-start" aria-hidden="true" />
                  <span>{t.inbox.addPollOption}</span>
                </Button>
                <FieldSet className="gap-3">
                  <FieldLegend variant="label" className="sr-only">
                    {t.inbox.pollOptionsLegend}
                  </FieldLegend>
                  <FieldGroup className="gap-3">
                    <Field orientation="horizontal" data-disabled={submitting || undefined}>
                      <FieldContent>
                        <FieldLabel htmlFor="poll-multi-switch">{t.inbox.pollMultiChoice}</FieldLabel>
                      </FieldContent>
                      <Switch
                        id="poll-multi-switch"
                        disabled={submitting}
                        checked={pollMulti}
                        onCheckedChange={setPollMulti}
                      />
                    </Field>
                    <Field orientation="horizontal" data-disabled={submitting || undefined}>
                      <FieldContent>
                        <FieldLabel htmlFor="poll-allow-add-switch">
                          {t.inbox.pollAllowAddOption}
                        </FieldLabel>
                      </FieldContent>
                      <Switch
                        id="poll-allow-add-switch"
                        disabled={submitting}
                        checked={pollAllowAdd}
                        onCheckedChange={setPollAllowAdd}
                      />
                    </Field>
                    <Field orientation="horizontal" data-disabled={submitting || undefined}>
                      <FieldContent>
                        <FieldLabel htmlFor="poll-anonymous-switch">{t.inbox.pollAnonymous}</FieldLabel>
                      </FieldContent>
                      <Switch
                        id="poll-anonymous-switch"
                        disabled={submitting}
                        checked={pollAnonymous}
                        onCheckedChange={setPollAnonymous}
                      />
                    </Field>
                  </FieldGroup>
                </FieldSet>
              </FieldGroup>
            ) : null}

            {activeModal.kind === "note" || activeModal.kind === "edit_note" ? (
              <FieldGroup className="gap-3">
                <Field data-disabled={submitting || undefined}>
                  <FieldLabel htmlFor="note-title-input">{t.inbox.noteTitleLabel}</FieldLabel>
                  <Textarea
                    id="note-title-input"
                    disabled={submitting}
                    rows={3}
                    value={noteTitle}
                    onChange={(e) => setNoteTitle(e.target.value)}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={(e) => {
                      if (e.key === "Enter" && isImeComposing(e)) e.preventDefault();
                    }}
                  />
                </Field>
                <Field orientation="horizontal" data-disabled={submitting || undefined}>
                  <FieldContent>
                    <FieldLabel htmlFor="note-pin-switch">{t.inbox.pinNoteLabel}</FieldLabel>
                  </FieldContent>
                  <Switch
                    id="note-pin-switch"
                    disabled={submitting}
                    checked={notePin}
                    onCheckedChange={setNotePin}
                  />
                </Field>
              </FieldGroup>
            ) : null}

            {activeModal.kind === "reminder" || activeModal.kind === "edit_reminder" ? (
              <FieldGroup className="gap-3">
                <Field data-disabled={submitting || undefined}>
                  <FieldLabel htmlFor="reminder-title-input">
                    {t.inbox.reminderTitleLabel}
                  </FieldLabel>
                  <Input
                    id="reminder-title-input"
                    disabled={submitting}
                    value={reminderTitle}
                    onChange={(e) => setReminderTitle(e.target.value)}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={(e) => {
                      if (e.key === "Enter" && isImeComposing(e)) e.preventDefault();
                    }}
                  />
                </Field>
                <Field data-disabled={submitting || undefined}>
                  <FieldLabel htmlFor="reminder-time-input">{t.inbox.reminderTimeLabel}</FieldLabel>
                  <DateTimePicker
                    id="reminder-time-input"
                    value={reminderTime}
                    onValueChange={setReminderTime}
                    disabled={submitting}
                  />
                </Field>
                <Field data-disabled={submitting || undefined}>
                  <FieldLabel htmlFor="reminder-repeat-select">
                    {t.inbox.reminderRepeatLabel}
                  </FieldLabel>
                  <Select
                    items={repeatItems}
                    disabled={submitting}
                    value={reminderRepeat}
                    onValueChange={(val) => {
                      if (val) setReminderRepeat(val);
                    }}
                  >
                    <SelectTrigger id="reminder-repeat-select" className="w-full">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        {repeatItems.map((item) => (
                          <SelectItem key={item.value} value={item.value}>
                            {item.label}
                          </SelectItem>
                        ))}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </Field>
              </FieldGroup>
            ) : null}

            {activeModal.kind === "task" ? (
              <FieldGroup className="gap-3">
                <Field data-disabled={submitting || undefined}>
                  <FieldLabel htmlFor="inbox-task-title">{t.tasks.titleField}</FieldLabel>
                  <Input
                    id="inbox-task-title"
                    disabled={submitting}
                    value={taskTitle}
                    onChange={(e) => setTaskTitle(e.target.value)}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={(e) => {
                      if (e.key === "Enter" && isImeComposing(e)) e.preventDefault();
                    }}
                  />
                </Field>
                <Field data-disabled={submitting || undefined}>
                  <FieldLabel htmlFor="task-priority-select">{t.tasks.priorityField}</FieldLabel>
                  <Select<TaskPriority>
                    items={priorityItems}
                    disabled={submitting}
                    value={taskPriority}
                    onValueChange={(val) => {
                      if (val) {
                        setTaskPriority(val);
                      }
                    }}
                  >
                    <SelectTrigger id="task-priority-select" className="w-full">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        {priorityItems.map((item) => (
                          <SelectItem key={item.value} value={item.value}>
                            {item.label}
                          </SelectItem>
                        ))}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </Field>
                <Field data-disabled={submitting || undefined}>
                  <FieldLabel htmlFor="inbox-task-due-at">{t.tasks.dueDateField}</FieldLabel>
                  <DateTimePicker
                    id="inbox-task-due-at"
                    value={taskDueAt}
                    onValueChange={setTaskDueAt}
                    disabled={submitting}
                  />
                </Field>
              </FieldGroup>
            ) : null}

            {activeModal.kind === "report" ? (
              <FieldGroup className="gap-4">
                <FieldSet className="gap-2.5" disabled={submitting}>
                  <FieldLegend variant="label">{t.inbox.reportReasonField}</FieldLegend>
                  <RadioGroup<string>
                    value={reportReason}
                    disabled={submitting}
                    onValueChange={setReportReason}
                    className="gap-2"
                  >
                    {reportReasonItems.map((item) => {
                      const radioId = `report-reason-${item.value}`;
                      return (
                        <FieldLabel
                          key={item.value}
                          htmlFor={radioId}
                          size="sm"
                          className="font-normal"
                        >
                          <Field
                            orientation="horizontal"
                            data-disabled={submitting || undefined}
                            className="items-center"
                          >
                            <RadioGroupItem id={radioId} value={item.value} />
                            <span className="min-w-0 flex-1">{item.label}</span>
                          </Field>
                        </FieldLabel>
                      );
                    })}
                  </RadioGroup>
                </FieldSet>
                <Field data-disabled={submitting || undefined}>
                  <FieldLabel htmlFor="report-content-input">
                    {t.inbox.reportReasonLabel}
                  </FieldLabel>
                  <Textarea
                    id="report-content-input"
                    disabled={submitting}
                    rows={3}
                    value={reportContent}
                    onChange={(e) => setReportContent(e.target.value)}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={(e) => {
                      if (e.key === "Enter" && isImeComposing(e)) e.preventDefault();
                    }}
                  />
                </Field>
              </FieldGroup>
            ) : null}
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
            form="composer-tools-form"
            variant="brand"
            disabled={submitting || !canSubmit}
          >
            {submitting ? <Spinner data-icon="inline-start" /> : null}
            <span>{submitLabelMap[activeModal.kind]}</span>
          </Button>
        </ResponsiveDialogFooter>
      </ResponsiveDialogContent>
    </ResponsiveDialog>
  );
}

// ============================================================================
// Image Lightbox Dialog (Carousel gallery + 15m Media Proxy Resign support)
// ============================================================================

function LightboxSlideImage({
  slide,
  resignedUrl,
  onResignMediaUrl,
  onResigningChange,
}: {
  slide: MediaLightboxItem;
  resignedUrl: string | undefined;
  onResignMediaUrl: (accountId: string, url: string, msgId: string) => Promise<string | null>;
  onResigningChange: (busy: boolean) => void;
}) {
  const { t } = useI18n();
  const [loadFailed, setLoadFailed] = React.useState(false);
  const triedResignRef = React.useRef<string | null>(null);

  const isVideo = slide.kind === "video";
  const effectiveUrl = resignedUrl ?? slide.url;
  const safeEffectiveUrl = isVideo
    ? sanitizeSameOriginMediaUrl(effectiveUrl)
    : sanitizeImageSrc(effectiveUrl);

  React.useEffect(() => {
    triedResignRef.current = null;
  }, [slide.rawUrl]);

  React.useEffect(() => {
    setLoadFailed(false);
  }, [slide.rawUrl, resignedUrl]);

  const handleMediaError = async () => {
    if (triedResignRef.current === slide.rawUrl) {
      setLoadFailed(true);
      return;
    }
    triedResignRef.current = slide.rawUrl;
    onResigningChange(true);
    try {
      const next = await onResignMediaUrl(slide.accountId, slide.rawUrl, slide.msgId ?? "");
      if (!next) {
        setLoadFailed(true);
      }
    } finally {
      onResigningChange(false);
    }
  };

  if (loadFailed || !safeEffectiveUrl) {
    return (
      <Empty size="sm">
        <EmptyHeader>
          <EmptyMedia variant="icon">
            <ImageOffIcon aria-hidden="true" />
          </EmptyMedia>
          <EmptyTitle>{slide.title || (isVideo ? t.inbox.videoLabel : t.inbox.imageAlt)}</EmptyTitle>
          <EmptyDescription>{t.inbox.resignMediaAction}</EmptyDescription>
        </EmptyHeader>
      </Empty>
    );
  }

  if (isVideo) {
    return (
      <video
        controls
        playsInline
        src={safeEffectiveUrl}
        aria-label={slide.title || t.inbox.videoLabel}
        className="max-h-[68dvh] w-full rounded-2xl bg-muted object-contain"
        onError={() => void handleMediaError()}
      />
    );
  }

  return (
    <img
      src={safeEffectiveUrl}
      alt={slide.title || t.inbox.imageAlt}
      decoding="async"
      className="max-h-[68dvh] w-auto rounded-2xl object-contain"
      onError={() => void handleMediaError()}
    />
  );
}

export function MediaLightboxDialog({
  item,
  gallery,
  resignedUrls,
  onResignMediaUrl,
  onClose,
}: {
  item: MediaLightboxItem | null;
  gallery?: MediaLightboxItem[] | undefined;
  resignedUrls: Record<string, string>;
  onResignMediaUrl: (accountId: string, url: string, msgId: string) => Promise<string | null>;
  onClose: () => void;
}) {
  const { t } = useI18n();
  const [resigning, setResigning] = React.useState(false);
  const [carouselApi, setCarouselApi] = React.useState<CarouselApi | undefined>(undefined);

  const itemSlideKey = item ? `${item.msgId ?? ""}:${item.rawUrl}` : "lightbox";

  const { slides, initialIndex } = React.useMemo(() => {
    if (!item) return { slides: [] as MediaLightboxItem[], initialIndex: 0 };
    if (gallery && gallery.length > 1) {
      let idx = gallery.findIndex(
        (g) => g.rawUrl === item.rawUrl && (g.msgId ?? "") === (item.msgId ?? ""),
      );
      if (idx < 0) {
        idx = gallery.findIndex((g) => g.rawUrl === item.rawUrl);
      }
      if (idx >= 0) {
        return { slides: gallery, initialIndex: idx };
      }
    }
    return { slides: [item], initialIndex: 0 };
  }, [gallery, item]);

  const [activeIndex, setActiveIndex] = React.useState(initialIndex);
  const initialIndexRef = React.useRef(initialIndex);
  React.useLayoutEffect(() => {
    initialIndexRef.current = initialIndex;
  });

  React.useEffect(() => {
    setActiveIndex(initialIndexRef.current);
  }, [itemSlideKey]);

  React.useEffect(() => {
    if (!carouselApi) return;
    const handleSelect = () => {
      setActiveIndex(carouselApi.selectedScrollSnap());
    };
    handleSelect();
    carouselApi.on("select", handleSelect);
    carouselApi.on("reInit", handleSelect);
    return () => {
      carouselApi.off("select", handleSelect);
      carouselApi.off("reInit", handleSelect);
    };
  }, [carouselApi]);

  React.useEffect(() => {
    if (!item || slides.length <= 1 || !carouselApi) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.defaultPrevented || e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return;
      const target = e.target as HTMLElement | null;
      if (target?.closest('[data-slot="carousel"]')) return;
      if (e.key === "ArrowLeft") {
        e.preventDefault();
        carouselApi.scrollPrev();
      } else if (e.key === "ArrowRight") {
        e.preventDefault();
        carouselApi.scrollNext();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [carouselApi, item, slides.length]);

  const safeActiveIndex = Math.min(activeIndex, Math.max(0, slides.length - 1));
  const activeSlide = slides[safeActiveIndex] ?? item;
  const effectiveUrl = activeSlide
    ? (resignedUrls[activeSlide.rawUrl] ?? activeSlide.url)
    : "";
  const safeDownloadUrl = sanitizeSameOriginMediaUrl(effectiveUrl);

  return (
    <ResponsiveDialog open={item !== null} onOpenChange={(v) => !v && onClose()}>
      <ResponsiveDialogContent className="sm:max-w-3xl">
        <ResponsiveDialogHeader>
          <div className="flex min-w-0 items-center gap-2">
            <ResponsiveDialogTitle className="min-w-0 truncate">
              {activeSlide?.title || t.inbox.imageAlt}
            </ResponsiveDialogTitle>
            {slides.length > 1 ? (
              <Badge variant="secondary" className="shrink-0 tabular-nums">
                {interpolate(t.common.slidePosition, {
                  current: safeActiveIndex + 1,
                  total: slides.length,
                })}
              </Badge>
            ) : null}
          </div>
          <ResponsiveDialogDescription className="sr-only">
            {t.inbox.imageAlt}
          </ResponsiveDialogDescription>
        </ResponsiveDialogHeader>
        <ResponsiveDialogBody>
          {activeSlide ? (
            slides.length > 1 ? (
              <Carousel
                key={itemSlideKey}
                opts={{ startIndex: initialIndex }}
                setApi={setCarouselApi}
                className="w-full px-10"
              >
                <CarouselContent>
                  {slides.map((slide, idx) => (
                    <CarouselItem
                      key={`${slide.msgId ?? ""}-${slide.rawUrl}-${idx}`}
                      className="flex items-center justify-center"
                    >
                      <LightboxSlideImage
                        slide={slide}
                        resignedUrl={resignedUrls[slide.rawUrl]}
                        onResignMediaUrl={onResignMediaUrl}
                        onResigningChange={setResigning}
                      />
                    </CarouselItem>
                  ))}
                </CarouselContent>
                <CarouselPrevious className="start-0" />
                <CarouselNext className="end-0" />
              </Carousel>
            ) : (
              <div className="flex flex-col items-center">
                <LightboxSlideImage
                  slide={activeSlide}
                  resignedUrl={resignedUrls[activeSlide.rawUrl]}
                  onResignMediaUrl={onResignMediaUrl}
                  onResigningChange={setResigning}
                />
              </div>
            )
          ) : null}
        </ResponsiveDialogBody>
        {activeSlide ? (
          <ResponsiveDialogFooter showCloseButton closeLabel={t.common.close}>
            {slides.length > 1 ? (
              <KbdGroup
                aria-label={t.common.keyboardNavHint}
                className="hidden items-center gap-1 sm:me-auto sm:inline-flex"
              >
                <Kbd>←</Kbd>
                <Kbd>→</Kbd>
              </KbdGroup>
            ) : null}
            <Button
              type="button"
              variant="outline"
              disabled={resigning}
              onClick={async () => {
                setResigning(true);
                try {
                  await onResignMediaUrl(
                    activeSlide.accountId,
                    activeSlide.rawUrl,
                    activeSlide.msgId ?? "",
                  );
                } finally {
                  setResigning(false);
                }
              }}
            >
              {resigning ? (
                <Spinner data-icon="inline-start" />
              ) : (
                <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
              )}
              <span>{t.inbox.resignMediaAction}</span>
            </Button>
            {safeDownloadUrl ? (
              <Button
                render={
                  <a
                    href={safeDownloadUrl}
                    download={activeSlide.title || true}
                    rel="noopener noreferrer"
                  />
                }
                nativeButton={false}
                variant="brand"
              >
                <DownloadIcon data-icon="inline-start" aria-hidden="true" />
                <span>{t.inbox.downloadAction}</span>
              </Button>
            ) : null}
          </ResponsiveDialogFooter>
        ) : null}
      </ResponsiveDialogContent>
    </ResponsiveDialog>
  );
}

// ============================================================================
// Destructive Action AlertDialog
// ============================================================================

export function ConfirmActionDialog({
  state,
  onClose,
  onConfirm,
}: {
  state: ConfirmActionState | null;
  onClose: () => void;
  onConfirm: (state: ConfirmActionState) => Promise<void>;
}) {
  const { locale, t } = useI18n();
  const [busy, setBusy] = React.useState(false);
  const [leaveSilent, setLeaveSilent] = React.useState(false);
  const [lastState, setLastState] = React.useState<ConfirmActionState | null>(state);

  React.useEffect(() => {
    if (state) {
      setLastState(state);
      setLeaveSilent(false);
    }
  }, [state]);

  const activeState = state ?? lastState;
  if (!activeState) return null;

  let title = t.common.confirmDeleteTitle;
  let description = t.common.confirmDeleteDescription;
  let confirmLabel = t.common.delete;

  switch (activeState.kind) {
    case "delete_chat":
      title = interpolate(t.inbox.confirmDeleteChatTitle, {
        name:
          activeState.thread.thread_type === "user"
            ? formatContactNameText({
                displayName: activeState.thread.display_name,
                alias: activeState.thread.alias,
                originalName: activeState.thread.original_name,
                fallback: activeState.thread.thread_id,
              })
            : activeState.thread.display_name || activeState.thread.thread_id,
      });
      description = t.inbox.confirmDeleteChatDescription;
      confirmLabel = t.inbox.deleteChatAction;
      break;
    case "undo_message":
      title = t.inbox.confirmUndoTitle;
      description = t.inbox.confirmUndoDescription;
      confirmLabel = t.inbox.undoAction;
      break;
    case "delete_message":
      title = t.inbox.confirmDeleteMessageTitle;
      description = t.inbox.confirmDeleteMessageDescription;
      confirmLabel = activeState.isMyCloud
        ? t.common.delete
        : activeState.onlyMe
          ? t.inbox.deleteForMeAction
          : t.inbox.deleteForAllAction;
      break;
    case "bulk_delete_messages":
      title = interpolate(t.inbox.bulkDeleteConfirmTitle, {
        count: formatNumber(activeState.messages.length, locale),
      });
      description = t.inbox.bulkDeleteConfirmDescription;
      confirmLabel = t.inbox.bulkDeleteAction;
      break;
    case "bulk_undo_messages":
      title = interpolate(t.inbox.bulkUndoConfirmTitle, {
        count: formatNumber(activeState.messages.length, locale),
      });
      description = t.inbox.bulkUndoConfirmDescription;
      confirmLabel = t.inbox.bulkUndoAction;
      break;
    case "block_user":
      title = interpolate(t.inbox.confirmBlockUserTitle, { name: activeState.name });
      description = t.inbox.confirmBlockUserDescription;
      confirmLabel = t.inbox.blockUserAction;
      break;
    case "remove_friend":
      title = interpolate(t.inbox.confirmRemoveFriendTitle, { name: activeState.name });
      description = t.inbox.confirmRemoveFriendDescription;
      confirmLabel = t.inbox.removeFriendAction;
      break;
    case "leave_group":
      title = interpolate(t.inbox.confirmLeaveGroupTitle, { name: activeState.name });
      description = t.inbox.confirmLeaveGroupDescription;
      confirmLabel = t.inbox.leaveGroupAction;
      break;
    case "disperse_group":
      title = interpolate(t.inbox.confirmDisperseGroupTitle, { name: activeState.name });
      description = t.inbox.confirmDisperseGroupDescription;
      confirmLabel = t.inbox.disperseGroupAction;
      break;
    case "transfer_owner":
      title = interpolate(t.inbox.transferOwnerConfirmTitle, { name: activeState.name });
      description = t.inbox.transferOwnerConfirmDescription;
      confirmLabel = t.inbox.transferOwnerAction;
      break;
    case "remove_member":
      title = interpolate(t.inbox.removeMemberConfirmTitle, { name: activeState.name });
      description = t.inbox.removeMemberConfirmDescription;
      confirmLabel = t.inbox.removeMemberAction;
      break;
    case "reset_hidden_pin":
      title = t.inbox.confirmResetPinTitle;
      description = t.inbox.confirmResetPinDescription;
      confirmLabel = t.inbox.hiddenPinResetAction;
      break;
    case "delete_reminder":
      title = interpolate(t.inbox.deleteReminderConfirmTitle, { title: activeState.title });
      description = t.common.confirmDeleteDescription;
      confirmLabel = t.common.delete;
      break;
    case "upgrade_community":
      title = interpolate(t.inbox.upgradeCommunityConfirmTitle, { name: activeState.name });
      description = t.inbox.upgradeCommunityConfirmDescription;
      confirmLabel = t.inbox.upgradeCommunityAction;
      break;
  }

  return (
    <ConfirmAlertDialog
      open={state !== null}
      onOpenChange={(v) => !v && onClose()}
      title={title}
      description={description}
      confirmLabel={confirmLabel}
      variant={activeState.kind === "upgrade_community" ? "brand" : "destructive"}
      busy={busy}
      onConfirm={async () => {
        if (!state) return;
        setBusy(true);
        try {
          const finalState: ConfirmActionState =
            state.kind === "leave_group" ? { ...state, silent: leaveSilent } : state;
          await onConfirm(finalState);
          onClose();
        } catch (err) {
          toast.add({
            title: err instanceof Error ? err.message : t.common.errorGeneric,
            type: "error",
          });
        } finally {
          setBusy(false);
        }
      }}
    >
      {activeState.kind === "leave_group" ? (
        <Field
          orientation="horizontal"
          className="items-center justify-between pt-1"
          data-disabled={busy || undefined}
        >
          <FieldContent>
            <FieldLabel htmlFor="leave-group-silent-switch">
              {t.inbox.leaveSilentlyLabel}
            </FieldLabel>
            <FieldDescription>{t.inbox.leaveSilentlyHint}</FieldDescription>
          </FieldContent>
          <Switch
            id="leave-group-silent-switch"
            checked={leaveSilent}
            disabled={busy}
            onCheckedChange={setLeaveSilent}
          />
        </Field>
      ) : null}
    </ConfirmAlertDialog>
  );
}
