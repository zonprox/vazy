import { cn } from "cn";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { interpolate, useI18n } from "@/i18n/context";
import {
  formatContactNameText,
  resolveContactNames,
  type ContactNameInput,
  type ResolvedContactNames,
} from "@/lib/contact-name";

export { formatContactNameText, resolveContactNames };
export type { ContactNameInput, ResolvedContactNames };

export interface ContactNameProps extends ContactNameInput {
  className?: string;
  primaryClassName?: string;
  secondaryClassName?: string;
  showOriginalInline?: boolean;
  /** Set `false` when rendered inside a `<button>` or `<a>` to avoid nested interactive elements. */
  focusable?: boolean;
}

export function ContactName({
  displayName,
  alias,
  originalName,
  zaloName,
  fallback,
  className,
  primaryClassName,
  secondaryClassName,
  showOriginalInline = false,
  focusable = true,
}: ContactNameProps) {
  const { t } = useI18n();
  const { primary, secondary } = resolveContactNames({
    displayName,
    alias,
    originalName,
    zaloName,
    fallback,
  });

  if (!secondary) {
    return <span className={cn("min-w-0 truncate", primaryClassName, className)}>{primary}</span>;
  }

  if (showOriginalInline) {
    return (
      <span className={cn("min-w-0 truncate", className)}>
        <span className={primaryClassName}>{primary}</span>{" "}
        <span className={cn("font-normal text-muted-foreground", secondaryClassName)}>
          ({secondary})
        </span>
      </span>
    );
  }

  const tooltipLabel = interpolate(t.contacts.originalNameTooltip, { name: secondary });

  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <span
            tabIndex={focusable ? 0 : undefined}
            className={cn(
              "min-w-0 truncate underline decoration-muted-foreground/40 decoration-dotted underline-offset-2",
              focusable &&
                "rounded-sm outline-none focus-visible:ring-2 focus-visible:ring-ring/30",
              primaryClassName,
              className,
            )}
          />
        }
      >
        {primary}
      </TooltipTrigger>
      <TooltipContent side="top">{tooltipLabel}</TooltipContent>
    </Tooltip>
  );
}
