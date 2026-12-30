import * as React from "react";
import {
  KeyRoundIcon,
  LayersIcon,
  LayoutGridIcon,
  LayoutListIcon,
  Link2Icon,
  LogOutIcon,
  MoreHorizontalIcon,
  PencilIcon,
  QrCodeIcon,
  RefreshCwIcon,
  SearchIcon,
  ShieldIcon,
  SlidersHorizontalIcon,
  TrashIcon,
  TriangleAlertIcon,
  UnplugIcon,
} from "lucide-react";
import {
  AccountAvatarBadge,
  AccountColorDot,
  AccountStatusBadge,
  accountHasSession,
  isAttentionAccountStatus,
} from "@/components/account-badge";
import { CopyButton } from "@/components/copy-button";
import { FormattedTimestamp } from "@/components/copyable-table-row";
import { ListPagination } from "@/components/list-pagination";
import { LoadErrorAlert } from "@/components/load-error-alert";
import { SectionLoadingSkeleton } from "@/components/loading-state";
import { SearchInput } from "@/components/search-input";
import { matchesSearchQuery } from "@/lib/search-normalize";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Avatar, AvatarFallback, AvatarImage } from "@/components/ui/avatar";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardAction,
  CardContent,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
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
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import {
  Empty,
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import { Separator } from "@/components/ui/separator";
import { Spinner } from "@/components/ui/spinner";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { interpolate, useI18n } from "@/i18n/context";
import { formatNumber } from "@/i18n/formatters";
import type { ZaloAccountDTO } from "@/lib/api";
import { initialsFromName } from "@/lib/initials";
import { useMenuDialogFocusHandoff } from "@/hooks/use-menu-dialog-focus-handoff";
import { sanitizeImageSrc } from "@/lib/media-url";

type AccountFilter = "all" | "connected" | "disconnected" | "attention";
type AccountViewMode = "table" | "cards";

const ACCOUNTS_PAGE_SIZE = 20;

function AccountRowActionsMenu({
  acc,
  isActiveWorkspace,
  isBusy,
  qrStarting,
  onSelectWorkspaceAccount,
  onEdit,
  onManageSettings,
  onAccountAction,
  onRestartQR,
  onLogout,
  onDelete,
}: {
  acc: ZaloAccountDTO;
  isActiveWorkspace: boolean;
  isBusy: boolean;
  qrStarting: boolean;
  onSelectWorkspaceAccount: (accountId: string | null) => void;
  onEdit: (account: ZaloAccountDTO) => void;
  onManageSettings: (account: ZaloAccountDTO) => void;
  onAccountAction: (account: ZaloAccountDTO, action: "reconnect" | "disconnect" | "sync") => void;
  onRestartQR: (accountId: string) => void;
  onLogout: (account: ZaloAccountDTO) => void;
  onDelete: (account: ZaloAccountDTO) => void;
}) {
  const { t } = useI18n();
  const { runDialogAction, menuFinalFocus } = useMenuDialogFocusHandoff();
  const hasSession = accountHasSession(acc);
  const isConnected = acc.status === "connected";
  const isConnecting = acc.status === "connecting";

  return (
    <DropdownMenu>
      <Tooltip>
        <TooltipTrigger
          render={
            <DropdownMenuTrigger
              disabled={isBusy}
              render={
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-sm"
                  disabled={isBusy}
                  aria-label={interpolate(t.connections.accountActionsAria, { name: acc.label })}
                />
              }
            />
          }
        >
          {isBusy ? <Spinner /> : <MoreHorizontalIcon aria-hidden="true" />}
        </TooltipTrigger>
        <TooltipContent>{t.common.actions}</TooltipContent>
      </Tooltip>
      <DropdownMenuContent align="end" className="min-w-52" finalFocus={menuFinalFocus}>
        <DropdownMenuGroup>
          <DropdownMenuItem
            onClick={() => onSelectWorkspaceAccount(isActiveWorkspace ? null : acc.id)}
          >
            <LayersIcon aria-hidden="true" />
            <span>
              {isActiveWorkspace
                ? t.connections.clearWorkspaceFilterAction
                : t.connections.filterWorkspaceAction}
            </span>
          </DropdownMenuItem>
          <DropdownMenuItem onClick={() => runDialogAction(() => onEdit(acc))}>
            <PencilIcon aria-hidden="true" />
            <span>{t.connections.editAccountAction}</span>
          </DropdownMenuItem>
          <DropdownMenuItem
            disabled={!hasSession && !isConnected}
            onClick={() => runDialogAction(() => onManageSettings(acc))}
          >
            <SlidersHorizontalIcon aria-hidden="true" />
            <span>{t.connections.zaloSettings.openSettingsAction}</span>
          </DropdownMenuItem>
          <DropdownMenuItem
            disabled={!isConnected}
            onClick={() => onAccountAction(acc, "sync")}
          >
            <RefreshCwIcon aria-hidden="true" />
            <span>{t.connections.syncNow}</span>
          </DropdownMenuItem>
        </DropdownMenuGroup>

        <DropdownMenuSeparator />

        <DropdownMenuGroup>
          {isConnected || isConnecting ? (
            <DropdownMenuItem onClick={() => onAccountAction(acc, "disconnect")}>
              <UnplugIcon aria-hidden="true" />
              <span>{t.connections.disconnect}</span>
            </DropdownMenuItem>
          ) : hasSession ? (
            <DropdownMenuItem onClick={() => onAccountAction(acc, "reconnect")}>
              <RefreshCwIcon aria-hidden="true" />
              <span>{t.connections.reconnect}</span>
            </DropdownMenuItem>
          ) : null}

          <DropdownMenuItem
            disabled={qrStarting}
            onClick={() => runDialogAction(() => onRestartQR(acc.id))}
          >
            <QrCodeIcon aria-hidden="true" />
            <span>{t.connections.relinkQrAction}</span>
          </DropdownMenuItem>

          {hasSession || isConnected ? (
            <DropdownMenuItem
              variant="destructive"
              onClick={() => runDialogAction(() => onLogout(acc))}
            >
              <LogOutIcon aria-hidden="true" />
              <span>{t.connections.logoutAction}</span>
            </DropdownMenuItem>
          ) : null}
        </DropdownMenuGroup>

        <DropdownMenuSeparator />

        <DropdownMenuGroup>
          <DropdownMenuItem
            variant="destructive"
            onClick={() => runDialogAction(() => onDelete(acc))}
          >
            <TrashIcon aria-hidden="true" />
            <span>{t.common.delete}</span>
          </DropdownMenuItem>
        </DropdownMenuGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

function AccountContextMenuContent({
  acc,
  isActiveWorkspace,
  isBusy,
  qrStarting,
  onSelectWorkspaceAccount,
  onEdit,
  onManageSettings,
  onAccountAction,
  onRestartQR,
  onLogout,
  onDelete,
}: {
  acc: ZaloAccountDTO;
  isActiveWorkspace: boolean;
  isBusy: boolean;
  qrStarting: boolean;
  onSelectWorkspaceAccount: (accountId: string | null) => void;
  onEdit: (account: ZaloAccountDTO) => void;
  onManageSettings: (account: ZaloAccountDTO) => void;
  onAccountAction: (account: ZaloAccountDTO, action: "reconnect" | "disconnect" | "sync") => void;
  onRestartQR: (accountId: string) => void;
  onLogout: (account: ZaloAccountDTO) => void;
  onDelete: (account: ZaloAccountDTO) => void;
}) {
  const { t } = useI18n();
  const { runDialogAction, menuFinalFocus } = useMenuDialogFocusHandoff();
  const hasSession = accountHasSession(acc);
  const isConnected = acc.status === "connected";
  const isConnecting = acc.status === "connecting";

  return (
    <ContextMenuContent className="min-w-52" finalFocus={menuFinalFocus}>
      <ContextMenuGroup>
        <ContextMenuLabel className="truncate">{acc.label}</ContextMenuLabel>
      </ContextMenuGroup>

      <ContextMenuSeparator />

      <ContextMenuGroup>
        <ContextMenuItem
          disabled={isBusy}
          onClick={() => onSelectWorkspaceAccount(isActiveWorkspace ? null : acc.id)}
        >
          <LayersIcon aria-hidden="true" />
          <span>
            {isActiveWorkspace
              ? t.connections.clearWorkspaceFilterAction
              : t.connections.filterWorkspaceAction}
          </span>
        </ContextMenuItem>
        <ContextMenuItem
          disabled={isBusy}
          onClick={() => runDialogAction(() => onEdit(acc))}
        >
          <PencilIcon aria-hidden="true" />
          <span>{t.connections.editAccountAction}</span>
        </ContextMenuItem>
        <ContextMenuItem
          disabled={isBusy || (!hasSession && !isConnected)}
          onClick={() => runDialogAction(() => onManageSettings(acc))}
        >
          <SlidersHorizontalIcon aria-hidden="true" />
          <span>{t.connections.zaloSettings.openSettingsAction}</span>
        </ContextMenuItem>
        <ContextMenuItem
          disabled={isBusy || !isConnected}
          onClick={() => onAccountAction(acc, "sync")}
        >
          <RefreshCwIcon aria-hidden="true" />
          <span>{t.connections.syncNow}</span>
        </ContextMenuItem>
      </ContextMenuGroup>

      <ContextMenuSeparator />

      <ContextMenuGroup>
        {isConnected || isConnecting ? (
          <ContextMenuItem
            disabled={isBusy}
            onClick={() => onAccountAction(acc, "disconnect")}
          >
            <UnplugIcon aria-hidden="true" />
            <span>{t.connections.disconnect}</span>
          </ContextMenuItem>
        ) : hasSession ? (
          <ContextMenuItem
            disabled={isBusy}
            onClick={() => onAccountAction(acc, "reconnect")}
          >
            <RefreshCwIcon aria-hidden="true" />
            <span>{t.connections.reconnect}</span>
          </ContextMenuItem>
        ) : null}

        <ContextMenuItem
          disabled={isBusy || qrStarting}
          onClick={() => runDialogAction(() => onRestartQR(acc.id))}
        >
          <QrCodeIcon aria-hidden="true" />
          <span>{t.connections.relinkQrAction}</span>
        </ContextMenuItem>

        {hasSession || isConnected ? (
          <ContextMenuItem
            variant="destructive"
            disabled={isBusy}
            onClick={() => runDialogAction(() => onLogout(acc))}
          >
            <LogOutIcon aria-hidden="true" />
            <span>{t.connections.logoutAction}</span>
          </ContextMenuItem>
        ) : null}
      </ContextMenuGroup>

      <ContextMenuSeparator />

      <ContextMenuGroup>
        <ContextMenuItem
          variant="destructive"
          disabled={isBusy}
          onClick={() => runDialogAction(() => onDelete(acc))}
        >
          <TrashIcon aria-hidden="true" />
          <span>{t.common.delete}</span>
        </ContextMenuItem>
      </ContextMenuGroup>
    </ContextMenuContent>
  );
}

export function PersonalAccountsSection({
  accounts,
  loading = false,
  loadError = null,
  onRetryLoad,
  activeAccountId,
  busyIds,
  qrStarting,
  onSelectWorkspaceAccount,
  onOpenNewQR,
  onOpenCookieImport,
  onRestartQR,
  onEdit,
  onManageSettings,
  onAccountAction,
  onLogout,
  onDelete,
}: {
  accounts: ZaloAccountDTO[];
  loading?: boolean;
  loadError?: string | null;
  onRetryLoad?: () => void;
  activeAccountId: string | null;
  busyIds: ReadonlySet<string>;
  qrStarting: boolean;
  onSelectWorkspaceAccount: (accountId: string | null) => void;
  onOpenNewQR: () => void;
  onOpenCookieImport: () => void;
  onRestartQR: (accountId: string) => void;
  onEdit: (account: ZaloAccountDTO) => void;
  onManageSettings: (account: ZaloAccountDTO) => void;
  onAccountAction: (account: ZaloAccountDTO, action: "reconnect" | "disconnect" | "sync") => void;
  onLogout: (account: ZaloAccountDTO) => void;
  onDelete: (account: ZaloAccountDTO) => void;
}) {
  const { locale, t } = useI18n();

  const [filter, setFilter] = React.useState<AccountFilter>("all");
  const [query, setQuery] = React.useState("");
  const [viewMode, setViewMode] = React.useState<AccountViewMode>("table");
  const [page, setPage] = React.useState(1);

  React.useEffect(() => {
    setPage(1);
  }, [filter, query]);

  const counts = React.useMemo(() => {
    let connected = 0;
    let disconnected = 0;
    let attention = 0;
    for (const acc of accounts) {
      if (acc.status === "connected") connected++;
      else if (isAttentionAccountStatus(acc.status)) attention++;
      else disconnected++;
    }
    return { all: accounts.length, connected, disconnected, attention };
  }, [accounts]);

  React.useEffect(() => {
    if (filter === "attention" && counts.attention === 0) {
      setFilter("all");
    }
  }, [filter, counts.attention]);

  const deferredQuery = React.useDeferredValue(query);
  const filtered = React.useMemo(() => {
    return accounts.filter((acc) => {
      if (filter === "connected" && acc.status !== "connected") return false;
      if (filter === "attention" && !isAttentionAccountStatus(acc.status)) return false;
      if (
        filter === "disconnected" &&
        (acc.status === "connected" || isAttentionAccountStatus(acc.status))
      ) {
        return false;
      }
      return matchesSearchQuery(deferredQuery, acc.label, acc.display_name, acc.zalo_uid);
    });
  }, [accounts, filter, deferredQuery]);

  const totalPages = Math.max(1, Math.ceil(filtered.length / ACCOUNTS_PAGE_SIZE));
  const safePage = Math.min(page, totalPages);

  React.useEffect(() => {
    if (page > totalPages) {
      setPage(totalPages);
    }
  }, [page, totalPages]);

  const paginatedAccounts = React.useMemo(() => {
    const start = (safePage - 1) * ACCOUNTS_PAGE_SIZE;
    return filtered.slice(start, start + ACCOUNTS_PAGE_SIZE);
  }, [filtered, safePage]);

  if (loading && accounts.length === 0) {
    return <SectionLoadingSkeleton variant={viewMode === "cards" ? "cards" : "table"} rows={4} />;
  }

  if (loadError && accounts.length === 0) {
    return (
      <LoadErrorAlert
        message={loadError}
        {...(onRetryLoad ? { onRetry: onRetryLoad } : {})}
      />
    );
  }

  if (accounts.length === 0) {
    return (
      <Empty>
        <EmptyHeader>
          <EmptyMedia variant="icon">
            <Link2Icon aria-hidden="true" />
          </EmptyMedia>
          <EmptyTitle>{t.connections.noAccountsTitle}</EmptyTitle>
          <EmptyDescription>{t.connections.noAccountsDescription}</EmptyDescription>
        </EmptyHeader>
        <EmptyContent className="flex flex-wrap justify-center gap-2">
          <Button type="button" variant="brand" onClick={onOpenNewQR}>
            <QrCodeIcon data-icon="inline-start" aria-hidden="true" />
            <span>{t.connections.addQrAction}</span>
          </Button>
          <Button type="button" variant="outline" onClick={onOpenCookieImport}>
            <KeyRoundIcon data-icon="inline-start" aria-hidden="true" />
            <span>{t.connections.importCookieAction}</span>
          </Button>
        </EmptyContent>
      </Empty>
    );
  }

  const hasDuplicateSession = filtered.some((acc) => acc.status === "paused_duplicate_session");

  return (
    <div className="flex flex-col gap-4">
      {loadError ? (
        <LoadErrorAlert
          message={loadError}
          {...(onRetryLoad ? { onRetry: onRetryLoad } : {})}
        />
      ) : null}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <ToggleGroup<AccountFilter>
          size="sm"
          variant="outline"
          spacing={0}
          aria-label={t.connections.colStatus}
          value={[filter]}
          onValueChange={(vals) => {
            const next = vals[0];
            if (next) setFilter(next);
          }}
        >
          <ToggleGroupItem value="all" className="tabular-nums">
            {interpolate(t.connections.filterAll, { count: formatNumber(counts.all, locale) })}
          </ToggleGroupItem>
          <ToggleGroupItem value="connected" className="tabular-nums">
            {interpolate(t.connections.filterConnected, {
              count: formatNumber(counts.connected, locale),
            })}
          </ToggleGroupItem>
          <ToggleGroupItem value="disconnected" className="tabular-nums">
            {interpolate(t.connections.filterDisconnected, {
              count: formatNumber(counts.disconnected, locale),
            })}
          </ToggleGroupItem>
          {counts.attention > 0 ? (
            <ToggleGroupItem value="attention" className="tabular-nums">
              {interpolate(t.connections.filterAttention, {
                count: formatNumber(counts.attention, locale),
              })}
            </ToggleGroupItem>
          ) : null}
        </ToggleGroup>

        <div className="flex w-full flex-wrap items-center gap-2 sm:w-auto">
          <SearchInput
            value={query}
            onValueChange={setQuery}
            placeholder={t.connections.searchPlaceholder}
            className="w-full sm:w-72"
          />

          <ToggleGroup<"table" | "cards">
            size="sm"
            variant="outline"
            spacing={0}
            aria-label={t.connections.viewModeLabel}
            value={[viewMode]}
            onValueChange={(vals) => {
              const next = vals[0];
              if (next) setViewMode(next);
            }}
          >
            <ToggleGroupItem value="table" aria-label={t.connections.tableView}>
              <LayoutListIcon data-icon="inline-start" aria-hidden="true" />
              <span className="hidden md:inline">{t.connections.tableView}</span>
            </ToggleGroupItem>
            <ToggleGroupItem value="cards" aria-label={t.connections.cardsView}>
              <LayoutGridIcon data-icon="inline-start" aria-hidden="true" />
              <span className="hidden md:inline">{t.connections.cardsView}</span>
            </ToggleGroupItem>
          </ToggleGroup>
        </div>
      </div>

      {hasDuplicateSession && viewMode === "table" ? (
        <Alert variant="destructive">
          <TriangleAlertIcon aria-hidden="true" />
          <AlertTitle>{t.connections.statusLabels.paused_duplicate_session}</AlertTitle>
          <AlertDescription>{t.connections.duplicateSessionAlert}</AlertDescription>
        </Alert>
      ) : null}

      {filtered.length === 0 ? (
        <Empty>
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <SearchIcon aria-hidden="true" />
            </EmptyMedia>
            <EmptyTitle>{t.connections.noAccountMatchesTitle}</EmptyTitle>
            <EmptyDescription>{t.connections.noAccountMatchesDescription}</EmptyDescription>
          </EmptyHeader>
          <EmptyContent>
            <Button
              type="button"
              variant="outline"
              size="sm"
              onClick={() => {
                setFilter("all");
                setQuery("");
              }}
            >
              {t.common.clearFilters}
            </Button>
          </EmptyContent>
        </Empty>
      ) : viewMode === "table" ? (
        <div className="flex flex-col gap-4">
          <Card padding="none">
            <CardContent padding="none">
              <Table aria-label={t.connections.personalTab} className="density-compact">
              <TableHeader>
                <TableRow>
                  <TableHead>{t.connections.colAccount}</TableHead>
                  <TableHead>{t.connections.colStatus}</TableHead>
                  <TableHead>{t.connections.colSession}</TableHead>
                  <TableHead>{t.connections.colLastConnected}</TableHead>
                  <TableHead className="text-end">{t.common.actions}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {paginatedAccounts.map((acc) => {
                  const isBusy = busyIds.has(acc.id);
                  const hasSession = accountHasSession(acc);
                  const isActiveWorkspace = activeAccountId === acc.id;
                  const avatarSrc = sanitizeImageSrc(acc.avatar_url);

                  return (
                    <ContextMenu key={acc.id}>
                      <ContextMenuTrigger className="select-text" render={<TableRow />}>
                      <TableCell>
                        <div className="flex min-w-0 items-center gap-3">
                          <Avatar size="lg">
                            {avatarSrc ? (
                              <AvatarImage
                                src={avatarSrc}
                                alt={acc.display_name || acc.label}
                              />
                            ) : null}
                            <AvatarFallback>
                              {initialsFromName(acc.display_name || acc.label)}
                            </AvatarFallback>
                            <AccountAvatarBadge status={acc.status} />
                          </Avatar>
                          <div className="flex min-w-0 flex-col gap-0.5">
                            <div className="flex items-center gap-2">
                              <AccountColorDot colorTag={acc.color_tag} />
                              <span className="max-w-56 truncate font-medium text-foreground lg:max-w-80 xl:max-w-md 2xl:max-w-xl">
                                {acc.label}
                              </span>
                              {isActiveWorkspace ? (
                                <Badge variant="secondary">
                                  {t.connections.activeWorkspaceBadge}
                                </Badge>
                              ) : null}
                            </div>
                            <div className="flex items-center gap-1.5 text-xs text-muted-foreground">
                              <span className="max-w-52 truncate lg:max-w-80 xl:max-w-md 2xl:max-w-xl">
                                {acc.display_name || acc.zalo_uid || "—"}
                              </span>
                              {acc.display_name && acc.zalo_uid ? (
                                <span className="font-mono text-muted-foreground">
                                  · {acc.zalo_uid}
                                </span>
                              ) : null}
                              {acc.zalo_uid ? <CopyButton value={acc.zalo_uid} /> : null}
                            </div>
                          </div>
                        </div>
                      </TableCell>

                      <TableCell>
                        <div className="flex flex-col items-start gap-1">
                          <AccountStatusBadge status={acc.status} />
                          {acc.last_error && acc.status !== "paused_duplicate_session" ? (
                            <Tooltip>
                              <TooltipTrigger
                                render={
                                  <span
                                    tabIndex={0}
                                    className="max-w-56 truncate rounded-sm text-xs text-destructive-text outline-none focus-visible:ring-3 focus-visible:ring-ring/30 lg:max-w-80 xl:max-w-md 2xl:max-w-xl"
                                  />
                                }
                              >
                                {acc.last_error}
                              </TooltipTrigger>
                              <TooltipContent side="bottom" className="max-w-xs">
                                {acc.last_error}
                              </TooltipContent>
                            </Tooltip>
                          ) : null}
                        </div>
                      </TableCell>

                      <TableCell>
                        <div className="flex flex-wrap items-center gap-1.5">
                          <Badge variant={hasSession ? "outline" : "secondary"}>
                            {hasSession
                              ? t.connections.sessionSignedIn
                              : t.connections.sessionSignedOut}
                          </Badge>
                          {acc.has_proxy ? (
                            <Badge variant="outline">
                              <ShieldIcon data-icon="inline-start" aria-hidden="true" />
                              <span>{t.connections.proxyConfigured}</span>
                            </Badge>
                          ) : (
                            <span className="text-xs text-muted-foreground">
                              {t.connections.directConnection}
                            </span>
                          )}
                        </div>
                      </TableCell>

                      <TableCell className="text-muted-foreground tabular-nums">
                        <FormattedTimestamp
                          value={acc.last_connected_at}
                          locale={locale}
                          mode="relative"
                        />
                      </TableCell>

                      <TableCell className="text-end">
                        <div className="inline-flex items-center justify-end gap-1.5">
                          {!hasSession ? (
                            <Button
                              type="button"
                              variant="outline"
                              size="sm"
                              disabled={isBusy || qrStarting}
                              onClick={() => onRestartQR(acc.id)}
                            >
                              {isBusy ? (
                                <Spinner data-icon="inline-start" />
                              ) : (
                                <QrCodeIcon data-icon="inline-start" aria-hidden="true" />
                              )}
                              <span>{t.connections.relinkQrAction}</span>
                            </Button>
                          ) : acc.status !== "connected" && acc.status !== "connecting" ? (
                            <Button
                              type="button"
                              variant="outline"
                              size="sm"
                              disabled={isBusy}
                              onClick={() => onAccountAction(acc, "reconnect")}
                            >
                              {isBusy ? (
                                <Spinner data-icon="inline-start" />
                              ) : (
                                <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
                              )}
                              <span>{t.connections.reconnect}</span>
                            </Button>
                          ) : (
                            <Button
                              type="button"
                              variant="outline"
                              size="sm"
                              disabled={isBusy}
                              onClick={() => onEdit(acc)}
                            >
                              <PencilIcon data-icon="inline-start" aria-hidden="true" />
                              <span>{t.common.edit}</span>
                            </Button>
                          )}

                          {hasSession || acc.status === "connected" ? (
                            <Tooltip>
                              <TooltipTrigger
                                render={
                                  <Button
                                    type="button"
                                    variant="outline"
                                    size="icon-sm"
                                    disabled={isBusy}
                                    aria-label={t.connections.zaloSettings.openSettingsAction}
                                    onClick={() => onManageSettings(acc)}
                                  />
                                }
                              >
                                <SlidersHorizontalIcon aria-hidden="true" />
                              </TooltipTrigger>
                              <TooltipContent>
                                {t.connections.zaloSettings.openSettingsAction}
                              </TooltipContent>
                            </Tooltip>
                          ) : null}

                          <AccountRowActionsMenu
                            acc={acc}
                            isActiveWorkspace={isActiveWorkspace}
                            isBusy={isBusy}
                            qrStarting={qrStarting}
                            onSelectWorkspaceAccount={onSelectWorkspaceAccount}
                            onEdit={onEdit}
                            onManageSettings={onManageSettings}
                            onAccountAction={onAccountAction}
                            onRestartQR={onRestartQR}
                            onLogout={onLogout}
                            onDelete={onDelete}
                          />
                        </div>
                      </TableCell>
                      </ContextMenuTrigger>
                      <AccountContextMenuContent
                        acc={acc}
                        isActiveWorkspace={isActiveWorkspace}
                        isBusy={isBusy}
                        qrStarting={qrStarting}
                        onSelectWorkspaceAccount={onSelectWorkspaceAccount}
                        onEdit={onEdit}
                        onManageSettings={onManageSettings}
                        onAccountAction={onAccountAction}
                        onRestartQR={onRestartQR}
                        onLogout={onLogout}
                        onDelete={onDelete}
                      />
                    </ContextMenu>
                  );
                })}
              </TableBody>
              </Table>
            </CardContent>
          </Card>
          <ListPagination
            page={safePage}
            pageSize={ACCOUNTS_PAGE_SIZE}
            totalItems={filtered.length}
            onPageChange={setPage}
          />
        </div>
      ) : (
        <div className="flex flex-col gap-4">
          <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-3 2xl:grid-cols-4">
            {paginatedAccounts.map((acc) => {
              const isBusy = busyIds.has(acc.id);
              const hasSession = accountHasSession(acc);
              const isActiveWorkspace = activeAccountId === acc.id;
              const avatarSrc = sanitizeImageSrc(acc.avatar_url);

              return (
                <ContextMenu key={acc.id}>
                  <ContextMenuTrigger className="select-text" render={<Card />}>
                  <CardHeader>
                    <div className="flex min-w-0 items-center gap-3">
                      <Avatar size="lg" className="shrink-0">
                        {avatarSrc ? (
                          <AvatarImage
                            src={avatarSrc}
                            alt={acc.display_name || acc.label}
                          />
                        ) : null}
                        <AvatarFallback>
                          {initialsFromName(acc.display_name || acc.label)}
                        </AvatarFallback>
                        <AccountAvatarBadge status={acc.status} />
                      </Avatar>
                      <div className="min-w-0">
                        <div className="flex items-center gap-1.5">
                          <AccountColorDot colorTag={acc.color_tag} />
                          <CardTitle render={<h2 />} className="truncate">{acc.label}</CardTitle>
                        </div>
                        <CardDescription className="flex items-center gap-1 text-xs">
                          <span className="min-w-0 truncate">
                            {acc.display_name && acc.zalo_uid
                              ? `${acc.display_name} · ${acc.zalo_uid}`
                              : acc.display_name || acc.zalo_uid || "—"}
                          </span>
                          {acc.zalo_uid ? <CopyButton value={acc.zalo_uid} /> : null}
                        </CardDescription>
                      </div>
                    </div>
                    <CardAction>
                      <AccountStatusBadge status={acc.status} />
                    </CardAction>
                  </CardHeader>

                  <CardContent className="flex flex-1 flex-col gap-3">
                    {acc.status === "paused_duplicate_session" ? (
                      <Alert variant="destructive">
                        <TriangleAlertIcon aria-hidden="true" />
                        <AlertTitle>{t.connections.statusLabels.paused_duplicate_session}</AlertTitle>
                        <AlertDescription>{t.connections.duplicateSessionAlert}</AlertDescription>
                      </Alert>
                    ) : null}

                    {acc.last_error && acc.status !== "paused_duplicate_session" ? (
                      <Alert variant="destructive">
                        <TriangleAlertIcon aria-hidden="true" />
                        <AlertTitle>{t.common.errorTitle}</AlertTitle>
                        <AlertDescription className="wrap-break-word">{acc.last_error}</AlertDescription>
                      </Alert>
                    ) : null}

                    <div className="mt-auto flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
                      {isActiveWorkspace ? (
                        <Badge variant="secondary">{t.connections.activeWorkspaceBadge}</Badge>
                      ) : null}
                      <Badge variant={hasSession ? "outline" : "secondary"}>
                        {hasSession
                          ? t.connections.sessionSignedIn
                          : t.connections.sessionSignedOut}
                      </Badge>
                      {acc.has_proxy ? (
                        <Badge variant="outline">
                          <ShieldIcon data-icon="inline-start" aria-hidden="true" />
                          <span>{t.connections.proxyConfigured}</span>
                        </Badge>
                      ) : null}
                      <FormattedTimestamp
                        value={acc.last_connected_at}
                        locale={locale}
                        mode="relative"
                      />
                    </div>
                  </CardContent>

                  <Separator className="mt-auto" />

                  <CardFooter className="flex flex-wrap items-center gap-2">
                    {acc.status === "connected" || acc.status === "connecting" ? (
                      <Button
                        type="button"
                        variant="outline"
                        size="sm"
                        disabled={isBusy}
                        onClick={() => onAccountAction(acc, "disconnect")}
                      >
                        {isBusy ? (
                          <Spinner data-icon="inline-start" />
                        ) : (
                          <UnplugIcon data-icon="inline-start" aria-hidden="true" />
                        )}
                        <span>{t.connections.disconnect}</span>
                      </Button>
                    ) : !hasSession ? (
                      <Button
                        type="button"
                        variant="outline"
                        size="sm"
                        disabled={isBusy || qrStarting}
                        onClick={() => onRestartQR(acc.id)}
                      >
                        {isBusy ? (
                          <Spinner data-icon="inline-start" />
                        ) : (
                          <QrCodeIcon data-icon="inline-start" aria-hidden="true" />
                        )}
                        <span>{t.connections.relinkQrAction}</span>
                      </Button>
                    ) : (
                      <Button
                        type="button"
                        variant="outline"
                        size="sm"
                        disabled={isBusy}
                        onClick={() => onAccountAction(acc, "reconnect")}
                      >
                        {isBusy ? (
                          <Spinner data-icon="inline-start" />
                        ) : (
                          <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
                        )}
                        <span>{t.connections.reconnect}</span>
                      </Button>
                    )}

                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      disabled={isBusy}
                      onClick={() => onEdit(acc)}
                    >
                      <PencilIcon data-icon="inline-start" aria-hidden="true" />
                      <span>{t.common.edit}</span>
                    </Button>

                    {hasSession || acc.status === "connected" ? (
                      <Button
                        type="button"
                        variant="outline"
                        size="sm"
                        disabled={isBusy}
                        onClick={() => onManageSettings(acc)}
                      >
                        <SlidersHorizontalIcon data-icon="inline-start" aria-hidden="true" />
                        <span>{t.connections.zaloSettings.openSettingsAction}</span>
                      </Button>
                    ) : null}

                    <div className="ms-auto">
                      <AccountRowActionsMenu
                        acc={acc}
                        isActiveWorkspace={isActiveWorkspace}
                        isBusy={isBusy}
                        qrStarting={qrStarting}
                        onSelectWorkspaceAccount={onSelectWorkspaceAccount}
                        onEdit={onEdit}
                        onManageSettings={onManageSettings}
                        onAccountAction={onAccountAction}
                        onRestartQR={onRestartQR}
                        onLogout={onLogout}
                        onDelete={onDelete}
                      />
                    </div>
                  </CardFooter>
                  </ContextMenuTrigger>
                  <AccountContextMenuContent
                    acc={acc}
                    isActiveWorkspace={isActiveWorkspace}
                    isBusy={isBusy}
                    qrStarting={qrStarting}
                    onSelectWorkspaceAccount={onSelectWorkspaceAccount}
                    onEdit={onEdit}
                    onManageSettings={onManageSettings}
                    onAccountAction={onAccountAction}
                    onRestartQR={onRestartQR}
                    onLogout={onLogout}
                    onDelete={onDelete}
                  />
                </ContextMenu>
              );
            })}
          </div>
          <ListPagination
            page={safePage}
            pageSize={ACCOUNTS_PAGE_SIZE}
            totalItems={filtered.length}
            onPageChange={setPage}
          />
        </div>
      )}
    </div>
  );
}
