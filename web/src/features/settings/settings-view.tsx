import * as React from "react";
import {
  CopyIcon,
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
import { useCopyToClipboard } from "@/components/copy-button";
import { ListPagination } from "@/components/list-pagination";
import { LoadErrorAlert } from "@/components/load-error-alert";
import { SectionLoadingSkeleton } from "@/components/loading-state";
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
  ContextMenu,
  ContextMenuContent,
  ContextMenuGroup,
  ContextMenuItem,
  ContextMenuLabel,
  ContextMenuSeparator,
  ContextMenuTrigger,
} from "@/components/ui/context-menu";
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
import { formatDateTime, toIsoDateTime } from "@/i18n/formatters";
import {
  api,
  type AIProviderDTO,
  type AuditLogDTO,
  type ChatSettingsDTO,
  type Locale,
} from "@/lib/api";
import { matchesSearchQuery } from "@/lib/search-normalize";
import { type ThemePreference, useColorScheme } from "@/lib/theme";

const AUDIT_PAGE_SIZE = 20;

interface PasswordFieldErrors {
  currentPassword?: string;
  newPassword?: string;
}

export default function SettingsView() {
  const { locale, setLocale, t } = useI18n();
  const { copy } = useCopyToClipboard();
  const { preference, systemDark, setPreference } = useColorScheme();
  const { onCompositionEnd, blockImeEnter } = useImeEnterGuard();

  const [providers, setProviders] = React.useState<AIProviderDTO[]>([]);
  const [loadingProviders, setLoadingProviders] = React.useState(true);
  const [providersError, setProvidersError] = React.useState<string | null>(null);

  const [chatSettings, setChatSettings] = React.useState<ChatSettingsDTO | null>(null);
  const [loadingChat, setLoadingChat] = React.useState(true);
  const [chatError, setChatError] = React.useState<string | null>(null);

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
      nextErrors.currentPassword = t.settings.currentPasswordRequired;
    }
    if (newPassword.length < 12) {
      nextErrors.newPassword = t.auth.passwordTooShort;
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
        defaultValue="providers"
        onValueChange={(val) => {
          if (val === "audit") {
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
          <StorageSettingsSection />
        </TabsContent>

        <TabsContent value="appearance" className="pt-4">
          <Card className="max-w-2xl">
            <CardHeader>
              <CardTitle render={<h2 />}>{t.settings.appearanceSectionTitle}</CardTitle>
              <CardDescription>{t.settings.appearanceSectionDescription}</CardDescription>
            </CardHeader>
            <CardContent>
              <FieldGroup className="gap-6">
                <Field
                  orientation="horizontal"
                  className="flex-wrap items-start justify-between gap-4"
                >
                  <FieldContent>
                    <FieldTitle id="settings-theme-label">{t.settings.themeFieldLabel}</FieldTitle>
                  </FieldContent>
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

                <Separator />

                <Field
                  orientation="horizontal"
                  className="flex-wrap items-start justify-between gap-4"
                >
                  <FieldContent>
                    <FieldTitle id="settings-lang-label">{t.settings.languageFieldLabel}</FieldTitle>
                    <FieldDescription>{t.settings.languageFieldHint}</FieldDescription>
                  </FieldContent>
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
        </TabsContent>

        <TabsContent value="security" className="pt-4">
          <Card className="max-w-2xl">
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
                <FieldGroup>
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
                            currentPassword: t.settings.currentPasswordRequired,
                          }));
                        }
                      }}
                    />
                    {passwordErrors.currentPassword ? (
                      <FieldError id="sec-cur-pass-error">
                        {passwordErrors.currentPassword}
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
          <div className="flex flex-wrap items-center gap-2">
            {logs.length > 0 ? (
              <SearchInput
                value={auditQuery}
                onValueChange={setAuditQuery}
                placeholder={t.settings.auditSearchPlaceholder}
                className="w-full sm:max-w-sm"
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
              <Card padding="none">
                <Table aria-label={t.settings.auditTab} className="density-compact">
                  <TableHeader>
                    <TableRow>
                      <TableHead>{t.settings.auditColTime}</TableHead>
                      <TableHead>{t.settings.auditColEvent}</TableHead>
                      <TableHead>{t.settings.auditColActor}</TableHead>
                      <TableHead>{t.settings.auditColSummary}</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {paginatedLogs.map((entry) => (
                      <ContextMenu key={entry.id}>
                        <ContextMenuTrigger className="select-text" render={<TableRow />}>
                          <TableCell className="whitespace-nowrap tabular-nums">
                            <time dateTime={toIsoDateTime(entry.created_at)}>
                              {formatDateTime(entry.created_at, locale)}
                            </time>
                          </TableCell>
                          <TableCell>
                            <Badge variant="outline" className="font-mono">
                              {entry.event_type}
                            </Badge>
                          </TableCell>
                          <TableCell>{entry.actor}</TableCell>
                          <TableCell>{entry.summary}</TableCell>
                        </ContextMenuTrigger>
                        <ContextMenuContent className="min-w-48">
                          <ContextMenuGroup>
                            <ContextMenuLabel className="truncate font-mono">
                              {entry.event_type}
                            </ContextMenuLabel>
                          </ContextMenuGroup>
                          <ContextMenuSeparator />
                          <ContextMenuGroup>
                            <ContextMenuItem
                              onClick={() =>
                                void copy(
                                  `${entry.event_type} · ${entry.actor}: ${entry.summary}`,
                                )
                              }
                            >
                              <CopyIcon aria-hidden="true" />
                              <span>{t.common.copy}</span>
                            </ContextMenuItem>
                          </ContextMenuGroup>
                        </ContextMenuContent>
                      </ContextMenu>
                    ))}
                  </TableBody>
                </Table>
              </Card>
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
