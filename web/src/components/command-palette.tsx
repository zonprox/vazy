import * as React from "react";
import {
  BotIcon,
  CheckCheckIcon,
  ContactRoundIcon,
  GlobeIcon,
  InboxIcon,
  LayersIcon,
  ListTodoIcon,
  MonitorIcon,
  MoonIcon,
  PlugIcon,
  SettingsIcon,
  SlidersHorizontalIcon,
  SunIcon,
} from "lucide-react";
import { AccountColorDot } from "@/components/account-badge";
import { Badge } from "@/components/ui/badge";
import {
  Command,
  CommandDialog,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
  CommandSeparator,
  CommandShortcut,
} from "@/components/ui/command";
import { useI18n } from "@/i18n/context";
import type { Locale, ZaloAccountDTO } from "@/lib/api";
import { scoreSearchMatch } from "@/lib/search-normalize";
import type { ThemePreference } from "@/lib/theme";
import type { AppRoute } from "@/lib/workspace-context";

interface CommandPaletteProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  route: AppRoute;
  accounts: ZaloAccountDTO[];
  activeAccountId: string | null;
  pendingCount: number;
  themePreference: ThemePreference;
  onNavigate: (next: AppRoute) => void;
  onSelectAccount: (id: string | null) => void;
  onSetTheme: (pref: ThemePreference) => void;
  onToggleLocale: () => void;
}

export function CommandPalette({
  open,
  onOpenChange,
  route,
  accounts,
  activeAccountId,
  pendingCount,
  themePreference,
  onNavigate,
  onSelectAccount,
  onSetTheme,
  onToggleLocale,
}: CommandPaletteProps) {
  const { locale, t } = useI18n();

  React.useEffect(() => {
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.defaultPrevented || event.isComposing) return;
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "k") {
        event.preventDefault();
        onOpenChange(!open);
      }
    };
    window.addEventListener("keydown", handleKeyDown);
    return () => window.removeEventListener("keydown", handleKeyDown);
  }, [open, onOpenChange]);

  const runAndClose = (fn: () => void) => {
    onOpenChange(false);
    fn();
  };

  const navEntries: Array<{
    id: AppRoute;
    label: string;
    icon: React.ComponentType<{ "aria-hidden"?: boolean }>;
    badge?: number;
  }> = [
    { id: "inbox", label: t.nav.inbox, icon: InboxIcon },
    { id: "contacts", label: t.nav.contacts, icon: ContactRoundIcon },
    {
      id: "approvals",
      label: t.nav.approvals,
      icon: CheckCheckIcon,
      ...(pendingCount > 0 ? { badge: pendingCount } : {}),
    },
    { id: "tasks", label: t.nav.tasks, icon: ListTodoIcon },
    { id: "assistant", label: t.nav.assistant, icon: BotIcon },
    { id: "scopes", label: t.nav.scopes, icon: SlidersHorizontalIcon },
    { id: "connections", label: t.nav.connections, icon: PlugIcon },
    { id: "settings", label: t.nav.settings, icon: SettingsIcon },
  ];

  const nextLocaleLabel: Locale = locale === "en" ? "vi" : "en";

  return (
    <CommandDialog
      open={open}
      onOpenChange={onOpenChange}
      title={t.nav.commandPaletteTitle}
      description={t.nav.commandPaletteDescription}
    >
      <Command filter={scoreSearchMatch}>
        <CommandInput placeholder={t.nav.commandPalettePlaceholder} />
        <CommandList>
          <CommandEmpty>{t.nav.commandPaletteEmpty}</CommandEmpty>

          <CommandGroup heading={t.nav.commandGroupNavigation}>
            {navEntries.map((item) => {
              const Icon = item.icon;
              return (
                <CommandItem
                  key={item.id}
                  value={`${item.label} ${item.id}`}
                  data-checked={route === item.id ? "true" : undefined}
                  onSelect={() => runAndClose(() => onNavigate(item.id))}
                >
                  <Icon aria-hidden={true} />
                  <span className="truncate">{item.label}</span>
                  {item.badge !== undefined ? (
                    <CommandShortcut>
                      <Badge variant="secondary" className="tabular-nums">
                        {item.badge}
                      </Badge>
                    </CommandShortcut>
                  ) : null}
                </CommandItem>
              );
            })}
          </CommandGroup>

          {accounts.length > 0 ? (
            <>
              <CommandSeparator />
              <CommandGroup heading={t.nav.commandGroupAccounts}>
                <CommandItem
                  value={`${t.common.allAccounts} all`}
                  data-checked={activeAccountId === null ? "true" : undefined}
                  onSelect={() => runAndClose(() => onSelectAccount(null))}
                >
                  <LayersIcon aria-hidden="true" />
                  <span>{t.common.allAccounts}</span>
                </CommandItem>
                {accounts.map((acc) => (
                  <CommandItem
                    key={acc.id}
                    value={`${acc.label} ${acc.display_name} ${acc.zalo_uid}`}
                    data-checked={activeAccountId === acc.id ? "true" : undefined}
                    onSelect={() => runAndClose(() => onSelectAccount(acc.id))}
                  >
                    <AccountColorDot colorTag={acc.color_tag} />
                    <span className="truncate">{acc.label}</span>
                    <CommandShortcut>
                      {t.connections.statusLabels[acc.status]}
                    </CommandShortcut>
                  </CommandItem>
                ))}
              </CommandGroup>
            </>
          ) : null}

          <CommandSeparator />
          <CommandGroup heading={t.nav.commandGroupPreferences}>
            <CommandItem
              value={`${t.nav.themeLight} light`}
              data-checked={themePreference === "light" ? "true" : undefined}
              onSelect={() => runAndClose(() => onSetTheme("light"))}
            >
              <SunIcon aria-hidden="true" />
              <span>{t.nav.themeLight}</span>
            </CommandItem>
            <CommandItem
              value={`${t.nav.themeDark} dark`}
              data-checked={themePreference === "dark" ? "true" : undefined}
              onSelect={() => runAndClose(() => onSetTheme("dark"))}
            >
              <MoonIcon aria-hidden="true" />
              <span>{t.nav.themeDark}</span>
            </CommandItem>
            <CommandItem
              value={`${t.nav.themeSystem} system`}
              data-checked={themePreference === "system" ? "true" : undefined}
              onSelect={() => runAndClose(() => onSetTheme("system"))}
            >
              <MonitorIcon aria-hidden="true" />
              <span>{t.nav.themeSystem}</span>
            </CommandItem>
            <CommandItem
              value={`${t.common.languageLabel} ${nextLocaleLabel}`}
              onSelect={() => runAndClose(onToggleLocale)}
            >
              <GlobeIcon aria-hidden="true" />
              <span>
                {t.common.languageLabel}: {nextLocaleLabel.toUpperCase()}
              </span>
            </CommandItem>
          </CommandGroup>
        </CommandList>
      </Command>
    </CommandDialog>
  );
}
