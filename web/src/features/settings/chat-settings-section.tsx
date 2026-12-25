import * as React from "react";
import { LoadErrorAlert } from "@/components/load-error-alert";
import { SectionLoadingSkeleton } from "@/components/loading-state";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import {
  Field,
  FieldContent,
  FieldDescription,
  FieldGroup,
  FieldLabel,
  FieldLegend,
  FieldSet,
} from "@/components/ui/field";
import { Separator } from "@/components/ui/separator";
import { Switch } from "@/components/ui/switch";
import { toast } from "@/components/ui/toast";
import { useI18n } from "@/i18n/context";
import { api, type ChatSettingsDTO } from "@/lib/api";

type ChatSettingKey = keyof Omit<ChatSettingsDTO, "updated_at">;

interface ChatSettingsSectionProps {
  settings: ChatSettingsDTO | null;
  loading: boolean;
  error?: string | null;
  onRetry?: () => void;
  onChange: (next: ChatSettingsDTO) => void;
}

export function ChatSettingsSection({
  settings,
  loading,
  error,
  onRetry,
  onChange,
}: ChatSettingsSectionProps) {
  const { t } = useI18n();
  const [savingKey, setSavingKey] = React.useState<ChatSettingKey | null>(null);

  const handleToggle = async (key: ChatSettingKey, checked: boolean) => {
    if (!settings || savingKey !== null) return;
    const prev = settings;
    const optimistic: ChatSettingsDTO = { ...settings, [key]: checked };
    onChange(optimistic);
    setSavingKey(key);
    try {
      const res = await api.settings.updateChatSettings({ [key]: checked });
      onChange(res.settings);
      toast.add({ title: t.settings.chatSettingsSavedToast, type: "success" });
    } catch (err) {
      onChange(prev);
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setSavingKey(null);
    }
  };

  if (loading && !settings) {
    return <SectionLoadingSkeleton variant="form" rows={2} className="max-w-2xl" />;
  }

  if (!settings) {
    return (
      <div className="max-w-2xl">
        <LoadErrorAlert
          message={error || t.common.errorGeneric}
          {...(onRetry ? { onRetry } : {})}
        />
      </div>
    );
  }

  const isSaving = savingKey !== null;

  return (
    <div className="flex max-w-2xl flex-col gap-6">
      <Card>
        <CardHeader>
          <CardTitle render={<h2 />}>{t.settings.chatPrivacyTitle}</CardTitle>
          <CardDescription>{t.settings.chatPrivacyDescription}</CardDescription>
        </CardHeader>
        <CardContent>
          <FieldSet>
            <FieldLegend variant="label" className="sr-only">
              {t.settings.chatPrivacyTitle}
            </FieldLegend>
            <FieldGroup className="gap-5">
            <Field
              orientation="horizontal"
              className="items-start justify-between gap-4"
              data-disabled={isSaving || undefined}
            >
              <FieldContent>
                <FieldLabel htmlFor="chat-setting-block-seen">
                  {t.settings.blockSeenLabel}
                </FieldLabel>
                <FieldDescription>{t.settings.blockSeenHint}</FieldDescription>
              </FieldContent>
              <Switch
                id="chat-setting-block-seen"
                checked={settings.block_seen}
                disabled={isSaving}
                onCheckedChange={(checked) => void handleToggle("block_seen", checked)}
              />
            </Field>

            <Separator />

            <Field
              orientation="horizontal"
              className="items-start justify-between gap-4"
              data-disabled={isSaving || undefined}
            >
              <FieldContent>
                <FieldLabel htmlFor="chat-setting-block-typing">
                  {t.settings.blockTypingLabel}
                </FieldLabel>
                <FieldDescription>{t.settings.blockTypingHint}</FieldDescription>
              </FieldContent>
              <Switch
                id="chat-setting-block-typing"
                checked={settings.block_typing}
                disabled={isSaving}
                onCheckedChange={(checked) => void handleToggle("block_typing", checked)}
              />
            </Field>

            <Separator />

            <Field
              orientation="horizontal"
              className="items-start justify-between gap-4"
              data-disabled={isSaving || undefined}
            >
              <FieldContent>
                <FieldLabel htmlFor="chat-setting-block-delivered">
                  {t.settings.blockDeliveredLabel}
                </FieldLabel>
                <FieldDescription>{t.settings.blockDeliveredHint}</FieldDescription>
              </FieldContent>
              <Switch
                id="chat-setting-block-delivered"
                checked={settings.block_delivered}
                disabled={isSaving}
                onCheckedChange={(checked) => void handleToggle("block_delivered", checked)}
              />
            </Field>
            </FieldGroup>
          </FieldSet>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle render={<h2 />}>{t.settings.chatBehaviorTitle}</CardTitle>
          <CardDescription>{t.settings.chatBehaviorDescription}</CardDescription>
        </CardHeader>
        <CardContent>
          <FieldSet>
            <FieldLegend variant="label" className="sr-only">
              {t.settings.chatBehaviorTitle}
            </FieldLegend>
            <FieldGroup className="gap-5">
            <Field
              orientation="horizontal"
              className="items-start justify-between gap-4"
              data-disabled={isSaving || undefined}
            >
              <FieldContent>
                <FieldLabel htmlFor="chat-setting-preserve-recalled">
                  {t.settings.preserveRecalledLabel}
                </FieldLabel>
                <FieldDescription>{t.settings.preserveRecalledHint}</FieldDescription>
              </FieldContent>
              <Switch
                id="chat-setting-preserve-recalled"
                checked={settings.preserve_recalled}
                disabled={isSaving}
                onCheckedChange={(checked) => void handleToggle("preserve_recalled", checked)}
              />
            </Field>

            <Separator />

            <Field
              orientation="horizontal"
              className="items-start justify-between gap-4"
              data-disabled={isSaving || undefined}
            >
              <FieldContent>
                <FieldLabel htmlFor="chat-setting-enter-to-send">
                  {t.settings.enterToSendLabel}
                </FieldLabel>
                <FieldDescription>{t.settings.enterToSendHint}</FieldDescription>
              </FieldContent>
              <Switch
                id="chat-setting-enter-to-send"
                checked={settings.enter_to_send}
                disabled={isSaving}
                onCheckedChange={(checked) => void handleToggle("enter_to_send", checked)}
              />
            </Field>

            <Separator />

            <Field
              orientation="horizontal"
              className="items-start justify-between gap-4"
              data-disabled={isSaving || undefined}
            >
              <FieldContent>
                <FieldLabel htmlFor="chat-setting-link-previews">
                  {t.settings.showLinkPreviewsLabel}
                </FieldLabel>
                <FieldDescription>{t.settings.showLinkPreviewsHint}</FieldDescription>
              </FieldContent>
              <Switch
                id="chat-setting-link-previews"
                checked={settings.show_link_previews}
                disabled={isSaving}
                onCheckedChange={(checked) => void handleToggle("show_link_previews", checked)}
              />
            </Field>
            </FieldGroup>
          </FieldSet>
        </CardContent>
      </Card>
    </div>
  );
}
