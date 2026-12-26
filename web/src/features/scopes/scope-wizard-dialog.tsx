import * as React from "react";
import { SlidersHorizontalIcon } from "lucide-react";
import {
  ResponsiveDialog,
  ResponsiveDialogBody,
  ResponsiveDialogContent,
  ResponsiveDialogDescription,
  ResponsiveDialogHeader,
  ResponsiveDialogTitle,
} from "@/components/responsive-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Questionnaire,
  QuestionnaireActions,
  QuestionnaireChoice,
  QuestionnaireChoiceDescription,
  QuestionnaireChoices,
  QuestionnaireDescription,
  QuestionnaireError,
  QuestionnaireInput,
  QuestionnaireItem,
  QuestionnaireNext,
  QuestionnairePrevious,
  QuestionnaireProgress,
  QuestionnaireSkip,
  QuestionnaireSubmit,
  QuestionnaireTitle,
} from "@/components/ui/questionnaire";
import { Spinner } from "@/components/ui/spinner";
import { useI18n } from "@/i18n/context";
import type { GroupReplyPolicy, ReplyLength, ReplyTone, ScopeDTO, ThreadMode } from "@/lib/api";
import { normalizeScopeForEdit } from "./scope-reply-form";

type StylePresetId =
  | "concise_professional"
  | "friendly_natural"
  | "warm_casual"
  | "detailed_formal";

