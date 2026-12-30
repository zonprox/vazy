import * as React from "react";
import { cn } from "cn";
import { BellRingIcon, ShieldCheckIcon, UserCheckIcon, ZapIcon } from "lucide-react";
import { TimeInput } from "@/components/time-input";
import {
  Accordion,
  AccordionContent,
  AccordionItem,
  AccordionTrigger,
} from "@/components/ui/accordion";
import { Badge } from "@/components/ui/badge";
import {
  Field,
  FieldContent,
  FieldDescription,
  FieldError,
  FieldGroup,
  FieldLabel,
  FieldLegend,
  FieldSet,
  FieldTitle,
} from "@/components/ui/field";
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupText,
  InputGroupTextarea,
} from "@/components/ui/input-group";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Separator } from "@/components/ui/separator";
import { Slider } from "@/components/ui/slider";
import { Switch } from "@/components/ui/switch";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import { interpolate, useI18n } from "@/i18n/context";
import { formatNumber, formatPercent } from "@/i18n/formatters";
import type {
  GroupReplyPolicy,
  QuietHoursDTO,
  ReplyLanguage,
  ReplyLength,
  ReplyTone,
  ScopeDTO,
  TaskConfirmBy,
  TaskCreationMode,
  ThreadMode,
} from "@/lib/api";

export const MAX_CUSTOM_PROMPT_CHARS = 4000;

export const SCOPE_RELATION_ROLES = [
  "boss",
  "client",
  "colleague",
  "vendor",
  "partner",
  "personal",
  "contact",
] as const;

export type ScopeRelationRole = (typeof SCOPE_RELATION_ROLES)[number];

const DEFAULT_QUIET_START = "22:00";
const DEFAULT_QUIET_END = "07:00";

const COOLDOWN_PRESETS = [0, 5, 15, 30, 60, 120] as const;

export interface ScopeReplyFormHandle {
  focusPrimary: () => void;
  focusQuietStart: () => void;
}

export interface ScopeReplyFormProps {
  value: ScopeDTO;
  onChange: (next: ScopeDTO) => void;
  idPrefix: string;
  layout?: "dialog" | "drawer";
  showMode?: boolean;
  disabled?: boolean;
  ref?: React.Ref<ScopeReplyFormHandle>;
}

export function normalizeScopeForEdit(scope: ScopeDTO): ScopeDTO {
  return {
    ...scope,
    relation_role: scope.relation_role || "contact",
    pronouns_profile: scope.pronouns_profile || "neutral",
    confidence_threshold:
      Number.isFinite(scope.confidence_threshold) && scope.confidence_threshold > 0
        ? Math.min(1, Math.max(0.5, scope.confidence_threshold))
        : 0.85,
    custom_prompt: scope.custom_prompt ?? "",
    reply_tone: scope.reply_tone || "natural",
    reply_language: scope.reply_language || "auto",
    reply_length: scope.reply_length || "medium",
    quote_reply: scope.quote_reply ?? true,
    group_reply_policy: scope.group_reply_policy || "all",
    takeover_cooldown_minutes:
      typeof scope.takeover_cooldown_minutes === "number" &&
      Number.isFinite(scope.takeover_cooldown_minutes)
        ? scope.takeover_cooldown_minutes
        : 30,
    task_creation_mode: scope.task_creation_mode === "confirm" ? "confirm" : "auto",
    task_confirm_by: scope.task_confirm_by === "requester" ? "requester" : "assignee",
    quiet_hours: scope.quiet_hours ?? null,
  };
}

