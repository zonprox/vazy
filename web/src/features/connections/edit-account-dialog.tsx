import * as React from "react";
import { CircleCheckIcon, PlugZapIcon, TriangleAlertIcon } from "lucide-react";
import { AccountColorPicker, accountHasSession } from "@/components/account-badge";
import { Badge } from "@/components/ui/badge";
import {
  ResponsiveDialog,
  ResponsiveDialogBody,
  ResponsiveDialogContent,
  ResponsiveDialogDescription,
  ResponsiveDialogFooter,
  ResponsiveDialogHeader,
  ResponsiveDialogTitle,
} from "@/components/responsive-dialog";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Field,
  FieldContent,
  FieldDescription,
  FieldError,
  FieldGroup,
  FieldLabel,
  FieldTitle,
} from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Kbd, KbdGroup } from "@/components/ui/kbd";
import { Separator } from "@/components/ui/separator";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { toast } from "@/components/ui/toast";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import { interpolate, useI18n } from "@/i18n/context";
import { formatNumber } from "@/i18n/formatters";
import { api, type ZaloAccountDTO } from "@/lib/api";
import { SUBMIT_SHORTCUT_KEYS } from "@/lib/shortcuts";

export function EditAccountDialog({
  account,
  onOpenChange,
  onUpdated,
  onCompositionEnd,
  blockImeEnter,
}: {
  account: ZaloAccountDTO | null;
  onOpenChange: (open: boolean) => void;
  onUpdated: () => Promise<void>;
  onCompositionEnd: React.CompositionEventHandler<HTMLElement>;
  blockImeEnter: (e: React.KeyboardEvent<HTMLInputElement>) => void;
}) {
  const { locale, t } = useI18n();
  const { onCompositionEnd: onFormCompositionEnd, isImeComposing } = useImeEnterGuard();
  const labelInputRef = React.useRef<HTMLInputElement | null>(null);

  const [label, setLabel] = React.useState("");
  const [colorTag, setColorTag] = React.useState("blue");
  const [proxyUrl, setProxyUrl] = React.useState("");
  const [clearProxy, setClearProxy] = React.useState(false);
  const [enabled, setEnabled] = React.useState(true);
  const [autoRecoverKick, setAutoRecoverKick] = React.useState(false);
  const [testingProxy, setTestingProxy] = React.useState(false);
  const [proxyTestResult, setProxyTestResult] = React.useState<{
    ok: boolean;
    latencyMs: number;
    errorCode?: string | undefined;
    error?: string | undefined;
  } | null>(null);
  const [labelError, setLabelError] = React.useState<string | null>(null);
  const [labelTouched, setLabelTouched] = React.useState(false);
  const [submitting, setSubmitting] = React.useState(false);

  const hasSession = account ? accountHasSession(account) : false;
  const canTestProxy = Boolean(
    !clearProxy && (proxyUrl.trim().length > 0 || account?.has_proxy),
  );

  React.useEffect(() => {
    if (!account) return;
    setLabel(account.label);
    setColorTag(account.color_tag || "blue");
    setProxyUrl("");
    setClearProxy(false);
    setEnabled(account.enabled);
    setAutoRecoverKick(Boolean(account.auto_recover_kick));
    setProxyTestResult(null);
    setTestingProxy(false);
    setLabelError(null);
    setLabelTouched(false);
  }, [account]);

  const handleTestProxy = async () => {
    if (!account || testingProxy || !canTestProxy) return;
    setTestingProxy(true);
    setProxyTestResult(null);
    try {
      const trimmedProxy = proxyUrl.trim();
      const res = await api.accounts.testProxy(
        trimmedProxy ? { proxy_url: trimmedProxy } : { account_id: account.id },
      );
      setProxyTestResult({
        ok: res.ok,
        latencyMs: res.latency_ms,
        errorCode: res.error_code,
        error: res.error,
      });
    } catch (err) {
      setProxyTestResult({
        ok: false,
        latencyMs: 0,
        error: err instanceof Error ? err.message : t.connections.proxyTestFailed,
      });
    } finally {
      setTestingProxy(false);
    }
  };

  const proxyErrorText = React.useMemo(() => {
    if (!proxyTestResult || proxyTestResult.ok) return "";
    const code = proxyTestResult.errorCode;
    if (code && code in t.connections.proxyTestErrors) {
      return t.connections.proxyTestErrors[code as keyof typeof t.connections.proxyTestErrors];
    }
    return proxyTestResult.error || t.connections.proxyTestFailed;
  }, [proxyTestResult, t.connections.proxyTestErrors, t.connections.proxyTestFailed]);

  const handleSubmit = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (!account) return;
    const trimmedLabel = label.trim();
    if (!trimmedLabel) {
      setLabelError(t.connections.accountLabelRequired);
      labelInputRef.current?.focus();
      return;
    }

    setLabelError(null);
    setSubmitting(true);
    try {
      const payload: {
        label?: string;
        color_tag?: string;
        proxy_url?: string;
        enabled?: boolean;
        auto_recover_kick?: boolean;
      } = {
        label: trimmedLabel,
        color_tag: colorTag,
      };

      if (clearProxy) {
        payload.proxy_url = "";
      } else if (proxyUrl.trim()) {
        payload.proxy_url = proxyUrl.trim();
      }

      if (enabled !== account.enabled && (!enabled || hasSession)) {
        payload.enabled = enabled;
      }

      if (autoRecoverKick !== Boolean(account.auto_recover_kick)) {
        payload.auto_recover_kick = autoRecoverKick;
      }

      await api.accounts.update(account.id, payload);
      toast.add({ title: t.connections.accountUpdatedToast, type: "success" });
      onOpenChange(false);
      await onUpdated();
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <ResponsiveDialog open={account !== null} busy={submitting} onOpenChange={onOpenChange}>
      <ResponsiveDialogContent initialFocus={labelInputRef}>
        <ResponsiveDialogHeader>
          <ResponsiveDialogTitle>{t.connections.editDialogTitle}</ResponsiveDialogTitle>
          <ResponsiveDialogDescription>
            {t.connections.editDialogDescription}
          </ResponsiveDialogDescription>
        </ResponsiveDialogHeader>

        <ResponsiveDialogBody>
          <form
            id="edit-account-form"
            onCompositionEnd={onFormCompositionEnd}
            onKeyDown={(e) => {
              if (
                e.key === "Enter" &&
                (e.metaKey || e.ctrlKey) &&
                !isImeComposing(e) &&
                !submitting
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
                data-disabled={submitting || undefined}
              >
                <FieldLabel htmlFor="edit-acc-label">{t.connections.accountLabelField}</FieldLabel>
                <Input
                  ref={labelInputRef}
                  id="edit-acc-label"
                  required
                  disabled={submitting}
                  value={label}
                  aria-invalid={Boolean(labelError)}
                  aria-describedby={labelError ? "edit-acc-label-error" : undefined}
                  onCompositionEnd={onCompositionEnd}
                  onKeyDown={blockImeEnter}
                  onChange={(e) => {
                    setLabel(e.target.value);
                    setLabelTouched(true);
                    if (labelError && e.target.value.trim()) {
                      setLabelError(null);
                    }
                  }}
                  onBlur={() => {
                    if (labelTouched && !label.trim()) {
                      setLabelError(t.connections.accountLabelRequired);
                    }
                  }}
                />
                {labelError ? (
                  <FieldError id="edit-acc-label-error">{labelError}</FieldError>
                ) : null}
              </Field>

              <Field data-disabled={submitting || undefined}>
                <FieldTitle id="edit-acc-color-label">{t.connections.colorTagField}</FieldTitle>
                <AccountColorPicker
                  value={colorTag}
                  disabled={submitting}
                  onValueChange={setColorTag}
                  labelledBy="edit-acc-color-label"
                />
              </Field>

              <Field data-disabled={clearProxy || submitting ? true : undefined}>
                <FieldLabel htmlFor="edit-acc-proxy">{t.connections.proxyUrlField}</FieldLabel>
                <div className="flex flex-wrap items-center gap-2">
                  <Input
                    id="edit-acc-proxy"
                    className="min-w-0 flex-1"
                    inputMode="url"
                    autoComplete="off"
                    autoCorrect="off"
                    autoCapitalize="none"
                    spellCheck={false}
                    placeholder={t.connections.proxyPlaceholder}
                    disabled={clearProxy || submitting}
                    value={proxyUrl}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={blockImeEnter}
                    onChange={(e) => {
                      setProxyUrl(e.target.value);
                      setProxyTestResult(null);
                    }}
                  />
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    disabled={!canTestProxy || testingProxy || submitting}
                    onClick={() => void handleTestProxy()}
                  >
                    {testingProxy ? (
                      <Spinner data-icon="inline-start" />
                    ) : (
                      <PlugZapIcon data-icon="inline-start" aria-hidden="true" />
                    )}
                    <span>
                      {testingProxy ? t.connections.testingProxy : t.connections.testProxyAction}
                    </span>
                  </Button>
                </div>
                {account?.has_proxy ? (
                  <FieldDescription>{t.connections.proxyKeepHint}</FieldDescription>
                ) : null}
                {proxyTestResult ? (
                  <div className="flex flex-wrap items-center gap-2 pt-1">
                    <Badge
                      variant={proxyTestResult.ok ? "success" : "destructive"}
                      data-status-indicator=""
                      className="tabular-nums"
                    >
                      {proxyTestResult.ok ? (
                        <CircleCheckIcon data-icon="inline-start" aria-hidden="true" />
                      ) : (
                        <TriangleAlertIcon data-icon="inline-start" aria-hidden="true" />
                      )}
                      <span>
                        {proxyTestResult.ok
                          ? interpolate(t.connections.proxyTestSuccess, {
                              ms: formatNumber(proxyTestResult.latencyMs, locale),
                            })
                          : proxyErrorText}
                      </span>
                    </Badge>
                  </div>
                ) : null}
              </Field>

              {account?.has_proxy ? (
                <Field orientation="horizontal" data-disabled={submitting || undefined}>
                  <Checkbox
                    id="edit-acc-clear-proxy"
                    disabled={submitting}
                    checked={clearProxy}
                    onCheckedChange={(checked) => {
                      const next = Boolean(checked);
                      setClearProxy(next);
                      setProxyTestResult(null);
                      if (next) setProxyUrl("");
                    }}
                  />
                  <FieldLabel htmlFor="edit-acc-clear-proxy" className="font-normal">
                    {t.connections.clearProxyLabel}
                  </FieldLabel>
                </Field>
              ) : null}

              <Separator />

              <Field
                orientation="horizontal"
                className="items-center justify-between"
                data-disabled={(!hasSession && !enabled) || submitting ? true : undefined}
              >
                <FieldContent>
                  <FieldLabel htmlFor="edit-acc-enabled">
                    {t.connections.autoConnectLabel}
                  </FieldLabel>
                  {!hasSession ? (
                    <FieldDescription>{t.connections.autoConnectNoSessionHint}</FieldDescription>
                  ) : null}
                </FieldContent>
                <Switch
                  id="edit-acc-enabled"
                  checked={enabled}
                  disabled={(!hasSession && !enabled) || submitting}
                  onCheckedChange={setEnabled}
                />
              </Field>

              <Field
                orientation="horizontal"
                className="items-center justify-between"
                data-disabled={submitting || undefined}
              >
                <FieldContent>
                  <FieldLabel htmlFor="edit-acc-auto-recover">
                    {t.connections.autoRecoverKickLabel}
                  </FieldLabel>
                  <FieldDescription>{t.connections.autoRecoverKickHint}</FieldDescription>
                </FieldContent>
                <Switch
                  id="edit-acc-auto-recover"
                  checked={autoRecoverKick}
                  disabled={submitting}
                  onCheckedChange={setAutoRecoverKick}
                />
              </Field>
            </FieldGroup>
          </form>
        </ResponsiveDialogBody>

        <ResponsiveDialogFooter showCloseButton closeLabel={t.common.cancel}>
          <KbdGroup className="me-auto hidden self-center sm:inline-flex">
            {SUBMIT_SHORTCUT_KEYS.map((key) => (
              <Kbd key={key}>{key}</Kbd>
            ))}
          </KbdGroup>
          <Button type="submit" form="edit-account-form" variant="brand" disabled={submitting}>
            {submitting ? <Spinner data-icon="inline-start" /> : null}
            <span>{t.common.save}</span>
          </Button>
        </ResponsiveDialogFooter>
      </ResponsiveDialogContent>
    </ResponsiveDialog>
  );
}
