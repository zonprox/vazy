import * as React from "react";
import {
  CloudDownloadIcon,
  ContactRoundIcon,
  PlugIcon,
  RefreshCwIcon,
  SearchIcon,
  TriangleAlertIcon,
  UserPlusIcon,
  UsersIcon,
} from "lucide-react";
import { AccountColorDot, isAttentionAccountStatus } from "@/components/account-badge";
import { SectionLoadingSkeleton } from "@/components/loading-state";
import { PageHeader } from "@/components/page-header";
import { Alert, AlertAction, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { ButtonGroup } from "@/components/ui/button-group";
import {
  Empty,
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { FriendsTab } from "@/features/contacts/friends-tab";
import { useI18n } from "@/i18n/context";
import { formatNumber } from "@/i18n/formatters";
import {
  type ZaloContactDTO,
  type ZaloFriendRequestDTO,
  type ZaloGroupDTO,
  type ZaloGroupInviteDTO,
  zaloApi,
} from "@/lib/api-zalo";
import { fetchCached, getCached, invalidateCache, setCached } from "@/lib/swr-cache";
import { useSyncProgress, useWorkspace } from "@/lib/workspace-context";

const FindTab = React.lazy(() =>
  import("@/features/contacts/find-tab").then((m) => ({ default: m.FindTab })),
);
const GroupsTab = React.lazy(() =>
  import("@/features/contacts/groups-tab").then((m) => ({ default: m.GroupsTab })),
);
const RequestsTab = React.lazy(() =>
  import("@/features/contacts/requests-tab").then((m) => ({ default: m.RequestsTab })),
);
const FriendDetailDialog = React.lazy(() =>
  import("@/features/contacts/friend-detail-dialog").then((m) => ({
    default: m.FriendDetailDialog,
  })),
);
const InviteToGroupsDialog = React.lazy(() =>
  import("@/features/contacts/friend-detail-dialog").then((m) => ({
    default: m.InviteToGroupsDialog,
  })),
);

type ContactsTabId = "friends" | "requests" | "find" | "groups";

export default function ContactsView() {
  const {
    accounts,
    activeAccountId,
    setActiveAccountId,
    navigate,
    openInboxThread,
    subscribeEvents,
    startAccountSync,
  } = useWorkspace();
  const syncProgressByAccount = useSyncProgress();
  const { locale, t } = useI18n();

  const selectedAccount = React.useMemo(() => {
    if (accounts.length === 0) return null;
    if (activeAccountId) {
      const matched = accounts.find((acc) => acc.id === activeAccountId);
      if (matched) return matched;
    }
    return accounts.find((acc) => acc.status === "connected") ?? accounts[0] ?? null;
  }, [accounts, activeAccountId]);

  const selectedAccountId = selectedAccount?.id ?? null;

  const accountSelectItems = React.useMemo(
    () =>
      accounts.map((acc) => ({
        value: acc.id,
        label: acc.label,
      })),
    [accounts],
  );

  const [activeTab, setActiveTab] = React.useState<ContactsTabId>("friends");

  // Friends state
  const [friends, setFriends] = React.useState<ZaloContactDTO[]>([]);
  const [onlineIds, setOnlineIds] = React.useState<Set<string>>(new Set());
  const [closeIds, setCloseIds] = React.useState<Set<string>>(new Set());
  const [friendsLoading, setFriendsLoading] = React.useState(false);
  const [friendsError, setFriendsError] = React.useState<string | null>(null);

  // Requests state
  const [requests, setRequests] = React.useState<ZaloFriendRequestDTO[]>([]);
  const [requestsLoading, setRequestsLoading] = React.useState(false);
  const [requestsError, setRequestsError] = React.useState<string | null>(null);

  // Groups state
  const [groups, setGroups] = React.useState<ZaloGroupDTO[]>([]);
  const [invites, setInvites] = React.useState<ZaloGroupInviteDTO[]>([]);
  const [groupsLoading, setGroupsLoading] = React.useState(false);
  const [groupsError, setGroupsError] = React.useState<string | null>(null);

  // Sync & Dialogs
  const [refreshing, setRefreshing] = React.useState(false);
  const [detailTarget, setDetailTarget] = React.useState<ZaloContactDTO | null>(null);
  const [inviteTarget, setInviteTarget] = React.useState<ZaloContactDTO | null>(null);
  const loadedTabsRef = React.useRef<Set<string>>(new Set());
  const friendsReqIdRef = React.useRef(0);
  const requestsReqIdRef = React.useRef(0);
  const groupsReqIdRef = React.useRef(0);

  const activeAccountRef = React.useRef<string | null>(selectedAccountId);
  const errorGenericRef = React.useRef(t.common.errorGeneric);
  React.useLayoutEffect(() => {
    activeAccountRef.current = selectedAccountId;
    errorGenericRef.current = t.common.errorGeneric;
  });

  const accountSyncState = selectedAccountId ? syncProgressByAccount[selectedAccountId] : undefined;
  const syncing = Boolean(accountSyncState && !accountSyncState.done);

  const loadFriendsData = React.useCallback(
    async (forceRefresh = false) => {
      const accountId = activeAccountRef.current;
      if (!accountId) return;
      const reqId = ++friendsReqIdRef.current;
      const friendsKey = `contacts:${accountId}:friends`;
      const cachedFriends = getCached<ZaloContactDTO[]>(friendsKey);
      const cachedOnline = getCached<ZaloContactDTO[]>(`contacts:${accountId}:online`);
      const cachedClose = getCached<ZaloContactDTO[]>(`contacts:${accountId}:close`);
      if (cachedFriends && !forceRefresh) {
        setFriends(cachedFriends.data);
        setOnlineIds(
          new Set(
            cachedOnline
              ? cachedOnline.data.map((c) => c.user_id)
              : cachedFriends.data.filter((c) => c.is_online).map((c) => c.user_id),
          ),
        );
        setCloseIds(
          new Set(
            cachedClose
              ? cachedClose.data.map((c) => c.user_id)
              : cachedFriends.data.filter((c) => c.is_close_friend).map((c) => c.user_id),
          ),
        );
        setFriendsLoading(false);
      } else {
        setFriendsLoading(true);
      }
      setFriendsError(null);
      try {
        const [allRes, onlineRes, closeRes] = await Promise.allSettled([
          fetchCached(
            friendsKey,
            () =>
              zaloApi.contacts.listFriends(accountId, forceRefresh ? { refresh: true } : undefined),
            { ttlMs: 60_000, force: forceRefresh },
          ),
          fetchCached(
            `contacts:${accountId}:online`,
            () => zaloApi.contacts.listOnlineFriends(accountId),
            { ttlMs: 45_000, force: forceRefresh },
          ),
          fetchCached(
            `contacts:${accountId}:close`,
            () => zaloApi.contacts.listCloseFriends(accountId),
            { ttlMs: 60_000, force: forceRefresh },
          ),
        ]);
        if (activeAccountRef.current !== accountId || friendsReqIdRef.current !== reqId) return;

        if (allRes.status === "rejected") {
          throw allRes.reason;
        }
        setFriends(allRes.value);
        setOnlineIds(
          new Set(
            onlineRes.status === "fulfilled"
              ? onlineRes.value.map((c) => c.user_id)
              : allRes.value.filter((c) => c.is_online).map((c) => c.user_id),
          ),
        );
        setCloseIds(
          new Set(
            closeRes.status === "fulfilled"
              ? closeRes.value.map((c) => c.user_id)
              : allRes.value.filter((c) => c.is_close_friend).map((c) => c.user_id),
          ),
        );
      } catch (err) {
        if (activeAccountRef.current !== accountId || friendsReqIdRef.current !== reqId) return;
        setFriendsError(err instanceof Error ? err.message : errorGenericRef.current);
      } finally {
        if (activeAccountRef.current === accountId && friendsReqIdRef.current === reqId) {
          setFriendsLoading(false);
        }
      }
    },
    [],
  );

  const loadRequestsData = React.useCallback(
    async (forceRefresh = false) => {
      const accountId = activeAccountRef.current;
      if (!accountId) return;
      const reqId = ++requestsReqIdRef.current;
      const reqKey = `contacts:${accountId}:requests`;
      const cached = getCached<ZaloFriendRequestDTO[]>(reqKey);
      if (cached && !forceRefresh) {
        setRequests(cached.data);
        setRequestsLoading(false);
      } else {
        setRequestsLoading(true);
      }
      setRequestsError(null);
      try {
        const list = await fetchCached(reqKey, () => zaloApi.contacts.listRequests(accountId), {
          ttlMs: 60_000,
          force: forceRefresh,
        });
        if (activeAccountRef.current !== accountId || requestsReqIdRef.current !== reqId) return;
        setRequests(list);
      } catch (err) {
        if (activeAccountRef.current !== accountId || requestsReqIdRef.current !== reqId) return;
        setRequestsError(err instanceof Error ? err.message : errorGenericRef.current);
      } finally {
        if (activeAccountRef.current === accountId && requestsReqIdRef.current === reqId) {
          setRequestsLoading(false);
        }
      }
    },
    [],
  );

  const loadGroupsData = React.useCallback(
    async (forceRefresh = false) => {
      const accountId = activeAccountRef.current;
      if (!accountId) return;
      const reqId = ++groupsReqIdRef.current;
      const groupsKey = `groups:${accountId}:list`;
      const invitesKey = `groups:${accountId}:invites`;
      const cachedGroups = getCached<ZaloGroupDTO[]>(groupsKey);
      const cachedInvites = getCached<ZaloGroupInviteDTO[]>(invitesKey);
      if (cachedGroups && !forceRefresh) {
        setGroups(cachedGroups.data);
        if (cachedInvites) setInvites(cachedInvites.data);
        setGroupsLoading(false);
      } else {
        setGroupsLoading(true);
      }
      setGroupsError(null);
      try {
        const [groupsRes, invitesRes] = await Promise.allSettled([
          fetchCached(
            groupsKey,
            () => zaloApi.groups.list(accountId, forceRefresh ? { refresh: true } : undefined),
            { ttlMs: 60_000, force: forceRefresh },
          ),
          fetchCached(invitesKey, () => zaloApi.groups.listInvites(accountId), {
            ttlMs: 60_000,
            force: forceRefresh,
          }),
        ]);
        if (activeAccountRef.current !== accountId || groupsReqIdRef.current !== reqId) return;
        if (groupsRes.status === "rejected") {
          throw groupsRes.reason;
        }
        setGroups(groupsRes.value);
        if (invitesRes.status === "fulfilled") {
          setInvites(invitesRes.value);
        } else {
          setInvites([]);
          const err = invitesRes.reason;
          setGroupsError(err instanceof Error ? err.message : errorGenericRef.current);
        }
      } catch (err) {
        if (activeAccountRef.current !== accountId || groupsReqIdRef.current !== reqId) return;
        setGroupsError(err instanceof Error ? err.message : errorGenericRef.current);
      } finally {
        if (activeAccountRef.current === accountId && groupsReqIdRef.current === reqId) {
          setGroupsLoading(false);
        }
      }
    },
    [],
  );

  const loadAllForAccount = React.useCallback(
    async (forceRefresh = false) => {
      if (!activeAccountRef.current) return;
      loadedTabsRef.current.add("friends");
      loadedTabsRef.current.add("requests");
      loadedTabsRef.current.add("groups");
      setRefreshing(true);
      try {
        await Promise.all([
          loadFriendsData(forceRefresh),
          loadRequestsData(forceRefresh),
          loadGroupsData(forceRefresh),
        ]);
      } finally {
        setRefreshing(false);
      }
    },
    [loadFriendsData, loadRequestsData, loadGroupsData],
  );

  // Hydrate immediately from cache on account switch and fetch active tab first (lazy-load other tabs).
  React.useEffect(() => {
    friendsReqIdRef.current += 1;
    requestsReqIdRef.current += 1;
    groupsReqIdRef.current += 1;

    setDetailTarget(null);
    setInviteTarget(null);
    setFriendsLoading(false);
    setRequestsLoading(false);
    setGroupsLoading(false);
    setFriendsError(null);
    setRequestsError(null);
    setGroupsError(null);
    loadedTabsRef.current.clear();

    if (!selectedAccountId) {
      setFriends([]);
      setOnlineIds(new Set());
      setCloseIds(new Set());
      setRequests([]);
      setGroups([]);
      setInvites([]);
      return () => {
        friendsReqIdRef.current += 1;
        requestsReqIdRef.current += 1;
        groupsReqIdRef.current += 1;
      };
    }

    const cachedFriends = getCached<ZaloContactDTO[]>(`contacts:${selectedAccountId}:friends`)?.data;
    const cachedRequests = getCached<ZaloFriendRequestDTO[]>(
      `contacts:${selectedAccountId}:requests`,
    )?.data;
    const cachedGroups = getCached<ZaloGroupDTO[]>(`groups:${selectedAccountId}:list`)?.data;
    const cachedInvites = getCached<ZaloGroupInviteDTO[]>(
      `groups:${selectedAccountId}:invites`,
    )?.data;

    setFriends(cachedFriends ?? []);
    setOnlineIds(
      new Set((cachedFriends ?? []).filter((c) => c.is_online).map((c) => c.user_id)),
    );
    setCloseIds(
      new Set((cachedFriends ?? []).filter((c) => c.is_close_friend).map((c) => c.user_id)),
    );
    setRequests(cachedRequests ?? []);
    setGroups(cachedGroups ?? []);
    setInvites(cachedInvites ?? []);

    loadedTabsRef.current.add("friends");
    void loadFriendsData();
    // Warm DB-first groups count quietly without blocking Friends paint.
    loadedTabsRef.current.add("groups");
    void loadGroupsData();

    return () => {
      friendsReqIdRef.current += 1;
      requestsReqIdRef.current += 1;
      groupsReqIdRef.current += 1;
    };
  }, [selectedAccountId, loadFriendsData, loadGroupsData]);

  // Lazy-load Requests tab only when user visits it.
  React.useEffect(() => {
    if (!selectedAccountId) return;
    if (activeTab === "requests" && !loadedTabsRef.current.has("requests")) {
      loadedTabsRef.current.add("requests");
      void loadRequestsData();
    }
  }, [activeTab, selectedAccountId, loadRequestsData]);

  React.useEffect(() => {
    return subscribeEvents((event) => {
      const currentId = activeAccountRef.current;
      if (!currentId) return;
      if (event.account_id && event.account_id !== currentId) return;

      if (event.type === "zalo.friend_event") {
        const subType = typeof event.payload.sub_type === "string" ? event.payload.sub_type : "";
        const targetUid =
          typeof event.payload.target_uid === "string" && event.payload.target_uid
            ? event.payload.target_uid
            : typeof event.payload.thread_id === "string"
              ? event.payload.thread_id
              : "";
        const payloadContact =
          event.payload.contact && typeof event.payload.contact === "object"
            ? (event.payload.contact as ZaloContactDTO)
            : null;
        const friendsKey = `contacts:${currentId}:friends`;

        if (payloadContact && payloadContact.user_id) {
          React.startTransition(() => {
            setFriends((prev) => {
              const exists = prev.some((c) => c.user_id === payloadContact.user_id);
              const next = exists
                ? prev.map((c) => (c.user_id === payloadContact.user_id ? payloadContact : c))
                : [payloadContact, ...prev];
              setCached(friendsKey, next, 60_000);
              return next;
            });
          });
          return;
        }
        if (subType === "remove" && targetUid) {
          React.startTransition(() => {
            setFriends((prev) => {
              const next = prev.filter((c) => c.user_id !== targetUid);
              setCached(friendsKey, next, 60_000);
              return next;
            });
          });
          return;
        }
        if ((subType === "block" || subType === "unblock") && targetUid) {
          const isBlocked = subType === "block";
          React.startTransition(() => {
            setFriends((prev) => {
              const next = prev.map((c) =>
                c.user_id === targetUid ? { ...c, is_blocked: isBlocked } : c,
              );
              setCached(friendsKey, next, 60_000);
              return next;
            });
          });
          return;
        }
        if (subType === "alias" && targetUid && typeof event.payload.alias === "string") {
          const nextAlias = event.payload.alias;
          React.startTransition(() => {
            setFriends((prev) => {
              const next = prev.map((c) =>
                c.user_id === targetUid ? { ...c, alias: nextAlias } : c,
              );
              setCached(friendsKey, next, 60_000);
              return next;
            });
          });
          return;
        }

        invalidateCache(`contacts:${currentId}:`);
        void loadFriendsData(true);
        if (loadedTabsRef.current.has("requests")) {
          void loadRequestsData(true);
        }
      } else if (event.type === "zalo.group_event") {
        const subType = typeof event.payload.sub_type === "string" ? event.payload.sub_type : "";
        const groupId = typeof event.payload.thread_id === "string" ? event.payload.thread_id : "";
        const payloadGroup =
          event.payload.group && typeof event.payload.group === "object"
            ? (event.payload.group as ZaloGroupDTO)
            : null;
        const groupsKey = `groups:${currentId}:list`;

        if (payloadGroup && payloadGroup.group_id) {
          React.startTransition(() => {
            setGroups((prev) => {
              const exists = prev.some((g) => g.group_id === payloadGroup.group_id);
              const next = exists
                ? prev.map((g) => (g.group_id === payloadGroup.group_id ? payloadGroup : g))
                : [payloadGroup, ...prev];
              setCached(groupsKey, next, 60_000);
              return next;
            });
          });
          return;
        }
        if ((subType === "disperse" || subType === "leave" || subType === "kicked") && groupId) {
          React.startTransition(() => {
            setGroups((prev) => {
              const next = prev.filter((g) => g.group_id !== groupId);
              setCached(groupsKey, next, 60_000);
              return next;
            });
          });
          return;
        }
        if (subType === "update" && groupId && typeof event.payload.name === "string") {
          const nextName = event.payload.name;
          React.startTransition(() => {
            setGroups((prev) => {
              const next = prev.map((g) =>
                g.group_id === groupId ? { ...g, name: nextName } : g,
              );
              setCached(groupsKey, next, 60_000);
              return next;
            });
          });
          return;
        }

        invalidateCache(`groups:${currentId}:`);
        void loadGroupsData(true);
      } else if (
        (event.type === "zalo.sync_progress" && event.payload.done === true) ||
        event.type === "system.resync_required"
      ) {
        invalidateCache(`contacts:${currentId}:`);
        invalidateCache(`groups:${currentId}:`);
        void loadFriendsData(true);
        void loadGroupsData(true);
        if (loadedTabsRef.current.has("requests")) {
          void loadRequestsData(true);
        }
      }
    });
  }, [subscribeEvents, loadFriendsData, loadRequestsData, loadGroupsData]);

  const handleSync = async () => {
    if (!selectedAccount || syncing) return;
    await startAccountSync([selectedAccount.id], "sync");
  };

  const handleOpenInbox = React.useCallback(
    (threadId?: string) => {
      if (!selectedAccount) return;
      if (threadId) {
        openInboxThread(selectedAccount.id, threadId);
        return;
      }
      setActiveAccountId(selectedAccount.id);
      navigate("inbox");
    },
    [selectedAccount, openInboxThread, setActiveAccountId, navigate],
  );

  const receivedCount = React.useMemo(
    () => requests.filter((r) => r.direction === "received").length,
    [requests],
  );

  return (
    <div className="flex w-full min-w-0 flex-col gap-6">
      <PageHeader
        eyebrow={t.contacts.eyebrow}
        title={t.contacts.title}
        subtitle={t.contacts.subtitle}
        actions={
          selectedAccount ? (
            <>
              <Select
                items={accountSelectItems}
                value={selectedAccount.id}
                onValueChange={(nextId) => {
                  if (nextId) setActiveAccountId(nextId);
                }}
              >
                <SelectTrigger
                  aria-label={t.nav.accountSwitcherLabel}
                  size="sm"
                  className="min-w-44"
                >
                  <SelectValue>
                    {() => (
                      <>
                        <AccountColorDot colorTag={selectedAccount.color_tag} />
                        <span className="truncate">{selectedAccount.label}</span>
                      </>
                    )}
                  </SelectValue>
                </SelectTrigger>
                <SelectContent align="end" alignItemWithTrigger={false}>
                  <SelectGroup>
                    {accounts.map((acc) => (
                      <SelectItem key={acc.id} value={acc.id}>
                        <AccountColorDot colorTag={acc.color_tag} />
                        <span className="truncate">{acc.label}</span>
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>

              <ButtonGroup>
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  disabled={refreshing}
                  onClick={() => void loadAllForAccount(true)}
                >
                  {refreshing ? (
                    <Spinner data-icon="inline-start" />
                  ) : (
                    <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
                  )}
                  <span>{t.common.refresh}</span>
                </Button>

                <Button
                  type="button"
                  variant="brand"
                  size="sm"
                  disabled={selectedAccount.status !== "connected" || syncing}
                  onClick={() => void handleSync()}
                >
                  {syncing ? (
                    <Spinner data-icon="inline-start" />
                  ) : (
                    <CloudDownloadIcon data-icon="inline-start" aria-hidden="true" />
                  )}
                  <span>
                    {accountSyncState && !accountSyncState.done
                      ? (t.scopes.syncPhases[
                          accountSyncState.phase as keyof typeof t.scopes.syncPhases
                        ] ?? t.scopes.syncingLabel)
                      : t.connections.syncNow}
                  </span>
                </Button>
              </ButtonGroup>
            </>
          ) : undefined
        }
      />

      {!selectedAccount ? (
        <Empty>
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <ContactRoundIcon aria-hidden="true" />
            </EmptyMedia>
            <EmptyTitle>{t.connections.noAccountsTitle}</EmptyTitle>
            <EmptyDescription>{t.connections.noAccountsDescription}</EmptyDescription>
          </EmptyHeader>
          <EmptyContent>
            <Button type="button" variant="brand" onClick={() => navigate("connections")}>
              <PlugIcon data-icon="inline-start" aria-hidden="true" />
              <span>{t.nav.manageConnections}</span>
            </Button>
          </EmptyContent>
        </Empty>
      ) : (
        <>
          {selectedAccount.status !== "connected" ? (
            <Alert
              variant={
                isAttentionAccountStatus(selectedAccount.status) ? "destructive" : "default"
              }
            >
              <TriangleAlertIcon aria-hidden="true" />
              <AlertTitle>{selectedAccount.label}</AlertTitle>
              <AlertDescription>{t.connections.statusLabels[selectedAccount.status]}</AlertDescription>
              <AlertAction>
                <Button
                  type="button"
                  variant="outline"
                  size="xs"
                  onClick={() => navigate("connections")}
                >
                  {t.nav.manageConnections}
                </Button>
              </AlertAction>
            </Alert>
          ) : null}

          <Tabs
            value={activeTab}
            onValueChange={(val) => {
              if (
                val === "friends" ||
                val === "requests" ||
                val === "find" ||
                val === "groups"
              ) {
                setActiveTab(val);
              }
            }}
          >
            <TabsList>
              <TabsTrigger value="friends">
                <ContactRoundIcon data-icon="inline-start" aria-hidden="true" />
                <span>{t.contacts.friendsTab}</span>
                {friends.length > 0 ? (
                  <Badge variant="secondary" className="tabular-nums">
                    {formatNumber(friends.length, locale)}
                  </Badge>
                ) : null}
              </TabsTrigger>
              <TabsTrigger value="requests">
                <UserPlusIcon data-icon="inline-start" aria-hidden="true" />
                <span>{t.contacts.requestsTab}</span>
                {receivedCount > 0 ? (
                  <Badge variant="secondary" className="tabular-nums">
                    {formatNumber(receivedCount, locale)}
                  </Badge>
                ) : null}
              </TabsTrigger>
              <TabsTrigger value="find">
                <SearchIcon data-icon="inline-start" aria-hidden="true" />
                <span>{t.contacts.findTab}</span>
              </TabsTrigger>
              <TabsTrigger value="groups">
                <UsersIcon data-icon="inline-start" aria-hidden="true" />
                <span>{t.contacts.groupsTab}</span>
                {groups.length > 0 ? (
                  <Badge variant="secondary" className="tabular-nums">
                    {formatNumber(groups.length, locale)}
                  </Badge>
                ) : null}
              </TabsTrigger>
            </TabsList>

            <TabsContent value="friends" className="pt-4">
              <FriendsTab
                accountId={selectedAccount.id}
                friends={friends}
                onlineIds={onlineIds}
                closeIds={closeIds}
                loading={friendsLoading}
                loadError={friendsError}
                onReload={() => loadFriendsData(true)}
                onOpenChat={(c) => handleOpenInbox(c.user_id)}
                onViewProfile={(c) => setDetailTarget(c)}
                onInviteToGroups={(c) => setInviteTarget(c)}
              />
            </TabsContent>

            <TabsContent value="requests" className="pt-4">
              {activeTab === "requests" ? (
                <React.Suspense fallback={<SectionLoadingSkeleton variant="grid" rows={4} />}>
                  <RequestsTab
                    accountId={selectedAccount.id}
                    requests={requests}
                    loading={requestsLoading}
                    loadError={requestsError}
                    onReload={async () => {
                      await Promise.all([loadRequestsData(true), loadFriendsData(true)]);
                    }}
                  />
                </React.Suspense>
              ) : null}
            </TabsContent>

            <TabsContent value="find" className="pt-4">
              {activeTab === "find" ? (
                <React.Suspense fallback={<SectionLoadingSkeleton variant="grid" rows={2} />}>
                  <FindTab
                    account={selectedAccount}
                    onOpenChat={(c) => handleOpenInbox(c.user_id)}
                    onRequestSent={() => loadRequestsData(true)}
                  />
                </React.Suspense>
              ) : null}
            </TabsContent>

            <TabsContent value="groups" className="pt-4">
              {activeTab === "groups" ? (
                <React.Suspense fallback={<SectionLoadingSkeleton variant="grid" rows={4} />}>
                  <GroupsTab
                    accountId={selectedAccount.id}
                    groups={groups}
                    invites={invites}
                    friends={friends}
                    loading={groupsLoading}
                    loadError={groupsError}
                    onReload={() => loadGroupsData(true)}
                    onOpenGroupChat={(g) => handleOpenInbox(g.group_id)}
                  />
                </React.Suspense>
              ) : null}
            </TabsContent>
          </Tabs>

          <React.Suspense fallback={null}>
            {detailTarget !== null ? (
              <FriendDetailDialog
                accountId={selectedAccount.id}
                contact={detailTarget}
                onOpenChange={(open) => {
                  if (!open) setDetailTarget(null);
                }}
                onOpenChat={(c) => handleOpenInbox(c.user_id)}
                onOpenInviteToGroups={(c) => setInviteTarget(c)}
                onContactChanged={() => loadFriendsData(true)}
              />
            ) : null}

            {inviteTarget !== null ? (
              <InviteToGroupsDialog
                accountId={selectedAccount.id}
                contact={inviteTarget}
                initialGroups={groups}
                onOpenChange={(open) => {
                  if (!open) setInviteTarget(null);
                }}
              />
            ) : null}
          </React.Suspense>
        </>
      )}
    </div>
  );
}
