import { cn } from "cn";
import { interpolate, useI18n } from "@/i18n/context";
import { formatRelativeTime } from "@/i18n/formatters";

export function OnlineStatusIndicator({
  online,
  lastOnlineAt,
  className,
}: {
  online: boolean;
  lastOnlineAt?: number | undefined;
  className?: string;
}) {
  const { locale, t } = useI18n();

  const label = online
    ? t.inbox.onlineNow
    : lastOnlineAt && lastOnlineAt > 0
      ? interpolate(t.contacts.lastOnlineLabel, {
          time: formatRelativeTime(lastOnlineAt, locale),
        })
      : t.common.offline;

  return (
    <span
      className={cn("inline-flex items-center gap-1.5 text-xs text-muted-foreground", className)}
      data-status-indicator=""
    >
      <span
        aria-hidden="true"
        data-status-dot=""
        className={cn(
          "size-2 shrink-0 rounded-full",
          online ? "bg-status-live" : "bg-input-border",
        )}
      />
      <span className={cn(online && "text-foreground", "tabular-nums")}>{label}</span>
    </span>
  );
}