const RELATION_PRESETS: ReadonlyArray<{
  role: "client" | "boss" | "colleague" | "partner" | "personal" | "contact";
  pronouns: "anh_em" | "chi_em" | "em_anh" | "minh_ban" | "neutral";
}> = [
  { role: "client", pronouns: "em_anh" },
  { role: "boss", pronouns: "em_anh" },
  { role: "colleague", pronouns: "minh_ban" },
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
  const { t } = useI18n();
  const normalized = React.useMemo(
    () => (scope ? normalizeScopeForEdit(scope) : null),
    [scope],
  );
  const isGroup = normalized?.thread_type === "group";

  const items = React.useMemo(
    () =>
      isGroup
        ? ([
            { name: "mode", required: true },
            { name: "group_policy", required: true },
            { name: "style", required: true },
            { name: "custom_prompt", required: false },
          ] as const)
        : ([
            { name: "mode", required: true },
            { name: "relation", required: true },
            { name: "style", required: true },
            { name: "custom_prompt", required: false },
          ] as const),
    [isGroup],
  );

  const initialStyle = normalized ? inferStylePreset(normalized) : "friendly_natural";
  const initialRelation = normalized
    ? (RELATION_PRESETS.find((r) => r.role === normalized.relation_role)?.role ?? "contact")
    : "contact";

  const handleSubmit = async (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!normalized || saving) return;

    const formData = new FormData(event.currentTarget);
    const rawMode = String(formData.get("mode") ?? "");
    const rawStyle = String(formData.get("style") ?? "");
    const rawPrompt = formData.get("custom_prompt");

    const nextMode: ThreadMode = isThreadMode(rawMode) ? rawMode : normalized.mode;
    const styleSpec = isStylePreset(rawStyle)
      ? STYLE_PRESET_MAP[rawStyle]
      : { tone: normalized.reply_tone ?? "natural", length: normalized.reply_length ?? "medium" };

    let nextScope: ScopeDTO = {
      ...normalized,
      mode: nextMode,
      reply_tone: styleSpec.tone,
      reply_length: styleSpec.length,
      custom_prompt: typeof rawPrompt === "string" ? rawPrompt.trim() : normalized.custom_prompt,
    };

    if (isGroup) {
      const rawPolicy = String(formData.get("group_policy") ?? "");
      if (isGroupPolicy(rawPolicy)) {
        nextScope = { ...nextScope, group_reply_policy: rawPolicy };
      }
    } else {
      const rawRelation = String(formData.get("relation") ?? "");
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

    await onSave(nextScope);
  };

  return (
    <ResponsiveDialog
      open={normalized !== null}
      busy={saving}
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <ResponsiveDialogContent className="sm:max-w-lg">
        <ResponsiveDialogHeader>
          <div className="flex flex-wrap items-center gap-2 pe-10">
            <ResponsiveDialogTitle>{t.scopes.guidedSetupTitle}</ResponsiveDialogTitle>
            {threadLabel ? (
              <Badge variant="secondary" className="max-w-52 truncate">
                {threadLabel}
              </Badge>
            ) : null}
          </div>
          <ResponsiveDialogDescription>
            {t.scopes.guidedSetupDescription}
          </ResponsiveDialogDescription>
        </ResponsiveDialogHeader>

        <ResponsiveDialogBody>
          {normalized ? (
            <Questionnaire
              key={`${normalized.account_id}:${normalized.thread_id}:${normalized.thread_type}`}
              defaultItem="mode"
              items={items}
              shortcuts="numbers"
              onSubmit={(e) => void handleSubmit(e)}
            >
              <div className="flex items-center justify-between gap-2">
                <QuestionnaireProgress />
                <Button
                  type="button"
                  variant="ghost"
                  size="xs"
                  disabled={saving}
                  onClick={() => onOpenFullForm(normalized)}
                >
                  <SlidersHorizontalIcon data-icon="inline-start" aria-hidden="true" />
                  <span>{t.scopes.wizardOpenFullForm}</span>
                </Button>
              </div>

              <QuestionnaireItem name="mode" required disabled={saving}>
                <QuestionnaireTitle>{t.scopes.wizardStepModeTitle}</QuestionnaireTitle>
                <QuestionnaireDescription>
                  {t.scopes.wizardStepModeDescription}
                </QuestionnaireDescription>
                <QuestionnaireChoices>
                  <QuestionnaireChoice
                    value="observe"
                    defaultChecked={normalized.mode === "observe"}
                  >
                    <span className="font-medium">{t.scopes.modeObserve}</span>
                    <QuestionnaireChoiceDescription>
                      {t.scopes.modeHints.observe}
                    </QuestionnaireChoiceDescription>
                  </QuestionnaireChoice>
                  <QuestionnaireChoice
                    value="copilot"
                    defaultChecked={normalized.mode === "copilot"}
                  >
                    <span className="font-medium">{t.scopes.modeCopilot}</span>
                    <QuestionnaireChoiceDescription>
                      {t.scopes.modeHints.copilot}
                    </QuestionnaireChoiceDescription>
                  </QuestionnaireChoice>
                  <QuestionnaireChoice
                    value="autonomous"
                    defaultChecked={normalized.mode === "autonomous"}
                  >
                    <span className="font-medium">{t.scopes.modeAutonomous}</span>
                    <QuestionnaireChoiceDescription>
                      {t.scopes.modeHints.autonomous}
                    </QuestionnaireChoiceDescription>
                  </QuestionnaireChoice>
                  <QuestionnaireChoice
                    value="ignore"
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
                <QuestionnaireItem name="group_policy" required disabled={saving}>
                  <QuestionnaireTitle>{t.scopes.wizardStepGroupTitle}</QuestionnaireTitle>
                  <QuestionnaireDescription>
                    {t.scopes.wizardStepGroupDescription}
                  </QuestionnaireDescription>
                  <QuestionnaireChoices>
                    <QuestionnaireChoice
                      value="mentions_only"
                      defaultChecked={normalized.group_reply_policy === "mentions_only"}
                    >
                      <span className="font-medium">
                        {t.scopes.groupReplyPolicies.mentions_only}
                      </span>
                    </QuestionnaireChoice>
                    <QuestionnaireChoice
                      value="mentions_or_questions"
                      defaultChecked={normalized.group_reply_policy === "mentions_or_questions"}
                    >
                      <span className="font-medium">
                        {t.scopes.groupReplyPolicies.mentions_or_questions}
                      </span>
                    </QuestionnaireChoice>
                    <QuestionnaireChoice
                      value="all"
                      defaultChecked={normalized.group_reply_policy === "all"}
                    >
                      <span className="font-medium">{t.scopes.groupReplyPolicies.all}</span>
                    </QuestionnaireChoice>
                  </QuestionnaireChoices>
                  <QuestionnaireError />
                </QuestionnaireItem>
              ) : (
                <QuestionnaireItem name="relation" required disabled={saving}>
                  <QuestionnaireTitle>{t.scopes.wizardStepRelationTitle}</QuestionnaireTitle>
                  <QuestionnaireDescription>
                    {t.scopes.wizardStepRelationDescription}
                  </QuestionnaireDescription>
                  <QuestionnaireChoices>
                    {RELATION_PRESETS.map((preset) => (
                      <QuestionnaireChoice
                        key={preset.role}
                        value={preset.role}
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

              <QuestionnaireItem name="style" required disabled={saving}>
                <QuestionnaireTitle>{t.scopes.wizardStepStyleTitle}</QuestionnaireTitle>
                <QuestionnaireDescription>
                  {t.scopes.wizardStepStyleDescription}
                </QuestionnaireDescription>
                <QuestionnaireChoices>
                  <QuestionnaireChoice
                    value="concise_professional"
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
                    defaultChecked={initialStyle === "friendly_natural"}
                  >
                    <span className="font-medium">{t.scopes.wizardStyles.friendlyNatural}</span>
                    <QuestionnaireChoiceDescription>
                      {t.scopes.wizardStyles.friendlyNaturalDesc}
                    </QuestionnaireChoiceDescription>
                  </QuestionnaireChoice>
                  <QuestionnaireChoice
                    value="warm_casual"
                    defaultChecked={initialStyle === "warm_casual"}
                  >
                    <span className="font-medium">{t.scopes.wizardStyles.warmCasual}</span>
                    <QuestionnaireChoiceDescription>
                      {t.scopes.wizardStyles.warmCasualDesc}
                    </QuestionnaireChoiceDescription>
                  </QuestionnaireChoice>
                  <QuestionnaireChoice
                    value="detailed_formal"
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

              <QuestionnaireItem name="custom_prompt" disabled={saving}>
                <QuestionnaireTitle>{t.scopes.wizardStepContextTitle}</QuestionnaireTitle>
                <QuestionnaireDescription>
                  {t.scopes.wizardStepContextDescription}
                </QuestionnaireDescription>
                <QuestionnaireChoices>
                  <QuestionnaireInput
                    aria-label={t.scopes.wizardContextInputLabel}
                    placeholder={t.scopes.wizardContextInputPlaceholder}
                    defaultValue={normalized.custom_prompt ?? ""}
                    maxLength={4000}
                  />
                </QuestionnaireChoices>
                <QuestionnaireError />
              </QuestionnaireItem>

              <QuestionnaireActions>
                <QuestionnairePrevious disabled={saving} />
                <QuestionnaireSkip disabled={saving} />
                <QuestionnaireNext disabled={saving} />
                <QuestionnaireSubmit disabled={saving}>
                  {saving ? <Spinner data-icon="inline-start" /> : null}
                  <span>{t.common.save}</span>
                </QuestionnaireSubmit>
              </QuestionnaireActions>
            </Questionnaire>
          ) : null}
        </ResponsiveDialogBody>
      </ResponsiveDialogContent>
    </ResponsiveDialog>
  );
}
