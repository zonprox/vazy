import { RefreshCwIcon, TriangleAlertIcon } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { useOptionalI18n } from "@/i18n/context";

export function LoadErrorAlert({
  message,
  title,
  onRetry,
  retryLabel,
  className,
}: {
  message: string;
  title?: string;
  onRetry?: () => void;
  retryLabel?: string;
  className?: string;
}) {
  const { t } = useOptionalI18n();

  return (
    <Alert variant="destructive" className={className}>
      <TriangleAlertIcon aria-hidden="true" />
      <AlertTitle>{title ?? t.common.loadFailedTitle}</AlertTitle>
      <AlertDescription className="flex flex-wrap items-center justify-between gap-2">
        <span>{message}</span>
        {onRetry ? (
          <Button type="button" variant="outline" size="xs" onClick={onRetry}>
            <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
            <span>{retryLabel ?? t.common.retryAction}</span>
          </Button>
        ) : null}
      </AlertDescription>
    </Alert>
  );
}
