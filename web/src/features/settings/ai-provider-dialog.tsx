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
import { Checkbox } from "@/components/ui/checkbox";
import {
  Field,
  FieldDescription,
  FieldError,
  FieldGroup,
  FieldLabel,
  FieldLegend,
  FieldSet,
  FieldTitle,
} from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Separator } from "@/components/ui/separator";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { toast } from "@/components/ui/toast";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { interpolate, useI18n } from "@/i18n/context";
import { api, type AIProviderDTO, type AIProviderType } from "@/lib/api";

interface ProviderPreset {
  id: string;
  label: string;
  displayName: string;
  baseUrl: string;
  triageModel: string;
  reasonerModel: string;
  embeddingModel: string;
}

const COMPAT_PRESETS: readonly ProviderPreset[] = [
  {
    id: "custom",
    label: "",
    displayName: "",
    baseUrl: "",
    triageModel: "",
    reasonerModel: "",
    embeddingModel: "",
  },
  {
    id: "openrouter",
    label: "OpenRouter",
    displayName: "OpenRouter",
    baseUrl: "https://openrouter.ai/api/v1",
    triageModel: "openai/gpt-5-mini",
    reasonerModel: "openai/gpt-5",
    embeddingModel: "openai/text-embedding-3-small",
  },
  {
    id: "deepseek",
    label: "DeepSeek",
    displayName: "DeepSeek",
    baseUrl: "https://api.deepseek.com/v1",
    triageModel: "deepseek-chat",
    reasonerModel: "deepseek-reasoner",
    embeddingModel: "",
  },
  {
    id: "groq",
    label: "Groq",
    displayName: "Groq",
    baseUrl: "https://api.groq.com/openai/v1",
    triageModel: "llama-3.3-70b-versatile",
    reasonerModel: "llama-3.3-70b-versatile",
    embeddingModel: "",
  },
  {
    id: "lmstudio",
    label: "LM Studio",
    displayName: "LM Studio",
    baseUrl: "http://127.0.0.1:1234/v1",
    triageModel: "qwen3-8b",
    reasonerModel: "qwen3-14b",
    embeddingModel: "",
  },
];

interface FieldErrors {
  displayName?: string;
  baseUrl?: string;
  triageModel?: string;
  reasonerModel?: string;
}

export function resolveProviderType(provider: AIProviderDTO): AIProviderType {
  if (provider.provider_type) return provider.provider_type;
  if (
    provider.id === "gemini" ||
    provider.id === "openai" ||
    provider.id === "anthropic" ||
    provider.id === "ollama"
  ) {
    return provider.id;
  }
  return "openai_compatible";
}

export function isBuiltinProvider(provider: AIProviderDTO): boolean {
  if (provider.is_builtin !== undefined) return provider.is_builtin;
  return (
    provider.id === "gemini" ||
    provider.id === "openai" ||
    provider.id === "anthropic" ||
    provider.id === "ollama"
  );
}

function isValidHttpUrl(raw: string): boolean {
  try {
    const parsed = new URL(raw);
    return (parsed.protocol === "https:" || parsed.protocol === "http:") && parsed.hostname.length > 0;
  } catch {
    return false;
  }
}

