import * as React from "react";
import { cn } from "cn";
import { EyeIcon, EyeOffIcon } from "lucide-react";
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupInput,
} from "@/components/ui/input-group";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { useOptionalI18n } from "@/i18n/context";

export function PasswordInput({
  className,
  inputClassName,
  disabled,
  ...props
}: Omit<React.ComponentProps<"input">, "type"> & {
  inputClassName?: string | undefined;
}) {
  const { t } = useOptionalI18n();
  const [visible, setVisible] = React.useState(false);

  return (
    <InputGroup data-disabled={disabled ? "true" : undefined} className={className}>
      <InputGroupInput
        type={visible ? "text" : "password"}
        disabled={disabled}
        className={cn("base-ui-hide-native-reveal", inputClassName)}
        {...props}
      />
      <InputGroupAddon align="inline-end">
        <Tooltip>
          <TooltipTrigger
            render={
              <InputGroupButton
                type="button"
                size="icon-xs"
                disabled={disabled}
                aria-pressed={visible}
                aria-label={visible ? t.common.hideValue : t.common.showValue}
                onClick={() => setVisible((prev) => !prev)}
              />
            }
          >
            {visible ? <EyeOffIcon aria-hidden="true" /> : <EyeIcon aria-hidden="true" />}
          </TooltipTrigger>
          <TooltipContent>
            {visible ? t.common.hideValue : t.common.showValue}
          </TooltipContent>
        </Tooltip>
      </InputGroupAddon>
    </InputGroup>
  );
}
