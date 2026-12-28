import * as React from "react";
import { cn } from "cn";
import { SearchIcon, XIcon } from "lucide-react";
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupInput,
} from "@/components/ui/input-group";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import { useOptionalI18n } from "@/i18n/context";

export interface SearchInputProps {
  value: string;
  onValueChange: (value: string) => void;
  placeholder: string;
  ariaLabel?: string;
  className?: string;
  inputClassName?: string;
  id?: string;
  disabled?: boolean;
  onSubmitEnter?: () => void;
  allowFormSubmit?: boolean;
  trailingAddon?: React.ReactNode;
}

export function SearchInput({
  value,
  onValueChange,
  placeholder,
  ariaLabel,
  className,
  inputClassName,
  id,
  disabled,
  onSubmitEnter,
  allowFormSubmit = false,
  trailingAddon,
}: SearchInputProps) {
  const { t } = useOptionalI18n();
  const { onCompositionEnd, isImeComposing } = useImeEnterGuard();
  const inputRef = React.useRef<HTMLInputElement>(null);
  const resolvedLabel = ariaLabel ?? placeholder;

  return (
    <search aria-label={resolvedLabel} className={cn("min-w-0", className)}>
      <InputGroup data-disabled={disabled ? "true" : undefined}>
        <InputGroupAddon align="inline-start">
          <SearchIcon aria-hidden="true" />
        </InputGroupAddon>
        <InputGroupInput
          ref={inputRef}
          id={id}
          type="search"
          disabled={disabled}
          aria-label={resolvedLabel}
          placeholder={placeholder}
          autoCorrect="off"
          autoCapitalize="none"
          spellCheck={false}
          value={value}
          className={inputClassName}
          onCompositionEnd={onCompositionEnd}
          onKeyDown={(e) => {
            if (e.key !== "Enter") return;
            if (isImeComposing(e)) {
              e.preventDefault();
              return;
            }
            if (onSubmitEnter) {
              e.preventDefault();
              onSubmitEnter();
              return;
            }
            if (!allowFormSubmit) {
              e.preventDefault();
            }
          }}
          onChange={(e) => onValueChange(e.target.value)}
        />
        {value ? (
          <InputGroupAddon align="inline-end" className={trailingAddon ? "pe-1" : undefined}>
            <Tooltip>
              <TooltipTrigger
                render={
                  <InputGroupButton
                    type="button"
                    size="icon-xs"
                    disabled={disabled}
                    aria-label={t.common.clear}
                    onClick={() => {
                      onValueChange("");
                      inputRef.current?.focus();
                    }}
                  />
                }
              >
                <XIcon aria-hidden="true" />
              </TooltipTrigger>
              <TooltipContent>{t.common.clear}</TooltipContent>
            </Tooltip>
          </InputGroupAddon>
        ) : null}
        {trailingAddon}
      </InputGroup>
    </search>
  );
}
