import { cn } from "cn";
import { CircleCheckIcon, TriangleAlertIcon, UnplugIcon } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import {
  ACCOUNT_COLOR_SWATCHES,
  getAccountColorDotClass,
} from "@/features/connections/account-colors";
import { useI18n } from "@/i18n/context";
import type { AccountStatus, ZaloAccountDTO } from "@/lib/api";

export function isAttentionAccountStatus(status: AccountStatus): boolean {
  return status === "paused_duplicate_session" || status === "rate_limited" || status === "error";
}

export function accountHasSession(acc: ZaloAccountDTO): boolean {
  if (acc.has_session !== undefined) return acc.has_session;
  return Boolean(
    acc.zalo_uid ||
      acc.status === "connected" ||
      acc.status === "connecting" ||
      acc.status === "paused_duplicate_session",
  );
}

export function AccountColorDot({
  colorTag,
  className,
}: {
  colorTag?: string | null | undefined;
  className?: string;
}) {
  return (
    <span
      aria-hidden="true"
      className={cn("size-2 shrink-0 rounded-full", getAccountColorDotClass(colorTag ?? "blue"), className)}
    />
  );
}

export function AccountBadge({
  label,
  colorTag,
  variant = "outline",
  className,
}: {
  label: string;
  colorTag?: string | null | undefined;
  variant?: "outline" | "secondary";
  className?: string;
}) {
  return (
    <Badge variant={variant} className={cn("max-w-44", className)}>
      {colorTag ? <AccountColorDot colorTag={colorTag} className="size-1.5" /> : null}
      <span className="truncate">{label}</span>
    </Badge>
  );
}

export function AccountStatusBadge({ status }: { status: AccountStatus }) {
  const { t } = useI18n();
  const label = t.connections.statusLabels[status] ?? status;
  const isConnected = status === "connected";
  const isRateLimited = status === "rate_limited";
  const isAlert = isAttentionAccountStatus(status);

  const variant = isConnected
    ? "success"
    : isRateLimited
      ? "warning"
      : isAlert
        ? "destructive"
        : "outline";

  return (
    <Badge variant={variant} data-status-indicator="">
      {isConnected ? (
        <CircleCheckIcon data-icon="inline-start" aria-hidden="true" />
      ) : isAlert ? (
        <TriangleAlertIcon data-icon="inline-start" aria-hidden="true" />
      ) : (
        <UnplugIcon data-icon="inline-start" aria-hidden="true" />
      )}
      <span>{label}</span>
    </Badge>
  );
}

export function AccountColorPicker({
  value,
  onValueChange,
  labelledBy,
  disabled,
}: {
  value: string;
  onValueChange: (next: string) => void;
  labelledBy: string;
  disabled?: boolean;
}) {
  const { t } = useI18n();

  return (
    <ToggleGroup
      size="sm"
      variant="outline"
      spacing={1}
      disabled={disabled}
      className="flex-wrap"
      aria-labelledby={labelledBy}
      value={[value]}
      onValueChange={(vals) => {
        const next = vals[0];
        if (next) onValueChange(next);
      }}
    >
      {ACCOUNT_COLOR_SWATCHES.map((swatch) => (
        <ToggleGroupItem key={swatch.value} value={swatch.value}>
          <span
            aria-hidden="true"
            className={cn("size-2.5 shrink-0 rounded-full", swatch.dotClass)}
          />
          <span>{t.connections.colors[swatch.value]}</span>
        </ToggleGroupItem>
      ))}
    </ToggleGroup>
  );
}