export function buildScopeUpdatePayload(
  scope: ScopeDTO,
  options?: { includeLabels?: boolean },
): Partial<ScopeDTO> {
  const normalized = normalizeScopeForEdit(scope);
  const clampedConf = Math.min(
    1,
    Math.max(0.5, Number(normalized.confidence_threshold.toFixed(2))),
  );
  const quietHours: QuietHoursDTO = normalized.quiet_hours?.enabled
    ? {
        enabled: true,
        start: normalized.quiet_hours.start || DEFAULT_QUIET_START,
        end: normalized.quiet_hours.end || DEFAULT_QUIET_END,
        ...(normalized.quiet_hours.timezone
          ? { timezone: normalized.quiet_hours.timezone }
          : {}),
      }
    : {
        enabled: false,
        ...(normalized.quiet_hours?.start ? { start: normalized.quiet_hours.start } : {}),
        ...(normalized.quiet_hours?.end ? { end: normalized.quiet_hours.end } : {}),
        ...(normalized.quiet_hours?.timezone
          ? { timezone: normalized.quiet_hours.timezone }
          : {}),
      };

  const includeLabels = options?.includeLabels ?? true;
  const payload: Partial<ScopeDTO> = {
    thread_type: normalized.thread_type,
    ...(includeLabels ? { labels: normalized.labels } : {}),
    mode: normalized.mode,
    relation_role: normalized.relation_role,
    pronouns_profile: normalized.pronouns_profile,
    allow_auto_task: normalized.allow_auto_task,
    task_creation_mode: normalized.task_creation_mode,
    task_confirm_by: normalized.task_confirm_by ?? "assignee",
    allow_status_query: normalized.allow_status_query,
    confidence_threshold: clampedConf,
    quiet_hours: quietHours,
    custom_prompt: normalized.custom_prompt,
    reply_tone: normalized.reply_tone,
    reply_language: normalized.reply_language,
    reply_length: normalized.reply_length,
    quote_reply: normalized.quote_reply,
    group_reply_policy: normalized.group_reply_policy,
    takeover_cooldown_minutes: normalized.takeover_cooldown_minutes,
  };
  if (normalized.display_name && normalized.display_name !== normalized.thread_id) {
    payload.display_name = normalized.display_name;
  }
  return payload;
}

