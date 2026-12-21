import * as React from "react";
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
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Spinner } from "@/components/ui/spinner";
import { Textarea } from "@/components/ui/textarea";
import { toast } from "@/components/ui/toast";
import { useI18n } from "@/i18n/context";
import { api } from "@/lib/api";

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
  const [label, setLabel] = React.useState("");
  const [proxy, setProxy] = React.useState("");
  const [cookiesJson, setCookiesJson] = React.useState("");
  const [imei, setImei] = React.useState("");
  const [userAgent, setUserAgent] = React.useState("");
  const [submitting, setSubmitting] = React.useState(false);

  const handleSubmit = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (!label.trim() || !cookiesJson.trim() || !imei.trim() || !userAgent.trim()) return;
    setSubmitting(true);
    try {
      await api.accounts.importCookie({
        label: label.trim(),
        cookies_json: cookiesJson.trim(),
        imei: imei.trim(),
        user_agent: userAgent.trim(),
        ...(proxy.trim() ? { proxy_url: proxy.trim() } : {}),
      });
      onOpenChange(false);
      setLabel("");
      setCookiesJson("");
      setImei("");
      setUserAgent("");
      setProxy("");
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
    <ResponsiveDialog open={open} onOpenChange={onOpenChange}>
      <ResponsiveDialogContent closeLabel={t.common.close}>
        <ResponsiveDialogHeader>
          <ResponsiveDialogTitle>{t.connections.cookieDialogTitle}</ResponsiveDialogTitle>
          <ResponsiveDialogDescription>
            {t.connections.cookieDialogDescription}
          </ResponsiveDialogDescription>
        </ResponsiveDialogHeader>

        <ResponsiveDialogBody>
          <form id="cookie-import-form" onSubmit={handleSubmit}>
            <FieldGroup>
              <Field>
                <FieldLabel htmlFor="cookie-label">{t.connections.accountLabelField}</FieldLabel>
                <Input
                  id="cookie-label"
                  required
                  value={label}
                  onCompositionEnd={onCompositionEnd}
                  onKeyDown={blockImeEnter}
                  onChange={(e) => setLabel(e.target.value)}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="cookie-json">{t.connections.cookiesJsonField}</FieldLabel>
                <Textarea
                  id="cookie-json"
                  required
                  rows={3}
                  className="font-mono text-xs"
                  value={cookiesJson}
                  onChange={(e) => setCookiesJson(e.target.value)}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="cookie-imei">{t.connections.imeiField}</FieldLabel>
                <Input
                  id="cookie-imei"
                  required
                  className="font-mono text-xs"
                  value={imei}
                  onCompositionEnd={onCompositionEnd}
                  onKeyDown={blockImeEnter}
                  onChange={(e) => setImei(e.target.value)}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="cookie-ua">{t.connections.userAgentField}</FieldLabel>
                <Input
                  id="cookie-ua"
                  required
                  value={userAgent}
                  onCompositionEnd={onCompositionEnd}
                  onKeyDown={blockImeEnter}
                  onChange={(e) => setUserAgent(e.target.value)}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="cookie-proxy">{t.connections.proxyUrlField}</FieldLabel>
                <Input
                  id="cookie-proxy"
                  placeholder={t.connections.proxyPlaceholder}
                  value={proxy}
                  onCompositionEnd={onCompositionEnd}
                  onKeyDown={blockImeEnter}
                  onChange={(e) => setProxy(e.target.value)}
                />
              </Field>
            </FieldGroup>
          </form>
        </ResponsiveDialogBody>

        <ResponsiveDialogFooter showCloseButton closeLabel={t.common.close}>
          <Button type="submit" form="cookie-import-form" variant="brand" disabled={submitting}>
            {submitting ? <Spinner data-icon="inline-start" /> : null}
            <span>{t.connections.importCookieAction}</span>
          </Button>
        </ResponsiveDialogFooter>
      </ResponsiveDialogContent>
    </ResponsiveDialog>
  );
}
