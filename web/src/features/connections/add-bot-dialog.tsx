import * as React from "react";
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
  FieldDescription,
  FieldGroup,
  FieldLabel,
  FieldTitle,
} from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import { toast } from "@/components/ui/toast";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { useI18n } from "@/i18n/context";
import { api, type ZaloAccountDTO } from "@/lib/api";

export function AddBotDialog({
  open,
  onOpenChange,
  accounts,
  onCreated,
  onCompositionEnd,
  blockImeEnter,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  accounts: ZaloAccountDTO[];
  onCreated: () => Promise<void>;
  onCompositionEnd: React.CompositionEventHandler<HTMLElement>;
  blockImeEnter: (e: React.KeyboardEvent<HTMLInputElement>) => void;
}) {
  const { t } = useI18n();
  const [label, setLabel] = React.useState("");
  const [token, setToken] = React.useState("");
  const [mode, setMode] = React.useState<"polling" | "webhook">("polling");
  const [boundAccountId, setBoundAccountId] = React.useState<string | null>(null);
  const [ownerIds, setOwnerIds] = React.useState("");
  const [webhookSecret, setWebhookSecret] = React.useState("");
  const [submitting, setSubmitting] = React.useState(false);

  const boundAccountItems = React.useMemo(
    () => [
      { value: null as string | null, label: t.connections.botUnifiedAccount },
      ...accounts.map((a) => ({ value: a.id, label: a.label })),
    ],
    [accounts, t.connections.botUnifiedAccount],
  );

  const handleSubmit = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (!label.trim() || !token.trim()) return;
    setSubmitting(true);
    try {
      const owners = ownerIds
        .split(",")
        .map((s) => s.trim())
        .filter(Boolean);
      await api.bots.create({
        label: label.trim(),
        bot_token: token.trim(),
        mode,
        bound_account_id: boundAccountId,
        owner_ids: owners,
        ...(webhookSecret.trim() ? { webhook_secret: webhookSecret.trim() } : {}),
      });
      onOpenChange(false);
      setLabel("");
      setToken("");
      setOwnerIds("");
      setWebhookSecret("");
      await onCreated();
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
          <ResponsiveDialogTitle>{t.connections.botDialogTitle}</ResponsiveDialogTitle>
          <ResponsiveDialogDescription>
            {t.connections.botDialogDescription}
          </ResponsiveDialogDescription>
        </ResponsiveDialogHeader>

        <ResponsiveDialogBody>
          <form id="add-bot-form" onSubmit={handleSubmit}>
            <FieldGroup>
              <Field>
                <FieldLabel htmlFor="bot-label">{t.connections.botLabelField}</FieldLabel>
                <Input
                  id="bot-label"
                  required
                  value={label}
                  onCompositionEnd={onCompositionEnd}
                  onKeyDown={blockImeEnter}
                  onChange={(e) => setLabel(e.target.value)}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="bot-token">{t.connections.botTokenField}</FieldLabel>
                <PasswordInput
                  id="bot-token"
                  autoComplete="off"
                  required
                  className="font-mono"
                  value={token}
                  onCompositionEnd={onCompositionEnd}
                  onKeyDown={blockImeEnter}
                  onChange={(e) => setToken(e.target.value)}
                />
              </Field>
              <Field orientation="horizontal" className="items-center justify-between">
                <FieldTitle id="bot-mode-label">{t.connections.botModeField}</FieldTitle>
                <ToggleGroup
                  size="sm"
                  variant="outline"
                  spacing={0}
                  aria-labelledby="bot-mode-label"
                  value={[mode]}
                  onValueChange={(vals) => {
                    const next = vals[0];
                    if (next === "polling" || next === "webhook") setMode(next);
                  }}
                >
                  <ToggleGroupItem value="polling">{t.connections.botModePolling}</ToggleGroupItem>
                  <ToggleGroupItem value="webhook">{t.connections.botModeWebhook}</ToggleGroupItem>
                </ToggleGroup>
              </Field>
              <Field>
                <FieldLabel htmlFor="bot-bound-acc">
                  {t.connections.botBoundAccountField}
                </FieldLabel>
                <Select
                  items={boundAccountItems}
                  value={boundAccountId}
                  onValueChange={(val) => setBoundAccountId(val ?? null)}
                >
                  <SelectTrigger id="bot-bound-acc" className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      {boundAccountItems.map((item) => (
                        <SelectItem key={item.value ?? "__unified"} value={item.value}>
                          {item.label}
                        </SelectItem>
                      ))}
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </Field>
              <Field>
                <FieldLabel htmlFor="bot-owners">{t.connections.botOwnerIdsField}</FieldLabel>
                <Input
                  id="bot-owners"
                  required
                  className="font-mono"
                  value={ownerIds}
                  onCompositionEnd={onCompositionEnd}
                  onKeyDown={blockImeEnter}
                  onChange={(e) => setOwnerIds(e.target.value)}
                />
                <FieldDescription>{t.connections.botOwnerIdsHint}</FieldDescription>
              </Field>
              {mode === "webhook" ? (
                <Field>
                  <FieldLabel htmlFor="bot-webhook-secret">
                    {t.connections.botWebhookSecretField}
                  </FieldLabel>
                  <PasswordInput
                    id="bot-webhook-secret"
                    autoComplete="off"
                    className="font-mono"
                    value={webhookSecret}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={blockImeEnter}
                    onChange={(e) => setWebhookSecret(e.target.value)}
                  />
                </Field>
              ) : null}
            </FieldGroup>
          </form>
        </ResponsiveDialogBody>

        <ResponsiveDialogFooter showCloseButton closeLabel={t.common.close}>
          <Button type="submit" form="add-bot-form" variant="brand" disabled={submitting}>
            {submitting ? <Spinner data-icon="inline-start" /> : null}
            <span>{t.common.create}</span>
          </Button>
        </ResponsiveDialogFooter>
      </ResponsiveDialogContent>
    </ResponsiveDialog>
  );
}
