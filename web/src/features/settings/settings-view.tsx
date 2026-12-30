import * as React from "react";
import {
  HardDriveIcon,
  MessageSquareIcon,
  MonitorIcon,
  MoonIcon,
  PaletteIcon,
  RefreshCwIcon,
  ScrollTextIcon,
  SearchIcon,
  ShieldCheckIcon,
  SparklesIcon,
  SunIcon,
} from "lucide-react";
import { AuditLogsTable } from "@/components/audit-logs-table";
import { ListPagination } from "@/components/list-pagination";
import { LoadErrorAlert } from "@/components/load-error-alert";
import { SectionLoadingSkeleton } from "@/components/loading-state";
import { PageHeader } from "@/components/page-header";
import { PasswordInput } from "@/components/password-input";
import { SearchInput } from "@/components/search-input";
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
  FieldContent,
  FieldDescription,
  FieldError,
  FieldGroup,
  FieldLabel,
  FieldTitle,
} from "@/components/ui/field";
import { Separator } from "@/components/ui/separator";
import { Spinner } from "@/components/ui/spinner";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { toast } from "@/components/ui/toast";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { AIProvidersSection } from "@/features/settings/ai-providers-section";
import { ChatSettingsSection } from "@/features/settings/chat-settings-section";
import { StorageSettingsSection } from "@/features/settings/storage-settings-section";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import { interpolate, useI18n } from "@/i18n/context";
import {
  api,
  type AIProviderDTO,
  type AuditLogDTO,
  type ChatSettingsDTO,
  type Locale,
} from "@/lib/api";
import { matchesSearchQuery } from "@/lib/search-normalize";
import { type ThemePreference, useColorScheme } from "@/lib/theme";
import { usePageShell } from "@/lib/workspace-context";

type SettingsTab = "providers" | "chat" | "storage" | "appearance" | "security" | "audit";

const AUDIT_PAGE_SIZE = 20;

interface PasswordFieldErrors {
  currentPassword?: "currentPasswordRequired";
  newPassword?: "passwordTooShort";
}

