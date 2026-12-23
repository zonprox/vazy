import * as React from "react";
import {
  CheckIcon,
  DownloadIcon,
  Link2Icon,
  LockIcon,
  PlusIcon,
  RefreshCwIcon,
  SearchIcon,
  ShieldAlertIcon,
  ShieldCheckIcon,
  Trash2Icon,
} from "lucide-react";
import {
  ResponsiveDialog,
  ResponsiveDialogBody,
  ResponsiveDialogContent,
  ResponsiveDialogDescription,
  ResponsiveDialogFooter,
  ResponsiveDialogHeader,
  ResponsiveDialogTitle,
} from "@/components/responsive-dialog";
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
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  Field,
  FieldContent,
  FieldError,
  FieldGroup,
  FieldLabel,
  FieldLegend,
  FieldSet,
} from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupInput,
} from "@/components/ui/input-group";
import { Item, ItemContent, ItemDescription, ItemMedia, ItemTitle } from "@/components/ui/item";
import { ScrollArea } from "@/components/ui/scroll-area";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { toast } from "@/components/ui/toast";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { SearchInput } from "@/components/search-input";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import { interpolate, useI18n } from "@/i18n/context";
import { api, type InboxThreadDTO, type TaskPriority, type ZaloAccountDTO } from "@/lib/api";
import {
  zaloApi,
  type LinkPreviewDTO,
  type URLScanResultDTO,
  type ZaloBankAccountDTO,
  type ZaloBankInfoDTO,
  type ZaloContactDTO,
} from "@/lib/api-zalo";
import {
  contactDisplayName,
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
  const { onCompositionEnd, isImeComposing } = useImeEnterGuard();
  const [pinValue, setPinValue] = React.useState("");
  const [submitting, setSubmitting] = React.useState(false);

  React.useEffect(() => {
    if (!intent) {
      setPinValue("");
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
    <ResponsiveDialog open={intent !== null} onOpenChange={(open) => !open && onClose()}>
      <ResponsiveDialogContent className="sm:max-w-sm">
        <ResponsiveDialogHeader>
          <ResponsiveDialogTitle className="flex items-center gap-2">
            <LockIcon aria-hidden="true" className="size-4 text-brand" />
            <span>{t.inbox.hiddenPinTitle}</span>
          </ResponsiveDialogTitle>
          <ResponsiveDialogDescription>{t.inbox.hiddenPinDescription}</ResponsiveDialogDescription>
        </ResponsiveDialogHeader>
        <ResponsiveDialogBody>
          <form id="hidden-chat-pin-form" onSubmit={(e) => void handleSubmit(e)}>
            <FieldGroup>
              <Field data-invalid={errorText ? true : undefined}>
                <FieldLabel htmlFor="hidden-chat-pin-input">{t.inbox.hiddenPinTitle}</FieldLabel>
                <Input
                  id="hidden-chat-pin-input"
                  type="password"
                  inputMode="numeric"
                  autoComplete="off"
                  maxLength={12}
                  placeholder={t.inbox.hiddenPinPlaceholder}
                  value={pinValue}
                  aria-invalid={Boolean(errorText)}
                  onChange={(e) => setPinValue(e.target.value)}
                  onCompositionEnd={onCompositionEnd}
                  onKeyDown={(e) => {
                    if (e.key === "Enter" && isImeComposing(e)) e.preventDefault();
                  }}
                />
                {errorText ? <FieldError>{errorText}</FieldError> : null}
              </Field>
            </FieldGroup>
          </form>
        </ResponsiveDialogBody>
        <ResponsiveDialogFooter showCloseButton closeLabel={t.common.cancel}>
          {intent?.mode === "unlock_filter" || intent?.mode === "set_pin" ? (
            <Button
              type="button"
              variant="ghost"
              size="sm"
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

  React.useEffect(() => {
    if (open) {
      setAccountId(defaultAccountId ?? accounts[0]?.id ?? "");
      setQuery("");
      setRemoteResults([]);
    }
  }, [open, defaultAccountId, accounts]);

  const friends = friendsByAccount[accountId] ?? [];
  const filteredFriends = React.useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return friends.slice(0, 40);
    return friends.filter(
      (f) =>
        contactDisplayName(f).toLowerCase().includes(q) ||
        f.phone_number.toLowerCase().includes(q) ||
        f.username.toLowerCase().includes(q) ||
        f.user_id.toLowerCase().includes(q),
    );
  }, [friends, query]);

  const handleLookup = async () => {
    const trimmed = query.trim();
    if (!trimmed || !accountId || searching) return;
    setSearching(true);
    try {
      const isPhone = /^[0-9+]{8,15}$/.test(trimmed);
      const res = await zaloApi.contacts.search(
        accountId,
        isPhone ? { phone: trimmed } : { username: trimmed },
      );
      setRemoteResults(res);
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setSearching(false);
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
        <ResponsiveDialogBody className="flex flex-col gap-3 py-3">
          {accounts.length > 1 ? (
            <Field>
              <FieldLabel>{t.tasks.accountField}</FieldLabel>
              <Select
                items={accountItems}
                value={accountId}
                onValueChange={(val) => {
                  if (val) setAccountId(val);
                }}
              >
                <SelectTrigger className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {accountItems.map((item) => (
                      <SelectItem key={item.value} value={item.value}>
                        {item.label}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            </Field>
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
                <InputGroupButton
                  size="icon-xs"
                  aria-label={t.contacts.searchAction}
                  disabled={searching || !query.trim() || !accountId}
                  onClick={() => void handleLookup()}
                >
                  {searching ? <Spinner /> : <SearchIcon aria-hidden="true" />}
                </InputGroupButton>
              </InputGroupAddon>
            }
          />

          <div className="flex max-h-64 flex-col gap-1.5 overflow-y-auto overscroll-contain">
            {listToRender.map((contact) => (
              <Item
                key={contact.user_id}
                size="xs"
                variant="outline"
                render={
                  <button
                    type="button"
                    onClick={() => {
                      onStartChat(accountId, contact);
                      onClose();
                    }}
                    className="w-full text-start hover:bg-muted/70"
                  />
                }
              >
                <ItemMedia>
                  <Avatar size="sm">
                    {contact.avatar_url ? <AvatarImage src={contact.avatar_url} alt="" /> : null}
                    <AvatarFallback>
                      {contactDisplayName(contact).slice(0, 2).toUpperCase()}
                    </AvatarFallback>
                  </Avatar>
                </ItemMedia>
                <ItemContent>
                  <ItemTitle className="truncate">{contactDisplayName(contact)}</ItemTitle>
                  {contact.phone_number ? (
                    <ItemDescription className="text-xs tabular-nums">
                      {contact.phone_number}
                    </ItemDescription>
                  ) : null}
                </ItemContent>
              </Item>
            ))}
          </div>
        </ResponsiveDialogBody>
        <ResponsiveDialogFooter showCloseButton />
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

  React.useEffect(() => {
    if (open) {
      setAccountId(defaultAccountId ?? accounts[0]?.id ?? "");
      setName("");
      setSearch("");
      setSelectedIds(new Set());
    }
  }, [open, defaultAccountId, accounts]);

  const friends = friendsByAccount[accountId] ?? [];
  const filteredFriends = React.useMemo(() => {
    const q = search.trim().toLowerCase();
    if (!q) return friends;
    return friends.filter((f) => contactDisplayName(f).toLowerCase().includes(q));
  }, [friends, search]);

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
      toast.add({ title: t.common.create, type: "success" });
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
    <ResponsiveDialog open={open} onOpenChange={(v) => !v && onClose()}>
      <ResponsiveDialogContent className="sm:max-w-md">
        <ResponsiveDialogHeader>
          <ResponsiveDialogTitle>{t.inbox.newGroupTitle}</ResponsiveDialogTitle>
          <ResponsiveDialogDescription>{t.inbox.selectContactsLabel}</ResponsiveDialogDescription>
        </ResponsiveDialogHeader>
        <ResponsiveDialogBody>
          <form
            id="inbox-new-group-form"
            onSubmit={(e) => void handleCreate(e)}
            className="flex flex-col gap-4"
          >
            <FieldGroup className="gap-4">
              {accounts.length > 1 ? (
                <Field>
                  <FieldLabel>{t.tasks.accountField}</FieldLabel>
                  <Select
                    items={accountItems}
                    value={accountId}
                    onValueChange={(val) => {
                      if (val) {
                        setAccountId(val);
                        setSelectedIds(new Set());
                      }
                    }}
                  >
                    <SelectTrigger className="w-full">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        {accountItems.map((item) => (
                          <SelectItem key={item.value} value={item.value}>
                            {item.label}
                          </SelectItem>
                        ))}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </Field>
              ) : null}

              <Field>
                <FieldLabel htmlFor="new-group-name">{t.inbox.groupNameLabel}</FieldLabel>
                <Input
                  id="new-group-name"
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                  onCompositionEnd={onCompositionEnd}
                  onKeyDown={(e) => {
                    if (e.key === "Enter" && isImeComposing(e)) e.preventDefault();
                  }}
                />
              </Field>
            </FieldGroup>

            <FieldSet className="gap-3">
              <FieldLegend variant="label">{t.inbox.selectContactsLabel}</FieldLegend>
              <SearchInput
                value={search}
                onValueChange={setSearch}
                placeholder={t.common.search}
              />
              <ScrollArea className="max-h-52">
                <FieldGroup className="gap-1.5 pe-1">
                  {filteredFriends.map((f) => {
                    const checked = selectedIds.has(f.user_id);
                    const cid = `inbox-new-grp-${f.user_id}`;
                    return (
                      <Field
                        key={f.user_id}
                        orientation="horizontal"
                        className="items-center rounded-2xl border border-border/75 bg-surface px-3 py-2"
                      >
                        <FieldLabel htmlFor={cid} className="min-w-0 flex-1 font-normal">
                          <Checkbox
                            id={cid}
                            checked={checked}
                            onCheckedChange={() => toggleMember(f.user_id)}
                          />
                          <Avatar size="sm" className="shrink-0">
                            {f.avatar_url ? <AvatarImage src={f.avatar_url} alt="" /> : null}
                            <AvatarFallback>
                              {contactDisplayName(f).slice(0, 2).toUpperCase()}
                            </AvatarFallback>
                          </Avatar>
                          <span className="truncate text-sm">{contactDisplayName(f)}</span>
                        </FieldLabel>
                      </Field>
                    );
                  })}
                </FieldGroup>
              </ScrollArea>
            </FieldSet>
          </form>
        </ResponsiveDialogBody>
        <ResponsiveDialogFooter showCloseButton closeLabel={t.common.cancel}>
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
}: {
  modal: ComposerModalKind | null;
  thread: InboxThreadDTO | null;
  threads: InboxThreadDTO[];
  friends: ZaloContactDTO[];
  onClose: () => void;
  onSuccessRefresh: () => void;
  onMessageAppended: () => void;
}) {
  const { t } = useI18n();
  const { onCompositionEnd, isImeComposing } = useImeEnterGuard();
  const [submitting, setSubmitting] = React.useState(false);

  // Forward state
  const [forwardTargets, setForwardTargets] = React.useState<Set<string>>(new Set());
  const [forwardNote, setForwardNote] = React.useState("");

  // Link state
  const [linkUrl, setLinkUrl] = React.useState("");
  const [linkPreview, setLinkPreview] = React.useState<LinkPreviewDTO | null>(null);
  const [linkScan, setLinkScan] = React.useState<URLScanResultDTO | null>(null);
  const [checkingLink, setCheckingLink] = React.useState(false);

  // Contact card state
  const [cardUserId, setCardUserId] = React.useState<string | null>(null);

  // Bank / VietQR state
  const [banks, setBanks] = React.useState<ZaloBankInfoDTO[]>([]);
  const [savedBankAccounts, setSavedBankAccounts] = React.useState<ZaloBankAccountDTO[]>([]);
  const [selectedBin, setSelectedBin] = React.useState<string | null>(null);
  const [bankNumber, setBankNumber] = React.useState("");
  const [bankHolder, setBankHolder] = React.useState("");
  const [bankAmount, setBankAmount] = React.useState("");
  const [bankNote, setBankNote] = React.useState("");

  // Poll state
  const [pollQuestion, setPollQuestion] = React.useState("");
  const [pollOptions, setPollOptions] = React.useState(["", ""]);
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

  // Report state
  const [reportReason, setReportReason] = React.useState("1");
  const [reportContent, setReportContent] = React.useState("");

  React.useEffect(() => {
    if (!modal) return;
    setSubmitting(false);
    setForwardTargets(new Set());
    setForwardNote("");
    setLinkUrl("");
    setLinkPreview(null);
    setLinkScan(null);
    setCardUserId(null);
    setPollQuestion("");
    setPollOptions(["", ""]);
    setNoteTitle("");
    setNotePin(true);
    setReminderTitle(modal.kind === "reminder" ? (modal.initialText ?? "") : "");
    setReminderTime("");
    setReminderRepeat("0");
    setTaskTitle(modal.kind === "task" ? (modal.initialText ?? "") : "");
    setTaskPriority("medium");
    setReportReason("1");
    setReportContent("");

    if (modal.kind === "bank_card" && thread) {
      void zaloApi.account
        .listBanks(thread.account_id)
        .then((res) => {
          setBanks(res.banks);
          setSavedBankAccounts(res.accounts);
          const def = res.accounts.find((a) => a.is_default) ?? res.accounts[0];
          if (def) {
            setSelectedBin(def.bin);
            setBankNumber(def.bank_number);
            setBankHolder(def.holder_name);
          }
        })
        .catch(() => {});
    }
  }, [modal, thread]);

  if (!modal || !thread) return null;

  const accountThreads = threads.filter((th) => th.account_id === thread.account_id);

  const normalizeLinkInput = (raw: string): string => {
    const trimmed = raw.trim();
    if (!trimmed) return "";
    return /^https?:\/\//i.test(trimmed) ? trimmed : `https://${trimmed}`;
  };

  const handleInspectLink = async () => {
    const normalized = normalizeLinkInput(linkUrl);
    if (!normalized) return;
    setLinkUrl(normalized);
    setCheckingLink(true);
    try {
      const [previewRes, scanRes] = await Promise.allSettled([
        zaloApi.inbox.parseLink(thread.account_id, normalized),
        zaloApi.inbox.scanURL(thread.account_id, normalized),
      ]);
      if (previewRes.status === "fulfilled") setLinkPreview(previewRes.value);
      if (scanRes.status === "fulfilled") setLinkScan(scanRes.value);
    } finally {
      setCheckingLink(false);
    }
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (submitting) return;
    setSubmitting(true);
    try {
      switch (modal.kind) {
        case "forward": {
          if (forwardTargets.size === 0) return;
          await zaloApi.inbox.forwardMessage(thread.account_id, {
            target_thread_ids: [...forwardTargets],
            msg_id: modal.message.zalo_msg_id || modal.message.id,
            ...(forwardNote.trim() ? { message: forwardNote.trim() } : {}),
          });
          toast.add({ title: t.inbox.forwardAction, type: "success" });
          onClose();
          break;
        }
        case "link": {
          const href = normalizeLinkInput(linkUrl);
          if (!href) return;
          await zaloApi.inbox.sendLink(thread.account_id, thread.thread_id, {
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
        case "card": {
          if (!cardUserId) return;
          const contact = friends.find((f) => f.user_id === cardUserId);
          await zaloApi.inbox.sendCard(thread.account_id, thread.thread_id, {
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
          await zaloApi.inbox.sendBankCard(thread.account_id, thread.thread_id, {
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
          const validOpts = pollOptions.map((o) => o.trim()).filter(Boolean);
          if (!pollQuestion.trim() || validOpts.length < 2) return;
          await zaloApi.boards.createPoll(thread.account_id, thread.thread_id, {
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
          await zaloApi.boards.createNote(thread.account_id, thread.thread_id, {
            title: noteTitle.trim(),
            pin_act: notePin,
          });
          onSuccessRefresh();
          onMessageAppended();
          onClose();
          break;
        }
        case "reminder": {
          if (!reminderTitle.trim()) return;
          const startMs = reminderTime ? new Date(reminderTime).getTime() : Date.now() + 3_600_000;
          await zaloApi.boards.createReminder(thread.account_id, thread.thread_id, {
            title: reminderTitle.trim(),
            start_time: Number.isFinite(startMs) ? startMs : Date.now() + 3_600_000,
            repeat: Number(reminderRepeat) || 0,
            thread_type: thread.thread_type,
          });
          onSuccessRefresh();
          onMessageAppended();
          onClose();
          break;
        }
        case "task": {
          if (!taskTitle.trim()) return;
          await api.tasks.create({
            account_id: thread.account_id,
            title: taskTitle.trim(),
            priority: taskPriority,
            source_thread_id: modal.sourceThreadId,
          });
          toast.add({ title: t.common.create, type: "success" });
          onClose();
          break;
        }
        case "report": {
          await zaloApi.contacts.reportUser(modal.accountId, modal.userId, {
            reason: Number(reportReason) || 1,
            ...(reportContent.trim() ? { content: reportContent.trim() } : {}),
          });
          toast.add({ title: t.common.save, type: "success" });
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
    card: t.inbox.sendCardAction,
    bank_card: t.inbox.sendBankCardAction,
    poll: t.inbox.createPollTitle,
    note: t.inbox.createNoteTitle,
    reminder: t.inbox.createReminderTitle,
    task: t.tasks.taskDialogCreateTitle,
    report: `${t.inbox.reportUserAction}: ${modal.kind === "report" ? modal.name : ""}`,
  };

  const friendItems = friends.map((f) => ({
    value: f.user_id,
    label: contactDisplayName(f),
  }));

  const bankItems = banks.map((b) => ({
    value: b.bin,
    label: `${b.short_name || b.code} · ${b.name}`,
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

  return (
    <ResponsiveDialog open onOpenChange={(v) => !v && onClose()}>
      <ResponsiveDialogContent className="sm:max-w-md">
        <ResponsiveDialogHeader>
          <ResponsiveDialogTitle>{titleMap[modal.kind]}</ResponsiveDialogTitle>
          <ResponsiveDialogDescription>{thread.display_name || thread.thread_id}</ResponsiveDialogDescription>
        </ResponsiveDialogHeader>

        <ResponsiveDialogBody>
          <form
            id="composer-tools-form"
            onSubmit={(e) => void handleSubmit(e)}
            className="flex flex-col gap-4"
          >
            {modal.kind === "forward" ? (
              <>
                <FieldSet className="gap-2.5">
                  <FieldLegend variant="label">{t.inbox.selectTargetThreads}</FieldLegend>
                  <ScrollArea className="max-h-56">
                    <FieldGroup className="gap-1.5 pe-1">
                      {accountThreads.map((th) => {
                        const checked = forwardTargets.has(th.thread_id);
                        const cid = `fwd-thread-${th.thread_id}`;
                        return (
                          <Field
                            key={th.thread_id}
                            orientation="horizontal"
                            className="items-center rounded-2xl border border-border/75 bg-surface px-3 py-2"
                          >
                            <FieldLabel htmlFor={cid} className="min-w-0 flex-1 font-normal">
                              <Checkbox
                                id={cid}
                                checked={checked}
                                onCheckedChange={() =>
                                  setForwardTargets((prev) => {
                                    const next = new Set(prev);
                                    if (next.has(th.thread_id)) next.delete(th.thread_id);
                                    else next.add(th.thread_id);
                                    return next;
                                  })
                                }
                              />
                              <span className="truncate text-sm">
                                {th.is_my_cloud ? t.inbox.myCloudTitle : th.display_name || th.thread_id}
                              </span>
                            </FieldLabel>
                          </Field>
                        );
                      })}
                    </FieldGroup>
                  </ScrollArea>
                </FieldSet>
                <Field>
                  <FieldLabel htmlFor="forward-note-input" className="sr-only">
                    {t.inbox.composerPlaceholder}
                  </FieldLabel>
                  <Input
                    id="forward-note-input"
                    value={forwardNote}
                    placeholder={t.inbox.composerPlaceholder}
                    onChange={(e) => setForwardNote(e.target.value)}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={(e) => {
                      if (e.key === "Enter" && isImeComposing(e)) e.preventDefault();
                    }}
                  />
                </Field>
              </>
            ) : null}

            {modal.kind === "link" ? (
              <FieldGroup className="gap-3">
                <Field>
                  <FieldLabel htmlFor="send-link-url">{t.inbox.linkUrlLabel}</FieldLabel>
                  <InputGroup>
                    <InputGroupInput
                      id="send-link-url"
                      type="text"
                      inputMode="url"
                      autoCorrect="off"
                      autoCapitalize="none"
                      spellCheck={false}
                      value={linkUrl}
                      placeholder={t.inbox.linkUrlPlaceholder}
                      onChange={(e) => {
                        setLinkUrl(e.target.value);
                        setLinkPreview(null);
                        setLinkScan(null);
                      }}
                      onCompositionEnd={onCompositionEnd}
                      onKeyDown={(e) => {
                        if (e.key === "Enter" && isImeComposing(e)) e.preventDefault();
                      }}
                    />
                    <InputGroupAddon align="inline-end">
                      <InputGroupButton
                        size="icon-xs"
                        aria-label={t.inbox.inspectLinkAction}
                        disabled={checkingLink || !linkUrl.trim()}
                        onClick={() => void handleInspectLink()}
                      >
                        {checkingLink ? <Spinner /> : <Link2Icon aria-hidden="true" />}
                      </InputGroupButton>
                    </InputGroupAddon>
                  </InputGroup>
                </Field>
                {linkScan && linkScan.risk_level !== "unknown" ? (
                  <Badge variant={linkScan.safe ? "secondary" : "destructive"} className="self-start">
                    {linkScan.safe ? (
                      <ShieldCheckIcon data-icon="inline-start" aria-hidden="true" />
                    ) : (
                      <ShieldAlertIcon data-icon="inline-start" aria-hidden="true" />
                    )}
                    <span>
                      {linkScan.safe ? t.inbox.linkSafeBadge : t.inbox.linkUnsafeBadge}
                    </span>
                  </Badge>
                ) : null}
                {linkPreview ? (
                  <Alert>
                    <AlertDescription className="flex flex-col gap-1">
                      <span className="font-medium">{linkPreview.title}</span>
                      <span className="text-xs text-muted-foreground">{linkPreview.description}</span>
                    </AlertDescription>
                  </Alert>
                ) : null}
              </FieldGroup>
            ) : null}

            {modal.kind === "card" ? (
              <Field>
                <FieldLabel>{t.inbox.selectContactsLabel}</FieldLabel>
                <Select
                  items={[{ value: null, label: t.inbox.selectContactsLabel }, ...friendItems]}
                  value={cardUserId}
                  onValueChange={(val) => setCardUserId(val)}
                >
                  <SelectTrigger className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      {friendItems.map((item) => (
                        <SelectItem key={item.value} value={item.value}>
                          {item.label}
                        </SelectItem>
                      ))}
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </Field>
            ) : null}

            {modal.kind === "bank_card" ? (
              <FieldGroup className="gap-3">
                {savedBankAccounts.length > 0 ? (
                  <ToggleGroup
                    size="sm"
                    variant="outline"
                    spacing={1}
                    aria-label={t.inbox.bankSelectLabel}
                    className="flex-wrap"
                    value={bankNumber ? [bankNumber] : []}
                    onValueChange={(vals) => {
                      const nextNum = vals[0];
                      const acct = savedBankAccounts.find((a) => a.bank_number === nextNum);
                      if (acct) {
                        setSelectedBin(acct.bin);
                        setBankNumber(acct.bank_number);
                        setBankHolder(acct.holder_name);
                      }
                    }}
                  >
                    {savedBankAccounts.map((acct) => (
                      <ToggleGroupItem key={acct.id} value={acct.bank_number}>
                        <CheckIcon aria-hidden="true" />
                        <span>{acct.bank_name}</span>
                      </ToggleGroupItem>
                    ))}
                  </ToggleGroup>
                ) : null}
                <Field>
                  <FieldLabel>{t.inbox.bankSelectLabel}</FieldLabel>
                  <Select
                    items={[{ value: null, label: t.inbox.bankSelectLabel }, ...bankItems]}
                    value={selectedBin}
                    onValueChange={(val) => setSelectedBin(val)}
                  >
                    <SelectTrigger className="w-full">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        {bankItems.map((item) => (
                          <SelectItem key={item.value} value={item.value}>
                            {item.label}
                          </SelectItem>
                        ))}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </Field>
                <Field>
                  <FieldLabel htmlFor="bank-number-input">{t.inbox.bankNumberLabel}</FieldLabel>
                  <Input
                    id="bank-number-input"
                    inputMode="numeric"
                    value={bankNumber}
                    onChange={(e) => setBankNumber(e.target.value)}
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor="bank-holder-input">{t.inbox.bankHolderLabel}</FieldLabel>
                  <Input
                    id="bank-holder-input"
                    value={bankHolder}
                    onChange={(e) => setBankHolder(e.target.value)}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={(e) => {
                      if (e.key === "Enter" && isImeComposing(e)) e.preventDefault();
                    }}
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor="bank-amount-input">{t.inbox.amountLabel}</FieldLabel>
                  <Input
                    id="bank-amount-input"
                    inputMode="numeric"
                    value={bankAmount}
                    onChange={(e) => setBankAmount(e.target.value)}
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor="bank-note-input">{t.inbox.transferNoteLabel}</FieldLabel>
                  <Input
                    id="bank-note-input"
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

            {modal.kind === "poll" ? (
              <FieldGroup className="gap-3">
                <Field>
                  <FieldLabel htmlFor="poll-question-input">{t.inbox.pollQuestionLabel}</FieldLabel>
                  <Input
                    id="poll-question-input"
                    value={pollQuestion}
                    onChange={(e) => setPollQuestion(e.target.value)}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={(e) => {
                      if (e.key === "Enter" && isImeComposing(e)) e.preventDefault();
                    }}
                  />
                </Field>
                {pollOptions.map((opt, idx) => (
                  <Field key={idx}>
                    <FieldLabel>
                      {interpolate(t.inbox.pollOptionLabel, { count: idx + 1 })}
                    </FieldLabel>
                    <div className="flex items-center gap-1.5">
                      <Input
                        value={opt}
                        onChange={(e) =>
                          setPollOptions((prev) =>
                            prev.map((v, i) => (i === idx ? e.target.value : v)),
                          )
                        }
                        onCompositionEnd={onCompositionEnd}
                        onKeyDown={(e) => {
                          if (e.key === "Enter" && isImeComposing(e)) e.preventDefault();
                        }}
                      />
                      {pollOptions.length > 2 ? (
                        <Button
                          type="button"
                          variant="ghost"
                          size="icon-sm"
                          aria-label={t.common.delete}
                          onClick={() =>
                            setPollOptions((prev) => prev.filter((_, i) => i !== idx))
                          }
                        >
                          <Trash2Icon aria-hidden="true" />
                        </Button>
                      ) : null}
                    </div>
                  </Field>
                ))}
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  onClick={() => setPollOptions((prev) => [...prev, ""])}
                >
                  <PlusIcon data-icon="inline-start" aria-hidden="true" />
                  <span>{t.inbox.addPollOption}</span>
                </Button>
                <Field orientation="horizontal">
                  <FieldContent>
                    <FieldLabel>{t.inbox.pollMultiChoice}</FieldLabel>
                  </FieldContent>
                  <Switch checked={pollMulti} onCheckedChange={setPollMulti} />
                </Field>
                <Field orientation="horizontal">
                  <FieldContent>
                    <FieldLabel>{t.inbox.pollAllowAddOption}</FieldLabel>
                  </FieldContent>
                  <Switch checked={pollAllowAdd} onCheckedChange={setPollAllowAdd} />
                </Field>
                <Field orientation="horizontal">
                  <FieldContent>
                    <FieldLabel>{t.inbox.pollAnonymous}</FieldLabel>
                  </FieldContent>
                  <Switch checked={pollAnonymous} onCheckedChange={setPollAnonymous} />
                </Field>
              </FieldGroup>
            ) : null}

            {modal.kind === "note" ? (
              <FieldGroup className="gap-3">
                <Field>
                  <FieldLabel htmlFor="note-title-input">{t.inbox.noteTitleLabel}</FieldLabel>
                  <Textarea
                    id="note-title-input"
                    rows={3}
                    value={noteTitle}
                    onChange={(e) => setNoteTitle(e.target.value)}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={(e) => {
                      if (e.key === "Enter" && isImeComposing(e)) e.preventDefault();
                    }}
                  />
                </Field>
                <Field orientation="horizontal">
                  <FieldContent>
                    <FieldLabel>{t.inbox.pinNoteLabel}</FieldLabel>
                  </FieldContent>
                  <Switch checked={notePin} onCheckedChange={setNotePin} />
                </Field>
              </FieldGroup>
            ) : null}

            {modal.kind === "reminder" ? (
              <FieldGroup className="gap-3">
                <Field>
                  <FieldLabel htmlFor="reminder-title-input">
                    {t.inbox.reminderTitleLabel}
                  </FieldLabel>
                  <Input
                    id="reminder-title-input"
                    value={reminderTitle}
                    onChange={(e) => setReminderTitle(e.target.value)}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={(e) => {
                      if (e.key === "Enter" && isImeComposing(e)) e.preventDefault();
                    }}
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor="reminder-time-input">{t.inbox.reminderTimeLabel}</FieldLabel>
                  <Input
                    id="reminder-time-input"
                    type="datetime-local"
                    value={reminderTime}
                    onChange={(e) => setReminderTime(e.target.value)}
                  />
                </Field>
                <Field>
                  <FieldLabel>{t.inbox.reminderRepeatLabel}</FieldLabel>
                  <Select
                    items={repeatItems}
                    value={reminderRepeat}
                    onValueChange={(val) => {
                      if (val) setReminderRepeat(val);
                    }}
                  >
                    <SelectTrigger className="w-full">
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

            {modal.kind === "task" ? (
              <FieldGroup className="gap-3">
                <Field>
                  <FieldLabel htmlFor="inbox-task-title">{t.tasks.titleField}</FieldLabel>
                  <Input
                    id="inbox-task-title"
                    value={taskTitle}
                    onChange={(e) => setTaskTitle(e.target.value)}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={(e) => {
                      if (e.key === "Enter" && isImeComposing(e)) e.preventDefault();
                    }}
                  />
                </Field>
                <Field>
                  <FieldLabel>{t.tasks.priorityField}</FieldLabel>
                  <Select
                    items={priorityItems}
                    value={taskPriority}
                    onValueChange={(val) => {
                      if (val) setTaskPriority(val as TaskPriority);
                    }}
                  >
                    <SelectTrigger className="w-full">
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
              </FieldGroup>
            ) : null}

            {modal.kind === "report" ? (
              <FieldGroup className="gap-3">
                <Field>
                  <FieldLabel htmlFor="report-content-input">
                    {t.inbox.reportReasonLabel}
                  </FieldLabel>
                  <Textarea
                    id="report-content-input"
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
          <Button type="submit" form="composer-tools-form" variant="brand" disabled={submitting}>
            {submitting ? <Spinner data-icon="inline-start" /> : null}
            <span>{t.common.save}</span>
          </Button>
        </ResponsiveDialogFooter>
      </ResponsiveDialogContent>
    </ResponsiveDialog>
  );
}

// ============================================================================
// Image Lightbox Dialog (with 15m Media Proxy Resign support)
// ============================================================================

export function MediaLightboxDialog({
  item,
  resignedUrls,
  onResignMediaUrl,
  onClose,
}: {
  item: MediaLightboxItem | null;
  resignedUrls: Record<string, string>;
  onResignMediaUrl: (accountId: string, url: string, msgId: string) => Promise<string | null>;
  onClose: () => void;
}) {
  const { t } = useI18n();
  const [resigning, setResigning] = React.useState(false);

  const effectiveUrl = item ? (resignedUrls[item.url] ?? item.url) : "";

  return (
    <Dialog open={item !== null} onOpenChange={(v) => !v && onClose()}>
      <DialogContent className="sm:max-w-3xl">
        <DialogHeader>
          <DialogTitle className="truncate">{item?.title || t.inbox.imageAlt}</DialogTitle>
          <DialogDescription className="sr-only">{t.inbox.imageAlt}</DialogDescription>
        </DialogHeader>
        {item ? (
          <div className="flex flex-col items-center gap-3">
            <img
              src={effectiveUrl}
              alt={item.title || t.inbox.imageAlt}
              className="max-h-[70dvh] w-auto rounded-2xl object-contain"
              onError={async () => {
                setResigning(true);
                try {
                  await onResignMediaUrl(item.accountId, item.url, "");
                } finally {
                  setResigning(false);
                }
              }}
            />
            <div className="flex flex-wrap items-center gap-2">
              <Button
                type="button"
                variant="outline"
                size="sm"
                disabled={resigning}
                onClick={async () => {
                  setResigning(true);
                  try {
                    await onResignMediaUrl(item.accountId, item.url, "");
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
              <Button
                render={<a href={effectiveUrl} download rel="noopener noreferrer" />}
                nativeButton={false}
                variant="brand"
                size="sm"
              >
                <DownloadIcon data-icon="inline-start" aria-hidden="true" />
                <span>{t.inbox.downloadAction}</span>
              </Button>
            </div>
          </div>
        ) : null}
      </DialogContent>
    </Dialog>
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
  const { t } = useI18n();
  const [busy, setBusy] = React.useState(false);

  if (!state) return null;

  let title = t.common.confirmDeleteTitle;
  let description = t.common.confirmDeleteDescription;
  let confirmLabel = t.common.delete;

  switch (state.kind) {
    case "delete_chat":
      title = interpolate(t.inbox.confirmDeleteChatTitle, {
        name: state.thread.display_name || state.thread.thread_id,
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
      confirmLabel = state.onlyMe ? t.inbox.deleteForMeAction : t.inbox.deleteForAllAction;
      break;
    case "block_user":
      title = interpolate(t.inbox.confirmBlockUserTitle, { name: state.name });
      description = t.inbox.confirmBlockUserDescription;
      confirmLabel = t.inbox.blockUserAction;
      break;
    case "remove_friend":
      title = interpolate(t.inbox.confirmRemoveFriendTitle, { name: state.name });
      description = t.inbox.confirmRemoveFriendDescription;
      confirmLabel = t.inbox.removeFriendAction;
      break;
    case "leave_group":
      title = interpolate(t.inbox.confirmLeaveGroupTitle, { name: state.name });
      description = t.inbox.confirmLeaveGroupDescription;
      confirmLabel = t.inbox.leaveGroupAction;
      break;
    case "disperse_group":
      title = interpolate(t.inbox.confirmDisperseGroupTitle, { name: state.name });
      description = t.inbox.confirmDisperseGroupDescription;
      confirmLabel = t.inbox.disperseGroupAction;
      break;
    case "transfer_owner":
      title = interpolate(t.inbox.transferOwnerConfirmTitle, { name: state.name });
      description = t.inbox.transferOwnerConfirmDescription;
      confirmLabel = t.inbox.transferOwnerAction;
      break;
    case "remove_member":
      title = interpolate(t.inbox.removeMemberConfirmTitle, { name: state.name });
      description = t.inbox.removeMemberConfirmDescription;
      confirmLabel = t.inbox.removeMemberAction;
      break;
    case "reset_hidden_pin":
      title = t.inbox.confirmResetPinTitle;
      description = t.inbox.confirmResetPinDescription;
      confirmLabel = t.inbox.hiddenPinResetAction;
      break;
  }

  return (
    <AlertDialog open onOpenChange={(v) => !v && onClose()}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{title}</AlertDialogTitle>
          <AlertDialogDescription>{description}</AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel disabled={busy}>{t.common.cancel}</AlertDialogCancel>
          <AlertDialogAction
            variant="destructive"
            disabled={busy}
            onClick={async () => {
              setBusy(true);
              try {
                await onConfirm(state);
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
            {busy ? <Spinner data-icon="inline-start" /> : null}
            <span>{confirmLabel}</span>
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}
