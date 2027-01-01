import assert from "node:assert/strict";
import { describe, it } from "node:test";
import type { ZaloFriendRequestDTO } from "../src/lib/api-zalo.ts";
import {
  extractNonSelfFriendEventUids,
  groupFriendRequests,
  isIncomingFriendRequest,
  isResolvedFriendEventSubType,
  pruneFriendRequestsByUids,
  removeResolvedRequest,
  sanitizeFriendRequestMessage,
} from "../src/features/contacts/request-helpers.ts";

function makeRequest(
  overrides: Partial<ZaloFriendRequestDTO> & Pick<ZaloFriendRequestDTO, "user_id" | "direction">,
): ZaloFriendRequestDTO {
  return {
    account_id: "acc-1",
    display_name: overrides.user_id,
    avatar_url: "",
    message: "",
    source: 0,
    is_seen: false,
    created_at: 1_700_000_000,
    ...overrides,
  };
}

describe("friend request helpers", () => {
  it("classifies direction=received and type=2 as incoming requests", () => {
    assert.equal(isIncomingFriendRequest({ direction: "received" }), true);
    assert.equal(isIncomingFriendRequest({ direction: "recommendation", type: 2 }), true);
    assert.equal(isIncomingFriendRequest({ direction: "sent", type: 0 }), false);
    assert.equal(isIncomingFriendRequest({ direction: "recommendation", type: 1 }), false);
    assert.equal(isIncomingFriendRequest({ direction: "recommendation" }), false);
  });

  it("groups incoming, sent, and recommendations while deduplicating user_id across sections", () => {
    const items: ZaloFriendRequestDTO[] = [
      makeRequest({
        user_id: "u-incoming-dup",
        direction: "recommendation",
        type: 1,
        display_name: "Dup Recommendation First",
      }),
      makeRequest({
        user_id: "u-sent-dup",
        direction: "recommendation",
        type: 1,
        display_name: "Sent Recommendation First",
      }),
      makeRequest({
        user_id: "u-incoming-1",
        direction: "received",
        type: 2,
        display_name: "Minh Incoming",
      }),
      makeRequest({
        user_id: "u-incoming-dup",
        direction: "recommendation",
        type: 2,
        display_name: "Lan Type2 Incoming",
      }),
      makeRequest({
        user_id: "u-incoming-1",
        direction: "received",
        type: 2,
        display_name: "Minh Duplicate",
      }),
      makeRequest({
        user_id: "u-sent-dup",
        direction: "sent",
        type: 0,
        display_name: "Tuan Sent",
      }),
      makeRequest({
        user_id: "u-rec-1",
        direction: "recommendation",
        type: 1,
        display_name: "An Suggestion",
      }),
      makeRequest({
        user_id: "u-rec-1",
        direction: "recommendation",
        type: 1,
        display_name: "An Suggestion Duplicate",
      }),
    ];

    const grouped = groupFriendRequests(items);
    assert.deepEqual(
      grouped.received.map((r) => r.user_id),
      ["u-incoming-1", "u-incoming-dup"],
    );
    assert.deepEqual(
      grouped.sent.map((r) => r.user_id),
      ["u-sent-dup"],
    );
    assert.deepEqual(
      grouped.recommendations.map((r) => r.user_id),
      ["u-rec-1"],
    );
  });

  it("removes resolved requests cleanly per action type", () => {
    const items: ZaloFriendRequestDTO[] = [
      makeRequest({ user_id: "u-1", direction: "received", type: 2 }),
      makeRequest({ user_id: "u-1", direction: "recommendation", type: 1 }),
      makeRequest({ user_id: "u-2", direction: "recommendation", type: 2 }),
      makeRequest({ user_id: "u-3", direction: "sent", type: 0 }),
      makeRequest({ user_id: "u-4", direction: "recommendation", type: 1 }),
    ];

    const afterAccept = removeResolvedRequest(items, "u-1", "accept");
    assert.deepEqual(
      afterAccept.map((r) => `${r.direction}:${r.user_id}`),
      ["recommendation:u-2", "sent:u-3", "recommendation:u-4"],
    );

    const afterReject = removeResolvedRequest(afterAccept, "u-2", "reject");
    assert.deepEqual(
      afterReject.map((r) => `${r.direction}:${r.user_id}`),
      ["sent:u-3", "recommendation:u-4"],
    );

    const afterUndo = removeResolvedRequest(afterReject, "u-3", "undo");
    assert.deepEqual(
      afterUndo.map((r) => `${r.direction}:${r.user_id}`),
      ["recommendation:u-4"],
    );

    const afterSend = removeResolvedRequest(afterUndo, "u-4", "send");
    assert.deepEqual(afterSend, []);

    // Sending a request does not strip an incoming type=2 entry with the same user_id.
    const defensive = removeResolvedRequest(
      [makeRequest({ user_id: "u-5", direction: "recommendation", type: 2 })],
      "u-5",
      "send",
    );
    assert.equal(defensive.length, 1);
  });

  it("extracts non-self friend event UIDs and prunes matching requests", () => {
    assert.equal(isResolvedFriendEventSubType("accept"), true);
    assert.equal(isResolvedFriendEventSubType("reject"), true);
    assert.equal(isResolvedFriendEventSubType("undo"), true);
    assert.equal(isResolvedFriendEventSubType("undo_request"), true);
    assert.equal(isResolvedFriendEventSubType("reject_request"), true);
    assert.equal(isResolvedFriendEventSubType("add"), true);
    assert.equal(isResolvedFriendEventSubType("request"), false);

    const uids = extractNonSelfFriendEventUids(
      {
        target_uid: "1001",
        thread_id: "u-req-2",
        actor_uid: "u-req-2",
      },
      "1001",
    );
    assert.deepEqual(uids, ["u-req-2"]);

    const initial: ZaloFriendRequestDTO[] = [
      makeRequest({ user_id: "u-req-1", direction: "received", type: 2 }),
      makeRequest({ user_id: "u-req-2", direction: "sent", type: 0 }),
    ];
    const unchanged = pruneFriendRequestsByUids(initial, ["u-other"]);
    assert.equal(unchanged, initial);

    const pruned = pruneFriendRequestsByUids(initial, uids);
    assert.deepEqual(
      pruned.map((r) => r.user_id),
      ["u-req-1"],
    );
  });

  it("strips raw JSON payloads from friend request messages while preserving human text", () => {
    assert.equal(sanitizeFriendRequestMessage(undefined), "");
    assert.equal(sanitizeFriendRequestMessage(null), "");
    assert.equal(sanitizeFriendRequestMessage("   "), "");
    assert.equal(
      sanitizeFriendRequestMessage('{"suggestionType":55,"enable_chat_suggestion":0}'),
      "",
    );
    assert.equal(sanitizeFriendRequestMessage('  [1, 2, 3]  '), "");
    assert.equal(
      sanitizeFriendRequestMessage("  Xin chào, kết bạn nhé!  "),
      "Xin chào, kết bạn nhé!",
    );
    assert.equal(sanitizeFriendRequestMessage("[Zalo] Mình là An"), "[Zalo] Mình là An");
    assert.equal(sanitizeFriendRequestMessage("{not valid json"), "{not valid json");
  });
});
