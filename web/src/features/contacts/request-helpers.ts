import type { ZaloFriendRequestDTO } from "../../lib/api-zalo.ts";

export type FriendRequestAction = "accept" | "reject" | "undo" | "send";

interface GroupedFriendRequests {
  received: ZaloFriendRequestDTO[];
  sent: ZaloFriendRequestDTO[];
  recommendations: ZaloFriendRequestDTO[];
}

const RESOLVED_FRIEND_EVENT_SUB_TYPES = new Set([
  "accept",
  "reject",
  "undo",
  "undo_request",
  "reject_request",
  "add",
]);

export function sanitizeFriendRequestMessage(raw?: string | null): string {
  const trimmed = (raw ?? "").trim();
  if (!trimmed) return "";
  if (trimmed.startsWith("{") || trimmed.startsWith("[")) {
    try {
      const parsed: unknown = JSON.parse(trimmed);
      if (parsed !== null && typeof parsed === "object") {
        return "";
      }
    } catch {
      // Malformed JSON or plain text starting with '{'/'[' — preserve trimmed text.
    }
  }
  return trimmed;
}

export function isIncomingFriendRequest(
  req: Pick<ZaloFriendRequestDTO, "direction" | "type">,
): boolean {
  return req.direction === "received" || req.type === 2;
}

export function groupFriendRequests(
  requests: readonly ZaloFriendRequestDTO[],
): GroupedFriendRequests {
  const received: ZaloFriendRequestDTO[] = [];
  const sent: ZaloFriendRequestDTO[] = [];
  const recommendations: ZaloFriendRequestDTO[] = [];

  const receivedIds = new Set<string>();
  const sentIds = new Set<string>();
  const recommendationIds = new Set<string>();

  for (const req of requests) {
    if (isIncomingFriendRequest(req)) {
      if (!receivedIds.has(req.user_id)) {
        receivedIds.add(req.user_id);
        received.push(req);
      }
    } else if (req.direction === "sent") {
      if (!sentIds.has(req.user_id)) {
        sentIds.add(req.user_id);
        sent.push(req);
      }
    }
  }

  for (const req of requests) {
    if (isIncomingFriendRequest(req) || req.direction === "sent") {
      continue;
    }
    if (
      receivedIds.has(req.user_id) ||
      sentIds.has(req.user_id) ||
      recommendationIds.has(req.user_id)
    ) {
      continue;
    }
    recommendationIds.add(req.user_id);
    recommendations.push(req);
  }

  return { received, sent, recommendations };
}

export function removeResolvedRequest(
  requests: readonly ZaloFriendRequestDTO[],
  userId: string,
  action: FriendRequestAction,
): ZaloFriendRequestDTO[] {
  return requests.filter((req) => {
    if (req.user_id !== userId) return true;
    if (action === "accept" || action === "reject") {
      return !(isIncomingFriendRequest(req) || req.direction === "recommendation");
    }
    if (action === "undo") {
      return req.direction !== "sent";
    }
    return !(req.direction === "recommendation" && !isIncomingFriendRequest(req));
  });
}

export function isResolvedFriendEventSubType(subType: string): boolean {
  return RESOLVED_FRIEND_EVENT_SUB_TYPES.has(subType);
}

export function extractNonSelfFriendEventUids(
  payload: Record<string, unknown>,
  selfUid?: string,
): string[] {
  const out: string[] = [];
  const seen = new Set<string>();
  for (const key of ["target_uid", "thread_id", "actor_uid"] as const) {
    const val = payload[key];
    if (typeof val === "string" && val !== "" && val !== selfUid && !seen.has(val)) {
      seen.add(val);
      out.push(val);
    }
  }
  return out;
}

export function pruneFriendRequestsByUids(
  requests: readonly ZaloFriendRequestDTO[],
  candidateUids: readonly string[],
): readonly ZaloFriendRequestDTO[] {
  if (candidateUids.length === 0 || requests.length === 0) {
    return requests;
  }
  const uidSet = new Set(candidateUids);
  let changed = false;
  const next: ZaloFriendRequestDTO[] = [];
  for (const req of requests) {
    if (uidSet.has(req.user_id)) {
      changed = true;
      continue;
    }
    next.push(req);
  }
  return changed ? next : requests;
}
