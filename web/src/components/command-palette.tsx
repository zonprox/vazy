import * as React from "react";
import {
  ActivityIcon,
  BotIcon,
  CheckCheckIcon,
  ContactRoundIcon,
  GlobeIcon,
  InboxIcon,
  LayersIcon,
  ListTodoIcon,
  MessageSquareIcon,
  MonitorIcon,
  MoonIcon,
  PaperclipIcon,
  PlugIcon,
  SettingsIcon,
  SlidersHorizontalIcon,
  SunIcon,
} from "lucide-react";
import { AccountColorDot } from "@/components/account-badge";
import { FormattedTimestamp } from "@/components/copyable-table-row";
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
import { Spinner } from "@/components/ui/spinner";
import { useI18n } from "@/i18n/context";
import { formatNumber } from "@/i18n/formatters";
import { api, type GlobalMessageSearchMatchDTO, type Locale, type ZaloAccountDTO } from "@/lib/api";
import { HighlightSearchText } from "@/lib/search-highlight";
import { normalizeSearchText, scoreSearchMatch } from "@/lib/search-normalize";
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
  onOpenInboxThread: (
    accountId: string,
    threadId: string,
    options?: { msgId?: string; sentAt?: number; searchQuery?: string },
  ) => void;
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
  onOpenInboxThread,
  onSelectAccount,
  onSetTheme,
  onToggleLocale,
}: CommandPaletteProps) {
  const { locale, t } = useI18n();
  const [searchQuery, setSearchQuery] = React.useState("");
  const [messageMatches, setMessageMatches] = React.useState<GlobalMessageSearchMatchDTO[]>([]);
  const [searchingMessages, setSearchingMessages] = React.useState(false);
  const [messageSearchError, setMessageSearchError] = React.useState(false);

  const trimmedSearch = searchQuery.trim();

  React.useEffect(() => {
    if (!open) {
      setSearchQuery("");
      setMessageMatches([]);
      setSearchingMessages(false);
      setMessageSearchError(false);
    }
  }, [open]);

  React.useEffect(() => {
    if (!open || trimmedSearch.length < 2) {
      setMessageMatches([]);
      setSearchingMessages(false);
      setMessageSearchError(false);
      return;
    }
    const controller = new AbortController();
    setSearchingMessages(true);
    setMessageSearchError(false);
    const timer = setTimeout(() => {
      void api.inbox
        .searchMessages({
          q: trimmedSearch,
          ...(activeAccountId ? { account_id: activeAccountId } : {}),
          limit: 12,
          signal: controller.signal,
        })
        .then((res) => {
          if (controller.signal.aborted) return;
          setMessageMatches(res.matches);
          setSearchingMessages(false);
        })
        .catch(() => {
          if (controller.signal.aborted) return;
          setMessageMatches([]);
          setSearchingMessages(false);
          setMessageSearchError(true);
        });
    }, 250);
    return () => {
      clearTimeout(timer);
      controller.abort();
    };
  }, [open, trimmedSearch, activeAccountId]);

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
    { id: "status", label: t.nav.status, icon: ActivityIcon },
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
        <CommandInput
          value={searchQuery}
          onValueChange={setSearchQuery}
          placeholder={t.nav.commandPalettePlaceholder}
        />
        <CommandList>
          {!searchingMessages && messageMatches.length === 0 && !messageSearchError ? (
            <CommandEmpty>{t.nav.commandPaletteEmpty}</CommandEmpty>
          ) : null}

          {trimmedSearch.length >= 2 &&
          (searchingMessages || messageMatches.length > 0 || messageSearchError) ? (
            <CommandGroup forceMount heading={t.nav.commandGroupMessages}>
              {searchingMessages && messageMatches.length === 0 ? (
                <div
                  role="status"
                  className="flex items-center gap-2 px-3 py-2 text-xs text-muted-foreground"
                >
                  <Spinner />
                  <span>{t.inbox.searchSearching}</span>
                </div>
              ) : null}
              {messageSearchError && messageMatches.length === 0 ? (
                <div className="px-3 py-2 text-xs text-destructive-text">
                  {t.inbox.searchFailed}
                </div>
              ) : null}
              {messageMatches.map((match) => {
                const senderLabel = match.is_self
                  ? t.inbox.youLabel
                  : match.sender_name || match.sender_uid;
                const threadTitle = match.thread_title || match.thread_id;
                const normalizedQuery = normalizeSearchText(trimmedSearch);
                return (
                  <CommandItem
                    key={`${match.account_id}:${match.thread_id}:${match.id}`}
                    forceMount
                    value={`${threadTitle} ${senderLabel} ${match.snippet} ${trimmedSearch} ${normalizedQuery} ${match.id}`}
                    keywords={[
                      trimmedSearch,
                      normalizedQuery,
                      threadTitle,
                      senderLabel,
                      match.snippet,
                      match.matched_file_name ?? "",
                    ]}
                    onSelect={() =>
                      runAndClose(() =>
                        onOpenInboxThread(match.account_id, match.thread_id, {
                          msgId: match.zalo_msg_id || match.id,
                          sentAt: match.sent_at,
                          searchQuery: trimmedSearch,
                        }),
                      )
                    }
                  >
                    <MessageSquareIcon aria-hidden="true" />
                    <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                      <div className="flex items-center gap-1.5">
                        <span className="truncate font-medium">{threadTitle}</span>
                        {match.account_label && !activeAccountId ? (
                          <span className="truncate text-xs text-muted-foreground">
                            · {match.account_label}
                          </span>
                        ) : null}
                      </div>
                      <div className="flex items-center gap-1 text-xs text-muted-foreground">
                        <span className="shrink-0 font-medium text-foreground/80">
                          {senderLabel}:
                        </span>
                        <span className="min-w-0 truncate">
                          <HighlightSearchText text={match.snippet} query={trimmedSearch} />
                        </span>
                      </div>
                    </div>
                    <CommandShortcut className="flex shrink-0 items-center gap-1.5 tracking-normal">
                      {match.has_attachments ? (
                        <PaperclipIcon
                          aria-label={t.inbox.attachmentLabel}
                          className="size-3.5 text-muted-foreground"
                        />
                      ) : null}
                      <FormattedTimestamp
                        value={match.sent_at}
                        locale={locale}
                        mode="time"
                        className="text-xs text-muted-foreground"
                      />
                    </CommandShortcut>
                  </CommandItem>
                );
              })}
            </CommandGroup>
          ) : null}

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
                        {formatNumber(item.badge, locale)}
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
                    value={`${acc.label} ${acc.display_name} ${acc.zalo_uid} ${acc.id}`}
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
