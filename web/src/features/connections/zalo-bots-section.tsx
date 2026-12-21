import {
  TriangleAlertIcon,
  BotIcon,
  PlusIcon,
  RefreshCwIcon,
  TrashIcon,
  WebhookIcon,
  XIcon,
} from "lucide-react";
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
  CodeBlock,
  CodeBlockActions,
  CodeBlockContent,
  CodeBlockCopyButton,
  CodeBlockHeader,
  CodeBlockTitle,
} from "@/components/ui/code-block";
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
import { interpolate, useI18n } from "@/i18n/context";
import { formatNumber } from "@/i18n/formatters";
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
  botsError,
  busyId,
  webhookDiagnostic,
  onRetryLoad,
  onDismissDiagnostic,
  onOpenAddBot,
  onTestWebhook,
  onDelete,
}: {
  bots: ZaloBotDTO[];
  accounts: ZaloAccountDTO[];
  botsError: string | null;
  busyId: string | null;
  webhookDiagnostic: WebhookDiagnostic | null;
  onRetryLoad: () => void;
  onDismissDiagnostic: () => void;
  onOpenAddBot: () => void;
  onTestWebhook: (bot: ZaloBotDTO) => void;
  onDelete: (botId: string) => void;
}) {
  const { locale, t } = useI18n();

  return (
    <div className="flex flex-col gap-4">
      {botsError ? (
        <Alert variant="destructive">
          <TriangleAlertIcon aria-hidden="true" />
          <AlertTitle>{t.common.loadFailedTitle}</AlertTitle>
          <AlertDescription className="flex flex-wrap items-center justify-between gap-2">
            <span>{botsError}</span>
            <Button type="button" variant="outline" size="xs" onClick={onRetryLoad}>
              <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
              <span>{t.common.retryAction}</span>
            </Button>
          </AlertDescription>
        </Alert>
      ) : null}

      {webhookDiagnostic ? (
        <CodeBlock variant={webhookDiagnostic.ok ? "default" : "destructive"}>
          <CodeBlockHeader>
            <CodeBlockTitle>
              <WebhookIcon aria-hidden="true" />
              <span>
                {t.connections.webhookDiagnosticTitle}: {webhookDiagnostic.botLabel} (
                {webhookDiagnostic.statusCode})
              </span>
            </CodeBlockTitle>
            <CodeBlockActions>
              <CodeBlockCopyButton value={webhookDiagnostic.diagnostic} />
              <Button
                type="button"
                variant="ghost"
                size="icon-xs"
                aria-label={t.connections.dismissDiagnostic}
                onClick={onDismissDiagnostic}
              >
                <XIcon aria-hidden="true" />
              </Button>
            </CodeBlockActions>
          </CodeBlockHeader>
          <CodeBlockContent wrap className="max-h-64">
            {webhookDiagnostic.diagnostic}
          </CodeBlockContent>
        </CodeBlock>
      ) : null}

      {bots.length === 0 ? (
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
        <div className="grid gap-4 md:grid-cols-2">
          {bots.map((bot) => {
            const boundAcc = accounts.find((a) => a.id === bot.bound_account_id);
            const statusText =
              t.connections.botStatuses[
                bot.status as keyof typeof t.connections.botStatuses
              ] ?? bot.status;
            return (
              <Card key={bot.id}>
                <CardHeader>
                  <CardTitle className="truncate">{bot.label}</CardTitle>
                  <CardDescription className="truncate font-mono text-xs">
                    @{bot.username || bot.bot_zalo_id}
                  </CardDescription>
                  <CardAction className="flex items-center gap-1.5">
                    <Badge variant="outline">
                      {bot.mode === "webhook"
                        ? t.connections.botModeWebhook
                        : t.connections.botModePolling}
                    </Badge>
                    <Badge variant={bot.status === "running" ? "secondary" : "destructive"}>
                      {statusText}
                    </Badge>
                  </CardAction>
                </CardHeader>

                <CardContent className="flex flex-1 flex-col gap-3">
                  <p className="text-xs text-muted-foreground">
                    {boundAcc ? boundAcc.label : t.connections.botUnifiedAccount}
                  </p>
                  <div className="flex flex-wrap gap-1.5">
                    {bot.owner_ids.map((ownerId) => (
                      <Badge key={ownerId} variant="outline" className="font-mono">
                        {ownerId}
                      </Badge>
                    ))}
                  </div>
                  <p className="text-xs text-muted-foreground tabular-nums">
                    {interpolate(t.connections.monthlyQuota, {
                      count: formatNumber(bot.monthly_sent_count, locale),
                      month: bot.quota_month || "—",
                    })}
                  </p>
                  {bot.last_error ? (
                    <Alert variant="destructive">
                      <AlertTitle>{statusText}</AlertTitle>
                      <AlertDescription>{bot.last_error}</AlertDescription>
                    </Alert>
                  ) : null}
                </CardContent>

                <Separator />

                <CardFooter className="flex flex-wrap gap-2">
                  {bot.mode === "webhook" ? (
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      disabled={busyId === bot.id}
                      onClick={() => onTestWebhook(bot)}
                    >
                      {busyId === bot.id ? (
                        <Spinner data-icon="inline-start" />
                      ) : (
                        <WebhookIcon data-icon="inline-start" aria-hidden="true" />
                      )}
                      <span>{t.connections.testWebhook}</span>
                    </Button>
                  ) : null}
                  <Button
                    type="button"
                    variant="destructive"
                    size="icon-sm"
                    className="ms-auto"
                    aria-label={t.common.delete}
                    onClick={() => onDelete(bot.id)}
                  >
                    <TrashIcon aria-hidden="true" />
                  </Button>
                </CardFooter>
              </Card>
            );
          })}
        </div>
      )}
    </div>
  );
}
