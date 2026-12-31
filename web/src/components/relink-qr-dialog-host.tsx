import * as React from "react";
import { toast } from "@/components/ui/toast";
import { QRLoginDialog } from "@/features/connections/qr-login-dialog";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import { useI18n } from "@/i18n/context";
import { api, ApiError, type QRStartResponse } from "@/lib/api";
import { useWorkspace } from "@/lib/workspace-context";

export function RelinkQRDialogHost() {
  const { accounts, relinkAccountId, clearRelinkQR, refreshAccounts, subscribeEvents } =
    useWorkspace();
  const { t } = useI18n();
  const { onCompositionEnd, blockImeEnter } = useImeEnterGuard();

  const [qrSession, setQrSession] = React.useState<QRStartResponse | null>(null);
  const [qrStatus, setQrStatus] = React.useState("idle");
  const [qrStarting, setQrStarting] = React.useState(false);
  const [qrLabel, setQrLabel] = React.useState("");
  const [qrColor, setQrColor] = React.useState("blue");
  const [nowSec, setNowSec] = React.useState(() => Math.floor(Date.now() / 1000));
  const [qrInitialWindowSec, setQrInitialWindowSec] = React.useState(120);

  const startAbortRef = React.useRef<AbortController | null>(null);
  const confirmedSessionRef = React.useRef<string | null>(null);
  const accountsRef = React.useRef(accounts);
  const activeStartAccountRef = React.useRef<string | null>(null);
  const openRef = React.useRef(false);
  accountsRef.current = accounts;
  openRef.current = relinkAccountId !== null;

  const qrSessionId = qrSession?.session_id ?? null;
  const isQrTerminal =
    qrStatus === "confirmed" ||
    qrStatus === "expired" ||
    qrStatus === "declined" ||
    qrStatus === "error";

  const applyQRUpdate = React.useCallback(
    (update: {
      status?: string;
      qr_png_data?: string;
      expires_at?: number;
      display_name?: string;
      avatar_url?: string;
      error_message?: string;
    }) => {
      if (update.status) setQrStatus(update.status);
      setQrSession((prev) =>
        prev
          ? {
              ...prev,
              status: update.status || prev.status || "",
              qr_png_data: update.qr_png_data || prev.qr_png_data,
              expires_at:
                update.expires_at && update.expires_at > 0 ? update.expires_at : prev.expires_at,
              display_name: update.display_name ?? prev.display_name ?? "",
              avatar_url: update.avatar_url ?? prev.avatar_url ?? "",
              error_message: update.error_message ?? prev.error_message ?? "",
            }
          : prev,
      );
    },
    [],
  );

  const handleQrConfirmed = React.useCallback(
    (sessionId: string) => {
      if (confirmedSessionRef.current === sessionId) return;
      confirmedSessionRef.current = sessionId;
      toast.add({ title: t.connections.qrConfirmed, type: "success" });
      void refreshAccounts();
    },
    [refreshAccounts, t.connections.qrConfirmed],
  );

  const startRelinkForAccount = React.useCallback(
    async (accountId: string) => {
      if (activeStartAccountRef.current === accountId) return;
      activeStartAccountRef.current = accountId;
      const existingAcc = accountsRef.current.find((a) => a.id === accountId);
      setQrLabel(existingAcc?.label ?? "");
      setQrColor(existingAcc?.color_tag || "blue");
      startAbortRef.current?.abort();
      const ctrl = new AbortController();
      startAbortRef.current = ctrl;
      confirmedSessionRef.current = null;
      setQrSession(null);
      setQrStatus("idle");
      setQrStarting(true);
      try {
        const res = await api.accounts.startQR(
          { account_id: accountId },
          { signal: ctrl.signal },
        );
        if (ctrl.signal.aborted || !openRef.current) return;
        const now = Math.floor(Date.now() / 1000);
        setQrSession(res);
        setQrStatus(res.status || "waiting_scan");
        setNowSec(now);
        setQrInitialWindowSec(Math.max(30, res.expires_at - now));
        await refreshAccounts();
      } catch (err) {
        if (ctrl.signal.aborted) return;
        clearRelinkQR();
        toast.add({
          title: err instanceof Error ? err.message : t.common.errorGeneric,
          type: "error",
        });
      } finally {
        if (activeStartAccountRef.current === accountId) {
          activeStartAccountRef.current = null;
        }
        if (startAbortRef.current === ctrl) {
          startAbortRef.current = null;
          setQrStarting(false);
        }
      }
    },
    [clearRelinkQR, refreshAccounts, t.common.errorGeneric],
  );

  React.useEffect(() => {
    if (!relinkAccountId) {
      activeStartAccountRef.current = null;
      startAbortRef.current?.abort();
      startAbortRef.current = null;
      setQrSession(null);
      setQrStatus("idle");
      setQrStarting(false);
      return;
    }
    void startRelinkForAccount(relinkAccountId);
    return () => {
      activeStartAccountRef.current = null;
      startAbortRef.current?.abort();
    };
  }, [relinkAccountId, startRelinkForAccount]);

  React.useEffect(() => {
    return subscribeEvents((event) => {
      if (event.type !== "zalo.qr_update") return;
      const p = event.payload;
      if (qrSessionId && typeof p.session_id === "string" && p.session_id === qrSessionId) {
        const nextStatus = typeof p.status === "string" ? p.status : "";
        const nextPng = typeof p.qr_png_data === "string" ? p.qr_png_data : "";
        const nextExpires = typeof p.expires_at === "number" ? p.expires_at : 0;
        const nextDisplay = typeof p.display_name === "string" ? p.display_name : "";
        const nextAvatar = typeof p.avatar_url === "string" ? p.avatar_url : "";
        const nextError = typeof p.error_message === "string" ? p.error_message : "";

        applyQRUpdate({
          ...(nextStatus ? { status: nextStatus } : {}),
          ...(nextPng ? { qr_png_data: nextPng } : {}),
          ...(nextExpires > 0 ? { expires_at: nextExpires } : {}),
          ...(nextDisplay ? { display_name: nextDisplay } : {}),
          ...(nextAvatar ? { avatar_url: nextAvatar } : {}),
          ...(nextError ? { error_message: nextError } : {}),
        });

        if (nextStatus === "confirmed") {
          handleQrConfirmed(qrSessionId);
        } else if (
          nextStatus === "expired" ||
          nextStatus === "declined" ||
          nextStatus === "error"
        ) {
          void refreshAccounts();
        }
      }
    });
  }, [subscribeEvents, qrSessionId, applyQRUpdate, refreshAccounts, handleQrConfirmed]);

  React.useEffect(() => {
    if (!relinkAccountId || !qrSessionId || isQrTerminal) return;

    let cancelled = false;
    let inFlight = false;
    let pollAbort: AbortController | null = null;

    const interval = setInterval(async () => {
      if (cancelled || inFlight) return;
      inFlight = true;
      pollAbort = new AbortController();
      try {
        const res = await api.accounts.pollQR(qrSessionId, { signal: pollAbort.signal });
        if (cancelled) return;
        applyQRUpdate({
          status: res.status,
          ...(res.qr_png_data ? { qr_png_data: res.qr_png_data } : {}),
          ...(res.expires_at > 0 ? { expires_at: res.expires_at } : {}),
          ...(res.display_name ? { display_name: res.display_name } : {}),
          ...(res.avatar_url ? { avatar_url: res.avatar_url } : {}),
          ...(res.error_message ? { error_message: res.error_message } : {}),
        });
        if (res.status === "confirmed") {
          handleQrConfirmed(qrSessionId);
        } else if (
          res.status === "expired" ||
          res.status === "declined" ||
          res.status === "error"
        ) {
          await refreshAccounts();
        }
      } catch (err) {
        if (cancelled) return;
        if (err instanceof ApiError && err.status === 404) {
          applyQRUpdate({
            status: "expired",
            error_message: err.message,
          });
          await refreshAccounts();
        }
      } finally {
        inFlight = false;
      }
    }, 2000);

    return () => {
      cancelled = true;
      pollAbort?.abort();
      clearInterval(interval);
    };
  }, [relinkAccountId, qrSessionId, isQrTerminal, applyQRUpdate, refreshAccounts, handleQrConfirmed]);

  React.useEffect(() => {
    if (!relinkAccountId || !qrSessionId || isQrTerminal) return;
    setNowSec(Math.floor(Date.now() / 1000));
    const timer = setInterval(() => {
      setNowSec(Math.floor(Date.now() / 1000));
    }, 1000);
    return () => clearInterval(timer);
  }, [relinkAccountId, qrSessionId, isQrTerminal]);

  return (
    <QRLoginDialog
      open={relinkAccountId !== null}
      onOpenChange={(nextOpen) => {
        if (!nextOpen) clearRelinkQR();
      }}
      qrIsRelink={true}
      qrLabel={qrLabel}
      onQrLabelChange={setQrLabel}
      qrColor={qrColor}
      onQrColorChange={setQrColor}
      qrProxy=""
      onQrProxyChange={() => {}}
      qrSession={qrSession}
      qrStatus={qrStatus}
      qrStarting={qrStarting}
      isQrTerminal={isQrTerminal}
      nowSec={nowSec}
      qrInitialWindowSec={qrInitialWindowSec}
      onStartQR={(e) => {
        e.preventDefault();
        if (relinkAccountId) void startRelinkForAccount(relinkAccountId);
      }}
      onRegenerateQR={() => {
        if (relinkAccountId) void startRelinkForAccount(relinkAccountId);
      }}
      onCompositionEnd={onCompositionEnd}
      blockImeEnter={blockImeEnter}
    />
  );
}
