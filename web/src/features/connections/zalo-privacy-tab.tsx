import * as React from "react";
import { LoadErrorAlert } from "@/components/load-error-alert";
import { SectionLoadingSkeleton } from "@/components/loading-state";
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
  FieldContent,
  FieldDescription,
  FieldGroup,
  FieldLabel,
  FieldLegend,
  FieldSet,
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
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { toast } from "@/components/ui/toast";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { useI18n } from "@/i18n/context";
import { zaloApi, type ZaloPrivacySettingsDTO } from "@/lib/api-zalo";

type BooleanPrivacyKey = Exclude<
  keyof ZaloPrivacySettingsDTO,
  "view_birthday" | "show_online_status"
>;

const PRESENCE_PRIVACY_KEYS: readonly BooleanPrivacyKey[] = [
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
  const accountIdRef = React.useRef(accountId);
  React.useLayoutEffect(() => {
    accountIdRef.current = accountId;
  });

  const [loading, setLoading] = React.useState(true);
  const [loadError, setLoadError] = React.useState<string | null>(null);
  const [settings, setSettings] = React.useState<ZaloPrivacySettingsDTO | null>(null);
  const [saving, setSaving] = React.useState(false);

  const [activeStatus, setActiveStatus] = React.useState(true);
  const [updatingActiveStatus, setUpdatingActiveStatus] = React.useState(false);
  const [zaloLang, setZaloLang] = React.useState<"vi" | "en" | null>(null);
  const [updatingLang, setUpdatingLang] = React.useState(false);
  const reqIdRef = React.useRef(0);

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
    const reqId = ++reqIdRef.current;
    setLoading(true);
    setLoadError(null);
    try {
      const res = await zaloApi.account.getSettings(accountId);
      if (reqIdRef.current !== reqId) return;
      setSettings(res.settings);
      setActiveStatus(res.settings.show_online_status);
    } catch (err) {
      if (reqIdRef.current !== reqId) return;
      setLoadError(err instanceof Error ? err.message : t.common.errorGeneric);
    } finally {
      if (reqIdRef.current === reqId) {
        setLoading(false);
      }
    }
  }, [accountId, t.common.errorGeneric]);

  React.useEffect(() => {
    setZaloLang(null);
    void load();
    return () => {
      reqIdRef.current += 1;
    };
  }, [load]);

  const handleToggleActiveStatus = async (checked: boolean) => {
    if (saving || updatingActiveStatus) return;
    const targetAccountId = accountId;
    const prev = activeStatus;
    const prevShowOnline = settings?.show_online_status;
    setActiveStatus(checked);
    setSettings((curr) => (curr ? { ...curr, show_online_status: checked } : curr));
    setUpdatingActiveStatus(true);
    try {
      await zaloApi.account.setActiveStatus(targetAccountId, checked);
      if (accountIdRef.current !== targetAccountId) return;
      toast.add({ title: t.connections.accountUpdatedToast, type: "success" });
    } catch (err) {
      if (accountIdRef.current !== targetAccountId) return;
      setActiveStatus(prev);
      if (prevShowOnline !== undefined) {
        setSettings((curr) => (curr ? { ...curr, show_online_status: prevShowOnline } : curr));
      }
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      if (accountIdRef.current === targetAccountId) {
        setUpdatingActiveStatus(false);
      }
    }
  };

  const handleLanguageChange = async (next: "vi" | "en") => {
    if (updatingLang) return;
    const targetAccountId = accountId;
    const prev = zaloLang;
    setZaloLang(next);
    setUpdatingLang(true);
    try {
      await zaloApi.account.setLanguage(targetAccountId, next);
      if (accountIdRef.current !== targetAccountId) return;
      toast.add({ title: t.connections.accountUpdatedToast, type: "success" });
    } catch (err) {
      if (accountIdRef.current !== targetAccountId) return;
      setZaloLang(prev);
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      if (accountIdRef.current === targetAccountId) {
        setUpdatingLang(false);
      }
    }
  };

  const handleSubmit = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (!settings || saving || updatingActiveStatus) return;
    const targetAccountId = accountId;
    setSaving(true);
    try {
      const res = await zaloApi.account.updateSettings(targetAccountId, settings);
      if (accountIdRef.current !== targetAccountId) return;
      setSettings(res.settings);
      setActiveStatus(res.settings.show_online_status);
      toast.add({ title: t.connections.accountUpdatedToast, type: "success" });
    } catch (err) {
      if (accountIdRef.current !== targetAccountId) return;
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      if (accountIdRef.current === targetAccountId) {
        setSaving(false);
      }
    }
  };

  if (loading) {
    return <SectionLoadingSkeleton variant="form" rows={3} />;
  }

  if (loadError || !settings) {
    return (
      <LoadErrorAlert message={loadError ?? t.common.errorGeneric} onRetry={() => void load()} />
    );
  }

  const labelByKey: Record<BooleanPrivacyKey, string> = {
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

  const renderSwitchList = (keys: readonly BooleanPrivacyKey[], legend: string) => (
    <FieldSet>
      <FieldLegend className="sr-only">{legend}</FieldLegend>
      <FieldGroup className="gap-4">
        {keys.map((key) => {
          const controlId = `zalo-privacy-${key}`;
          return (
            <Field
              key={key}
              orientation="horizontal"
              data-disabled={saving || undefined}
              className="items-center justify-between gap-4"
            >
              <FieldLabel htmlFor={controlId}>{labelByKey[key]}</FieldLabel>
              <Switch
                id={controlId}
                disabled={saving}
                checked={settings[key]}
                onCheckedChange={(checked) => {
                  setSettings((prev) => (prev ? { ...prev, [key]: checked } : prev));
                }}
              />
            </Field>
          );
        })}
      </FieldGroup>
    </FieldSet>
  );

  return (
    <div className="flex flex-col gap-6">
      <Card variant="surface" size="sm">
        <CardHeader>
          <CardTitle render={<h3 />} className="text-sm">
            {t.connections.zaloSettings.privacy.quickControlsTitle}
          </CardTitle>
        </CardHeader>
        <CardContent>
          <FieldGroup className="gap-4">
            <Field
              orientation="horizontal"
              data-disabled={updatingActiveStatus || saving || undefined}
              className="items-center justify-between"
            >
              <FieldLabel htmlFor="zalo-active-status">
                {t.connections.zaloSettings.privacy.activeStatusLabel}
              </FieldLabel>
              <Switch
                id="zalo-active-status"
                checked={activeStatus}
                disabled={updatingActiveStatus || saving}
                onCheckedChange={(checked) => void handleToggleActiveStatus(checked)}
              />
            </Field>

            <Separator />

            <Field
              orientation="horizontal"
              data-disabled={updatingLang || undefined}
              className="items-start justify-between gap-4"
            >
              <FieldContent>
                <FieldTitle id="zalo-app-lang-label">
                  {t.connections.zaloSettings.privacy.zaloLangLabel}
                </FieldTitle>
                <FieldDescription>{t.connections.zaloSettings.languageHint}</FieldDescription>
              </FieldContent>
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
                <ToggleGroupItem value="vi" lang="vi">
                  {t.common.languageVi}
                </ToggleGroupItem>
                <ToggleGroupItem value="en" lang="en">
                  {t.common.languageEn}
                </ToggleGroupItem>
              </ToggleGroup>
            </Field>
          </FieldGroup>
        </CardContent>
      </Card>

      <form
        onSubmit={(e) => void handleSubmit(e)}
        noValidate
        className="flex flex-col gap-5"
      >
        <FieldGroup>
          <Field data-disabled={saving || undefined}>
            <FieldLabel htmlFor="zalo-privacy-birthday">
              {t.connections.zaloSettings.privacy.viewBirthday}
            </FieldLabel>
            <Select
              items={birthdayItems}
              disabled={saving}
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
            <AccordionContent>
              {renderSwitchList(
                PRESENCE_PRIVACY_KEYS,
                t.connections.zaloSettings.privacy.groupPresence,
              )}
            </AccordionContent>
          </AccordionItem>

          <AccordionItem value="discovery">
            <AccordionTrigger>
              {t.connections.zaloSettings.privacy.groupDiscovery}
            </AccordionTrigger>
            <AccordionContent>
              {renderSwitchList(
                DISCOVERY_PRIVACY_KEYS,
                t.connections.zaloSettings.privacy.groupDiscovery,
              )}
            </AccordionContent>
          </AccordionItem>

          <AccordionItem value="strangers">
            <AccordionTrigger>
              {t.connections.zaloSettings.privacy.groupStrangers}
            </AccordionTrigger>
            <AccordionContent>
              {renderSwitchList(
                STRANGER_PRIVACY_KEYS,
                t.connections.zaloSettings.privacy.groupStrangers,
              )}
            </AccordionContent>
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
