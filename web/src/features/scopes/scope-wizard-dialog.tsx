import * as React from "react";
import { SlidersHorizontalIcon } from "lucide-react";
import {
  ResponsiveDialog,
  ResponsiveDialogBody,
  ResponsiveDialogContent,
  ResponsiveDialogDescription,
  ResponsiveDialogFooter,
  ResponsiveDialogHeader,
  ResponsiveDialogTitle,
} from "@/components/responsive-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupText,
} from "@/components/ui/input-group";
import {
  Questionnaire,
  QuestionnaireActions,
  QuestionnaireChoice,
  QuestionnaireChoiceDescription,
  QuestionnaireChoices,
  QuestionnaireDescription,
  QuestionnaireError,
  QuestionnaireItem,
  QuestionnaireNext,
  QuestionnairePrevious,
  QuestionnaireProgress,
  QuestionnaireSkip,
  QuestionnaireSubmit,
  QuestionnaireTextarea,
  QuestionnaireTitle,
} from "@/components/ui/questionnaire";
import { Spinner } from "@/components/ui/spinner";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import { useMenuDialogFocusHandoff } from "@/hooks/use-menu-dialog-focus-handoff";
import { interpolate, useI18n } from "@/i18n/context";
import { formatNumber } from "@/i18n/formatters";
import type { GroupReplyPolicy, ReplyLength, ReplyTone, ScopeDTO, ThreadMode } from "@/lib/api";
import {
  MAX_CUSTOM_PROMPT_CHARS,
  normalizeScopeForEdit,
  type ScopeRelationRole,
} from "./scope-reply-form";

type StylePresetId =
  | "concise_professional"
  | "friendly_natural"
  | "warm_casual"
  | "detailed_formal";

const RELATION_PRESETS: ReadonlyArray<{
  role: ScopeRelationRole;
  pronouns: "anh_em" | "chi_em" | "em_anh" | "minh_ban" | "neutral";
}> = [
  { role: "client", pronouns: "em_anh" },
  { role: "boss", pronouns: "em_anh" },
  { role: "colleague", pronouns: "minh_ban" },
  { role: "vendor", pronouns: "anh_em" },
  { role: "partner", pronouns: "anh_em" },
  { role: "personal", pronouns: "minh_ban" },
  { role: "contact", pronouns: "neutral" },
];

const STYLE_PRESET_MAP: Record<StylePresetId, { tone: ReplyTone; length: ReplyLength }> = {
  concise_professional: { tone: "professional", length: "short" },
  friendly_natural: { tone: "natural", length: "medium" },
  warm_casual: { tone: "casual", length: "short" },
  detailed_formal: { tone: "professional", length: "detailed" },
};

function inferStylePreset(scope: ScopeDTO): StylePresetId {
  if (scope.reply_tone === "professional" && scope.reply_length === "detailed") {
    return "detailed_formal";
  }
  if (scope.reply_tone === "professional" || scope.reply_tone === "concise") {
    return "concise_professional";
  }
  if (scope.reply_tone === "casual" || scope.reply_tone === "warm") {
    return "warm_casual";
  }
  return "friendly_natural";
}

function isThreadMode(val: string): val is ThreadMode {
  return val === "ignore" || val === "observe" || val === "copilot" || val === "autonomous";
}

function isGroupPolicy(val: string): val is GroupReplyPolicy {
  return val === "all" || val === "mentions_or_questions" || val === "mentions_only";
}

function isStylePreset(val: string): val is StylePresetId {
  return (
    val === "concise_professional" ||
    val === "friendly_natural" ||
    val === "warm_casual" ||
    val === "detailed_formal"
  );
}

export interface ScopeWizardDialogProps {
  scope: ScopeDTO | null;
  threadLabel: string;
  saving: boolean;
  onClose: () => void;
  onSave: (next: ScopeDTO) => Promise<void>;
  onOpenFullForm: (scope: ScopeDTO) => void;
}

