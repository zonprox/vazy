import { cn } from "cn";
import { CircleCheckIcon, ShieldIcon, TriangleAlertIcon, UnplugIcon } from "lucide-react";
import { Avatar, AvatarBadge, AvatarFallback, AvatarImage } from "@/components/ui/avatar";
import { Badge } from "@/components/ui/badge";
import { HoverCard, HoverCardContent, HoverCardTrigger } from "@/components/ui/hover-card";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import {
  ACCOUNT_COLOR_SWATCHES,
  getAccountColorDotClass,
} from "@/features/connections/account-colors";
import { useI18n } from "@/i18n/context";
import { formatRelativeTime } from "@/i18n/formatters";
import type { AccountStatus, ZaloAccountDTO } from "@/lib/api";
import { initialsFromName } from "@/lib/initials";
import { sanitizeImageSrc } from "@/lib/media-url";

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

export function AccountAvatarBadge({ status }: { status: AccountStatus }) {
  if (status === "connected") {
    return <AvatarBadge aria-hidden="true" data-status-dot="" className="bg-status-live" />;
  }
  if (status === "rate_limited") {
    return <AvatarBadge aria-hidden="true" data-status-dot="" className="bg-chart-3" />;
  }
  if (isAttentionAccountStatus(status)) {
    return <AvatarBadge aria-hidden="true" data-status-dot="" className="bg-destructive" />;
  }
  return null;
}

export function AccountHoverCardContent({
  account,
  align = "start",
  side = "bottom",
}: {
  account: ZaloAccountDTO;
  align?: "start" | "center" | "end";
  side?: "top" | "bottom" | "left" | "right";
}) {
  const { locale, t } = useI18n();
  const avatarSrc = sanitizeImageSrc(account.avatar_url);

  return (
    <HoverCardContent align={align} side={side}>
      <div className="flex items-start gap-3">
        <Avatar size="lg">
          {avatarSrc ? (
            <AvatarImage src={avatarSrc} alt={account.display_name || account.label} />
          ) : null}
          <AvatarFallback>{initialsFromName(account.label)}</AvatarFallback>
          <AccountAvatarBadge status={account.status} />
        </Avatar>
        <div className="flex min-w-0 flex-1 flex-col gap-1">
          <p className="truncate font-medium text-foreground">{account.label}</p>
          <p className="truncate text-xs text-muted-foreground">
            {account.display_name || account.zalo_uid || "—"}
          </p>
          <div className="flex flex-wrap items-center gap-1.5 pt-1">
            <AccountStatusBadge status={account.status} />
            {account.has_proxy ? (
              <Badge variant="outline">
                <ShieldIcon data-icon="inline-start" aria-hidden="true" />
                <span>{t.connections.proxyConfigured}</span>
              </Badge>
            ) : null}
          </div>
          {account.last_connected_at > 0 ? (
            <p className="pt-0.5 text-xs text-muted-foreground tabular-nums">
              {formatRelativeTime(account.last_connected_at, locale)}
            </p>
          ) : null}
        </div>
      </div>
    </HoverCardContent>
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
      data-status-dot=""
      className={cn("size-2 shrink-0 rounded-full", getAccountColorDotClass(colorTag ?? "blue"), className)}
    />
  );
}

export function AccountBadge({
  label,
  colorTag,
  account,
  variant = "outline",
  className,
}: {
  label: string;
  colorTag?: string | null | undefined;
  account?: ZaloAccountDTO | undefined;
  variant?: "outline" | "secondary";
  className?: string;
}) {
  const resolvedColorTag = colorTag ?? account?.color_tag;

  if (account) {
    return (
      <HoverCard>
        <HoverCardTrigger
          render={
            <Badge
              variant={variant}
              tabIndex={0}
              className={cn("max-w-44 cursor-default outline-none", className)}
            />
          }
        >
          {resolvedColorTag ? (
            <AccountColorDot colorTag={resolvedColorTag} className="size-1.5" />
          ) : null}
          <span className="truncate">{label}</span>
        </HoverCardTrigger>
        <AccountHoverCardContent account={account} />
      </HoverCard>
    );
  }

  return (
    <Badge variant={variant} className={cn("max-w-44", className)}>
      {resolvedColorTag ? (
        <AccountColorDot colorTag={resolvedColorTag} className="size-1.5" />
      ) : null}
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
