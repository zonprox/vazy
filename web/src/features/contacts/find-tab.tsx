import * as React from "react";
import {
  AtSignIcon,
  CheckIcon,
  CopyIcon,
  MessageSquareIcon,
  PhoneIcon,
  QrCodeIcon,
  RefreshCwIcon,
  SearchIcon,
  UserPlusIcon,
  XIcon,
} from "lucide-react";
import { CopyButton, useCopyToClipboard } from "@/components/copy-button";
import { LoadErrorAlert } from "@/components/load-error-alert";
import { SectionLoadingSkeleton } from "@/components/loading-state";
import { QrCodeFrame } from "@/components/qr-code-frame";
import { Avatar, AvatarFallback, AvatarImage } from "@/components/ui/avatar";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardAction,
  CardContent,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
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
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import { Field, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupInput,
} from "@/components/ui/input-group";
import { Item, ItemContent, ItemDescription } from "@/components/ui/item";
import { Separator } from "@/components/ui/separator";
import { Spinner } from "@/components/ui/spinner";
import { Textarea } from "@/components/ui/textarea";
import { toast } from "@/components/ui/toast";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import { useI18n } from "@/i18n/context";
import type { ZaloAccountDTO } from "@/lib/api";
import { type ZaloContactDTO, zaloApi } from "@/lib/api-zalo";
import { initialsFromName } from "@/lib/initials";
import { sanitizeImageSrc } from "@/lib/media-url";
import { contactLabel } from "./contact-helpers";

type FindMode = "phone" | "batch" | "username";

