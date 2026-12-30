import * as React from "react";
import { cn } from "cn";
import { enUS } from "date-fns/locale/en-US";
import { vi } from "date-fns/locale/vi";
import { CalendarIcon, XIcon } from "lucide-react";
import { TimeInput } from "@/components/time-input";
import { Button } from "@/components/ui/button";
import { ButtonGroup } from "@/components/ui/button-group";
import { Calendar } from "@/components/ui/calendar";
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { Separator } from "@/components/ui/separator";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { useI18n } from "@/i18n/context";
import { formatDate, formatDateTime } from "@/i18n/formatters";
import {
  epochToLocalDateTimeInput,
  formatLocalDateValue,
  localDateTimeInputToEpochSec,
  pad2,
  parseLocalDateTimeValue,
  parseLocalDateValue,
} from "@/lib/date-value";

export {
  epochToLocalDateTimeInput,
  formatLocalDateValue,
  localDateTimeInputToEpochSec,
  parseLocalDateTimeValue,
  parseLocalDateValue,
};

export interface DatePickerProps {
  id?: string | undefined;
  value: string;
  onValueChange: (next: string) => void;
  placeholder?: string | undefined;
  disabled?: boolean | undefined;
  invalid?: boolean | undefined;
  describedBy?: string | undefined;
  captionLayout?: "label" | "dropdown" | undefined;
  startMonth?: Date | undefined;
  endMonth?: Date | undefined;
  clearable?: boolean | undefined;
  className?: string | undefined;
}

export function DatePicker({
  id,
  value,
  onValueChange,
  placeholder,
  disabled = false,
  invalid = false,
  describedBy,
  captionLayout = "label",
  startMonth,
  endMonth,
  clearable = true,
  className,
}: DatePickerProps) {
  const { locale, t } = useI18n();
  const [open, setOpen] = React.useState(false);

  const selected = React.useMemo(() => parseLocalDateValue(value), [value]);
  const calendarLocale = locale === "vi" ? vi : enUS;
  const displayLabel = selected ? formatDate(selected.getTime(), locale) : (placeholder ?? t.common.pickDate);
  const showClear = clearable && Boolean(selected) && !disabled;

  const triggerButton = (
    <PopoverTrigger
      render={
        <Button
          id={id}
          type="button"
          variant="input"
          size="input"
          disabled={disabled}
          data-placeholder={!selected || undefined}
          aria-invalid={invalid || undefined}
          aria-describedby={describedBy}
          className="min-w-0 flex-1 justify-start tabular-nums"
        />
      }
    >
      <CalendarIcon data-icon="inline-start" aria-hidden="true" />
      <span className="truncate">{displayLabel}</span>
    </PopoverTrigger>
  );

  return (
    <ButtonGroup className={cn("w-full", className)}>
      <Popover open={open} onOpenChange={setOpen}>
        {triggerButton}
        <PopoverContent align="start" className="w-auto p-0">
          <Calendar
            mode="single"
            locale={calendarLocale}
            defaultMonth={selected ?? new Date()}
            captionLayout={captionLayout}
            {...(selected ? { selected } : {})}
            {...(startMonth ? { startMonth } : {})}
            {...(endMonth ? { endMonth } : {})}
            onSelect={(day) => {
              if (!day) return;
              onValueChange(formatLocalDateValue(day));
              setOpen(false);
            }}
          />
          <Separator />
          <div className="flex items-center justify-between gap-2 p-2">
            <Button
              type="button"
              variant="ghost"
              size="xs"
              onClick={() => {
                onValueChange(formatLocalDateValue(new Date()));
                setOpen(false);
              }}
            >
              {t.common.today}
            </Button>
            {clearable && selected ? (
              <Button
                type="button"
                variant="ghost"
                size="xs"
                onClick={() => {
                  onValueChange("");
                  setOpen(false);
                }}
              >
                {t.common.clear}
              </Button>
            ) : null}
          </div>
        </PopoverContent>
      </Popover>
      {showClear ? (
        <Tooltip>
          <TooltipTrigger
            render={
              <Button
                type="button"
                variant="input"
                size="icon-input"
                aria-label={t.common.clearDate}
                onClick={() => onValueChange("")}
              />
            }
          >
            <XIcon aria-hidden="true" />
          </TooltipTrigger>
          <TooltipContent>{t.common.clearDate}</TooltipContent>
        </Tooltip>
      ) : null}
    </ButtonGroup>
  );
}

export interface DateTimePickerProps {
  id?: string | undefined;
  value: string;
  onValueChange: (next: string) => void;
  placeholder?: string | undefined;
  disabled?: boolean | undefined;
  invalid?: boolean | undefined;
  describedBy?: string | undefined;
  clearable?: boolean | undefined;
  defaultTime?: string | undefined;
  className?: string | undefined;
}

