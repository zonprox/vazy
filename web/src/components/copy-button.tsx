import * as React from "react";
import { CheckIcon, CopyIcon } from "lucide-react";
import { Button } from "@/components/ui/button";
import { toast } from "@/components/ui/toast";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { useOptionalI18n } from "@/i18n/context";

export function useCopyToClipboard(resetMs = 2000) {
  const { t } = useOptionalI18n();
  const [copiedKey, setCopiedKey] = React.useState<string | null>(null);
  const timerRef = React.useRef<ReturnType<typeof setTimeout> | null>(null);

  React.useEffect(() => {
    return () => {
      if (timerRef.current !== null) {
        clearTimeout(timerRef.current);
      }
    };
  }, []);

  const copy = React.useCallback(
    async (value: string, key = "__default", opts?: { toastTitle?: string; silent?: boolean }) => {
      if (!value) return false;
      try {
        await navigator.clipboard.writeText(value);
        setCopiedKey(key);
        if (timerRef.current !== null) {
          clearTimeout(timerRef.current);
        }
        timerRef.current = setTimeout(() => {
          setCopiedKey((prev) => (prev === key ? null : prev));
          timerRef.current = null;
        }, resetMs);
        if (!opts?.silent) {
          toast.add({ title: opts?.toastTitle ?? t.common.copied, type: "success" });
        }
        return true;
      } catch {
        toast.add({ title: t.common.errorGeneric, type: "error" });
        return false;
      }
    },
    [resetMs, t.common.copied, t.common.errorGeneric],
  );

  return {
    copiedKey,
    isCopied: (key = "__default") => copiedKey === key,
    copy,
  };
}

export function CopyButton({
  value,
  label,
  copiedLabel,
  variant = "ghost",
  size,
  iconOnly = true,
  disabled = false,
  className,
}: {
  value: string;
  label?: string;
  copiedLabel?: string;
  variant?: React.ComponentProps<typeof Button>["variant"];
  size?: React.ComponentProps<typeof Button>["size"];
  iconOnly?: boolean;
  disabled?: boolean;
  className?: string;
}) {
  const { t } = useOptionalI18n();
  const { isCopied, copy } = useCopyToClipboard();
  const copied = isCopied();
  const resolvedLabel = label ?? t.common.copy;
  const resolvedCopied = copiedLabel ?? t.common.copied;
  const resolvedSize = size ?? (iconOnly ? "icon-xs" : "sm");
  const isDisabled = disabled || !value;

  if (!iconOnly) {
    return (
      <>
        <Button
          type="button"
          variant={variant}
          size={resolvedSize}
          disabled={isDisabled}
          className={className}
          onClick={() => void copy(value)}
        >
          {copied ? (
            <CheckIcon data-icon="inline-start" aria-hidden="true" />
          ) : (
            <CopyIcon data-icon="inline-start" aria-hidden="true" />
          )}
          <span>{copied ? resolvedCopied : resolvedLabel}</span>
        </Button>
        <span aria-live="polite" className="sr-only">
          {copied ? resolvedCopied : ""}
        </span>
      </>
    );
  }

  return (
    <>
      <Tooltip>
        <TooltipTrigger
          render={
            <Button
              type="button"
              variant={variant}
              size={resolvedSize}
              disabled={isDisabled}
              className={className}
              aria-label={copied ? resolvedCopied : resolvedLabel}
              onClick={() => void copy(value)}
            />
          }
        >
          {copied ? <CheckIcon aria-hidden="true" /> : <CopyIcon aria-hidden="true" />}
        </TooltipTrigger>
        <TooltipContent>{copied ? resolvedCopied : resolvedLabel}</TooltipContent>
      </Tooltip>
      <span aria-live="polite" className="sr-only">
        {copied ? resolvedCopied : ""}
      </span>
    </>
  );
}
