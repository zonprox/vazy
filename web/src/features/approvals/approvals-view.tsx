import * as React from "react";
import {
  TriangleAlertIcon,
  CheckCheckIcon,
  CheckIcon,
  PencilIcon,
  RefreshCwIcon,
  XIcon,
} from "lucide-react";
import { PageHeader } from "@/components/page-header";
import {
  ResponsiveDialog,
  ResponsiveDialogBody,
  ResponsiveDialogContent,
  ResponsiveDialogDescription,
  ResponsiveDialogFooter,
  ResponsiveDialogHeader,
  ResponsiveDialogTitle,
} from "@/components/responsive-dialog";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Bubble, BubbleContent } from "@/components/ui/bubble";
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
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Item, ItemContent, ItemDescription, ItemTitle } from "@/components/ui/item";
import { Separator } from "@/components/ui/separator";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { Textarea } from "@/components/ui/textarea";
import { toast } from "@/components/ui/toast";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import { interpolate, useI18n } from "@/i18n/context";
import { formatNumber, formatPercent, formatRelativeTime } from "@/i18n/formatters";
import { ApiError, api, type ApprovalDTO } from "@/lib/api";
import { useWorkspace } from "@/lib/workspace-context";

type ActionFilter = "all" | ApprovalDTO["action_type"];

function extractDraftText(payload: Record<string, unknown>): string {
  const candidate = payload.text ?? payload.title ?? payload.note ?? "";
  if (typeof candidate === "string") return candidate;
  return JSON.stringify(payload, null, 2);
}

