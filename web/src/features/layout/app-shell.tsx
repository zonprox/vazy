import * as React from "react";
import { cn } from "cn";
import {
  ActivityIcon,
  BotIcon,
  CheckCheckIcon,
  ChevronsUpDownIcon,
  ContactRoundIcon,
  GlobeIcon,
  InboxIcon,
  LayersIcon,
  ListTodoIcon,
  LogOutIcon,
  MoonIcon,
  PlugIcon,
  SearchIcon,
  SettingsIcon,
  SlidersHorizontalIcon,
  SunIcon,
  UsersIcon,
  WifiIcon,
  WifiOffIcon,
  XIcon,
} from "lucide-react";
import {
  AccountAvatarBadge,
  AccountColorDot,
  AccountHoverCardContent,
} from "@/components/account-badge";
import {
  AccountReconnectBanner,
  isReconnectBannerAccount,
} from "@/components/account-reconnect-banner";
import { VazyBrandCredit } from "@/components/brand-credit";
import { Avatar, AvatarFallback, AvatarImage } from "@/components/ui/avatar";
import { Badge } from "@/components/ui/badge";
import {
  Breadcrumb,
  BreadcrumbButton,
  BreadcrumbItem,
  BreadcrumbList,
  BreadcrumbPage,
  BreadcrumbSeparator,
} from "@/components/ui/breadcrumb";
import { Button } from "@/components/ui/button";
import { ButtonGroup, ButtonGroupSeparator } from "@/components/ui/button-group";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { HoverCard, HoverCardTrigger } from "@/components/ui/hover-card";
import { Kbd, KbdGroup } from "@/components/ui/kbd";
import { Separator } from "@/components/ui/separator";
import { Spinner } from "@/components/ui/spinner";
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupContent,
  SidebarGroupLabel,
  SidebarHeader,
  SidebarInset,
  SidebarMenu,
  SidebarMenuBadge,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarProvider,
  SidebarRail,
  SidebarSeparator,
  SidebarTrigger,
  useSidebar,
} from "@/components/ui/sidebar";
import { toast } from "@/components/ui/toast";
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from "@/components/ui/tooltip";
import { VazyMark } from "@/components/vazy-brand";
import { useMediaQuery } from "@/hooks/use-media-query";
import { interpolate, useI18n } from "@/i18n/context";
import { formatNumber } from "@/i18n/formatters";
import { api, type Locale, type ZaloAccountDTO } from "@/lib/api";
import { initialsFromName } from "@/lib/initials";
import { sanitizeImageSrc } from "@/lib/media-url";
import { prefetchRoute } from "@/lib/route-loaders";
import { COMMAND_SHORTCUT_KEYS, SIDEBAR_SHORTCUT_KEYS } from "@/lib/shortcuts";
import { useColorScheme } from "@/lib/theme";
import {
  type AppRoute,
  usePageShellState,
  useSyncProgress,
  useWorkspace,
} from "@/lib/workspace-context";

const CommandPalette = React.lazy(() =>
  import("@/components/command-palette").then((m) => ({ default: m.CommandPalette })),
);

const RelinkQRDialogHost = React.lazy(() =>
  import("@/components/relink-qr-dialog-host").then((m) => ({
    default: m.RelinkQRDialogHost,
  })),
);

type NavGroupId = "workspace" | "manage";

interface NavItem {
  id: AppRoute;
  group: NavGroupId;
  label: string;
  icon: React.ComponentType<{ className?: string; "aria-hidden"?: boolean }>;
  badge?: number;
}

