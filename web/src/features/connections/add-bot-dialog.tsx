import * as React from "react";
import { AccountColorDot } from "@/components/account-badge";
import { PasswordInput } from "@/components/password-input";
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
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { toast } from "@/components/ui/toast";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import { useI18n } from "@/i18n/context";
import { api, type ZaloAccountDTO, type ZaloBotDTO } from "@/lib/api";
import { SUBMIT_SHORTCUT_KEYS } from "@/lib/shortcuts";

export function AddBotDialog({
  open,
  bot = null,
  onOpenChange,
  accounts,
  onSaved,
  onCompositionEnd,
  blockImeEnter,
}: {
  open: boolean;
  bot?: ZaloBotDTO | null;
  onOpenChange: (open: boolean) => void;
  accounts: ZaloAccountDTO[];
  onSaved: () => Promise<void>;
  onCompositionEnd: React.CompositionEventHandler<HTMLElement>;
  blockImeEnter: (e: React.KeyboardEvent<HTMLInputElement>) => void;
}) {
  const { t } = useI18n();
  const { onCompositionEnd: onFormCompositionEnd, isImeComposing } = useImeEnterGuard();
  const isEdit = bot !== null;
  const labelRef = React.useRef<HTMLInputElement | null>(null);
  const tokenRef = React.useRef<HTMLInputElement | null>(null);
  const ownersRef = React.useRef<HTMLInputElement | null>(null);

  const [label, setLabel] = React.useState("");
  const [token, setToken] = React.useState("");
  const [mode, setMode] = React.useState<"polling" | "webhook">("polling");
  const [boundAccountId, setBoundAccountId] = React.useState<string | null>(null);
  const [ownerIds, setOwnerIds] = React.useState("");
  const [webhookSecret, setWebhookSecret] = React.useState("");
  const [enabled, setEnabled] = React.useState(true);
  const [touched, setTouched] = React.useState<{
    label?: boolean;
    token?: boolean;
    owners?: boolean;
  }>({});
  const [errors, setErrors] = React.useState<{
    label?: string;
    token?: string;
    owners?: string;
  }>({});
  const [submitting, setSubmitting] = React.useState(false);

  React.useEffect(() => {
    if (!open) {
      setLabel("");
      setToken("");
      setMode("polling");
      setBoundAccountId(null);
      setOwnerIds("");
      setWebhookSecret("");
      setEnabled(true);
      setTouched({});
      setErrors({});
      return;
    }
    if (bot) {
      setLabel(bot.label);
      setToken("");
      setMode(bot.mode === "webhook" ? "webhook" : "polling");
      setBoundAccountId(bot.bound_account_id ?? null);
      setOwnerIds(bot.owner_ids.join(", "));
      setWebhookSecret("");
      setEnabled(bot.enabled);
    } else {
      setLabel("");
      setToken("");
      setMode("polling");
      setBoundAccountId(null);
      setOwnerIds("");
      setWebhookSecret("");
      setEnabled(true);
    }
    setTouched({});
    setErrors({});
  }, [open, bot]);

  const accountColorMap = React.useMemo(
    () => new Map(accounts.map((a) => [a.id, a.color_tag])),
    [accounts],
  );

  const boundAccountItems = React.useMemo<Array<{ value: string | null; label: string }>>(
    () => [
      { value: null, label: t.connections.botUnifiedAccount },
      ...accounts.map((a) => ({ value: a.id, label: a.label })),
    ],
    [accounts, t.connections.botUnifiedAccount],
  );

  const handleSubmit = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const owners = ownerIds
      .split(",")
      .map((s) => s.trim())
      .filter(Boolean);
    const nextErrors: { label?: string; token?: string; owners?: string } = {};
    if (!label.trim()) nextErrors.label = t.common.fieldRequired;
    if (!isEdit && !token.trim()) nextErrors.token = t.common.fieldRequired;
    if (owners.length === 0) nextErrors.owners = t.common.fieldRequired;

    if (Object.keys(nextErrors).length > 0) {
      setTouched({ label: true, token: true, owners: true });
      setErrors(nextErrors);
      if (nextErrors.label) labelRef.current?.focus();
      else if (nextErrors.token) tokenRef.current?.focus();
      else if (nextErrors.owners) ownersRef.current?.focus();
      return;
    }

    setErrors({});
    setSubmitting(true);
    try {
      if (isEdit && bot) {
        await api.bots.update(bot.id, {
          label: label.trim(),
          mode,
          bound_account_id: boundAccountId,
          owner_ids: owners,
          enabled,
          ...(mode === "webhook" && webhookSecret.trim()
            ? { webhook_secret: webhookSecret.trim() }
            : {}),
        });
        toast.add({ title: t.connections.botUpdatedToast, type: "success" });
      } else {
        await api.bots.create({
          label: label.trim(),
          bot_token: token.trim(),
          mode,
          bound_account_id: boundAccountId,
          owner_ids: owners,
          ...(webhookSecret.trim() ? { webhook_secret: webhookSecret.trim() } : {}),
        });
        toast.add({ title: t.connections.botCreatedToast, type: "success" });
      }
      onOpenChange(false);
      await onSaved();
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
        if (!nextOpen) {
          setToken("");
          setWebhookSecret("");
          setTouched({});
          setErrors({});
        }
        onOpenChange(nextOpen);
      }}
    >
      <ResponsiveDialogContent initialFocus={labelRef}>
        <ResponsiveDialogHeader>
          <ResponsiveDialogTitle>
            {isEdit ? t.connections.editBotDialogTitle : t.connections.botDialogTitle}
          </ResponsiveDialogTitle>
          <ResponsiveDialogDescription>
            {isEdit ? t.connections.editBotDialogDescription : t.connections.botDialogDescription}
          </ResponsiveDialogDescription>
        </ResponsiveDialogHeader>

        <ResponsiveDialogBody>
          <form
            id="add-bot-form"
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
                <FieldLabel htmlFor="bot-label">{t.connections.botLabelField}</FieldLabel>
                <Input
                  ref={labelRef}
                  id="bot-label"
                  required
                  disabled={submitting}
                  value={label}
                  aria-invalid={Boolean(errors.label)}
                  aria-describedby={errors.label ? "bot-label-error" : undefined}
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
                      setErrors((prev) => ({ ...prev, label: t.common.fieldRequired }));
                    }
                  }}
                />
                {errors.label ? <FieldError id="bot-label-error">{errors.label}</FieldError> : null}
              </Field>
              {!isEdit ? (
                <Field
                  data-invalid={errors.token ? true : undefined}
                  data-disabled={submitting || undefined}
                >
                  <FieldLabel htmlFor="bot-token">{t.connections.botTokenField}</FieldLabel>
                  <PasswordInput
                    ref={tokenRef}
                    id="bot-token"
                    autoComplete="off"
                    required
                    disabled={submitting}
                    inputClassName="font-mono"
                    value={token}
                    aria-invalid={Boolean(errors.token)}
                    aria-describedby={errors.token ? "bot-token-error" : undefined}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={blockImeEnter}
                    onChange={(e) => {
                      setToken(e.target.value);
                      setTouched((prev) => (prev.token ? prev : { ...prev, token: true }));
                      if (errors.token && e.target.value.trim()) {
                        setErrors((prev) => {
                          const next = { ...prev };
                          delete next.token;
                          return next;
                        });
                      }
                    }}
                    onBlur={() => {
                      if (touched.token && !token.trim()) {
                        setErrors((prev) => ({ ...prev, token: t.common.fieldRequired }));
                      }
                    }}
                  />
                  {errors.token ? (
                    <FieldError id="bot-token-error">{errors.token}</FieldError>
                  ) : null}
                </Field>
              ) : null}
              <Field
                orientation="horizontal"
                data-disabled={submitting || undefined}
                className="items-center justify-between"
              >
                <FieldTitle id="bot-mode-label">{t.connections.botModeField}</FieldTitle>
                <ToggleGroup<"polling" | "webhook">
                  size="sm"
                  variant="outline"
                  spacing={0}
                  disabled={submitting}
                  aria-labelledby="bot-mode-label"
                  value={[mode]}
                  onValueChange={(vals) => {
                    const next = vals[0];
                    if (next) setMode(next);
                  }}
                >
                  <ToggleGroupItem value="polling">{t.connections.botModePolling}</ToggleGroupItem>
                  <ToggleGroupItem value="webhook">{t.connections.botModeWebhook}</ToggleGroupItem>
                </ToggleGroup>
              </Field>
              <Field data-disabled={submitting || undefined}>
                <FieldLabel htmlFor="bot-bound-acc">
                  {t.connections.botBoundAccountField}
                </FieldLabel>
                <Select
                  items={boundAccountItems}
                  disabled={submitting}
                  value={boundAccountId}
                  onValueChange={(val) => setBoundAccountId(val ?? null)}
                >
                  <SelectTrigger id="bot-bound-acc" className="w-full">
                    <SelectValue>
                      {(val: string | null) => {
                        const matched = boundAccountItems.find((item) => item.value === val);
                        return (
                          <>
                            {val ? <AccountColorDot colorTag={accountColorMap.get(val)} /> : null}
                            <span className="truncate">
                              {matched?.label ?? t.connections.botUnifiedAccount}
                            </span>
                          </>
                        );
                      }}
                    </SelectValue>
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      {boundAccountItems.map((item) => (
                        <SelectItem key={item.value ?? "__unified"} value={item.value}>
                          {item.value ? (
                            <AccountColorDot colorTag={accountColorMap.get(item.value)} />
                          ) : null}
                          <span className="truncate">{item.label}</span>
                        </SelectItem>
                      ))}
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </Field>
              <Field
                data-invalid={errors.owners ? true : undefined}
                data-disabled={submitting || undefined}
              >
                <FieldLabel htmlFor="bot-owners">{t.connections.botOwnerIdsField}</FieldLabel>
                <Input
                  ref={ownersRef}
                  id="bot-owners"
                  required
                  disabled={submitting}
                  autoComplete="off"
                  autoCorrect="off"
                  autoCapitalize="none"
                  spellCheck={false}
                  className="font-mono"
                  value={ownerIds}
                  aria-invalid={Boolean(errors.owners)}
                  aria-describedby={
                    ["bot-owners-hint", errors.owners ? "bot-owners-error" : null]
                      .filter(Boolean)
                      .join(" ")
                  }
                  onCompositionEnd={onCompositionEnd}
                  onKeyDown={blockImeEnter}
                  onChange={(e) => {
                    const nextVal = e.target.value;
                    setOwnerIds(nextVal);
                    setTouched((prev) => (prev.owners ? prev : { ...prev, owners: true }));
                    const parsed = nextVal
                      .split(",")
                      .map((s) => s.trim())
                      .filter(Boolean);
                    if (errors.owners && parsed.length > 0) {
                      setErrors((prev) => {
                        const next = { ...prev };
                        delete next.owners;
                        return next;
                      });
                    }
                  }}
                  onBlur={() => {
                    if (!touched.owners) return;
                    const parsed = ownerIds
                      .split(",")
                      .map((s) => s.trim())
                      .filter(Boolean);
                    if (parsed.length === 0) {
                      setErrors((prev) => ({ ...prev, owners: t.common.fieldRequired }));
                    }
                  }}
                />
                <FieldDescription id="bot-owners-hint">
                  {t.connections.botOwnerIdsHint}
                </FieldDescription>
                {errors.owners ? (
                  <FieldError id="bot-owners-error">{errors.owners}</FieldError>
                ) : null}
              </Field>
              {mode === "webhook" ? (
                <Field data-disabled={submitting || undefined}>
                  <FieldLabel htmlFor="bot-webhook-secret">
                    {t.connections.botWebhookSecretField}
                  </FieldLabel>
                  <PasswordInput
                    id="bot-webhook-secret"
                    autoComplete="off"
                    disabled={submitting}
                    inputClassName="font-mono"
                    value={webhookSecret}
                    aria-describedby={isEdit ? "bot-webhook-secret-hint" : undefined}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={blockImeEnter}
                    onChange={(e) => setWebhookSecret(e.target.value)}
                  />
                  {isEdit ? (
                    <FieldDescription id="bot-webhook-secret-hint">
                      {t.connections.botWebhookSecretKeepHint}
                    </FieldDescription>
                  ) : null}
                </Field>
              ) : null}
              {isEdit ? (
                <Field
                  orientation="horizontal"
                  data-disabled={submitting || undefined}
                  className="items-start justify-between gap-4"
                >
                  <FieldContent>
                    <FieldLabel htmlFor="bot-enabled">{t.connections.botEnabledField}</FieldLabel>
                    <FieldDescription>{t.connections.botEnabledHint}</FieldDescription>
                  </FieldContent>
                  <Switch
                    id="bot-enabled"
                    disabled={submitting}
                    checked={enabled}
                    onCheckedChange={setEnabled}
                  />
                </Field>
              ) : null}
            </FieldGroup>
          </form>
        </ResponsiveDialogBody>

        <ResponsiveDialogFooter showCloseButton closeLabel={t.common.cancel}>
          <KbdGroup className="me-auto hidden self-center sm:inline-flex">
            {SUBMIT_SHORTCUT_KEYS.map((key) => (
              <Kbd key={key}>{key}</Kbd>
            ))}
          </KbdGroup>
          <Button type="submit" form="add-bot-form" variant="brand" disabled={submitting}>
            {submitting ? <Spinner data-icon="inline-start" /> : null}
            <span>{isEdit ? t.common.save : t.common.create}</span>
          </Button>
        </ResponsiveDialogFooter>
      </ResponsiveDialogContent>
    </ResponsiveDialog>
  );
}