export default function SettingsView() {
  const { locale, setLocale, t } = useI18n();
  const { preference, systemDark, setPreference } = useColorScheme();
  const { onCompositionEnd, blockImeEnter } = useImeEnterGuard();

  const [providers, setProviders] = React.useState<AIProviderDTO[]>([]);
  const [loadingProviders, setLoadingProviders] = React.useState(true);
  const [providersError, setProvidersError] = React.useState<string | null>(null);

  const [chatSettings, setChatSettings] = React.useState<ChatSettingsDTO | null>(null);
  const [loadingChat, setLoadingChat] = React.useState(true);
  const [chatError, setChatError] = React.useState<string | null>(null);
  const [activeTab, setActiveTab] = React.useState<SettingsTab>("providers");
  const [storageVisited, setStorageVisited] = React.useState(false);

  const activeTabLabel = React.useMemo(() => {
    switch (activeTab) {
      case "providers":
        return t.settings.aiProvidersTab;
      case "chat":
        return t.settings.chatTab;
      case "storage":
        return t.settings.tabs.storage;
      case "appearance":
        return t.settings.appearanceTab;
      case "security":
        return t.settings.securityTab;
      case "audit":
        return t.settings.auditTab;
    }
  }, [activeTab, t.settings]);

  usePageShell({ route: "settings", subBreadcrumb: activeTabLabel });

  const [currentPassword, setCurrentPassword] = React.useState("");
  const [newPassword, setNewPassword] = React.useState("");
  const [passwordTouched, setPasswordTouched] = React.useState<{
    currentPassword?: boolean;
    newPassword?: boolean;
  }>({});
  const [passwordErrors, setPasswordErrors] = React.useState<PasswordFieldErrors>({});
  const [updatingPassword, setUpdatingPassword] = React.useState(false);
  const currentPassRef = React.useRef<HTMLInputElement | null>(null);
  const newPassRef = React.useRef<HTMLInputElement | null>(null);
  const errorGenericRef = React.useRef(t.common.errorGeneric);
  React.useLayoutEffect(() => {
    errorGenericRef.current = t.common.errorGeneric;
  });

  const [logs, setLogs] = React.useState<AuditLogDTO[]>([]);
  const [auditQuery, setAuditQuery] = React.useState("");
  const [auditPage, setAuditPage] = React.useState(1);
  const [loadingAudit, setLoadingAudit] = React.useState(true);
  const [refreshingAudit, setRefreshingAudit] = React.useState(false);
  const [auditError, setAuditError] = React.useState<string | null>(null);

  const providersReqIdRef = React.useRef(0);
  const chatReqIdRef = React.useRef(0);
  const auditReqIdRef = React.useRef(0);

  const loadProviders = React.useCallback(async () => {
    const reqId = ++providersReqIdRef.current;
    setLoadingProviders(true);
    setProvidersError(null);
    try {
      const providerList = await api.settings.listProviders();
      if (providersReqIdRef.current !== reqId) return;
      setProviders(providerList);
    } catch (err) {
      if (providersReqIdRef.current !== reqId) return;
      setProvidersError(err instanceof Error ? err.message : errorGenericRef.current);
    } finally {
      if (providersReqIdRef.current === reqId) {
        setLoadingProviders(false);
      }
    }
  }, []);

  const loadChatSettings = React.useCallback(async () => {
    const reqId = ++chatReqIdRef.current;
    setLoadingChat(true);
    setChatError(null);
    try {
      const chatRes = await api.settings.getChatSettings();
      if (chatReqIdRef.current !== reqId) return;
      if (chatRes && typeof chatRes === "object" && "settings" in chatRes && chatRes.settings) {
        setChatSettings(chatRes.settings);
      } else {
        throw new Error(errorGenericRef.current);
      }
    } catch (err) {
      if (chatReqIdRef.current !== reqId) return;
      setChatError(err instanceof Error ? err.message : errorGenericRef.current);
    } finally {
      if (chatReqIdRef.current === reqId) {
        setLoadingChat(false);
      }
    }
  }, []);

  const loadAuditLogs = React.useCallback(
    async (opts?: { refresh?: boolean }) => {
      const reqId = ++auditReqIdRef.current;
      if (opts?.refresh) {
        setRefreshingAudit(true);
      } else {
        setLoadingAudit(true);
      }
      setAuditError(null);
      try {
        const auditList = await api.settings.listAuditLogs();
        if (auditReqIdRef.current !== reqId) return;
        setLogs(auditList);
      } catch (err) {
        if (auditReqIdRef.current !== reqId) return;
        setAuditError(err instanceof Error ? err.message : errorGenericRef.current);
      } finally {
        if (auditReqIdRef.current === reqId) {
          setLoadingAudit(false);
          setRefreshingAudit(false);
        }
      }
    },
    [],
  );

  React.useEffect(() => {
    void Promise.allSettled([loadProviders(), loadChatSettings(), loadAuditLogs()]);
    return () => {
      providersReqIdRef.current += 1;
      chatReqIdRef.current += 1;
      auditReqIdRef.current += 1;
    };
  }, [loadProviders, loadChatSettings, loadAuditLogs]);

  const handleLocaleSelect = async (next: Locale) => {
    setLocale(next);
    try {
      await api.auth.updateLocale(next);
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "warning",
      });
    }
  };

  const handlePasswordSubmit = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const nextErrors: PasswordFieldErrors = {};
    if (currentPassword.length === 0) {
      nextErrors.currentPassword = "currentPasswordRequired";
    }
    if (newPassword.length < 12) {
      nextErrors.newPassword = "passwordTooShort";
    }
    if (Object.keys(nextErrors).length > 0) {
      setPasswordTouched({ currentPassword: true, newPassword: true });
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
      setPasswordTouched({});
      toast.add({ title: t.settings.passwordUpdatedToast, type: "success" });
      void loadAuditLogs({ refresh: true });
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setUpdatingPassword(false);
    }
  };

  const deferredAuditQuery = React.useDeferredValue(auditQuery);
  const filteredLogs = React.useMemo(
    () =>
      logs.filter((entry) =>
        matchesSearchQuery(deferredAuditQuery, entry.event_type, entry.actor, entry.summary),
      ),
    [logs, deferredAuditQuery],
  );

  React.useEffect(() => {
    setAuditPage(1);
  }, [deferredAuditQuery]);

  const totalAuditPages = Math.max(1, Math.ceil(filteredLogs.length / AUDIT_PAGE_SIZE));
  const safeAuditPage = Math.min(auditPage, totalAuditPages);

  React.useEffect(() => {
    if (auditPage > totalAuditPages) {
      setAuditPage(totalAuditPages);
    }
  }, [auditPage, totalAuditPages]);

  const paginatedLogs = React.useMemo(() => {
    const start = (safeAuditPage - 1) * AUDIT_PAGE_SIZE;
    return filteredLogs.slice(start, start + AUDIT_PAGE_SIZE);
  }, [filteredLogs, safeAuditPage]);

  const systemModeLabel = systemDark ? t.nav.themeDark : t.nav.themeLight;

  return (
    <div className="flex w-full min-w-0 flex-col gap-6">
      <PageHeader
        eyebrow={t.settings.eyebrow}
        title={t.settings.title}
        subtitle={t.settings.subtitle}
      />

      <Tabs
        value={activeTab}
        onValueChange={(val) => {
          setActiveTab(val);
          if (val === "storage") {
            setStorageVisited(true);
          } else if (val === "audit") {
            void loadAuditLogs({ refresh: true });
          }
        }}
      >
        <TabsList>
          <TabsTrigger value="providers">
            <SparklesIcon data-icon="inline-start" aria-hidden="true" />
            <span>{t.settings.aiProvidersTab}</span>
          </TabsTrigger>
          <TabsTrigger value="chat">
            <MessageSquareIcon data-icon="inline-start" aria-hidden="true" />
            <span>{t.settings.chatTab}</span>
          </TabsTrigger>
          <TabsTrigger value="storage">
            <HardDriveIcon data-icon="inline-start" aria-hidden="true" />
            <span>{t.settings.tabs.storage}</span>
          </TabsTrigger>
          <TabsTrigger value="appearance">
            <PaletteIcon data-icon="inline-start" aria-hidden="true" />
            <span>{t.settings.appearanceTab}</span>
          </TabsTrigger>
          <TabsTrigger value="security">
            <ShieldCheckIcon data-icon="inline-start" aria-hidden="true" />
            <span>{t.settings.securityTab}</span>
          </TabsTrigger>
          <TabsTrigger value="audit">
            <ScrollTextIcon data-icon="inline-start" aria-hidden="true" />
            <span>{t.settings.auditTab}</span>
          </TabsTrigger>
        </TabsList>

        <TabsContent value="providers" className="pt-4">
          <AIProvidersSection
            providers={providers}
            loading={loadingProviders}
            loadError={providersError}
            onRetry={() => void loadProviders()}
            onReload={async () => {
              await loadProviders();
              void loadAuditLogs({ refresh: true });
            }}
            onCompositionEnd={onCompositionEnd}
            blockImeEnter={blockImeEnter}
          />
        </TabsContent>

        <TabsContent value="chat" className="pt-4">
          <ChatSettingsSection
            settings={chatSettings}
            loading={loadingChat}
            error={chatError}
            onRetry={() => void loadChatSettings()}
            onChange={setChatSettings}
          />
        </TabsContent>

        <TabsContent value="storage" keepMounted className="pt-4">
          {storageVisited ? <StorageSettingsSection /> : null}
        </TabsContent>

        <TabsContent value="appearance" className="pt-4">
          <div className="grid w-full gap-6 xl:grid-cols-2 xl:items-start">
            <Card>
              <CardHeader>
                <CardTitle render={<h2 />}>{t.settings.appearanceSectionTitle}</CardTitle>
                <CardDescription>{t.settings.appearanceSectionDescription}</CardDescription>
              </CardHeader>
              <CardContent>
                <FieldGroup>
                  <Field
                    orientation="horizontal"
                    className="flex-wrap items-center justify-between gap-4"
                  >
                    <FieldContent>
                      <FieldTitle id="settings-theme-label">
                        {t.settings.themeFieldLabel}
                      </FieldTitle>
                    </FieldContent>
                    <ToggleGroup<ThemePreference>
                      size="sm"
                      variant="outline"
                      spacing={0}
                      aria-labelledby="settings-theme-label"
                      value={[preference]}
                      onValueChange={(vals) => {
                        const next = vals[0];
                        if (next) {
                          setPreference(next);
                        }
                      }}
                    >
                      <ToggleGroupItem value="system">
                        <MonitorIcon data-icon="inline-start" aria-hidden="true" />
                        <span>
                          {interpolate(t.nav.themeSystemCurrent, { mode: systemModeLabel })}
                        </span>
                      </ToggleGroupItem>
                      <ToggleGroupItem value="light">
                        <SunIcon data-icon="inline-start" aria-hidden="true" />
                        <span>{t.nav.themeLight}</span>
                      </ToggleGroupItem>
                      <ToggleGroupItem value="dark">
                        <MoonIcon data-icon="inline-start" aria-hidden="true" />
                        <span>{t.nav.themeDark}</span>
                      </ToggleGroupItem>
                    </ToggleGroup>
                  </Field>
                </FieldGroup>
              </CardContent>
            </Card>

            <Card>
              <CardHeader>
                <CardTitle render={<h2 />}>{t.settings.languageFieldLabel}</CardTitle>
                <CardDescription>{t.settings.languageFieldHint}</CardDescription>
              </CardHeader>
              <CardContent>
                <FieldGroup>
                  <Field
                    orientation="horizontal"
                    className="flex-wrap items-center justify-between gap-4"
                  >
                    <FieldContent>
                      <FieldTitle id="settings-lang-label">
                        {t.common.languageLabel}
                      </FieldTitle>
                    </FieldContent>
                    <ToggleGroup<Locale>
                      size="sm"
                      variant="outline"
                      spacing={0}
                      aria-labelledby="settings-lang-label"
                      value={[locale]}
                      onValueChange={(vals) => {
                        const next = vals[0];
                        if (next) {
                          void handleLocaleSelect(next);
                        }
                      }}
                    >
                      <ToggleGroupItem value="en" lang="en">
                        {t.common.languageEn}
                      </ToggleGroupItem>
                      <ToggleGroupItem value="vi" lang="vi">
                        {t.common.languageVi}
                      </ToggleGroupItem>
                    </ToggleGroup>
                  </Field>
                </FieldGroup>
              </CardContent>
            </Card>
          </div>
        </TabsContent>

        <TabsContent value="security" className="pt-4">
          <Card>
            <CardHeader>
              <CardTitle render={<h2 />}>{t.settings.passwordSectionTitle}</CardTitle>
              <CardDescription>{t.settings.passwordSectionDescription}</CardDescription>
            </CardHeader>
            <form
              onSubmit={handlePasswordSubmit}
              noValidate
              className="flex flex-col gap-(--card-spacing)"
            >
              <CardContent>
                <FieldGroup className="grid gap-6 md:grid-cols-2">
                  <Field
                    data-invalid={passwordErrors.currentPassword ? true : undefined}
                    data-disabled={updatingPassword || undefined}
                  >
                    <FieldLabel htmlFor="sec-cur-pass">
                      {t.settings.currentPasswordField}
                    </FieldLabel>
                    <PasswordInput
                      ref={currentPassRef}
                      id="sec-cur-pass"
                      autoComplete="current-password"
                      required
                      disabled={updatingPassword}
                      value={currentPassword}
                      aria-invalid={Boolean(passwordErrors.currentPassword)}
                      aria-describedby={
                        passwordErrors.currentPassword ? "sec-cur-pass-error" : undefined
                      }
                      onCompositionEnd={onCompositionEnd}
                      onKeyDown={blockImeEnter}
                      onChange={(e) => {
                        setCurrentPassword(e.target.value);
                        setPasswordTouched((prev) =>
                          prev.currentPassword ? prev : { ...prev, currentPassword: true },
                        );
                        if (passwordErrors.currentPassword && e.target.value.length > 0) {
                          setPasswordErrors((prev) => {
                            const next = { ...prev };
                            delete next.currentPassword;
                            return next;
                          });
                        }
                      }}
                      onBlur={() => {
                        if (passwordTouched.currentPassword && currentPassword.length === 0) {
                          setPasswordErrors((prev) => ({
                            ...prev,
                            currentPassword: "currentPasswordRequired",
                          }));
                        }
                      }}
                    />
                    {passwordErrors.currentPassword ? (
                      <FieldError id="sec-cur-pass-error">
                        {t.settings.currentPasswordRequired}
                      </FieldError>
                    ) : null}
                  </Field>

                  <Field
                    data-invalid={passwordErrors.newPassword ? true : undefined}
                    data-disabled={updatingPassword || undefined}
                  >
                    <FieldLabel htmlFor="sec-new-pass">{t.settings.newPasswordField}</FieldLabel>
                    <PasswordInput
                      ref={newPassRef}
                      id="sec-new-pass"
                      autoComplete="new-password"
                      required
                      minLength={12}
                      disabled={updatingPassword}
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
                        setPasswordTouched((prev) =>
                          prev.newPassword ? prev : { ...prev, newPassword: true },
                        );
                        if (passwordErrors.newPassword && e.target.value.length >= 12) {
                          setPasswordErrors((prev) => {
                            const next = { ...prev };
                            delete next.newPassword;
                            return next;
                          });
                        }
                      }}
                      onBlur={() => {
                        if (passwordTouched.newPassword && newPassword.length > 0 && newPassword.length < 12) {
                          setPasswordErrors((prev) => ({
                            ...prev,
                            newPassword: "passwordTooShort",
                          }));
                        }
                      }}
                    />
                    <FieldDescription id="sec-new-pass-hint">
                      {t.settings.newPasswordHint}
                    </FieldDescription>
                    {passwordErrors.newPassword ? (
                      <FieldError id="sec-new-pass-error">{t.auth.passwordTooShort}</FieldError>
                    ) : null}
                  </Field>
                </FieldGroup>
              </CardContent>

              <Separator />

              <CardFooter className="justify-end">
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
          <div className="flex flex-wrap items-center justify-between gap-3">
            {logs.length > 0 ? (
              <SearchInput
                value={auditQuery}
                onValueChange={setAuditQuery}
                placeholder={t.settings.auditSearchPlaceholder}
                className="w-full sm:w-72"
              />
            ) : null}
            <Button
              type="button"
              variant="outline"
              size="sm"
              className="ms-auto"
              disabled={loadingAudit || refreshingAudit}
              onClick={() => void loadAuditLogs({ refresh: true })}
            >
              {loadingAudit || refreshingAudit ? (
                <Spinner data-icon="inline-start" />
              ) : (
                <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
              )}
              <span>{t.common.refresh}</span>
            </Button>
          </div>

          {auditError ? (
            <LoadErrorAlert message={auditError} onRetry={() => void loadAuditLogs()} />
          ) : null}

          {loadingAudit && logs.length === 0 ? (
            <SectionLoadingSkeleton variant="table" rows={4} />
          ) : auditError && logs.length === 0 ? null : logs.length === 0 ? (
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
            <>
              <AuditLogsTable
                entries={paginatedLogs}
                ariaLabel={t.settings.auditTab}
                cardVariant="default"
              />
              <ListPagination
                page={safeAuditPage}
                pageSize={AUDIT_PAGE_SIZE}
                totalItems={filteredLogs.length}
                onPageChange={setAuditPage}
              />
            </>
          )}
        </TabsContent>
      </Tabs>
    </div>
  );
}