export function FindTab({
  account,
  onOpenChat,
  onRequestSent,
}: {
  account: ZaloAccountDTO;
  onOpenChat: (contact: ZaloContactDTO) => void;
  onRequestSent: () => Promise<void>;
}) {
  const { t } = useI18n();
  const { copy } = useCopyToClipboard();
  const { onCompositionEnd, isImeComposing } = useImeEnterGuard();

  const [mode, setMode] = React.useState<FindMode>("phone");
  const [phoneInput, setPhoneInput] = React.useState("");
  const [batchInput, setBatchInput] = React.useState("");
  const [usernameInput, setUsernameInput] = React.useState("");
  const [inputError, setInputError] = React.useState<string | null>(null);
  const [searching, setSearching] = React.useState(false);
  const [searchError, setSearchError] = React.useState<string | null>(null);
  const [hasSearched, setHasSearched] = React.useState(false);
  const [results, setResults] = React.useState<ZaloContactDTO[]>([]);
  const [greetings, setGreetings] = React.useState<Record<string, string>>({});
  const [sendingUid, setSendingUid] = React.useState<string | null>(null);
  const [sentUids, setSentUids] = React.useState<Set<string>>(new Set());

  const formRef = React.useRef<HTMLFormElement | null>(null);
  const phoneInputRef = React.useRef<HTMLInputElement | null>(null);
  const batchInputRef = React.useRef<HTMLTextAreaElement | null>(null);
  const usernameInputRef = React.useRef<HTMLInputElement | null>(null);

  // Personal QR state
  const [qrUrl, setQrUrl] = React.useState<string | null>(null);
  const [qrLoading, setQrLoading] = React.useState(false);
  const [qrError, setQrError] = React.useState<string | null>(null);
  const qrReqIdRef = React.useRef(0);
  const searchReqIdRef = React.useRef(0);

  const accountId = account.id;

  const loadPersonalQR = React.useCallback(async () => {
    const reqId = ++qrReqIdRef.current;
    setQrLoading(true);
    setQrError(null);
    try {
      let ownUid = account.zalo_uid.trim();
      if (!ownUid) {
        const profileRes = await zaloApi.account.getProfile(accountId);
        if (qrReqIdRef.current !== reqId) return;
        ownUid = profileRes.profile?.user_id?.trim() ?? "";
      }
      if (!ownUid) {
        setQrUrl(null);
        return;
      }
      const detail = await zaloApi.contacts.getDetail(accountId, ownUid);
      if (qrReqIdRef.current !== reqId) return;
      setQrUrl(sanitizeImageSrc(detail.qr_url) ?? null);
    } catch (err) {
      if (qrReqIdRef.current !== reqId) return;
      setQrUrl(null);
      setQrError(err instanceof Error ? err.message : t.common.errorGeneric);
    } finally {
      if (qrReqIdRef.current === reqId) {
        setQrLoading(false);
      }
    }
  }, [accountId, account.zalo_uid, t.common.errorGeneric]);

  React.useEffect(() => {
    searchReqIdRef.current += 1;
    setSearching(false);
    setSendingUid(null);
    setResults([]);
    setHasSearched(false);
    setSearchError(null);
    setInputError(null);
    setGreetings({});
    setSentUids(new Set());
    if (account.status === "connected") {
      void loadPersonalQR();
    } else {
      qrReqIdRef.current += 1;
      setQrLoading(false);
      setQrUrl(null);
      setQrError(null);
    }
    return () => {
      qrReqIdRef.current += 1;
      searchReqIdRef.current += 1;
    };
  }, [accountId, account.status, loadPersonalQR]);

  const handleSearch = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (searching) return;

    let payload: { phone?: string; phones?: string[]; username?: string } | null = null;
    if (mode === "phone") {
      const trimmed = phoneInput.trim();
      if (!trimmed) {
        setInputError(t.common.fieldRequired);
        phoneInputRef.current?.focus();
        return;
      }
      payload = { phone: trimmed };
    } else if (mode === "batch") {
      const phones = Array.from(
        new Set(
          batchInput
            .split(/[\n,;]+/)
            .map((s) => s.trim())
            .filter(Boolean),
        ),
      );
      if (phones.length === 0) {
        setInputError(t.common.fieldRequired);
        batchInputRef.current?.focus();
        return;
      }
      payload = { phones };
    } else {
      const cleaned = usernameInput.trim().replace(/^@+/, "");
      if (!cleaned) {
        setInputError(t.common.fieldRequired);
        usernameInputRef.current?.focus();
        return;
      }
      payload = { username: cleaned };
    }

    const reqId = ++searchReqIdRef.current;
    setInputError(null);
    setSearching(true);
    setSearchError(null);
    setHasSearched(true);
    try {
      const users = await zaloApi.contacts.search(accountId, payload);
      if (searchReqIdRef.current !== reqId) return;
      setResults(users);
    } catch (err) {
      if (searchReqIdRef.current !== reqId) return;
      setResults([]);
      setSearchError(err instanceof Error ? err.message : t.common.errorGeneric);
    } finally {
      if (searchReqIdRef.current === reqId) {
        setSearching(false);
      }
    }
  };

  const handleSendRequest = async (user: ZaloContactDTO) => {
    if (sendingUid) return;
    const message = (greetings[user.user_id] ?? "").trim();
    setSendingUid(user.user_id);
    try {
      await zaloApi.contacts.sendRequest(accountId, {
        user_id: user.user_id,
        ...(message ? { message } : {}),
      });
      setSentUids((prev) => new Set(prev).add(user.user_id));
      toast.add({ title: t.contacts.requestSentToast, type: "success" });
      await onRequestSent();
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setSendingUid(null);
    }
  };

  return (
    <div className="grid gap-6 lg:grid-cols-[minmax(0,1fr)_22rem] xl:grid-cols-[minmax(0,1fr)_26rem]">
      <div className="flex min-w-0 flex-col gap-4">
        <Card>
          <CardHeader>
            <CardTitle render={<h2 />}>
              {t.contacts.findTab}
            </CardTitle>
            <CardAction>
              <ToggleGroup<"phone" | "batch" | "username">
                size="sm"
                variant="outline"
                spacing={0}
                aria-label={t.contacts.findTab}
                value={[mode]}
                onValueChange={(vals) => {
                  const next = vals[0];
                  if (next) {
                    searchReqIdRef.current += 1;
                    setSearching(false);
                    setMode(next);
                    setResults([]);
                    setHasSearched(false);
                    setSearchError(null);
                    setInputError(null);
                  }
                }}
              >
                <ToggleGroupItem value="phone">{t.contacts.findModePhone}</ToggleGroupItem>
                <ToggleGroupItem value="batch">{t.contacts.findModeBatch}</ToggleGroupItem>
                <ToggleGroupItem value="username">{t.contacts.findModeUsername}</ToggleGroupItem>
              </ToggleGroup>
            </CardAction>
          </CardHeader>
          <CardContent>
            <search aria-label={t.contacts.findTab}>
              <form ref={formRef} id="find-contact-form" onSubmit={handleSearch} noValidate className="flex flex-col gap-4">
                <FieldGroup>
                  {mode === "phone" ? (
                    <Field
                      data-invalid={inputError ? true : undefined}
                      data-disabled={searching || undefined}
                    >
                      <FieldLabel htmlFor="find-phone-input">
                        {t.contacts.findModePhone}
                      </FieldLabel>
                      <InputGroup data-disabled={searching ? "true" : undefined}>
                        <InputGroupAddon align="inline-start">
                          <PhoneIcon aria-hidden="true" />
                        </InputGroupAddon>
                        <InputGroupInput
                          ref={phoneInputRef}
                          id="find-phone-input"
                          type="tel"
                          inputMode="tel"
                          required
                          disabled={searching}
                          autoCorrect="off"
                          autoCapitalize="none"
                          spellCheck={false}
                          placeholder={t.contacts.phonePlaceholder}
                          value={phoneInput}
                          aria-invalid={Boolean(inputError)}
                          aria-describedby={inputError ? "find-query-error" : undefined}
                          onCompositionEnd={onCompositionEnd}
                          onKeyDown={(e) => {
                            if (e.key === "Enter" && isImeComposing(e)) e.preventDefault();
                          }}
                          onChange={(e) => {
                            setPhoneInput(e.target.value);
                            if (inputError && e.target.value.trim()) setInputError(null);
                          }}
                          onBlur={() => {
                            if (hasSearched && !phoneInput.trim()) setInputError(t.common.fieldRequired);
                          }}
                        />
                        {phoneInput ? (
                          <InputGroupAddon align="inline-end">
                            <Tooltip>
                              <TooltipTrigger
                                render={
                                  <InputGroupButton
                                    type="button"
                                    size="icon-xs"
                                    disabled={searching}
                                    aria-label={t.common.clear}
                                    onClick={() => {
                                      setPhoneInput("");
                                      phoneInputRef.current?.focus();
                                    }}
                                  />
                                }
                              >
                                <XIcon aria-hidden="true" />
                              </TooltipTrigger>
                              <TooltipContent>{t.common.clear}</TooltipContent>
                            </Tooltip>
                          </InputGroupAddon>
                        ) : null}
                      </InputGroup>
                      {inputError ? (
                        <FieldError id="find-query-error">{inputError}</FieldError>
                      ) : null}
                    </Field>
                  ) : mode === "batch" ? (
                    <Field
                      data-invalid={inputError ? true : undefined}
                      data-disabled={searching || undefined}
                    >
                      <FieldLabel htmlFor="find-batch-input">
                        {t.contacts.findModeBatch}
                      </FieldLabel>
                      <Textarea
                        ref={batchInputRef}
                        id="find-batch-input"
                        required
                        disabled={searching}
                        rows={4}
                        autoCorrect="off"
                        autoCapitalize="none"
                        spellCheck={false}
                        placeholder={t.contacts.batchPhonesPlaceholder}
                        value={batchInput}
                        aria-invalid={Boolean(inputError)}
                        aria-describedby={inputError ? "find-query-error" : undefined}
                        onCompositionEnd={onCompositionEnd}
                        onChange={(e) => {
                          setBatchInput(e.target.value);
                          if (inputError && e.target.value.trim()) setInputError(null);
                        }}
                        onBlur={() => {
                          if (hasSearched && !batchInput.trim()) setInputError(t.common.fieldRequired);
                        }}
                      />
                      {inputError ? (
                        <FieldError id="find-query-error">{inputError}</FieldError>
                      ) : null}
                    </Field>
                  ) : (
                    <Field
                      data-invalid={inputError ? true : undefined}
                      data-disabled={searching || undefined}
                    >
                      <FieldLabel htmlFor="find-username-input">
                        {t.contacts.findModeUsername}
                      </FieldLabel>
                      <InputGroup data-disabled={searching ? "true" : undefined}>
                        <InputGroupAddon align="inline-start">
                          <AtSignIcon aria-hidden="true" />
                        </InputGroupAddon>
                        <InputGroupInput
                          ref={usernameInputRef}
                          id="find-username-input"
                          required
                          disabled={searching}
                          autoCorrect="off"
                          autoCapitalize="none"
                          spellCheck={false}
                          placeholder={t.contacts.usernamePlaceholder}
                          value={usernameInput}
                          aria-invalid={Boolean(inputError)}
                          aria-describedby={inputError ? "find-query-error" : undefined}
                          onCompositionEnd={onCompositionEnd}
                          onKeyDown={(e) => {
                            if (e.key === "Enter" && isImeComposing(e)) e.preventDefault();
                          }}
                          onChange={(e) => {
                            setUsernameInput(e.target.value);
                            if (inputError && e.target.value.trim().replace(/^@+/, "")) {
                              setInputError(null);
                            }
                          }}
                          onBlur={() => {
                            if (hasSearched && !usernameInput.trim().replace(/^@+/, "")) {
                              setInputError(t.common.fieldRequired);
                            }
                          }}
                        />
                        {usernameInput ? (
                          <InputGroupAddon align="inline-end">
                            <Tooltip>
                              <TooltipTrigger
                                render={
                                  <InputGroupButton
                                    type="button"
                                    size="icon-xs"
                                    disabled={searching}
                                    aria-label={t.common.clear}
                                    onClick={() => {
                                      setUsernameInput("");
                                      usernameInputRef.current?.focus();
                                    }}
                                  />
                                }
                              >
                                <XIcon aria-hidden="true" />
                              </TooltipTrigger>
                              <TooltipContent>{t.common.clear}</TooltipContent>
                            </Tooltip>
                          </InputGroupAddon>
                        ) : null}
                      </InputGroup>
                      {inputError ? (
                        <FieldError id="find-query-error">{inputError}</FieldError>
                      ) : null}
                    </Field>
                  )}
                </FieldGroup>
              </form>
            </search>
          </CardContent>
          <Separator />
          <CardFooter className="justify-end">
            <Button type="submit" form="find-contact-form" variant="brand" disabled={searching}>
              {searching ? (
                <Spinner data-icon="inline-start" />
              ) : (
                <SearchIcon data-icon="inline-start" aria-hidden="true" />
              )}
              <span>{t.contacts.searchAction}</span>
            </Button>
          </CardFooter>
        </Card>

        {searchError ? (
          <LoadErrorAlert
            message={searchError}
            onRetry={() => {
              formRef.current?.requestSubmit();
            }}
          />
        ) : null}

        {searching ? (
          <SectionLoadingSkeleton variant="grid" rows={4} />
        ) : hasSearched && results.length === 0 && !searchError ? (
          <Empty>
            <EmptyHeader>
              <EmptyMedia variant="icon">
                <SearchIcon aria-hidden="true" />
              </EmptyMedia>
              <EmptyTitle>{t.contacts.noSearchResultsTitle}</EmptyTitle>
              <EmptyDescription>{t.contacts.noSearchResultsDescription}</EmptyDescription>
            </EmptyHeader>
          </Empty>
        ) : results.length > 0 ? (
          <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-3 2xl:grid-cols-4">
            {results.map((user) => {
              const name = contactLabel(user);
              const avatarSrc = sanitizeImageSrc(user.avatar_url);
              const isSending = sendingUid === user.user_id;
              const isSent = sentUids.has(user.user_id);
              const greeting = greetings[user.user_id] ?? "";
              const greetingInputId = `find-greeting-${user.user_id}`;

              const copyValue =
                user.phone_number || (user.username ? `@${user.username}` : name);

              return (
                <ContextMenu key={user.user_id}>
                  <ContextMenuTrigger className="select-text" render={<Card size="sm" />}>
                    <CardHeader>
                      <div className="flex items-center gap-3">
                        <Avatar size="lg" className="shrink-0">
                          {avatarSrc ? <AvatarImage src={avatarSrc} alt={name} /> : null}
                          <AvatarFallback>{initialsFromName(name)}</AvatarFallback>
                        </Avatar>
                        <div className="min-w-0 flex-1">
                          <div className="flex flex-wrap items-center gap-2">
                            <CardTitle render={<h3 />} className="truncate">{name}</CardTitle>
                            {user.is_friend ? (
                              <Badge variant="secondary">{t.contacts.friendsTab}</Badge>
                            ) : null}
                          </div>
                          {user.username || user.phone_number ? (
                            <CardDescription className="flex flex-wrap items-center gap-2 text-xs">
                              {user.username ? <span className="font-mono">@{user.username}</span> : null}
                              {user.phone_number ? (
                                <span className="font-mono tabular-nums">{user.phone_number}</span>
                              ) : null}
                            </CardDescription>
                          ) : null}
                        </div>
                      </div>
                      <CardAction>
                        <CopyButton value={copyValue} />
                      </CardAction>
                    </CardHeader>

                    {user.bio_status || (!user.is_friend && !isSent) ? (
                      <CardContent className="flex flex-1 flex-col gap-3">
                        {user.bio_status ? (
                          <Item variant="muted" size="xs">
                            <ItemContent>
                              <ItemDescription className="line-clamp-3">
                                {user.bio_status}
                              </ItemDescription>
                            </ItemContent>
                          </Item>
                        ) : null}

                        {!user.is_friend && !isSent ? (
                          <FieldGroup>
                            <Field data-disabled={isSending || undefined}>
                              <FieldLabel htmlFor={greetingInputId} className="sr-only">
                                {t.contacts.requestMessageLabel}
                              </FieldLabel>
                              <Input
                                id={greetingInputId}
                                disabled={isSending}
                                placeholder={t.contacts.requestMessagePlaceholder}
                                value={greeting}
                                onCompositionEnd={onCompositionEnd}
                                onKeyDown={(e) => {
                                  if (e.key === "Enter" && !isImeComposing(e)) {
                                    e.preventDefault();
                                    void handleSendRequest(user);
                                  }
                                }}
                                onChange={(e) =>
                                  setGreetings((prev) => ({ ...prev, [user.user_id]: e.target.value }))
                                }
                              />
                            </Field>
                          </FieldGroup>
                        ) : null}
                      </CardContent>
                    ) : null}

                    <Separator className="mt-auto" />

                    <CardFooter className="flex flex-wrap items-center gap-2">
                      {!user.is_friend ? (
                        <Button
                          type="button"
                          variant="secondary"
                          size="sm"
                          className="flex-1"
                          disabled={sendingUid !== null || isSent}
                          aria-label={`${isSent ? t.contacts.requestSentBadge : t.contacts.sendRequestAction} — ${name}`}
                          onClick={() => void handleSendRequest(user)}
                        >
                          {isSending ? (
                            <Spinner data-icon="inline-start" />
                          ) : isSent ? (
                            <CheckIcon data-icon="inline-start" aria-hidden="true" />
                          ) : (
                            <UserPlusIcon data-icon="inline-start" aria-hidden="true" />
                          )}
                          <span>
                            {isSent ? t.contacts.requestSentBadge : t.contacts.sendRequestAction}
                          </span>
                        </Button>
                      ) : null}
                      <Button
                        type="button"
                        variant="outline"
                        size="sm"
                        className="flex-1"
                        aria-label={`${t.contacts.messageAction} — ${name}`}
                        onClick={() => onOpenChat(user)}
                      >
                        <MessageSquareIcon data-icon="inline-start" aria-hidden="true" />
                        <span>{t.contacts.messageAction}</span>
                      </Button>
                    </CardFooter>
                  </ContextMenuTrigger>
                  <ContextMenuContent>
                    <ContextMenuGroup>
                      <ContextMenuLabel className="truncate">{name}</ContextMenuLabel>
                    </ContextMenuGroup>
                    <ContextMenuSeparator />
                    <ContextMenuGroup>
                      <ContextMenuItem onClick={() => onOpenChat(user)}>
                        <MessageSquareIcon aria-hidden="true" />
                        <span>{t.contacts.messageAction}</span>
                      </ContextMenuItem>
                      {!user.is_friend && !isSent ? (
                        <ContextMenuItem
                          disabled={sendingUid !== null}
                          onClick={() => void handleSendRequest(user)}
                        >
                          <UserPlusIcon aria-hidden="true" />
                          <span>{t.contacts.sendRequestAction}</span>
                        </ContextMenuItem>
                      ) : null}
                      <ContextMenuItem
                        onClick={() =>
                          void copy(user.phone_number || (user.username ? `@${user.username}` : name))
                        }
                      >
                        <CopyIcon aria-hidden="true" />
                        <span>{t.common.copy}</span>
                      </ContextMenuItem>
                    </ContextMenuGroup>
                  </ContextMenuContent>
                </ContextMenu>
              );
            })}
          </div>
        ) : null}
      </div>

      <Card className="h-fit">
        <CardHeader>
          <CardTitle render={<h2 />}>
            {t.contacts.myQrTitle}
          </CardTitle>
          <CardDescription>{t.contacts.myQrDescription}</CardDescription>
          <CardAction>
            <Tooltip>
              <TooltipTrigger
                render={
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-sm"
                    disabled={qrLoading}
                    aria-label={t.common.refresh}
                    onClick={() => void loadPersonalQR()}
                  />
                }
              >
                {qrLoading ? <Spinner /> : <RefreshCwIcon aria-hidden="true" />}
              </TooltipTrigger>
              <TooltipContent>{t.common.refresh}</TooltipContent>
            </Tooltip>
          </CardAction>
        </CardHeader>
        <CardContent className="flex flex-col items-center gap-3">
          {qrLoading ? (
            <SectionLoadingSkeleton variant="media" />
          ) : qrError ? (
            <LoadErrorAlert
              message={qrError}
              onRetry={() => void loadPersonalQR()}
            />
          ) : qrUrl ? (
            <QrCodeFrame src={qrUrl} alt={t.contacts.myQrTitle} />
          ) : (
            <Empty size="sm">
              <EmptyHeader>
                <EmptyMedia variant="icon">
                  <QrCodeIcon aria-hidden="true" />
                </EmptyMedia>
                <EmptyTitle>{t.contacts.myQrEmptyTitle}</EmptyTitle>
                <EmptyDescription>{t.connections.statusLabels[account.status]}</EmptyDescription>
              </EmptyHeader>
            </Empty>
          )}
        </CardContent>
      </Card>
    </div>
  );
}
