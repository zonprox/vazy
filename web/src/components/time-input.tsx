import type * as React from "react";
import { cn } from "cn";
import { ClockIcon } from "lucide-react";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";

export interface TimeInputProps extends Omit<React.ComponentProps<"input">, "type"> {
  inputClassName?: string | undefined;
}

export function TimeInput({
  className,
  inputClassName,
  disabled,
  ...props
}: TimeInputProps) {
  return (
    <InputGroup data-disabled={disabled ? "true" : undefined} className={className}>
      <InputGroupAddon align="inline-start">
        <ClockIcon aria-hidden="true" />
      </InputGroupAddon>
      <InputGroupInput
        type="time"
        disabled={disabled}
        className={cn("tabular-nums", inputClassName)}
        {...props}
      />
    </InputGroup>
  );
}
