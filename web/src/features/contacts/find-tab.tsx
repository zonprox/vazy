import * as React from "react";
import {
  MessageSquareIcon,
  QrCodeIcon,
  RefreshCwIcon,
  SearchIcon,
  UserPlusIcon,
} from "lucide-react";
import { LoadErrorAlert } from "@/components/load-error-alert";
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
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Item, ItemContent, ItemDescription } from "@/components/ui/item";
import { Separator } from "@/components/ui/separator";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { Textarea } from "@/components/ui/textarea";
import { toast } from "@/components/ui/toast";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import {
  contactPrimaryName,
  initialsFromName,
  sanitizeImageSrc,
} from "@/features/contacts/contact-helpers";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import { useI18n } from "@/i18n/context";
import type { ZaloAccountDTO } from "@/lib/api";
import { type ZaloContactDTO, zaloApi } from "@/lib/api-zalo";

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
  const { onCompositionEnd, isImeComposing } = useImeEnterGuard();

  const [mode, setMode] = React.useState<FindMode>("phone");
  const [phoneInput, setPhoneInput] = React.useState("");
  const [batchInput, setBatchInput] = React.useState("");
  const [usernameInput, setUsernameInput] = React.useState("");
  const [searching, setSearching] = React.useState(false);
  const [searchError, setSearchError] = React.useState<string | null>(null);
  const [hasSearched, setHasSearched] = React.useState(false);
  const [results, setResults] = React.useState<ZaloContactDTO[]>([]);
  const [greetings, setGreetings] = React.useState<Record<string, string>>({});
  const [sendingUid, setSendingUid] = React.useState<string | null>(null);
  const [sentUids, setSentUids] = React.useState<Set<string>>(new Set());

  // Personal QR state
  const [qrUrl, setQrUrl] = React.useState<string | null>(null);
  const [qrLoading, setQrLoading] = React.useState(false);
  const [qrError, setQrError] = React.useState<string | null>(null);
  const resignedQrRef = React.useRef<string | null>(null);

  const accountId = account.id;

  const loadPersonalQR = React.useCallback(async () => {
    setQrLoading(true);
    setQrError(null);
    resignedQrRef.current = null;
    try {
      let ownUid = account.zalo_uid.trim();
      if (!ownUid) {
        const profileRes = await zaloApi.account.getProfile(accountId);
        ownUid = profileRes.profile?.user_id?.trim() ?? "";
      }
      if (!ownUid) {
        setQrUrl(null);
        return;
      }
      const detail = await zaloApi.contacts.getDetail(accountId, ownUid);
      setQrUrl(sanitizeImageSrc(detail.qr_url) ?? null);
    } catch (err) {
      setQrUrl(null);
      setQrError(err instanceof Error ? err.message : t.common.errorGeneric);
    } finally {
      setQrLoading(false);
    }
  }, [accountId, account.zalo_uid, t.common.errorGeneric]);

  React.useEffect(() => {
    setResults([]);
    setHasSearched(false);
    setSearchError(null);
    setGreetings({});
    setSentUids(new Set());
    void loadPersonalQR();
  }, [accountId, loadPersonalQR]);

  const handleQrImageError = async () => {
    if (!qrUrl || resignedQrRef.current === qrUrl) {
      setQrError(t.common.loadFailedTitle);
      return;
    }
    resignedQrRef.current = qrUrl;
    try {
      const res = await zaloApi.inbox.resignMedia(accountId, { urls: [qrUrl] });
      const fresh = sanitizeImageSrc(res.urls[qrUrl]);
      if (fresh) {
        setQrUrl(fresh);
        return;
      }
      setQrError(t.common.loadFailedTitle);
    } catch {
      setQrError(t.common.loadFailedTitle);
    }
  };

  const handleSearch = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (searching) return;

    let payload: { phone?: string; phones?: string[]; username?: string } | null = null;
    if (mode === "phone") {
      const trimmed = phoneInput.trim();
      if (!trimmed) return;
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
      if (phones.length === 0) return;
      payload = { phones };
    } else {
      const cleaned = usernameInput.trim().replace(/^@+/, "");
      if (!cleaned) return;
      payload = { username: cleaned };
    }

    setSearching(true);
    setSearchError(null);
    setHasSearched(true);
    try {
      const users = await zaloApi.contacts.search(accountId, payload);
      setResults(users);
    } catch (err) {
      setResults([]);
      setSearchError(err instanceof Error ? err.message : t.common.errorGeneric);
    } finally {
      setSearching(false);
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
    <div className="grid gap-6 lg:grid-cols-[minmax(0,1fr)_20rem]">
      <div className="flex min-w-0 flex-col gap-4">
        <Card>
          <CardHeader>
            <CardTitle render={<h2 />} className="text-base">
              {t.contacts.findTab}
            </CardTitle>
            <CardAction>
              <ToggleGroup
                size="sm"
                variant="outline"
                spacing={0}
                aria-label={t.contacts.findTab}
                value={[mode]}
                onValueChange={(vals) => {
                  const next = vals[0] as FindMode | undefined;
                  if (next) {
                    setMode(next);
                    setSearchError(null);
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
            <search>
              <form onSubmit={handleSearch} className="flex flex-col gap-4">
                <FieldGroup>
                  {mode === "phone" ? (
                    <Field>
                      <FieldLabel htmlFor="find-phone-input">
                        {t.contacts.findModePhone}
                      </FieldLabel>
                      <Input
                        id="find-phone-input"
                        type="tel"
                        inputMode="tel"
                        autoCorrect="off"
                        autoCapitalize="none"
                        spellCheck={false}
                        placeholder={t.contacts.phonePlaceholder}
                        value={phoneInput}
                        onCompositionEnd={onCompositionEnd}
                        onKeyDown={(e) => {
                          if (e.key === "Enter" && isImeComposing(e)) e.preventDefault();
                        }}
                        onChange={(e) => setPhoneInput(e.target.value)}
                      />
                    </Field>
                  ) : mode === "batch" ? (
                    <Field>
                      <FieldLabel htmlFor="find-batch-input">
                        {t.contacts.findModeBatch}
                      </FieldLabel>
                      <Textarea
                        id="find-batch-input"
                        rows={4}
                        autoCorrect="off"
                        autoCapitalize="none"
                        spellCheck={false}
                        placeholder={t.contacts.batchPhonesPlaceholder}
                        value={batchInput}
                        onCompositionEnd={onCompositionEnd}
                        onChange={(e) => setBatchInput(e.target.value)}
                      />
                    </Field>
                  ) : (
                    <Field>
                      <FieldLabel htmlFor="find-username-input">
                        {t.contacts.findModeUsername}
                      </FieldLabel>
                      <Input
                        id="find-username-input"
                        autoCorrect="off"
                        autoCapitalize="none"
                        spellCheck={false}
                        placeholder={t.contacts.usernamePlaceholder}
                        value={usernameInput}
                        onCompositionEnd={onCompositionEnd}
                        onKeyDown={(e) => {
                          if (e.key === "Enter" && isImeComposing(e)) e.preventDefault();
                        }}
                        onChange={(e) => setUsernameInput(e.target.value)}
                      />
                    </Field>
                  )}
                </FieldGroup>

                <div className="flex justify-end">
                  <Button type="submit" variant="brand" disabled={searching}>
                    {searching ? (
                      <Spinner data-icon="inline-start" />
                    ) : (
                      <SearchIcon data-icon="inline-start" aria-hidden="true" />
                    )}
                    <span>{t.contacts.searchAction}</span>
                  </Button>
                </div>
              </form>
            </search>
          </CardContent>
        </Card>

        {searchError ? <LoadErrorAlert message={searchError} /> : null}

        {searching ? (
          <div role="status" aria-label={t.common.loading} className="grid gap-3 md:grid-cols-2">
            {[0, 1].map((idx) => (
              <Card key={idx} size="sm">
                <CardHeader>
                  <div className="flex items-center gap-3">
                    <Skeleton className="size-10 shrink-0 rounded-full" />
                    <div className="flex flex-1 flex-col gap-2">
                      <Skeleton className="h-4 w-32" />
                      <Skeleton className="h-3.5 w-24" />
                    </div>
                  </div>
                </CardHeader>
              </Card>
            ))}
          </div>
        ) : hasSearched && results.length === 0 && !searchError ? (
          <Empty className="py-10">
            <EmptyHeader>
              <EmptyMedia variant="icon">
                <SearchIcon aria-hidden="true" />
              </EmptyMedia>
              <EmptyTitle>{t.contacts.noSearchResultsTitle}</EmptyTitle>
              <EmptyDescription>{t.contacts.noSearchResultsDescription}</EmptyDescription>
            </EmptyHeader>
          </Empty>
        ) : results.length > 0 ? (
          <div className="grid gap-3 md:grid-cols-2">
            {results.map((user) => {
              const name = contactPrimaryName(user);
              const avatarSrc = sanitizeImageSrc(user.avatar_url);
              const isSending = sendingUid === user.user_id;
              const isSent = sentUids.has(user.user_id);
              const greeting = greetings[user.user_id] ?? "";

              return (
                <Card key={user.user_id} size="sm" className="flex flex-col">
                  <CardHeader>
                    <div className="flex items-center gap-3">
                      <Avatar className="size-11 shrink-0">
                        {avatarSrc ? <AvatarImage src={avatarSrc} alt={name} /> : null}
                        <AvatarFallback>{initialsFromName(name)}</AvatarFallback>
                      </Avatar>
                      <div className="min-w-0 flex-1">
                        <div className="flex flex-wrap items-center gap-2">
                          <CardTitle className="truncate text-sm">{name}</CardTitle>
                          {user.is_friend ? (
                            <Badge variant="secondary">{t.contacts.friendsTab}</Badge>
                          ) : null}
                        </div>
                        <CardDescription className="flex flex-wrap items-center gap-2 text-xs">
                          {user.username ? <span className="font-mono">@{user.username}</span> : null}
                          {user.phone_number ? (
                            <span className="font-mono tabular-nums">{user.phone_number}</span>
                          ) : null}
                        </CardDescription>
                      </div>
                    </div>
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
                        <Input
                          aria-label={t.contacts.requestMessagePlaceholder}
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
                      ) : null}
                    </CardContent>
                  ) : (
                    <div className="flex-1" />
                  )}

                  <Separator />

                  <CardFooter className="flex flex-wrap items-center gap-2">
                    {!user.is_friend ? (
                      <Button
                        type="button"
                        size="sm"
                        className="flex-1"
                        disabled={isSending || isSent}
                        onClick={() => void handleSendRequest(user)}
                      >
                        {isSending ? (
                          <Spinner data-icon="inline-start" />
                        ) : (
                          <UserPlusIcon data-icon="inline-start" aria-hidden="true" />
                        )}
                        <span>
                          {isSent ? t.contacts.sentHeading : t.contacts.sendRequestAction}
                        </span>
                      </Button>
                    ) : null}
                    <Button
                      type="button"
                      variant={user.is_friend ? "default" : "outline"}
                      size="sm"
                      className="flex-1"
                      onClick={() => onOpenChat(user)}
                    >
                      <MessageSquareIcon data-icon="inline-start" aria-hidden="true" />
                      <span>{t.contacts.messageAction}</span>
                    </Button>
                  </CardFooter>
                </Card>
              );
            })}
          </div>
        ) : null}
      </div>

      <Card className="h-fit">
        <CardHeader>
          <CardTitle render={<h2 />} className="text-base">
            {t.contacts.myQrTitle}
          </CardTitle>
          <CardDescription>{t.contacts.myQrDescription}</CardDescription>
          <CardAction>
            <Button
              type="button"
              variant="ghost"
              size="icon-sm"
              disabled={qrLoading}
              aria-label={t.common.refresh}
              onClick={() => void loadPersonalQR()}
            >
              {qrLoading ? <Spinner /> : <RefreshCwIcon aria-hidden="true" />}
            </Button>
          </CardAction>
        </CardHeader>
        <CardContent className="flex flex-col items-center gap-3">
          {qrLoading ? (
            <Skeleton className="size-52 rounded-2xl" />
          ) : qrError ? (
            <LoadErrorAlert
              message={qrError}
              retryLabel={t.inbox.resignMediaAction}
              onRetry={() => void loadPersonalQR()}
            />
          ) : qrUrl ? (
            <div className="flex size-56 items-center justify-center rounded-3xl border border-border/80 bg-qr-canvas p-3">
              <img
                src={qrUrl}
                alt={t.contacts.myQrTitle}
                width={200}
                height={200}
                decoding="async"
                className="size-full rounded-2xl object-contain"
                onError={() => void handleQrImageError()}
              />
            </div>
          ) : (
            <Empty className="py-6">
              <EmptyHeader>
                <EmptyMedia variant="icon">
                  <QrCodeIcon aria-hidden="true" />
                </EmptyMedia>
                <EmptyTitle>{t.contacts.myQrTitle}</EmptyTitle>
                <EmptyDescription>{t.connections.statusLabels[account.status]}</EmptyDescription>
              </EmptyHeader>
            </Empty>
          )}
        </CardContent>
      </Card>
    </div>
  );
}
