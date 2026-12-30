import * as React from "react";
import {
  CopyIcon,
  LaptopIcon,
  MonitorIcon,
  RefreshCwIcon,
  SmartphoneIcon,
} from "lucide-react";
import { CopyButton, useCopyToClipboard } from "@/components/copy-button";
import { FormattedTimestamp } from "@/components/copyable-table-row";
import { LoadErrorAlert } from "@/components/load-error-alert";
import { SectionLoadingSkeleton } from "@/components/loading-state";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  ContextMenu,
  ContextMenuContent,
  ContextMenuGroup,
  ContextMenuItem,
  ContextMenuLabel,
  ContextMenuSeparator,
  ContextMenuTrigger,
} from "@/components/ui/context-menu";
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
  ItemActions,
  ItemContent,
  ItemDescription,
  ItemGroup,
  ItemMedia,
  ItemTitle,
} from "@/components/ui/item";
import { Spinner } from "@/components/ui/spinner";
import { interpolate, useI18n } from "@/i18n/context";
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
  const { copy } = useCopyToClipboard();

  const [loading, setLoading] = React.useState(true);
  const [refreshing, setRefreshing] = React.useState(false);
  const [loadError, setLoadError] = React.useState<string | null>(null);
  const [devices, setDevices] = React.useState<ZaloLinkedDeviceDTO[]>([]);
  const reqIdRef = React.useRef(0);

  const load = React.useCallback(
    async (isRefresh = false) => {
      const reqId = ++reqIdRef.current;
      if (isRefresh) {
        setRefreshing(true);
      } else {
        setLoading(true);
      }
      setLoadError(null);
      try {
        const list = await zaloApi.account.listDevices(accountId);
        if (reqIdRef.current !== reqId) return;
        setDevices(list);
      } catch (err) {
        if (reqIdRef.current !== reqId) return;
        setLoadError(err instanceof Error ? err.message : t.common.errorGeneric);
      } finally {
        if (reqIdRef.current === reqId) {
          setLoading(false);
          setRefreshing(false);
        }
      }
    },
    [accountId, t.common.errorGeneric],
  );

  React.useEffect(() => {
    setDevices([]);
    void load(false);
    return () => {
      reqIdRef.current += 1;
    };
  }, [load]);

  if (loading && devices.length === 0) {
    return <SectionLoadingSkeleton variant="list" rows={3} />;
  }

  if (loadError && devices.length === 0) {
    return <LoadErrorAlert message={loadError} onRetry={() => void load(false)} />;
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
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={refreshing}
            onClick={() => void load(true)}
          >
            {refreshing ? (
              <Spinner data-icon="inline-start" />
            ) : (
              <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
            )}
            <span>{t.common.refresh}</span>
          </Button>
        </EmptyContent>
      </Empty>
    );
  }

  return (
    <div className="flex flex-col gap-4">
      {loadError ? <LoadErrorAlert message={loadError} onRetry={() => void load(true)} /> : null}

      <div className="flex justify-end">
        <Button
          type="button"
          variant="outline"
          size="sm"
          disabled={refreshing}
          onClick={() => void load(true)}
        >
          {refreshing ? (
            <Spinner data-icon="inline-start" />
          ) : (
            <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
          )}
          <span>{t.common.refresh}</span>
        </Button>
      </div>

      <ItemGroup className="gap-2.5">
        {devices.map((device) => (
          <ContextMenu key={device.device_id}>
            <ContextMenuTrigger
              className="select-text"
              render={<Item variant="muted" size="sm" />}
            >
              <ItemMedia variant="icon" tone="muted">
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
                  {device.last_active_at > 0 ? (
                    <>
                      <span>{device.platform}</span>
                      {" · "}
                      <FormattedTimestamp
                        value={device.last_active_at}
                        locale={locale}
                        mode="relative"
                        formatLabel={(time) =>
                          interpolate(t.connections.zaloSettings.deviceLastActive, { time })
                        }
                      />
                    </>
                  ) : (
                    device.platform
                  )}
                </ItemDescription>
              </ItemContent>
              <ItemActions>
                <CopyButton
                  value={`${device.device_name} (${device.platform})`}
                  size="icon-xs"
                  label={t.common.copy}
                />
              </ItemActions>
            </ContextMenuTrigger>
            <ContextMenuContent>
              <ContextMenuGroup>
                <ContextMenuLabel className="truncate">{device.device_name}</ContextMenuLabel>
              </ContextMenuGroup>
              <ContextMenuSeparator />
              <ContextMenuGroup>
                <ContextMenuItem
                  onClick={() => void copy(`${device.device_name} (${device.platform})`)}
                >
                  <CopyIcon aria-hidden="true" />
                  <span>{t.common.copy}</span>
                </ContextMenuItem>
              </ContextMenuGroup>
            </ContextMenuContent>
          </ContextMenu>
        ))}
      </ItemGroup>
    </div>
  );
}
