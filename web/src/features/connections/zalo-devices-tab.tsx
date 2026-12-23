import * as React from "react";
import {
  LaptopIcon,
  MonitorIcon,
  RefreshCwIcon,
  SmartphoneIcon,
} from "lucide-react";
import { LoadErrorAlert } from "@/components/load-error-alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Empty,
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import {
  Item,
  ItemContent,
  ItemDescription,
  ItemGroup,
  ItemMedia,
  ItemTitle,
} from "@/components/ui/item";
import { Skeleton } from "@/components/ui/skeleton";
import { interpolate, useI18n } from "@/i18n/context";
import { formatRelativeTime } from "@/i18n/formatters";
import { zaloApi, type ZaloLinkedDeviceDTO } from "@/lib/api-zalo";

function DevicePlatformIcon({ platform }: { platform: string }) {
  const lower = platform.toLowerCase();
  if (lower.includes("ios") || lower.includes("android") || lower.includes("mobile")) {
    return <SmartphoneIcon aria-hidden="true" />;
  }
  if (lower.includes("web") || lower.includes("browser") || lower.includes("chrome")) {
    return <MonitorIcon aria-hidden="true" />;
  }
  return <LaptopIcon aria-hidden="true" />;
}

export function ZaloDevicesTab({ accountId }: { accountId: string }) {
  const { locale, t } = useI18n();

  const [loading, setLoading] = React.useState(true);
  const [loadError, setLoadError] = React.useState<string | null>(null);
  const [devices, setDevices] = React.useState<ZaloLinkedDeviceDTO[]>([]);

  const load = React.useCallback(async () => {
    setLoading(true);
    setLoadError(null);
    try {
      const list = await zaloApi.account.listDevices(accountId);
      setDevices(list);
    } catch (err) {
      setLoadError(err instanceof Error ? err.message : t.common.errorGeneric);
    } finally {
      setLoading(false);
    }
  }, [accountId, t.common.errorGeneric]);

  React.useEffect(() => {
    void load();
  }, [load]);

  if (loading) {
    return (
      <div className="flex flex-col gap-3">
        <Skeleton className="h-18 w-full rounded-3xl" />
        <Skeleton className="h-18 w-full rounded-3xl" />
      </div>
    );
  }

  if (loadError) {
    return <LoadErrorAlert message={loadError} onRetry={() => void load()} />;
  }

  if (devices.length === 0) {
    return (
      <Empty>
        <EmptyHeader>
          <EmptyMedia variant="icon">
            <LaptopIcon aria-hidden="true" />
          </EmptyMedia>
          <EmptyTitle>{t.connections.zaloSettings.noDevicesTitle}</EmptyTitle>
          <EmptyDescription>{t.connections.zaloSettings.noDevicesDescription}</EmptyDescription>
        </EmptyHeader>
        <EmptyContent>
          <Button type="button" variant="outline" size="sm" onClick={() => void load()}>
            <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
            <span>{t.common.refresh}</span>
          </Button>
        </EmptyContent>
      </Empty>
    );
  }

  return (
    <div className="flex flex-col gap-4">
      <div className="flex justify-end">
        <Button type="button" variant="outline" size="sm" onClick={() => void load()}>
          <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
          <span>{t.common.refresh}</span>
        </Button>
      </div>

      <ItemGroup className="gap-2.5">
        {devices.map((device) => (
          <Item key={device.device_id} role="listitem" variant="muted" size="sm">
            <ItemMedia variant="icon" className="text-muted-foreground">
              <DevicePlatformIcon platform={device.platform} />
            </ItemMedia>
            <ItemContent className="min-w-0">
              <ItemTitle>
                <span className="truncate">{device.device_name}</span>
                {device.is_current ? (
                  <Badge variant="secondary">
                    {t.connections.zaloSettings.deviceCurrentBadge}
                  </Badge>
                ) : null}
              </ItemTitle>
              <ItemDescription className="text-xs tabular-nums">
                {device.platform} ·{" "}
                {interpolate(t.connections.zaloSettings.deviceLastActive, {
                  time: formatRelativeTime(device.last_active_at, locale),
                })}
              </ItemDescription>
            </ItemContent>
          </Item>
        ))}
      </ItemGroup>
    </div>
  );
}
