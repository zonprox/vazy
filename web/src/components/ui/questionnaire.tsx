import * as React from "react"
import { Questionnaire as QuestionnairePrimitive } from "@shadcn/react/questionnaire"
import { cn } from "cn"
import { CheckIcon } from "lucide-react"

import { buttonVariants, type Button } from "@/components/ui/button"
import { InputGroupTextarea } from "@/components/ui/input-group"
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard"
import { interpolate, useOptionalI18n } from "@/i18n/context"

function Questionnaire({
  className,
  ...props
}: React.ComponentProps<typeof QuestionnairePrimitive.Root>) {
  return (
    <QuestionnairePrimitive.Root
      data-slot="questionnaire"
      className={cn("flex w-full min-w-0 flex-col gap-6", className)}
      {...props}
    />
  )
}

function QuestionnaireProgress({
  className,
  children,
  render,
  ...props
}: React.ComponentProps<typeof QuestionnairePrimitive.Progress>) {
  const { t } = useOptionalI18n()
  const resolvedRender:
    | React.ComponentProps<typeof QuestionnairePrimitive.Progress>["render"]
    | undefined =
    render ??
    (children === undefined
      ? (divProps, state) => {
          const label =
            state.total > 0
              ? interpolate(t.common.stepProgress, {
                  current: state.current,
                  total: state.total,
                })
              : ""
          return (
            <div {...divProps} aria-valuetext={label || undefined}>
              {label}
            </div>
          )
        }
      : undefined)

  return (
    <QuestionnairePrimitive.Progress
      data-slot="questionnaire-progress"
      aria-label={t.common.wizardProgressLabel}
      className={cn(
        "min-h-[1lh] w-fit min-w-[14ch] text-xs font-medium text-muted-foreground tabular-nums",
        className
      )}
      {...(resolvedRender !== undefined ? { render: resolvedRender } : {})}
      {...props}
    >
      {children}
    </QuestionnairePrimitive.Progress>
  )
}

function QuestionnaireItem({
  className,
  ...props
}: React.ComponentProps<typeof QuestionnairePrimitive.Item>) {
  return (
    <QuestionnairePrimitive.Item
      data-slot="questionnaire-item"
      className={cn(
        "flex min-w-0 flex-col gap-5 border-0 p-0 outline-none",
        className
      )}
      {...props}
    />
  )
}

function QuestionnaireTitle({
  className,
  ...props
}: React.ComponentProps<typeof QuestionnairePrimitive.Title>) {
  return (
    <QuestionnairePrimitive.Title
      data-slot="questionnaire-title"
      className={cn(
        "font-heading text-base font-semibold text-pretty [&:not(:has(~[data-slot=questionnaire-description]))]:mb-5",
        className
      )}
      {...props}
    />
  )
}

function QuestionnaireDescription({
  className,
  ...props
}: React.ComponentProps<typeof QuestionnairePrimitive.Description>) {
  return (
    <QuestionnairePrimitive.Description
      data-slot="questionnaire-description"
      className={cn("text-sm text-pretty text-muted-foreground", className)}
      {...props}
    />
  )
}

function QuestionnaireChoices({
  className,
  ...props
}: React.ComponentProps<typeof QuestionnairePrimitive.Choices>) {
  return (
    <QuestionnairePrimitive.Choices
      data-slot="questionnaire-choices"
      className={cn(
        "group/questionnaire-choices grid min-w-0 gap-3",
        className
      )}
      {...props}
    />
  )
}

function QuestionnaireChoice({
  children,
  className,
  ...props
}: React.ComponentProps<typeof QuestionnairePrimitive.Choice>) {
  return (
    <QuestionnairePrimitive.Choice
      data-slot="questionnaire-choice"
      className={cn(
        "group/questionnaire-choice relative flex min-h-11 cursor-pointer items-start gap-2.5 rounded-3xl border border-input-border/75 px-4 py-3 text-start text-sm transition-colors motion-reduce:transition-none outline-none select-none hover:border-input-border hover:bg-surface/80 has-[>input:focus-visible]:border-ring has-[>input:focus-visible]:ring-3 has-[>input:focus-visible]:ring-ring/30 data-invalid:border-destructive data-checked:border-brand/50 data-checked:bg-surface",
        "data-disabled:pointer-events-none data-disabled:cursor-not-allowed data-disabled:opacity-50",
        className
      )}
      {...props}
    >
      <QuestionnairePrimitive.ChoiceInput
        data-slot="questionnaire-choice-input"
        className="absolute inset-0 z-10 size-full cursor-pointer opacity-0"
      />
      <span
        aria-hidden="true"
        data-slot="questionnaire-choice-indicator"
        className="pointer-events-none relative flex size-4 shrink-0 translate-y-[--spacing(0.45)] items-center justify-center rounded-[5px] border border-input-border/75 bg-input/90 group-has-data-[slot=questionnaire-choice-description]/questionnaire-choice:translate-y-0.5 group-data-[type=radio]/questionnaire-choice:rounded-full group-data-checked/questionnaire-choice:border-primary group-data-checked/questionnaire-choice:bg-primary group-data-checked/questionnaire-choice:text-primary-foreground"
      >
        <span
          data-slot="questionnaire-choice-indicator-dot"
          className="hidden size-2 rounded-full bg-primary-foreground group-data-[type=checkbox]/questionnaire-choice:hidden group-data-checked/questionnaire-choice:block dark:size-2.5"
        />
        <CheckIcon
          aria-hidden="true"
          data-slot="questionnaire-choice-indicator-check"
          className="hidden size-3.5 group-data-[type=radio]/questionnaire-choice:hidden group-data-checked/questionnaire-choice:block"
        />
      </span>
      <QuestionnairePrimitive.ChoiceLabel
        data-slot="questionnaire-choice-label"
        className="flex min-w-0 flex-1 flex-col gap-1 leading-snug"
      >
        {children}
      </QuestionnairePrimitive.ChoiceLabel>
      <QuestionnairePrimitive.ChoiceShortcut
        data-slot="questionnaire-choice-shortcut"
        className="pointer-events-none ms-auto hidden size-5 shrink-0 translate-y-[--spacing(0.45)] items-center justify-center rounded-full border border-border/80 bg-background/80 font-mono text-xs leading-none font-medium text-muted-foreground group-has-data-[slot=questionnaire-choice-description]/questionnaire-choice:translate-y-0.5 group-data-[shortcut]/questionnaire-choice:inline-flex"
      />
    </QuestionnairePrimitive.Choice>
  )
}

