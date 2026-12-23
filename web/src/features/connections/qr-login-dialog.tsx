import * as React from "react";
import { cn } from "cn";
import {
  ChevronDownIcon,
  CircleCheckIcon,
  QrCodeIcon,
  RefreshCwIcon,
  TriangleAlertIcon,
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
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from "@/components/ui/collapsible";
import { Field, FieldGroup, FieldLabel, FieldTitle } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Progress } from "@/components/ui/progress";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { ACCOUNT_COLOR_SWATCHES } from "@/features/connections/account-colors";
import { interpolate, useI18n } from "@/i18n/context";
import type { QRStartResponse } from "@/lib/api";

export function QRLoginDialog({
  open,
  onOpenChange,
  qrIsRelink,
  qrLabel,
  onQrLabelChange,
  qrColor,
  onQrColorChange,
  qrProxy,
  onQrProxyChange,
  qrSession,
  qrStatus,
  qrStarting,
  isQrTerminal,
  nowSec,
  qrInitialWindowSec,
  onStartQR,
  onRegenerateQR,
  onCompositionEnd,
  blockImeEnter,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  qrIsRelink: boolean;
  qrLabel: string;
  onQrLabelChange: (v: string) => void;
  qrColor: string;
  onQrColorChange: (v: string) => void;
  qrProxy: string;
  onQrProxyChange: (v: string) => void;
  qrSession: QRStartResponse | null;
  qrStatus: string;
  qrStarting: boolean;
  isQrTerminal: boolean;
  nowSec: number;
  qrInitialWindowSec: number;
  onStartQR: (e: React.FormEvent<HTMLFormElement>) => void;
  onRegenerateQR: () => void;
  onCompositionEnd: React.CompositionEventHandler<HTMLElement>;
  blockImeEnter: (e: React.KeyboardEvent<HTMLInputElement>) => void;
}) {
  const { t } = useI18n();
  const [advancedOpen, setAdvancedOpen] = React.useState(false);

  const qrImgSrc = qrSession?.qr_png_data
    ? qrSession.qr_png_data.startsWith("data:")
      ? qrSession.qr_png_data
      : `data:image/png;base64,${qrSession.qr_png_data}`
    : "";

  const secondsLeft = qrSession && qrSession.expires_at > 0
    ? Math.max(0, qrSession.expires_at - nowSec)
    : 0;
  const progressPct =
    qrInitialWindowSec > 0 ? Math.min(100, Math.round((secondsLeft / qrInitialWindowSec) * 100)) : 0;

  return (
    <ResponsiveDialog open={open} onOpenChange={onOpenChange}>
      <ResponsiveDialogContent closeLabel={t.common.close}>
        <ResponsiveDialogHeader>
          <ResponsiveDialogTitle>{t.connections.qrDialogTitle}</ResponsiveDialogTitle>
          <ResponsiveDialogDescription>
            {t.connections.qrDialogDescription}
          </ResponsiveDialogDescription>
        </ResponsiveDialogHeader>

        <ResponsiveDialogBody>
          {qrSession ? (
            <div className="flex flex-col items-center gap-4 py-2">
              <div className="rounded-3xl border bg-qr-canvas p-4 shadow-xs">
                {qrImgSrc ? (
                  <img
                    src={qrImgSrc}
                    alt={t.connections.qrDialogTitle}
                    width={208}
                    height={208}
                    decoding="async"
                    className="size-52 object-contain"
                  />
                ) : null}
              </div>

              <div className="flex w-full max-w-xs flex-col items-center gap-2">
                <div className="flex flex-wrap items-center justify-center gap-2">
                  <Badge
                    variant={
                      qrStatus === "expired" || qrStatus === "declined" || qrStatus === "error"
                        ? "destructive"
                        : qrStatus === "second_scan_required" || qrStatus === "waiting_confirm"
                          ? "default"
                          : "secondary"
                    }
                  >
                    {qrStatus === "confirmed"
                      ? t.connections.qrConfirmed
                      : qrStatus === "second_scan_required"
                        ? t.connections.qrSecondScanBadge
                        : qrStatus === "waiting_confirm"
                          ? t.connections.qrWaitingConfirm
                          : qrStatus === "declined"
                            ? t.connections.qrDeclined
                            : qrStatus === "expired"
                              ? t.connections.qrExpired
                              : qrStatus === "error"
                                ? t.connections.qrError
                                : t.connections.qrWaitingScan}
                  </Badge>

                  {!isQrTerminal && qrSession.expires_at > 0 ? (
                    <span className="text-xs text-muted-foreground tabular-nums">
                      {interpolate(t.connections.qrExpiresIn, { seconds: secondsLeft })}
                    </span>
                  ) : null}
                </div>

                {!isQrTerminal && qrSession.expires_at > 0 ? (
                  <Progress
                    value={progressPct}
                    aria-label={t.connections.qrProgressAria}
                    className="w-full"
                  />
                ) : null}
              </div>

              {qrStatus === "second_scan_required" ? (
                <Alert>
                  <QrCodeIcon aria-hidden="true" />
                  <AlertDescription>{t.connections.qrSecondScanNotice}</AlertDescription>
                </Alert>
              ) : null}

              {qrStatus === "waiting_confirm" && qrSession.display_name ? (
                <Alert>
                  <CircleCheckIcon aria-hidden="true" />
                  <AlertDescription>
                    {interpolate(t.connections.qrWaitingConfirmNotice, {
                      name: qrSession.display_name,
                    })}
                  </AlertDescription>
                </Alert>
              ) : null}

              {(qrStatus === "expired" || qrStatus === "declined" || qrStatus === "error") &&
              qrSession.error_message ? (
                <Alert variant="destructive">
                  <TriangleAlertIcon aria-hidden="true" />
                  <AlertDescription>{qrSession.error_message}</AlertDescription>
                </Alert>
              ) : null}
            </div>
          ) : qrIsRelink && qrStarting ? (
            <div
              role="status"
              aria-label={t.common.loading}
              className="flex flex-col items-center gap-4 py-4"
            >
              <Skeleton className="size-52 rounded-3xl" />
              <Skeleton className="h-5 w-32 rounded-full" />
            </div>
          ) : (
            <form id="qr-start-form" onSubmit={onStartQR}>
              <FieldGroup>
                <Field>
                  <FieldLabel htmlFor="qr-label">{t.connections.accountLabelField}</FieldLabel>
                  <Input
                    id="qr-label"
                    required
                    value={qrLabel}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={blockImeEnter}
                    onChange={(e) => onQrLabelChange(e.target.value)}
                  />
                </Field>
                <Field>
                  <FieldTitle id="qr-color-label">{t.connections.colorTagField}</FieldTitle>
                  <ToggleGroup
                    size="sm"
                    variant="outline"
                    spacing={1}
                    aria-labelledby="qr-color-label"
                    className="flex-wrap"
                    value={[qrColor]}
                    onValueChange={(vals) => {
                      const next = vals[0];
                      if (next) onQrColorChange(next);
                    }}
                  >
                    {ACCOUNT_COLOR_SWATCHES.map((swatch) => (
                      <ToggleGroupItem key={swatch.value} value={swatch.value}>
                        <span
                          aria-hidden="true"
                          className={cn("size-2.5 shrink-0 rounded-full", swatch.dotClass)}
                        />
                        <span>{t.connections.colors[swatch.value]}</span>
                      </ToggleGroupItem>
                    ))}
                  </ToggleGroup>
                </Field>
                <Collapsible open={advancedOpen} onOpenChange={setAdvancedOpen}>
                  <CollapsibleTrigger
                    render={
                      <Button
                        type="button"
                        variant="ghost"
                        size="sm"
                        className="w-full justify-between px-2"
                      />
                    }
                  >
                    <span>{t.connections.advancedOptionsLabel}</span>
                    <ChevronDownIcon
                      data-icon="inline-end"
                      aria-hidden="true"
                      className={cn("transition-transform", advancedOpen && "rotate-180")}
                    />
                  </CollapsibleTrigger>
                  <CollapsibleContent className="pt-2">
                    <Field>
                      <FieldLabel htmlFor="qr-proxy">{t.connections.proxyUrlField}</FieldLabel>
                      <Input
                        id="qr-proxy"
                        placeholder={t.connections.proxyPlaceholder}
                        value={qrProxy}
                        onCompositionEnd={onCompositionEnd}
                        onKeyDown={blockImeEnter}
                        onChange={(e) => onQrProxyChange(e.target.value)}
                      />
                    </Field>
                  </CollapsibleContent>
                </Collapsible>
              </FieldGroup>
            </form>
          )}
        </ResponsiveDialogBody>

        <ResponsiveDialogFooter
          showCloseButton
          closeLabel={!qrSession && !qrIsRelink ? t.common.cancel : t.common.close}
        >
          {!qrSession && !qrIsRelink ? (
            <Button
              type="submit"
              form="qr-start-form"
              variant="brand"
              disabled={qrStarting || !qrLabel.trim()}
            >
              {qrStarting ? <Spinner data-icon="inline-start" /> : null}
              <span>{t.connections.addQrAction}</span>
            </Button>
          ) : qrSession && isQrTerminal && qrStatus !== "confirmed" ? (
            <Button
              type="button"
              variant="brand"
              disabled={qrStarting}
              onClick={onRegenerateQR}
            >
              {qrStarting ? (
                <Spinner data-icon="inline-start" />
              ) : (
                <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
              )}
              <span>{t.connections.qrRegenerateAction}</span>
            </Button>
          ) : null}
        </ResponsiveDialogFooter>
      </ResponsiveDialogContent>
    </ResponsiveDialog>
  );
}
