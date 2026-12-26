import * as React from "react";
import {
  CheckIcon,
  Undo2Icon,
  UserPlusIcon,
  UsersIcon,
  XIcon,
} from "lucide-react";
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
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import { Field, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Item, ItemContent, ItemDescription } from "@/components/ui/item";
import { Separator } from "@/components/ui/separator";
import { Spinner } from "@/components/ui/spinner";
import { toast } from "@/components/ui/toast";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import { useI18n } from "@/i18n/context";
import { formatNumber, formatRelativeTime } from "@/i18n/formatters";
import { type ZaloFriendRequestDTO, zaloApi } from "@/lib/api-zalo";
import { initialsFromName } from "@/lib/initials";
import { sanitizeImageSrc } from "@/lib/media-url";

export function RequestsTab({
  accountId,
  requests,
  loading,
  loadError,
  onReload,
}: {
  accountId: string;
  requests: ZaloFriendRequestDTO[];
  loading: boolean;
  loadError: string | null;
  onReload: () => Promise<void>;
}) {
  const { locale, t } = useI18n();
  const { onCompositionEnd, isImeComposing } = useImeEnterGuard();

  const [busyKey, setBusyKey] = React.useState<string | null>(null);
  const [greetings, setGreetings] = React.useState<Record<string, string>>({});

  React.useEffect(() => {
    setGreetings({});
    setBusyKey(null);
  }, [accountId]);

  const grouped = React.useMemo(() => {
    const received: ZaloFriendRequestDTO[] = [];
    const sent: ZaloFriendRequestDTO[] = [];
    const recommendations: ZaloFriendRequestDTO[] = [];
    for (const req of requests) {
      if (req.direction === "received") received.push(req);
      else if (req.direction === "sent") sent.push(req);
      else recommendations.push(req);
    }
    return { received, sent, recommendations };
  }, [requests]);

  const handleAccept = async (req: ZaloFriendRequestDTO) => {
    if (busyKey !== null) return;
    setBusyKey(`accept:${req.user_id}`);
    try {
      await zaloApi.contacts.acceptRequest(accountId, req.user_id);
      toast.add({ title: t.contacts.requestAcceptedToast, type: "success" });
      await onReload();
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setBusyKey(null);
    }
  };

  const handleReject = async (req: ZaloFriendRequestDTO) => {
    if (busyKey !== null) return;
    setBusyKey(`reject:${req.user_id}`);
    try {
      await zaloApi.contacts.rejectRequest(accountId, req.user_id);
      toast.add({ title: t.contacts.requestRejectedToast, type: "info" });
      await onReload();
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setBusyKey(null);
    }
  };

  const handleUndo = async (req: ZaloFriendRequestDTO) => {
    if (busyKey !== null) return;
    setBusyKey(`undo:${req.user_id}`);
    try {
      await zaloApi.contacts.undoRequest(accountId, req.user_id);
      toast.add({ title: t.contacts.requestUndoneToast, type: "info" });
      await onReload();
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setBusyKey(null);
    }
  };

  const handleSendRecommendation = async (req: ZaloFriendRequestDTO) => {
    if (busyKey !== null) return;
    const message = (greetings[req.user_id] ?? "").trim();
    setBusyKey(`send:${req.user_id}`);
    try {
      await zaloApi.contacts.sendRequest(accountId, {
        user_id: req.user_id,
        ...(message ? { message } : {}),
      });
      setGreetings((prev) => {
        const next = { ...prev };
        delete next[req.user_id];
        return next;
      });
      toast.add({ title: t.contacts.requestSentToast, type: "success" });
      await onReload();
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setBusyKey(null);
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
        <section className="flex flex-col gap-3">
          <div className="flex items-center gap-2">
            <h2 className="text-base font-semibold">{t.contacts.receivedHeading}</h2>
            <Badge variant="secondary" className="tabular-nums">
              {formatNumber(grouped.received.length, locale)}
            </Badge>
          </div>
          <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
            {grouped.received.map((req) => {
              const key = `received:${req.user_id}`;
              const isAccepting = busyKey === `accept:${req.user_id}`;
              const isRejecting = busyKey === `reject:${req.user_id}`;
              const isRowBusy = isAccepting || isRejecting;
              const name = req.display_name || req.user_id;
              const avatarSrc = sanitizeImageSrc(req.avatar_url);
              return (
                <Card key={key} size="sm" className="flex flex-col">
                  <CardHeader>
                    <div className="flex items-center gap-3">
                      <Avatar className="size-10 shrink-0">
                        {avatarSrc ? <AvatarImage src={avatarSrc} alt={name} /> : null}
                        <AvatarFallback>{initialsFromName(name)}</AvatarFallback>
                      </Avatar>
                      <div className="min-w-0 flex-1">
                        <CardTitle render={<h3 />} className="truncate text-sm">{name}</CardTitle>
                        {req.created_at > 0 ? (
                          <CardDescription className="text-xs tabular-nums">
                            {formatRelativeTime(req.created_at, locale)}
                          </CardDescription>
                        ) : null}
                      </div>
                    </div>
                  </CardHeader>
                  {req.message ? (
                    <CardContent className="flex-1">
                      <Item variant="muted" size="xs">
                        <ItemContent>
                          <ItemDescription className="line-clamp-3">{req.message}</ItemDescription>
                        </ItemContent>
                      </Item>
                    </CardContent>
                  ) : (
                    <div className="flex-1" />
                  )}
                  <Separator />
                  <CardFooter className="flex flex-wrap items-center gap-2">
                    <Button
                      type="button"
                      size="sm"
                      className="flex-1"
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
                </Card>
              );
            })}
          </div>
        </section>
      ) : null}

      {grouped.sent.length > 0 ? (
        <section className="flex flex-col gap-3">
          <div className="flex items-center gap-2">
            <h2 className="text-base font-semibold">{t.contacts.sentHeading}</h2>
            <Badge variant="outline" className="tabular-nums">
              {formatNumber(grouped.sent.length, locale)}
            </Badge>
          </div>
          <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
            {grouped.sent.map((req) => {
              const key = `sent:${req.user_id}`;
              const isUndoing = busyKey === `undo:${req.user_id}`;
              const name = req.display_name || req.user_id;
              const avatarSrc = sanitizeImageSrc(req.avatar_url);
              return (
                <Card key={key} size="sm" className="flex flex-col">
                  <CardHeader>
                    <div className="flex items-center gap-3">
                      <Avatar className="size-10 shrink-0">
                        {avatarSrc ? <AvatarImage src={avatarSrc} alt={name} /> : null}
                        <AvatarFallback>{initialsFromName(name)}</AvatarFallback>
                      </Avatar>
                      <div className="min-w-0 flex-1">
                        <CardTitle render={<h3 />} className="truncate text-sm">{name}</CardTitle>
                        {req.created_at > 0 ? (
                          <CardDescription className="text-xs tabular-nums">
                            {formatRelativeTime(req.created_at, locale)}
                          </CardDescription>
                        ) : null}
                      </div>
                    </div>
                  </CardHeader>
                  {req.message ? (
                    <CardContent className="flex-1">
                      <Item variant="muted" size="xs">
                        <ItemContent>
                          <ItemDescription className="line-clamp-3">{req.message}</ItemDescription>
                        </ItemContent>
                      </Item>
                    </CardContent>
                  ) : (
                    <div className="flex-1" />
                  )}
                  <Separator />
                  <CardFooter>
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      className="w-full"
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
                </Card>
              );
            })}
          </div>
        </section>
      ) : null}

      {grouped.recommendations.length > 0 ? (
        <section className="flex flex-col gap-3">
          <div className="flex items-center gap-2">
            <h2 className="text-base font-semibold">{t.contacts.recommendationsHeading}</h2>
            <Badge variant="outline" className="tabular-nums">
              {formatNumber(grouped.recommendations.length, locale)}
            </Badge>
          </div>
          <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
            {grouped.recommendations.map((req) => {
              const key = `recommendation:${req.user_id}`;
              const isSending = busyKey === `send:${req.user_id}`;
              const name = req.display_name || req.user_id;
              const avatarSrc = sanitizeImageSrc(req.avatar_url);
              const greeting = greetings[req.user_id] ?? "";
              const greetingInputId = `req-greeting-${req.user_id}`;
              return (
                <Card key={key} size="sm" className="flex flex-col">
                  <CardHeader>
                    <div className="flex items-center gap-3">
                      <Avatar className="size-10 shrink-0">
                        {avatarSrc ? <AvatarImage src={avatarSrc} alt={name} /> : null}
                        <AvatarFallback>{initialsFromName(name)}</AvatarFallback>
                      </Avatar>
                      <div className="min-w-0 flex-1">
                        <CardTitle render={<h3 />} className="truncate text-sm">{name}</CardTitle>
                        {req.message ? (
                          <CardDescription className="truncate text-xs">
                            {req.message}
                          </CardDescription>
                        ) : null}
                      </div>
                    </div>
                  </CardHeader>
                  <CardContent className="flex-1">
                    <Field>
                      <FieldLabel htmlFor={greetingInputId} className="sr-only">
                        {t.contacts.requestMessagePlaceholder}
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
                  </CardContent>
                  <Separator />
                  <CardFooter>
                    <Button
                      type="button"
                      size="sm"
                      className="w-full"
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
                </Card>
              );
            })}
          </div>
        </section>
      ) : null}
    </div>
  );
}