function QuestionnaireChoiceDescription({
  className,
  ...props
}: React.ComponentProps<"span">) {
  return (
    <span
      data-slot="questionnaire-choice-description"
      className={cn(
        "text-muted-foreground group-data-checked/questionnaire-choice:text-foreground/85",
        className
      )}
      {...props}
    />
  )
}

function QuestionnaireInput({
  className,
  onCompositionEnd,
  onKeyDown,
  ...props
}: React.ComponentProps<typeof QuestionnairePrimitive.Input>) {
  const { onCompositionEnd: trackCompositionEnd, isImeComposing } = useImeEnterGuard()
  return (
    <div
      data-slot="questionnaire-input-wrapper"
      className="group/questionnaire-input relative w-full min-w-0"
    >
      <QuestionnairePrimitive.Input
        data-slot="questionnaire-input"
        onCompositionEnd={(event) => {
          trackCompositionEnd(event)
          onCompositionEnd?.(event)
        }}
        onKeyDown={(event) => {
          if (event.key === "Enter" && isImeComposing(event)) {
            event.preventDefault()
            event.stopPropagation()
            return
          }
          onKeyDown?.(event)
        }}
        className={cn(
          "h-11 w-full min-w-0 rounded-3xl border border-input-border/75 bg-input/50 px-3 py-1 text-base transition-[color,box-shadow,background-color,border-color] motion-reduce:transition-none outline-none hover:border-input-border focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/30 disabled:pointer-events-none disabled:cursor-not-allowed disabled:opacity-50 aria-invalid:border-destructive aria-invalid:ring-3 aria-invalid:ring-destructive/20 md:h-9 md:text-sm dark:aria-invalid:border-destructive/50 dark:aria-invalid:ring-destructive/40",
          "selection:bg-primary selection:text-primary-foreground placeholder:text-muted-foreground",
          className
        )}
        {...props}
      />
    </div>
  )
}

function QuestionnaireTextarea({
  className,
  rows = 4,
  maxLength,
  placeholder,
  disabled,
  value,
  defaultValue,
  onChange,
  onCompositionEnd,
  onKeyDown,
  "aria-label": ariaLabel,
  "aria-labelledby": ariaLabelledBy,
  "aria-describedby": ariaDescribedBy,
  id,
}: {
  className?: string
  rows?: number
  maxLength?: number
  placeholder?: string
  disabled?: boolean
  value?: string
  defaultValue?: string
  onChange?: React.ChangeEventHandler<HTMLTextAreaElement>
  onCompositionEnd?: React.CompositionEventHandler<HTMLTextAreaElement>
  onKeyDown?: React.KeyboardEventHandler<HTMLTextAreaElement>
  "aria-label"?: string
  "aria-labelledby"?: string
  "aria-describedby"?: string
  id?: string
}) {
  const { onCompositionEnd: trackCompositionEnd, isImeComposing } = useImeEnterGuard()
  return (
    <QuestionnairePrimitive.Input
      {...(value !== undefined ? { value } : {})}
      {...(defaultValue !== undefined ? { defaultValue } : {})}
      {...(disabled !== undefined ? { disabled } : {})}
      render={(rawProps) => {
        const {
          type: _ignoredType,
          onChange: primitiveOnChange,
          ref: primitiveRef,
          ...rest
        } = rawProps as React.ComponentPropsWithRef<"input">
        return (
          <InputGroupTextarea
            ref={(node) => {
              if (typeof primitiveRef === "function") {
                primitiveRef(node as unknown as HTMLInputElement | null)
              } else if (primitiveRef && "current" in primitiveRef) {
                ;(
                  primitiveRef as React.RefObject<HTMLInputElement | null>
                ).current = node as unknown as HTMLInputElement | null
              }
            }}
            id={id ?? rest.id}
            name={rest.name}
            form={rest.form}
            rows={rows}
            maxLength={maxLength}
            placeholder={placeholder}
            disabled={rest.disabled}
            {...(typeof rest.value === "string" ? { value: rest.value } : {})}
            {...(typeof rest.defaultValue === "string"
              ? { defaultValue: rest.defaultValue }
              : {})}
            aria-invalid={rest["aria-invalid"]}
            aria-keyshortcuts={rest["aria-keyshortcuts"]}
            aria-label={ariaLabel}
            aria-labelledby={ariaLabelledBy}
            aria-describedby={ariaDescribedBy}
            className={className}
            onChange={(event) => {
              onChange?.(event)
              primitiveOnChange?.(
                event as unknown as React.ChangeEvent<HTMLInputElement>
              )
            }}
            onCompositionEnd={(event) => {
              trackCompositionEnd(event)
              onCompositionEnd?.(event)
            }}
            onKeyDown={(event) => {
              if (event.key === "Enter") {
                if (isImeComposing(event)) {
                  event.preventDefault()
                  event.stopPropagation()
                  return
                }
                if (!event.metaKey && !event.ctrlKey && !event.altKey) {
                  event.stopPropagation()
                }
              }
              onKeyDown?.(event)
            }}
          />
        )
      }}
    />
  )
}

