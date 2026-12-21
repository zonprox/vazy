import * as React from "react";
import { EyeIcon, EyeOffIcon } from "lucide-react";
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupInput,
} from "@/components/ui/input-group";
import { useOptionalI18n } from "@/i18n/context";

export function PasswordInput({
  className,
  disabled,
  ...props
}: Omit<React.ComponentProps<"input">, "type">) {
  const { t } = useOptionalI18n();
  const [visible, setVisible] = React.useState(false);

  return (
    <InputGroup data-disabled={disabled ? "true" : undefined}>
      <InputGroupInput
        type={visible ? "text" : "password"}
        disabled={disabled}
        className={className}
        {...props}
      />
      <InputGroupAddon align="inline-end">
        <InputGroupButton
          type="button"
          size="icon-xs"
          disabled={disabled}
          aria-pressed={visible}
          aria-label={visible ? t.common.hideValue : t.common.showValue}
          onClick={() => setVisible((prev) => !prev)}
        >
          {visible ? <EyeOffIcon aria-hidden="true" /> : <EyeIcon aria-hidden="true" />}
        </InputGroupButton>
      </InputGroupAddon>
    </InputGroup>
  );
}
