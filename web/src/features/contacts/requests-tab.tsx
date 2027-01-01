import * as React from "react";
import {
  CheckIcon,
  CopyIcon,
  Undo2Icon,
  UserPlusIcon,
  UsersIcon,
  XIcon,
} from "lucide-react";
import { CopyButton, useCopyToClipboard } from "@/components/copy-button";
import { FormattedTimestamp } from "@/components/copyable-table-row";
import { ListPagination } from "@/components/list-pagination";
import { LoadErrorAlert } from "@/components/load-error-alert";
import { SectionLoadingSkeleton } from "@/components/loading-state";
import { Avatar, AvatarFallback, AvatarImage } from "@/components/ui/avatar";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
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
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Item, ItemContent, ItemDescription } from "@/components/ui/item";
import { Separator } from "@/components/ui/separator";
import { Spinner } from "@/components/ui/spinner";
import { toast } from "@/components/ui/toast";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import {
  type FriendRequestAction,
  groupFriendRequests,
  sanitizeFriendRequestMessage,
} from "@/features/contacts/request-helpers";
import { useI18n } from "@/i18n/context";
import { formatNumber } from "@/i18n/formatters";
import { type ZaloFriendRequestDTO, zaloApi } from "@/lib/api-zalo";
import { initialsFromName } from "@/lib/initials";
import { sanitizeImageSrc } from "@/lib/media-url";

const RECOMMENDATIONS_PAGE_SIZE = 24;

