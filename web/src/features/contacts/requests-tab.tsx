import * as React from "react";
import {
  CheckIcon,
  Undo2Icon,
  UserPlusIcon,
  UsersIcon,
  XIcon,
} from "lucide-react";
import { LoadErrorAlert } from "@/components/load-error-alert";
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
import { Input } from "@/components/ui/input";
import { Item, ItemContent, ItemDescription } from "@/components/ui/item";
import { Separator } from "@/components/ui/separator";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { toast } from "@/components/ui/toast";
import { initialsFromName, sanitizeImageSrc } from "@/features/contacts/contact-helpers";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import { useI18n } from "@/i18n/context";
import { formatRelativeTime } from "@/i18n/formatters";
import { type ZaloFriendRequestDTO, zaloApi } from "@/lib/api-zalo";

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
    const key = `received:${req.user_id}`;
    setBusyKey(key);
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
    const key = `received:${req.user_id}`;
    setBusyKey(key);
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
    const key = `sent:${req.user_id}`;
    setBusyKey(key);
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
    const key = `recommendation:${req.user_id}`;
    const message = (greetings[req.user_id] ?? "").trim();
    setBusyKey(key);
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

  if (loadError) {
    return <LoadErrorAlert message={loadError} onRetry={() => void onReload()} />;
  }

  if (loading && requests.length === 0) {
    return (
      <div role="status" aria-label={t.common.loading} className="grid gap-4 md:grid-cols-2">
        {[0, 1, 2, 3].map((idx) => (
          <Card key={idx} size="sm">
            <CardHeader>
              <div className="flex items-center gap-3">
                <Skeleton className="size-10 shrink-0 rounded-full" />
                <div className="flex flex-1 flex-col gap-2">
                  <Skeleton className="h-4 w-32" />
                  <Skeleton className="h-3.5 w-48" />
                </div>
              </div>
            </CardHeader>
          </Card>
        ))}
      </div>
    );
  }

  if (requests.length === 0) {
    return (
      <Empty className="py-12">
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
      {grouped.received.length > 0 ? (
        <section className="flex flex-col gap-3">
          <div className="flex items-center gap-2">
            <h2 className="text-base font-semibold">{t.contacts.receivedHeading}</h2>
            <Badge variant="secondary" className="tabular-nums">
              {grouped.received.length}
            </Badge>
          </div>
          <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
            {grouped.received.map((req) => {
              const key = `received:${req.user_id}`;
              const isBusy = busyKey === key;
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
                        <CardTitle className="truncate text-sm">{name}</CardTitle>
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
                  <CardFooter className="flex items-center gap-2">
                    <Button
                      type="button"
                      size="sm"
                      className="flex-1"
                      disabled={isBusy}
                      onClick={() => void handleAccept(req)}
                    >
                      {isBusy ? (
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
                      disabled={isBusy}
                      onClick={() => void handleReject(req)}
                    >
                      <XIcon data-icon="inline-start" aria-hidden="true" />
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
              {grouped.sent.length}
            </Badge>
          </div>
          <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
            {grouped.sent.map((req) => {
              const key = `sent:${req.user_id}`;
              const isBusy = busyKey === key;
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
                        <CardTitle className="truncate text-sm">{name}</CardTitle>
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
                      disabled={isBusy}
                      onClick={() => void handleUndo(req)}
                    >
                      {isBusy ? (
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
              {grouped.recommendations.length}
            </Badge>
          </div>
          <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
            {grouped.recommendations.map((req) => {
              const key = `recommendation:${req.user_id}`;
              const isBusy = busyKey === key;
              const name = req.display_name || req.user_id;
              const avatarSrc = sanitizeImageSrc(req.avatar_url);
              const greeting = greetings[req.user_id] ?? "";
              return (
                <Card key={key} size="sm" className="flex flex-col">
                  <CardHeader>
                    <div className="flex items-center gap-3">
                      <Avatar className="size-10 shrink-0">
                        {avatarSrc ? <AvatarImage src={avatarSrc} alt={name} /> : null}
                        <AvatarFallback>{initialsFromName(name)}</AvatarFallback>
                      </Avatar>
                      <div className="min-w-0 flex-1">
                        <CardTitle className="truncate text-sm">{name}</CardTitle>
                        {req.message ? (
                          <CardDescription className="truncate text-xs">
                            {req.message}
                          </CardDescription>
                        ) : null}
                      </div>
                    </div>
                  </CardHeader>
                  <CardContent className="flex-1">
                    <Input
                      aria-label={t.contacts.requestMessagePlaceholder}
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
                  </CardContent>
                  <Separator />
                  <CardFooter>
                    <Button
                      type="button"
                      size="sm"
                      className="w-full"
                      disabled={isBusy}
                      onClick={() => void handleSendRecommendation(req)}
                    >
                      {isBusy ? (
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