export function ScopeWizardDialog({
  scope,
  threadLabel,
  saving,
  onClose,
  onSave,
  onOpenFullForm,
}: ScopeWizardDialogProps) {
  const { locale, t } = useI18n();
  const { onCompositionEnd, isImeComposing } = useImeEnterGuard();
  const normalized = React.useMemo(
    () => (scope ? normalizeScopeForEdit(scope) : null),
    [scope],
  );
  const isGroup = normalized?.thread_type === "group";

  const initialStyle = normalized ? inferStylePreset(normalized) : "friendly_natural";
  const initialRelation: ScopeRelationRole = normalized
    ? (RELATION_PRESETS.find((r) => r.role === normalized.relation_role)?.role ?? "contact")
    : "contact";

  const [activeStep, setActiveStep] = React.useState("mode");
  const [draftPrompt, setDraftPrompt] = React.useState(normalized?.custom_prompt ?? "");
  const promptSkippedRef = React.useRef(false);
  const formRef = React.useRef<HTMLFormElement | null>(null);
  const fullFormBtnRef = React.useRef<HTMLButtonElement | null>(null);
  const { runDialogAction: runFullFormHandoff, menuFinalFocus: wizardFinalFocus } =
    useMenuDialogFocusHandoff();

  const isOpen = normalized !== null;
  const scopeIdentity = normalized
    ? `${normalized.account_id}:${normalized.thread_id}:${normalized.thread_type}`
    : "";
  const initialCustomPrompt = normalized?.custom_prompt ?? "";
  React.useEffect(() => {
    setActiveStep("mode");
    setDraftPrompt(initialCustomPrompt);
    promptSkippedRef.current = false;
  }, [isOpen, scopeIdentity, initialCustomPrompt]);

  const buildDraftScope = React.useCallback(
    (formEl: HTMLFormElement | null): ScopeDTO | null => {
      if (!normalized) return null;
      const formData = formEl ? new FormData(formEl) : null;
      const rawMode = String(formData?.get("mode") ?? "");
      const rawStyle = String(formData?.get("style") ?? "");

      const nextMode: ThreadMode = isThreadMode(rawMode) ? rawMode : normalized.mode;
      const styleSpec = isStylePreset(rawStyle)
        ? STYLE_PRESET_MAP[rawStyle]
        : {
            tone: normalized.reply_tone ?? "natural",
            length: normalized.reply_length ?? "medium",
          };

      let nextScope: ScopeDTO = {
        ...normalized,
        mode: nextMode,
        reply_tone: styleSpec.tone,
        reply_length: styleSpec.length,
        custom_prompt: promptSkippedRef.current ? normalized.custom_prompt : draftPrompt.trim(),
      };

      if (isGroup) {
        const rawPolicy = String(formData?.get("group_policy") ?? "");
        if (isGroupPolicy(rawPolicy)) {
          nextScope = { ...nextScope, group_reply_policy: rawPolicy };
        }
      } else {
        const rawRelation = String(formData?.get("relation") ?? "");
        const matchedRelation = RELATION_PRESETS.find((r) => r.role === rawRelation);
        if (matchedRelation) {
          nextScope = {
            ...nextScope,
            relation_role: matchedRelation.role,
            pronouns_profile:
              matchedRelation.role === normalized.relation_role && normalized.pronouns_profile
                ? normalized.pronouns_profile
                : matchedRelation.pronouns,
          };
        }
      }
      return nextScope;
    },
    [draftPrompt, isGroup, normalized],
  );

  const submitCurrentForm = React.useCallback(
    async (formEl: HTMLFormElement | null = formRef.current) => {
      if (!normalized || saving) return;
      const nextScope = buildDraftScope(formEl);
      if (!nextScope) return;
      try {
        await onSave(nextScope);
      } finally {
        promptSkippedRef.current = false;
      }
    },
    [buildDraftScope, normalized, onSave, saving],
  );

  const handleSubmit = async (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    await submitCurrentForm(event.currentTarget);
  };

  return (
    <ResponsiveDialog
      open={normalized !== null}
      busy={saving}
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <ResponsiveDialogContent
        className="sm:max-w-lg"
        initialFocus={() =>
          formRef.current?.querySelector<HTMLElement>(
            'input:checked, input:not([disabled]), textarea:not([disabled])',
          ) ??
          fullFormBtnRef.current ??
          false
        }
        finalFocus={wizardFinalFocus}
      >
        <ResponsiveDialogHeader>
          <div className="flex flex-wrap items-center gap-2">
            <ResponsiveDialogTitle>{t.scopes.guidedSetupTitle}</ResponsiveDialogTitle>
            {threadLabel ? (
              <Badge variant="secondary" className="max-w-52">
                <span className="truncate">{threadLabel}</span>
              </Badge>
            ) : null}
          </div>
          <ResponsiveDialogDescription>
            {t.scopes.guidedSetupDescription}
          </ResponsiveDialogDescription>
        </ResponsiveDialogHeader>

        {normalized ? (
          <Questionnaire
            ref={formRef}
            key={scopeIdentity}
            defaultItem="mode"
            shortcuts="numbers"
            className="flex min-h-0 flex-1 flex-col gap-0"
            onItemChange={setActiveStep}
            onCompositionEnd={onCompositionEnd}
            onKeyDownCapture={(e) => {
              if (saving) {
                e.preventDefault();
                e.stopPropagation();
              }
            }}
            onKeyDown={(e) => {
              if (
                activeStep === "custom_prompt" &&
                e.key === "Enter" &&
                (e.metaKey || e.ctrlKey) &&
                !e.altKey &&
                !e.shiftKey &&
                !isImeComposing(e)
              ) {
                e.preventDefault();
                if (!saving) {
                  promptSkippedRef.current = false;
                  e.currentTarget.requestSubmit();
                }
              }
            }}
            onSubmit={(e) => void handleSubmit(e)}
          >
            <ResponsiveDialogBody>
              <div className="flex flex-col gap-6">
                <div className="flex items-center justify-between gap-2">
                  <QuestionnaireProgress />
                  <Button
                    ref={fullFormBtnRef}
                    type="button"
                    variant="ghost"
                    size="xs"
                    disabled={saving}
                    onClick={() => {
                      promptSkippedRef.current = false;
                      const merged = buildDraftScope(formRef.current) ?? normalized;
                      runFullFormHandoff(() => onOpenFullForm(merged));
                    }}
                  >
                    <SlidersHorizontalIcon data-icon="inline-start" aria-hidden="true" />
                    <span>{t.scopes.wizardOpenFullForm}</span>
                  </Button>
                </div>

              <QuestionnaireItem name="mode" required>
                <QuestionnaireTitle>{t.scopes.wizardStepModeTitle}</QuestionnaireTitle>
                <QuestionnaireDescription>
                  {t.scopes.wizardStepModeDescription}
                </QuestionnaireDescription>
                <QuestionnaireChoices>
                  <QuestionnaireChoice
                    value="observe"
                    disabled={saving}
                    defaultChecked={normalized.mode === "observe"}
                  >
                    <span className="font-medium">{t.scopes.modeObserve}</span>
                    <QuestionnaireChoiceDescription>
                      {t.scopes.modeHints.observe}
                    </QuestionnaireChoiceDescription>
                  </QuestionnaireChoice>
                  <QuestionnaireChoice
                    value="copilot"
                    disabled={saving}
                    defaultChecked={normalized.mode === "copilot"}
                  >
                    <span className="font-medium">{t.scopes.modeCopilot}</span>
                    <QuestionnaireChoiceDescription>
                      {t.scopes.modeHints.copilot}
                    </QuestionnaireChoiceDescription>
                  </QuestionnaireChoice>
                  <QuestionnaireChoice
                    value="autonomous"
                    disabled={saving}
                    defaultChecked={normalized.mode === "autonomous"}
                  >
                    <span className="font-medium">{t.scopes.modeAutonomous}</span>
                    <QuestionnaireChoiceDescription>
                      {t.scopes.modeHints.autonomous}
                    </QuestionnaireChoiceDescription>
                  </QuestionnaireChoice>
                  <QuestionnaireChoice
                    value="ignore"
                    disabled={saving}
                    defaultChecked={normalized.mode === "ignore"}
                  >
                    <span className="font-medium">{t.scopes.modeIgnore}</span>
                    <QuestionnaireChoiceDescription>
                      {t.scopes.modeHints.ignore}
                    </QuestionnaireChoiceDescription>
                  </QuestionnaireChoice>
                </QuestionnaireChoices>
                <QuestionnaireError />
              </QuestionnaireItem>

              {isGroup ? (
                <QuestionnaireItem name="group_policy" required>
                  <QuestionnaireTitle>{t.scopes.wizardStepGroupTitle}</QuestionnaireTitle>
                  <QuestionnaireDescription>
                    {t.scopes.wizardStepGroupDescription}
                  </QuestionnaireDescription>
                  <QuestionnaireChoices>
                    <QuestionnaireChoice
                      value="mentions_only"
                      disabled={saving}
                      defaultChecked={normalized.group_reply_policy === "mentions_only"}
                    >
                      <span className="font-medium">
                        {t.scopes.groupReplyPolicies.mentions_only}
                      </span>
                    </QuestionnaireChoice>
                    <QuestionnaireChoice
                      value="mentions_or_questions"
                      disabled={saving}
                      defaultChecked={normalized.group_reply_policy === "mentions_or_questions"}
                    >
                      <span className="font-medium">
                        {t.scopes.groupReplyPolicies.mentions_or_questions}
                      </span>
                    </QuestionnaireChoice>
                    <QuestionnaireChoice
                      value="all"
                      disabled={saving}
                      defaultChecked={normalized.group_reply_policy === "all"}
                    >
                      <span className="font-medium">{t.scopes.groupReplyPolicies.all}</span>
                    </QuestionnaireChoice>
                  </QuestionnaireChoices>
                  <QuestionnaireError />
                </QuestionnaireItem>
              ) : (
                <QuestionnaireItem name="relation" required>
                  <QuestionnaireTitle>{t.scopes.wizardStepRelationTitle}</QuestionnaireTitle>
                  <QuestionnaireDescription>
                    {t.scopes.wizardStepRelationDescription}
                  </QuestionnaireDescription>
                  <QuestionnaireChoices>
                    {RELATION_PRESETS.map((preset) => (
                      <QuestionnaireChoice
                        key={preset.role}
                        value={preset.role}
                        disabled={saving}
                        defaultChecked={initialRelation === preset.role}
                      >
                        <span className="font-medium">{t.scopes.roles[preset.role]}</span>
                        <QuestionnaireChoiceDescription>
                          {t.scopes.pronouns[preset.pronouns]}
                        </QuestionnaireChoiceDescription>
                      </QuestionnaireChoice>
                    ))}
                  </QuestionnaireChoices>
                  <QuestionnaireError />
                </QuestionnaireItem>
              )}

              <QuestionnaireItem name="style" required>
                <QuestionnaireTitle>{t.scopes.wizardStepStyleTitle}</QuestionnaireTitle>
                <QuestionnaireDescription>
                  {t.scopes.wizardStepStyleDescription}
                </QuestionnaireDescription>
                <QuestionnaireChoices>
                  <QuestionnaireChoice
                    value="concise_professional"
                    disabled={saving}
                    defaultChecked={initialStyle === "concise_professional"}
                  >
                    <span className="font-medium">
                      {t.scopes.wizardStyles.conciseProfessional}
                    </span>
                    <QuestionnaireChoiceDescription>
                      {t.scopes.wizardStyles.conciseProfessionalDesc}
                    </QuestionnaireChoiceDescription>
                  </QuestionnaireChoice>
                  <QuestionnaireChoice
                    value="friendly_natural"
                    disabled={saving}
                    defaultChecked={initialStyle === "friendly_natural"}
                  >
                    <span className="font-medium">{t.scopes.wizardStyles.friendlyNatural}</span>
                    <QuestionnaireChoiceDescription>
                      {t.scopes.wizardStyles.friendlyNaturalDesc}
                    </QuestionnaireChoiceDescription>
                  </QuestionnaireChoice>
                  <QuestionnaireChoice
                    value="warm_casual"
                    disabled={saving}
                    defaultChecked={initialStyle === "warm_casual"}
                  >
                    <span className="font-medium">{t.scopes.wizardStyles.warmCasual}</span>
                    <QuestionnaireChoiceDescription>
                      {t.scopes.wizardStyles.warmCasualDesc}
                    </QuestionnaireChoiceDescription>
                  </QuestionnaireChoice>
                  <QuestionnaireChoice
                    value="detailed_formal"
                    disabled={saving}
                    defaultChecked={initialStyle === "detailed_formal"}
                  >
                    <span className="font-medium">{t.scopes.wizardStyles.detailedFormal}</span>
                    <QuestionnaireChoiceDescription>
                      {t.scopes.wizardStyles.detailedFormalDesc}
                    </QuestionnaireChoiceDescription>
                  </QuestionnaireChoice>
                </QuestionnaireChoices>
                <QuestionnaireError />
              </QuestionnaireItem>

              <QuestionnaireItem
                name="custom_prompt"
                onStatusChange={(status) => {
                  promptSkippedRef.current = status === "skipped";
                }}
              >
                <QuestionnaireTitle>{t.scopes.wizardStepContextTitle}</QuestionnaireTitle>
                <QuestionnaireDescription>
                  {t.scopes.wizardStepContextDescription}
                </QuestionnaireDescription>
                <QuestionnaireChoices>
                  <InputGroup data-disabled={saving ? "true" : undefined}>
                    <QuestionnaireTextarea
                      aria-label={t.scopes.wizardContextInputLabel}
                      placeholder={t.scopes.wizardContextInputPlaceholder}
                      disabled={saving}
                      rows={4}
                      className="min-h-24"
                      value={draftPrompt}
                      onChange={(e) => {
                        setDraftPrompt(e.target.value);
                        promptSkippedRef.current = false;
                      }}
                      maxLength={MAX_CUSTOM_PROMPT_CHARS}
                    />
                    <InputGroupAddon align="block-end" className="justify-between pt-0">
                      <InputGroupText className="tabular-nums">
                        {interpolate(t.scopes.customPromptCounter, {
                          count: formatNumber(draftPrompt.length, locale),
                          max: formatNumber(MAX_CUSTOM_PROMPT_CHARS, locale),
                        })}
                      </InputGroupText>
                      {draftPrompt.length > 0 ? (
                        <InputGroupButton
                          type="button"
                          size="xs"
                          disabled={saving}
                          onClick={() => {
                            setDraftPrompt("");
                            promptSkippedRef.current = false;
                          }}
                        >
                          {t.common.clear}
                        </InputGroupButton>
                      ) : null}
                    </InputGroupAddon>
                  </InputGroup>
                </QuestionnaireChoices>
              </QuestionnaireItem>
              </div>
            </ResponsiveDialogBody>

            <ResponsiveDialogFooter>
              <QuestionnaireActions>
                <QuestionnairePrevious disabled={saving} />
                <QuestionnaireSkip
                  disabled={saving}
                  onClick={() => {
                    if (saving) return;
                    promptSkippedRef.current = true;
                    if (activeStep === "custom_prompt") {
                      formRef.current?.requestSubmit();
                    }
                  }}
                />
                <QuestionnaireNext disabled={saving} />
                <QuestionnaireSubmit
                  disabled={saving}
                  onClick={(e) => {
                    promptSkippedRef.current = false;
                    if (activeStep === "custom_prompt" && !draftPrompt.trim()) {
                      e.preventDefault();
                      void submitCurrentForm(formRef.current);
                    }
                  }}
                >
                  {saving ? <Spinner data-icon="inline-start" /> : null}
                  <span>{t.common.save}</span>
                </QuestionnaireSubmit>
              </QuestionnaireActions>
            </ResponsiveDialogFooter>
          </Questionnaire>
        ) : null}
      </ResponsiveDialogContent>
    </ResponsiveDialog>
  );
}