export function ScopeReplyForm({
  value,
  onChange,
  idPrefix,
  layout = "dialog",
  showMode = true,
  disabled = false,
  ref,
}: ScopeReplyFormProps) {
  const { locale, t } = useI18n();
  const [openSections, setOpenSections] = React.useState<string[]>(["behavior", "tasks"]);
  const modeTriggerRef = React.useRef<HTMLButtonElement | null>(null);
  const customPromptRef = React.useRef<HTMLTextAreaElement | null>(null);
  const quietStartRef = React.useRef<HTMLInputElement | null>(null);

  React.useImperativeHandle(
    ref,
    () => ({
      focusPrimary: () => {
        if (modeTriggerRef.current) {
          modeTriggerRef.current.focus();
        } else {
          customPromptRef.current?.focus();
        }
      },
      focusQuietStart: () => {
        setOpenSections((prev) => (prev.includes("behavior") ? prev : [...prev, "behavior"]));
        requestAnimationFrame(() => {
          quietStartRef.current?.focus();
        });
      },
    }),
    [],
  );
  const scope = normalizeScopeForEdit(value);
  const { onCompositionEnd, blockImeEnter } = useImeEnterGuard();
  const isGroup = scope.thread_type === "group";
  const twoColClass = layout === "dialog" ? "grid grid-cols-1 gap-4 sm:grid-cols-2" : "flex flex-col gap-3";

  const modeItems = React.useMemo(
    () => [
      { value: "ignore", label: t.scopes.modeIgnore },
      { value: "observe", label: t.scopes.modeObserve },
      { value: "copilot", label: t.scopes.modeCopilot },
      { value: "autonomous", label: t.scopes.modeAutonomous },
    ],
    [t.scopes.modeIgnore, t.scopes.modeObserve, t.scopes.modeCopilot, t.scopes.modeAutonomous],
  );

  const roleItems = React.useMemo(
    () =>
      SCOPE_RELATION_ROLES.map((key) => ({ value: key, label: t.scopes.roles[key] })),
    [t.scopes.roles],
  );

  const pronounItems = React.useMemo(
    () =>
      (["anh_em", "chi_em", "em_anh", "minh_ban", "neutral"] as const).map((key) => ({
        value: key,
        label: t.scopes.pronouns[key],
      })),
    [t.scopes.pronouns],
  );

  const toneItems = React.useMemo(
    () =>
      (["natural", "concise", "warm", "professional", "casual"] as const).map((key) => ({
        value: key,
        label: t.scopes.replyTones[key],
      })),
    [t.scopes.replyTones],
  );

  const languageItems = React.useMemo(
    () =>
      (["auto", "vi", "en"] as const).map((key) => ({
        value: key,
        label: t.scopes.replyLanguages[key],
      })),
    [t.scopes.replyLanguages],
  );

  const lengthItems = React.useMemo(
    () =>
      (["short", "medium", "detailed"] as const).map((key) => ({
        value: key,
        label: t.scopes.replyLengths[key],
      })),
    [t.scopes.replyLengths],
  );

  const groupPolicyItems = React.useMemo(
    () =>
      (["all", "mentions_or_questions", "mentions_only"] as const).map((key) => ({
        value: key,
        label: t.scopes.groupReplyPolicies[key],
      })),
    [t.scopes.groupReplyPolicies],
  );

  const cooldownItems = React.useMemo(() => {
    const base = [
      { value: "0", label: t.scopes.takeoverCooldownOptions.off },
      { value: "5", label: t.scopes.takeoverCooldownOptions.m5 },
      { value: "15", label: t.scopes.takeoverCooldownOptions.m15 },
      { value: "30", label: t.scopes.takeoverCooldownOptions.m30 },
      { value: "60", label: t.scopes.takeoverCooldownOptions.m60 },
      { value: "120", label: t.scopes.takeoverCooldownOptions.m120 },
    ];
    const current = scope.takeover_cooldown_minutes;
    if (!COOLDOWN_PRESETS.includes(current as (typeof COOLDOWN_PRESETS)[number])) {
      base.push({
        value: String(current),
        label: interpolate(t.scopes.takeoverCooldownOptions.customMinutes, {
          minutes: formatNumber(current, locale),
        }),
      });
    }
    return base;
  }, [t.scopes.takeoverCooldownOptions, scope.takeover_cooldown_minutes, locale]);

  const quietEnabled = Boolean(scope.quiet_hours?.enabled);
  const quietStart = scope.quiet_hours?.start ?? DEFAULT_QUIET_START;
  const quietEnd = scope.quiet_hours?.end ?? DEFAULT_QUIET_END;
  const normalizedQuietStart = quietStart || DEFAULT_QUIET_START;
  const normalizedQuietEnd = quietEnd || DEFAULT_QUIET_END;
  const quietHoursSameTime =
    quietEnabled && normalizedQuietStart === normalizedQuietEnd;
  const promptLen = scope.custom_prompt.length;
  const taskAutoDisabled = disabled || !scope.allow_auto_task;

  const update = (patch: Partial<ScopeDTO>) => {
    onChange({ ...scope, ...patch });
  };

  return (
    <FieldGroup className={cn(layout === "drawer" ? "gap-4" : "gap-5")}>
      {showMode ? (
        <Field data-disabled={disabled || undefined}>
          <FieldLabel htmlFor={`${idPrefix}-mode`}>{t.scopes.colMode}</FieldLabel>
          <Select<ThreadMode>
            items={modeItems}
            value={scope.mode}
            disabled={disabled}
            onValueChange={(v) => {
              if (v) update({ mode: v });
            }}
          >
            <SelectTrigger ref={modeTriggerRef} id={`${idPrefix}-mode`} className="w-full">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectGroup>
                {modeItems.map((item) => (
                  <SelectItem key={item.value} value={item.value}>
                    {item.label}
                  </SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
          {scope.mode !== "ignore" ? (
            <FieldDescription>
              {t.scopes.modeHints[scope.mode]}
            </FieldDescription>
          ) : null}
        </Field>
      ) : null}

      {/* Owner-Provided Context & Additional Prompt */}
      <FieldSet>
        <FieldLegend variant="label">{t.scopes.customPromptSection}</FieldLegend>
        <FieldGroup className="gap-3">
          <Field data-disabled={disabled || undefined}>
            <FieldLabel htmlFor={`${idPrefix}-custom-prompt`}>
              {t.scopes.customPromptField}
            </FieldLabel>
            <InputGroup data-disabled={disabled ? "true" : undefined}>
              <InputGroupTextarea
                ref={customPromptRef}
                id={`${idPrefix}-custom-prompt`}
                value={scope.custom_prompt}
                disabled={disabled}
                maxLength={MAX_CUSTOM_PROMPT_CHARS}
                rows={layout === "drawer" ? 4 : 5}
                className="min-h-24"
                placeholder={
                  isGroup
                    ? t.scopes.customPromptGroupPlaceholder
                    : t.scopes.customPromptUserPlaceholder
                }
                onCompositionEnd={onCompositionEnd}
                onKeyDown={blockImeEnter}
                onChange={(e) => update({ custom_prompt: e.target.value })}
              />
              <InputGroupAddon align="block-end" className="justify-between pt-0">
                <InputGroupText className="text-xs tabular-nums">
                  {interpolate(t.scopes.customPromptCounter, {
                    count: formatNumber(promptLen, locale),
                    max: formatNumber(MAX_CUSTOM_PROMPT_CHARS, locale),
                  })}
                </InputGroupText>
                {scope.custom_prompt.length > 0 ? (
                  <InputGroupButton
                    type="button"
                    size="xs"
                    disabled={disabled}
                    onClick={() => update({ custom_prompt: "" })}
                  >
                    {t.common.clear}
                  </InputGroupButton>
                ) : null}
              </InputGroupAddon>
            </InputGroup>
            <FieldDescription>{t.scopes.customPromptHint}</FieldDescription>
          </Field>
        </FieldGroup>
      </FieldSet>

      <Separator />

      {/* Persona & Reply Style */}
      <FieldSet>
        <FieldLegend variant="label">{t.scopes.replyStyleSection}</FieldLegend>
        <FieldGroup className="gap-3">
          <FieldGroup className={twoColClass}>
            <Field data-disabled={disabled || undefined}>
              <FieldLabel htmlFor={`${idPrefix}-role`}>{t.scopes.relationRoleField}</FieldLabel>
              <Select
                items={roleItems}
                value={scope.relation_role}
                disabled={disabled}
                onValueChange={(v) => v && update({ relation_role: v })}
              >
                <SelectTrigger id={`${idPrefix}-role`} className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {roleItems.map((item) => (
                      <SelectItem key={item.value} value={item.value}>
                        {item.label}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            </Field>

            <Field data-disabled={disabled || undefined}>
              <FieldLabel htmlFor={`${idPrefix}-pronouns`}>
                {t.scopes.pronounsProfileField}
              </FieldLabel>
              <Select
                items={pronounItems}
                value={scope.pronouns_profile}
                disabled={disabled}
                onValueChange={(v) => v && update({ pronouns_profile: v })}
              >
                <SelectTrigger id={`${idPrefix}-pronouns`} className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {pronounItems.map((item) => (
                      <SelectItem key={item.value} value={item.value}>
                        {item.label}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            </Field>
          </FieldGroup>

          <Field data-disabled={disabled || undefined}>
            <FieldLabel htmlFor={`${idPrefix}-tone`}>{t.scopes.replyToneField}</FieldLabel>
            <Select<ReplyTone>
              items={toneItems}
              value={scope.reply_tone}
              disabled={disabled}
              onValueChange={(v) => v && update({ reply_tone: v })}
            >
              <SelectTrigger id={`${idPrefix}-tone`} className="w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  {toneItems.map((item) => (
                    <SelectItem key={item.value} value={item.value}>
                      {item.label}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
          </Field>

          <FieldGroup className={twoColClass}>
            <Field data-disabled={disabled || undefined}>
              <FieldTitle id={`${idPrefix}-language-label`}>
                {t.scopes.replyLanguageField}
              </FieldTitle>
              <ToggleGroup<ReplyLanguage>
                size="sm"
                variant="outline"
                spacing={0}
                disabled={disabled}
                aria-labelledby={`${idPrefix}-language-label`}
                className="w-full"
                value={[scope.reply_language]}
                onValueChange={(vals) => {
                  const next = vals[0];
                  if (next) {
                    update({ reply_language: next });
                  }
                }}
              >
                {languageItems.map((item) => (
                  <ToggleGroupItem key={item.value} value={item.value} className="flex-1">
                    {item.label}
                  </ToggleGroupItem>
                ))}
              </ToggleGroup>
            </Field>

            <Field data-disabled={disabled || undefined}>
              <FieldTitle id={`${idPrefix}-length-label`}>{t.scopes.replyLengthField}</FieldTitle>
              <ToggleGroup<ReplyLength>
                size="sm"
                variant="outline"
                spacing={0}
                disabled={disabled}
                aria-labelledby={`${idPrefix}-length-label`}
                className="w-full"
                value={[scope.reply_length]}
                onValueChange={(vals) => {
                  const next = vals[0];
                  if (next) {
                    update({ reply_length: next });
                  }
                }}
              >
                {lengthItems.map((item) => (
                  <ToggleGroupItem key={item.value} value={item.value} className="flex-1">
                    {item.label}
                  </ToggleGroupItem>
                ))}
              </ToggleGroup>
            </Field>
          </FieldGroup>
        </FieldGroup>
      </FieldSet>

      <Separator />

      <Accordion<string>
        multiple
        value={openSections}
        onValueChange={setOpenSections}
      >
        {/* Auto-Reply Behavior & Guardrails */}
        <AccordionItem value="behavior">
          <AccordionTrigger>{t.scopes.replyBehaviorSection}</AccordionTrigger>
          <AccordionContent>
            <FieldSet>
              <FieldLegend variant="label" className="sr-only">
                {t.scopes.replyBehaviorSection}
              </FieldLegend>
              <FieldGroup className="gap-3">
                {isGroup ? (
                  <Field data-disabled={disabled || undefined}>
                    <FieldLabel htmlFor={`${idPrefix}-group-policy`}>
                      {t.scopes.groupReplyPolicyField}
                    </FieldLabel>
                    <Select<GroupReplyPolicy>
                      items={groupPolicyItems}
                      value={scope.group_reply_policy}
                      disabled={disabled}
                      onValueChange={(v) =>
                        v && update({ group_reply_policy: v })
                      }
                    >
                      <SelectTrigger id={`${idPrefix}-group-policy`} className="w-full">
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectGroup>
                          {groupPolicyItems.map((item) => (
                            <SelectItem key={item.value} value={item.value}>
                              {item.label}
                            </SelectItem>
                          ))}
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                    <FieldDescription>{t.scopes.groupReplyPolicyHint}</FieldDescription>
                  </Field>
                ) : null}

                <Field data-disabled={disabled || undefined}>
                  <div className="flex items-center justify-between gap-2">
                    <FieldTitle id={`${idPrefix}-confidence-label`}>
                      {t.scopes.confidenceThresholdField}
                    </FieldTitle>
                    <Badge variant="secondary" className="tabular-nums">
                      {formatPercent(scope.confidence_threshold, locale)}
                    </Badge>
                  </div>
                  <Slider
                    aria-labelledby={`${idPrefix}-confidence-label`}
                    aria-describedby={`${idPrefix}-confidence-hint`}
                    min={50}
                    max={100}
                    step={5}
                    disabled={disabled}
                    value={Math.round(scope.confidence_threshold * 100)}
                    getAriaValueText={(_formatted, val) => formatPercent(val / 100, locale)}
                    onValueChange={(val) => {
                      const pct = Array.isArray(val) ? (val[0] ?? 85) : val;
                      update({ confidence_threshold: pct / 100 });
                    }}
                  />
                  <FieldDescription id={`${idPrefix}-confidence-hint`}>
                    {t.scopes.confidenceThresholdHint}
                  </FieldDescription>
                </Field>

                <Field data-disabled={disabled || undefined}>
                  <FieldLabel htmlFor={`${idPrefix}-cooldown`}>
                    {t.scopes.takeoverCooldownField}
                  </FieldLabel>
                  <Select
                    items={cooldownItems}
                    value={String(scope.takeover_cooldown_minutes)}
                    disabled={disabled}
                    onValueChange={(v) => {
                      if (!v) return;
                      const parsed = Number.parseInt(v, 10);
                      if (Number.isFinite(parsed) && parsed >= 0) {
                        update({ takeover_cooldown_minutes: parsed });
                      }
                    }}
                  >
                    <SelectTrigger id={`${idPrefix}-cooldown`} className="w-full">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        {cooldownItems.map((item) => (
                          <SelectItem key={item.value} value={item.value}>
                            {item.label}
                          </SelectItem>
                        ))}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                  <FieldDescription>{t.scopes.takeoverCooldownHint}</FieldDescription>
                </Field>

                <Field
                  orientation="horizontal"
                  className="items-start justify-between gap-4"
                  data-disabled={disabled || undefined}
                >
                  <FieldContent>
                    <FieldLabel htmlFor={`${idPrefix}-quote-reply`}>
                      {t.scopes.quoteReplyField}
                    </FieldLabel>
                    <FieldDescription>{t.scopes.quoteReplyHint}</FieldDescription>
                  </FieldContent>
                  <Switch
                    id={`${idPrefix}-quote-reply`}
                    disabled={disabled}
                    checked={scope.quote_reply}
                    onCheckedChange={(checked) => update({ quote_reply: checked })}
                  />
                </Field>

                <Field
                  orientation="horizontal"
                  className="items-start justify-between gap-4"
                  data-disabled={disabled || undefined}
                >
                  <FieldContent>
                    <FieldLabel htmlFor={`${idPrefix}-quiet-hours`}>
                      {t.scopes.quietHoursField}
                    </FieldLabel>
                    <FieldDescription>
                      {scope.quiet_hours?.timezone
                        ? `${t.scopes.quietHoursHint} ${interpolate(
                            t.scopes.quietHoursTimezoneHint,
                            { timezone: scope.quiet_hours.timezone },
                          )}`
                        : t.scopes.quietHoursHint}
                    </FieldDescription>
                  </FieldContent>
                  <Switch
                    id={`${idPrefix}-quiet-hours`}
                    disabled={disabled}
                    checked={quietEnabled}
                    onCheckedChange={(checked) =>
                      update({
                        quiet_hours: {
                          enabled: checked,
                          start: normalizedQuietStart,
                          end: normalizedQuietEnd,
                          ...(scope.quiet_hours?.timezone
                            ? { timezone: scope.quiet_hours.timezone }
                            : {}),
                        },
                      })
                    }
                  />
                </Field>

                {quietEnabled ? (
                  <FieldGroup className="gap-2">
                    <FieldGroup className="grid grid-cols-2 gap-3">
                      <Field
                        data-invalid={quietHoursSameTime || undefined}
                        data-disabled={disabled || undefined}
                      >
                        <FieldLabel htmlFor={`${idPrefix}-quiet-start`}>
                          {t.scopes.quietHoursStart}
                        </FieldLabel>
                        <TimeInput
                          ref={quietStartRef}
                          id={`${idPrefix}-quiet-start`}
                          disabled={disabled}
                          aria-invalid={quietHoursSameTime}
                          aria-describedby={
                            quietHoursSameTime ? `${idPrefix}-quiet-error` : undefined
                          }
                          value={quietStart}
                          onChange={(e) =>
                            update({
                              quiet_hours: {
                                enabled: true,
                                start: e.target.value,
                                end: quietEnd,
                                ...(scope.quiet_hours?.timezone
                                  ? { timezone: scope.quiet_hours.timezone }
                                  : {}),
                              },
                            })
                          }
                          onBlur={(e) => {
                            if (!e.target.value) {
                              update({
                                quiet_hours: {
                                  enabled: true,
                                  start: DEFAULT_QUIET_START,
                                  end: normalizedQuietEnd,
                                  ...(scope.quiet_hours?.timezone
                                    ? { timezone: scope.quiet_hours.timezone }
                                    : {}),
                                },
                              });
                            }
                          }}
                        />
                      </Field>
                      <Field
                        data-invalid={quietHoursSameTime || undefined}
                        data-disabled={disabled || undefined}
                      >
                        <FieldLabel htmlFor={`${idPrefix}-quiet-end`}>
                          {t.scopes.quietHoursEnd}
                        </FieldLabel>
                        <TimeInput
                          id={`${idPrefix}-quiet-end`}
                          disabled={disabled}
                          aria-invalid={quietHoursSameTime}
                          aria-describedby={
                            quietHoursSameTime ? `${idPrefix}-quiet-error` : undefined
                          }
                          value={quietEnd}
                          onChange={(e) =>
                            update({
                              quiet_hours: {
                                enabled: true,
                                start: quietStart,
                                end: e.target.value,
                                ...(scope.quiet_hours?.timezone
                                  ? { timezone: scope.quiet_hours.timezone }
                                  : {}),
                              },
                            })
                          }
                          onBlur={(e) => {
                            if (!e.target.value) {
                              update({
                                quiet_hours: {
                                  enabled: true,
                                  start: normalizedQuietStart,
                                  end: DEFAULT_QUIET_END,
                                  ...(scope.quiet_hours?.timezone
                                    ? { timezone: scope.quiet_hours.timezone }
                                    : {}),
                                },
                              });
                            }
                          }}
                        />
                      </Field>
                    </FieldGroup>
                    {quietHoursSameTime ? (
                      <FieldError id={`${idPrefix}-quiet-error`}>
                        {t.scopes.quietHoursSameTimeError}
                      </FieldError>
                    ) : null}
                  </FieldGroup>
                ) : null}
              </FieldGroup>
            </FieldSet>
          </AccordionContent>
        </AccordionItem>

        {/* Task Permissions */}
        <AccordionItem value="tasks">
          <AccordionTrigger>{t.scopes.colPermissions}</AccordionTrigger>
          <AccordionContent>
            <FieldSet>
              <FieldLegend variant="label" className="sr-only">
                {t.scopes.colPermissions}
              </FieldLegend>
              <FieldGroup className="gap-3">
                <Field
                  orientation="horizontal"
                  className="justify-between"
                  data-disabled={disabled || undefined}
                >
                  <FieldLabel htmlFor={`${idPrefix}-auto-task`}>
                    {t.scopes.allowAutoTask}
                  </FieldLabel>
                  <Switch
                    id={`${idPrefix}-auto-task`}
                    disabled={disabled}
                    checked={scope.allow_auto_task}
                    onCheckedChange={(checked) => update({ allow_auto_task: checked })}
                  />
                </Field>

                <FieldSet className="gap-2.5" disabled={taskAutoDisabled}>
                  <FieldLegend id={`${idPrefix}-task-creation-legend`} variant="label">
                    {t.scopes.taskCreationModeField}
                  </FieldLegend>
                  <RadioGroup<TaskCreationMode>
                    aria-labelledby={`${idPrefix}-task-creation-legend`}
                    value={scope.task_creation_mode}
                    disabled={taskAutoDisabled}
                    onValueChange={(val) => {
                      if (val === "auto" || val === "confirm") {
                        update({ task_creation_mode: val });
                      }
                    }}
                    className={cn("gap-2", layout === "dialog" && "sm:grid-cols-2")}
                  >
                    <FieldLabel
                      htmlFor={`${idPrefix}-task-creation-auto`}
                      size="sm"
                      className="font-normal"
                    >
                      <Field
                        orientation="horizontal"
                        data-disabled={taskAutoDisabled || undefined}
                      >
                        <RadioGroupItem
                          id={`${idPrefix}-task-creation-auto`}
                          value="auto"
                          disabled={taskAutoDisabled}
                        />
                        <ZapIcon aria-hidden="true" className="text-muted-foreground" />
                        <span className="min-w-0 flex-1">{t.scopes.taskCreationAuto}</span>
                      </Field>
                    </FieldLabel>
                    <FieldLabel
                      htmlFor={`${idPrefix}-task-creation-confirm`}
                      size="sm"
                      className="font-normal"
                    >
                      <Field
                        orientation="horizontal"
                        data-disabled={taskAutoDisabled || undefined}
                      >
                        <RadioGroupItem
                          id={`${idPrefix}-task-creation-confirm`}
                          value="confirm"
                          disabled={taskAutoDisabled}
                        />
                        <ShieldCheckIcon aria-hidden="true" className="text-muted-foreground" />
                        <span className="min-w-0 flex-1">{t.scopes.taskCreationConfirm}</span>
                      </Field>
                    </FieldLabel>
                  </RadioGroup>
                  <FieldDescription>
                    {scope.allow_auto_task
                      ? t.scopes.taskCreationModeHint
                      : t.scopes.taskCreationDisabledHint}
                  </FieldDescription>
                </FieldSet>

                {scope.task_creation_mode === "confirm" ? (
                  <FieldSet className="gap-2.5" disabled={taskAutoDisabled}>
                    <FieldLegend id={`${idPrefix}-task-confirm-legend`} variant="label">
                      {t.scopes.taskConfirmByField}
                    </FieldLegend>
                    <RadioGroup<TaskConfirmBy>
                      aria-labelledby={`${idPrefix}-task-confirm-legend`}
                      value={scope.task_confirm_by ?? "assignee"}
                      disabled={taskAutoDisabled}
                      onValueChange={(val) => {
                        if (val === "requester" || val === "assignee") {
                          update({ task_confirm_by: val });
                        }
                      }}
                      className={cn("gap-2", layout === "dialog" && "sm:grid-cols-2")}
                    >
                      <FieldLabel
                        htmlFor={`${idPrefix}-task-confirm-requester`}
                        size="sm"
                        className="font-normal"
                      >
                        <Field
                          orientation="horizontal"
                          data-disabled={taskAutoDisabled || undefined}
                        >
                          <RadioGroupItem
                            id={`${idPrefix}-task-confirm-requester`}
                            value="requester"
                            disabled={taskAutoDisabled}
                          />
                          <UserCheckIcon aria-hidden="true" className="text-muted-foreground" />
                          <span className="min-w-0 flex-1">{t.scopes.taskConfirmByRequester}</span>
                        </Field>
                      </FieldLabel>
                      <FieldLabel
                        htmlFor={`${idPrefix}-task-confirm-assignee`}
                        size="sm"
                        className="font-normal"
                      >
                        <Field
                          orientation="horizontal"
                          data-disabled={taskAutoDisabled || undefined}
                        >
                          <RadioGroupItem
                            id={`${idPrefix}-task-confirm-assignee`}
                            value="assignee"
                            disabled={taskAutoDisabled}
                          />
                          <BellRingIcon aria-hidden="true" className="text-muted-foreground" />
                          <span className="min-w-0 flex-1">{t.scopes.taskConfirmByAssignee}</span>
                        </Field>
                      </FieldLabel>
                    </RadioGroup>
                    <FieldDescription>
                      {scope.task_confirm_by === "requester"
                        ? t.scopes.taskConfirmByRequesterHint
                        : t.scopes.taskConfirmByAssigneeHint}
                    </FieldDescription>
                  </FieldSet>
                ) : null}

                <Field
                  orientation="horizontal"
                  className="items-start justify-between gap-4"
                  data-disabled={disabled || undefined}
                >
                  <FieldContent>
                    <FieldLabel htmlFor={`${idPrefix}-status-query`}>
                      {t.scopes.allowStatusQuery}
                    </FieldLabel>
                    <FieldDescription>{t.scopes.allowStatusQueryHint}</FieldDescription>
                  </FieldContent>
                  <Switch
                    id={`${idPrefix}-status-query`}
                    disabled={disabled}
                    checked={scope.allow_status_query}
                    onCheckedChange={(checked) => update({ allow_status_query: checked })}
                  />
                </Field>
              </FieldGroup>
            </FieldSet>
          </AccordionContent>
        </AccordionItem>
      </Accordion>
    </FieldGroup>
  );
}
