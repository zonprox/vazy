import * as React from "react";
import { cn } from "cn";
import { SearchIcon, XIcon } from "lucide-react";
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupInput,
} from "@/components/ui/input-group";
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
  trailingAddon,
}: SearchInputProps) {
  const { t } = useOptionalI18n();
  const { onCompositionEnd, isImeComposing } = useImeEnterGuard();

  return (
    <search className={cn("min-w-0", className)}>
      <InputGroup data-disabled={disabled ? "true" : undefined}>
        <InputGroupAddon align="inline-start">
          <SearchIcon aria-hidden="true" />
        </InputGroupAddon>
        <InputGroupInput
          id={id}
          type="search"
          disabled={disabled}
          aria-label={ariaLabel ?? placeholder}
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
            }
          }}
          onChange={(e) => onValueChange(e.target.value)}
        />
        {value ? (
          <InputGroupAddon align="inline-end">
            <InputGroupButton
              size="icon-xs"
              disabled={disabled}
              aria-label={t.common.clear}
              onClick={() => onValueChange("")}
            >
              <XIcon aria-hidden="true" />
            </InputGroupButton>
          </InputGroupAddon>
        ) : null}
        {trailingAddon}
      </InputGroup>
    </search>
  );
}
