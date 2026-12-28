import {
  BotIcon,
  CopyIcon,
  PencilIcon,
  PlusIcon,
  TrashIcon,
  TriangleAlertIcon,
  WebhookIcon,
  XIcon,
} from "lucide-react";
import { AccountBadge } from "@/components/account-badge";
import { CopyButton, useCopyToClipboard } from "@/components/copy-button";
import { HighlightedCodeBlock } from "@/components/highlighted-code-block";
import { LoadErrorAlert } from "@/components/load-error-alert";
import { SectionLoadingSkeleton } from "@/components/loading-state";
import { BotStatusBadge } from "@/components/status-badges";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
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
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import { Separator } from "@/components/ui/separator";
import { Spinner } from "@/components/ui/spinner";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { interpolate, useI18n } from "@/i18n/context";
import { formatNumber } from "@/i18n/formatters";
import { useMenuDialogFocusHandoff } from "@/hooks/use-menu-dialog-focus-handoff";
import type { ZaloAccountDTO, ZaloBotDTO } from "@/lib/api";

export interface WebhookDiagnostic {
  botLabel: string;
  ok: boolean;
  statusCode: number;
  diagnostic: string;
}

export function ZaloBotsSection({
  bots,
  accounts,
  loading,
  botsError,
  busyIds,
  webhookDiagnostic,
  onRetryLoad,
  onDismissDiagnostic,
  onOpenAddBot,
  onEditBot,
  onTestWebhook,
  onDelete,
}: {
  bots: ZaloBotDTO[];
  accounts: ZaloAccountDTO[];
  loading: boolean;
  botsError: string | null;
  busyIds: ReadonlySet<string>;
  webhookDiagnostic: WebhookDiagnostic | null;
  onRetryLoad: () => void;
  onDismissDiagnostic: () => void;
  onOpenAddBot: () => void;
  onEditBot: (bot: ZaloBotDTO) => void;
  onTestWebhook: (bot: ZaloBotDTO) => void;
  onDelete: (botId: string) => void;
}) {
  const { locale, t } = useI18n();
  const { copy } = useCopyToClipboard();
  const { runDialogAction, menuFinalFocus } = useMenuDialogFocusHandoff();

  return (
    <div className="flex flex-col gap-4">
      {botsError ? (
        <LoadErrorAlert message={botsError} onRetry={onRetryLoad} />
      ) : null}

      {webhookDiagnostic ? (
        <HighlightedCodeBlock
          code={webhookDiagnostic.diagnostic}
          language={
            webhookDiagnostic.diagnostic.trimStart().startsWith("{") ||
            webhookDiagnostic.diagnostic.trimStart().startsWith("[")
              ? "json"
              : null
          }
          size="default"
          variant={webhookDiagnostic.ok ? "default" : "destructive"}
          titleIcon={<WebhookIcon aria-hidden="true" />}
          title={`${t.connections.webhookDiagnosticTitle}: ${webhookDiagnostic.botLabel} (${webhookDiagnostic.statusCode})`}
          contentClassName="max-h-64"
          extraActions={
            <Tooltip>
              <TooltipTrigger
                render={
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-xs"
                    aria-label={t.connections.dismissDiagnostic}
                    onClick={onDismissDiagnostic}
                  />
                }
              >
                <XIcon aria-hidden="true" />
              </TooltipTrigger>
              <TooltipContent>{t.connections.dismissDiagnostic}</TooltipContent>
            </Tooltip>
          }
        />
      ) : null}

      {loading && bots.length === 0 ? (
        <SectionLoadingSkeleton variant="cards" rows={2} />
      ) : bots.length === 0 && !botsError ? (
        <Empty>
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <BotIcon aria-hidden="true" />
            </EmptyMedia>
            <EmptyTitle>{t.connections.noBotsTitle}</EmptyTitle>
            <EmptyDescription>{t.connections.noBotsDescription}</EmptyDescription>
          </EmptyHeader>
          <EmptyContent>
            <Button type="button" variant="brand" onClick={onOpenAddBot}>
              <PlusIcon data-icon="inline-start" aria-hidden="true" />
              <span>{t.connections.addBotAction}</span>
            </Button>
          </EmptyContent>
        </Empty>
      ) : (
        <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
          {bots.map((bot) => {
            const isBusy = busyIds.has(bot.id);
            const boundAcc = accounts.find((a) => a.id === bot.bound_account_id);
            const statusText =
              t.connections.botStatuses[
                bot.status as keyof typeof t.connections.botStatuses
              ] ?? bot.status;
            const handleValue = bot.username ? `@${bot.username}` : bot.bot_zalo_id;
            return (
              <ContextMenu key={bot.id}>
                <ContextMenuTrigger className="select-text" render={<Card />}>
                <CardHeader>
                  <CardTitle render={<h2 />} className="truncate">{bot.label}</CardTitle>
                  <CardDescription className="flex items-center gap-1.5 font-mono text-xs">
                    <span className="min-w-0 truncate">{handleValue}</span>
                    {handleValue ? <CopyButton value={handleValue} /> : null}
                  </CardDescription>
                  <CardAction className="flex items-center gap-1.5">
                    <Badge variant="outline">
                      {bot.mode === "webhook"
                        ? t.connections.botModeWebhook
                        : t.connections.botModePolling}
                    </Badge>
                    <BotStatusBadge status={bot.status} />
                  </CardAction>
                </CardHeader>

                <CardContent className="flex flex-1 flex-col gap-3">
                  <div>
                    {boundAcc ? (
                      <AccountBadge
                        label={boundAcc.label}
                        colorTag={boundAcc.color_tag}
                        account={boundAcc}
                      />
                    ) : (
                      <Badge variant="secondary">{t.connections.botUnifiedAccount}</Badge>
                    )}
                  </div>
                  {bot.owner_ids.length > 0 ? (
                    <div className="flex flex-col gap-1.5">
                      <span className="text-xs text-muted-foreground">
                        {t.connections.botOwnerIdsField}
                      </span>
                      <div className="flex flex-wrap gap-1.5">
                        {bot.owner_ids.map((ownerId) => (
                          <span key={ownerId} className="inline-flex items-center gap-0.5">
                            <Badge variant="outline" className="font-mono">
                              {ownerId}
                            </Badge>
                            <CopyButton value={ownerId} />
                          </span>
                        ))}
                      </div>
                    </div>
                  ) : null}
                  <p className="text-xs text-muted-foreground tabular-nums">
                    {interpolate(t.connections.monthlyQuota, {
                      count: formatNumber(bot.monthly_sent_count, locale),
                      month: bot.quota_month || "—",
                    })}
                  </p>
                  {bot.last_error ? (
                    <Alert variant="destructive">
                      <TriangleAlertIcon aria-hidden="true" />
                      <AlertTitle>{statusText}</AlertTitle>
                      <AlertDescription>{bot.last_error}</AlertDescription>
                    </Alert>
                  ) : null}
                </CardContent>

                <Separator />

                <CardFooter className="flex flex-wrap gap-2">
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    disabled={isBusy}
                    onClick={() => onEditBot(bot)}
                  >
                    <PencilIcon data-icon="inline-start" aria-hidden="true" />
                    <span>{t.common.edit}</span>
                  </Button>
                  {bot.mode === "webhook" ? (
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      disabled={isBusy}
                      onClick={() => onTestWebhook(bot)}
                    >
                      {isBusy ? (
                        <Spinner data-icon="inline-start" />
                      ) : (
                        <WebhookIcon data-icon="inline-start" aria-hidden="true" />
                      )}
                      <span>{t.connections.testWebhook}</span>
                    </Button>
                  ) : null}
                  <Tooltip>
                    <TooltipTrigger
                      render={
                        <Button
                          type="button"
                          variant="ghost"
                          size="icon-sm"
                          className="ms-auto"
                          disabled={isBusy}
                          aria-label={interpolate(t.common.deleteItemAria, { name: bot.label })}
                          onClick={() => onDelete(bot.id)}
                        />
                      }
                    >
                      <TrashIcon aria-hidden="true" />
                    </TooltipTrigger>
                    <TooltipContent>{t.common.delete}</TooltipContent>
                  </Tooltip>
                </CardFooter>
                </ContextMenuTrigger>
                <ContextMenuContent className="min-w-48" finalFocus={menuFinalFocus}>
                  <ContextMenuGroup>
                    <ContextMenuLabel className="truncate">{bot.label}</ContextMenuLabel>
                  </ContextMenuGroup>
                  <ContextMenuSeparator />
                  <ContextMenuGroup>
                    <ContextMenuItem
                      disabled={isBusy}
                      onClick={() => runDialogAction(() => onEditBot(bot))}
                    >
                      <PencilIcon aria-hidden="true" />
                      <span>{t.common.edit}</span>
                    </ContextMenuItem>
                    {bot.mode === "webhook" ? (
                      <ContextMenuItem
                        disabled={isBusy}
                        onClick={() => onTestWebhook(bot)}
                      >
                        <WebhookIcon aria-hidden="true" />
                        <span>{t.connections.testWebhook}</span>
                      </ContextMenuItem>
                    ) : null}
                    {handleValue ? (
                      <ContextMenuItem onClick={() => void copy(handleValue)}>
                        <CopyIcon aria-hidden="true" />
                        <span>{t.common.copy}</span>
                      </ContextMenuItem>
                    ) : null}
                  </ContextMenuGroup>
                  <ContextMenuSeparator />
                  <ContextMenuGroup>
                    <ContextMenuItem
                      variant="destructive"
                      disabled={isBusy}
                      onClick={() => runDialogAction(() => onDelete(bot.id))}
                    >
                      <TrashIcon aria-hidden="true" />
                      <span>{t.common.delete}</span>
                    </ContextMenuItem>
                  </ContextMenuGroup>
                </ContextMenuContent>
              </ContextMenu>
            );
          })}
        </div>
      )}
    </div>
  );
}
