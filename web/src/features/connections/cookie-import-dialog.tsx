import * as React from "react";
import { cn } from "cn";
import { ChevronDownIcon } from "lucide-react";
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
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from "@/components/ui/collapsible";
import { Field, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Kbd, KbdGroup } from "@/components/ui/kbd";
import { Spinner } from "@/components/ui/spinner";
import { Textarea } from "@/components/ui/textarea";
import { toast } from "@/components/ui/toast";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import { useI18n } from "@/i18n/context";
import { api } from "@/lib/api";
import { SUBMIT_SHORTCUT_KEYS } from "@/lib/shortcuts";

export function CookieImportDialog({
  open,
  onOpenChange,
  onImported,
  onCompositionEnd,
  blockImeEnter,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onImported: () => Promise<void>;
  onCompositionEnd: React.CompositionEventHandler<HTMLElement>;
  blockImeEnter: (e: React.KeyboardEvent<HTMLInputElement>) => void;
}) {
  const { t } = useI18n();
  const { onCompositionEnd: onFormCompositionEnd, isImeComposing } = useImeEnterGuard();
  const labelRef = React.useRef<HTMLInputElement | null>(null);
  const cookiesRef = React.useRef<HTMLTextAreaElement | null>(null);
  const imeiRef = React.useRef<HTMLInputElement | null>(null);
  const uaRef = React.useRef<HTMLInputElement | null>(null);

  const [label, setLabel] = React.useState("");
  const [proxy, setProxy] = React.useState("");
  const [cookiesJson, setCookiesJson] = React.useState("");
  const [imei, setImei] = React.useState("");
  const [userAgent, setUserAgent] = React.useState("");
  const [advancedOpen, setAdvancedOpen] = React.useState(false);
  const [errors, setErrors] = React.useState<{
    label?: string;
    cookiesJson?: string;
    imei?: string;
    userAgent?: string;
  }>({});
  const [touched, setTouched] = React.useState<{
    label?: boolean;
    cookiesJson?: boolean;
    imei?: boolean;
    userAgent?: boolean;
  }>({});
  const [submitting, setSubmitting] = React.useState(false);

  React.useEffect(() => {
    if (!open) {
      setLabel("");
      setCookiesJson("");
      setImei("");
      setUserAgent("");
      setProxy("");
      setAdvancedOpen(false);
      setErrors({});
      setTouched({});
    }
  }, [open]);

  const handleSubmit = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const nextErrors: {
      label?: string;
      cookiesJson?: string;
      imei?: string;
      userAgent?: string;
    } = {};
    if (!label.trim()) nextErrors.label = t.connections.accountLabelRequired;
    const trimmedCookies = cookiesJson.trim();
    if (!trimmedCookies) {
      nextErrors.cookiesJson = t.common.fieldRequired;
    } else {
      try {
        const parsed: unknown = JSON.parse(trimmedCookies);
        if (typeof parsed !== "object" || parsed === null) {
          nextErrors.cookiesJson = t.connections.invalidJsonError;
        }
      } catch {
        nextErrors.cookiesJson = t.connections.invalidJsonError;
      }
    }
    if (!imei.trim()) nextErrors.imei = t.common.fieldRequired;
    if (!userAgent.trim()) nextErrors.userAgent = t.common.fieldRequired;

    if (Object.keys(nextErrors).length > 0) {
      setErrors(nextErrors);
      if (nextErrors.label) labelRef.current?.focus();
      else if (nextErrors.cookiesJson) cookiesRef.current?.focus();
      else if (nextErrors.imei) imeiRef.current?.focus();
      else if (nextErrors.userAgent) uaRef.current?.focus();
      return;
    }

    setErrors({});
    setSubmitting(true);
    try {
      await api.accounts.importCookie({
        label: label.trim(),
        cookies_json: cookiesJson.trim(),
        imei: imei.trim(),
        user_agent: userAgent.trim(),
        ...(proxy.trim() ? { proxy_url: proxy.trim() } : {}),
      });
      toast.add({ title: t.connections.accountImportedToast, type: "success" });
      onOpenChange(false);
      setLabel("");
      setCookiesJson("");
      setImei("");
      setUserAgent("");
      setProxy("");
      setAdvancedOpen(false);
      await onImported();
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
    <ResponsiveDialog
      open={open}
      busy={submitting}
      onOpenChange={(nextOpen) => {
        if (!nextOpen) setErrors({});
        onOpenChange(nextOpen);
      }}
    >
      <ResponsiveDialogContent initialFocus={labelRef}>
        <ResponsiveDialogHeader>
          <ResponsiveDialogTitle>{t.connections.cookieDialogTitle}</ResponsiveDialogTitle>
          <ResponsiveDialogDescription>
            {t.connections.cookieDialogDescription}
          </ResponsiveDialogDescription>
        </ResponsiveDialogHeader>

        <ResponsiveDialogBody>
          <form
            id="cookie-import-form"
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
                data-invalid={errors.label ? true : undefined}
                data-disabled={submitting || undefined}
              >
                <FieldLabel htmlFor="cookie-label">{t.connections.accountLabelField}</FieldLabel>
                <Input
                  ref={labelRef}
                  id="cookie-label"
                  required
                  disabled={submitting}
                  value={label}
                  aria-invalid={Boolean(errors.label)}
                  aria-describedby={errors.label ? "cookie-label-error" : undefined}
                  onCompositionEnd={onCompositionEnd}
                  onKeyDown={blockImeEnter}
                  onChange={(e) => {
                    setLabel(e.target.value);
                    setTouched((prev) => (prev.label ? prev : { ...prev, label: true }));
                    if (errors.label && e.target.value.trim()) {
                      setErrors((prev) => {
                        const next = { ...prev };
                        delete next.label;
                        return next;
                      });
                    }
                  }}
                  onBlur={() => {
                    if (touched.label && !label.trim()) {
                      setErrors((prev) => ({ ...prev, label: t.connections.accountLabelRequired }));
                    }
                  }}
                />
                {errors.label ? (
                  <FieldError id="cookie-label-error">{errors.label}</FieldError>
                ) : null}
              </Field>
              <Field
                data-invalid={errors.cookiesJson ? true : undefined}
                data-disabled={submitting || undefined}
              >
                <FieldLabel htmlFor="cookie-json">{t.connections.cookiesJsonField}</FieldLabel>
                <Textarea
                  ref={cookiesRef}
                  id="cookie-json"
                  required
                  disabled={submitting}
                  rows={3}
                  autoCorrect="off"
                  autoCapitalize="none"
                  spellCheck={false}
                  className="font-mono text-xs"
                  value={cookiesJson}
                  aria-invalid={Boolean(errors.cookiesJson)}
                  aria-describedby={errors.cookiesJson ? "cookie-json-error" : undefined}
                  onChange={(e) => {
                    const nextVal = e.target.value;
                    setCookiesJson(nextVal);
                    setTouched((prev) =>
                      prev.cookiesJson ? prev : { ...prev, cookiesJson: true },
                    );
                    if (errors.cookiesJson && nextVal.trim()) {
                      try {
                        const parsed: unknown = JSON.parse(nextVal.trim());
                        if (typeof parsed === "object" && parsed !== null) {
                          setErrors((prev) => {
                            const next = { ...prev };
                            delete next.cookiesJson;
                            return next;
                          });
                        }
                      } catch {
                        // Keep validation error until valid JSON is entered.
                      }
                    }
                  }}
                  onBlur={() => {
                    if (!touched.cookiesJson) return;
                    const trimmed = cookiesJson.trim();
                    if (!trimmed) {
                      setErrors((prev) => ({ ...prev, cookiesJson: t.common.fieldRequired }));
                      return;
                    }
                    try {
                      const parsed: unknown = JSON.parse(trimmed);
                      if (typeof parsed !== "object" || parsed === null) {
                        setErrors((prev) => ({ ...prev, cookiesJson: t.connections.invalidJsonError }));
                      }
                    } catch {
                      setErrors((prev) => ({ ...prev, cookiesJson: t.connections.invalidJsonError }));
                    }
                  }}
                />
                {errors.cookiesJson ? (
                  <FieldError id="cookie-json-error">{errors.cookiesJson}</FieldError>
                ) : null}
              </Field>
              <Field
                data-invalid={errors.imei ? true : undefined}
                data-disabled={submitting || undefined}
              >
                <FieldLabel htmlFor="cookie-imei">{t.connections.imeiField}</FieldLabel>
                <Input
                  ref={imeiRef}
                  id="cookie-imei"
                  required
                  disabled={submitting}
                  autoComplete="off"
                  autoCorrect="off"
                  autoCapitalize="none"
                  spellCheck={false}
                  className="font-mono text-xs"
                  value={imei}
                  aria-invalid={Boolean(errors.imei)}
                  aria-describedby={errors.imei ? "cookie-imei-error" : undefined}
                  onCompositionEnd={onCompositionEnd}
                  onKeyDown={blockImeEnter}
                  onChange={(e) => {
                    setImei(e.target.value);
                    setTouched((prev) => (prev.imei ? prev : { ...prev, imei: true }));
                    if (errors.imei && e.target.value.trim()) {
                      setErrors((prev) => {
                        const next = { ...prev };
                        delete next.imei;
                        return next;
                      });
                    }
                  }}
                  onBlur={() => {
                    if (touched.imei && !imei.trim()) {
                      setErrors((prev) => ({ ...prev, imei: t.common.fieldRequired }));
                    }
                  }}
                />
                {errors.imei ? <FieldError id="cookie-imei-error">{errors.imei}</FieldError> : null}
              </Field>
              <Field
                data-invalid={errors.userAgent ? true : undefined}
                data-disabled={submitting || undefined}
              >
                <FieldLabel htmlFor="cookie-ua">{t.connections.userAgentField}</FieldLabel>
                <Input
                  ref={uaRef}
                  id="cookie-ua"
                  required
                  disabled={submitting}
                  autoComplete="off"
                  autoCorrect="off"
                  autoCapitalize="none"
                  spellCheck={false}
                  value={userAgent}
                  aria-invalid={Boolean(errors.userAgent)}
                  aria-describedby={errors.userAgent ? "cookie-ua-error" : undefined}
                  onCompositionEnd={onCompositionEnd}
                  onKeyDown={blockImeEnter}
                  onChange={(e) => {
                    setUserAgent(e.target.value);
                    setTouched((prev) => (prev.userAgent ? prev : { ...prev, userAgent: true }));
                    if (errors.userAgent && e.target.value.trim()) {
                      setErrors((prev) => {
                        const next = { ...prev };
                        delete next.userAgent;
                        return next;
                      });
                    }
                  }}
                  onBlur={() => {
                    if (touched.userAgent && !userAgent.trim()) {
                      setErrors((prev) => ({ ...prev, userAgent: t.common.fieldRequired }));
                    }
                  }}
                />
                {errors.userAgent ? (
                  <FieldError id="cookie-ua-error">{errors.userAgent}</FieldError>
                ) : null}
              </Field>
              <Collapsible open={advancedOpen} onOpenChange={setAdvancedOpen}>
                <CollapsibleTrigger
                  render={
                    <Button
                      type="button"
                      variant="ghost"
                      size="sm"
                      disabled={submitting}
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
                    <Field data-disabled={submitting || undefined}>
                      <FieldLabel htmlFor="cookie-proxy">{t.connections.proxyUrlField}</FieldLabel>
                      <Input
                        id="cookie-proxy"
                        disabled={submitting}
                        inputMode="url"
                        autoComplete="off"
                        autoCorrect="off"
                        autoCapitalize="none"
                        spellCheck={false}
                        placeholder={t.connections.proxyPlaceholder}
                        value={proxy}
                        onCompositionEnd={onCompositionEnd}
                        onKeyDown={blockImeEnter}
                        onChange={(e) => setProxy(e.target.value)}
                      />
                    </Field>
                  </FieldGroup>
                </CollapsibleContent>
              </Collapsible>
            </FieldGroup>
          </form>
        </ResponsiveDialogBody>

        <ResponsiveDialogFooter showCloseButton closeLabel={t.common.cancel}>
          <KbdGroup className="me-auto hidden self-center sm:inline-flex">
            {SUBMIT_SHORTCUT_KEYS.map((key) => (
              <Kbd key={key}>{key}</Kbd>
            ))}
          </KbdGroup>
          <Button type="submit" form="cookie-import-form" variant="brand" disabled={submitting}>
            {submitting ? <Spinner data-icon="inline-start" /> : null}
            <span>{t.connections.importCookieAction}</span>
          </Button>
        </ResponsiveDialogFooter>
      </ResponsiveDialogContent>
    </ResponsiveDialog>
  );
}
