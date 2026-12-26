import * as React from "react";
import {
  BookOpenIcon,
  BotIcon,
  FileTextIcon,
  MessageSquareIcon,
  PlusIcon,
  RotateCcwIcon,
  SearchIcon,
  SendIcon,
  SparklesIcon,
  TrashIcon,
  UploadIcon,
  WrenchIcon,
} from "lucide-react";
import { AccountBadge, AccountColorDot } from "@/components/account-badge";
import { ConfirmAlertDialog } from "@/components/confirm-alert-dialog";
import { CopyButton } from "@/components/copy-button";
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
import {
  Card,
  CardAction,
  CardContent,
  CardFooter,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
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
  InputGroupText,
  InputGroupTextarea,
} from "@/components/ui/input-group";
import { Item, ItemContent, ItemMedia, ItemTitle } from "@/components/ui/item";
import { Kbd } from "@/components/ui/kbd";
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
import { interpolate, useI18n } from "@/i18n/context";
import {
  formatDate,
  formatDateTime,
  formatNumber,
  formatShortTime,
  getLocalDayKey,
} from "@/i18n/formatters";
import { api, type KBDocumentDTO } from "@/lib/api";
import { matchesSearchQuery } from "@/lib/search-normalize";
import { useWorkspace } from "@/lib/workspace-context";

const KB_PAGE_SIZE = 20;
const GLOBAL_SCOPE_VALUE = "__global";

interface ChatTurn {
  id: string;
  role: "user" | "assistant";
  text: string;
  createdAt: number;
  traces?: string[];
}

