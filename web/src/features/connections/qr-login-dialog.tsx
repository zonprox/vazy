import * as React from "react";
import { cn } from "cn";
import {
  ChevronDownIcon,
  CircleCheckIcon,
  ClockIcon,
  QrCodeIcon,
  RefreshCwIcon,
  TriangleAlertIcon,
} from "lucide-react";
import { AccountColorPicker } from "@/components/account-badge";
import { SectionLoadingSkeleton } from "@/components/loading-state";
import { QrCodeFrame } from "@/components/qr-code-frame";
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
import { Avatar, AvatarFallback, AvatarImage } from "@/components/ui/avatar";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from "@/components/ui/collapsible";
import { Field, FieldError, FieldGroup, FieldLabel, FieldTitle } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Kbd, KbdGroup } from "@/components/ui/kbd";
import { Progress } from "@/components/ui/progress";
import { Spinner } from "@/components/ui/spinner";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import { interpolate, useI18n } from "@/i18n/context";
import { formatNumber } from "@/i18n/formatters";
import type { QRStartResponse } from "@/lib/api";
import { initialsFromName } from "@/lib/initials";
import { sanitizeImageSrc } from "@/lib/media-url";
import { SUBMIT_SHORTCUT_KEYS } from "@/lib/shortcuts";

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
  const { locale, t } = useI18n();
  const { onCompositionEnd: onFormCompositionEnd, isImeComposing } = useImeEnterGuard();
  const [advancedOpen, setAdvancedOpen] = React.useState(false);
  const [labelError, setLabelError] = React.useState<string | null>(null);
  const [labelTouched, setLabelTouched] = React.useState(false);
  const labelInputRef = React.useRef<HTMLInputElement | null>(null);

  React.useEffect(() => {
    if (!open) {
      setAdvancedOpen(false);
      setLabelError(null);
      setLabelTouched(false);
    }
  }, [open]);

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

  const handleSubmit = (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (!qrLabel.trim()) {
      setLabelTouched(true);
      setLabelError(t.connections.accountLabelRequired);
      labelInputRef.current?.focus();
      return;
    }
    setLabelError(null);
    onStartQR(e);
  };

  const scannedAvatarSrc = sanitizeImageSrc(qrSession?.avatar_url);

  return (
    <ResponsiveDialog
      open={open}
      onOpenChange={(nextOpen) => {
        if (!nextOpen) {
          setAdvancedOpen(false);
          setLabelError(null);
          setLabelTouched(false);
        }
        onOpenChange(nextOpen);
      }}
    >
      <ResponsiveDialogContent
        initialFocus={!qrSession && !qrIsRelink ? labelInputRef : undefined}
      >
        <ResponsiveDialogHeader>
          <ResponsiveDialogTitle>{t.connections.qrDialogTitle}</ResponsiveDialogTitle>
          <ResponsiveDialogDescription>
            {t.connections.qrDialogDescription}
          </ResponsiveDialogDescription>
        </ResponsiveDialogHeader>

        <ResponsiveDialogBody>
          {qrSession ? (
            <div className="flex flex-col items-center gap-4 py-2">
              <QrCodeFrame src={qrImgSrc} alt={t.connections.qrDialogTitle} />

              <div className="flex w-full max-w-xs flex-col items-center gap-2">
                <div className="flex flex-wrap items-center justify-center gap-2">
                  <Badge
                    data-status-indicator=""
                    variant={
                      qrStatus === "confirmed"
                        ? "success"
                        : qrStatus === "expired" || qrStatus === "declined" || qrStatus === "error"
                          ? "destructive"
                          : qrStatus === "second_scan_required" || qrStatus === "waiting_confirm"
                            ? "brand"
                            : "secondary"
                    }
                  >
                    {qrStatus === "confirmed" ? (
                      <CircleCheckIcon data-icon="inline-start" aria-hidden="true" />
                    ) : qrStatus === "expired" ||
                      qrStatus === "declined" ||
                      qrStatus === "error" ? (
                      <TriangleAlertIcon data-icon="inline-start" aria-hidden="true" />
                    ) : qrStatus === "waiting_confirm" ? (
                      <ClockIcon data-icon="inline-start" aria-hidden="true" />
                    ) : (
                      <QrCodeIcon data-icon="inline-start" aria-hidden="true" />
                    )}
                    <span>
                      {qrStatus === "confirmed"
                        ? t.connections.qrConfirmed
                        : qrStatus === "second_scan_required"
                          ? t.connections.qrSecondScanBadge
                          : qrStatus === "waiting_confirm"
                            ? t.connections.qrWaitingConfirm
                            : qrStatus === "declined"
                              ? t.connections.qrDeclinedShort
                              : qrStatus === "expired"
                                ? t.connections.qrExpiredShort
                                : qrStatus === "error"
                                  ? t.connections.qrErrorShort
                                  : t.connections.qrWaitingScan}
                    </span>
                  </Badge>

                  {!isQrTerminal && qrSession.expires_at > 0 ? (
                    <span className="text-xs text-muted-foreground tabular-nums">
                      {interpolate(t.connections.qrExpiresIn, {
                        seconds: formatNumber(secondsLeft, locale),
                      })}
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
                  <AlertTitle>{t.connections.qrSecondScanBadge}</AlertTitle>
                  <AlertDescription>{t.connections.qrSecondScanNotice}</AlertDescription>
                </Alert>
              ) : null}

              {qrStatus === "waiting_confirm" && qrSession.display_name ? (
                <Alert>
                  <CircleCheckIcon aria-hidden="true" />
                  <AlertTitle>{t.connections.qrWaitingConfirm}</AlertTitle>
                  <AlertDescription className="flex items-center gap-2">
                    {scannedAvatarSrc ? (
                      <Avatar size="sm">
                        <AvatarImage src={scannedAvatarSrc} alt={qrSession.display_name} />
                        <AvatarFallback>{initialsFromName(qrSession.display_name)}</AvatarFallback>
                      </Avatar>
                    ) : null}
                    <span>
                      {interpolate(t.connections.qrWaitingConfirmNotice, {
                        name: qrSession.display_name,
                      })}
                    </span>
                  </AlertDescription>
                </Alert>
              ) : null}

              {qrStatus === "expired" || qrStatus === "declined" || qrStatus === "error" ? (
                <Alert variant="destructive">
                  <TriangleAlertIcon aria-hidden="true" />
                  <AlertTitle>
                    {qrStatus === "declined"
                      ? t.connections.qrDeclinedShort
                      : qrStatus === "expired"
                        ? t.connections.qrExpiredShort
                        : t.connections.qrErrorShort}
                  </AlertTitle>
                  <AlertDescription>
                    {qrSession.error_message ||
                      (qrStatus === "declined"
                        ? t.connections.qrDeclined
                        : qrStatus === "expired"
                          ? t.connections.qrExpired
                          : t.connections.qrError)}
                  </AlertDescription>
                </Alert>
              ) : null}
            </div>
          ) : qrIsRelink && qrStarting ? (
            <SectionLoadingSkeleton variant="media" />
          ) : (
            <form
              id="qr-start-form"
              onCompositionEnd={onFormCompositionEnd}
              onKeyDown={(e) => {
                if (
                  e.key === "Enter" &&
                  (e.metaKey || e.ctrlKey) &&
                  !isImeComposing(e) &&
                  !qrStarting
                ) {
                  e.preventDefault();
                  e.currentTarget.requestSubmit();
                }
              }}
              onSubmit={handleSubmit}
              noValidate
            >
              <FieldGroup>
                <Field
                  data-invalid={labelError ? true : undefined}
                  data-disabled={qrStarting || undefined}
                >
                  <FieldLabel htmlFor="qr-label">{t.connections.accountLabelField}</FieldLabel>
                  <Input
                    ref={labelInputRef}
                    id="qr-label"
                    required
                    disabled={qrStarting}
                    value={qrLabel}
                    aria-invalid={Boolean(labelError)}
                    aria-describedby={labelError ? "qr-label-error" : undefined}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={blockImeEnter}
                    onChange={(e) => {
                      onQrLabelChange(e.target.value);
                      setLabelTouched(true);
                      if (labelError && e.target.value.trim()) setLabelError(null);
                    }}
                    onBlur={() => {
                      if (labelTouched && !qrLabel.trim()) {
                        setLabelError(t.connections.accountLabelRequired);
                      }
                    }}
                  />
                  {labelError ? <FieldError id="qr-label-error">{labelError}</FieldError> : null}
                </Field>
                <Field data-disabled={qrStarting || undefined}>
                  <FieldTitle id="qr-color-label">{t.connections.colorTagField}</FieldTitle>
                  <AccountColorPicker
                    value={qrColor}
                    disabled={qrStarting}
                    onValueChange={onQrColorChange}
                    labelledBy="qr-color-label"
                  />
                </Field>
                <Collapsible open={advancedOpen} onOpenChange={setAdvancedOpen}>
                  <CollapsibleTrigger
                    render={
                      <Button
                        type="button"
                        variant="ghost"
                        size="sm"
                        disabled={qrStarting}
                        className="w-full justify-between"
                      />
                    }
                  >
                    <span>{t.connections.advancedOptionsLabel}</span>
                    <ChevronDownIcon
                      data-icon="inline-end"
                      aria-hidden="true"
                      className={cn(
                        "transition-transform motion-reduce:transition-none",
                        advancedOpen && "rotate-180",
                      )}
                    />
                  </CollapsibleTrigger>
                  <CollapsibleContent className="pt-2">
                    <FieldGroup>
                      <Field data-disabled={qrStarting || undefined}>
                        <FieldLabel htmlFor="qr-proxy">{t.connections.proxyUrlField}</FieldLabel>
                        <Input
                          id="qr-proxy"
                          disabled={qrStarting}
                          autoCorrect="off"
                          autoCapitalize="none"
                          spellCheck={false}
                          placeholder={t.connections.proxyPlaceholder}
                          value={qrProxy}
                          onCompositionEnd={onCompositionEnd}
                          onKeyDown={blockImeEnter}
                          onChange={(e) => onQrProxyChange(e.target.value)}
                        />
                      </Field>
                    </FieldGroup>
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
            <>
              <KbdGroup className="me-auto hidden self-center sm:inline-flex">
                {SUBMIT_SHORTCUT_KEYS.map((key) => (
                  <Kbd key={key}>{key}</Kbd>
                ))}
              </KbdGroup>
              <Button
                type="submit"
                form="qr-start-form"
                variant="brand"
                disabled={qrStarting}
              >
                {qrStarting ? <Spinner data-icon="inline-start" /> : null}
                <span>{t.connections.addQrAction}</span>
              </Button>
            </>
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
