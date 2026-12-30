import * as React from "react";
import { cn } from "cn";
import {
  CheckIcon,
  ChevronDownIcon,
  CornerDownLeftIcon,
  PencilIcon,
  RefreshCwIcon,
  SendIcon,
  SparklesIcon,
  XIcon,
} from "lucide-react";
import { CopyButton } from "@/components/copy-button";
import { FormattedMessageContent } from "@/components/formatted-message-content";
import { Badge } from "@/components/ui/badge";
import { Bubble, BubbleContent } from "@/components/ui/bubble";
import { Button } from "@/components/ui/button";
import { ButtonGroup } from "@/components/ui/button-group";
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from "@/components/ui/collapsible";
import { Field, FieldLabel } from "@/components/ui/field";
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupInput,
} from "@/components/ui/input-group";
import {
  Item,
  ItemActions,
  ItemContent,
  ItemDescription,
  ItemFooter,
  ItemGroup,
  ItemHeader,
} from "@/components/ui/item";
import { Kbd, KbdGroup } from "@/components/ui/kbd";
import { Marker, MarkerContent, MarkerIcon } from "@/components/ui/marker";
import { ScrollArea } from "@/components/ui/scroll-area";
import { Separator } from "@/components/ui/separator";
import { Spinner } from "@/components/ui/spinner";
import { Textarea } from "@/components/ui/textarea";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { Trace, TraceIcon, TraceLine, TraceTitle } from "@/components/ui/trace";
import { useImeEnterGuard } from "@/hooks/use-ime-enter-guard";
import { interpolate, useI18n } from "@/i18n/context";
import { formatNumber, formatPercent } from "@/i18n/formatters";
import type { ApprovalDTO, MessageDTO, ReplySuggestionDTO } from "@/lib/api";
import {
  extractApprovalPreviewText,
  isApprovalTextEditableAction,
} from "@/lib/approval-utils";
import { SUBMIT_SHORTCUT_KEYS } from "@/lib/shortcuts";

export type BusyApprovalState = { id: string; action: "approve" | "reject" } | null;

interface CopilotDockProps {
  approvals: ApprovalDTO[];
  busyApproval: BusyApprovalState;
  editingApprovalId: string | null;
  editingApprovalText: string;
  onEditingApprovalChange: (id: string | null, text: string) => void;
  onApproveDraft: (item: ApprovalDTO, editedText?: string) => void;
  onRejectDraft: (item: ApprovalDTO) => void;
  onLoadApprovalToComposer: (item: ApprovalDTO) => void;
  suggestions: ReplySuggestionDTO[];
  drafting: boolean;
  draftTarget: MessageDTO | null;
  instruction: string;
  onInstructionChange: (next: string) => void;
  sendingSuggestionId: string | null;
  onRegenerateSuggestions: () => void;
  onDismissSuggestions: () => void;
  onUseSuggestion: (suggestion: ReplySuggestionDTO) => void;
  onSendSuggestion: (suggestion: ReplySuggestionDTO) => void;
}

