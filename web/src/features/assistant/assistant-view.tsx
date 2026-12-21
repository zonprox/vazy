import * as React from "react";
import {
  TriangleAlertIcon,
  BookOpenIcon,
  BotIcon,
  FileTextIcon,
  PlusIcon,
  RefreshCwIcon,
  RotateCcwIcon,
  SearchIcon,
  SendIcon,
  SparklesIcon,
  TrashIcon,
  UploadIcon,
  WrenchIcon,
  XIcon,
} from "lucide-react";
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
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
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
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupInput,
  InputGroupText,
  InputGroupTextarea,
} from "@/components/ui/input-group";
import { Item, ItemContent, ItemMedia, ItemTitle } from "@/components/ui/item";
import { Kbd } from "@/components/ui/kbd";
import {
  Message,
  MessageAvatar,
  MessageContent,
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
import { Skeleton } from "@/components/ui/skeleton";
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
import { formatDateTime } from "@/i18n/formatters";
import { api, type KBDocumentDTO } from "@/lib/api";
import { useWorkspace } from "@/lib/workspace-context";

interface ChatTurn {
  id: string;
  role: "user" | "assistant";
  text: string;
  traces?: string[];
}

export default function AssistantView() {
  const { accounts, activeAccountId } = useWorkspace();
  const { locale, t } = useI18n();
  const { onCompositionEnd, isImeComposing } = useImeEnterGuard();
  const blockImeEnter = (e: React.KeyboardEvent<HTMLInputElement>) => {
    if (e.key === "Enter" && isImeComposing(e)) {
      e.preventDefault();
    }
  };

  const [activeTab, setActiveTab] = React.useState<"chat" | "kb">("chat");
  const [turns, setTurns] = React.useState<ChatTurn[]>([]);
  const [prompt, setPrompt] = React.useState("");
  const [asking, setAsking] = React.useState(false);

  const [docs, setDocs] = React.useState<KBDocumentDTO[]>([]);
  const [kbQuery, setKbQuery] = React.useState("");
  const [loadingDocs, setLoadingDocs] = React.useState(true);
  const [docsError, setDocsError] = React.useState<string | null>(null);
  const [noteOpen, setNoteOpen] = React.useState(false);
  const [noteTitle, setNoteTitle] = React.useState("");
  const [noteScope, setNoteScope] = React.useState<string | null>(null);
  const [noteContent, setNoteContent] = React.useState("");
  const [savingNote, setSavingNote] = React.useState(false);
  const [uploading, setUploading] = React.useState(false);
  const [deleteId, setDeleteId] = React.useState<string | null>(null);
  const fileInputRef = React.useRef<HTMLInputElement | null>(null);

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
    const userTurn: ChatTurn = { id: `u-${Date.now()}`, role: "user", text: q };
    setTurns((prev) => [...prev, userTurn]);
    setPrompt("");
    setAsking(true);
    try {
      const res = await api.assistant.chat({
        ...(activeAccountId ? { account_id: activeAccountId } : {}),
        prompt: q,
      });
      setTurns((prev) => [
        ...prev,
        {
          id: `a-${Date.now()}`,
          role: "assistant",
          text: res.reply,
          traces: res.tool_traces,
        },
      ]);
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setAsking(false);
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
    if (!noteTitle.trim() || !noteContent.trim()) return;
    setSavingNote(true);
    try {
      await api.kb.createNote({
        title: noteTitle.trim(),
        account_id: noteScope,
        content_text: noteContent.trim(),
      });
      setNoteOpen(false);
      setNoteTitle("");
      setNoteContent("");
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
    if (!deleteId) return;
    try {
      await api.kb.remove(deleteId);
      setDocs((prev) => prev.filter((d) => d.id !== deleteId));
    } catch (err) {
      toast.add({
        title: err instanceof Error ? err.message : t.common.errorGeneric,
        type: "error",
      });
    } finally {
      setDeleteId(null);
    }
  };

  const scopeItems = React.useMemo(
    () => [
      { value: null as string | null, label: t.assistant.kbGlobalScope },
      ...accounts.map((a) => ({ value: a.id, label: a.label })),
    ],
    [accounts, t],
  );

  const accountMap = React.useMemo(
    () => new Map(accounts.map((a) => [a.id, a.label])),
    [accounts],
  );

  const activeAccountLabel = activeAccountId
    ? (accountMap.get(activeAccountId) ?? activeAccountId)
    : t.common.allAccounts;

  const filteredDocs = React.useMemo(() => {
    const q = kbQuery.trim().toLowerCase();
    if (!q) return docs;
    return docs.filter((doc) => {
      const scopeLabel = doc.account_id
        ? (accountMap.get(doc.account_id) ?? doc.account_id)
        : t.assistant.kbGlobalScope;
      return (
        doc.title.toLowerCase().includes(q) ||
        scopeLabel.toLowerCase().includes(q) ||
        t.assistant.kbSourceTypes[doc.source_type].toLowerCase().includes(q)
      );
    });
  }, [docs, kbQuery, accountMap, t.assistant.kbGlobalScope, t.assistant.kbSourceTypes]);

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
            <TabsTrigger value="chat">{t.assistant.chatTab}</TabsTrigger>
            <TabsTrigger value="kb">
              <span>{t.assistant.kbTab}</span>
              {docs.length > 0 ? (
                <Badge variant="secondary" className="tabular-nums">
                  {docs.length}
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
                className="hidden"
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
              <Button type="button" variant="brand" size="sm" onClick={() => setNoteOpen(true)}>
                <PlusIcon data-icon="inline-start" aria-hidden="true" />
                <span>{t.assistant.kbAddNoteAction}</span>
              </Button>
            </div>
          ) : null}
        </div>

        <TabsContent value="chat" className="pt-4">
          <Card
            size="sm"
            className="min-h-[28rem] gap-0 overflow-hidden py-0 lg:h-[calc(100dvh-18.5rem)]"
          >
            <CardHeader className="py-3">
              <div className="flex min-w-0 items-center gap-2">
                <CardTitle render={<h2 />} className="text-sm">
                  {t.common.appName}
                </CardTitle>
                <Badge variant="outline">{activeAccountLabel}</Badge>
              </div>
              {turns.length > 0 ? (
                <CardAction>
                  <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    disabled={asking}
                    onClick={() => setTurns([])}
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
                <Empty className="my-auto py-8">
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
                  <MessageScroller className="min-h-[20rem] flex-1">
                    <MessageScrollerViewport>
                      <MessageScrollerContent className="gap-4 px-1">
                        {turns.map((turn) => (
                          <MessageScrollerItem
                            key={turn.id}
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
                                  <Trace className="mb-2">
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
                                            <TraceLine key={idx}>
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
                                  <BubbleContent className="whitespace-pre-wrap">
                                    {turn.text}
                                  </BubbleContent>
                                </Bubble>
                              </MessageContent>
                            </Message>
                          </MessageScrollerItem>
                        ))}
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
                                    <TraceTitle>{t.common.loading}</TraceTitle>
                                  </TraceLine>
                                </Trace>
                              </MessageContent>
                            </Message>
                          </MessageScrollerItem>
                        ) : null}
                      </MessageScrollerContent>
                    </MessageScrollerViewport>
                    <MessageScrollerButton aria-label={t.inbox.jumpToLatest} />
                  </MessageScroller>
                </MessageScrollerProvider>
              )}
            </CardContent>

            <Separator />
            <CardFooter className="py-3">
              <InputGroup>
                <InputGroupTextarea
                  rows={2}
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
            <search className="w-full sm:max-w-sm">
              <InputGroup>
                <InputGroupAddon align="inline-start">
                  <SearchIcon aria-hidden="true" />
                </InputGroupAddon>
                <InputGroupInput
                  type="search"
                  aria-label={t.assistant.kbSearchPlaceholder}
                  placeholder={t.assistant.kbSearchPlaceholder}
                  value={kbQuery}
                  onCompositionEnd={onCompositionEnd}
                  onKeyDown={blockImeEnter}
                  onChange={(e) => setKbQuery(e.target.value)}
                />
                {kbQuery ? (
                  <InputGroupAddon align="inline-end">
                    <InputGroupButton
                      size="icon-xs"
                      aria-label={t.common.clear}
                      onClick={() => setKbQuery("")}
                    >
                      <XIcon aria-hidden="true" />
                    </InputGroupButton>
                  </InputGroupAddon>
                ) : null}
              </InputGroup>
            </search>
          ) : null}

          {docsError ? (
            <Alert variant="destructive">
              <TriangleAlertIcon aria-hidden="true" />
              <AlertTitle>{t.common.loadFailedTitle}</AlertTitle>
              <AlertDescription className="flex flex-wrap items-center justify-between gap-2">
                <span>{docsError}</span>
                <Button type="button" variant="outline" size="xs" onClick={() => void loadDocs()}>
                  <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
                  <span>{t.common.retryAction}</span>
                </Button>
              </AlertDescription>
            </Alert>
          ) : null}

          {loadingDocs && docs.length === 0 ? (
            <Card role="status" aria-label={t.common.loading}>
              <CardContent className="flex flex-col gap-3">
                {[0, 1, 2].map((idx) => (
                  <Skeleton key={idx} className="h-10 w-full rounded-xl" />
                ))}
              </CardContent>
            </Card>
          ) : docs.length === 0 && !docsError ? (
            <Empty>
              <EmptyHeader>
                <EmptyMedia variant="icon">
                  <BookOpenIcon aria-hidden="true" />
                </EmptyMedia>
                <EmptyTitle>{t.assistant.noDocsTitle}</EmptyTitle>
                <EmptyDescription>{t.assistant.noDocsDescription}</EmptyDescription>
              </EmptyHeader>
              <EmptyContent>
                <Button type="button" onClick={() => setNoteOpen(true)}>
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
            <Card className="overflow-hidden py-0">
              <Table className="density-compact">
                <TableHeader>
                  <TableRow>
                    <TableHead>{t.assistant.kbTitleField}</TableHead>
                    <TableHead>{t.assistant.kbScopeField}</TableHead>
                    <TableHead>{t.settings.auditColTime}</TableHead>
                    <TableHead className="text-end">{t.common.delete}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {filteredDocs.map((doc) => (
                    <TableRow key={doc.id}>
                      <TableCell>
                        <Item size="xs" className="p-0">
                          <ItemMedia variant="icon" className="text-muted-foreground">
                            <FileTextIcon aria-hidden="true" />
                          </ItemMedia>
                          <ItemContent>
                            <ItemTitle>
                              <span>{doc.title}</span>
                              <Badge variant="outline">
                                {t.assistant.kbSourceTypes[doc.source_type]}
                              </Badge>
                            </ItemTitle>
                          </ItemContent>
                        </Item>
                      </TableCell>
                      <TableCell>
                        <Badge variant="secondary">
                          {doc.account_id
                            ? (accountMap.get(doc.account_id) ?? doc.account_id)
                            : t.assistant.kbGlobalScope}
                        </Badge>
                      </TableCell>
                      <TableCell className="tabular-nums">
                        {formatDateTime(doc.created_at, locale)}
                      </TableCell>
                      <TableCell className="text-end">
                        <Button
                          type="button"
                          variant="destructive"
                          size="icon-sm"
                          aria-label={t.common.delete}
                          onClick={() => setDeleteId(doc.id)}
                        >
                          <TrashIcon aria-hidden="true" />
                        </Button>
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </Card>
          )}
        </TabsContent>
      </Tabs>

      <ResponsiveDialog open={noteOpen} onOpenChange={setNoteOpen}>
        <ResponsiveDialogContent closeLabel={t.common.close}>
          <ResponsiveDialogHeader>
            <ResponsiveDialogTitle>{t.assistant.kbNoteDialogTitle}</ResponsiveDialogTitle>
            <ResponsiveDialogDescription>
              {t.assistant.kbNoteDialogDescription}
            </ResponsiveDialogDescription>
          </ResponsiveDialogHeader>
          <ResponsiveDialogBody>
            <form id="kb-note-form" onSubmit={handleCreateNote}>
              <FieldGroup>
                <Field>
                  <FieldLabel htmlFor="kb-title">{t.assistant.kbTitleField}</FieldLabel>
                  <Input
                    id="kb-title"
                    required
                    value={noteTitle}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={blockImeEnter}
                    onChange={(e) => setNoteTitle(e.target.value)}
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor="kb-scope">{t.assistant.kbScopeField}</FieldLabel>
                  <Select
                    items={scopeItems}
                    value={noteScope}
                    onValueChange={(v) => setNoteScope(v ?? null)}
                  >
                    <SelectTrigger id="kb-scope" className="w-full">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        {scopeItems.map((item) => (
                          <SelectItem key={item.value ?? "__global"} value={item.value}>
                            {item.label}
                          </SelectItem>
                        ))}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </Field>
                <Field>
                  <FieldLabel htmlFor="kb-content">{t.assistant.kbContentField}</FieldLabel>
                  <Textarea
                    id="kb-content"
                    required
                    rows={5}
                    value={noteContent}
                    onCompositionEnd={onCompositionEnd}
                    onChange={(e) => setNoteContent(e.target.value)}
                  />
                </Field>
              </FieldGroup>
            </form>
          </ResponsiveDialogBody>
          <ResponsiveDialogFooter showCloseButton closeLabel={t.common.close}>
            <Button
              type="submit"
              form="kb-note-form"
              variant="brand"
              disabled={savingNote || !noteTitle.trim() || !noteContent.trim()}
            >
              {savingNote ? <Spinner data-icon="inline-start" /> : null}
              <span>{t.common.create}</span>
            </Button>
          </ResponsiveDialogFooter>
        </ResponsiveDialogContent>
      </ResponsiveDialog>

      <AlertDialog open={deleteId !== null} onOpenChange={(open) => !open && setDeleteId(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t.common.confirmDeleteTitle}</AlertDialogTitle>
            <AlertDialogDescription>{t.common.confirmDeleteDescription}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t.common.cancel}</AlertDialogCancel>
            <AlertDialogAction variant="destructive" onClick={() => void confirmDelete()}>
              {t.common.delete}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}
