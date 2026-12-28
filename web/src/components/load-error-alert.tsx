import type * as React from "react";
import { RefreshCwIcon, TriangleAlertIcon } from "lucide-react";
import { Alert, AlertAction, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { useOptionalI18n } from "@/i18n/context";

export function LoadErrorAlert({
  message,
  title,
  icon,
  onRetry,
  retryLabel,
  retryDisabled = false,
  retrySize = "xs",
  className,
}: {
  message: string;
  title?: string;
  icon?: React.ReactNode;
  onRetry?: () => void;
  retryLabel?: string;
  retryDisabled?: boolean;
  retrySize?: "xs" | "sm";
  className?: string;
}) {
  const { t } = useOptionalI18n();

  return (
    <Alert variant="destructive" className={className}>
      {icon ?? <TriangleAlertIcon aria-hidden="true" />}
      <AlertTitle>{title ?? t.common.loadFailedTitle}</AlertTitle>
      <AlertDescription>{message}</AlertDescription>
      {onRetry ? (
        <AlertAction>
          <Button
            type="button"
            variant="outline"
            size={retrySize}
            disabled={retryDisabled}
            onClick={onRetry}
          >
            <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
            <span>{retryLabel ?? t.common.retryAction}</span>
          </Button>
        </AlertAction>
      ) : null}
    </Alert>
  );
}
