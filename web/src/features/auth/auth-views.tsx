import * as React from "react";
import { RefreshCwIcon, ShieldAlertIcon, ShieldCheckIcon } from "lucide-react";
import { AuthShell } from "@/components/auth-shell";
import { BRAND_CREDIT_URL, BrandCredit } from "@/components/brand-credit";
import { PasswordInput } from "@/components/password-input";
import { TurnstileWidget } from "@/components/turnstile-widget";
import { Alert, AlertAction, AlertDescription, AlertTitle } from "@/components/ui/alert";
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

type UsernameErrorCode = "invalidUsername";
type PasswordErrorCode = "passwordTooShort" | "fieldRequired";
type SetupCodeErrorCode = "setupCodeRequired";

interface AuthFieldErrors {
  username?: UsernameErrorCode;
  password?: PasswordErrorCode;
  setupCode?: SetupCodeErrorCode;
}

type FormErrorState =
  | { kind: "turnstileRequired" }
  | { kind: "rateLimited" }
  | { kind: "loginFailed" }
  | { kind: "generic" }
  | { kind: "server"; message: string };

export function AuthViews() {
  const { authStatus, refreshAuth, navigate } = useWorkspace();
  const { locale, setLocale, t } = useI18n();
  const { isDark, toggle: toggleTheme } = useColorScheme();
  const { onCompositionEnd, blockImeEnter } = useImeEnterGuard();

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
  const [turnstileError, setTurnstileError] = React.useState(false);
  const [submitting, setSubmitting] = React.useState(false);
  const [formError, setFormError] = React.useState<FormErrorState | null>(null);
  const [fieldErrors, setFieldErrors] = React.useState<AuthFieldErrors>({});

  const usernameRef = React.useRef<HTMLInputElement | null>(null);
  const passwordRef = React.useRef<HTMLInputElement | null>(null);
  const setupCodeRef = React.useRef<HTMLInputElement | null>(null);
  const turnstileRef = React.useRef<HTMLDivElement | null>(null);

  React.useEffect(() => {
    setPreferredLocale(locale);
  }, [locale]);

  React.useEffect(() => {
    if (typeof document !== "undefined") {
      const pageTitle = isSetupMode ? t.auth.setupTitle : t.auth.loginTitle;
      document.title = `${pageTitle} — ${t.common.appName}`;
    }
  }, [isSetupMode, t.auth.loginTitle, t.auth.setupTitle, t.common.appName]);

  const clearFieldError = (key: keyof AuthFieldErrors) => {
    setFieldErrors((prev) => {
      if (!prev[key]) return prev;
      const next = { ...prev };
      delete next[key];
      return next;
    });
  };

  const validateUsername = (value: string): UsernameErrorCode | undefined => {
    return USERNAME_RE.test(value.trim()) ? undefined : "invalidUsername";
  };

  const validatePassword = (value: string): PasswordErrorCode | undefined => {
    if (isSetupMode && value.length < 12) return "passwordTooShort";
    if (!isSetupMode && value.length === 0) return "fieldRequired";
    return undefined;
  };

  const validateSetupCode = (value: string): SetupCodeErrorCode | undefined => {
    if (isSetupMode && requiresSetupCode && value.trim().length === 0) {
      return "setupCodeRequired";
    }
    return undefined;
  };

  const usernameErrorText =
    fieldErrors.username === "invalidUsername" ? t.auth.invalidUsername : undefined;
  const passwordErrorText =
    fieldErrors.password === "passwordTooShort"
      ? t.auth.passwordTooShort
      : fieldErrors.password === "fieldRequired"
        ? t.common.fieldRequired
        : undefined;
  const setupCodeErrorText =
    fieldErrors.setupCode === "setupCodeRequired" ? t.auth.setupCodeRequired : undefined;
  const turnstileRequired = formError?.kind === "turnstileRequired";

  const formErrorText = React.useMemo(() => {
    if (!formError || formError.kind === "turnstileRequired") return null;
    switch (formError.kind) {
      case "rateLimited":
        return t.auth.rateLimited;
      case "loginFailed":
        return t.auth.loginFailed;
      case "generic":
        return t.common.errorGeneric;
      case "server":
        return formError.message;
    }
  }, [formError, t]);

  const handleToggleLocale = () => {
    const next: Locale = locale === "en" ? "vi" : "en";
    setLocale(next);
    setPreferredLocale(next);
  };

  const handleSubmit = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (submitting) return;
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

    setFieldErrors({});

    if (needsTurnstile && !turnstileToken) {
      setFormError({ kind: "turnstileRequired" });
      turnstileRef.current?.focus();
      return;
    }

    const trimmedUser = username.trim();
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
          setFormError({ kind: "rateLimited" });
        } else if (err.status === 401) {
          setFormError({ kind: "loginFailed" });
        } else {
          setFormError({ kind: "server", message: err.message });
        }
      } else {
        setFormError({ kind: "generic" });
      }
    } finally {
      if (needsTurnstile) {
        setTurnstileToken(undefined);
        setTurnstileResetKey((k) => k + 1);
      }
      setSubmitting(false);
    }
  };

  const nextLocaleLabel = locale === "en" ? t.common.languageVi : t.common.languageEn;

  return (
    <AuthShell
      brandIcon={<VazyMark />}
      title={isSetupMode ? t.auth.setupTitle : t.auth.loginTitle}
      subtitle={isSetupMode ? t.auth.setupSubtitle : t.auth.loginSubtitle}
      skipToContentLabel={t.common.skipToContent}
      localeAction={{
        label: `${t.common.languageLabel}: ${nextLocaleLabel}`,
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
            {formErrorText ? (
              <Alert variant="destructive">
                <ShieldAlertIcon aria-hidden="true" />
                <AlertTitle>
                  {isSetupMode ? t.auth.createAdminAction : t.auth.signInAction}
                </AlertTitle>
                <AlertDescription>{formErrorText}</AlertDescription>
              </Alert>
            ) : null}

            <FieldGroup>
              <Field
                data-invalid={usernameErrorText ? true : undefined}
                data-disabled={submitting || undefined}
              >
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
                  disabled={submitting}
                  value={username}
                  aria-invalid={Boolean(usernameErrorText)}
                  aria-describedby={
                    [
                      isSetupMode ? "auth-username-hint" : null,
                      usernameErrorText ? "auth-username-error" : null,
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
                {usernameErrorText ? (
                  <FieldError id="auth-username-error">{usernameErrorText}</FieldError>
                ) : null}
              </Field>

              {isSetupMode ? (
                <Field data-disabled={submitting || undefined}>
                  <FieldLabel htmlFor="auth-display-name">{t.auth.displayNameLabel}</FieldLabel>
                  <Input
                    id="auth-display-name"
                    name="display_name"
                    type="text"
                    autoComplete="name"
                    enterKeyHint="next"
                    disabled={submitting}
                    value={displayName}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={blockImeEnter}
                    onChange={(e) => setDisplayName(e.target.value)}
                  />
                </Field>
              ) : null}

              <Field
                data-invalid={passwordErrorText ? true : undefined}
                data-disabled={submitting || undefined}
              >
                <FieldLabel htmlFor="auth-password">{t.auth.passwordLabel}</FieldLabel>
                <PasswordInput
                  ref={passwordRef}
                  id="auth-password"
                  name="password"
                  autoComplete={isSetupMode ? "new-password" : "current-password"}
                  enterKeyHint={isSetupMode && requiresSetupCode ? "next" : "done"}
                  disabled={submitting}
                  value={password}
                  aria-invalid={Boolean(passwordErrorText)}
                  aria-describedby={
                    [
                      isSetupMode ? "auth-password-hint" : null,
                      passwordErrorText ? "auth-password-error" : null,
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
                {passwordErrorText ? (
                  <FieldError id="auth-password-error">{passwordErrorText}</FieldError>
                ) : null}
              </Field>

              {isSetupMode && requiresSetupCode ? (
                <Field
                  data-invalid={setupCodeErrorText ? true : undefined}
                  data-disabled={submitting || undefined}
                >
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
                    disabled={submitting}
                    className="font-mono"
                    value={setupCode}
                    aria-invalid={Boolean(setupCodeErrorText)}
                    aria-describedby={[
                      "auth-setup-code-hint",
                      setupCodeErrorText ? "auth-setup-code-error" : null,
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
                    onBlur={() => {
                      if (setupCode.length > 0) {
                        const err = validateSetupCode(setupCode);
                        if (err) {
                          setFieldErrors((prev) => ({ ...prev, setupCode: err }));
                        }
                      }
                    }}
                  />
                  <FieldDescription id="auth-setup-code-hint">
                    {t.auth.setupCodeHint}
                  </FieldDescription>
                  {setupCodeErrorText ? (
                    <FieldError id="auth-setup-code-error">{setupCodeErrorText}</FieldError>
                  ) : null}
                </Field>
              ) : null}

              {isSetupMode ? (
                <Field
                  orientation="horizontal"
                  data-disabled={submitting || undefined}
                  className="justify-between"
                >
                  <FieldTitle id="auth-locale-label">{t.auth.localeLabel}</FieldTitle>
                  <ToggleGroup
                    size="sm"
                    variant="outline"
                    spacing={0}
                    disabled={submitting}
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
                    <ToggleGroupItem value="en" aria-label={`EN — ${t.common.languageEn}`}>
                      EN
                    </ToggleGroupItem>
                    <ToggleGroupItem value="vi" aria-label={`VI — ${t.common.languageVi}`}>
                      VI
                    </ToggleGroupItem>
                  </ToggleGroup>
                </Field>
              ) : null}

              {needsTurnstile ? (
                <Field
                  aria-labelledby="auth-turnstile-label"
                  aria-describedby={turnstileRequired ? "auth-turnstile-error" : undefined}
                  data-invalid={Boolean(turnstileError || turnstileRequired) || undefined}
                  data-disabled={submitting || undefined}
                >
                  <FieldTitle id="auth-turnstile-label">{t.auth.turnstileLabel}</FieldTitle>
                  <div
                    ref={turnstileRef}
                    tabIndex={-1}
                    aria-invalid={Boolean(turnstileError || turnstileRequired) || undefined}
                    className="flex flex-col gap-2 outline-none"
                  >
                    <TurnstileWidget
                      siteKey={turnstileSiteKey}
                      action={isSetupMode ? "admin_setup" : "admin_login"}
                      locale={locale}
                      theme={isDark ? "dark" : "light"}
                      resetKey={turnstileResetKey}
                      onTokenChange={(tok) => {
                        setTurnstileToken(tok);
                        if (tok) {
                          setTurnstileError(false);
                          setFormError((prev) =>
                            prev?.kind === "turnstileRequired" ? null : prev,
                          );
                        }
                      }}
                      onError={() => {
                        setTurnstileToken(undefined);
                        setTurnstileError(true);
                      }}
                    />
                    {turnstileError ? (
                      <Alert variant="destructive">
                        <ShieldAlertIcon aria-hidden="true" />
                        <AlertTitle>{t.auth.turnstileLabel}</AlertTitle>
                        <AlertDescription>{t.auth.turnstileError}</AlertDescription>
                        <AlertAction>
                          <Button
                            type="button"
                            variant="outline"
                            size="sm"
                            disabled={submitting}
                            onClick={() => {
                              setTurnstileError(false);
                              setTurnstileResetKey((k) => k + 1);
                            }}
                          >
                            <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
                            <span>{t.auth.turnstileRetryAction}</span>
                          </Button>
                        </AlertAction>
                      </Alert>
                    ) : null}
                  </div>
                  {turnstileRequired && !turnstileError ? (
                    <FieldError id="auth-turnstile-error">{t.auth.turnstileRequired}</FieldError>
                  ) : null}
                </Field>
              ) : null}
            </FieldGroup>
          </CardContent>

          <CardFooter>
            <Button type="submit" variant="brand" size="lg" disabled={submitting} className="w-full">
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
