import {
  CheckIcon,
  CornerDownLeftIcon,
  PencilIcon,
  RefreshCwIcon,
  SendIcon,
  SparklesIcon,
  XIcon,
} from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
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

interface CopilotDockProps {
  approvals: ApprovalDTO[];
  busyApprovalId: string | null;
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

export function extractApprovalDraftText(item: ApprovalDTO): string {
  if (typeof item.payload.text === "string") return item.payload.text;
  if (typeof item.payload.title === "string") return item.payload.title;
  return item.source_quote || item.action_type;
}

export function CopilotDock({
  approvals,
  busyApprovalId,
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

  const hasApprovals = approvals.length > 0;
  const hasSuggestionsSection = drafting || suggestions.length > 0;

  if (!hasApprovals && !hasSuggestionsSection) {
    return null;
  }

  return (
    <>
      <ScrollArea className="max-h-52 shrink-0 bg-surface">
        <div className="flex flex-col gap-3 px-4 py-3">
        {/* Section 1: Pending Copilot Approval Drafts */}
        {hasApprovals ? (
          <div className="flex flex-col gap-2">
            <div className="flex items-center justify-between gap-2">
              <div className="flex items-center gap-1.5 text-xs font-medium text-foreground">
                <SparklesIcon className="size-3.5 text-brand" aria-hidden="true" />
                <span>{t.inbox.pendingDraftsTitle}</span>
              </div>
              <Badge variant="secondary" className="tabular-nums">
                {interpolate(t.inbox.pendingDraftsCount, {
                  count: formatNumber(approvals.length, locale),
                })}
              </Badge>
            </div>

            <ItemGroup className="gap-2">
              {approvals.map((item) => {
                const draftText = extractApprovalDraftText(item);
                const canEdit =
                  item.action_type === "send_reply" || item.action_type === "quote_reply";
                const isEditing = editingApprovalId === item.id;
                const isBusy = busyApprovalId === item.id;

                return (
                  <Item
                    key={item.id}
                    role="listitem"
                    variant="outline"
                    size="sm"
                    className="flex-col items-stretch gap-2"
                  >
                    <ItemHeader>
                      <div className="flex flex-wrap items-center gap-1.5">
                        <Badge variant="outline" className="font-mono">
                          {item.short_code}
                        </Badge>
                        <Badge variant="secondary">
                          {t.approvals.actionTypes[item.action_type]}
                        </Badge>
                      </div>
                      <span className="text-xs text-muted-foreground tabular-nums">
                        {formatPercent(item.confidence, locale)}
                      </span>
                    </ItemHeader>

                    <ItemContent className="min-w-0">
                      {item.source_quote ? (
                        <ItemDescription className="line-clamp-1 text-xs">
                          {interpolate(t.inbox.aiDraftForMessageLabel, {
                            text: item.source_quote,
                          })}
                        </ItemDescription>
                      ) : null}

                      {isEditing ? (
                        <Textarea
                          rows={2}
                          value={editingApprovalText}
                          onChange={(e) => onEditingApprovalChange(item.id, e.target.value)}
                          aria-label={t.approvals.editDraftLabel}
                        />
                      ) : (
                        <p className="whitespace-pre-wrap break-normal wrap-break-word text-sm text-foreground">
                          {draftText}
                        </p>
                      )}
                    </ItemContent>

                    <ItemFooter className="justify-end">
                      <ItemActions className="flex-wrap justify-end gap-1.5">
                        {isEditing ? (
                          <>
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
                              {isBusy ? (
                                <Spinner data-icon="inline-start" />
                              ) : (
                                <CheckIcon data-icon="inline-start" aria-hidden="true" />
                              )}
                              <span>{t.approvals.approveSend}</span>
                            </Button>
                          </>
                        ) : (
                          <>
                            <Button
                              type="button"
                              variant="ghost"
                              size="xs"
                              disabled={isBusy}
                              onClick={() => onRejectDraft(item)}
                            >
                              <XIcon data-icon="inline-start" aria-hidden="true" />
                              <span>{t.approvals.reject}</span>
                            </Button>
                            {canEdit ? (
                              <>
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
                              </>
                            ) : null}
                            <Button
                              type="button"
                              variant="brand"
                              size="xs"
                              disabled={isBusy}
                              onClick={() => onApproveDraft(item)}
                            >
                              {isBusy ? (
                                <Spinner data-icon="inline-start" />
                              ) : (
                                <CheckIcon data-icon="inline-start" aria-hidden="true" />
                              )}
                              <span>{t.approvals.approveSend}</span>
                            </Button>
                          </>
                        )}
                      </ItemActions>
                    </ItemFooter>
                  </Item>
                );
              })}
            </ItemGroup>
          </div>
        ) : null}

        {hasApprovals && hasSuggestionsSection ? <Separator /> : null}

        {/* Section 2: Interactive AI Copilot Suggestions */}
        {hasSuggestionsSection ? (
          <div className="flex flex-col gap-2">
            <div className="flex items-center justify-between gap-2">
              <div className="flex min-w-0 items-center gap-1.5 text-xs font-medium text-foreground">
                <SparklesIcon className="size-3.5 shrink-0 text-brand" aria-hidden="true" />
                <span className="truncate">{t.inbox.aiSuggestionsTitle}</span>
                {!drafting && suggestions.length > 0 ? (
                  <Badge variant="secondary" className="tabular-nums">
                    {interpolate(t.inbox.aiSuggestionsCount, {
                      count: formatNumber(suggestions.length, locale),
                    })}
                  </Badge>
                ) : null}
              </div>

              <div className="flex shrink-0 items-center gap-1">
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
            </div>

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
                      role="listitem"
                      variant="outline"
                      size="sm"
                      className="flex-col items-stretch gap-2"
                    >
                      <ItemContent className="min-w-0 gap-1.5">
                        {suggestion.label ? (
                          <div className="flex items-center gap-1.5">
                            <Badge variant="secondary">{suggestion.label}</Badge>
                          </div>
                        ) : null}
                        <p className="whitespace-pre-wrap break-normal wrap-break-word text-sm text-foreground">
                          {suggestion.text}
                        </p>
                      </ItemContent>
                      <ItemFooter className="justify-end">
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
            <InputGroup>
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
      <Separator />
    </>
  );
}
