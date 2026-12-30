import * as React from "react"
import { cn } from "cn"
import { MinusIcon } from "lucide-react"
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard"

const REGEXP_ONLY_DIGITS = "^\\d+$"

interface InputOTPSlotState {
  char: string | null
  isActive: boolean
  hasFakeCaret: boolean
}

interface InputOTPContextValue {
  slots: InputOTPSlotState[]
  isFocused: boolean
  invalid: boolean
}

const InputOTPContext = React.createContext<InputOTPContextValue | null>(null)

export interface InputOTPProps
  extends Omit<
    React.ComponentProps<"input">,
    "value" | "defaultValue" | "onChange" | "maxLength" | "pattern"
  > {
  maxLength: number
  value?: string | undefined
  defaultValue?: string | undefined
  onChange?: ((nextValue: string) => void) | undefined
  onComplete?: ((value: string) => void) | undefined
  pattern?: string | RegExp | undefined
  containerClassName?: string | undefined
  children: React.ReactNode
}

function InputOTP({
  ref,
  maxLength,
  value: controlledValue,
  defaultValue = "",
  onChange,
  onComplete,
  pattern,
  disabled = false,
  autoComplete = "one-time-code",
  className,
  containerClassName,
  children,
  onFocus,
  onBlur,
  onSelect,
  onKeyUp,
  onCompositionEnd,
  onKeyDown,
  ...props
}: InputOTPProps) {
  const { onCompositionEnd: trackCompositionEnd, blockImeEnter } = useImeEnterGuard()
  const [uncontrolledValue, setUncontrolledValue] = React.useState(defaultValue)
  const isControlled = controlledValue !== undefined
  const value = isControlled ? controlledValue : uncontrolledValue

  const [isFocused, setIsFocused] = React.useState(false)
  const [selectionStart, setSelectionStart] = React.useState(0)
  const [selectionEnd, setSelectionEnd] = React.useState(0)
  const inputRef = React.useRef<HTMLInputElement | null>(null)
  const setCombinedRef = React.useCallback(
    (node: HTMLInputElement | null) => {
      inputRef.current = node
      if (typeof ref === "function") {
        ref(node)
      } else if (ref && "current" in ref) {
        ref.current = node
      }
    },
    [ref]
  )

  const regex = React.useMemo(() => {
    if (!pattern) return null
    return typeof pattern === "string" ? new RegExp(pattern) : pattern
  }, [pattern])

  const syncSelection = React.useCallback((el: HTMLInputElement | null) => {
    if (!el) return
    const start = el.selectionStart ?? el.value.length
    const end = el.selectionEnd ?? el.value.length
    setSelectionStart(start)
    setSelectionEnd(end)
  }, [])

  const updateValue = React.useCallback(
    (raw: string): boolean => {
      const sliced = raw.slice(0, maxLength)
      if (sliced.length > 0 && regex && !regex.test(sliced)) {
        return false
      }
      if (!isControlled) {
        setUncontrolledValue(sliced)
      }
      onChange?.(sliced)
      if (sliced.length === maxLength) {
        onComplete?.(sliced)
      }
      return true
    },
    [isControlled, maxLength, onChange, onComplete, regex]
  )

  const slots = React.useMemo<InputOTPSlotState[]>(() => {
    const out: InputOTPSlotState[] = []
    const clampedStart = Math.min(selectionStart, value.length)
    const clampedEnd = Math.min(selectionEnd, value.length)
    const activeIdx = Math.min(value.length, maxLength - 1)
    for (let i = 0; i < maxLength; i += 1) {
      const char = i < value.length ? (value[i] ?? null) : null
      const inRange =
        clampedStart !== clampedEnd &&
        i >= clampedStart &&
        i < clampedEnd
      const isCaretSlot =
        clampedStart === clampedEnd &&
        (i === clampedStart || (clampedStart >= maxLength && i === activeIdx))
      const isActive = !disabled && isFocused && (inRange || isCaretSlot)
      const hasFakeCaret = isActive && char === null && clampedStart === clampedEnd
      out.push({ char, isActive, hasFakeCaret })
    }
    return out
  }, [disabled, isFocused, maxLength, selectionEnd, selectionStart, value])

  const ariaInvalid = props["aria-invalid"]
  const invalid = ariaInvalid === true || ariaInvalid === "true"
  const contextValue = React.useMemo(
    () => ({ slots, isFocused, invalid }),
    [slots, isFocused, invalid]
  )

  return (
    <InputOTPContext value={contextValue}>
      <div
        data-slot="input-otp-container"
        data-disabled={disabled || undefined}
        className={cn(
          "relative inline-flex w-fit items-center select-none has-disabled:opacity-50",
          containerClassName
        )}
        onClick={() => {
          if (!disabled) {
            inputRef.current?.focus()
          }
        }}
      >
        {children}
        <input
          ref={setCombinedRef}
          data-slot="input-otp"
          type="text"
          value={value}
          maxLength={maxLength}
          disabled={disabled}
          spellCheck={false}
          autoComplete={autoComplete}
          className={cn(
            "absolute inset-0 size-full cursor-text bg-transparent text-transparent caret-transparent opacity-0 outline-none disabled:cursor-not-allowed",
            className
          )}
          onChange={(e) => {
            if (updateValue(e.target.value)) {
              syncSelection(e.currentTarget)
            }
          }}
          onCompositionEnd={(e) => {
            trackCompositionEnd(e)
            onCompositionEnd?.(e)
          }}
          onKeyDown={(e) => {
            blockImeEnter(e)
            if (!e.defaultPrevented) {
              onKeyDown?.(e)
            }
          }}
          onFocus={(e) => {
            setIsFocused(true)
            syncSelection(e.currentTarget)
            onFocus?.(e)
          }}
          onBlur={(e) => {
            setIsFocused(false)
            onBlur?.(e)
          }}
          onSelect={(e) => {
            syncSelection(e.currentTarget)
            onSelect?.(e)
          }}
          onKeyUp={(e) => {
            syncSelection(e.currentTarget)
            onKeyUp?.(e)
          }}
          {...props}
        />
      </div>
    </InputOTPContext>
  )
}