export function RequestsTab({
  accountId,
  requests,
  loading,
  loadError,
  onReload,
  onRequestResolved,
}: {
  accountId: string;
  requests: ZaloFriendRequestDTO[];
  loading: boolean;
  loadError: string | null;
  onReload: (options?: { refreshFriends?: boolean }) => Promise<void>;
  onRequestResolved?: (accountId: string, userId: string, action: FriendRequestAction) => void;
}) {
  const { locale, t } = useI18n();
  const { copy } = useCopyToClipboard();
  const { onCompositionEnd, isImeComposing } = useImeEnterGuard();
  const accountIdRef = React.useRef(accountId);
  React.useLayoutEffect(() => {
    accountIdRef.current = accountId;
  }, [accountId]);

  const [busyKey, setBusyKey] = React.useState<string | null>(null);
  const [greetings, setGreetings] = React.useState<Record<string, string>>({});
  const [recPage, setRecPage] = React.useState(1);

  React.useEffect(() => {
    setGreetings({});
    setBusyKey(null);
    setRecPage(1);
  }, [accountId]);

  const grouped = React.useMemo(() => groupFriendRequests(requests), [requests]);

  const recTotalPages = Math.max(
    1,
    Math.ceil(grouped.recommendations.length / RECOMMENDATIONS_PAGE_SIZE),
  );
  const safeRecPage = Math.min(recPage, recTotalPages);

  React.useEffect(() => {
    if (recPage > recTotalPages) {
      setRecPage(recTotalPages);
    }
  }, [recPage, recTotalPages]);

  const paginatedRecommendations = React.useMemo(() => {
    const start = (safeRecPage - 1) * RECOMMENDATIONS_PAGE_SIZE;
    return grouped.recommendations.slice(start, start + RECOMMENDATIONS_PAGE_SIZE);
  }, [grouped.recommendations, safeRecPage]);

  const handleAccept = async (req: ZaloFriendRequestDTO) => {
    if (busyKey !== null) return;
    const targetAccountId = accountId;
    setBusyKey(`accept:${req.user_id}`);
    try {
      await zaloApi.contacts.acceptRequest(targetAccountId, req.user_id);
      onRequestResolved?.(targetAccountId, req.user_id, "accept");
      if (accountIdRef.current !== targetAccountId) return;
      toast.add({ title: t.contacts.requestAcceptedToast, type: "success" });
      await onReload({ refreshFriends: true });
    } catch (err) {
      if (accountIdRef.current !== targetAccountId) return;
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      if (accountIdRef.current === targetAccountId) {
        setBusyKey(null);
      }
    }
  };

  const handleReject = async (req: ZaloFriendRequestDTO) => {
    if (busyKey !== null) return;
    const targetAccountId = accountId;
    setBusyKey(`reject:${req.user_id}`);
    try {
      await zaloApi.contacts.rejectRequest(targetAccountId, req.user_id);
      onRequestResolved?.(targetAccountId, req.user_id, "reject");
      if (accountIdRef.current !== targetAccountId) return;
      toast.add({ title: t.contacts.requestRejectedToast, type: "info" });
      await onReload();
    } catch (err) {
      if (accountIdRef.current !== targetAccountId) return;
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      if (accountIdRef.current === targetAccountId) {
        setBusyKey(null);
      }
    }
  };

  const handleUndo = async (req: ZaloFriendRequestDTO) => {
    if (busyKey !== null) return;
    const targetAccountId = accountId;
    setBusyKey(`undo:${req.user_id}`);
    try {
      await zaloApi.contacts.undoRequest(targetAccountId, req.user_id);
      onRequestResolved?.(targetAccountId, req.user_id, "undo");
      if (accountIdRef.current !== targetAccountId) return;
      toast.add({ title: t.contacts.requestUndoneToast, type: "info" });
      await onReload();
    } catch (err) {
      if (accountIdRef.current !== targetAccountId) return;
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      if (accountIdRef.current === targetAccountId) {
        setBusyKey(null);
      }
    }
  };

  const handleSendRecommendation = async (req: ZaloFriendRequestDTO) => {
    if (busyKey !== null) return;
    const targetAccountId = accountId;
    const message = (greetings[req.user_id] ?? "").trim();
    setBusyKey(`send:${req.user_id}`);
    try {
      await zaloApi.contacts.sendRequest(targetAccountId, {
        user_id: req.user_id,
        ...(message ? { message } : {}),
      });
      onRequestResolved?.(targetAccountId, req.user_id, "send");
      if (accountIdRef.current !== targetAccountId) return;
      setGreetings((prev) => {
        const next = { ...prev };
        delete next[req.user_id];
        return next;
      });
      toast.add({ title: t.contacts.requestSentToast, type: "success" });
      await onReload();
    } catch (err) {
      if (accountIdRef.current !== targetAccountId) return;
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      if (accountIdRef.current === targetAccountId) {
        setBusyKey(null);
      }
    }
  };

  if (loadError && requests.length === 0) {
    return <LoadErrorAlert message={loadError} onRetry={() => void onReload()} />;
  }

  if (loading && requests.length === 0) {
    return <SectionLoadingSkeleton variant="grid" rows={4} />;
  }

  if (requests.length === 0) {
    return (
      <Empty>
        <EmptyHeader>
          <EmptyMedia variant="icon">
            <UsersIcon aria-hidden="true" />
          </EmptyMedia>
          <EmptyTitle>{t.contacts.noRequestsTitle}</EmptyTitle>
          <EmptyDescription>{t.contacts.noRequestsDescription}</EmptyDescription>
        </EmptyHeader>
      </Empty>
    );
  }

  return (
    <div className="flex flex-col gap-6">
      {loadError ? (
        <LoadErrorAlert message={loadError} onRetry={() => void onReload()} />
      ) : null}

      {grouped.received.length > 0 ? (
        <section className="flex flex-col gap-3" aria-labelledby="requests-received-heading">
          <div className="flex items-center gap-2">
            <h2 id="requests-received-heading" className="font-heading text-base font-semibold">
              {t.contacts.receivedHeading}
            </h2>
            <Badge variant="secondary" className="tabular-nums">
              {formatNumber(grouped.received.length, locale)}
            </Badge>
          </div>
          <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-3 2xl:grid-cols-4">
            {grouped.received.map((req) => {
              const key = `received:${req.user_id}`;
              const isAccepting = busyKey === `accept:${req.user_id}`;
              const isRejecting = busyKey === `reject:${req.user_id}`;
              const isRowBusy = isAccepting || isRejecting;
              const name = req.display_name || req.user_id;
              const avatarSrc = sanitizeImageSrc(req.avatar_url);
              const messageText = sanitizeFriendRequestMessage(req.message);
              return (
                <ContextMenu key={key}>
                  <ContextMenuTrigger className="select-text" render={<Card size="sm" />}>
                    <CardHeader>
                      <div className="flex items-center gap-3">
                        <Avatar size="lg" className="shrink-0">
                          {avatarSrc ? <AvatarImage src={avatarSrc} alt={name} /> : null}
                          <AvatarFallback>{initialsFromName(name)}</AvatarFallback>
                        </Avatar>
                        <div className="min-w-0 flex-1">
                          <CardTitle render={<h3 />} className="truncate">{name}</CardTitle>
                          {req.created_at > 0 ? (
                            <CardDescription className="text-xs tabular-nums">
                              <FormattedTimestamp
                                value={req.created_at}
                                locale={locale}
                                mode="relative"
                              />
                            </CardDescription>
                          ) : null}
                        </div>
                        <CopyButton value={name} />
                      </div>
                    </CardHeader>
                    {messageText ? (
                      <CardContent className="flex-1">
                        <Item variant="muted" size="xs">
                          <ItemContent>
                            <ItemDescription className="line-clamp-3">{messageText}</ItemDescription>
                          </ItemContent>
                        </Item>
                      </CardContent>
                    ) : null}
                    <Separator className="mt-auto" />
                    <CardFooter className="flex flex-wrap items-center gap-2">
                      <Button
                        type="button"
                        size="sm"
                        className="flex-1"
                        aria-label={`${t.contacts.acceptAction} — ${name}`}
                        disabled={isRowBusy || busyKey !== null}
                        onClick={() => void handleAccept(req)}
                      >
                        {isAccepting ? (
                          <Spinner data-icon="inline-start" />
                        ) : (
                          <CheckIcon data-icon="inline-start" aria-hidden="true" />
                        )}
                        <span>{t.contacts.acceptAction}</span>
                      </Button>
                      <Button
                        type="button"
                        variant="outline"
                        size="sm"
                        className="flex-1"
                        aria-label={`${t.contacts.rejectAction} — ${name}`}
                        disabled={isRowBusy || busyKey !== null}
                        onClick={() => void handleReject(req)}
                      >
                        {isRejecting ? (
                          <Spinner data-icon="inline-start" />
                        ) : (
                          <XIcon data-icon="inline-start" aria-hidden="true" />
                        )}
                        <span>{t.contacts.rejectAction}</span>
                      </Button>
                    </CardFooter>
                  </ContextMenuTrigger>
                  <ContextMenuContent>
                    <ContextMenuGroup>
                      <ContextMenuLabel className="truncate">{name}</ContextMenuLabel>
                    </ContextMenuGroup>
                    <ContextMenuSeparator />
                    <ContextMenuGroup>
                      <ContextMenuItem
                        disabled={isRowBusy || busyKey !== null}
                        onClick={() => void handleAccept(req)}
                      >
                        <CheckIcon aria-hidden="true" />
                        <span>{t.contacts.acceptAction}</span>
                      </ContextMenuItem>
                      <ContextMenuItem onClick={() => void copy(name)}>
                        <CopyIcon aria-hidden="true" />
                        <span>{t.common.copy}</span>
                      </ContextMenuItem>
                    </ContextMenuGroup>
                    <ContextMenuSeparator />
                    <ContextMenuGroup>
                      <ContextMenuItem
                        variant="destructive"
                        disabled={isRowBusy || busyKey !== null}
                        onClick={() => void handleReject(req)}
                      >
                        <XIcon aria-hidden="true" />
                        <span>{t.contacts.rejectAction}</span>
                      </ContextMenuItem>
                    </ContextMenuGroup>
                  </ContextMenuContent>
                </ContextMenu>
              );
            })}
          </div>
        </section>
      ) : null}

      {grouped.sent.length > 0 ? (
        <section className="flex flex-col gap-3" aria-labelledby="requests-sent-heading">
          <div className="flex items-center gap-2">
            <h2 id="requests-sent-heading" className="font-heading text-base font-semibold">
              {t.contacts.sentHeading}
            </h2>
            <Badge variant="secondary" className="tabular-nums">
              {formatNumber(grouped.sent.length, locale)}
            </Badge>
          </div>
          <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-3 2xl:grid-cols-4">
            {grouped.sent.map((req) => {
              const key = `sent:${req.user_id}`;
              const isUndoing = busyKey === `undo:${req.user_id}`;
              const name = req.display_name || req.user_id;
              const avatarSrc = sanitizeImageSrc(req.avatar_url);
              const messageText = sanitizeFriendRequestMessage(req.message);
              return (
                <ContextMenu key={key}>
                  <ContextMenuTrigger className="select-text" render={<Card size="sm" />}>
                    <CardHeader>
                      <div className="flex items-center gap-3">
                        <Avatar size="lg" className="shrink-0">
                          {avatarSrc ? <AvatarImage src={avatarSrc} alt={name} /> : null}
                          <AvatarFallback>{initialsFromName(name)}</AvatarFallback>
                        </Avatar>
                        <div className="min-w-0 flex-1">
                          <CardTitle render={<h3 />} className="truncate">{name}</CardTitle>
                          {req.created_at > 0 ? (
                            <CardDescription className="text-xs tabular-nums">
                              <FormattedTimestamp
                                value={req.created_at}
                                locale={locale}
                                mode="relative"
                              />
                            </CardDescription>
                          ) : null}
                        </div>
                        <CopyButton value={name} />
                      </div>
                    </CardHeader>
                    {messageText ? (
                      <CardContent className="flex-1">
                        <Item variant="muted" size="xs">
                          <ItemContent>
                            <ItemDescription className="line-clamp-3">{messageText}</ItemDescription>
                          </ItemContent>
                        </Item>
                      </CardContent>
                    ) : null}
                    <Separator className="mt-auto" />
                    <CardFooter>
                      <Button
                        type="button"
                        variant="outline"
                        size="sm"
                        className="w-full"
                        aria-label={`${t.contacts.undoRequestAction} — ${name}`}
                        disabled={isUndoing || busyKey !== null}
                        onClick={() => void handleUndo(req)}
                      >
                        {isUndoing ? (
                          <Spinner data-icon="inline-start" />
                        ) : (
                          <Undo2Icon data-icon="inline-start" aria-hidden="true" />
                        )}
                        <span>{t.contacts.undoRequestAction}</span>
                      </Button>
                    </CardFooter>
                  </ContextMenuTrigger>
                  <ContextMenuContent>
                    <ContextMenuGroup>
                      <ContextMenuLabel className="truncate">{name}</ContextMenuLabel>
                    </ContextMenuGroup>
                    <ContextMenuSeparator />
                    <ContextMenuGroup>
                      <ContextMenuItem onClick={() => void copy(name)}>
                        <CopyIcon aria-hidden="true" />
                        <span>{t.common.copy}</span>
                      </ContextMenuItem>
                    </ContextMenuGroup>
                    <ContextMenuSeparator />
                    <ContextMenuGroup>
                      <ContextMenuItem
                        variant="destructive"
                        disabled={isUndoing || busyKey !== null}
                        onClick={() => void handleUndo(req)}
                      >
                        <Undo2Icon aria-hidden="true" />
                        <span>{t.contacts.undoRequestAction}</span>
                      </ContextMenuItem>
                    </ContextMenuGroup>
                  </ContextMenuContent>
                </ContextMenu>
              );
            })}
          </div>
        </section>
      ) : null}

      {grouped.recommendations.length > 0 ? (
        <section
          className="flex flex-col gap-3"
          aria-labelledby="requests-recommendations-heading"
        >
          <div className="flex items-center gap-2">
            <h2
              id="requests-recommendations-heading"
              className="font-heading text-base font-semibold"
            >
              {t.contacts.recommendationsHeading}
            </h2>
            <Badge variant="secondary" className="tabular-nums">
              {formatNumber(grouped.recommendations.length, locale)}
            </Badge>
          </div>
          <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-3 2xl:grid-cols-4">
            {paginatedRecommendations.map((req) => {
              const key = `recommendation:${req.user_id}`;
              const isSending = busyKey === `send:${req.user_id}`;
              const name = req.display_name || req.user_id;
              const avatarSrc = sanitizeImageSrc(req.avatar_url);
              const messageText = sanitizeFriendRequestMessage(req.message);
              const greeting = greetings[req.user_id] ?? "";
              const greetingInputId = `req-greeting-${req.user_id}`;
              return (
                <ContextMenu key={key}>
                  <ContextMenuTrigger className="select-text" render={<Card size="sm" />}>
                    <CardHeader>
                      <div className="flex items-center gap-3">
                        <Avatar size="lg" className="shrink-0">
                          {avatarSrc ? <AvatarImage src={avatarSrc} alt={name} /> : null}
                          <AvatarFallback>{initialsFromName(name)}</AvatarFallback>
                        </Avatar>
                        <div className="min-w-0 flex-1">
                          <CardTitle render={<h3 />} className="truncate">{name}</CardTitle>
                          {messageText ? (
                            <CardDescription className="truncate text-xs">
                              {messageText}
                            </CardDescription>
                          ) : null}
                        </div>
                        <CopyButton value={name} />
                      </div>
                    </CardHeader>
                    <CardContent className="flex-1">
                      <FieldGroup>
                        <Field data-disabled={isSending || busyKey !== null || undefined}>
                          <FieldLabel htmlFor={greetingInputId} className="sr-only">
                            {t.contacts.requestMessageLabel}
                          </FieldLabel>
                          <Input
                            id={greetingInputId}
                            disabled={isSending || busyKey !== null}
                            placeholder={t.contacts.requestMessagePlaceholder}
                            value={greeting}
                            onCompositionEnd={onCompositionEnd}
                            onKeyDown={(e) => {
                              if (e.key === "Enter" && !isImeComposing(e)) {
                                e.preventDefault();
                                void handleSendRecommendation(req);
                              }
                            }}
                            onChange={(e) =>
                              setGreetings((prev) => ({ ...prev, [req.user_id]: e.target.value }))
                            }
                          />
                        </Field>
                      </FieldGroup>
                    </CardContent>
                    <Separator className="mt-auto" />
                    <CardFooter>
                      <Button
                        type="button"
                        variant="secondary"
                        size="sm"
                        className="w-full"
                        aria-label={`${t.contacts.sendRequestAction} — ${name}`}
                        disabled={isSending || busyKey !== null}
                        onClick={() => void handleSendRecommendation(req)}
                      >
                        {isSending ? (
                          <Spinner data-icon="inline-start" />
                        ) : (
                          <UserPlusIcon data-icon="inline-start" aria-hidden="true" />
                        )}
                        <span>{t.contacts.sendRequestAction}</span>
                      </Button>
                    </CardFooter>
                  </ContextMenuTrigger>
                  <ContextMenuContent>
                    <ContextMenuGroup>
                      <ContextMenuLabel className="truncate">{name}</ContextMenuLabel>
                    </ContextMenuGroup>
                    <ContextMenuSeparator />
                    <ContextMenuGroup>
                      <ContextMenuItem
                        disabled={isSending || busyKey !== null}
                        onClick={() => void handleSendRecommendation(req)}
                      >
                        <UserPlusIcon aria-hidden="true" />
                        <span>{t.contacts.sendRequestAction}</span>
                      </ContextMenuItem>
                      <ContextMenuItem onClick={() => void copy(name)}>
                        <CopyIcon aria-hidden="true" />
                        <span>{t.common.copy}</span>
                      </ContextMenuItem>
                    </ContextMenuGroup>
                  </ContextMenuContent>
                </ContextMenu>
              );
            })}
          </div>
          <ListPagination
            page={safeRecPage}
            pageSize={RECOMMENDATIONS_PAGE_SIZE}
            totalItems={grouped.recommendations.length}
            onPageChange={setRecPage}
          />
        </section>
      ) : null}
    </div>
  );
}