function SidebarAccountSwitcher({
  accounts,
  activeAccountId,
  setActiveAccountId,
  navigate,
}: {
  accounts: ZaloAccountDTO[];
  activeAccountId: string | null;
  setActiveAccountId: (id: string | null) => void;
  navigate: (next: AppRoute) => void;
}) {
  const { isMobile, setOpenMobile, state } = useSidebar();
  const { locale, t } = useI18n();

  const activeAccount = React.useMemo(
    () => accounts.find((acc) => acc.id === activeAccountId) ?? null,
    [accounts, activeAccountId],
  );
  const activeAvatarSrc = activeAccount ? sanitizeImageSrc(activeAccount.avatar_url) : undefined;

  const connectedCount = React.useMemo(
    () => accounts.filter((acc) => acc.status === "connected").length,
    [accounts],
  );

  const sublabel = activeAccount
    ? t.connections.statusLabels[activeAccount.status]
    : accounts.length > 0
      ? `${formatNumber(connectedCount, locale)}/${formatNumber(accounts.length, locale)} · ${t.connections.statusLabels.connected}`
      : t.connections.noAccountsTitle;

  const activeAccountDisplay = activeAccount ? activeAccount.label : t.common.allAccounts;

  return (
    <SidebarMenu>
      <SidebarMenuItem>
        <DropdownMenu>
          <Tooltip>
            <TooltipTrigger
              render={
                <DropdownMenuTrigger
                  render={
                    <SidebarMenuButton
                      size="lg"
                      aria-label={`${t.nav.accountSwitcherLabel}: ${activeAccountDisplay}`}
                      className="data-open:bg-sidebar-accent data-open:text-sidebar-accent-foreground group-data-[collapsible=icon]:justify-center"
                    />
                  }
                />
              }
            >
              {activeAccount ? (
                <Avatar className="group-data-[collapsible=icon]:size-7">
                  {activeAvatarSrc ? (
                    <AvatarImage
                      src={activeAvatarSrc}
                      alt={activeAccount.display_name || activeAccount.label}
                    />
                  ) : null}
                  <AvatarFallback>{initialsFromName(activeAccount.label)}</AvatarFallback>
                  <AccountAvatarBadge status={activeAccount.status} />
                </Avatar>
              ) : (
                <Avatar className="group-data-[collapsible=icon]:size-7">
                  <AvatarFallback className="bg-sidebar-accent text-sidebar-accent-foreground">
                    <LayersIcon aria-hidden="true" />
                  </AvatarFallback>
                </Avatar>
              )}
              <div className="grid min-w-0 flex-1 text-start text-sm leading-tight group-data-[collapsible=icon]:hidden">
                <span className="truncate font-medium">{activeAccountDisplay}</span>
                <span className="truncate text-xs text-muted-foreground tabular-nums">
                  {sublabel}
                </span>
              </div>
              <ChevronsUpDownIcon
                className="ms-auto group-data-[collapsible=icon]:hidden"
                aria-hidden="true"
              />
            </TooltipTrigger>
            <TooltipContent
              side="right"
              align="center"
              hidden={state !== "collapsed" || isMobile}
            >
              {activeAccountDisplay} · {sublabel}
            </TooltipContent>
          </Tooltip>

          <DropdownMenuContent
            className="min-w-60"
            side={isMobile ? "bottom" : "right"}
            align="start"
            sideOffset={6}
          >
            <DropdownMenuGroup>
              <DropdownMenuLabel>{t.nav.accountScope}</DropdownMenuLabel>
              <DropdownMenuRadioGroup
                value={activeAccountId ?? "__all"}
                onValueChange={(val) => {
                  setActiveAccountId(val === "__all" ? null : val);
                  if (isMobile) setOpenMobile(false);
                }}
              >
                <DropdownMenuRadioItem value="__all">
                  <LayersIcon aria-hidden="true" />
                  <span className="truncate">{t.common.allAccounts}</span>
                </DropdownMenuRadioItem>
                {accounts.map((acc) => {
                  const avatarSrc = sanitizeImageSrc(acc.avatar_url);
                  return (
                    <DropdownMenuRadioItem key={acc.id} value={acc.id}>
                      <Avatar size="sm">
                        {avatarSrc ? <AvatarImage src={avatarSrc} alt="" /> : null}
                        <AvatarFallback>{initialsFromName(acc.label)}</AvatarFallback>
                      </Avatar>
                      <div className="flex min-w-0 flex-1 flex-col">
                        <span className="flex items-center gap-1.5 truncate">
                          <AccountColorDot colorTag={acc.color_tag} className="size-1.5" />
                          <span className="truncate">{acc.label}</span>
                        </span>
                        <span className="truncate text-xs text-muted-foreground">
                          {t.connections.statusLabels[acc.status]}
                        </span>
                      </div>
                    </DropdownMenuRadioItem>
                  );
                })}
              </DropdownMenuRadioGroup>
            </DropdownMenuGroup>

            <DropdownMenuSeparator />

            <DropdownMenuGroup>
              <DropdownMenuItem
                onClick={() => {
                  navigate("connections");
                  if (isMobile) setOpenMobile(false);
                }}
              >
                <UsersIcon aria-hidden="true" />
                <span>{t.nav.manageAccounts}</span>
              </DropdownMenuItem>
            </DropdownMenuGroup>
          </DropdownMenuContent>
        </DropdownMenu>
      </SidebarMenuItem>
    </SidebarMenu>
  );
}

