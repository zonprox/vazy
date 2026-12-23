import * as React from "react";
import { LoadErrorAlert } from "@/components/load-error-alert";
import {
  Accordion,
  AccordionContent,
  AccordionItem,
  AccordionTrigger,
} from "@/components/ui/accordion";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import {
  Field,
  FieldGroup,
  FieldLabel,
  FieldTitle,
} from "@/components/ui/field";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Separator } from "@/components/ui/separator";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { toast } from "@/components/ui/toast";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { useI18n } from "@/i18n/context";
import { zaloApi, type ZaloPrivacySettingsDTO } from "@/lib/api-zalo";

type BooleanPrivacyKey = Exclude<keyof ZaloPrivacySettingsDTO, "view_birthday">;

const PRESENCE_PRIVACY_KEYS: readonly BooleanPrivacyKey[] = [
  "show_online_status",
  "display_seen_status",
  "archived_chat_status",
  "enable_quick_message",
];

const DISCOVERY_PRIVACY_KEYS: readonly BooleanPrivacyKey[] = [
  "add_friend_via_phone",
  "add_friend_via_qr",
  "add_friend_via_group",
  "add_friend_via_contact",
  "quick_search_by_phone",
];

const STRANGER_PRIVACY_KEYS: readonly BooleanPrivacyKey[] = [
  "allow_message_from_stranger",
  "allow_call_from_stranger",
];

