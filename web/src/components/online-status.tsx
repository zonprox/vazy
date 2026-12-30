import { cn } from "cn";
import { FormattedTimestamp } from "@/components/copyable-table-row";
import { interpolate, useI18n } from "@/i18n/context";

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

  return (
    <span
      className={cn(
        "inline-flex items-center gap-1.5 text-xs text-muted-foreground forced-colors:rounded-full forced-colors:px-1.5",
        className,
      )}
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
      {online ? (
        <span className="text-foreground tabular-nums">{t.inbox.onlineNow}</span>
      ) : lastOnlineAt && lastOnlineAt > 0 ? (
        <FormattedTimestamp
          value={lastOnlineAt}
          locale={locale}
          mode="relative"
          formatLabel={(time) => interpolate(t.contacts.lastOnlineLabel, { time })}
        />
      ) : (
        <span className="tabular-nums">{t.common.offline}</span>
      )}
    </span>
  );
}
