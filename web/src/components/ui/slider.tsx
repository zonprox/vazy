import { Slider as SliderPrimitive } from "@base-ui/react/slider"
import { cn } from "cn"

function Slider<
  Value extends number | readonly number[] = number | readonly number[],
>({
  className,
  defaultValue,
  value,
  min = 0,
  max = 100,
  "aria-describedby": ariaDescribedBy,
  "aria-invalid": ariaInvalid,
  getAriaValueText,
  ...props
}: SliderPrimitive.Root.Props<Value> & {
  "aria-describedby"?: string | undefined
  "aria-invalid"?: boolean | "true" | "false" | undefined
  getAriaValueText?: ((formattedValue: string, value: number, index: number) => string) | undefined
}) {
  const _values = Array.isArray(value)
    ? value
    : typeof value === "number"
      ? [value]
      : Array.isArray(defaultValue)
        ? defaultValue
        : typeof defaultValue === "number"
          ? [defaultValue]
          : [min]

  const isInvalid = ariaInvalid === true || ariaInvalid === "true"

  return (
    <SliderPrimitive.Root
      className={cn("group/slider data-horizontal:w-full data-vertical:h-full", className)}
      data-slot="slider"
      data-invalid={isInvalid || undefined}
      defaultValue={defaultValue}
      value={value}
      min={min}
      max={max}
      thumbAlignment="edge"
      {...props}
    >
      <SliderPrimitive.Control className="relative flex w-full touch-none items-center py-2 select-none data-disabled:opacity-50 data-vertical:h-full data-vertical:min-h-40 data-vertical:w-auto data-vertical:flex-col data-vertical:px-2 data-vertical:py-0">
        <SliderPrimitive.Track
          data-slot="slider-track"
          className="relative grow overflow-clip rounded-full bg-input/90 select-none group-data-[invalid=true]/slider:ring-2 group-data-[invalid=true]/slider:ring-destructive/40 forced-colors:border forced-colors:border-[CanvasText] data-horizontal:h-2 data-horizontal:w-full data-vertical:h-full data-vertical:w-2"
        >
          <SliderPrimitive.Indicator
            data-slot="slider-range"
            className="bg-primary select-none group-data-[invalid=true]/slider:bg-destructive forced-colors:bg-[Highlight] data-horizontal:h-full data-vertical:w-full"
          />
        </SliderPrimitive.Track>
        {Array.from({ length: _values.length }, (_, index) => (
          <SliderPrimitive.Thumb
            data-slot="slider-thumb"
            key={index}
            aria-describedby={ariaDescribedBy}
            aria-invalid={ariaInvalid}
            {...(getAriaValueText ? { getAriaValueText } : {})}
            className="relative block h-4 w-6 shrink-0 rounded-full bg-background shadow-md ring-1 ring-input-border transition-[color,box-shadow,background-color] motion-reduce:transition-none select-none after:absolute after:-inset-2.5 sm:after:inset-0 hover:ring-3 hover:ring-ring/30 focus-visible:ring-3 focus-visible:ring-ring/30 focus-visible:outline-hidden group-data-[invalid=true]/slider:ring-destructive forced-colors:border forced-colors:border-[CanvasText] data-disabled:pointer-events-none data-disabled:opacity-50 data-vertical:h-6 data-vertical:w-4"
          />
        ))}
      </SliderPrimitive.Control>
    </SliderPrimitive.Root>
  )
}

export { Slider }