export function ZaloPrivacyTab({ accountId }: { accountId: string }) {
  const { t } = useI18n();

  const [loading, setLoading] = React.useState(true);
  const [loadError, setLoadError] = React.useState<string | null>(null);
  const [settings, setSettings] = React.useState<ZaloPrivacySettingsDTO | null>(null);
  const [saving, setSaving] = React.useState(false);

  const [activeStatus, setActiveStatus] = React.useState(true);
  const [updatingActiveStatus, setUpdatingActiveStatus] = React.useState(false);
  const [zaloLang, setZaloLang] = React.useState<"vi" | "en" | null>(null);
  const [updatingLang, setUpdatingLang] = React.useState(false);

  const birthdayItems = React.useMemo(
    () => [
      { value: "0", label: t.connections.zaloSettings.privacy.birthdayHidden },
      { value: "1", label: t.connections.zaloSettings.privacy.birthdayFull },
      { value: "2", label: t.connections.zaloSettings.privacy.birthdayDayMonth },
    ],
    [
      t.connections.zaloSettings.privacy.birthdayDayMonth,
      t.connections.zaloSettings.privacy.birthdayFull,
      t.connections.zaloSettings.privacy.birthdayHidden,
    ],
  );

  const load = React.useCallback(async () => {
    setLoading(true);
    setLoadError(null);
    try {
      const res = await zaloApi.account.getSettings(accountId);
      setSettings(res.settings);
      setActiveStatus(res.settings.show_online_status);
    } catch (err) {
      setLoadError(err instanceof Error ? err.message : t.common.errorGeneric);
    } finally {
      setLoading(false);
    }
  }, [accountId, t.common.errorGeneric]);

  React.useEffect(() => {
    void load();
  }, [load]);

  const handleToggleActiveStatus = async (checked: boolean) => {
    const prev = activeStatus;
    setActiveStatus(checked);
    setUpdatingActiveStatus(true);
    try {
      await zaloApi.account.setActiveStatus(accountId, checked);
      toast.add({ title: t.connections.accountUpdatedToast, type: "success" });
    } catch (err) {
      setActiveStatus(prev);
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setUpdatingActiveStatus(false);
    }
  };

  const handleLanguageChange = async (next: "vi" | "en") => {
    const prev = zaloLang;
    setZaloLang(next);
    setUpdatingLang(true);
    try {
      await zaloApi.account.setLanguage(accountId, next);
      toast.add({ title: t.connections.accountUpdatedToast, type: "success" });
    } catch (err) {
      setZaloLang(prev);
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setUpdatingLang(false);
    }
  };

  const handleSubmit = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (!settings) return;
    setSaving(true);
    try {
      const res = await zaloApi.account.updateSettings(accountId, settings);
      setSettings(res.settings);
      toast.add({ title: t.connections.accountUpdatedToast, type: "success" });
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setSaving(false);
    }
  };

  if (loading) {
    return (
      <div className="flex flex-col gap-4">
        <Skeleton className="h-28 w-full rounded-3xl" />
        <Skeleton className="h-80 w-full rounded-3xl" />
      </div>
    );
  }

  if (loadError || !settings) {
    return (
      <LoadErrorAlert message={loadError ?? t.common.errorGeneric} onRetry={() => void load()} />
    );
  }

  const labelByKey: Record<BooleanPrivacyKey, string> = {
    show_online_status: t.connections.zaloSettings.privacy.showOnlineStatus,
    display_seen_status: t.connections.zaloSettings.privacy.displaySeenStatus,
    add_friend_via_phone: t.connections.zaloSettings.privacy.addFriendViaPhone,
    add_friend_via_qr: t.connections.zaloSettings.privacy.addFriendViaQr,
    add_friend_via_group: t.connections.zaloSettings.privacy.addFriendViaGroup,
    add_friend_via_contact: t.connections.zaloSettings.privacy.addFriendViaContact,
    allow_message_from_stranger: t.connections.zaloSettings.privacy.allowMessageFromStranger,
    allow_call_from_stranger: t.connections.zaloSettings.privacy.allowCallFromStranger,
    quick_search_by_phone: t.connections.zaloSettings.privacy.quickSearchByPhone,
    archived_chat_status: t.connections.zaloSettings.privacy.archivedChatStatus,
    enable_quick_message: t.connections.zaloSettings.privacy.enableQuickMessage,
  };

  const renderSwitchList = (keys: readonly BooleanPrivacyKey[]) => (
    <FieldGroup className="gap-4">
      {keys.map((key) => {
        const controlId = `zalo-privacy-${key}`;
        return (
          <Field
            key={key}
            orientation="horizontal"
            className="items-center justify-between gap-4"
          >
            <FieldLabel htmlFor={controlId}>{labelByKey[key]}</FieldLabel>
            <Switch
              id={controlId}
              checked={settings[key]}
              onCheckedChange={(checked) =>
                setSettings((prev) => (prev ? { ...prev, [key]: checked } : prev))
              }
            />
          </Field>
        );
      })}
    </FieldGroup>
  );

  return (
    <div className="flex flex-col gap-6">
      <Card variant="surface" size="sm">
        <CardHeader>
          <CardTitle render={<h3 />} className="text-sm">
            {t.connections.zaloSettings.privacy.groupPresence}
          </CardTitle>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          <Field orientation="horizontal" className="items-center justify-between">
            <FieldLabel htmlFor="zalo-active-status">
              {t.connections.zaloSettings.privacy.activeStatusLabel}
            </FieldLabel>
            <Switch
              id="zalo-active-status"
              checked={activeStatus}
              disabled={updatingActiveStatus}
              onCheckedChange={(checked) => void handleToggleActiveStatus(checked)}
            />
          </Field>

          <Separator />

          <Field orientation="horizontal" className="items-center justify-between gap-4">
            <FieldTitle id="zalo-app-lang-label">
              {t.connections.zaloSettings.privacy.zaloLangLabel}
            </FieldTitle>
            <ToggleGroup
              size="sm"
              variant="outline"
              spacing={0}
              aria-labelledby="zalo-app-lang-label"
              disabled={updatingLang}
              value={zaloLang ? [zaloLang] : []}
              onValueChange={(vals) => {
                const next = vals[0];
                if (next === "vi" || next === "en") {
                  void handleLanguageChange(next);
                }
              }}
            >
              <ToggleGroupItem value="vi">Tiếng Việt</ToggleGroupItem>
              <ToggleGroupItem value="en">English</ToggleGroupItem>
            </ToggleGroup>
          </Field>
        </CardContent>
      </Card>

      <form onSubmit={(e) => void handleSubmit(e)} className="flex flex-col gap-5">
        <FieldGroup>
          <Field>
            <FieldLabel htmlFor="zalo-privacy-birthday">
              {t.connections.zaloSettings.privacy.viewBirthday}
            </FieldLabel>
            <Select
              items={birthdayItems}
              value={String(settings.view_birthday)}
              onValueChange={(val) => {
                if (val !== null) {
                  setSettings((prev) =>
                    prev ? { ...prev, view_birthday: Number(val) } : prev,
                  );
                }
              }}
            >
              <SelectTrigger id="zalo-privacy-birthday" className="w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  {birthdayItems.map((item) => (
                    <SelectItem key={item.value} value={item.value}>
                      {item.label}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
          </Field>
        </FieldGroup>

        <Accordion multiple defaultValue={["presence", "discovery", "strangers"]}>
          <AccordionItem value="presence">
            <AccordionTrigger>
              {t.connections.zaloSettings.privacy.groupPresence}
            </AccordionTrigger>
            <AccordionContent>{renderSwitchList(PRESENCE_PRIVACY_KEYS)}</AccordionContent>
          </AccordionItem>

          <AccordionItem value="discovery">
            <AccordionTrigger>
              {t.connections.zaloSettings.privacy.groupDiscovery}
            </AccordionTrigger>
            <AccordionContent>{renderSwitchList(DISCOVERY_PRIVACY_KEYS)}</AccordionContent>
          </AccordionItem>

          <AccordionItem value="strangers">
            <AccordionTrigger>
              {t.connections.zaloSettings.privacy.groupStrangers}
            </AccordionTrigger>
            <AccordionContent>{renderSwitchList(STRANGER_PRIVACY_KEYS)}</AccordionContent>
          </AccordionItem>
        </Accordion>

        <div className="flex justify-end">
          <Button type="submit" variant="brand" size="sm" disabled={saving}>
            {saving ? <Spinner data-icon="inline-start" /> : null}
            <span>{t.common.save}</span>
          </Button>
        </div>
      </form>
    </div>
  );
}
