import * as React from "react";
import {
  ChevronsUpDownIcon,
  CircleAlertIcon,
  CircleCheckIcon,
  PlugZapIcon,
  RefreshCwIcon,
} from "lucide-react";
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
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { ButtonGroup } from "@/components/ui/button-group";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Command,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
} from "@/components/ui/command";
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
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupInput,
} from "@/components/ui/input-group";
import { Kbd, KbdGroup } from "@/components/ui/kbd";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { Separator } from "@/components/ui/separator";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { toast } from "@/components/ui/toast";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { isBuiltinProvider, resolveProviderType } from "@/features/settings/ai-provider-helpers";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import { interpolate, useI18n } from "@/i18n/context";
import { formatNumber } from "@/i18n/formatters";
import { scoreSearchMatch } from "@/lib/search-normalize";
import { SUBMIT_SHORTCUT_KEYS } from "@/lib/shortcuts";
import {
  api,
  type AIProviderDTO,
  type AIProviderModelDTO,
  type AIProviderProbeInput,
  type AIProviderTestResultDTO,
  type AIProviderType,
} from "@/lib/api";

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
    triageModel: "openai/gpt-5.4-mini",
    reasonerModel: "openai/gpt-5.5",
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

function isValidHttpUrl(raw: string): boolean {
  try {
    const parsed = new URL(raw);
    return (parsed.protocol === "https:" || parsed.protocol === "http:") && parsed.hostname.length > 0;
  } catch {
    return false;
  }
}