function SidebarBrandButton({
  label,
  navigate,
}: {
  label: string;
  navigate: (next: AppRoute) => void;
}) {
  const { isMobile, setOpenMobile } = useSidebar();
  return (
    <SidebarMenu>
      <SidebarMenuItem>
        <SidebarMenuButton
          tooltip={label}
          onClick={() => {
            navigate("inbox");
            if (isMobile) setOpenMobile(false);
          }}
        >
          <span
            aria-hidden="true"
            className="inline-flex size-4 shrink-0 items-center justify-center [&>svg]:size-4"
          >
            <VazyMark />
          </span>
          <span className="font-heading text-base font-semibold tracking-tight">
            {label}
          </span>
        </SidebarMenuButton>
      </SidebarMenuItem>
    </SidebarMenu>
  );
}

function SidebarNavList({
  navItems,
  route,
  navigate,
}: {
  navItems: NavItem[];
  route: AppRoute;
  navigate: (next: AppRoute) => void;
}) {
  const { isMobile, setOpenMobile } = useSidebar();
  const { locale, t } = useI18n();

  return (
    <SidebarMenu>
      {navItems.map((item) => {
        const Icon = item.icon;
        const pendingText =
          item.badge !== undefined
            ? interpolate(t.nav.pendingBadge, { count: formatNumber(item.badge, locale) })
            : null;
        const tooltipLabel = pendingText !== null ? `${item.label} (${pendingText})` : item.label;
        return (
          <SidebarMenuItem key={item.id}>
            <SidebarMenuButton
              isActive={route === item.id}
              aria-current={route === item.id ? "page" : undefined}
              tooltip={tooltipLabel}
              onPointerEnter={() => prefetchRoute(item.id)}
              onFocus={() => prefetchRoute(item.id)}
              onClick={() => {
                navigate(item.id);
                if (isMobile) {
                  setOpenMobile(false);
                }
              }}
            >
              <Icon aria-hidden={true} />
              <span className="truncate">{item.label}</span>
              {pendingText !== null ? <span className="sr-only"> ({pendingText})</span> : null}
            </SidebarMenuButton>
            {item.badge !== undefined ? (
              <SidebarMenuBadge aria-hidden="true">
                {formatNumber(item.badge, locale)}
              </SidebarMenuBadge>
            ) : null}
          </SidebarMenuItem>
        );
      })}
    </SidebarMenu>
  );
}

function SidebarUserMenu({
  displayName,
  username,
  initials,
  navigate,
  signOut,
}: {
  displayName: string;
  username: string;
  initials: string;
  navigate: (next: AppRoute) => void;
  signOut: () => Promise<void>;
}) {
  const { isMobile, setOpenMobile, state } = useSidebar();
  const { t } = useI18n();

  return (
    <SidebarMenu>
      <SidebarMenuItem>
        <DropdownMenu>
          <Tooltip>
            <TooltipTrigger
              render={
                <DropdownMenuTrigger
                  render={
                    <SidebarMenuButton
                      size="lg"
                      aria-label={`${t.nav.userMenuLabel}: ${displayName}`}
                      className="data-open:bg-sidebar-accent data-open:text-sidebar-accent-foreground group-data-[collapsible=icon]:justify-center"
                    />
                  }
                />
              }
            >
              <Avatar className="group-data-[collapsible=icon]:size-7">
                <AvatarFallback>{initials}</AvatarFallback>
              </Avatar>
              <div className="grid min-w-0 flex-1 text-start text-sm leading-tight group-data-[collapsible=icon]:hidden">
                <span className="truncate font-medium">{displayName}</span>
                <span className="truncate text-xs text-muted-foreground">@{username}</span>
              </div>
              <ChevronsUpDownIcon
                className="ms-auto group-data-[collapsible=icon]:hidden"
                aria-hidden="true"
              />
            </TooltipTrigger>
            <TooltipContent
              side="right"
              align="center"
              hidden={state !== "collapsed" || isMobile}
            >
              {displayName} (@{username})
            </TooltipContent>
          </Tooltip>

          <DropdownMenuContent
            className="min-w-56"
            side={isMobile ? "bottom" : "right"}
            align="end"
            sideOffset={6}
          >
            <DropdownMenuGroup>
              <DropdownMenuLabel className="font-normal">
                <div className="flex items-center gap-2.5 text-start text-sm">
                  <Avatar>
                    <AvatarFallback>{initials}</AvatarFallback>
                  </Avatar>
                  <div className="grid min-w-0 flex-1 leading-tight">
                    <span className="truncate font-medium text-foreground">{displayName}</span>
                    <span className="truncate text-xs text-muted-foreground">@{username}</span>
                  </div>
                </div>
              </DropdownMenuLabel>
            </DropdownMenuGroup>

            <DropdownMenuSeparator />

            <DropdownMenuGroup>
              <DropdownMenuItem
                onClick={() => {
                  navigate("settings");
                  if (isMobile) setOpenMobile(false);
                }}
              >
                <SettingsIcon aria-hidden="true" />
                <span>{t.nav.settings}</span>
              </DropdownMenuItem>
              <DropdownMenuItem
                variant="destructive"
                onClick={() => {
                  if (isMobile) setOpenMobile(false);
                  void signOut();
                }}
              >
                <LogOutIcon aria-hidden="true" />
                <span>{t.common.signOut}</span>
              </DropdownMenuItem>
            </DropdownMenuGroup>
          </DropdownMenuContent>
        </DropdownMenu>
      </SidebarMenuItem>
    </SidebarMenu>
  );
}

