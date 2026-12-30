import * as React from "react";
import { AccountColorPicker, accountHasSession } from "@/components/account-badge";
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
import { useI18n } from "@/i18n/context";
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
  const { t } = useI18n();
  const { onCompositionEnd: onFormCompositionEnd, isImeComposing } = useImeEnterGuard();
  const labelInputRef = React.useRef<HTMLInputElement | null>(null);

  const [label, setLabel] = React.useState("");
  const [colorTag, setColorTag] = React.useState("blue");
  const [proxyUrl, setProxyUrl] = React.useState("");
  const [clearProxy, setClearProxy] = React.useState(false);
  const [enabled, setEnabled] = React.useState(true);
  const [labelError, setLabelError] = React.useState<string | null>(null);
  const [labelTouched, setLabelTouched] = React.useState(false);
  const [submitting, setSubmitting] = React.useState(false);

  const hasSession = account ? accountHasSession(account) : false;

  React.useEffect(() => {
    if (!account) return;
    setLabel(account.label);
    setColorTag(account.color_tag || "blue");
    setProxyUrl("");
    setClearProxy(false);
    setEnabled(account.enabled);
    setLabelError(null);
    setLabelTouched(false);
  }, [account]);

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
                <Input
                  id="edit-acc-proxy"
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
                  onChange={(e) => setProxyUrl(e.target.value)}
                />
                {account?.has_proxy ? (
                  <FieldDescription>{t.connections.proxyKeepHint}</FieldDescription>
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