function ModelPickerInput({
  id,
  inputRef,
  value,
  disabled,
  required,
  invalid,
  describedBy,
  models,
  preferKind,
  onChange,
  onBlur,
  onCompositionEnd,
  blockImeEnter,
}: {
  id: string;
  inputRef?: React.RefObject<HTMLInputElement | null>;
  value: string;
  disabled?: boolean;
  required?: boolean;
  invalid?: boolean;
  describedBy?: string | undefined;
  models: readonly AIProviderModelDTO[];
  preferKind: "chat" | "embedding";
  onChange: (next: string) => void;
  onBlur?: () => void;
  onCompositionEnd: React.CompositionEventHandler<HTMLElement>;
  blockImeEnter: (e: React.KeyboardEvent<HTMLInputElement>) => void;
}) {
  const { t } = useI18n();
  const [open, setOpen] = React.useState(false);

  const orderedModels = React.useMemo(() => {
    return models.toSorted((a, b) => {
      const aMatch = (a.kind ?? "chat") === preferKind ? 0 : 1;
      const bMatch = (b.kind ?? "chat") === preferKind ? 0 : 1;
      if (aMatch !== bMatch) return aMatch - bMatch;
      return a.id.localeCompare(b.id);
    });
  }, [models, preferKind]);

  if (models.length === 0) {
    return (
      <Input
        ref={inputRef}
        id={id}
        required={required}
        disabled={disabled}
        autoCorrect="off"
        autoCapitalize="none"
        spellCheck={false}
        className="font-mono text-xs"
        value={value}
        aria-invalid={invalid}
        aria-describedby={describedBy}
        onCompositionEnd={onCompositionEnd}
        onKeyDown={blockImeEnter}
        onChange={(e) => onChange(e.target.value)}
        onBlur={onBlur}
      />
    );
  }

  return (
    <InputGroup data-disabled={disabled ? "true" : undefined}>
      <InputGroupInput
        ref={inputRef}
        id={id}
        required={required}
        disabled={disabled}
        autoCorrect="off"
        autoCapitalize="none"
        spellCheck={false}
        className="font-mono text-xs"
        value={value}
        aria-invalid={invalid}
        aria-describedby={describedBy}
        onCompositionEnd={onCompositionEnd}
        onKeyDown={blockImeEnter}
        onChange={(e) => onChange(e.target.value)}
        onBlur={onBlur}
      />
      <InputGroupAddon align="inline-end">
        <Popover open={open && !disabled} onOpenChange={setOpen}>
          <Tooltip>
            <TooltipTrigger
              render={
                <PopoverTrigger
                  render={
                    <InputGroupButton
                      type="button"
                      variant="ghost"
                      size="icon-xs"
                      disabled={disabled}
                      aria-label={t.settings.pickModelAria}
                    />
                  }
                />
              }
            >
              <ChevronsUpDownIcon aria-hidden="true" />
            </TooltipTrigger>
            <TooltipContent>{t.settings.pickModelAria}</TooltipContent>
          </Tooltip>
          <PopoverContent align="end" className="w-[min(20rem,calc(100dvw-2rem))] gap-0 p-0">
            <Command filter={scoreSearchMatch}>
              <CommandInput
                autoCorrect="off"
                autoCapitalize="none"
                spellCheck={false}
                placeholder={t.settings.searchModelsPlaceholder}
                onCompositionEnd={onCompositionEnd}
                onKeyDown={blockImeEnter}
              />
              <CommandList aria-label={t.settings.pickModelAria} className="max-h-60">
                <CommandEmpty>{t.settings.noModelsMatch}</CommandEmpty>
                <CommandGroup>
                  {orderedModels.map((model) => {
                    const selected = value.trim() === model.id;
                    return (
                      <CommandItem
                        key={model.id}
                        value={`${model.id} ${model.display_name ?? ""} ${model.owned_by ?? ""}`}
                        data-checked={selected ? "true" : undefined}
                        onSelect={() => {
                          onChange(model.id);
                          setOpen(false);
                        }}
                      >
                        <div className="flex min-w-0 flex-1 flex-col">
                          <span className="truncate font-mono text-xs">{model.id}</span>
                          {model.display_name && model.display_name !== model.id ? (
                            <span className="truncate text-xs text-muted-foreground">
                              {model.display_name}
                            </span>
                          ) : null}
                        </div>
                        {model.kind === "embedding" ? (
                          <Badge variant="outline">{t.settings.modelKindEmbedding}</Badge>
                        ) : (
                          <Badge variant="secondary">{t.settings.modelKindChat}</Badge>
                        )}
                      </CommandItem>
                    );
                  })}
                </CommandGroup>
              </CommandList>
            </Command>
          </PopoverContent>
        </Popover>
      </InputGroupAddon>
    </InputGroup>
  );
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
  const { locale, t } = useI18n();
  const { onCompositionEnd: onFormCompositionEnd, isImeComposing } = useImeEnterGuard();
  const nameRef = React.useRef<HTMLInputElement | null>(null);
  const baseUrlRef = React.useRef<HTMLInputElement | null>(null);
  const apiKeyRef = React.useRef<HTMLInputElement | null>(null);
  const triageRef = React.useRef<HTMLInputElement | null>(null);
  const reasonerRef = React.useRef<HTMLInputElement | null>(null);
  const probeSeqRef = React.useRef(0);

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
  const [touched, setTouched] = React.useState<{
    displayName?: boolean;
    baseUrl?: boolean;
    triageModel?: boolean;
    reasonerModel?: boolean;
  }>({});
  const [submitting, setSubmitting] = React.useState(false);

  const [fetchedModels, setFetchedModels] = React.useState<AIProviderModelDTO[]>([]);
  const [fetchingModels, setFetchingModels] = React.useState(false);
  const [modelsError, setModelsError] = React.useState<string | null>(null);
  const [testingConnection, setTestingConnection] = React.useState(false);
  const [testResult, setTestResult] = React.useState<AIProviderTestResultDTO | null>(null);

  const isCreate = mode === "create";
  const providerType: AIProviderType =
    isCreate || !provider ? "openai_compatible" : resolveProviderType(provider);
  const builtin = !isCreate && provider !== null && isBuiltinProvider(provider);
  const isCustomCompatible = providerType === "openai_compatible";
  const supportsEmbeddings = providerType !== "anthropic";
  const requiresApiKey =
    providerType === "gemini" || providerType === "openai" || providerType === "anthropic";

  React.useEffect(() => {
    probeSeqRef.current += 1;
    if (!open) {
      setApiKey("");
      setClearApiKey(false);
      setErrors({});
      setTouched({});
      setTestResult(null);
      setModelsError(null);
      setFetchingModels(false);
      setTestingConnection(false);
      return;
    }
    setErrors({});
    setTouched({});
    setApiKey("");
    setClearApiKey(false);
    setFetchedModels([]);
    setModelsError(null);
    setTestResult(null);
    setFetchingModels(false);
    setTestingConnection(false);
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
    probeSeqRef.current += 1;
    setPresetId(id);
    setFetchedModels([]);
    setModelsError(null);
    setTestResult(null);
    setFetchingModels(false);
    setTestingConnection(false);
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

  const buildProbePayload = (intent: "models" | "test"): AIProviderProbeInput | null => {
    const trimmedBaseUrl = baseUrl.trim();
    const trimmedKey = apiKey.trim();
    const hasEffectiveKey =
      trimmedKey.length > 0 || (!isCreate && Boolean(provider?.has_api_key) && !clearApiKey);
    const endpointMsg =
      intent === "test"
        ? t.settings.testConnectionNeedEndpoint
        : t.settings.fetchModelsNeedEndpoint;
    const keyMsg =
      intent === "test" ? t.settings.testConnectionNeedKey : t.settings.fetchModelsNeedKey;

    if (isCustomCompatible && (!trimmedBaseUrl || !isValidHttpUrl(trimmedBaseUrl))) {
      setErrors((prev) => ({ ...prev, baseUrl: endpointMsg }));
      baseUrlRef.current?.focus();
      return null;
    }
    if (!isCustomCompatible && trimmedBaseUrl && !isValidHttpUrl(trimmedBaseUrl)) {
      setErrors((prev) => ({ ...prev, baseUrl: endpointMsg }));
      baseUrlRef.current?.focus();
      return null;
    }
    if (requiresApiKey && !hasEffectiveKey) {
      if (intent === "test") {
        setTestResult({
          ok: false,
          provider_type: providerType,
          endpoint: trimmedBaseUrl,
          models_count: 0,
          latency_ms: 0,
          message: keyMsg,
        });
      } else {
        setModelsError(keyMsg);
      }
      if (!clearApiKey) {
        apiKeyRef.current?.focus();
      }
      return null;
    }

    const payload: AIProviderProbeInput = {
      provider_type: providerType,
      ...(trimmedBaseUrl ? { base_url: trimmedBaseUrl } : {}),
      ...(trimmedKey ? { api_key: trimmedKey } : {}),
      ...(clearApiKey ? { clear_api_key: true } : {}),
      ...(triageModel.trim() ? { triage_model: triageModel.trim() } : {}),
      ...(reasonerModel.trim() ? { reasoner_model: reasonerModel.trim() } : {}),
    };
    if (!isCreate && provider) {
      payload.provider_id = provider.id;
    }
    return payload;
  };

  const handleFetchModels = async () => {
    setModelsError(null);
    const payload = buildProbePayload("models");
    if (!payload) return;

    const seq = ++probeSeqRef.current;
    setFetchingModels(true);
    try {
      const res = await api.settings.fetchProviderModels(payload);
      if (probeSeqRef.current !== seq) return;
      if (!res.ok) {
        setFetchedModels([]);
        setModelsError(res.error ?? t.common.errorGeneric);
        return;
      }
      setFetchedModels(res.models);
      if (res.models.length === 0) {
        setModelsError(t.settings.noModelsReturned);
        return;
      }

      const firstChat = res.models.find((m) => (m.kind ?? "chat") === "chat") ?? res.models[0];
      const firstEmbed = res.models.find((m) => m.kind === "embedding");
      if (firstChat && !triageModel.trim()) {
        setTriageModel(firstChat.id);
        clearFieldError("triageModel");
      }
      if (firstChat && !reasonerModel.trim()) {
        setReasonerModel(firstChat.id);
        clearFieldError("reasonerModel");
      }
      if (supportsEmbeddings && firstEmbed && !embeddingModel.trim()) {
        setEmbeddingModel(firstEmbed.id);
      }
    } catch (err) {
      if (probeSeqRef.current !== seq) return;
      setFetchedModels([]);
      setModelsError(err instanceof Error ? err.message : t.common.errorGeneric);
    } finally {
      if (probeSeqRef.current === seq) {
        setFetchingModels(false);
      }
    }
  };

  const handleTestConnection = async () => {
    setTestResult(null);
    const payload = buildProbePayload("test");
    if (!payload) return;

    const seq = ++probeSeqRef.current;
    setTestingConnection(true);
    try {
      const res = await api.settings.testProvider(payload);
      if (probeSeqRef.current !== seq) return;
      setTestResult(res);
    } catch (err) {
      if (probeSeqRef.current !== seq) return;
      setTestResult({
        ok: false,
        provider_type: providerType,
        endpoint: baseUrl.trim(),
        models_count: 0,
        latency_ms: 0,
        message: err instanceof Error ? err.message : t.common.errorGeneric,
      });
    } finally {
      if (probeSeqRef.current === seq) {
        setTestingConnection(false);
      }
    }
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

  const apiKeyHint =
    !isCreate && provider?.has_api_key
      ? t.settings.apiKeyConfiguredHint
      : isCustomCompatible || providerType === "ollama"
        ? t.settings.apiKeyOptionalHint
        : null;

  return (
    <ResponsiveDialog open={open} busy={submitting} onOpenChange={onOpenChange}>
      <ResponsiveDialogContent
        className="sm:max-w-lg"
        initialFocus={builtin ? baseUrlRef : nameRef}
      >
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
          <form
            id="ai-provider-form"
            onCompositionEnd={onFormCompositionEnd}
            onKeyDown={(e) => {
              if (
                e.key === "Enter" &&
                (e.metaKey || e.ctrlKey) &&
                !isImeComposing(e) &&
                !submitting
              ) {
                e.preventDefault();
                e.currentTarget.requestSubmit();
              }
            }}
            onSubmit={handleSubmit}
            noValidate
          >
            <FieldGroup className="gap-4">
              {isCreate ? (
                <Field data-disabled={submitting || undefined}>
                  <FieldTitle id="provider-preset-label">{t.settings.providerPresetLabel}</FieldTitle>
                  <ToggleGroup
                    size="sm"
                    variant="outline"
                    spacing={1}
                    disabled={submitting}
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
                <Field
                  data-invalid={errors.displayName ? true : undefined}
                  data-disabled={submitting || undefined}
                >
                  <FieldLabel htmlFor="ai-provider-name">{t.settings.providerNameField}</FieldLabel>
                  <Input
                    ref={nameRef}
                    id="ai-provider-name"
                    required
                    disabled={submitting}
                    placeholder={t.settings.providerNamePlaceholder}
                    value={displayName}
                    aria-invalid={Boolean(errors.displayName)}
                    aria-describedby={errors.displayName ? "ai-provider-name-error" : undefined}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={blockImeEnter}
                    onChange={(e) => {
                      setDisplayName(e.target.value);
                      setTouched((prev) =>
                        prev.displayName ? prev : { ...prev, displayName: true },
                      );
                      if (e.target.value.trim()) clearFieldError("displayName");
                    }}
                    onBlur={() => {
                      if (touched.displayName && !displayName.trim()) {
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

              <Field
                data-invalid={errors.baseUrl ? true : undefined}
                data-disabled={submitting || undefined}
              >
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
                  disabled={submitting}
                  placeholder={t.settings.customEndpointPlaceholder}
                  className="font-mono text-xs"
                  value={baseUrl}
                  aria-invalid={Boolean(errors.baseUrl)}
                  aria-describedby={
                    [
                      isCustomCompatible ? "ai-provider-base-url-hint" : null,
                      errors.baseUrl ? "ai-provider-base-url-error" : null,
                    ]
                      .filter(Boolean)
                      .join(" ") || undefined
                  }
                  onCompositionEnd={onCompositionEnd}
                  onKeyDown={blockImeEnter}
                  onChange={(e) => {
                    setBaseUrl(e.target.value);
                    setTouched((prev) => (prev.baseUrl ? prev : { ...prev, baseUrl: true }));
                    setTestResult(null);
                    setModelsError(null);
                    const val = e.target.value.trim();
                    if ((!isCustomCompatible && !val) || isValidHttpUrl(val)) {
                      clearFieldError("baseUrl");
                    }
                  }}
                  onBlur={() => {
                    if (!touched.baseUrl) return;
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

              <Field data-disabled={clearApiKey || submitting ? true : undefined}>
                <FieldLabel htmlFor="ai-provider-key">{t.settings.apiKeyField}</FieldLabel>
                <PasswordInput
                  ref={apiKeyRef}
                  id="ai-provider-key"
                  autoComplete="off"
                  disabled={clearApiKey || submitting}
                  aria-describedby={apiKeyHint ? "ai-provider-key-hint" : undefined}
                  inputClassName="font-mono text-xs"
                  value={apiKey}
                  onCompositionEnd={onCompositionEnd}
                  onKeyDown={blockImeEnter}
                  onChange={(e) => {
                    setApiKey(e.target.value);
                    setTestResult(null);
                    setModelsError(null);
                  }}
                />
                {apiKeyHint ? (
                  <FieldDescription id="ai-provider-key-hint">{apiKeyHint}</FieldDescription>
                ) : null}
              </Field>

              {!isCreate && provider?.has_api_key ? (
                <Field orientation="horizontal" data-disabled={submitting || undefined}>
                  <Checkbox
                    id="ai-provider-clear-key"
                    disabled={submitting}
                    checked={clearApiKey}
                    onCheckedChange={(checked) => {
                      const next = Boolean(checked);
                      setClearApiKey(next);
                      setTestResult(null);
                      setModelsError(null);
                      if (next) setApiKey("");
                    }}
                  />
                  <FieldLabel htmlFor="ai-provider-clear-key" className="font-normal">
                    {t.settings.clearApiKeyLabel}
                  </FieldLabel>
                </Field>
              ) : null}

              <div className="flex flex-wrap items-center gap-2">
                <ButtonGroup>
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    disabled={fetchingModels || testingConnection || submitting}
                    onClick={() => void handleFetchModels()}
                  >
                    {fetchingModels ? (
                      <Spinner data-icon="inline-start" />
                    ) : (
                      <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
                    )}
                    <span>
                      {fetchingModels ? t.settings.fetchingModels : t.settings.fetchModelsAction}
                    </span>
                  </Button>

                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    disabled={testingConnection || fetchingModels || submitting}
                    onClick={() => void handleTestConnection()}
                  >
                    {testingConnection ? (
                      <Spinner data-icon="inline-start" />
                    ) : (
                      <PlugZapIcon data-icon="inline-start" aria-hidden="true" />
                    )}
                    <span>
                      {testingConnection
                        ? t.settings.testingConnection
                        : t.settings.testConnectionAction}
                    </span>
                  </Button>
                </ButtonGroup>

                {fetchedModels.length > 0 ? (
                  <Badge variant="secondary" className="tabular-nums">
                    {interpolate(t.settings.modelsLoadedBadge, {
                      count: formatNumber(fetchedModels.length, locale),
                    })}
                  </Badge>
                ) : null}
              </div>

              {modelsError ? (
                <Alert variant="destructive">
                  <CircleAlertIcon aria-hidden="true" />
                  <AlertTitle>{t.settings.fetchModelsFailedTitle}</AlertTitle>
                  <AlertDescription>{modelsError}</AlertDescription>
                </Alert>
              ) : null}

              {testResult ? (
                <Alert
                  variant={testResult.ok ? "default" : "destructive"}
                  role={testResult.ok ? "status" : "alert"}
                >
                  {testResult.ok ? (
                    <CircleCheckIcon aria-hidden="true" />
                  ) : (
                    <CircleAlertIcon aria-hidden="true" />
                  )}
                  <AlertTitle className="tabular-nums">
                    {testResult.ok
                      ? interpolate(t.settings.connectionVerifiedTitle, {
                          ms: formatNumber(testResult.latency_ms, locale),
                        })
                      : t.settings.connectionFailedTitle}
                  </AlertTitle>
                  <AlertDescription>
                    {testResult.ok
                      ? testResult.model
                        ? interpolate(t.settings.connectionVerifiedModelDetail, {
                            model: testResult.model,
                          })
                        : interpolate(t.settings.connectionVerifiedCountDetail, {
                            count: formatNumber(testResult.models_count, locale),
                          })
                      : testResult.message}
                  </AlertDescription>
                </Alert>
              ) : null}

              <FieldGroup className="grid gap-4 sm:grid-cols-2">
                <Field
                  data-invalid={errors.triageModel ? true : undefined}
                  data-disabled={submitting || undefined}
                >
                  <FieldLabel htmlFor="ai-provider-triage">{t.settings.triageModelField}</FieldLabel>
                  <ModelPickerInput
                    id="ai-provider-triage"
                    inputRef={triageRef}
                    required
                    disabled={submitting}
                    value={triageModel}
                    invalid={Boolean(errors.triageModel)}
                    describedBy={errors.triageModel ? "ai-provider-triage-error" : undefined}
                    models={fetchedModels}
                    preferKind="chat"
                    onCompositionEnd={onCompositionEnd}
                    blockImeEnter={blockImeEnter}
                    onChange={(next) => {
                      setTriageModel(next);
                      setTouched((prev) =>
                        prev.triageModel ? prev : { ...prev, triageModel: true },
                      );
                      setTestResult(null);
                      if (next.trim()) clearFieldError("triageModel");
                    }}
                    onBlur={() => {
                      if (touched.triageModel && !triageModel.trim()) {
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

                <Field
                  data-invalid={errors.reasonerModel ? true : undefined}
                  data-disabled={submitting || undefined}
                >
                  <FieldLabel htmlFor="ai-provider-reasoner">
                    {t.settings.reasonerModelField}
                  </FieldLabel>
                  <ModelPickerInput
                    id="ai-provider-reasoner"
                    inputRef={reasonerRef}
                    required
                    disabled={submitting}
                    value={reasonerModel}
                    invalid={Boolean(errors.reasonerModel)}
                    describedBy={errors.reasonerModel ? "ai-provider-reasoner-error" : undefined}
                    models={fetchedModels}
                    preferKind="chat"
                    onCompositionEnd={onCompositionEnd}
                    blockImeEnter={blockImeEnter}
                    onChange={(next) => {
                      setReasonerModel(next);
                      setTouched((prev) =>
                        prev.reasonerModel ? prev : { ...prev, reasonerModel: true },
                      );
                      setTestResult(null);
                      if (next.trim()) clearFieldError("reasonerModel");
                    }}
                    onBlur={() => {
                      if (touched.reasonerModel && !reasonerModel.trim()) {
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
              </FieldGroup>

              <Field data-disabled={!supportsEmbeddings || submitting ? true : undefined}>
                <FieldLabel htmlFor="ai-provider-embed">
                  {t.settings.embeddingModelField}
                </FieldLabel>
                <ModelPickerInput
                  id="ai-provider-embed"
                  disabled={!supportsEmbeddings || submitting}
                  describedBy="ai-provider-embed-hint"
                  value={supportsEmbeddings ? embeddingModel : ""}
                  models={fetchedModels}
                  preferKind="embedding"
                  onCompositionEnd={onCompositionEnd}
                  blockImeEnter={blockImeEnter}
                  onChange={setEmbeddingModel}
                />
                <FieldDescription id="ai-provider-embed-hint">
                  {supportsEmbeddings
                    ? t.settings.embeddingOptionalHint
                    : t.settings.embeddingUnsupportedHint}
                </FieldDescription>
              </Field>

              <Separator />

              <FieldSet className="gap-3">
                <FieldLegend variant="label">{t.settings.providerStatusLegend}</FieldLegend>
                <FieldGroup className="gap-3">
                  <Field
                    orientation="horizontal"
                    className="items-center justify-between"
                    data-disabled={submitting || undefined}
                  >
                    <FieldLabel htmlFor="ai-provider-enabled">{t.settings.enabledLabel}</FieldLabel>
                    <Switch
                      id="ai-provider-enabled"
                      disabled={submitting}
                      checked={enabled}
                      onCheckedChange={(checked) => {
                        setEnabled(checked);
                        if (!checked) setIsDefault(false);
                      }}
                    />
                  </Field>

                  <Field
                    orientation="horizontal"
                    className="items-center justify-between"
                    data-disabled={submitting || undefined}
                  >
                    <FieldLabel htmlFor="ai-provider-default">
                      {t.settings.defaultProviderLabel}
                    </FieldLabel>
                    <Switch
                      id="ai-provider-default"
                      disabled={submitting}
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
          <KbdGroup className="me-auto hidden self-center sm:inline-flex">
            {SUBMIT_SHORTCUT_KEYS.map((key) => (
              <Kbd key={key}>{key}</Kbd>
            ))}
          </KbdGroup>
          <Button type="submit" form="ai-provider-form" variant="brand" disabled={submitting}>
            {submitting ? <Spinner data-icon="inline-start" /> : null}
            <span>{isCreate ? t.common.create : t.common.save}</span>
          </Button>
        </ResponsiveDialogFooter>
      </ResponsiveDialogContent>
    </ResponsiveDialog>
  );
}