export const CopilotDock = React.memo(function CopilotDock({
  approvals,
  busyApproval,
  editingApprovalId,
  editingApprovalText,
  onEditingApprovalChange,
  onApproveDraft,
  onRejectDraft,
  onLoadApprovalToComposer,
  suggestions,
  drafting,
  draftTarget,
  instruction,
  onInstructionChange,
  sendingSuggestionId,
  onRegenerateSuggestions,
  onDismissSuggestions,
  onUseSuggestion,
  onSendSuggestion,
}: CopilotDockProps) {
  const { locale, t } = useI18n();
  const { onCompositionEnd, isImeComposing } = useImeEnterGuard();
  const [expanded, setExpanded] = React.useState(true);

  const hasApprovals = approvals.length > 0;
  const hasSuggestionsSection = drafting || suggestions.length > 0;
  const prevApprovalsCountRef = React.useRef(approvals.length);

  React.useEffect(() => {
    const prevCount = prevApprovalsCountRef.current;
    prevApprovalsCountRef.current = approvals.length;
    if (
      (prevCount === 0 && approvals.length > 0) ||
      drafting ||
      suggestions.length > 0 ||
      editingApprovalId !== null
    ) {
      setExpanded(true);
    }
  }, [approvals.length, drafting, suggestions.length, editingApprovalId]);

  if (!hasApprovals && !hasSuggestionsSection) {
    return null;
  }

  const headerTitle = hasApprovals ? t.inbox.pendingDraftsTitle : t.inbox.aiSuggestionsTitle;

  return (
    <Collapsible
      open={expanded}
      onOpenChange={setExpanded}
      className="flex min-w-0 shrink-0 flex-col bg-surface"
    >
      {/* Pinned Dock Header Bar */}
      <div className="flex min-w-0 items-center justify-between gap-2 px-4 py-2">
        <Marker className="w-auto min-w-0 gap-1.5 text-xs font-medium text-foreground">
          <MarkerIcon className="text-brand-text">
            <SparklesIcon aria-hidden="true" />
          </MarkerIcon>
          <MarkerContent className="flex min-w-0 flex-wrap items-center gap-1.5">
            <span className="truncate">{headerTitle}</span>
            {hasApprovals ? (
              <Badge variant="secondary" className="tabular-nums">
                {interpolate(t.inbox.pendingDraftsCount, {
                  count: formatNumber(approvals.length, locale),
                })}
              </Badge>
            ) : !drafting && suggestions.length > 0 ? (
              <Badge variant="secondary" className="tabular-nums">
                {interpolate(t.inbox.aiSuggestionsCount, {
                  count: formatNumber(suggestions.length, locale),
                })}
              </Badge>
            ) : null}
          </MarkerContent>
        </Marker>

        <div className="flex shrink-0 items-center gap-1">
          {hasSuggestionsSection && !hasApprovals ? (
            <Tooltip>
              <TooltipTrigger
                render={
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-xs"
                    aria-label={t.inbox.aiDismissSuggestions}
                    onClick={onDismissSuggestions}
                  />
                }
              >
                <XIcon aria-hidden="true" />
              </TooltipTrigger>
              <TooltipContent>{t.inbox.aiDismissSuggestions}</TooltipContent>
            </Tooltip>
          ) : null}

          <Tooltip>
            <TooltipTrigger
              render={
                <CollapsibleTrigger
                  render={
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon-xs"
                      aria-label={expanded ? t.common.collapse : t.common.expand}
                    />
                  }
                />
              }
            >
              <ChevronDownIcon
                aria-hidden="true"
                className={cn(
                  "transition-transform duration-150 motion-reduce:transition-none",
                  !expanded && "-rotate-90",
                )}
              />
            </TooltipTrigger>
            <TooltipContent>{expanded ? t.common.collapse : t.common.expand}</TooltipContent>
          </Tooltip>
        </div>
      </div>

      <CollapsibleContent className="min-w-0">
        <ScrollArea className="max-h-52 sm:max-h-56" viewportClassName="scroll-fade-y">
          <div className="flex min-w-0 flex-col gap-2 px-3 pt-0.5 pb-2 sm:px-4 sm:pb-2.5">
            {/* Section 1: Pending Copilot Approval Drafts */}
            {hasApprovals ? (
              <ItemGroup className="gap-2">
                {approvals.map((item) => {
                  const draftText = extractApprovalPreviewText(item);
                  const canEditText = isApprovalTextEditableAction(item.action_type);
                  const canLoadInComposer =
                    item.action_type === "send_reply" || item.action_type === "quote_reply";
                  const isEditing = editingApprovalId === item.id;
                  const isBusy = busyApproval?.id === item.id;
                  const isApproving = isBusy && busyApproval?.action === "approve";
                  const isRejecting = isBusy && busyApproval?.action === "reject";

                  return (
                    <Item
                      key={item.id}
                      variant="card"
                      size="xs"
                      className="gap-1.5 sm:gap-2"
                    >
                      <ItemHeader>
                        <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                          <Badge variant="outline" className="gap-0 font-mono">
                            <span aria-hidden="true">#</span>
                            <span>{item.short_code}</span>
                          </Badge>
                          <CopyButton
                            value={`#${item.short_code}`}
                            label={t.approvals.copyCodeAction}
                            size="icon-xs"
                          />
                          <Badge variant="secondary">
                            {t.approvals.actionTypes[item.action_type]}
                          </Badge>
                        </div>
                        <Badge variant="muted" className="tabular-nums">
                          {formatPercent(item.confidence, locale)}
                        </Badge>
                      </ItemHeader>

                      <ItemContent className="basis-full gap-1.5 sm:gap-2">
                        {item.source_quote ? (
                          <ItemDescription className="line-clamp-1 text-xs">
                            {interpolate(t.inbox.aiDraftForMessageLabel, {
                              text: item.source_quote,
                            })}
                          </ItemDescription>
                        ) : null}

                        {isEditing ? (
                          <Field data-disabled={isBusy || undefined}>
                            <FieldLabel htmlFor={`approval-edit-${item.id}`} className="sr-only">
                              {t.approvals.editDraftLabel}
                            </FieldLabel>
                            <Textarea
                              id={`approval-edit-${item.id}`}
                              rows={2}
                              className="max-h-36"
                              disabled={isBusy}
                              value={editingApprovalText}
                              onCompositionEnd={onCompositionEnd}
                              onKeyDown={(e) => {
                                if (e.key === "Escape" && !isImeComposing(e) && !isBusy) {
                                  e.preventDefault();
                                  onEditingApprovalChange(null, "");
                                  return;
                                }
                                if (
                                  e.key === "Enter" &&
                                  (e.metaKey || e.ctrlKey) &&
                                  !isImeComposing(e) &&
                                  !isBusy &&
                                  editingApprovalText.trim()
                                ) {
                                  e.preventDefault();
                                  onApproveDraft(item, editingApprovalText.trim());
                                }
                              }}
                              onChange={(e) => onEditingApprovalChange(item.id, e.target.value)}
                            />
                          </Field>
                        ) : (
                          <Bubble variant="muted" align="start" className="max-w-full">
                            <BubbleContent>
                              <FormattedMessageContent text={draftText} />
                            </BubbleContent>
                          </Bubble>
                        )}
                      </ItemContent>

                      <ItemFooter className="gap-1.5 pt-0.5">
                        {isEditing ? (
                          <>
                            <KbdGroup className="hidden sm:inline-flex">
                              {SUBMIT_SHORTCUT_KEYS.map((key) => (
                                <Kbd key={key}>{key}</Kbd>
                              ))}
                            </KbdGroup>
                            <ItemActions className="ms-auto flex-wrap justify-end gap-1.5">
                              <Button
                                type="button"
                                variant="ghost"
                                size="xs"
                                disabled={isBusy}
                                onClick={() => onEditingApprovalChange(null, "")}
                              >
                                {t.common.cancel}
                              </Button>
                              <Button
                                type="button"
                                variant="brand"
                                size="xs"
                                disabled={isBusy || !editingApprovalText.trim()}
                                onClick={() => onApproveDraft(item, editingApprovalText.trim())}
                              >
                                {isApproving ? (
                                  <Spinner data-icon="inline-start" />
                                ) : (
                                  <CheckIcon data-icon="inline-start" aria-hidden="true" />
                                )}
                                <span>{t.approvals.approveSend}</span>
                              </Button>
                            </ItemActions>
                          </>
                        ) : (
                          <>
                            {canLoadInComposer && canEditText ? (
                              <ButtonGroup>
                                <Button
                                  type="button"
                                  variant="outline"
                                  size="xs"
                                  disabled={isBusy}
                                  onClick={() => onLoadApprovalToComposer(item)}
                                >
                                  <CornerDownLeftIcon
                                    data-icon="inline-start"
                                    aria-hidden="true"
                                  />
                                  <span>{t.inbox.aiUseInComposerAction}</span>
                                </Button>
                                <Button
                                  type="button"
                                  variant="outline"
                                  size="xs"
                                  disabled={isBusy}
                                  onClick={() => onEditingApprovalChange(item.id, draftText)}
                                >
                                  <PencilIcon data-icon="inline-start" aria-hidden="true" />
                                  <span>{t.inbox.draftEditInComposer}</span>
                                </Button>
                              </ButtonGroup>
                            ) : canEditText ? (
                              <Button
                                type="button"
                                variant="outline"
                                size="xs"
                                disabled={isBusy}
                                onClick={() => onEditingApprovalChange(item.id, draftText)}
                              >
                                <PencilIcon data-icon="inline-start" aria-hidden="true" />
                                <span>{t.inbox.draftEditInComposer}</span>
                              </Button>
                            ) : null}

                            <ItemActions className="w-full justify-between gap-1.5 sm:ms-auto sm:w-auto sm:justify-end">
                              <Button
                                type="button"
                                variant="destructive"
                                size="xs"
                                disabled={isBusy}
                                onClick={() => onRejectDraft(item)}
                              >
                                {isRejecting ? (
                                  <Spinner data-icon="inline-start" />
                                ) : (
                                  <XIcon data-icon="inline-start" aria-hidden="true" />
                                )}
                                <span>{t.approvals.reject}</span>
                              </Button>

                              <Button
                                type="button"
                                variant="brand"
                                size="xs"
                                disabled={isBusy}
                                onClick={() => onApproveDraft(item)}
                              >
                                {isApproving ? (
                                  <Spinner data-icon="inline-start" />
                                ) : (
                                  <CheckIcon data-icon="inline-start" aria-hidden="true" />
                                )}
                                <span>{t.approvals.approveSend}</span>
                              </Button>
                            </ItemActions>
                          </>
                        )}
                      </ItemFooter>
                    </Item>
                  );
                })}
              </ItemGroup>
            ) : null}

            {hasApprovals && hasSuggestionsSection ? <Separator /> : null}

            {/* Section 2: Interactive AI Copilot Suggestions */}
            {hasSuggestionsSection ? (
              <div className="flex min-w-0 flex-col gap-2">
                {hasApprovals ? (
                  <div className="flex items-center justify-between gap-2">
                    <Marker className="w-auto min-w-0 gap-1.5 text-xs font-medium text-foreground">
                      <MarkerIcon className="text-brand-text">
                        <SparklesIcon aria-hidden="true" />
                      </MarkerIcon>
                      <MarkerContent className="flex min-w-0 items-center gap-1.5">
                        <span className="truncate">{t.inbox.aiSuggestionsTitle}</span>
                        {!drafting && suggestions.length > 0 ? (
                          <Badge variant="secondary" className="tabular-nums">
                            {interpolate(t.inbox.aiSuggestionsCount, {
                              count: formatNumber(suggestions.length, locale),
                            })}
                          </Badge>
                        ) : null}
                      </MarkerContent>
                    </Marker>

                    <Tooltip>
                      <TooltipTrigger
                        render={
                          <Button
                            type="button"
                            variant="ghost"
                            size="icon-xs"
                            aria-label={t.inbox.aiDismissSuggestions}
                            onClick={onDismissSuggestions}
                          />
                        }
                      >
                        <XIcon aria-hidden="true" />
                      </TooltipTrigger>
                      <TooltipContent>{t.inbox.aiDismissSuggestions}</TooltipContent>
                    </Tooltip>
                  </div>
                ) : null}

                {draftTarget?.content_text ? (
                  <p className="truncate text-xs text-muted-foreground">
                    {interpolate(t.inbox.aiDraftForMessageLabel, {
                      text: draftTarget.content_text,
                    })}
                  </p>
                ) : null}

                {drafting ? (
                  <Trace role="status" aria-live="polite">
                    <TraceLine status="running">
                      <TraceIcon>
                        <SparklesIcon aria-hidden="true" />
                      </TraceIcon>
                      <TraceTitle>{t.inbox.aiDraftingNotice}</TraceTitle>
                    </TraceLine>
                  </Trace>
                ) : suggestions.length > 0 ? (
                  <ItemGroup className="gap-2">
                    {suggestions.map((suggestion) => {
                      const isSendingThis = sendingSuggestionId === suggestion.id;
                      const anyBusy = sendingSuggestionId !== null;
                      return (
                        <Item
                          key={suggestion.id}
                          variant="card"
                          size="xs"
                          className="gap-2"
                        >
                          <ItemContent className="basis-full gap-1.5">
                            {suggestion.label ? (
                              <div className="flex items-center gap-1.5">
                                <Badge variant="secondary">{suggestion.label}</Badge>
                              </div>
                            ) : null}
                            <Bubble variant="muted" align="start" className="max-w-full">
                              <BubbleContent>
                                <FormattedMessageContent text={suggestion.text} />
                              </BubbleContent>
                            </Bubble>
                          </ItemContent>
                          <ItemFooter className="justify-end pt-0.5">
                            <ItemActions className="flex-wrap justify-end gap-1.5">
                              <Button
                                type="button"
                                variant="outline"
                                size="xs"
                                disabled={anyBusy}
                                onClick={() => onUseSuggestion(suggestion)}
                              >
                                <CornerDownLeftIcon data-icon="inline-start" aria-hidden="true" />
                                <span>{t.inbox.aiUseSuggestionAction}</span>
                              </Button>
                              <Button
                                type="button"
                                variant="brand"
                                size="xs"
                                disabled={anyBusy}
                                onClick={() => onSendSuggestion(suggestion)}
                              >
                                {isSendingThis ? (
                                  <Spinner data-icon="inline-start" />
                                ) : (
                                  <SendIcon data-icon="inline-start" aria-hidden="true" />
                                )}
                                <span>{t.inbox.aiSendSuggestionAction}</span>
                              </Button>
                            </ItemActions>
                          </ItemFooter>
                        </Item>
                      );
                    })}
                  </ItemGroup>
                ) : null}

                {/* Refine & Regenerate Bar */}
                <InputGroup data-disabled={drafting ? "true" : undefined}>
                  <InputGroupInput
                    value={instruction}
                    onChange={(e) => onInstructionChange(e.target.value)}
                    onCompositionEnd={onCompositionEnd}
                    onKeyDown={(e) => {
                      if (e.key === "Enter" && !isImeComposing(e)) {
                        e.preventDefault();
                        if (!drafting) onRegenerateSuggestions();
                      }
                    }}
                    placeholder={t.inbox.aiRefinePlaceholder}
                    aria-label={t.inbox.aiRefinePlaceholder}
                    disabled={drafting}
                  />
                  <InputGroupAddon align="inline-end">
                    <InputGroupButton
                      type="button"
                      variant="ghost"
                      size="xs"
                      disabled={drafting}
                      onClick={onRegenerateSuggestions}
                    >
                      {drafting ? (
                        <Spinner data-icon="inline-start" />
                      ) : (
                        <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
                      )}
                      <span>{t.inbox.aiRegenerateAction}</span>
                    </InputGroupButton>
                  </InputGroupAddon>
                </InputGroup>
              </div>
            ) : null}
          </div>
        </ScrollArea>
      </CollapsibleContent>
      <Separator />
    </Collapsible>
  );
});