export default function ApprovalsView() {
  const { activeAccountId, refreshPendingCount, subscribeEvents } = useWorkspace();
  const { locale, t } = useI18n();
  const { onCompositionEnd, isImeComposing } = useImeEnterGuard();

  const [items, setItems] = React.useState<ApprovalDTO[]>([]);
  const [actionFilter, setActionFilter] = React.useState<ActionFilter>("all");
  const [loading, setLoading] = React.useState(true);
  const [loadError, setLoadError] = React.useState<string | null>(null);
  const [busyId, setBusyId] = React.useState<string | null>(null);
  const [editing, setEditing] = React.useState<ApprovalDTO | null>(null);
  const [editedText, setEditedText] = React.useState("");

  const loadApprovals = React.useCallback(async () => {
    setLoading(true);
    setLoadError(null);
    try {
      const list = await api.approvals.list(activeAccountId, "pending");
      setItems(list);
    } catch (err) {
      setLoadError(err instanceof Error ? err.message : t.common.errorGeneric);
    } finally {
      setLoading(false);
    }
  }, [activeAccountId, t.common.errorGeneric]);

  React.useEffect(() => {
    void loadApprovals();
  }, [loadApprovals]);

  React.useEffect(() => {
    return subscribeEvents((event) => {
      if (event.type === "approval.created" || event.type === "approval.resolved") {
        void loadApprovals();
      }
    });
  }, [subscribeEvents, loadApprovals]);

  const presentTypes = React.useMemo(() => {
    const counts = new Map<ApprovalDTO["action_type"], number>();
    for (const item of items) {
      counts.set(item.action_type, (counts.get(item.action_type) ?? 0) + 1);
    }
    return [...counts.entries()];
  }, [items]);

  const filteredItems = React.useMemo(() => {
    if (actionFilter === "all") return items;
    return items.filter((item) => item.action_type === actionFilter);
  }, [items, actionFilter]);

  const handleResolveError = (err: unknown) => {
    if (err instanceof ApiError && err.status === 409) {
      toast.add({ title: t.approvals.conflictToast, type: "warning" });
      void loadApprovals();
      void refreshPendingCount();
      return;
    }
    toast.add({
      title: err instanceof Error ? err.message : t.common.errorGeneric,
      type: "error",
    });
  };

  const handleApprove = async (item: ApprovalDTO, customText?: string) => {
    setBusyId(item.id);
    try {
      await api.approvals.approve(item.id, customText);
      setItems((prev) => prev.filter((x) => x.id !== item.id));
      setEditing(null);
      await refreshPendingCount();
      toast.add({ title: t.approvals.approvedToast, type: "success" });
    } catch (err) {
      handleResolveError(err);
    } finally {
      setBusyId(null);
    }
  };

  const handleReject = async (item: ApprovalDTO) => {
    setBusyId(item.id);
    try {
      await api.approvals.reject(item.id);
      setItems((prev) => prev.filter((x) => x.id !== item.id));
      await refreshPendingCount();
      toast.add({ title: t.approvals.rejectedToast, type: "info" });
    } catch (err) {
      handleResolveError(err);
    } finally {
      setBusyId(null);
    }
  };

  return (
    <div className="flex flex-col gap-6">
      <PageHeader
        eyebrow={t.approvals.eyebrow}
        title={t.approvals.title}
        subtitle={t.approvals.subtitle}
        actions={
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={loading}
            onClick={() => void loadApprovals()}
          >
            {loading ? (
              <Spinner data-icon="inline-start" />
            ) : (
              <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
            )}
            <span>{t.common.refresh}</span>
          </Button>
        }
      />

      {presentTypes.length > 1 ? (
        <div className="flex flex-wrap items-center gap-2">
          <ToggleGroup
            size="sm"
            variant="outline"
            spacing={0}
            aria-label={t.approvals.title}
            value={[actionFilter]}
            onValueChange={(vals) => {
              const next = vals[0] as ActionFilter | undefined;
              if (next) setActionFilter(next);
            }}
          >
            <ToggleGroupItem value="all" className="tabular-nums">
              {interpolate(t.approvals.filterAll, { count: items.length })}
            </ToggleGroupItem>
            {presentTypes.map(([actionType, count]) => (
              <ToggleGroupItem key={actionType} value={actionType} className="tabular-nums">
                {t.approvals.actionTypes[actionType]} ({count})
              </ToggleGroupItem>
            ))}
          </ToggleGroup>
        </div>
      ) : null}

      {loadError ? (
        <Alert variant="destructive">
          <TriangleAlertIcon aria-hidden="true" />
          <AlertTitle>{t.common.loadFailedTitle}</AlertTitle>
          <AlertDescription className="flex flex-wrap items-center justify-between gap-2">
            <span>{loadError}</span>
            <Button type="button" variant="outline" size="xs" onClick={() => void loadApprovals()}>
              <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
              <span>{t.common.retryAction}</span>
            </Button>
          </AlertDescription>
        </Alert>
      ) : null}

      {loading && items.length === 0 ? (
        <div role="status" aria-label={t.common.loading} className="grid gap-4 md:grid-cols-2">
          {[0, 1].map((idx) => (
            <Card key={idx}>
              <CardHeader>
                <Skeleton className="h-5 w-40" />
                <Skeleton className="h-4 w-56" />
              </CardHeader>
              <CardContent className="flex flex-col gap-3">
                <Skeleton className="h-14 w-full rounded-2xl" />
                <Skeleton className="h-20 w-full rounded-2xl" />
              </CardContent>
            </Card>
          ))}
        </div>
      ) : items.length === 0 && !loadError ? (
        <Empty>
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <CheckCheckIcon aria-hidden="true" />
            </EmptyMedia>
            <EmptyTitle>{t.approvals.noApprovalsTitle}</EmptyTitle>
            <EmptyDescription>{t.approvals.noApprovalsDescription}</EmptyDescription>
          </EmptyHeader>
        </Empty>
      ) : filteredItems.length === 0 ? (
        <Empty>
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <CheckCheckIcon aria-hidden="true" />
            </EmptyMedia>
            <EmptyTitle>{t.approvals.noApprovalsTitle}</EmptyTitle>
            <EmptyDescription>{t.approvals.noApprovalsDescription}</EmptyDescription>
          </EmptyHeader>
          <EmptyContent>
            <Button
              type="button"
              variant="outline"
              size="sm"
              onClick={() => setActionFilter("all")}
            >
              {t.common.clearFilters}
            </Button>
          </EmptyContent>
        </Empty>
      ) : (
        <div className="grid gap-4 md:grid-cols-2">
          {filteredItems.map((item) => {
            const isBusy = busyId === item.id;
            const draft = extractDraftText(item.payload);
            return (
              <Card key={item.id}>
                <CardHeader>
                  <CardTitle className="truncate">{item.thread_name || item.thread_id}</CardTitle>
                  <CardDescription className="tabular-nums">
                    {interpolate(t.approvals.confidenceLabel, {
                      pct: formatPercent(item.confidence, locale),
                    })}{" "}
                    ·{" "}
                    {interpolate(t.approvals.expiresInLabel, {
                      time: formatRelativeTime(item.expires_at, locale),
                    })}
                  </CardDescription>
                  <CardAction className="flex flex-wrap items-center justify-end gap-1.5">
                    <Badge variant="outline" className="font-mono">
                      #{item.short_code}
                    </Badge>
                    <Badge variant="secondary">{item.account_label}</Badge>
                    <Badge variant="outline">{t.approvals.actionTypes[item.action_type]}</Badge>
                  </CardAction>
                </CardHeader>

                <CardContent className="flex flex-1 flex-col gap-3">
                  {item.source_quote ? (
                    <Item variant="muted" size="xs">
                      <ItemContent>
                        <ItemTitle>{t.approvals.sourceQuoteLabel}</ItemTitle>
                        <ItemDescription className="line-clamp-3">
                          {item.source_quote}
                        </ItemDescription>
                      </ItemContent>
                    </Item>
                  ) : null}

                  <Bubble variant="outline" align="start" className="max-w-full">
                    <BubbleContent className="whitespace-pre-wrap">{draft}</BubbleContent>
                  </Bubble>
                </CardContent>

                <Separator />

                <CardFooter className="flex flex-wrap gap-2">
                  <Button
                    type="button"
                    size="sm"
                    disabled={isBusy}
                    onClick={() => void handleApprove(item)}
                  >
                    {isBusy ? (
                      <Spinner data-icon="inline-start" />
                    ) : (
                      <CheckIcon data-icon="inline-start" aria-hidden="true" />
                    )}
                    <span>{t.approvals.approveSend}</span>
                  </Button>

                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    disabled={isBusy}
                    onClick={() => {
                      setEditing(item);
                      setEditedText(draft);
                    }}
                  >
                    <PencilIcon data-icon="inline-start" aria-hidden="true" />
                    <span>{t.approvals.editSend}</span>
                  </Button>

                  <Button
                    type="button"
                    variant="destructive"
                    size="sm"
                    disabled={isBusy}
                    className="ms-auto"
                    onClick={() => void handleReject(item)}
                  >
                    <XIcon data-icon="inline-start" aria-hidden="true" />
                    <span>{t.approvals.reject}</span>
                  </Button>
                </CardFooter>
              </Card>
            );
          })}
        </div>
      )}

      <ResponsiveDialog open={editing !== null} onOpenChange={(open) => !open && setEditing(null)}>
        <ResponsiveDialogContent closeLabel={t.common.close}>
          <ResponsiveDialogHeader>
            <ResponsiveDialogTitle>{t.approvals.editDialogTitle}</ResponsiveDialogTitle>
            <ResponsiveDialogDescription>
              {t.approvals.editDialogDescription}
            </ResponsiveDialogDescription>
          </ResponsiveDialogHeader>
          <ResponsiveDialogBody>
            <form
              id="edit-approval-form"
              onSubmit={(e) => {
                e.preventDefault();
                if (editing && editedText.trim()) {
                  void handleApprove(editing, editedText.trim());
                }
              }}
            >
              <FieldGroup>
                <Field>
                  <FieldLabel htmlFor="approval-edit-text">{t.approvals.editDraftLabel}</FieldLabel>
                  <Textarea
                    id="approval-edit-text"
                    required
                    rows={5}
                    value={editedText}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={(e) => {
                      if (
                        e.key === "Enter" &&
                        (e.metaKey || e.ctrlKey) &&
                        !isImeComposing(e) &&
                        editing &&
                        editedText.trim()
                      ) {
                        e.preventDefault();
                        void handleApprove(editing, editedText.trim());
                      }
                    }}
                    onChange={(e) => setEditedText(e.target.value)}
                  />
                  <FieldDescription className="tabular-nums">
                    {interpolate(t.approvals.draftCharsCount, {
                      count: formatNumber(editedText.trim().length, locale),
                    })}
                  </FieldDescription>
                </Field>
              </FieldGroup>
            </form>
          </ResponsiveDialogBody>
          <ResponsiveDialogFooter showCloseButton closeLabel={t.common.close}>
            <Button
              type="submit"
              form="edit-approval-form"
              variant="brand"
              disabled={busyId !== null || editedText.trim().length === 0}
            >
              {busyId !== null ? <Spinner data-icon="inline-start" /> : null}
              <span>{t.approvals.approveSend}</span>
            </Button>
          </ResponsiveDialogFooter>
        </ResponsiveDialogContent>
      </ResponsiveDialog>
    </div>
  );
}