function QuestionnaireError({
  children,
  className,
  ...props
}: React.ComponentProps<typeof QuestionnairePrimitive.Error>) {
  const { t } = useOptionalI18n()
  return (
    <QuestionnairePrimitive.Error
      data-slot="questionnaire-error"
      className={cn("mt-2 text-sm text-destructive-text", className)}
      {...props}
    >
      {children ?? t.common.selectRequiredError}
    </QuestionnairePrimitive.Error>
  )
}

function QuestionnaireActions({
  className,
  ...props
}: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="questionnaire-actions"
      className={cn(
        "grid min-h-11 w-full grid-cols-[minmax(0,1fr)_auto_auto] items-center gap-2 sm:min-h-9",
        className
      )}
      {...props}
    />
  )
}

function QuestionnairePrevious({
  children,
  className,
  size = "default",
  variant = "outline",
  ...props
}: React.ComponentProps<typeof QuestionnairePrimitive.Previous> &
  Pick<React.ComponentProps<typeof Button>, "size" | "variant">) {
  const { t } = useOptionalI18n()
  return (
    <QuestionnairePrimitive.Previous
      data-slot="questionnaire-previous"
      data-size={size}
      data-variant={variant}
      className={cn(
        buttonVariants({ size, variant }),
        "col-start-1 row-start-1 min-h-11 justify-self-start sm:min-h-0",
        className
      )}
      {...props}
    >
      {children ?? t.common.previous}
    </QuestionnairePrimitive.Previous>
  )
}

function QuestionnaireSkip({
  children,
  className,
  size = "default",
  variant = "outline",
  ...props
}: React.ComponentProps<typeof QuestionnairePrimitive.Skip> &
  Pick<React.ComponentProps<typeof Button>, "size" | "variant">) {
  const { t } = useOptionalI18n()
  return (
    <QuestionnairePrimitive.Skip
      data-slot="questionnaire-skip"
      data-size={size}
      data-variant={variant}
      className={cn(
        buttonVariants({ size, variant }),
        "col-start-2 row-start-1 min-h-11 justify-self-end sm:min-h-0",
        className
      )}
      {...props}
    >
      {children ?? t.common.skip}
    </QuestionnairePrimitive.Skip>
  )
}

function QuestionnaireNext({
  children,
  className,
  size = "default",
  variant = "default",
  ...props
}: React.ComponentProps<typeof QuestionnairePrimitive.Next> &
  Pick<React.ComponentProps<typeof Button>, "size" | "variant">) {
  const { t } = useOptionalI18n()
  return (
    <QuestionnairePrimitive.Next
      data-slot="questionnaire-next"
      data-size={size}
      data-variant={variant}
      className={cn(
        buttonVariants({ size, variant }),
        "col-start-3 row-start-1 min-h-11 justify-self-end sm:min-h-0",
        className
      )}
      {...props}
    >
      {children ?? t.common.next}
    </QuestionnairePrimitive.Next>
  )
}

function QuestionnaireSubmit({
  children,
  className,
  size = "default",
  variant = "brand",
  ...props
}: React.ComponentProps<typeof QuestionnairePrimitive.Submit> &
  Pick<React.ComponentProps<typeof Button>, "size" | "variant">) {
  const { t } = useOptionalI18n()
  return (
    <QuestionnairePrimitive.Submit
      data-slot="questionnaire-submit"
      data-size={size}
      data-variant={variant}
      className={cn(
        buttonVariants({ size, variant }),
        "col-start-3 row-start-1 min-h-11 justify-self-end sm:min-h-0",
        className
      )}
      {...props}
    >
      {children ?? t.common.save}
    </QuestionnairePrimitive.Submit>
  )
}

export {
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
  QuestionnaireTextarea,
  QuestionnaireTitle,
}
