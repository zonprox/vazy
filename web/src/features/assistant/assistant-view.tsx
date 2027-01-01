import * as React from "react";
import {
  BookOpenIcon,
  BotIcon,
  CopyIcon,
  FileTextIcon,
  MessageSquareIcon,
  PlusIcon,
  RefreshCwIcon,
  RotateCcwIcon,
  SearchIcon,
  SendIcon,
  SparklesIcon,
  TrashIcon,
  UploadIcon,
  WrenchIcon,
} from "lucide-react";
import { AccountColorDot, AccountInlineIndicator } from "@/components/account-badge";
import { ConfirmAlertDialog } from "@/components/confirm-alert-dialog";
import { CopyButton, useCopyToClipboard } from "@/components/copy-button";
import { FormattedTimestamp } from "@/components/copyable-table-row";
import { FileInput } from "@/components/file-input";
import { FormattedMessageContent } from "@/components/formatted-message-content";
import { ListPagination } from "@/components/list-pagination";
import { LoadErrorAlert } from "@/components/load-error-alert";
import { SectionLoadingSkeleton } from "@/components/loading-state";
import { PageHeader } from "@/components/page-header";
import {
  ResponsiveDialog,
  ResponsiveDialogBody,
  ResponsiveDialogContent,
  ResponsiveDialogDescription,
  ResponsiveDialogFooter,
  ResponsiveDialogHeader,
  ResponsiveDialogTitle,
} from "@/components/responsive-dialog";
import { SearchInput } from "@/components/search-input";
import { Avatar, AvatarFallback } from "@/components/ui/avatar";
import { Badge } from "@/components/ui/badge";
import { Bubble, BubbleContent } from "@/components/ui/bubble";
import { Button } from "@/components/ui/button";
import { ButtonGroup } from "@/components/ui/button-group";
import {
  Card,
  CardAction,
  CardContent,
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
  Empty,
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import { Field, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupTextarea,
} from "@/components/ui/input-group";
import { Kbd, KbdGroup } from "@/components/ui/kbd";
import { Marker, MarkerContent } from "@/components/ui/marker";
import {
  Message,
  MessageAvatar,
  MessageContent,
  MessageFooter,
  MessageHeader,
} from "@/components/ui/message";
import {
  MessageScroller,
  MessageScrollerButton,
  MessageScrollerContent,
  MessageScrollerItem,
  MessageScrollerProvider,
  MessageScrollerViewport,
} from "@/components/ui/message-scroller";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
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
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Textarea } from "@/components/ui/textarea";
import { toast } from "@/components/ui/toast";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import {
  Trace,
  TraceCollapsible,
  TraceCollapsibleContent,
  TraceCollapsibleTrigger,
  TraceIcon,
  TraceLine,
  TraceTitle,
} from "@/components/ui/trace";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import { useMenuDialogFocusHandoff } from "@/hooks/use-menu-dialog-focus-handoff";
import { interpolate, useI18n } from "@/i18n/context";
import {
  formatDate,
  formatNumber,
  getLocalDayKey,
} from "@/i18n/formatters";
import { api, type KBDocumentDTO } from "@/lib/api";
import { matchesSearchQuery } from "@/lib/search-normalize";
import { SUBMIT_SHORTCUT_KEYS } from "@/lib/shortcuts";
import { getCached, invalidateCache, setCached } from "@/lib/swr-cache";
import { usePageShell, useWorkspace } from "@/lib/workspace-context";

const KB_PAGE_SIZE = 20;
const GLOBAL_SCOPE_VALUE = "__global";

interface ChatTurn {
  id: string;
  role: "user" | "assistant" | "context_switch";
  text: string;
  createdAt: number;
  traces?: string[];
}