export function AIProviderDialog({
  open,
  mode,
  provider,
  onOpenChange,
  onSaved,
  onCompositionEnd,
  blockImeEnter,
}: {
  open: boolean;
  mode: "create" | "edit";
  provider: AIProviderDTO | null;
  onOpenChange: (open: boolean) => void;
  onSaved: () => Promise<void>;
  onCompositionEnd: React.CompositionEventHandler<HTMLElement>;
  blockImeEnter: (e: React.KeyboardEvent<HTMLInputElement>) => void;
}) {
  const { t } = useI18n();
  const nameRef = React.useRef<HTMLInputElement | null>(null);
  const baseUrlRef = React.useRef<HTMLInputElement | null>(null);
  const triageRef = React.useRef<HTMLInputElement | null>(null);
  const reasonerRef = React.useRef<HTMLInputElement | null>(null);

  const [presetId, setPresetId] = React.useState("custom");
  const [displayName, setDisplayName] = React.useState("");
  const [baseUrl, setBaseUrl] = React.useState("");
  const [triageModel, setTriageModel] = React.useState("");
  const [reasonerModel, setReasonerModel] = React.useState("");
  const [embeddingModel, setEmbeddingModel] = React.useState("");
  const [apiKey, setApiKey] = React.useState("");
  const [clearApiKey, setClearApiKey] = React.useState(false);
  const [enabled, setEnabled] = React.useState(true);
  const [isDefault, setIsDefault] = React.useState(false);
  const [errors, setErrors] = React.useState<FieldErrors>({});
  const [submitting, setSubmitting] = React.useState(false);

  const isCreate = mode === "create";
  const providerType: AIProviderType =
    isCreate || !provider ? "openai_compatible" : resolveProviderType(provider);
  const builtin = !isCreate && provider !== null && isBuiltinProvider(provider);
  const isCustomCompatible = providerType === "openai_compatible";
  const supportsEmbeddings = providerType !== "anthropic";

  React.useEffect(() => {
    if (!open) return;
    setErrors({});
    setApiKey("");
    setClearApiKey(false);
    if (isCreate || !provider) {
      setPresetId("custom");
      setDisplayName("");
      setBaseUrl("");
      setTriageModel("");
      setReasonerModel("");
      setEmbeddingModel("");
      setEnabled(true);
      setIsDefault(false);
    } else {
      setDisplayName(provider.display_name);
      setBaseUrl(provider.base_url);
      setTriageModel(provider.triage_model);
      setReasonerModel(provider.reasoner_model);
      setEmbeddingModel(provider.embedding_model);
      setEnabled(provider.enabled);
      setIsDefault(provider.is_default);
    }
  }, [open, isCreate, provider]);

  const applyPreset = (id: string) => {
    setPresetId(id);
    const preset = COMPAT_PRESETS.find((p) => p.id === id);
    if (!preset || id === "custom") return;
    setDisplayName(preset.displayName);
    setBaseUrl(preset.baseUrl);
    setTriageModel(preset.triageModel);
    setReasonerModel(preset.reasonerModel);
    setEmbeddingModel(preset.embeddingModel);
    setErrors({});
  };

  const clearFieldError = (key: keyof FieldErrors) => {
    setErrors((prev) => {
      if (!prev[key]) return prev;
      const next = { ...prev };
      delete next[key];
      return next;
    });
  };

  const handleSubmit = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const nextErrors: FieldErrors = {};

    const trimmedName = displayName.trim();
    const trimmedBaseUrl = baseUrl.trim();
    const trimmedTriage = triageModel.trim();
    const trimmedReasoner = reasonerModel.trim();
    const trimmedEmbed = embeddingModel.trim();

    if (!builtin && !trimmedName) {
      nextErrors.displayName = t.settings.providerNameRequired;
    }
    if (isCustomCompatible) {
      if (!trimmedBaseUrl || !isValidHttpUrl(trimmedBaseUrl)) {
        nextErrors.baseUrl = t.settings.customEndpointRequired;
      }
    } else if (trimmedBaseUrl && !isValidHttpUrl(trimmedBaseUrl)) {
      nextErrors.baseUrl = t.settings.customEndpointRequired;
    }
    if (!trimmedTriage) {
      nextErrors.triageModel = t.settings.modelRequired;
    }
    if (!trimmedReasoner) {
      nextErrors.reasonerModel = t.settings.modelRequired;
    }

    if (Object.keys(nextErrors).length > 0) {
      setErrors(nextErrors);
      if (nextErrors.displayName) nameRef.current?.focus();
      else if (nextErrors.baseUrl) baseUrlRef.current?.focus();
      else if (nextErrors.triageModel) triageRef.current?.focus();
      else if (nextErrors.reasonerModel) reasonerRef.current?.focus();
      return;
    }

    setErrors({});
    setSubmitting(true);
    try {
      if (isCreate) {
        await api.settings.createProvider({
          display_name: trimmedName,
          base_url: trimmedBaseUrl,
          triage_model: trimmedTriage,
          reasoner_model: trimmedReasoner,
          ...(trimmedEmbed ? { embedding_model: trimmedEmbed } : {}),
          ...(apiKey.trim() ? { api_key: apiKey.trim() } : {}),
          enabled,
          is_default: isDefault,
        });
        toast.add({ title: t.settings.providerCreatedToast, type: "success" });
      } else if (provider) {
        await api.settings.updateProvider(provider.id, {
          ...(!builtin ? { display_name: trimmedName } : {}),
          base_url: trimmedBaseUrl,
          triage_model: trimmedTriage,
          reasoner_model: trimmedReasoner,
          ...(supportsEmbeddings ? { embedding_model: trimmedEmbed } : { embedding_model: "" }),
          ...(clearApiKey
            ? { clear_api_key: true }
            : apiKey.trim()
              ? { api_key: apiKey.trim() }
              : {}),
          enabled,
          is_default: isDefault,
        });
        toast.add({ title: t.settings.providerUpdatedToast, type: "success" });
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
    <ResponsiveDialog open={open} onOpenChange={onOpenChange}>
      <ResponsiveDialogContent closeLabel={t.common.close} className="sm:max-w-lg">
        <ResponsiveDialogHeader>
          <ResponsiveDialogTitle>
            {isCreate
              ? t.settings.createProviderDialogTitle
              : interpolate(t.settings.editProviderDialogTitle, {
                  name: provider?.display_name ?? "",
                })}
          </ResponsiveDialogTitle>
          <ResponsiveDialogDescription>
            {isCreate
              ? t.settings.createProviderDialogDescription
              : t.settings.editProviderDialogDescription}
          </ResponsiveDialogDescription>
        </ResponsiveDialogHeader>

        <ResponsiveDialogBody>
          <form id="ai-provider-form" onSubmit={handleSubmit} noValidate>
            <FieldGroup className="gap-4">
              {isCreate ? (
                <Field>
                  <FieldTitle id="provider-preset-label">{t.settings.providerPresetLabel}</FieldTitle>
                  <ToggleGroup
                    size="sm"
                    variant="outline"
                    spacing={1}
                    aria-labelledby="provider-preset-label"
                    className="flex-wrap"
                    value={[presetId]}
                    onValueChange={(vals) => {
                      const next = vals[0];
                      if (next) applyPreset(next);
                    }}
                  >
                    {COMPAT_PRESETS.map((preset) => (
                      <ToggleGroupItem key={preset.id} value={preset.id}>
                        {preset.id === "custom" ? t.settings.presetCustom : preset.label}
                      </ToggleGroupItem>
                    ))}
                  </ToggleGroup>
                </Field>
              ) : null}

              {!builtin ? (
                <Field data-invalid={errors.displayName ? true : undefined}>
                  <FieldLabel htmlFor="ai-provider-name">{t.settings.providerNameField}</FieldLabel>
                  <Input
                    ref={nameRef}
                    id="ai-provider-name"
                    required
                    placeholder={t.settings.providerNamePlaceholder}
                    value={displayName}
                    aria-invalid={Boolean(errors.displayName)}
                    aria-describedby={errors.displayName ? "ai-provider-name-error" : undefined}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={blockImeEnter}
                    onChange={(e) => {
                      setDisplayName(e.target.value);
                      if (e.target.value.trim()) clearFieldError("displayName");
                    }}
                    onBlur={() => {
                      if (!displayName.trim()) {
                        setErrors((prev) => ({
                          ...prev,
                          displayName: t.settings.providerNameRequired,
                        }));
                      }
                    }}
                  />
                  {errors.displayName ? (
                    <FieldError id="ai-provider-name-error">{errors.displayName}</FieldError>
                  ) : null}
                </Field>
              ) : null}

              <Field data-invalid={errors.baseUrl ? true : undefined}>
                <FieldLabel htmlFor="ai-provider-base-url">
                  {isCustomCompatible ? t.settings.customEndpointField : t.settings.baseUrlField}
                </FieldLabel>
                <Input
                  ref={baseUrlRef}
                  id="ai-provider-base-url"
                  type="url"
                  inputMode="url"
                  autoCorrect="off"
                  autoCapitalize="none"
                  spellCheck={false}
                  required={isCustomCompatible}
                  placeholder={t.settings.customEndpointPlaceholder}
                  className="font-mono text-xs"
                  value={baseUrl}
                  aria-invalid={Boolean(errors.baseUrl)}
                  aria-describedby={[
                    isCustomCompatible ? "ai-provider-base-url-hint" : null,
                    errors.baseUrl ? "ai-provider-base-url-error" : null,
                  ]
                    .filter(Boolean)
                    .join(" ") || undefined}
                  onCompositionEnd={onCompositionEnd}
                  onKeyDown={blockImeEnter}
                  onChange={(e) => {
                    setBaseUrl(e.target.value);
                    const val = e.target.value.trim();
                    if ((!isCustomCompatible && !val) || isValidHttpUrl(val)) {
                      clearFieldError("baseUrl");
                    }
                  }}
                  onBlur={() => {
                    const val = baseUrl.trim();
                    if ((isCustomCompatible && !val) || (val && !isValidHttpUrl(val))) {
                      setErrors((prev) => ({
                        ...prev,
                        baseUrl: t.settings.customEndpointRequired,
                      }));
                    }
                  }}
                />
                {isCustomCompatible ? (
                  <FieldDescription id="ai-provider-base-url-hint">
                    {t.settings.customEndpointHint}
                  </FieldDescription>
                ) : null}
                {errors.baseUrl ? (
                  <FieldError id="ai-provider-base-url-error">{errors.baseUrl}</FieldError>
                ) : null}
              </Field>

              <div className="grid gap-4 sm:grid-cols-2">
                <Field data-invalid={errors.triageModel ? true : undefined}>
                  <FieldLabel htmlFor="ai-provider-triage">{t.settings.triageModelField}</FieldLabel>
                  <Input
                    ref={triageRef}
                    id="ai-provider-triage"
                    required
                    autoCorrect="off"
                    autoCapitalize="none"
                    spellCheck={false}
                    className="font-mono text-xs"
                    value={triageModel}
                    aria-invalid={Boolean(errors.triageModel)}
                    aria-describedby={errors.triageModel ? "ai-provider-triage-error" : undefined}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={blockImeEnter}
                    onChange={(e) => {
                      setTriageModel(e.target.value);
                      if (e.target.value.trim()) clearFieldError("triageModel");
                    }}
                    onBlur={() => {
                      if (!triageModel.trim()) {
                        setErrors((prev) => ({
                          ...prev,
                          triageModel: t.settings.modelRequired,
                        }));
                      }
                    }}
                  />
                  {errors.triageModel ? (
                    <FieldError id="ai-provider-triage-error">{errors.triageModel}</FieldError>
                  ) : null}
                </Field>

                <Field data-invalid={errors.reasonerModel ? true : undefined}>
                  <FieldLabel htmlFor="ai-provider-reasoner">
                    {t.settings.reasonerModelField}
                  </FieldLabel>
                  <Input
                    ref={reasonerRef}
                    id="ai-provider-reasoner"
                    required
                    autoCorrect="off"
                    autoCapitalize="none"
                    spellCheck={false}
                    className="font-mono text-xs"
                    value={reasonerModel}
                    aria-invalid={Boolean(errors.reasonerModel)}
                    aria-describedby={
                      errors.reasonerModel ? "ai-provider-reasoner-error" : undefined
                    }
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={blockImeEnter}
                    onChange={(e) => {
                      setReasonerModel(e.target.value);
                      if (e.target.value.trim()) clearFieldError("reasonerModel");
                    }}
                    onBlur={() => {
                      if (!reasonerModel.trim()) {
                        setErrors((prev) => ({
                          ...prev,
                          reasonerModel: t.settings.modelRequired,
                        }));
                      }
                    }}
                  />
                  {errors.reasonerModel ? (
                    <FieldError id="ai-provider-reasoner-error">{errors.reasonerModel}</FieldError>
                  ) : null}
                </Field>
              </div>

              <Field data-disabled={!supportsEmbeddings ? true : undefined}>
                <FieldLabel htmlFor="ai-provider-embed">
                  {t.settings.embeddingModelField}
                </FieldLabel>
                <Input
                  id="ai-provider-embed"
                  disabled={!supportsEmbeddings}
                  autoCorrect="off"
                  autoCapitalize="none"
                  spellCheck={false}
                  className="font-mono text-xs"
                  value={supportsEmbeddings ? embeddingModel : ""}
                  onCompositionEnd={onCompositionEnd}
                  onKeyDown={blockImeEnter}
                  onChange={(e) => setEmbeddingModel(e.target.value)}
                />
                <FieldDescription>
                  {supportsEmbeddings
                    ? t.settings.embeddingOptionalHint
                    : t.settings.embeddingUnsupportedHint}
                </FieldDescription>
              </Field>

              <Field data-disabled={clearApiKey ? true : undefined}>
                <FieldLabel htmlFor="ai-provider-key">{t.settings.apiKeyField}</FieldLabel>
                <PasswordInput
                  id="ai-provider-key"
                  autoComplete="off"
                  disabled={clearApiKey}
                  className="font-mono text-xs"
                  value={apiKey}
                  onCompositionEnd={onCompositionEnd}
                  onKeyDown={blockImeEnter}
                  onChange={(e) => setApiKey(e.target.value)}
                />
                {!isCreate && provider?.has_api_key ? (
                  <FieldDescription>{t.settings.apiKeyConfiguredHint}</FieldDescription>
                ) : isCustomCompatible || providerType === "ollama" ? (
                  <FieldDescription>{t.settings.apiKeyOptionalHint}</FieldDescription>
                ) : null}
              </Field>

              {!isCreate && provider?.has_api_key ? (
                <Field orientation="horizontal">
                  <Checkbox
                    id="ai-provider-clear-key"
                    checked={clearApiKey}
                    onCheckedChange={(checked) => {
                      const next = Boolean(checked);
                      setClearApiKey(next);
                      if (next) setApiKey("");
                    }}
                  />
                  <FieldLabel htmlFor="ai-provider-clear-key" className="font-normal">
                    {t.settings.clearApiKeyLabel}
                  </FieldLabel>
                </Field>
              ) : null}

              <Separator />

              <FieldSet className="gap-3">
                <FieldLegend variant="label">{t.settings.providerStatusLegend}</FieldLegend>
                <FieldGroup className="gap-3">
                  <Field orientation="horizontal" className="items-center justify-between">
                    <FieldLabel htmlFor="ai-provider-enabled">{t.settings.enabledLabel}</FieldLabel>
                    <Switch
                      id="ai-provider-enabled"
                      checked={enabled}
                      onCheckedChange={setEnabled}
                    />
                  </Field>

                  <Field orientation="horizontal" className="items-center justify-between">
                    <FieldLabel htmlFor="ai-provider-default">
                      {t.settings.defaultProviderLabel}
                    </FieldLabel>
                    <Switch
                      id="ai-provider-default"
                      checked={isDefault}
                      onCheckedChange={(checked) => {
                        setIsDefault(checked);
                        if (checked) setEnabled(true);
                      }}
                    />
                  </Field>
                </FieldGroup>
              </FieldSet>
            </FieldGroup>
          </form>
        </ResponsiveDialogBody>

        <ResponsiveDialogFooter showCloseButton closeLabel={t.common.cancel}>
          <Button type="submit" form="ai-provider-form" variant="brand" disabled={submitting}>
            {submitting ? <Spinner data-icon="inline-start" /> : null}
            <span>{isCreate ? t.common.create : t.common.save}</span>
          </Button>
        </ResponsiveDialogFooter>
      </ResponsiveDialogContent>
    </ResponsiveDialog>
  );
}