export function DateTimePicker({
  id,
  value,
  onValueChange,
  placeholder,
  disabled = false,
  invalid = false,
  describedBy,
  clearable = true,
  defaultTime = "09:00",
  className,
}: DateTimePickerProps) {
  const { locale, t } = useI18n();
  const [open, setOpen] = React.useState(false);
  const timeInputId = React.useId();

  const parsed = React.useMemo(() => parseLocalDateTimeValue(value), [value]);
  const [month, setMonth] = React.useState<Date>(() => parsed?.date ?? new Date());
  const calendarLocale = locale === "vi" ? vi : enUS;
  const currentTime = parsed?.time ?? defaultTime;
  const displayLabel = parsed
    ? formatDateTime(parsed.date.getTime(), locale)
    : (placeholder ?? t.common.pickDateTime);
  const showClear = clearable && Boolean(parsed) && !disabled;

  const handleOpenChange = React.useCallback(
    (nextOpen: boolean) => {
      if (nextOpen) {
        setMonth(parsed?.date ?? new Date());
      }
      setOpen(nextOpen);
    },
    [parsed?.date],
  );

  const commitDateAndTime = (date: Date, time: string) => {
    const safeTime = /^\d{2}:\d{2}$/.test(time) ? time : defaultTime;
    onValueChange(`${formatLocalDateValue(date)}T${safeTime}`);
  };

  const triggerButton = (
    <PopoverTrigger
      render={
        <Button
          id={id}
          type="button"
          variant="input"
          size="input"
          disabled={disabled}
          data-placeholder={!parsed || undefined}
          aria-invalid={invalid || undefined}
          aria-describedby={describedBy}
          className="min-w-0 flex-1 justify-start tabular-nums"
        />
      }
    >
      <CalendarIcon data-icon="inline-start" aria-hidden="true" />
      <span className="truncate">{displayLabel}</span>
    </PopoverTrigger>
  );

  return (
    <ButtonGroup className={cn("w-full", className)}>
      <Popover open={open} onOpenChange={handleOpenChange}>
        {triggerButton}
        <PopoverContent align="start" className="w-auto p-0">
          <Calendar
            mode="single"
            locale={calendarLocale}
            month={month}
            onMonthChange={setMonth}
            {...(parsed?.date ? { selected: parsed.date } : {})}
            onSelect={(day) => {
              if (!day) return;
              setMonth(day);
              commitDateAndTime(day, currentTime);
            }}
          />
          <Separator />
          <FieldGroup className="gap-2.5 p-3">
            <Field orientation="horizontal" data-disabled={disabled || undefined}>
              <FieldLabel
                htmlFor={timeInputId}
                className="shrink-0 text-muted-foreground"
              >
                {t.common.timeLabel}
              </FieldLabel>
              <TimeInput
                id={timeInputId}
                value={currentTime}
                disabled={disabled}
                className="w-36"
                onChange={(e) => {
                  const nextTime = e.target.value;
                  if (!nextTime) return;
                  commitDateAndTime(parsed?.date ?? new Date(), nextTime);
                }}
              />
            </Field>
            <div className="flex items-center justify-between gap-2">
              <Button
                type="button"
                variant="ghost"
                size="xs"
                onClick={() => {
                  const now = new Date();
                  setMonth(now);
                  commitDateAndTime(
                    now,
                    parsed?.time ?? `${pad2(now.getHours())}:${pad2(now.getMinutes())}`,
                  );
                }}
              >
                {t.common.today}
              </Button>
              <div className="flex items-center gap-1.5">
                {clearable && parsed ? (
                  <Button
                    type="button"
                    variant="ghost"
                    size="xs"
                    onClick={() => {
                      onValueChange("");
                      setOpen(false);
                    }}
                  >
                    {t.common.clear}
                  </Button>
                ) : null}
                <Button type="button" variant="secondary" size="xs" onClick={() => setOpen(false)}>
                  {t.common.close}
                </Button>
              </div>
            </div>
          </FieldGroup>
        </PopoverContent>
      </Popover>
      {showClear ? (
        <Tooltip>
          <TooltipTrigger
            render={
              <Button
                type="button"
                variant="input"
                size="icon-input"
                aria-label={t.common.clearDate}
                onClick={() => onValueChange("")}
              />
            }
          >
            <XIcon aria-hidden="true" />
          </TooltipTrigger>
          <TooltipContent>{t.common.clearDate}</TooltipContent>
        </Tooltip>
      ) : null}
    </ButtonGroup>
  );
}
