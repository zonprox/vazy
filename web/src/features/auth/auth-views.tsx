import * as React from "react";
import { RefreshCwIcon, ShieldAlertIcon, ShieldCheckIcon } from "lucide-react";
import { AuthShell } from "@/components/auth-shell";
import { BRAND_CREDIT_URL, BrandCredit } from "@/components/brand-credit";
import { PasswordInput } from "@/components/password-input";
import { TurnstileWidget } from "@/components/turnstile-widget";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardFooter } from "@/components/ui/card";
import {
  Field,
  FieldDescription,
  FieldError,
  FieldGroup,
  FieldLabel,
  FieldTitle,
} from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Spinner } from "@/components/ui/spinner";
import { toast } from "@/components/ui/toast";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { VazyMark } from "@/components/vazy-brand";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import { interpolate, useI18n } from "@/i18n/context";
import { ApiError, api, type Locale } from "@/lib/api";
import { useColorScheme } from "@/lib/theme";
import { useWorkspace } from "@/lib/workspace-context";

const USERNAME_RE = /^[a-zA-Z0-9._-]{3,32}$/;

interface AuthFieldErrors {
  username?: string;
  password?: string;
  setupCode?: string;
}

export function AuthViews() {
  const { authStatus, refreshAuth, navigate } = useWorkspace();
  const { locale, setLocale, t } = useI18n();
  const { isDark, toggle: toggleTheme } = useColorScheme();
  const { onCompositionEnd, isImeComposing } = useImeEnterGuard();
  const blockImeEnter = (e: React.KeyboardEvent<HTMLInputElement>) => {
    if (e.key === "Enter" && isImeComposing(e)) {
      e.preventDefault();
    }
  };

  const isSetupMode = authStatus !== null && !authStatus.initialized;
  const requiresSetupCode = Boolean(authStatus?.requires_setup_code);
  const turnstileSiteKey = authStatus?.turnstile_site_key ?? "";
  const needsTurnstile = turnstileSiteKey.trim().length > 0;

  const [username, setUsername] = React.useState("");
  const [displayName, setDisplayName] = React.useState("");
  const [password, setPassword] = React.useState("");
  const [setupCode, setSetupCode] = React.useState("");
  const [preferredLocale, setPreferredLocale] = React.useState<Locale>(locale);
  const [turnstileToken, setTurnstileToken] = React.useState<string | undefined>(undefined);
  const [turnstileResetKey, setTurnstileResetKey] = React.useState(0);
  const [turnstileError, setTurnstileError] = React.useState<string | null>(null);
  const [submitting, setSubmitting] = React.useState(false);
  const [formError, setFormError] = React.useState<string | null>(null);
  const [fieldErrors, setFieldErrors] = React.useState<AuthFieldErrors>({});

  const usernameRef = React.useRef<HTMLInputElement | null>(null);
  const passwordRef = React.useRef<HTMLInputElement | null>(null);
  const setupCodeRef = React.useRef<HTMLInputElement | null>(null);

  React.useEffect(() => {
    setPreferredLocale(locale);
  }, [locale]);

  const clearFieldError = (key: keyof AuthFieldErrors) => {
    setFieldErrors((prev) => {
      if (!prev[key]) return prev;
      const next = { ...prev };
      delete next[key];
      return next;
    });
  };

  const validateUsername = (value: string): string | undefined => {
    return USERNAME_RE.test(value.trim()) ? undefined : t.auth.invalidUsername;
  };

  const validatePassword = (value: string): string | undefined => {
    if (isSetupMode && value.length < 12) return t.auth.passwordTooShort;
    if (!isSetupMode && value.length === 0) return t.auth.loginFailed;
    return undefined;
  };

  const validateSetupCode = (value: string): string | undefined => {
    if (isSetupMode && requiresSetupCode && value.trim().length === 0) {
      return t.auth.setupCodeRequired;
    }
    return undefined;
  };

  const handleToggleLocale = () => {
    const next: Locale = locale === "en" ? "vi" : "en";
    setLocale(next);
    setPreferredLocale(next);
  };

  const handleSubmit = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    setFormError(null);
    const nextErrors: AuthFieldErrors = {};

    const userErr = validateUsername(username);
    if (userErr) nextErrors.username = userErr;

    const passErr = validatePassword(password);
    if (passErr) nextErrors.password = passErr;

    const codeErr = validateSetupCode(setupCode);
    if (codeErr) nextErrors.setupCode = codeErr;

    if (Object.keys(nextErrors).length > 0) {
      setFieldErrors(nextErrors);
      if (nextErrors.username) {
        usernameRef.current?.focus();
      } else if (nextErrors.password) {
        passwordRef.current?.focus();
      } else if (nextErrors.setupCode) {
        setupCodeRef.current?.focus();
      }
      return;
    }

    if (needsTurnstile && !turnstileToken) {
      setFormError(t.auth.turnstileRequired);
      return;
    }

    const trimmedUser = username.trim();
    setFieldErrors({});
    setSubmitting(true);
    try {
      if (isSetupMode) {
        await api.auth.setupAdmin({
          username: trimmedUser,
          password,
          display_name: displayName.trim() || trimmedUser,
          preferred_locale: preferredLocale,
          ...(requiresSetupCode ? { setup_code: setupCode.trim() } : {}),
          ...(turnstileToken ? { turnstile_token: turnstileToken } : {}),
        });
        setLocale(preferredLocale);
        toast.add({ title: t.auth.setupSuccess, type: "success" });
      } else {
        await api.auth.login({
          username: trimmedUser,
          password,
          ...(turnstileToken ? { turnstile_token: turnstileToken } : {}),
        });
      }
      const nextStatus = await refreshAuth();
      if (nextStatus?.admin?.preferred_locale) {
        setLocale(nextStatus.admin.preferred_locale);
      }
      navigate("inbox", { replace: true });
    } catch (err) {
      if (err instanceof ApiError) {
        if (err.status === 429) {
          setFormError(t.auth.rateLimited);
        } else if (err.status === 401) {
          setFormError(t.auth.loginFailed);
        } else {
          setFormError(err.message);
        }
      } else {
        setFormError(t.common.errorGeneric);
      }
    } finally {
      if (needsTurnstile) {
        setTurnstileToken(undefined);
        setTurnstileResetKey((k) => k + 1);
      }
      setSubmitting(false);
    }
  };

  return (
    <AuthShell
      brandIcon={<VazyMark />}
      title={isSetupMode ? t.auth.setupTitle : t.auth.loginTitle}
      subtitle={isSetupMode ? t.auth.setupSubtitle : t.auth.loginSubtitle}
      skipToContentLabel={t.common.skipToContent}
      localeAction={{
        label: t.common.languageLabel,
        displayCode: locale.toUpperCase(),
        onClick: handleToggleLocale,
      }}
      themeAction={{
        isDark,
        label: t.common.switchThemeLabel,
        onClick: toggleTheme,
      }}
      footer={
        <BrandCredit
          layout="inline"
          copyright={interpolate(t.common.brandCopyright, {
            year: String(new Date().getFullYear()),
          })}
          prefix={t.common.brandCreditPrefix}
          brand={t.common.brandCreditName}
          href={BRAND_CREDIT_URL}
          opensInNewTabLabel={t.common.opensInNewTab}
        />
      }
    >
      <Card>
        <form onSubmit={handleSubmit} noValidate className="flex flex-col gap-(--card-spacing)">
          <CardContent className="flex flex-col gap-5">
            {formError ? (
              <Alert variant="destructive">
                <ShieldAlertIcon aria-hidden="true" />
                <AlertDescription>{formError}</AlertDescription>
              </Alert>
            ) : null}

            <FieldGroup>
              <Field data-invalid={fieldErrors.username ? true : undefined}>
                <FieldLabel htmlFor="auth-username">{t.auth.usernameLabel}</FieldLabel>
                <Input
                  ref={usernameRef}
                  id="auth-username"
                  name="username"
                  type="text"
                  autoComplete="username"
                  autoCorrect="off"
                  autoCapitalize="none"
                  spellCheck={false}
                  enterKeyHint="next"
                  value={username}
                  aria-invalid={Boolean(fieldErrors.username)}
                  aria-describedby={
                    [
                      isSetupMode ? "auth-username-hint" : null,
                      fieldErrors.username ? "auth-username-error" : null,
                    ]
                      .filter(Boolean)
                      .join(" ") || undefined
                  }
                  onCompositionEnd={onCompositionEnd}
                  onKeyDown={blockImeEnter}
                  onChange={(e) => {
                    const next = e.target.value;
                    setUsername(next);
                    if (fieldErrors.username && !validateUsername(next)) {
                      clearFieldError("username");
                    }
                  }}
                  onBlur={() => {
                    if (username.trim().length > 0) {
                      const err = validateUsername(username);
                      if (err) {
                        setFieldErrors((prev) => ({ ...prev, username: err }));
                      }
                    }
                  }}
                />
                {isSetupMode ? (
                  <FieldDescription id="auth-username-hint">{t.auth.usernameHint}</FieldDescription>
                ) : null}
                {fieldErrors.username ? (
                  <FieldError id="auth-username-error">{fieldErrors.username}</FieldError>
                ) : null}
              </Field>

              {isSetupMode ? (
                <Field>
                  <FieldLabel htmlFor="auth-display-name">{t.auth.displayNameLabel}</FieldLabel>
                  <Input
                    id="auth-display-name"
                    name="display_name"
                    type="text"
                    autoComplete="name"
                    enterKeyHint="next"
                    value={displayName}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={blockImeEnter}
                    onChange={(e) => setDisplayName(e.target.value)}
                  />
                </Field>
              ) : null}

              <Field data-invalid={fieldErrors.password ? true : undefined}>
                <FieldLabel htmlFor="auth-password">{t.auth.passwordLabel}</FieldLabel>
                <PasswordInput
                  ref={passwordRef}
                  id="auth-password"
                  name="password"
                  autoComplete={isSetupMode ? "new-password" : "current-password"}
                  enterKeyHint={requiresSetupCode ? "next" : "done"}
                  value={password}
                  aria-invalid={Boolean(fieldErrors.password)}
                  aria-describedby={
                    [
                      isSetupMode ? "auth-password-hint" : null,
                      fieldErrors.password ? "auth-password-error" : null,
                    ]
                      .filter(Boolean)
                      .join(" ") || undefined
                  }
                  onCompositionEnd={onCompositionEnd}
                  onKeyDown={blockImeEnter}
                  onChange={(e) => {
                    const next = e.target.value;
                    setPassword(next);
                    if (fieldErrors.password && !validatePassword(next)) {
                      clearFieldError("password");
                    }
                  }}
                  onBlur={() => {
                    if (password.length > 0) {
                      const err = validatePassword(password);
                      if (err) {
                        setFieldErrors((prev) => ({ ...prev, password: err }));
                      }
                    }
                  }}
                />
                {isSetupMode ? (
                  <FieldDescription id="auth-password-hint">{t.auth.passwordHint}</FieldDescription>
                ) : null}
                {fieldErrors.password ? (
                  <FieldError id="auth-password-error">{fieldErrors.password}</FieldError>
                ) : null}
              </Field>

              {isSetupMode && requiresSetupCode ? (
                <Field data-invalid={fieldErrors.setupCode ? true : undefined}>
                  <FieldLabel htmlFor="auth-setup-code">{t.auth.setupCodeLabel}</FieldLabel>
                  <Input
                    ref={setupCodeRef}
                    id="auth-setup-code"
                    name="setup_code"
                    type="text"
                    autoComplete="one-time-code"
                    autoCorrect="off"
                    autoCapitalize="none"
                    spellCheck={false}
                    enterKeyHint="done"
                    className="font-mono"
                    value={setupCode}
                    aria-invalid={Boolean(fieldErrors.setupCode)}
                    aria-describedby={[
                      "auth-setup-code-hint",
                      fieldErrors.setupCode ? "auth-setup-code-error" : null,
                    ]
                      .filter(Boolean)
                      .join(" ")}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={blockImeEnter}
                    onChange={(e) => {
                      const next = e.target.value;
                      setSetupCode(next);
                      if (fieldErrors.setupCode && !validateSetupCode(next)) {
                        clearFieldError("setupCode");
                      }
                    }}
                  />
                  <FieldDescription id="auth-setup-code-hint">
                    {t.auth.setupCodeHint}
                  </FieldDescription>
                  {fieldErrors.setupCode ? (
                    <FieldError id="auth-setup-code-error">{fieldErrors.setupCode}</FieldError>
                  ) : null}
                </Field>
              ) : null}

              {isSetupMode ? (
                <Field orientation="horizontal" className="items-center justify-between">
                  <FieldTitle id="auth-locale-label">{t.auth.localeLabel}</FieldTitle>
                  <ToggleGroup
                    size="sm"
                    variant="outline"
                    spacing={0}
                    aria-labelledby="auth-locale-label"
                    value={[preferredLocale]}
                    onValueChange={(vals) => {
                      const next = vals[0];
                      if (next === "en" || next === "vi") {
                        setPreferredLocale(next);
                        setLocale(next);
                      }
                    }}
                  >
                    <ToggleGroupItem value="en">EN</ToggleGroupItem>
                    <ToggleGroupItem value="vi">VI</ToggleGroupItem>
                  </ToggleGroup>
                </Field>
              ) : null}

              {needsTurnstile ? (
                <Field aria-labelledby="auth-turnstile-label">
                  <FieldTitle id="auth-turnstile-label">{t.auth.turnstileLabel}</FieldTitle>
                  <div className="flex flex-col gap-2">
                    <TurnstileWidget
                      siteKey={turnstileSiteKey}
                      action={isSetupMode ? "admin_setup" : "admin_login"}
                      locale={locale}
                      theme={isDark ? "dark" : "light"}
                      resetKey={turnstileResetKey}
                      onTokenChange={(tok) => {
                        setTurnstileToken(tok);
                        if (tok) setTurnstileError(null);
                      }}
                      onError={() => {
                        setTurnstileToken(undefined);
                        setTurnstileError(t.auth.turnstileError);
                      }}
                    />
                    {turnstileError ? (
                      <Alert variant="destructive">
                        <ShieldAlertIcon aria-hidden="true" />
                        <AlertDescription className="flex flex-wrap items-center justify-between gap-2">
                          <span>{turnstileError}</span>
                          <Button
                            type="button"
                            variant="outline"
                            size="xs"
                            onClick={() => {
                              setTurnstileError(null);
                              setTurnstileResetKey((k) => k + 1);
                            }}
                          >
                            <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
                            <span>{t.auth.turnstileRetryAction}</span>
                          </Button>
                        </AlertDescription>
                      </Alert>
                    ) : null}
                  </div>
                </Field>
              ) : null}
            </FieldGroup>
          </CardContent>

          <CardFooter>
            <Button type="submit" variant="brand" disabled={submitting} className="w-full">
              {submitting ? (
                <Spinner data-icon="inline-start" />
              ) : (
                <ShieldCheckIcon data-icon="inline-start" aria-hidden="true" />
              )}
              <span>{isSetupMode ? t.auth.createAdminAction : t.auth.signInAction}</span>
            </Button>
          </CardFooter>
        </form>
      </Card>
    </AuthShell>
  );
}