export default function AssistantView() {
  const { accounts, activeAccountId, subscribeEvents } = useWorkspace();
  const { locale, t } = useI18n();
  const { copy } = useCopyToClipboard();
  const { onCompositionEnd, isImeComposing, blockImeEnter } = useImeEnterGuard();

  const [activeTab, setActiveTab] = React.useState<"chat" | "kb">("chat");
  const [turns, setTurns] = React.useState<ChatTurn[]>([]);
  const [prompt, setPrompt] = React.useState("");
  const [asking, setAsking] = React.useState(false);

  const [docs, setDocs] = React.useState<KBDocumentDTO[]>(
    () => getCached<KBDocumentDTO[]>("kb:list")?.data ?? [],
  );
  const [kbQuery, setKbQuery] = React.useState("");
  const deferredKbQuery = React.useDeferredValue(kbQuery);
  const [kbPage, setKbPage] = React.useState(1);
  const [initialLoadingDocs, setInitialLoadingDocs] = React.useState(
    () => getCached<KBDocumentDTO[]>("kb:list") === null,
  );
  const [refreshingDocs, setRefreshingDocs] = React.useState(false);
  const [docsError, setDocsError] = React.useState<string | null>(null);
  const [noteOpen, setNoteOpen] = React.useState(false);
  const [noteTitle, setNoteTitle] = React.useState("");
  const [noteScope, setNoteScope] = React.useState<string>(GLOBAL_SCOPE_VALUE);
  const [noteContent, setNoteContent] = React.useState("");
  const [noteErrors, setNoteErrors] = React.useState<{ title?: string; content?: string }>({});
  const [noteTouched, setNoteTouched] = React.useState<{ title: boolean; content: boolean }>({
    title: false,
    content: false,
  });
  const [savingNote, setSavingNote] = React.useState(false);
  const [uploading, setUploading] = React.useState(false);
  const [deleteId, setDeleteId] = React.useState<string | null>(null);
  const [deleting, setDeleting] = React.useState(false);
  const fileInputRef = React.useRef<HTMLInputElement | null>(null);
  const noteTitleRef = React.useRef<HTMLInputElement | null>(null);
  const noteContentRef = React.useRef<HTMLTextAreaElement | null>(null);
  const docsReqIdRef = React.useRef(0);
  const { runDialogAction, menuFinalFocus } = useMenuDialogFocusHandoff();
  const pendingUserTurnRef = React.useRef<{ id: string; text: string } | null>(null);
  const chatAbortRef = React.useRef<AbortController | null>(null);
  const errorGenericRef = React.useRef(t.common.errorGeneric);
  const chatReqRef = React.useRef<{ seq: number; accountId: string | null }>({
    seq: 0,
    accountId: activeAccountId,
  });

  React.useLayoutEffect(() => {
    errorGenericRef.current = t.common.errorGeneric;
  }, [t.common.errorGeneric]);

  const accountMap = React.useMemo(
    () => new Map(accounts.map((a) => [a.id, a])),
    [accounts],
  );
  const showAccountIndicator = accounts.length > 1 && activeAccountId === null;

  React.useEffect(() => {
    return () => {
      chatAbortRef.current?.abort();
      chatAbortRef.current = null;
    };
  }, []);

  React.useEffect(() => {
    if (chatReqRef.current.accountId !== activeAccountId) {
      chatAbortRef.current?.abort();
      chatAbortRef.current = null;
      chatReqRef.current = {
        seq: chatReqRef.current.seq + 1,
        accountId: activeAccountId,
      };
      const pendingTurn = pendingUserTurnRef.current;
      pendingUserTurnRef.current = null;
      setAsking(false);
      if (pendingTurn) {
        setPrompt((cur) => (cur.trim() ? cur : pendingTurn.text));
      }
      setTurns((prev) => {
        const cleaned = pendingTurn ? prev.filter((turn) => turn.id !== pendingTurn.id) : prev;
        if (cleaned.length === 0) return [];
        const label = activeAccountId
          ? (accountMap.get(activeAccountId)?.label ?? activeAccountId)
          : t.common.allAccounts;
        const marker: ChatTurn = {
          id: `ctx-${Date.now()}-${activeAccountId ?? "all"}`,
          role: "context_switch",
          text: interpolate(t.assistant.contextSwitchedMarker, { account: label }),
          createdAt: Math.floor(Date.now() / 1000),
        };
        if (cleaned[cleaned.length - 1]?.role === "context_switch") {
          return [...cleaned.slice(0, -1), marker];
        }
        return [...cleaned, marker];
      });
    }
  }, [activeAccountId, accountMap, t.assistant.contextSwitchedMarker, t.common.allAccounts]);

  const resetNoteDraft = React.useCallback(() => {
    setNoteTitle("");
    setNoteContent("");
    setNoteErrors({});
    setNoteTouched({ title: false, content: false });
    setNoteScope(activeAccountId ?? GLOBAL_SCOPE_VALUE);
  }, [activeAccountId]);

  const openNoteDialog = () => {
    resetNoteDraft();
    setNoteOpen(true);
  };

  const handleClearChat = () => {
    chatAbortRef.current?.abort();
    chatAbortRef.current = null;
    chatReqRef.current = {
      seq: chatReqRef.current.seq + 1,
      accountId: activeAccountId,
    };
    pendingUserTurnRef.current = null;
    setAsking(false);
    setTurns([]);
  };

  const loadDocs = React.useCallback(
    async (opts?: { force?: boolean; silent?: boolean }) => {
      const reqId = ++docsReqIdRef.current;
      const cached = !opts?.force ? getCached<KBDocumentDTO[]>("kb:list") : null;
      if (opts?.force) {
        invalidateCache("kb:");
        setRefreshingDocs(true);
      } else if (!opts?.silent) {
        if (cached) {
          setDocs(cached.data);
          setInitialLoadingDocs(false);
        } else {
          setInitialLoadingDocs(true);
        }
      }
      setDocsError(null);
      try {
        const list = await api.kb.list();
        if (docsReqIdRef.current !== reqId) return;
        setCached("kb:list", list, 60_000);
        setDocs(list);
      } catch (err) {
        if (docsReqIdRef.current !== reqId) return;
        setDocsError(err instanceof Error ? err.message : errorGenericRef.current);
      } finally {
        if (docsReqIdRef.current === reqId) {
          setInitialLoadingDocs(false);
          setRefreshingDocs(false);
        }
      }
    },
    [],
  );

  React.useEffect(() => {
    void loadDocs();
  }, [loadDocs]);

  React.useEffect(() => {
    return subscribeEvents((event) => {
      if (event.type === "system.resync_required") {
        invalidateCache("kb:");
        void loadDocs({ silent: true });
      }
    });
  }, [subscribeEvents, loadDocs]);

  const sendPrompt = async (rawPrompt: string) => {
    const q = rawPrompt.trim();
    if (!q || asking) return;
    const reqId = chatReqRef.current.seq + 1;
    const reqAccountId = activeAccountId;
    chatReqRef.current = { seq: reqId, accountId: reqAccountId };

    const controller = new AbortController();
    chatAbortRef.current?.abort();
    chatAbortRef.current = controller;

    const nowSec = Math.floor(Date.now() / 1000);
    const userTurnId = `u-${reqId}-${Date.now()}`;
    const userTurn: ChatTurn = { id: userTurnId, role: "user", text: q, createdAt: nowSec };
    pendingUserTurnRef.current = { id: userTurnId, text: q };
    setTurns((prev) => [...prev, userTurn]);
    setPrompt("");
    setAsking(true);
    try {
      const res = await api.assistant.chat(
        {
          ...(reqAccountId ? { account_id: reqAccountId } : {}),
          prompt: q,
        },
        { signal: controller.signal },
      );
      if (chatReqRef.current.seq !== reqId || chatReqRef.current.accountId !== reqAccountId) {
        return;
      }
      pendingUserTurnRef.current = null;
      setTurns((prev) => [
        ...prev,
        {
          id: `a-${reqId}-${Date.now()}`,
          role: "assistant",
          text: res.reply,
          createdAt: Math.floor(Date.now() / 1000),
          traces: res.tool_traces,
        },
      ]);
    } catch (err) {
      if (
        controller.signal.aborted ||
        chatReqRef.current.seq !== reqId ||
        chatReqRef.current.accountId !== reqAccountId
      ) {
        return;
      }
      pendingUserTurnRef.current = null;
      setTurns((prev) => prev.filter((turn) => turn.id !== userTurnId));
      setPrompt((cur) => (cur.trim() ? cur : q));
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      if (chatAbortRef.current === controller) {
        chatAbortRef.current = null;
      }
      if (chatReqRef.current.seq === reqId && chatReqRef.current.accountId === reqAccountId) {
        setAsking(false);
      }
    }
  };

  const handleUpload = async (files: FileList) => {
    const file = files[0];
    if (!file) return;
    setUploading(true);
    try {
      const fd = new FormData();
      fd.set("file", file);
      fd.set("title", file.name);
      if (activeAccountId) {
        fd.set("account_id", activeAccountId);
      }
      await api.kb.uploadFile(fd);
      invalidateCache("kb:");
      toast.add({ title: t.assistant.kbUploadedToast, type: "success" });
      await loadDocs({ silent: true });
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setUploading(false);
    }
  };

  const handleCreateNote = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    setNoteTouched({ title: true, content: true });
    const nextErrors: { title?: string; content?: string } = {};
    if (!noteTitle.trim()) nextErrors.title = t.common.fieldRequired;
    if (!noteContent.trim()) nextErrors.content = t.common.fieldRequired;
    if (Object.keys(nextErrors).length > 0) {
      setNoteErrors(nextErrors);
      if (nextErrors.title) noteTitleRef.current?.focus();
      else if (nextErrors.content) noteContentRef.current?.focus();
      return;
    }
    setNoteErrors({});
    setSavingNote(true);
    try {
      await api.kb.createNote({
        title: noteTitle.trim(),
        account_id: noteScope === GLOBAL_SCOPE_VALUE ? null : noteScope,
        content_text: noteContent.trim(),
      });
      invalidateCache("kb:");
      setNoteOpen(false);
      resetNoteDraft();
      toast.add({ title: t.assistant.kbNoteSavedToast, type: "success" });
      await loadDocs({ silent: true });
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setSavingNote(false);
    }
  };

  const confirmDelete = async () => {
    if (!deleteId || deleting) return;
    setDeleting(true);
    try {
      await api.kb.remove(deleteId);
      invalidateCache("kb:");
      setDocs((prev) => prev.filter((d) => d.id !== deleteId));
      toast.add({ title: t.assistant.kbDeletedToast, type: "success" });
      setDeleteId(null);
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setDeleting(false);
    }
  };

  const scopeItems = React.useMemo(
    () => [
      { value: GLOBAL_SCOPE_VALUE, label: t.assistant.kbGlobalScope },
      ...accounts.map((a) => ({ value: a.id, label: a.label })),
    ],
    [accounts, t.assistant.kbGlobalScope],
  );

  const scopedDocs = React.useMemo(() => {
    if (!activeAccountId) return docs;
    return docs.filter((doc) => !doc.account_id || doc.account_id === activeAccountId);
  }, [docs, activeAccountId]);

  const filteredDocs = React.useMemo(() => {
    return scopedDocs.filter((doc) => {
      const scopeLabel = doc.account_id
        ? (accountMap.get(doc.account_id)?.label ?? doc.account_id)
        : t.assistant.kbGlobalScope;
      return matchesSearchQuery(
        deferredKbQuery,
        doc.title,
        scopeLabel,
        t.assistant.kbSourceTypes[doc.source_type],
      );
    });
  }, [scopedDocs, deferredKbQuery, accountMap, t.assistant.kbGlobalScope, t.assistant.kbSourceTypes]);

  React.useEffect(() => {
    setKbPage(1);
  }, [deferredKbQuery, activeAccountId]);

  const totalKbPages = Math.max(1, Math.ceil(filteredDocs.length / KB_PAGE_SIZE));
  const safeKbPage = Math.min(kbPage, totalKbPages);

  React.useEffect(() => {
    if (kbPage > totalKbPages) setKbPage(totalKbPages);
  }, [kbPage, totalKbPages]);

  const paginatedDocs = React.useMemo(() => {
    const start = (safeKbPage - 1) * KB_PAGE_SIZE;
    return filteredDocs.slice(start, start + KB_PAGE_SIZE);
  }, [filteredDocs, safeKbPage]);

  const starterSuggestions = React.useMemo(
    () => [
      t.assistant.suggestions.summarizeTasks,
      t.assistant.suggestions.checkOverdue,
      t.assistant.suggestions.reviewHighlights,
    ],
    [t.assistant.suggestions],
  );

  usePageShell({
    route: "assistant",
    subBreadcrumb: activeTab === "chat" ? t.assistant.chatTab : t.assistant.kbTab,
    viewportLocked: activeTab === "chat",
  });

  return (
    <div className="flex min-h-0 w-full min-w-0 flex-1 flex-col gap-6">
      <PageHeader
        eyebrow={t.assistant.eyebrow}
        title={t.assistant.title}
        subtitle={t.assistant.subtitle}
      />

      <Tabs
        value={activeTab}
        className="min-h-0 flex-1"
        onValueChange={(val) => setActiveTab(val)}
      >
        <div className="flex flex-wrap items-center justify-between gap-3">
          <TabsList>
            <TabsTrigger value="chat">
              <MessageSquareIcon data-icon="inline-start" aria-hidden="true" />
              <span>{t.assistant.chatTab}</span>
            </TabsTrigger>
            <TabsTrigger value="kb">
              <BookOpenIcon data-icon="inline-start" aria-hidden="true" />
              <span>{t.assistant.kbTab}</span>
              {scopedDocs.length > 0 ? (
                <Badge variant="secondary" className="tabular-nums">
                  {formatNumber(scopedDocs.length, locale)}
                </Badge>
              ) : null}
            </TabsTrigger>
          </TabsList>

          {activeTab === "kb" ? (
            <div className="flex flex-wrap items-center gap-2">
              {showAccountIndicator ? (
                <Badge variant="secondary">{t.assistant.kbGlobalScope}</Badge>
              ) : null}
              <FileInput
                ref={fileInputRef}
                accept=".txt,.md,.csv,.json,.pdf,.docx"
                onFilesChange={(files) => void handleUpload(files)}
              />
              <ButtonGroup>
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  disabled={initialLoadingDocs || refreshingDocs}
                  onClick={() => void loadDocs({ force: true })}
                >
                  {refreshingDocs ? (
                    <Spinner data-icon="inline-start" />
                  ) : (
                    <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
                  )}
                  <span>{t.common.refresh}</span>
                </Button>
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  disabled={uploading}
                  onClick={() => fileInputRef.current?.click()}
                >
                  {uploading ? (
                    <Spinner data-icon="inline-start" />
                  ) : (
                    <UploadIcon data-icon="inline-start" aria-hidden="true" />
                  )}
                  <span>{t.assistant.kbUploadAction}</span>
                </Button>
              </ButtonGroup>
              <Button type="button" variant="brand" size="sm" onClick={openNoteDialog}>
                <PlusIcon data-icon="inline-start" aria-hidden="true" />
                <span>{t.assistant.kbAddNoteAction}</span>
              </Button>
            </div>
          ) : null}
        </div>

        <TabsContent value="chat" className="flex min-h-0 flex-1 flex-col pt-4">
          <Card
            size="sm"
            padding="divided"
            className="flex min-h-[28rem] flex-1 lg:min-h-0"
          >
            <CardHeader className="shrink-0">
              <div className="flex min-w-0 items-center gap-2">
                <CardTitle render={<h2 />}>
                  {t.common.appName}
                </CardTitle>
                {showAccountIndicator ? (
                  <Badge variant="secondary">{t.common.allAccounts}</Badge>
                ) : null}
              </div>
              {turns.length > 0 ? (
                <CardAction>
                  <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    onClick={handleClearChat}
                  >
                    <RotateCcwIcon data-icon="inline-start" aria-hidden="true" />
                    <span>{t.assistant.clearChatAction}</span>
                  </Button>
                </CardAction>
              ) : null}
            </CardHeader>
            <Separator />

            <CardContent className="flex min-h-0 flex-1 flex-col overflow-clip">
              {turns.length === 0 ? (
                <Empty size="sm" className="my-auto">
                  <EmptyHeader>
                    <EmptyMedia variant="icon">
                      <BotIcon aria-hidden="true" />
                    </EmptyMedia>
                    <EmptyTitle>{t.assistant.chatEmptyTitle}</EmptyTitle>
                    <EmptyDescription>{t.assistant.welcomePrompt}</EmptyDescription>
                  </EmptyHeader>
                  <EmptyContent className="max-w-xl">
                    <div className="flex flex-wrap justify-center gap-2">
                      {starterSuggestions.map((suggestion) => (
                        <Button
                          key={suggestion}
                          type="button"
                          variant="outline"
                          size="sm"
                          disabled={asking}
                          onClick={() => void sendPrompt(suggestion)}
                        >
                          <SparklesIcon data-icon="inline-start" aria-hidden="true" />
                          <span>{suggestion}</span>
                        </Button>
                      ))}
                    </div>
                  </EmptyContent>
                </Empty>
              ) : (
                <MessageScrollerProvider autoScroll>
                  <MessageScroller className="min-h-0 flex-1">
                    <MessageScrollerViewport aria-label={t.assistant.chatRegionAria}>
                      <MessageScrollerContent className="gap-4 px-1">
                        {turns.map((turn, turnIdx) => {
                          if (turn.role === "context_switch") {
                            return (
                              <MessageScrollerItem key={turn.id} messageId={turn.id}>
                                <Marker variant="separator">
                                  <MarkerContent>{turn.text}</MarkerContent>
                                </Marker>
                              </MessageScrollerItem>
                            );
                          }

                          const turnDayKey = getLocalDayKey(turn.createdAt);
                          let prevRealTurn: ChatTurn | undefined;
                          for (let idx = turnIdx - 1; idx >= 0; idx -= 1) {
                            const candidate = turns[idx];
                            if (candidate && candidate.role !== "context_switch") {
                              prevRealTurn = candidate;
                              break;
                            }
                          }
                          const showDateMarker =
                            !prevRealTurn || getLocalDayKey(prevRealTurn.createdAt) !== turnDayKey;

                          return (
                            <React.Fragment key={turn.id}>
                              {showDateMarker ? (
                                <MessageScrollerItem messageId={`date-${turn.id}`}>
                                  <Marker variant="separator">
                                    <MarkerContent>{formatDate(turn.createdAt, locale)}</MarkerContent>
                                  </Marker>
                                </MessageScrollerItem>
                              ) : null}
                              <MessageScrollerItem
                                messageId={turn.id}
                                scrollAnchor={turn.role === "user"}
                              >
                                <Message align={turn.role === "user" ? "end" : "start"}>
                                  {turn.role === "assistant" ? (
                                    <MessageAvatar>
                                      <Avatar>
                                        <AvatarFallback>{t.assistant.aiAvatarFallback}</AvatarFallback>
                                      </Avatar>
                                    </MessageAvatar>
                                  ) : null}
                                  <MessageContent>
                                    <MessageHeader>
                                      {turn.role === "user" ? t.inbox.youLabel : t.common.appName}
                                    </MessageHeader>
                                    {turn.traces && turn.traces.length > 0 ? (
                                      <Trace>
                                        <TraceCollapsible>
                                          <TraceCollapsibleTrigger>
                                            <TraceLine>
                                              <TraceIcon>
                                                <WrenchIcon aria-hidden="true" />
                                              </TraceIcon>
                                              <TraceTitle>
                                                {interpolate(t.assistant.toolTraceLabel, {
                                                  count: formatNumber(turn.traces.length, locale),
                                                })}
                                              </TraceTitle>
                                            </TraceLine>
                                          </TraceCollapsibleTrigger>
                                          <TraceCollapsibleContent>
                                            <Trace>
                                              {turn.traces.map((traceItem, idx) => (
                                                <TraceLine key={`${turn.id}-trace-${idx}-${traceItem}`}>
                                                  <TraceIcon>
                                                    <WrenchIcon aria-hidden="true" />
                                                  </TraceIcon>
                                                  <TraceTitle className="whitespace-normal wrap-break-word">
                                                    {traceItem}
                                                  </TraceTitle>
                                                </TraceLine>
                                              ))}
                                            </Trace>
                                          </TraceCollapsibleContent>
                                        </TraceCollapsible>
                                      </Trace>
                                    ) : null}
                                    <Bubble
                                      variant={turn.role === "user" ? "default" : "secondary"}
                                      align={turn.role === "user" ? "end" : "start"}
                                      className="max-w-[min(88%,64rem)]"
                                    >
                                      <BubbleContent>
                                        {turn.role === "assistant" ? (
                                          <FormattedMessageContent text={turn.text} />
                                        ) : (
                                          <span className="whitespace-pre-wrap">{turn.text}</span>
                                        )}
                                      </BubbleContent>
                                    </Bubble>
                                    <MessageFooter className="gap-1.5">
                                      <FormattedTimestamp
                                        value={turn.createdAt}
                                        locale={locale}
                                        mode="time"
                                        className="text-xs text-muted-foreground"
                                      />
                                      {turn.role === "assistant" && turn.text.trim() ? (
                                        <CopyButton value={turn.text} />
                                      ) : null}
                                    </MessageFooter>
                                  </MessageContent>
                                </Message>
                              </MessageScrollerItem>
                            </React.Fragment>
                          );
                        })}
                        {asking ? (
                          <MessageScrollerItem messageId="assistant-pending">
                            <Message align="start">
                              <MessageAvatar>
                                <Avatar>
                                  <AvatarFallback>{t.assistant.aiAvatarFallback}</AvatarFallback>
                                </Avatar>
                              </MessageAvatar>
                              <MessageContent>
                                <MessageHeader>{t.common.appName}</MessageHeader>
                                <Trace>
                                  <TraceLine status="running">
                                    <TraceIcon>
                                      <BotIcon aria-hidden="true" />
                                    </TraceIcon>
                                    <TraceTitle>{t.assistant.thinkingLabel}</TraceTitle>
                                  </TraceLine>
                                </Trace>
                              </MessageContent>
                            </Message>
                          </MessageScrollerItem>
                        ) : null}
                      </MessageScrollerContent>
                    </MessageScrollerViewport>
                    <MessageScrollerButton />
                  </MessageScroller>
                </MessageScrollerProvider>
              )}
            </CardContent>

            <Separator />
            <CardFooter>
              <InputGroup>
                <InputGroupTextarea
                  rows={2}
                  className="max-h-36"
                  aria-label={t.assistant.promptPlaceholder}
                  placeholder={t.assistant.promptPlaceholder}
                  value={prompt}
                  onChange={(e) => setPrompt(e.target.value)}
                  onCompositionEnd={onCompositionEnd}
                  onKeyDown={(e) => {
                    if (e.key === "Enter" && !e.shiftKey && !isImeComposing(e)) {
                      e.preventDefault();
                      void sendPrompt(prompt);
                    }
                  }}
                />
                <InputGroupAddon align="block-end" className="justify-end pt-0">
                  <Tooltip>
                    <TooltipTrigger
                      render={
                        <InputGroupButton
                          type="button"
                          variant="brand"
                          size="sm"
                          focusableWhenDisabled
                          disabled={asking || prompt.trim().length === 0}
                          className="aria-disabled:opacity-50"
                          onClick={() => void sendPrompt(prompt)}
                        />
                      }
                    >
                      {asking ? (
                        <Spinner data-icon="inline-start" />
                      ) : (
                        <SendIcon data-icon="inline-start" aria-hidden="true" />
                      )}
                      <span>{t.assistant.askAction}</span>
                    </TooltipTrigger>
                    <TooltipContent>{t.inbox.composerHint}</TooltipContent>
                  </Tooltip>
                </InputGroupAddon>
              </InputGroup>
            </CardFooter>
          </Card>
        </TabsContent>

        <TabsContent value="kb" className="flex flex-col gap-4 pt-4">
          {docsError ? (
            <LoadErrorAlert
              message={docsError}
              onRetry={() => void loadDocs(docs.length > 0 ? { force: true } : undefined)}
            />
          ) : null}

          {scopedDocs.length > 0 ? (
            <div className="flex flex-wrap items-center justify-end gap-3">
              <SearchInput
                value={kbQuery}
                onValueChange={setKbQuery}
                placeholder={t.assistant.kbSearchPlaceholder}
                className="w-full sm:w-72"
              />
            </div>
          ) : null}

          {initialLoadingDocs && scopedDocs.length === 0 ? (
            <SectionLoadingSkeleton variant="table" rows={3} />
          ) : docsError && scopedDocs.length === 0 ? null : scopedDocs.length === 0 ? (
            <Empty>
              <EmptyHeader>
                <EmptyMedia variant="icon">
                  <BookOpenIcon aria-hidden="true" />
                </EmptyMedia>
                <EmptyTitle>{t.assistant.noDocsTitle}</EmptyTitle>
                <EmptyDescription>{t.assistant.noDocsDescription}</EmptyDescription>
              </EmptyHeader>
              <EmptyContent>
                <div className="flex flex-wrap items-center justify-center gap-2">
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    disabled={uploading}
                    onClick={() => fileInputRef.current?.click()}
                  >
                    {uploading ? (
                      <Spinner data-icon="inline-start" />
                    ) : (
                      <UploadIcon data-icon="inline-start" aria-hidden="true" />
                    )}
                    <span>{t.assistant.kbUploadAction}</span>
                  </Button>
                  <Button type="button" variant="brand" size="sm" onClick={openNoteDialog}>
                    <PlusIcon data-icon="inline-start" aria-hidden="true" />
                    <span>{t.assistant.kbAddNoteAction}</span>
                  </Button>
                </div>
              </EmptyContent>
            </Empty>
          ) : filteredDocs.length === 0 ? (
            <Empty>
              <EmptyHeader>
                <EmptyMedia variant="icon">
                  <SearchIcon aria-hidden="true" />
                </EmptyMedia>
                <EmptyTitle>{t.assistant.noKbMatchesTitle}</EmptyTitle>
                <EmptyDescription>{t.assistant.noKbMatchesDescription}</EmptyDescription>
              </EmptyHeader>
              <EmptyContent>
                <Button type="button" variant="outline" size="sm" onClick={() => setKbQuery("")}>
                  {t.common.clearFilters}
                </Button>
              </EmptyContent>
            </Empty>
          ) : (
            <div className="flex flex-col gap-4">
              <Card padding="none">
                <CardContent padding="none">
                  <Table aria-label={t.assistant.kbTab} className="density-compact">
                  <TableHeader>
                    <TableRow>
                      <TableHead>{t.assistant.kbTitleField}</TableHead>
                      {accounts.length > 1 ? (
                        <TableHead>{t.assistant.kbScopeField}</TableHead>
                      ) : null}
                      <TableHead>{t.assistant.kbColAdded}</TableHead>
                      <TableHead className="text-end">{t.common.actions}</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {paginatedDocs.map((doc) => (
                      <ContextMenu key={doc.id}>
                        <ContextMenuTrigger className="select-text" render={<TableRow />}>
                          <TableCell>
                            <div className="flex max-w-sm items-center gap-2.5 lg:max-w-lg xl:max-w-xl">
                              <FileTextIcon
                                aria-hidden="true"
                                className="size-4 shrink-0 text-muted-foreground"
                              />
                              <span className="min-w-0 truncate font-medium">{doc.title}</span>
                              <Badge variant="outline" className="shrink-0">
                                {t.assistant.kbSourceTypes[doc.source_type]}
                              </Badge>
                            </div>
                          </TableCell>
                          {accounts.length > 1 ? (
                            <TableCell>
                              {doc.account_id ? (
                                (() => {
                                  const docAccount = accountMap.get(doc.account_id);
                                  if (showAccountIndicator && docAccount) {
                                    return <AccountInlineIndicator account={docAccount} compact />;
                                  }
                                  return (
                                    <span className="truncate text-xs text-muted-foreground">
                                      {docAccount?.label ?? doc.account_id}
                                    </span>
                                  );
                                })()
                              ) : (
                                <span className="text-xs text-muted-foreground">
                                  {t.assistant.kbGlobalScope}
                                </span>
                              )}
                            </TableCell>
                          ) : null}
                          <TableCell className="tabular-nums">
                            <FormattedTimestamp value={doc.created_at} locale={locale} />
                          </TableCell>
                          <TableCell className="text-end">
                            <div className="inline-flex items-center justify-end gap-1.5">
                              <CopyButton
                                value={doc.title}
                                variant="outline"
                                size="icon-xs"
                              />
                              <Tooltip>
                                <TooltipTrigger
                                  render={
                                    <Button
                                      type="button"
                                      variant="destructive"
                                      size="icon-xs"
                                      aria-label={interpolate(t.common.deleteItemAria, {
                                        name: doc.title,
                                      })}
                                      onClick={() => setDeleteId(doc.id)}
                                    />
                                  }
                                >
                                  <TrashIcon aria-hidden="true" />
                                </TooltipTrigger>
                                <TooltipContent>{t.common.delete}</TooltipContent>
                              </Tooltip>
                            </div>
                          </TableCell>
                        </ContextMenuTrigger>
                        <ContextMenuContent finalFocus={menuFinalFocus}>
                          <ContextMenuGroup>
                            <ContextMenuLabel className="truncate">{doc.title}</ContextMenuLabel>
                          </ContextMenuGroup>
                          <ContextMenuSeparator />
                          <ContextMenuGroup>
                            <ContextMenuItem onClick={() => void copy(doc.title)}>
                              <CopyIcon aria-hidden="true" />
                              <span>{t.common.copy}</span>
                            </ContextMenuItem>
                          </ContextMenuGroup>
                          <ContextMenuSeparator />
                          <ContextMenuGroup>
                            <ContextMenuItem
                              variant="destructive"
                              onClick={() => runDialogAction(() => setDeleteId(doc.id))}
                            >
                              <TrashIcon aria-hidden="true" />
                              <span>{t.common.delete}</span>
                            </ContextMenuItem>
                          </ContextMenuGroup>
                        </ContextMenuContent>
                      </ContextMenu>
                    ))}
                  </TableBody>
                  </Table>
                </CardContent>
              </Card>
              <ListPagination
                page={safeKbPage}
                pageSize={KB_PAGE_SIZE}
                totalItems={filteredDocs.length}
                onPageChange={setKbPage}
              />
            </div>
          )}
        </TabsContent>
      </Tabs>

      <ResponsiveDialog
        open={noteOpen}
        busy={savingNote}
        onOpenChange={(open) => {
          setNoteOpen(open);
        }}
      >
        <ResponsiveDialogContent initialFocus={noteTitleRef}>
          <ResponsiveDialogHeader>
            <ResponsiveDialogTitle>{t.assistant.kbNoteDialogTitle}</ResponsiveDialogTitle>
            <ResponsiveDialogDescription>
              {t.assistant.kbNoteDialogDescription}
            </ResponsiveDialogDescription>
          </ResponsiveDialogHeader>
          <ResponsiveDialogBody>
            <form
              id="kb-note-form"
              onCompositionEnd={onCompositionEnd}
              onKeyDown={(e) => {
                blockImeEnter(e);
                if (
                  e.key === "Enter" &&
                  (e.metaKey || e.ctrlKey) &&
                  !isImeComposing(e) &&
                  !savingNote
                ) {
                  e.preventDefault();
                  e.currentTarget.requestSubmit();
                }
              }}
              onSubmit={handleCreateNote}
              noValidate
            >
              <FieldGroup>
                <Field
                  data-invalid={noteErrors.title ? true : undefined}
                  data-disabled={savingNote || undefined}
                >
                  <FieldLabel htmlFor="kb-title">{t.assistant.kbTitleField}</FieldLabel>
                  <Input
                    ref={noteTitleRef}
                    id="kb-title"
                    required
                    disabled={savingNote}
                    value={noteTitle}
                    aria-invalid={Boolean(noteErrors.title)}
                    aria-describedby={noteErrors.title ? "kb-title-error" : undefined}
                    onChange={(e) => {
                      setNoteTitle(e.target.value);
                      setNoteTouched((prev) => (prev.title ? prev : { ...prev, title: true }));
                      if (noteErrors.title && e.target.value.trim()) {
                        setNoteErrors((prev) => {
                          const next = { ...prev };
                          delete next.title;
                          return next;
                        });
                      }
                    }}
                    onBlur={() => {
                      if (noteTouched.title && !noteTitle.trim()) {
                        setNoteErrors((prev) => ({ ...prev, title: t.common.fieldRequired }));
                      }
                    }}
                  />
                  {noteErrors.title ? <FieldError id="kb-title-error">{noteErrors.title}</FieldError> : null}
                </Field>
                <Field data-disabled={savingNote || undefined}>
                  <FieldLabel htmlFor="kb-scope">{t.assistant.kbScopeField}</FieldLabel>
                  <Select
                    items={scopeItems}
                    disabled={savingNote}
                    value={noteScope}
                    onValueChange={(v) => {
                      if (v) setNoteScope(v);
                    }}
                  >
                    <SelectTrigger id="kb-scope" className="w-full">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        {scopeItems.map((item) => {
                          const acc =
                            item.value !== GLOBAL_SCOPE_VALUE
                              ? accountMap.get(item.value)
                              : null;
                          return (
                            <SelectItem key={item.value} value={item.value}>
                              {acc ? <AccountColorDot colorTag={acc.color_tag} /> : null}
                              <span className="truncate">{item.label}</span>
                            </SelectItem>
                          );
                        })}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </Field>
                <Field
                  data-invalid={noteErrors.content ? true : undefined}
                  data-disabled={savingNote || undefined}
                >
                  <FieldLabel htmlFor="kb-content">{t.assistant.kbContentField}</FieldLabel>
                  <Textarea
                    ref={noteContentRef}
                    id="kb-content"
                    required
                    disabled={savingNote}
                    rows={5}
                    value={noteContent}
                    aria-invalid={Boolean(noteErrors.content)}
                    aria-describedby={noteErrors.content ? "kb-content-error" : undefined}
                    onChange={(e) => {
                      setNoteContent(e.target.value);
                      setNoteTouched((prev) => (prev.content ? prev : { ...prev, content: true }));
                      if (noteErrors.content && e.target.value.trim()) {
                        setNoteErrors((prev) => {
                          const next = { ...prev };
                          delete next.content;
                          return next;
                        });
                      }
                    }}
                    onBlur={() => {
                      if (noteTouched.content && !noteContent.trim()) {
                        setNoteErrors((prev) => ({ ...prev, content: t.common.fieldRequired }));
                      }
                    }}
                  />
                  {noteErrors.content ? (
                    <FieldError id="kb-content-error">{noteErrors.content}</FieldError>
                  ) : null}
                </Field>
              </FieldGroup>
            </form>
          </ResponsiveDialogBody>
          <ResponsiveDialogFooter showCloseButton closeLabel={t.common.cancel}>
            <KbdGroup className="me-auto hidden self-center sm:inline-flex">
              {SUBMIT_SHORTCUT_KEYS.map((key) => (
                <Kbd key={key}>{key}</Kbd>
              ))}
            </KbdGroup>
            <Button type="submit" form="kb-note-form" variant="brand" disabled={savingNote}>
              {savingNote ? <Spinner data-icon="inline-start" /> : null}
              <span>{t.common.create}</span>
            </Button>
          </ResponsiveDialogFooter>
        </ResponsiveDialogContent>
      </ResponsiveDialog>

      <ConfirmAlertDialog
        open={deleteId !== null}
        onOpenChange={(open) => !open && setDeleteId(null)}
        title={t.common.confirmDeleteTitle}
        description={t.common.confirmDeleteDescription}
        confirmIcon={<TrashIcon data-icon="inline-start" aria-hidden="true" />}
        busy={deleting}
        onConfirm={confirmDelete}
      />
    </div>
  );
}
