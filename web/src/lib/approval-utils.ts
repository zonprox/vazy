import type { ApprovalDTO } from "@/lib/api";

export function isApprovalTextEditableAction(actionType: ApprovalDTO["action_type"]): boolean {
  return (
    actionType === "send_reply" ||
    actionType === "quote_reply" ||
    actionType === "create_poll" ||
    actionType === "create_note" ||
    actionType === "create_reminder" ||
    actionType === "send_link"
  );
}

export function getApprovalStringField(
  payload: Record<string, unknown>,
  ...keys: string[]
): string {
  for (const key of keys) {
    const val = payload[key];
    if (typeof val === "string" && val.trim().length > 0) {
      return val;
    }
  }
  return "";
}

export function getApprovalStringListField(
  payload: Record<string, unknown>,
  key: string,
): string[] {
  const val = payload[key];
  if (!Array.isArray(val)) return [];
  return val.filter((entry): entry is string => typeof entry === "string" && entry.trim().length > 0);
}

export function extractApprovalDraftText(item: ApprovalDTO): string {
  const { payload, action_type: actionType } = item;
  if (actionType === "create_poll") {
    return getApprovalStringField(payload, "question", "title", "text");
  }
  if (
    actionType === "create_note" ||
    actionType === "create_reminder" ||
    actionType === "send_link"
  ) {
    return getApprovalStringField(payload, "title", "text", "note");
  }
  if (actionType === "add_reaction") {
    return getApprovalStringField(payload, "icon", "reaction", "r_icon");
  }
  if (actionType === "create_task" || actionType === "update_task") {
    return getApprovalStringField(payload, "title", "description", "note", "text");
  }
  return getApprovalStringField(payload, "text", "title", "note", "question");
}

export function extractApprovalPreviewText(item: ApprovalDTO): string {
  return extractApprovalDraftText(item) || item.source_quote || item.action_type;
}