function InputOTPGroup({ className, ...props }: React.ComponentProps<"div">) {
  const ctx = React.useContext(InputOTPContext)
  return (
    <div
      data-slot="input-otp-group"
      data-invalid={ctx?.invalid || undefined}
      className={cn(
        "flex items-center rounded-3xl data-invalid:ring-3 data-invalid:ring-destructive/20 dark:data-invalid:ring-destructive/40",
        className
      )}
      {...props}
    />
  )
}

function InputOTPSlot({
  index,
  masked = false,
  className,
  ...props
}: React.ComponentProps<"div"> & {
  index: number
  masked?: boolean
}) {
  const ctx = React.useContext(InputOTPContext)
  const slot = ctx?.slots[index]
  const char = slot?.char ?? null
  const isActive = slot?.isActive ?? false
  const hasFakeCaret = slot?.hasFakeCaret ?? false
  const invalid = ctx?.invalid ?? false

  return (
    <div
      data-slot="input-otp-slot"
      data-active={isActive}
      data-invalid={invalid || undefined}
      className={cn(
        "relative flex size-11 items-center justify-center border-y border-e border-input-border/75 bg-input/90 text-base font-medium tabular-nums transition-[color,box-shadow,border-color] motion-reduce:transition-none outline-none first:rounded-s-3xl first:border-s last:rounded-e-3xl data-invalid:border-destructive data-[active=true]:z-10 data-[active=true]:border-ring data-[active=true]:ring-3 data-[active=true]:ring-ring/30 data-[active=true]:data-invalid:border-destructive data-[active=true]:data-invalid:ring-destructive/20 dark:data-[active=true]:data-invalid:ring-destructive/40",
        className
      )}
      {...props}
    >
      {char ? (
        masked ? (
          <span aria-hidden="true" className="size-2.5 rounded-full bg-foreground" />
        ) : (
          char
        )
      ) : null}
      {hasFakeCaret && (
        <div className="pointer-events-none absolute inset-0 flex items-center justify-center">
          <div className="h-4 w-px animate-caret-blink bg-foreground duration-1000 motion-reduce:animate-none" />
        </div>
      )}
    </div>
  )
}

function InputOTPSeparator({ ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="input-otp-separator"
      className="flex items-center [&_svg:not([class*='size-'])]:size-4"
      role="separator"
      {...props}
    >
      <MinusIcon aria-hidden="true" />
    </div>
  )
}

export {
  InputOTP,
  InputOTPGroup,
  InputOTPSeparator,
  InputOTPSlot,
  REGEXP_ONLY_DIGITS,
}