export default function AssistantView() {
  const { accounts, activeAccountId } = useWorkspace();
  const { locale, t } = useI18n();
  const { onCompositionEnd, isImeComposing, blockImeEnter } = useImeEnterGuard();

  const [activeTab, setActiveTab] = React.useState<"chat" | "kb">("chat");
  const [turns, setTurns] = React.useState<ChatTurn[]>([]);
  const [prompt, setPrompt] = React.useState("");
  const [asking, setAsking] = React.useState(false);

  const [docs, setDocs] = React.useState<KBDocumentDTO[]>([]);
  const [kbQuery, setKbQuery] = React.useState("");
  const [kbPage, setKbPage] = React.useState(1);
  const [loadingDocs, setLoadingDocs] = React.useState(true);
  const [docsError, setDocsError] = React.useState<string | null>(null);
  const [noteOpen, setNoteOpen] = React.useState(false);
  const [noteTitle, setNoteTitle] = React.useState("");
  const [noteScope, setNoteScope] = React.useState<string>(GLOBAL_SCOPE_VALUE);
  const [noteContent, setNoteContent] = React.useState("");
  const [noteErrors, setNoteErrors] = React.useState<{ title?: string; content?: string }>({});
  const [savingNote, setSavingNote] = React.useState(false);
  const [uploading, setUploading] = React.useState(false);
  const [deleteId, setDeleteId] = React.useState<string | null>(null);
  const [deleting, setDeleting] = React.useState(false);
  const fileInputRef = React.useRef<HTMLInputElement | null>(null);
  const noteTitleRef = React.useRef<HTMLInputElement | null>(null);
  const noteContentRef = React.useRef<HTMLTextAreaElement | null>(null);
  const chatReqRef = React.useRef<{ seq: number; accountId: string | null }>({
    seq: 0,
    accountId: activeAccountId,
  });

  React.useEffect(() => {
    if (chatReqRef.current.accountId !== activeAccountId) {
      chatReqRef.current = {
        seq: chatReqRef.current.seq + 1,
        accountId: activeAccountId,
      };
      setAsking(false);
    }
  }, [activeAccountId]);

  const resetNoteDraft = React.useCallback(() => {
    setNoteTitle("");
    setNoteContent("");
    setNoteErrors({});
    setNoteScope(activeAccountId ?? GLOBAL_SCOPE_VALUE);
  }, [activeAccountId]);

  const openNoteDialog = () => {
    resetNoteDraft();
    setNoteOpen(true);
  };

  const handleClearChat = () => {
    chatReqRef.current = {
      seq: chatReqRef.current.seq + 1,
      accountId: activeAccountId,
    };
    setAsking(false);
    setTurns([]);
  };

  const loadDocs = React.useCallback(async () => {
    setLoadingDocs(true);
    setDocsError(null);
    try {
      const list = await api.kb.list();
      setDocs(list);
    } catch (err) {
      setDocsError(err instanceof Error ? err.message : t.common.errorGeneric);
    } finally {
      setLoadingDocs(false);
    }
  }, [t.common.errorGeneric]);

  React.useEffect(() => {
    void loadDocs();
  }, [loadDocs]);

  const sendPrompt = async (rawPrompt: string) => {
    const q = rawPrompt.trim();
    if (!q || asking) return;
    const reqId = chatReqRef.current.seq + 1;
    const reqAccountId = activeAccountId;
    chatReqRef.current = { seq: reqId, accountId: reqAccountId };

    const nowSec = Math.floor(Date.now() / 1000);
    const userTurnId = `u-${reqId}-${Date.now()}`;
    const userTurn: ChatTurn = { id: userTurnId, role: "user", text: q, createdAt: nowSec };
    setTurns((prev) => [...prev, userTurn]);
    setPrompt("");
    setAsking(true);
    try {
      const res = await api.assistant.chat({
        ...(reqAccountId ? { account_id: reqAccountId } : {}),
        prompt: q,
      });
      if (chatReqRef.current.seq !== reqId || chatReqRef.current.accountId !== reqAccountId) {
        return;
      }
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
      if (chatReqRef.current.seq !== reqId || chatReqRef.current.accountId !== reqAccountId) {
        return;
      }
      setTurns((prev) => prev.filter((turn) => turn.id !== userTurnId));
      setPrompt((cur) => (cur.trim() ? cur : q));
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      if (chatReqRef.current.seq === reqId && chatReqRef.current.accountId === reqAccountId) {
        setAsking(false);
      }
    }
  };

  const handleUpload = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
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
      toast.add({ title: t.assistant.kbUploadedToast, type: "success" });
      await loadDocs();
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setUploading(false);
      e.target.value = "";
    }
  };

  const handleCreateNote = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault();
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
      setNoteOpen(false);
      resetNoteDraft();
      toast.add({ title: t.assistant.kbNoteSavedToast, type: "success" });
      await loadDocs();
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

  const accountMap = React.useMemo(
    () => new Map(accounts.map((a) => [a.id, a])),
    [accounts],
  );

  const activeAccount = activeAccountId ? accountMap.get(activeAccountId) ?? null : null;
  const activeAccountLabel = activeAccount
    ? activeAccount.label
    : activeAccountId ?? t.common.allAccounts;

  const filteredDocs = React.useMemo(() => {
    return docs.filter((doc) => {
      const scopeLabel = doc.account_id
        ? (accountMap.get(doc.account_id)?.label ?? doc.account_id)
        : t.assistant.kbGlobalScope;
      return matchesSearchQuery(
        kbQuery,
        doc.title,
        scopeLabel,
        t.assistant.kbSourceTypes[doc.source_type],
      );
    });
  }, [docs, kbQuery, accountMap, t.assistant.kbGlobalScope, t.assistant.kbSourceTypes]);

  React.useEffect(() => {
    setKbPage(1);
  }, [kbQuery, activeAccountId]);

  const totalKbPages = Math.max(1, Math.ceil(filteredDocs.length / KB_PAGE_SIZE));
  const safeKbPage = Math.min(kbPage, totalKbPages);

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

  return (
    <div className="flex flex-col gap-6">
      <PageHeader
        eyebrow={t.assistant.eyebrow}
        title={t.assistant.title}
        subtitle={t.assistant.subtitle}
      />

      <Tabs
        value={activeTab}
        onValueChange={(val) => {
          if (val === "chat" || val === "kb") setActiveTab(val);
        }}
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
              {docs.length > 0 ? (
                <Badge variant="secondary" className="tabular-nums">
                  {formatNumber(docs.length, locale)}
                </Badge>
              ) : null}
            </TabsTrigger>
          </TabsList>

          {activeTab === "kb" ? (
            <div className="flex flex-wrap items-center gap-2">
              <input
                ref={fileInputRef}
                type="file"
                accept=".txt,.md,.csv,.json,.pdf,.docx"
                tabIndex={-1}
                aria-hidden="true"
                className="sr-only"
                onChange={(e) => void handleUpload(e)}
              />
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
          ) : null}
        </div>

        <TabsContent value="chat" className="pt-4">
          <Card
            size="sm"
            className="h-[calc(100dvh-19rem)] min-h-[28rem] gap-0 overflow-hidden py-0 lg:h-[calc(100dvh-18.5rem)]"
          >
            <CardHeader className="py-3">
              <div className="flex min-w-0 items-center gap-2">
                <CardTitle render={<h2 />} className="text-sm">
                  {t.common.appName}
                </CardTitle>
                <AccountBadge
                  label={activeAccountLabel}
                  colorTag={activeAccount?.color_tag}
                  account={activeAccount ?? undefined}
                />
              </div>
              {turns.length > 0 ? (
                <CardAction>
                  <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    disabled={asking}
                    onClick={handleClearChat}
                  >
                    <RotateCcwIcon data-icon="inline-start" aria-hidden="true" />
                    <span>{t.assistant.clearChatAction}</span>
                  </Button>
                </CardAction>
              ) : null}
            </CardHeader>
            <Separator />

            <CardContent className="flex min-h-0 flex-1 flex-col py-4">
              {turns.length === 0 ? (
                <Empty size="sm" className="my-auto">
                  <EmptyHeader>
                    <EmptyMedia variant="icon">
                      <BotIcon aria-hidden="true" />
                    </EmptyMedia>
                    <EmptyTitle>{t.assistant.chatTab}</EmptyTitle>
                    <EmptyDescription>{t.assistant.welcomePrompt}</EmptyDescription>
                  </EmptyHeader>
                  <EmptyContent className="max-w-lg">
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
                    <MessageScrollerViewport>
                      <MessageScrollerContent className="gap-4 px-1">
                        {turns.map((turn, turnIdx) => {
                          const turnDayKey = getLocalDayKey(turn.createdAt);
                          const prevTurn = turnIdx > 0 ? turns[turnIdx - 1] : undefined;
                          const showDateMarker =
                            !prevTurn || getLocalDayKey(prevTurn.createdAt) !== turnDayKey;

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
                                                  count: turn.traces.length,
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
                                                  <TraceTitle>{traceItem}</TraceTitle>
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
                                      <time className="text-xs text-muted-foreground tabular-nums">
                                        {formatShortTime(turn.createdAt, locale)}
                                      </time>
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
            <CardFooter className="py-3">
              <InputGroup>
                <InputGroupTextarea
                  rows={2}
                  className="max-h-36 overflow-y-auto"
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
                <InputGroupAddon align="block-end" className="justify-between pt-0">
                  <InputGroupText className="hidden text-xs sm:inline-flex">
                    <Kbd>Enter</Kbd>
                    <span>{t.assistant.composerHint}</span>
                  </InputGroupText>
                  <Button
                    type="button"
                    variant="brand"
                    size="sm"
                    className="ms-auto"
                    disabled={asking || prompt.trim().length === 0}
                    onClick={() => void sendPrompt(prompt)}
                  >
                    {asking ? (
                      <Spinner data-icon="inline-start" />
                    ) : (
                      <SendIcon data-icon="inline-start" aria-hidden="true" />
                    )}
                    <span>{t.assistant.askAction}</span>
                  </Button>
                </InputGroupAddon>
              </InputGroup>
            </CardFooter>
          </Card>
        </TabsContent>

        <TabsContent value="kb" className="flex flex-col gap-4 pt-4">
          {docs.length > 0 ? (
            <SearchInput
              value={kbQuery}
              onValueChange={setKbQuery}
              placeholder={t.assistant.kbSearchPlaceholder}
              className="w-full sm:max-w-sm"
            />
          ) : null}

          {docsError ? (
            <LoadErrorAlert message={docsError} onRetry={() => void loadDocs()} />
          ) : null}

          {loadingDocs && docs.length === 0 ? (
            <SectionLoadingSkeleton variant="table" rows={3} />
          ) : docsError && docs.length === 0 ? null : docs.length === 0 ? (
            <Empty>
              <EmptyHeader>
                <EmptyMedia variant="icon">
                  <BookOpenIcon aria-hidden="true" />
                </EmptyMedia>
                <EmptyTitle>{t.assistant.noDocsTitle}</EmptyTitle>
                <EmptyDescription>{t.assistant.noDocsDescription}</EmptyDescription>
              </EmptyHeader>
              <EmptyContent>
                <Button type="button" variant="brand" onClick={openNoteDialog}>
                  <PlusIcon data-icon="inline-start" aria-hidden="true" />
                  <span>{t.assistant.kbAddNoteAction}</span>
                </Button>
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
              <Card className="py-0">
                <Table aria-label={t.assistant.kbTab} className="density-compact">
                  <TableHeader>
                    <TableRow>
                      <TableHead>{t.assistant.kbTitleField}</TableHead>
                      <TableHead>{t.assistant.kbScopeField}</TableHead>
                      <TableHead>{t.assistant.kbColAdded}</TableHead>
                      <TableHead className="text-end">{t.common.actions}</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {paginatedDocs.map((doc) => (
                      <TableRow key={doc.id}>
                        <TableCell>
                          <Item size="xs" className="max-w-sm flex-nowrap p-0">
                            <ItemMedia variant="icon" className="text-muted-foreground">
                              <FileTextIcon aria-hidden="true" />
                            </ItemMedia>
                            <ItemContent className="min-w-0">
                              <ItemTitle className="max-w-full min-w-0">
                                <span className="min-w-0 truncate">{doc.title}</span>
                                <Badge variant="outline" className="shrink-0">
                                  {t.assistant.kbSourceTypes[doc.source_type]}
                                </Badge>
                              </ItemTitle>
                            </ItemContent>
                          </Item>
                        </TableCell>
                        <TableCell>
                          {doc.account_id ? (
                            <AccountBadge
                              label={accountMap.get(doc.account_id)?.label ?? doc.account_id}
                              colorTag={accountMap.get(doc.account_id)?.color_tag}
                              account={accountMap.get(doc.account_id)}
                            />
                          ) : (
                            <Badge variant="secondary">{t.assistant.kbGlobalScope}</Badge>
                          )}
                        </TableCell>
                        <TableCell className="tabular-nums">
                          {formatDateTime(doc.created_at, locale)}
                        </TableCell>
                        <TableCell className="text-end">
                          <Tooltip>
                            <TooltipTrigger
                              render={
                                <Button
                                  type="button"
                                  variant="destructive"
                                  size="icon-sm"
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
                        </TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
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
          resetNoteDraft();
        }}
      >
        <ResponsiveDialogContent>
          <ResponsiveDialogHeader>
            <ResponsiveDialogTitle>{t.assistant.kbNoteDialogTitle}</ResponsiveDialogTitle>
            <ResponsiveDialogDescription>
              {t.assistant.kbNoteDialogDescription}
            </ResponsiveDialogDescription>
          </ResponsiveDialogHeader>
          <ResponsiveDialogBody>
            <form id="kb-note-form" onSubmit={handleCreateNote} noValidate>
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
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={blockImeEnter}
                    onChange={(e) => {
                      setNoteTitle(e.target.value);
                      if (noteErrors.title && e.target.value.trim()) {
                        setNoteErrors((prev) => {
                          const next = { ...prev };
                          delete next.title;
                          return next;
                        });
                      }
                    }}
                    onBlur={() => {
                      if (!noteTitle.trim()) {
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
                    onCompositionEnd={onCompositionEnd}
                    onChange={(e) => {
                      setNoteContent(e.target.value);
                      if (noteErrors.content && e.target.value.trim()) {
                        setNoteErrors((prev) => {
                          const next = { ...prev };
                          delete next.content;
                          return next;
                        });
                      }
                    }}
                    onBlur={() => {
                      if (!noteContent.trim()) {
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
        busy={deleting}
        onConfirm={confirmDelete}
      />
    </div>
  );
}