export function AppShell({ children }: { children: React.ReactNode }) {
  const {
    admin,
    accounts,
    activeAccountId,
    setActiveAccountId,
    pendingCount,
    wsConnected,
    route,
    navigate,
    openInboxThread,
    relinkAccountId,
    signOut,
  } = useWorkspace();
  const { locale, setLocale, t } = useI18n();
  const { isDark, preference, setPreference, toggle: toggleTheme } = useColorScheme();
  const isSmUp = useMediaQuery("(min-width: 40rem)", true);
  const isMdUp = useMediaQuery("(min-width: 48rem)", true);
  const [commandOpen, setCommandOpen] = React.useState(false);
  const [commandMounted, setCommandMounted] = React.useState(false);
  const handleCommandOpenChange = React.useCallback((next: boolean) => {
    if (next) setCommandMounted(true);
    setCommandOpen(next);
  }, []);

  React.useEffect(() => {
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.defaultPrevented || event.isComposing) return;
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "k") {
        event.preventDefault();
        setCommandMounted(true);
        setCommandOpen((prev) => !prev);
      }
    };
    window.addEventListener("keydown", handleKeyDown);
    return () => window.removeEventListener("keydown", handleKeyDown);
  }, []);

  const navItems = React.useMemo<NavItem[]>(
    () => [
      { id: "inbox", group: "workspace", label: t.nav.inbox, icon: InboxIcon },
      { id: "contacts", group: "workspace", label: t.nav.contacts, icon: ContactRoundIcon },
      {
        id: "approvals",
        group: "workspace",
        label: t.nav.approvals,
        icon: CheckCheckIcon,
        ...(pendingCount > 0 ? { badge: pendingCount } : {}),
      },
      { id: "tasks", group: "workspace", label: t.nav.tasks, icon: ListTodoIcon },
      { id: "assistant", group: "workspace", label: t.nav.assistant, icon: BotIcon },
      { id: "scopes", group: "manage", label: t.nav.scopes, icon: SlidersHorizontalIcon },
      { id: "connections", group: "manage", label: t.nav.connections, icon: PlugIcon },
      { id: "status", group: "manage", label: t.nav.status, icon: ActivityIcon },
      { id: "settings", group: "manage", label: t.nav.settings, icon: SettingsIcon },
    ],
    [t, pendingCount],
  );

  const workspaceNavItems = React.useMemo(
    () => navItems.filter((item) => item.group === "workspace"),
    [navItems],
  );
  const manageNavItems = React.useMemo(
    () => navItems.filter((item) => item.group === "manage"),
    [navItems],
  );

  const currentNav = navItems.find((item) => item.id === route) ?? navItems[0];
  const currentGroupLabel =
    currentNav?.group === "manage" ? t.nav.manageGroup : t.nav.workspaceGroup;

  React.useEffect(() => {
    if (typeof document !== "undefined" && currentNav) {
      document.title = `${currentNav.label} — ${t.common.appName}`;
    }
  }, [currentNav, t.common.appName]);
  const activeAccount = React.useMemo(
    () => accounts.find((acc) => acc.id === activeAccountId) ?? null,
    [accounts, activeAccountId],
  );
  const syncProgressByAccount = useSyncProgress();
  const activeSyncLabel = React.useMemo(() => {
    for (const st of Object.values(syncProgressByAccount)) {
      if (!st.done) {
        return (
          t.scopes.syncPhases[st.phase as keyof typeof t.scopes.syncPhases] ??
          t.scopes.syncingLabel
        );
      }
    }
    return null;
  }, [syncProgressByAccount, t.scopes.syncPhases, t.scopes.syncingLabel]);

  const handleToggleLocale = async () => {
    const next: Locale = locale === "en" ? "vi" : "en";
    setLocale(next);
    try {
      await api.auth.updateLocale(next);
    } catch {
      toast.add({ title: t.common.errorGeneric, type: "warning" });
    }
  };

  const displayName = admin?.display_name || admin?.username || t.common.appName;
  const username = admin?.username || "admin";
  const initials = initialsFromName(displayName);
  const nextLocaleLabel = locale === "en" ? t.common.languageVi : t.common.languageEn;
  const localeButtonLabel = `${t.common.languageLabel}: ${nextLocaleLabel}`;
  const pendingApprovalsLabel = `${t.nav.approvals}: ${interpolate(t.nav.pendingBadge, { count: formatNumber(pendingCount, locale) })}`;
  const pageShell = usePageShellState();
  const activeShell = pageShell.route === route ? pageShell : null;
  const activeSubBreadcrumb = activeShell?.subBreadcrumb ?? null;
  const isViewportLockedRoute = route === "inbox" || Boolean(activeShell?.viewportLocked);

  const [relinkMounted, setRelinkMounted] = React.useState(false);
  React.useEffect(() => {
    if (relinkAccountId !== null) setRelinkMounted(true);
  }, [relinkAccountId]);

  const bannerAccount = React.useMemo(() => {
    if (route === "connections" || route === "inbox") return null;
    if (activeAccountId) {
      const selected = accounts.find((acc) => acc.id === activeAccountId);
      return isReconnectBannerAccount(selected) ? (selected ?? null) : null;
    }
    return accounts.find((acc) => isReconnectBannerAccount(acc)) ?? null;
  }, [accounts, activeAccountId, route]);

  return (
    <SidebarProvider>
        {relinkMounted ? (
          <React.Suspense fallback={null}>
            <RelinkQRDialogHost />
          </React.Suspense>
        ) : null}
        {commandMounted ? (
          <React.Suspense fallback={null}>
            <CommandPalette
              open={commandOpen}
              onOpenChange={handleCommandOpenChange}
              route={route}
              accounts={accounts}
              activeAccountId={activeAccountId}
              pendingCount={pendingCount}
              themePreference={preference}
              onNavigate={navigate}
              onOpenInboxThread={openInboxThread}
              onSelectAccount={setActiveAccountId}
              onSetTheme={setPreference}
              onToggleLocale={() => void handleToggleLocale()}
            />
          </React.Suspense>
        ) : null}
      <a
          href="#main-content"
          data-slot="skip-link"
          className="sr-only focus:not-sr-only focus:fixed focus:top-4 focus:start-4 focus:z-50 focus:rounded-xl focus:bg-background focus:px-3 focus:py-2 focus:text-sm focus:font-medium focus:text-foreground focus:shadow-md focus:ring-3 focus:ring-ring/30 focus:outline-none"
        >
          {t.common.skipToContent}
        </a>

        <Sidebar variant="sidebar" collapsible="icon">
          <SidebarHeader className="gap-2">
            <SidebarBrandButton label={t.common.appName} navigate={navigate} />

            <SidebarAccountSwitcher
              accounts={accounts}
              activeAccountId={activeAccountId}
              setActiveAccountId={setActiveAccountId}
              navigate={navigate}
            />
          </SidebarHeader>

          <SidebarSeparator />

          <SidebarContent>
            <nav aria-label={t.common.sidebarTitle} className="flex flex-col">
              <SidebarGroup>
                <SidebarGroupLabel>{t.nav.workspaceGroup}</SidebarGroupLabel>
                <SidebarGroupContent>
                  <SidebarNavList navItems={workspaceNavItems} route={route} navigate={navigate} />
                </SidebarGroupContent>
              </SidebarGroup>

              <SidebarGroup>
                <SidebarGroupLabel>{t.nav.manageGroup}</SidebarGroupLabel>
                <SidebarGroupContent>
                  <SidebarNavList navItems={manageNavItems} route={route} navigate={navigate} />
                </SidebarGroupContent>
              </SidebarGroup>
            </nav>
          </SidebarContent>

          <SidebarSeparator />

          <SidebarFooter>
            <SidebarUserMenu
              displayName={displayName}
              username={username}
              initials={initials}
              navigate={navigate}
              signOut={signOut}
            />
          </SidebarFooter>

          <SidebarRail />
        </Sidebar>

        <SidebarInset className={cn(isViewportLockedRoute && "lg:h-dvh lg:min-h-[42rem]")}>
          <header
            data-floating-chrome="header"
            className="sticky top-0 z-20 flex h-14 shrink-0 items-center gap-2 border-b bg-background/85 px-4 backdrop-blur-md sm:px-6 lg:px-8"
          >
            <Tooltip>
              <TooltipTrigger render={<SidebarTrigger />} />
              <TooltipContent side="bottom">
                <span>{t.common.toggleSidebar}</span>
                <KbdGroup>
                  {SIDEBAR_SHORTCUT_KEYS.map((key) => (
                    <Kbd key={key}>{key}</Kbd>
                  ))}
                </KbdGroup>
              </TooltipContent>
            </Tooltip>

            <Separator orientation="vertical" className="mx-1 data-vertical:h-4 data-vertical:self-center" />

            <Breadcrumb className="min-w-0">
              <BreadcrumbList className="flex-nowrap">
                <BreadcrumbItem className="hidden sm:inline-flex">
                  <BreadcrumbButton
                    onClick={() =>
                      navigate(currentNav?.group === "manage" ? "scopes" : "inbox")
                    }
                  >
                    {currentGroupLabel}
                  </BreadcrumbButton>
                </BreadcrumbItem>
                <BreadcrumbSeparator className="hidden sm:inline-flex" />
                {activeSubBreadcrumb && isMdUp ? (
                  <>
                    <BreadcrumbItem className="min-w-0">
                      <span className="truncate text-muted-foreground">
                        {currentNav?.label}
                      </span>
                    </BreadcrumbItem>
                    <BreadcrumbSeparator />
                    <BreadcrumbItem className="min-w-0">
                      <BreadcrumbPage className="truncate">
                        {activeSubBreadcrumb}
                      </BreadcrumbPage>
                    </BreadcrumbItem>
                  </>
                ) : (
                  <BreadcrumbItem className="min-w-0">
                    <BreadcrumbPage className="truncate">
                      {currentNav?.label}
                    </BreadcrumbPage>
                  </BreadcrumbItem>
                )}
              </BreadcrumbList>
            </Breadcrumb>

            {activeAccount ? (
              <ButtonGroup className="max-w-36 md:max-w-52">
                <HoverCard>
                  <HoverCardTrigger
                    render={
                      <Button
                        type="button"
                        variant="secondary"
                        size="xs"
                        className="max-w-24 md:max-w-44"
                        onClick={() => navigate("connections")}
                        aria-label={`${activeAccount.label} · ${t.nav.manageAccounts}`}
                      />
                    }
                  >
                    <AccountColorDot colorTag={activeAccount.color_tag} />
                    <span className="truncate">{activeAccount.label}</span>
                  </HoverCardTrigger>
                  <AccountHoverCardContent account={activeAccount} />
                </HoverCard>
                <ButtonGroupSeparator />
                <Tooltip>
                  <TooltipTrigger
                    render={
                      <Button
                        type="button"
                        variant="secondary"
                        size="icon-xs"
                        aria-label={t.common.clearAccountFilter}
                        onClick={() => setActiveAccountId(null)}
                      />
                    }
                  >
                    <XIcon aria-hidden="true" />
                  </TooltipTrigger>
                  <TooltipContent side="bottom">{t.common.clearAccountFilter}</TooltipContent>
                </Tooltip>
              </ButtonGroup>
            ) : null}

            <div className="ms-auto flex shrink-0 items-center gap-1 sm:gap-2">
              <Tooltip>
                <TooltipTrigger
                  render={
                    <Button
                      type="button"
                      variant="outline"
                      size={isSmUp ? "sm" : "icon-sm"}
                      aria-label={t.nav.commandPaletteAction}
                      onClick={() => handleCommandOpenChange(true)}
                    />
                  }
                >
                  <SearchIcon
                    {...(isSmUp ? { "data-icon": "inline-start" } : {})}
                    aria-hidden="true"
                  />
                  {isSmUp ? (
                    <>
                      <span className="hidden lg:inline">{t.nav.commandPaletteAction}</span>
                      <KbdGroup>
                        {COMMAND_SHORTCUT_KEYS.map((key) => (
                          <Kbd key={key}>{key}</Kbd>
                        ))}
                      </KbdGroup>
                    </>
                  ) : null}
                </TooltipTrigger>
                <TooltipContent side="bottom">
                  <span>{t.nav.commandPaletteTitle}</span>
                  <KbdGroup>
                    {COMMAND_SHORTCUT_KEYS.map((key) => (
                      <Kbd key={key}>{key}</Kbd>
                    ))}
                  </KbdGroup>
                </TooltipContent>
              </Tooltip>

              {activeSyncLabel ? (
                <Badge variant="secondary" role="status" className="hidden sm:inline-flex">
                  <Spinner data-icon="inline-start" />
                  <span className="max-w-44 truncate shimmer motion-reduce:shimmer-none">
                    {activeSyncLabel}
                  </span>
                </Badge>
              ) : null}

              {pendingCount > 0 && route !== "approvals" ? (
                <Tooltip>
                  <TooltipTrigger
                    render={
                      <Button
                        type="button"
                        variant="outline"
                        size="sm"
                        onClick={() => navigate("approvals")}
                        aria-label={pendingApprovalsLabel}
                      />
                    }
                  >
                    <CheckCheckIcon data-icon="inline-start" aria-hidden="true" />
                    <span className="tabular-nums">{formatNumber(pendingCount, locale)}</span>
                  </TooltipTrigger>
                  <TooltipContent side="bottom">{pendingApprovalsLabel}</TooltipContent>
                </Tooltip>
              ) : null}

              <Tooltip>
                <TooltipTrigger
                  render={
                    <Badge
                      variant={wsConnected ? "success" : "muted"}
                      data-status-indicator=""
                      role="status"
                      aria-atomic="true"
                      tabIndex={0}
                      aria-label={wsConnected ? t.common.live : t.common.offline}
                    />
                  }
                >
                  {wsConnected ? (
                    <WifiIcon data-icon="inline-start" aria-hidden="true" />
                  ) : (
                    <WifiOffIcon data-icon="inline-start" aria-hidden="true" />
                  )}
                  <span className="hidden min-[380px]:inline">
                    {wsConnected ? t.common.live : t.common.offline}
                  </span>
                </TooltipTrigger>
                <TooltipContent side="bottom">
                  {wsConnected ? t.nav.liveStatusTooltip : t.nav.offlineStatusTooltip}
                </TooltipContent>
              </Tooltip>

              <Tooltip>
                <TooltipTrigger
                  render={
                    <Button
                      type="button"
                      variant="ghost"
                      size="sm"
                      onClick={() => void handleToggleLocale()}
                      aria-label={localeButtonLabel}
                    />
                  }
                >
                  <GlobeIcon data-icon="inline-start" aria-hidden="true" />
                  <span>{locale.toUpperCase()}</span>
                </TooltipTrigger>
                <TooltipContent side="bottom">{localeButtonLabel}</TooltipContent>
              </Tooltip>

              <Tooltip>
                <TooltipTrigger
                  render={
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon-sm"
                      onClick={toggleTheme}
                      aria-label={t.common.switchThemeLabel}
                    />
                  }
                >
                  {isDark ? <SunIcon aria-hidden="true" /> : <MoonIcon aria-hidden="true" />}
                </TooltipTrigger>
                <TooltipContent side="bottom">{t.common.switchThemeLabel}</TooltipContent>
              </Tooltip>
            </div>
          </header>

          <main
            id="main-content"
            tabIndex={-1}
            className={cn(
              "flex w-full min-w-0 flex-1 flex-col gap-6 p-4 outline-none sm:p-6 lg:px-8",
              isViewportLockedRoute && "lg:min-h-0 lg:overflow-clip",
            )}
          >
            {bannerAccount ? <AccountReconnectBanner account={bannerAccount} /> : null}
            {children}
          </main>

          <Separator className="mt-auto" />
          <footer
            data-slot="app-shell-footer-credit"
            className="shrink-0 px-4 py-3 text-center sm:px-6 lg:px-8"
          >
            <VazyBrandCredit />
          </footer>
        </SidebarInset>
      </SidebarProvider>
  );
}
