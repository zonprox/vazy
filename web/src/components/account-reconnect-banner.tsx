import * as React from "react";
import { QrCodeIcon, RefreshCwIcon, TriangleAlertIcon } from "lucide-react";
import { accountHasSession } from "@/components/account-badge";
import { Alert, AlertAction, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Spinner } from "@/components/ui/spinner";
import { toast } from "@/components/ui/toast";
import { interpolate, useI18n } from "@/i18n/context";
import { api, ApiError, type ZaloAccountDTO } from "@/lib/api";
import { useWorkspace } from "@/lib/workspace-context";

export function isReconnectBannerAccount(account: ZaloAccountDTO | null | undefined): boolean {
  if (!account) return false;
  if (account.status === "session_expired") return true;
  if (account.status === "paused_duplicate_session") return true;
  if ((account.status === "disconnected" || account.status === "error") && accountHasSession(account)) {
    return true;
  }
  return false;
}

export function AccountReconnectBanner({
  account,
  className,
}: {
  account: ZaloAccountDTO;
  className?: string | undefined;
}) {
  const { t } = useI18n();
  const { refreshAccounts, requestRelinkQR } = useWorkspace();
  const [reconnecting, setReconnecting] = React.useState(false);

  const isExpired = account.status === "session_expired" || !accountHasSession(account);
  const name = account.label || account.display_name || account.zalo_uid;

  const title = isExpired
    ? interpolate(t.connections.reconnectBannerExpiredTitle, { name })
    : interpolate(t.connections.reconnectBannerTitle, { name });

  const description = isExpired
    ? t.connections.reconnectBannerExpiredDescription
    : account.status === "paused_duplicate_session"
      ? t.connections.duplicateSessionAlert
      : account.last_error || t.connections.reconnectBannerDescription;

  const handleReconnect = async () => {
    if (reconnecting) return;
    if (isExpired) {
      requestRelinkQR(account.id);
      return;
    }
    setReconnecting(true);
    try {
      await api.accounts.reconnect(account.id);
      toast.add({ title: t.connections.accountReconnectedToast, type: "success" });
      await refreshAccounts();
    } catch (err) {
      if (err instanceof ApiError && err.code === "session_expired") {
        await refreshAccounts();
        requestRelinkQR(account.id);
        return;
      }
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setReconnecting(false);
    }
  };

  return (
    <Alert variant={isExpired || account.status === "paused_duplicate_session" ? "destructive" : "warning"} className={className}>
      <TriangleAlertIcon aria-hidden="true" />
      <AlertTitle>{title}</AlertTitle>
      <AlertDescription>{description}</AlertDescription>
      <AlertAction>
        {isExpired ? (
          <Button
            type="button"
            variant="outline"
            size="sm"
            onClick={() => requestRelinkQR(account.id)}
          >
            <QrCodeIcon data-icon="inline-start" aria-hidden="true" />
            <span>{t.connections.relinkQrAction}</span>
          </Button>
        ) : (
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={reconnecting}
            onClick={() => void handleReconnect()}
          >
            {reconnecting ? (
              <Spinner data-icon="inline-start" />
            ) : (
              <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
            )}
            <span>{t.connections.reconnect}</span>
          </Button>
        )}
      </AlertAction>
    </Alert>
  );
}
