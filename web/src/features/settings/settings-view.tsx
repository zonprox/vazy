import * as React from "react";
import {
  MonitorIcon,
  MoonIcon,
  RefreshCwIcon,
  ScrollTextIcon,
  SearchIcon,
  ShieldCheckIcon,
  SunIcon,
} from "lucide-react";
import { LoadErrorAlert } from "@/components/load-error-alert";
import { PageHeader } from "@/components/page-header";
import { PasswordInput } from "@/components/password-input";
import { SearchInput } from "@/components/search-input";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import {
  Empty,
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import {
  Field,
  FieldDescription,
  FieldError,
  FieldGroup,
  FieldLabel,
  FieldTitle,
} from "@/components/ui/field";
import { Separator } from "@/components/ui/separator";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { toast } from "@/components/ui/toast";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { AIProvidersSection } from "@/features/settings/ai-providers-section";
import { ChatSettingsSection } from "@/features/settings/chat-settings-section";
import { StorageSettingsSection } from "@/features/settings/storage-settings-section";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import { interpolate, useI18n } from "@/i18n/context";
import { formatDateTime } from "@/i18n/formatters";
import {
  api,
  type AIProviderDTO,
  type AuditLogDTO,
  type ChatSettingsDTO,
  type Locale,
} from "@/lib/api";
import { type ThemePreference, useColorScheme } from "@/lib/theme";

interface PasswordFieldErrors {
  currentPassword?: string;
  newPassword?: string;
}

export default function SettingsView() {
  const { locale, setLocale, t } = useI18n();
  const { preference, systemDark, setPreference } = useColorScheme();
  const { onCompositionEnd, isImeComposing } = useImeEnterGuard();
  const blockImeEnter = (e: React.KeyboardEvent<HTMLInputElement>) => {
    if (e.key === "Enter" && isImeComposing(e)) {
      e.preventDefault();
    }
  };

  const [providers, setProviders] = React.useState<AIProviderDTO[]>([]);
  const [chatSettings, setChatSettings] = React.useState<ChatSettingsDTO | null>(null);

  const [currentPassword, setCurrentPassword] = React.useState("");
  const [newPassword, setNewPassword] = React.useState("");
  const [passwordErrors, setPasswordErrors] = React.useState<PasswordFieldErrors>({});
  const [updatingPassword, setUpdatingPassword] = React.useState(false);
  const currentPassRef = React.useRef<HTMLInputElement | null>(null);
  const newPassRef = React.useRef<HTMLInputElement | null>(null);

  const [logs, setLogs] = React.useState<AuditLogDTO[]>([]);
  const [auditQuery, setAuditQuery] = React.useState("");
  const [loadingAll, setLoadingAll] = React.useState(true);
  const [loadError, setLoadError] = React.useState<string | null>(null);

  const loadAll = React.useCallback(async () => {
    setLoadingAll(true);
    setLoadError(null);
    try {
      const [providerList, auditList, chatRes] = await Promise.all([
        api.settings.listProviders(),
        api.settings.listAuditLogs(),
        api.settings.getChatSettings(),
      ]);
      setProviders(providerList);
      setLogs(auditList);
      if (chatRes && typeof chatRes === "object" && "settings" in chatRes && chatRes.settings) {
        setChatSettings(chatRes.settings);
      }
    } catch (err) {
      setLoadError(err instanceof Error ? err.message : t.common.errorGeneric);
    } finally {
      setLoadingAll(false);
    }
  }, [t.common.errorGeneric]);

  React.useEffect(() => {
    void loadAll();
  }, [loadAll]);

  const handleLocaleSelect = async (next: Locale) => {
    setLocale(next);
    try {
      await api.auth.updateLocale(next);
    } catch {
      // Preference still stored locally
    }
  };

  const handlePasswordSubmit = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const nextErrors: PasswordFieldErrors = {};
    if (currentPassword.length === 0) {
      nextErrors.currentPassword = t.settings.currentPasswordRequired;
    }
    if (newPassword.length < 12) {
      nextErrors.newPassword = t.auth.passwordTooShort;
    }
    if (Object.keys(nextErrors).length > 0) {
      setPasswordErrors(nextErrors);
      if (nextErrors.currentPassword) currentPassRef.current?.focus();
      else if (nextErrors.newPassword) newPassRef.current?.focus();
      return;
    }
    setPasswordErrors({});
    setUpdatingPassword(true);
    try {
      await api.auth.changePassword(currentPassword, newPassword);
      setCurrentPassword("");
      setNewPassword("");
      toast.add({ title: t.settings.passwordUpdatedToast, type: "success" });
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setUpdatingPassword(false);
    }
  };

  const filteredLogs = React.useMemo(() => {
    const q = auditQuery.trim().toLowerCase();
    if (!q) return logs;
    return logs.filter(
      (entry) =>
        entry.event_type.toLowerCase().includes(q) ||
        entry.actor.toLowerCase().includes(q) ||
        entry.summary.toLowerCase().includes(q),
    );
  }, [logs, auditQuery]);

  const systemModeLabel = systemDark ? t.nav.themeDark : t.nav.themeLight;

  return (
    <div className="flex flex-col gap-6">
      <PageHeader
        eyebrow={t.settings.eyebrow}
        title={t.settings.title}
        subtitle={t.settings.subtitle}
      />

      {loadError ? (
        <LoadErrorAlert message={loadError} onRetry={() => void loadAll()} />
      ) : null}

      <Tabs defaultValue="providers">
        <TabsList className="flex-wrap rounded-2xl group-data-horizontal/tabs:h-auto lg:flex-nowrap lg:rounded-full lg:group-data-horizontal/tabs:h-9">
          <TabsTrigger value="providers" className="flex-none lg:flex-1">{t.settings.aiProvidersTab}</TabsTrigger>
          <TabsTrigger value="chat" className="flex-none lg:flex-1">{t.settings.chatTab}</TabsTrigger>
          <TabsTrigger value="storage" className="flex-none lg:flex-1">{t.settings.tabs.storage}</TabsTrigger>
          <TabsTrigger value="appearance" className="flex-none lg:flex-1">{t.settings.appearanceTab}</TabsTrigger>
          <TabsTrigger value="security" className="flex-none lg:flex-1">{t.settings.securityTab}</TabsTrigger>
          <TabsTrigger value="audit" className="flex-none lg:flex-1">{t.settings.auditTab}</TabsTrigger>
        </TabsList>

        <TabsContent value="providers" className="pt-4">
          <AIProvidersSection
            providers={providers}
            loading={loadingAll}
            onReload={loadAll}
            onCompositionEnd={onCompositionEnd}
            blockImeEnter={blockImeEnter}
          />
        </TabsContent>

        <TabsContent value="chat" className="pt-4">
          <ChatSettingsSection
            settings={chatSettings}
            loading={loadingAll}
            onChange={setChatSettings}
          />
        </TabsContent>

        <TabsContent value="storage" className="pt-4">
          <StorageSettingsSection />
        </TabsContent>

        <TabsContent value="appearance" className="pt-4">
          <Card className="max-w-lg">
            <CardHeader>
              <CardTitle>{t.settings.appearanceSectionTitle}</CardTitle>
              <CardDescription>{t.settings.appearanceSectionDescription}</CardDescription>
            </CardHeader>
            <CardContent>
              <FieldGroup className="gap-6">
                <Field>
                  <FieldTitle id="settings-theme-label">{t.settings.themeFieldLabel}</FieldTitle>
                  <ToggleGroup
                    size="sm"
                    variant="outline"
                    spacing={0}
                    aria-labelledby="settings-theme-label"
                    value={[preference]}
                    onValueChange={(vals) => {
                      const next = vals[0] as ThemePreference | undefined;
                      if (next === "system" || next === "light" || next === "dark") {
                        setPreference(next);
                      }
                    }}
                  >
                    <ToggleGroupItem value="system">
                      <MonitorIcon aria-hidden="true" />
                      <span>
                        {interpolate(t.nav.themeSystemCurrent, { mode: systemModeLabel })}
                      </span>
                    </ToggleGroupItem>
                    <ToggleGroupItem value="light">
                      <SunIcon aria-hidden="true" />
                      <span>{t.nav.themeLight}</span>
                    </ToggleGroupItem>
                    <ToggleGroupItem value="dark">
                      <MoonIcon aria-hidden="true" />
                      <span>{t.nav.themeDark}</span>
                    </ToggleGroupItem>
                  </ToggleGroup>
                </Field>

                <Separator />

                <Field orientation="horizontal" className="items-center justify-between">
                  <FieldTitle id="settings-lang-label">{t.settings.languageFieldLabel}</FieldTitle>
                  <ToggleGroup
                    size="sm"
                    variant="outline"
                    spacing={0}
                    aria-labelledby="settings-lang-label"
                    value={[locale]}
                    onValueChange={(vals) => {
                      const next = vals[0];
                      if (next === "en" || next === "vi") {
                        void handleLocaleSelect(next);
                      }
                    }}
                  >
                    <ToggleGroupItem value="en">English</ToggleGroupItem>
                    <ToggleGroupItem value="vi">Tiếng Việt</ToggleGroupItem>
                  </ToggleGroup>
                </Field>
              </FieldGroup>
            </CardContent>
          </Card>
        </TabsContent>

        <TabsContent value="security" className="pt-4">
          <Card className="max-w-lg">
            <CardHeader>
              <CardTitle>{t.settings.passwordSectionTitle}</CardTitle>
              <CardDescription>{t.settings.passwordSectionDescription}</CardDescription>
            </CardHeader>
            <form
              onSubmit={handlePasswordSubmit}
              noValidate
              className="flex flex-col gap-(--card-spacing)"
            >
              <CardContent>
                <FieldGroup>
                  <Field data-invalid={passwordErrors.currentPassword ? true : undefined}>
                    <FieldLabel htmlFor="sec-cur-pass">
                      {t.settings.currentPasswordField}
                    </FieldLabel>
                    <PasswordInput
                      ref={currentPassRef}
                      id="sec-cur-pass"
                      autoComplete="current-password"
                      required
                      value={currentPassword}
                      aria-invalid={Boolean(passwordErrors.currentPassword)}
                      aria-describedby={
                        passwordErrors.currentPassword ? "sec-cur-pass-error" : undefined
                      }
                      onCompositionEnd={onCompositionEnd}
                      onKeyDown={blockImeEnter}
                      onChange={(e) => {
                        setCurrentPassword(e.target.value);
                        if (passwordErrors.currentPassword && e.target.value.length > 0) {
                          setPasswordErrors((prev) => {
                            const next = { ...prev };
                            delete next.currentPassword;
                            return next;
                          });
                        }
                      }}
                    />
                    {passwordErrors.currentPassword ? (
                      <FieldError id="sec-cur-pass-error">
                        {passwordErrors.currentPassword}
                      </FieldError>
                    ) : null}
                  </Field>

                  <Field data-invalid={passwordErrors.newPassword ? true : undefined}>
                    <FieldLabel htmlFor="sec-new-pass">{t.settings.newPasswordField}</FieldLabel>
                    <PasswordInput
                      ref={newPassRef}
                      id="sec-new-pass"
                      autoComplete="new-password"
                      required
                      minLength={12}
                      value={newPassword}
                      aria-invalid={Boolean(passwordErrors.newPassword)}
                      aria-describedby={[
                        "sec-new-pass-hint",
                        passwordErrors.newPassword ? "sec-new-pass-error" : null,
                      ]
                        .filter(Boolean)
                        .join(" ")}
                      onCompositionEnd={onCompositionEnd}
                      onKeyDown={blockImeEnter}
                      onChange={(e) => {
                        setNewPassword(e.target.value);
                        if (passwordErrors.newPassword && e.target.value.length >= 12) {
                          setPasswordErrors((prev) => {
                            const next = { ...prev };
                            delete next.newPassword;
                            return next;
                          });
                        }
                      }}
                      onBlur={() => {
                        if (newPassword.length > 0 && newPassword.length < 12) {
                          setPasswordErrors((prev) => ({
                            ...prev,
                            newPassword: t.auth.passwordTooShort,
                          }));
                        }
                      }}
                    />
                    <FieldDescription id="sec-new-pass-hint">
                      {t.settings.newPasswordHint}
                    </FieldDescription>
                    {passwordErrors.newPassword ? (
                      <FieldError id="sec-new-pass-error">{passwordErrors.newPassword}</FieldError>
                    ) : null}
                  </Field>
                </FieldGroup>
              </CardContent>

              <Separator />

              <CardFooter>
                <Button type="submit" variant="brand" disabled={updatingPassword}>
                  {updatingPassword ? (
                    <Spinner data-icon="inline-start" />
                  ) : (
                    <ShieldCheckIcon data-icon="inline-start" aria-hidden="true" />
                  )}
                  <span>{t.settings.updatePasswordAction}</span>
                </Button>
              </CardFooter>
            </form>
          </Card>
        </TabsContent>

        <TabsContent value="audit" className="flex flex-col gap-4 pt-4">
          <div className="flex flex-wrap items-center justify-between gap-2">
            {logs.length > 0 ? (
              <SearchInput
                value={auditQuery}
                onValueChange={setAuditQuery}
                placeholder={t.settings.auditSearchPlaceholder}
                className="w-full sm:max-w-sm"
              />
            ) : (
              <span />
            )}
            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={loadingAll}
              onClick={() => void loadAll()}
            >
              {loadingAll ? (
                <Spinner data-icon="inline-start" />
              ) : (
                <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
              )}
              <span>{t.common.refresh}</span>
            </Button>
          </div>

          {loadingAll && logs.length === 0 ? (
            <Card role="status" aria-label={t.common.loading}>
              <CardContent className="flex flex-col gap-3">
                {[0, 1, 2, 3].map((idx) => (
                  <Skeleton key={idx} className="h-9 w-full rounded-xl" />
                ))}
              </CardContent>
            </Card>
          ) : logs.length === 0 && !loadError ? (
            <Empty>
              <EmptyHeader>
                <EmptyMedia variant="icon">
                  <ScrollTextIcon aria-hidden="true" />
                </EmptyMedia>
                <EmptyTitle>{t.settings.noAuditLogsTitle}</EmptyTitle>
                <EmptyDescription>{t.settings.noAuditLogsDescription}</EmptyDescription>
              </EmptyHeader>
            </Empty>
          ) : filteredLogs.length === 0 ? (
            <Empty>
              <EmptyHeader>
                <EmptyMedia variant="icon">
                  <SearchIcon aria-hidden="true" />
                </EmptyMedia>
                <EmptyTitle>{t.settings.noAuditMatchesTitle}</EmptyTitle>
                <EmptyDescription>{t.settings.noAuditMatchesDescription}</EmptyDescription>
              </EmptyHeader>
              <EmptyContent>
                <Button type="button" variant="outline" size="sm" onClick={() => setAuditQuery("")}>
                  {t.common.clearFilters}
                </Button>
              </EmptyContent>
            </Empty>
          ) : (
            <Card className="overflow-hidden py-0">
              <Table className="density-compact">
                <TableHeader>
                  <TableRow>
                    <TableHead>{t.settings.auditColTime}</TableHead>
                    <TableHead>{t.settings.auditColEvent}</TableHead>
                    <TableHead>{t.settings.auditColActor}</TableHead>
                    <TableHead>{t.settings.auditColSummary}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {filteredLogs.map((entry) => (
                    <TableRow key={entry.id}>
                      <TableCell className="whitespace-nowrap tabular-nums">
                        {formatDateTime(entry.created_at, locale)}
                      </TableCell>
                      <TableCell>
                        <Badge variant="outline" className="font-mono">
                          {entry.event_type}
                        </Badge>
                      </TableCell>
                      <TableCell>{entry.actor}</TableCell>
                      <TableCell>{entry.summary}</TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </Card>
          )}
        </TabsContent>
      </Tabs>
    </div>
  );
}
