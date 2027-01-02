package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"vazy/internal/zalo/antiban"
	"vazy/internal/zalo/auth"
	"vazy/internal/zalo/crypto"
	"vazy/internal/zalo/wire"
)

func newFullTestClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	zpwEnk := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	lim := antiban.NewLimiter(antiban.Config{
		Capacity:              500,
		RefillPerSecond:       500,
		MinJitter:             0,
		MaxJitter:             0,
		WriteMinJitter:        0,
		WriteMaxJitter:        0,
		BulkMinJitter:         0,
		BulkMaxJitter:         0,
		UploadMinJitter:       0,
		UploadMaxJitter:       0,
		DestructiveMinSpacing: 0,
		MaxWritesPerHour:      500,
		MaxDestructivePerHour: 500,
	})
	serviceMap := map[string][]string{
		svcChat:              {srv.URL},
		svcGroup:             {srv.URL},
		svcGroupBoard:        {srv.URL},
		svcGroupPoll:         {srv.URL},
		svcGroupCloudMessage: {srv.URL},
		svcProfile:           {srv.URL},
		svcFriend:            {srv.URL},
		svcAlias:             {srv.URL},
		svcLabel:             {srv.URL},
		svcFile:              {srv.URL},
		svcReaction:          {srv.URL},
		svcConversation:      {srv.URL},
		svcSticker:           {srv.URL},
		svcQuickMessage:      {srv.URL},
		svcAutoReply:         {srv.URL},
		svcCatalog:           {srv.URL},
		svcZimsg:             {srv.URL},
		svcAext:              {srv.URL},
		svcFriendBoard:       {srv.URL},
		svcSyncAction:        {srv.URL},
		svcGID:               {srv.URL},
		svcBank:              {srv.URL},
		svcBiz:               {srv.URL},
		svcWPA:               {srv.URL},
	}
	client, err := NewClient(srv.Client(), lim, auth.PersistedSession{
		UID:          "self-1",
		IMEI:         "imei-1",
		UserAgent:    "UA/1",
		ZpwEnk:       zpwEnk,
		Send2MeID:    "cloud-self-1",
		Language:     "vi",
		APIVersion:   695,
		APIType:      30,
		ServiceMapV3: serviceMap,
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	return client
}

func respondEnc(w http.ResponseWriter, zpwEnk string, data any) {
	raw, _ := json.Marshal(data)
	enc, _ := crypto.EncryptSessionPayload(zpwEnk, raw)
	env, _ := json.Marshal(map[string]any{"error_code": 0, "error_message": "", "data": enc})
	_, _ = w.Write(env)
}

func TestReactions56IconsAndNone(t *testing.T) {
	t.Parallel()

	if len(AllReactions) != 54 {
		t.Fatalf("expected 54 canonical reactions in AllReactions, got %d", len(AllReactions))
	}
	seen := make(map[ReactionIcon]struct{}, len(AllReactions))
	for _, r := range AllReactions {
		if _, dup := seen[r]; dup {
			t.Fatalf("duplicate reaction icon %q", r)
		}
		seen[r] = struct{}{}
		spec := LookupReaction(string(r))
		if spec.Icon == "" || spec.RType < 0 || spec.Source != 6 {
			t.Fatalf("invalid LookupReaction(%q) = %+v", r, spec)
		}
	}
	// Verify key Zalo wire rType values.
	for icon, wantRType := range map[string]int{
		"/-heart":  5,
		"/-strong": 3,
		":>":       0,
		":o":       32,
		":-((":     2,
		":-h":      20,
		":-*":      8,
		"/-shit":   66,
		"/-rose":   120,
		"/-beer":   99,
	} {
		if got := LookupReaction(icon); got.RType != wantRType {
			t.Fatalf("LookupReaction(%q).RType = %d, want %d", icon, got.RType, wantRType)
		}
	}
	noneSpec := LookupReaction(string(ReactionNone))
	if noneSpec.RType != -1 || noneSpec.Icon != "" {
		t.Fatalf("expected ReactionNone rType=-1 and empty icon, got %+v", noneSpec)
	}
}

func TestChatMediaStickerConversationDomains(t *testing.T) {
	t.Parallel()

	var stickerCatCalls atomic.Int32
	var seenBatchCalls atomic.Int32
	var myCloudOA atomic.Bool

	zpwEnk := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	client := newFullTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/message/sms", "/api/file/asyncfile/msg", "/api/message/photo_original/send",
			"/api/message/forward", "/api/group/forward", "/api/message/mforward", "/api/group/mforward",
			"/api/message/delete", "/api/group/deletemsg", "/api/transfer/card":
			respondEnc(w, zpwEnk, map[string]any{"msgId": "m-ok", "msgIds": []string{"m-1", "m-2"}})
		case "/api/message/sticker":
			if r.Method == http.MethodGet {
				respondEnc(w, zpwEnk, map[string]any{"list": []map[string]any{{"id": 101, "cateId": 10, "type": 1, "stickerUrl": "https://cdn/s.png"}}})
				return
			}
			respondEnc(w, zpwEnk, map[string]any{"msgId": "m-ok"})
		case "/api/message/photo_original/upload":
			respondEnc(w, zpwEnk, map[string]any{"hdUrl": "https://cdn/p.png"})
		case "/api/message/seenv2":
			seenBatchCalls.Add(1)
			respondEnc(w, zpwEnk, map[string]any{"ok": true})
		case "/api/message/deliveredv2":
			respondEnc(w, zpwEnk, map[string]any{"ok": true})
		case "/api/cm/getrecentv2":
			enc := r.URL.Query().Get("params")
			dec, _ := crypto.DecryptSessionPayload(zpwEnk, enc)
			if strings.Contains(string(dec), `"isOA":1`) {
				myCloudOA.Store(true)
			}
			respondEnc(w, zpwEnk, map[string]any{"hasMore": 0, "msgs": []any{}})
		case "/api/message/scanurl":
			respondEnc(w, zpwEnk, map[string]any{"status": 0, "isSafe": true, "riskLevel": "safe"})
		case "/api/friend/mget-qr":
			respondEnc(w, zpwEnk, map[string]any{"u2": "https://qr.zalo/u2.png"})
		case "/api/message/sticker/category/list/v2":
			stickerCatCalls.Add(1)
			respondEnc(w, zpwEnk, map[string]any{"list": []map[string]any{{"id": 10, "name": "Ami"}}})
		case "/api/message/sticker/category/detail":
			respondEnc(w, zpwEnk, map[string]any{"id": 10, "name": "Ami"})
		case "/api/message/sticker/category/sticker_detail", "/api/message/sticker/sticker_detail", "/api/message/sticker/search":
			respondEnc(w, zpwEnk, map[string]any{"list": []map[string]any{{"id": 101, "cateId": 10, "type": 1, "stickerUrl": "https://cdn/s.png"}}})
		case "/api/message/sticker/suggest/keywords":
			respondEnc(w, zpwEnk, map[string]any{"keywords": []string{"hello", "thanks"}})
		case "/api/message/sticker/tenor/mapping", "/api/message/giphy/dicts", "/api/message/giphy/trending", "/api/message/giphy/search":
			respondEnc(w, zpwEnk, map[string]any{"list": []map[string]any{{"id": "g1", "title": "Wave", "url": "https://giphy/1.gif"}}})
		case "/api/message/giphy/cates":
			respondEnc(w, zpwEnk, map[string]any{"list": []map[string]any{{"name": "Reactions", "name_encoded": "reactions"}}})
		case "/api/pinconvers/list":
			respondEnc(w, zpwEnk, map[string]any{"conversations": []string{"u1"}})
		case "/api/pinconvers/updatev2":
			respondEnc(w, zpwEnk, map[string]any{"ok": true})
		case "/api/social/profile/getmute":
			respondEnc(w, zpwEnk, map[string]any{"chatEntries": []map[string]any{{"id": "u1", "muteDuration": 3600}}, "groupChatEntries": []any{}})
		case "/api/social/profile/setmute":
			respondEnc(w, zpwEnk, map[string]any{"ok": true})
		case "/api/conv/getUnreadMark":
			respondEnc(w, zpwEnk, map[string]any{"data": map[string]any{"convsUser": []string{"u2"}, "convsGroup": []string{"g1"}}})
		case "/api/conv/addUnreadMark", "/api/conv/removeUnreadMark":
			respondEnc(w, zpwEnk, map[string]any{"ok": true})
		case "/api/archivedchat/list":
			respondEnc(w, zpwEnk, map[string]any{"items": []map[string]any{{"id": "u3", "type": 0}}})
		case "/api/archivedchat/update":
			respondEnc(w, zpwEnk, map[string]any{"ok": true})
		case "/api/hiddenconvers/get-all":
			respondEnc(w, zpwEnk, map[string]any{"threads": []map[string]any{{"thread_id": "u4", "is_group": 0}}})
		case "/api/hiddenconvers/add-remove", "/api/hiddenconvers/update-pin", "/api/hiddenconvers/reset", "/api/message/deleteconver", "/api/group/deleteconver":
			respondEnc(w, zpwEnk, map[string]any{"ok": true})
		case "/api/conv/autodelete/getConvers":
			respondEnc(w, zpwEnk, map[string]any{"con" + "vers": []map[string]any{{"destId": "u5", "isGroup": false, "ttl": 86400000}}})
		case "/api/conv/autodelete/updateConvers":
			respondEnc(w, zpwEnk, map[string]any{"ok": true})
		default:
			http.NotFound(w, r)
		}
	})

	ctx := t.Context()

	// SendMessage with 13 styles + bundled PNG attachment
	res, err := client.SendMessage(ctx, SendMessageInput{
		ThreadID:   "u1",
		ThreadType: "user",
		Text:       "Styled",
		Styles:     []TextStyleSpec{{Start: 0, Len: 6, Style: StyleBold}},
		TTL:        60000,
		Attachments: []AttachmentInput{{
			FileName: "pic.png",
			Data:     makeTestPNG(32, 32),
		}},
	})
	if err != nil || res.MsgID != "m-ok" || len(res.Attachments) != 1 {
		t.Fatalf("SendMessage = (%+v, %v)", res, err)
	}
	if ids, err := client.ForwardMessage(ctx, ForwardMessageInput{ThreadIDs: []string{"u1", "u2"}, ThreadType: "user", Message: "Fwd"}); err != nil || len(ids) != 2 {
		t.Fatalf("ForwardMessage = (%+v, %v)", ids, err)
	}
	if err := client.DeleteMessage(ctx, DeleteMessageInput{ThreadID: "g1", ThreadType: "group", MsgID: "m1", OnlyMe: true}); err != nil {
		t.Fatalf("DeleteMessage: %v", err)
	}

	// SendSeenBatch with 55 items must split into 2 batches (50 + 5).
	batch := make([]ReceiptMsgInput, 55)
	for i := range batch {
		batch[i] = ReceiptMsgInput{CliMsgID: "c1", GlobalMsgID: "g1", SenderUID: "u1", DestUID: "0"}
	}
	if err := client.SendSeenBatch(ctx, "u1", "user", batch); err != nil || seenBatchCalls.Load() != 2 {
		t.Fatalf("SendSeenBatch calls=%d err=%v", seenBatchCalls.Load(), err)
	}
	if err := client.SendDeliveredBatch(ctx, "u1", "user", batch[:2], true); err != nil {
		t.Fatalf("SendDeliveredBatch: %v", err)
	}

	// My Cloud FetchCloudHistory sets isOA: 1.
	if _, err := client.FetchCloudHistory(ctx, "cloud-self-1", "user"); err != nil || !myCloudOA.Load() {
		t.Fatalf("FetchCloudHistory My Cloud isOA=%v err=%v", myCloudOA.Load(), err)
	}

	// Media extras + 60+ VN BIN codes
	if scan, err := client.ScanURL(ctx, "https://example.com"); err != nil || !scan.IsSafe {
		t.Fatalf("ScanURL = (%+v, %v)", scan, err)
	}
	if _, err := client.SendSticker(ctx, "u1", "user", 101, 10, 1); err != nil {
		t.Fatalf("SendSticker: %v", err)
	}
	if _, err := client.SendCard(ctx, SendCardInput{ThreadID: "u1", ThreadType: "user", UserID: "u2", PhoneBookName: "An"}); err != nil {
		t.Fatalf("SendCard: %v", err)
	}
	if len(VietnamBankBINs) < 60 {
		t.Fatalf("expected >= 60 VN bank BINs, got %d", len(VietnamBankBINs))
	}
	if _, err := client.SendBankCard(ctx, SendBankCardInput{ThreadID: "u1", ThreadType: "user", BinBank: "VCB", NumAccBank: "0011001234567", NameAcc: "NGUYEN VAN A"}); err != nil {
		t.Fatalf("SendBankCard: %v", err)
	}

	// All 12 Sticker & Giphy APIs + TTL cache hit check
	if _, err := client.GetStickerCategories(ctx); err != nil {
		t.Fatalf("GetStickerCategories: %v", err)
	}
	if _, err := client.GetStickerCategories(ctx); err != nil {
		t.Fatalf("GetStickerCategories cached: %v", err)
	}
	if stickerCatCalls.Load() != 1 {
		t.Fatalf("expected sticker categories cached (1 HTTP call), got %d", stickerCatCalls.Load())
	}
	if _, err := client.GetStickerCategoryInfo(ctx, 10); err != nil {
		t.Fatalf("GetStickerCategoryInfo: %v", err)
	}
	if _, err := client.GetStickerCategoryDetail(ctx, 10); err != nil {
		t.Fatalf("GetStickerCategoryDetail: %v", err)
	}
	if _, err := client.GetStickerSuggestedKeywords(ctx); err != nil {
		t.Fatalf("GetStickerSuggestedKeywords: %v", err)
	}
	if _, err := client.GetStickers(ctx, "hello"); err != nil {
		t.Fatalf("GetStickers: %v", err)
	}
	if _, err := client.GetStickersDetail(ctx, []int{101}); err != nil {
		t.Fatalf("GetStickersDetail: %v", err)
	}
	if _, err := client.SearchSticker(ctx, "hello", 1, 20); err != nil {
		t.Fatalf("SearchSticker: %v", err)
	}
	if _, err := client.GetTenorStickerMapping(ctx, "wave"); err != nil {
		t.Fatalf("GetTenorStickerMapping: %v", err)
	}
	if _, err := client.GetGiphyCategories(ctx); err != nil {
		t.Fatalf("GetGiphyCategories: %v", err)
	}
	if _, err := client.GetGiphyGifDictionaries(ctx, "reactions"); err != nil {
		t.Fatalf("GetGiphyGifDictionaries: %v", err)
	}
	if _, err := client.GetGiphyGifTrending(ctx, 0, 20); err != nil {
		t.Fatalf("GetGiphyGifTrending: %v", err)
	}
	if _, err := client.SearchGiphyGif(ctx, "wave", 0, 20); err != nil {
		t.Fatalf("SearchGiphyGif: %v", err)
	}

	// All 16 Conversation APIs
	if pins, err := client.GetPinConversations(ctx); err != nil || len(pins) != 1 {
		t.Fatalf("GetPinConversations = (%+v, %v)", pins, err)
	}
	if err := client.SetPinnedConversations(ctx, []string{"u1"}, true); err != nil {
		t.Fatalf("SetPinnedConversations: %v", err)
	}
	if mutes, err := client.GetMute(ctx); err != nil || len(mutes) != 1 {
		t.Fatalf("GetMute = (%+v, %v)", mutes, err)
	}
	if err := client.SetMute(ctx, "u1", "user", 3600, 1); err != nil {
		t.Fatalf("SetMute: %v", err)
	}
	if unreads, err := client.GetUnreadMark(ctx); err != nil || len(unreads) != 2 {
		t.Fatalf("GetUnreadMark = (%+v, %v)", unreads, err)
	}
	if err := client.AddUnreadMark(ctx, "u1", "user"); err != nil {
		t.Fatalf("AddUnreadMark: %v", err)
	}
	if err := client.RemoveUnreadMark(ctx, "u1", "user"); err != nil {
		t.Fatalf("RemoveUnreadMark: %v", err)
	}
	if arch, err := client.GetArchivedChatList(ctx); err != nil || len(arch) != 1 {
		t.Fatalf("GetArchivedChatList = (%+v, %v)", arch, err)
	}
	if err := client.UpdateArchivedChatList(ctx, "u3", "user", true); err != nil {
		t.Fatalf("UpdateArchivedChatList: %v", err)
	}
	if hid, err := client.GetHiddenConversations(ctx); err != nil || len(hid) != 1 {
		t.Fatalf("GetHiddenConversations = (%+v, %v)", hid, err)
	}
	if err := client.SetHiddenConversations(ctx, []HiddenConversation{
		{ThreadID: "u4", ThreadType: "user"},
		{ThreadID: "g4", ThreadType: "group"},
	}, true, "1234"); err != nil {
		t.Fatalf("SetHiddenConversations: %v", err)
	}
	if err := client.UpdateHiddenConversPin(ctx, "1234", "5678"); err != nil {
		t.Fatalf("UpdateHiddenConversPin: %v", err)
	}
	if err := client.ResetHiddenConversPin(ctx); err != nil {
		t.Fatalf("ResetHiddenConversPin: %v", err)
	}
	if ad, err := client.GetAutoDeleteChat(ctx); err != nil || len(ad) != 1 {
		t.Fatalf("GetAutoDeleteChat = (%+v, %v)", ad, err)
	}
	if err := client.UpdateAutoDeleteChat(ctx, "u5", "user", 86400000); err != nil {
		t.Fatalf("UpdateAutoDeleteChat: %v", err)
	}
	if err := client.DeleteChat(ctx, "u5", "user", "m1", "c1"); err != nil {
		t.Fatalf("DeleteChat: %v", err)
	}
}

func TestSocialGroupBoardProfileBusinessSyncDomains(t *testing.T) {
	t.Parallel()

	zpwEnk := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	client := newFullTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/social/friend/getprofiles/v2":
			respondEnc(w, zpwEnk, map[string]any{"changed_profiles": map[string]any{"u1": map[string]any{"userId": "u1", "displayName": "Lan"}}})
		case "/api/social/friend/getminiprofiles":
			respondEnc(w, zpwEnk, map[string]any{"profiles": map[string]any{"u1": map[string]any{"userId": "u1", "displayName": "Lan"}}})
		case "/api/friend/context/multiget":
			respondEnc(w, zpwEnk, map[string]any{"u1": map[string]any{"bio": "hi"}})
		case "/api/social/friend/getclosedfriends":
			respondEnc(w, zpwEnk, map[string]any{"close_friends": []string{"u1"}})
		case "/api/social/friend/onlines":
			respondEnc(w, zpwEnk, map[string]any{"onlines": []string{"u1"}})
		case "/api/social/profile/lastOnline":
			respondEnc(w, zpwEnk, map[string]any{"lastOnline": 1700000, "isOnline": true, "settings": map[string]any{"show_online_status": 1}})
		case "/api/friend/mget-qr":
			respondEnc(w, zpwEnk, map[string]any{"u1": "https://qr.zalo/u1.png", "u2": "https://qr.zalo/u2.png"})
		case "/api/friend/search/by-user-name":
			respondEnc(w, zpwEnk, map[string]any{"userId": "u8", "displayName": "HandleUser"})
		case "/api/friend/profile/multiget":
			respondEnc(w, zpwEnk, map[string]any{"list": []map[string]any{{"userId": "u9", "displayName": "PhoneUser"}}})
		case "/api/friend/sendreq", "/api/friend/accept", "/api/friend/reject", "/api/friend/undo",
			"/api/friend/remove", "/api/alias/update", "/api/alias/remove",
			"/api/friend/block", "/api/friend/unblock", "/api/friend/feed/block", "/api/friend/report":
			respondEnc(w, zpwEnk, map[string]any{"ok": true})
		case "/api/friend/requested/list":
			respondEnc(w, zpwEnk, map[string]any{"u2": map[string]any{"userId": "u2", "displayName": "Minh", "fReqInfo": map[string]any{"message": "Hi", "src": 30, "time": 1700000}}})
		case "/api/friend/recommendsv2/list":
			respondEnc(w, zpwEnk, map[string]any{"recommItems": []map[string]any{{"recommType": 2, "dataInfo": map[string]any{"userId": "u2", "displayName": "Minh"}}}})
		case "/api/friend/reqstatus":
			respondEnc(w, zpwEnk, map[string]any{"is_friend": 1})
		case "/api/alias/list":
			respondEnc(w, zpwEnk, map[string]any{"items": []map[string]any{{"userId": "u1", "alias": "Sis"}}})
		case "/api/friend/group/related":
			respondEnc(w, zpwEnk, map[string]any{"groupRelated": []string{"g1"}})
		case "/api/friendboard/list":
			respondEnc(w, zpwEnk, map[string]any{"items": []map[string]any{{"id": "fb1", "boardType": 3, "title": "Meet"}}})
		case "/api/group/userctx/multiget":
			respondEnc(w, zpwEnk, map[string]any{"desc": "ext"})
		case "/api/group/create/v2":
			respondEnc(w, zpwEnk, map[string]any{"groupId": "g-new"})
		case "/api/group/updateinfo", "/api/group/changeavatar", "/api/group/setting/update", "/api/group/upgrade/community",
			"/api/group/invite/v2", "/api/group/kickout", "/api/group/leave", "/api/group/disperse",
			"/api/group/admins/add", "/api/group/admins/remove", "/api/group/change-owner",
			"/api/group/pending-mems/review", "/api/group/blockedmems/add", "/api/group/blockedmems/remove",
			"/api/group/link/disable", "/api/group/link/join", "/api/group/inv-box/join", "/api/group/inv-box/mdel-inv":
			respondEnc(w, zpwEnk, map[string]any{"ok": true})
		case "/api/group/pending-mems/list":
			respondEnc(w, zpwEnk, map[string]any{"users": []string{"u10"}})
		case "/api/group/blockedmems/list":
			respondEnc(w, zpwEnk, map[string]any{"blocked_members": []string{"u11"}})
		case "/api/group/link/new", "/api/group/link/detail":
			respondEnc(w, zpwEnk, map[string]any{"link": "https://zalo.me/g/xyz", "enabled": 1})
		case "/api/group/inv-box/list":
			respondEnc(w, zpwEnk, map[string]any{"invitations": []map[string]any{{"groupInfo": map[string]any{"groupId": "g2", "name": "InvGrp"}, "inviterInfo": map[string]any{"id": "u3"}}}})
		case "/api/group/inv-box/inv-info":
			respondEnc(w, zpwEnk, map[string]any{"groupInfo": map[string]any{"groupId": "g2", "name": "InvGrp"}, "inviterInfo": map[string]any{"id": "u3"}})
		case "/api/board/topic/updatev2", "/api/board/oneone/update", "/api/board/oneone/remove", "/api/board/topic/remove",
			"/api/poll/option/add", "/api/poll/end", "/api/poll/share":
			respondEnc(w, zpwEnk, map[string]any{"ok": true})
		case "/api/poll/detail":
			respondEnc(w, zpwEnk, map[string]any{"poll_id": "p1", "question": "Q?", "options": []map[string]any{{"option_id": 1, "content": "A", "votes": 2}}})
		case "/api/board/topic/getReminder":
			respondEnc(w, zpwEnk, map[string]any{"id": "rem-1", "grid": "g1", "title": "Sync"})
		case "/api/social/profile/me-v2":
			respondEnc(w, zpwEnk, map[string]any{"userId": "self-1", "displayName": "Me", "gender": 0})
		case "/api/social/profile/update", "/api/social/profile/status", "/api/social/profile/changeavatar",
			"/api/social/reuse-avatar", "/api/social/del-avatars",
			"/api/setting/update", "/api/social/profile/ping", "/api/social/profile/updatelang",
			"/api/social/profile/changefgtobg":
			respondEnc(w, zpwEnk, map[string]any{"ok": true})
		case "/api/social/avatar-list":
			respondEnc(w, zpwEnk, map[string]any{"photos": []map[string]any{{"photoId": "ph1", "url": "https://cdn/av1.jpg", "isActive": 1}}})
		case "/api/social/profile/avatar-url", "/api/social/profile/avatar":
			respondEnc(w, zpwEnk, map[string]any{"fullAvt": "https://cdn/full.jpg"})
		case "/api/setting/me":
			respondEnc(w, zpwEnk, map[string]any{"view_birthday": 1, "show_online_status": 1, "display_seen_status": 1, "quick_message_status": 1})
		case "/api/devices/linked":
			respondEnc(w, zpwEnk, map[string]any{"devices": map[string]any{"masterId": "m1", "lastUpdateTs": 1700000, "companions": []map[string]any{{"deviceId": "d1", "deviceName": "Chrome", "isCurrent": 1}}}})
		case "/api/quickmessage/list":
			respondEnc(w, zpwEnk, map[string]any{"items": []map[string]any{{"id": "qm1", "keyword": "hi", "message": map[string]any{"title": "Xin chào"}}}, "version": 2})
		case "/api/quickmessage/create":
			respondEnc(w, zpwEnk, map[string]any{"id": "qm2", "version": 3})
		case "/api/quickmessage/update", "/api/quickmessage/delete":
			respondEnc(w, zpwEnk, map[string]any{"ok": true})
		case "/api/transfer/conf":
			respondEnc(w, zpwEnk, map[string]any{"banks": []map[string]any{{"bin": "970436", "code": "VCB", "name": "Vietcombank"}}})
		case "/api/transfer/list":
			respondEnc(w, zpwEnk, map[string]any{"myBanks": []map[string]any{{"account_id": "ba1", "bin": "970436", "bank_number": "001", "is_default": 1}}})
		case "/api/transfer/create":
			respondEnc(w, zpwEnk, map[string]any{"id": "ba2"})
		case "/api/transfer/update", "/api/transfer/delete":
			respondEnc(w, zpwEnk, map[string]any{"ok": true})
		case "/api/social/friend/get-bizacc":
			respondEnc(w, zpwEnk, map[string]any{"biz": map[string]any{"desc": "Shop"}, "isBiz": 1, "pkgId": "pro", "pkgName": "zBusiness Pro"})
		case "/api/autoreply/list":
			respondEnc(w, zpwEnk, map[string]any{"items": []map[string]any{{"id": "ar1", "content": "BRB", "enable": true}}})
		case "/api/autoreply/create":
			respondEnc(w, zpwEnk, map[string]any{"id": "ar2"})
		case "/api/autoreply/update", "/api/autoreply/delete", "/api/prodcatalog/catalog/register",
			"/api/prodcatalog/catalog/update", "/api/prodcatalog/catalog/delete", "/api/prodcatalog/product/update", "/api/prodcatalog/product/mdelete":
			respondEnc(w, zpwEnk, map[string]any{"ok": true})
		case "/api/prodcatalog/catalog/list":
			respondEnc(w, zpwEnk, map[string]any{"items": []map[string]any{{"id": "cat1", "name": "Main"}}})
		case "/api/prodcatalog/catalog/create":
			respondEnc(w, zpwEnk, map[string]any{"id": "cat2"})
		case "/api/prodcatalog/product/list":
			respondEnc(w, zpwEnk, map[string]any{"items": []map[string]any{{"product_id": "p1", "product_name": "Widget", "price": "100000"}}})
		case "/api/prodcatalog/product/create":
			respondEnc(w, zpwEnk, map[string]any{"product_id": "p2"})
		case "/api/catalog/product/upload":
			respondEnc(w, zpwEnk, map[string]any{"hdUrl": "https://cdn/prod.png"})
		case "/api/gid/encrypt":
			respondEnc(w, zpwEnk, map[string]any{"data": map[string]string{"u1": "gid-123"}})
		case "/api/gid/decrypt":
			respondEnc(w, zpwEnk, map[string]any{"data": map[string]string{"gid-123": "u1"}})
		default:
			http.NotFound(w, r)
		}
	})

	ctx := t.Context()

	// Friend & Social
	if _, err := client.GetUserInfo(ctx, []string{"u1"}); err != nil {
		t.Fatalf("GetUserInfo: %v", err)
	}
	if _, err := client.GetMiniProfiles(ctx, []string{"u1"}); err != nil {
		t.Fatalf("GetMiniProfiles: %v", err)
	}
	if _, err := client.GetExtraFriendInfo(ctx, []string{"u1"}); err != nil {
		t.Fatalf("GetExtraFriendInfo: %v", err)
	}
	if _, err := client.GetCloseFriends(ctx); err != nil {
		t.Fatalf("GetCloseFriends: %v", err)
	}
	if _, err := client.GetFriendOnlines(ctx); err != nil {
		t.Fatalf("GetFriendOnlines: %v", err)
	}
	if _, err := client.LastOnline(ctx, "u1"); err != nil {
		t.Fatalf("LastOnline: %v", err)
	}
	if _, err := client.GetQR(ctx, []string{"u1"}); err != nil {
		t.Fatalf("GetQR: %v", err)
	}
	if _, err := client.FindUserByUsername(ctx, "@handle"); err != nil {
		t.Fatalf("FindUserByUsername: %v", err)
	}
	if _, err := client.GetMultiUsersByPhones(ctx, []string{"0901234567"}); err != nil {
		t.Fatalf("GetMultiUsersByPhones: %v", err)
	}
	for _, err := range []error{
		client.SendFriendRequest(ctx, "u2", "Hi"),
		client.AcceptFriendRequest(ctx, "u2"),
		client.RejectFriendRequest(ctx, "u2"),
		client.UndoFriendRequest(ctx, "u2"),
		client.RemoveFriend(ctx, "u2"),
		client.ChangeFriendAlias(ctx, "u1", "Sis"),
		client.RemoveFriendAlias(ctx, "u1"),
		client.BlockUser(ctx, "u2"),
		client.UnblockUser(ctx, "u2"),
		client.BlockViewFeed(ctx, "u2", true),
		client.SendReport(ctx, "u2", "user", 1, "spam"),
	} {
		if err != nil {
			t.Fatalf("social op failed: %v", err)
		}
	}
	if _, err := client.GetSentFriendRequest(ctx); err != nil {
		t.Fatalf("GetSentFriendRequest: %v", err)
	}
	if _, err := client.GetFriendRecommendations(ctx); err != nil {
		t.Fatalf("GetFriendRecommendations: %v", err)
	}
	if _, err := client.GetFriendRequestStatus(ctx, "u2"); err != nil {
		t.Fatalf("GetFriendRequestStatus: %v", err)
	}
	if _, err := client.GetAliasList(ctx); err != nil {
		t.Fatalf("GetAliasList: %v", err)
	}
	if _, err := client.GetRelatedFriendGroup(ctx, "u1"); err != nil {
		t.Fatalf("GetRelatedFriendGroup: %v", err)
	}
	if _, err := client.GetFriendBoardList(ctx, "u1"); err != nil {
		t.Fatalf("GetFriendBoardList: %v", err)
	}

	// Group & Invite
	if _, err := client.GetExtraGroupInfo(ctx, "g1"); err != nil {
		t.Fatalf("GetExtraGroupInfo: %v", err)
	}
	if _, err := client.CreateGroup(ctx, CreateGroupInput{Name: "NewG", MemberUIDs: []string{"u1", "u2"}}); err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}
	b := true
	for _, err := range []error{
		client.ChangeGroupName(ctx, "g1", "Renamed"),
		client.ChangeGroupAvatar(ctx, "g1", makeTestPNG(32, 32)),
		client.UpdateGroupSettingsTyped(ctx, "g1", GroupSettingsInput{BlockName: &b, LockSendMsg: &b}),
		client.UpgradeGroupToCommunity(ctx, "g1"),
		client.RemoveUserFromGroup(ctx, "g1", []string{"u2"}),
		client.InviteUserToGroups(ctx, "u3", []string{"g1"}),
		client.LeaveGroup(ctx, "g1", true),
		client.DisperseGroup(ctx, "g1"),
		client.AddGroupDeputy(ctx, "g1", []string{"u2"}),
		client.RemoveGroupDeputy(ctx, "g1", []string{"u2"}),
		client.ChangeGroupOwner(ctx, "g1", "u2"),
		client.ReviewPendingMemberRequest(ctx, "g1", []string{"u10"}, true),
		client.AddGroupBlockedMember(ctx, "g1", []string{"u11"}),
		client.RemoveGroupBlockedMember(ctx, "g1", []string{"u11"}),
		client.DisableGroupLink(ctx, "g1"),
		client.JoinGroupLink(ctx, "https://zalo.me/g/xyz"),
		client.JoinGroupInviteBox(ctx, "g2"),
		client.DeleteGroupInviteBox(ctx, "g2"),
	} {
		if err != nil {
			t.Fatalf("group op failed: %v", err)
		}
	}
	if _, err := client.GetPendingGroupMembers(ctx, "g1"); err != nil {
		t.Fatalf("GetPendingGroupMembers: %v", err)
	}
	if _, err := client.GetGroupBlockedMember(ctx, "g1", 1, 20); err != nil {
		t.Fatalf("GetGroupBlockedMember: %v", err)
	}
	if _, err := client.EnableGroupLink(ctx, "g1"); err != nil {
		t.Fatalf("EnableGroupLink: %v", err)
	}
	if _, err := client.GetGroupLinkDetail(ctx, "g1"); err != nil {
		t.Fatalf("GetGroupLinkDetail: %v", err)
	}
	if _, err := client.GetGroupInviteBoxList(ctx, 1, 20); err != nil {
		t.Fatalf("GetGroupInviteBoxList: %v", err)
	}
	if _, err := client.GetGroupInviteBoxInfo(ctx, "g2"); err != nil {
		t.Fatalf("GetGroupInviteBoxInfo: %v", err)
	}

	// Board extras
	for _, err := range []error{
		client.EditNote(ctx, "g1", "n1", "Updated", false),
		client.EditReminder(ctx, "u1", "user", "rem-1", "Updated", 1700002),
		client.RemoveReminder(ctx, "g1", "group", "rem-1"),
		client.AddPollOptions(ctx, "p1", []string{"C"}),
		client.LockPoll(ctx, "p1"),
		client.SharePoll(ctx, "p1"),
	} {
		if err != nil {
			t.Fatalf("board op failed: %v", err)
		}
	}
	if _, err := client.GetPollDetail(ctx, "p1"); err != nil {
		t.Fatalf("GetPollDetail: %v", err)
	}
	if _, err := client.GetReminder(ctx, "rem-1"); err != nil {
		t.Fatalf("GetReminder: %v", err)
	}

	// Profile & Settings
	if _, err := client.FetchAccountInfo(ctx); err != nil {
		t.Fatalf("FetchAccountInfo: %v", err)
	}
	for _, err := range []error{
		client.UpdateProfile(ctx, UpdateProfileInput{Name: "Me", DOB: "1995-01-01", Gender: 0}),
		client.UpdateProfileBio(ctx, "Hello"),
		client.ChangeAccountAvatar(ctx, makeTestJPEG(32, 32)),
		client.ReuseAvatar(ctx, "ph1"),
		client.DeleteAvatar(ctx, "ph1"),
		client.UpdateSettings(ctx, ZaloSettings{ShowOnlineStatus: 1, EnableQuickMessage: 1}),
		client.UpdateActiveStatus(ctx, true),
		client.UpdateLang(ctx, "en"),
		client.LostFocus(ctx, "u1", "user"),
	} {
		if err != nil {
			t.Fatalf("profile/settings op failed: %v", err)
		}
	}
	if _, err := client.GetAvatarList(ctx, 1, 20); err != nil {
		t.Fatalf("GetAvatarList: %v", err)
	}
	if _, err := client.GetAvatarUrlProfile(ctx, "u1"); err != nil {
		t.Fatalf("GetAvatarUrlProfile: %v", err)
	}
	if _, err := client.GetFullAvatar(ctx, "u1"); err != nil {
		t.Fatalf("GetFullAvatar: %v", err)
	}
	if _, err := client.GetSettings(ctx); err != nil {
		t.Fatalf("GetSettings: %v", err)
	}
	if _, err := client.GetListDevice(ctx); err != nil {
		t.Fatalf("GetListDevice: %v", err)
	}

	// QuickMsg, Bank, Business
	if _, err := client.GetQuickMessageList(ctx); err != nil {
		t.Fatalf("GetQuickMessageList: %v", err)
	}
	if _, err := client.AddQuickMessage(ctx, QuickMessageInput{Keyword: "bye", Title: "Tạm biệt"}); err != nil {
		t.Fatalf("AddQuickMessage: %v", err)
	}
	if err := client.UpdateQuickMessage(ctx, "qm1", QuickMessageInput{Keyword: "hi", Title: "Hello"}); err != nil {
		t.Fatalf("UpdateQuickMessage: %v", err)
	}
	if err := client.RemoveQuickMessage(ctx, "qm1"); err != nil {
		t.Fatalf("RemoveQuickMessage: %v", err)
	}
	if _, err := client.GetListBank(ctx); err != nil {
		t.Fatalf("GetListBank: %v", err)
	}
	if _, err := client.GetListBankAccount(ctx); err != nil {
		t.Fatalf("GetListBankAccount: %v", err)
	}
	if _, err := client.CreateBankAccount(ctx, BankAccountInput{BIN: "VCB", BankNumber: "001", HolderName: "A"}); err != nil {
		t.Fatalf("CreateBankAccount: %v", err)
	}
	if err := client.UpdateBankAccount(ctx, "ba1", BankAccountInput{BIN: "970436", BankNumber: "001", HolderName: "A"}); err != nil {
		t.Fatalf("UpdateBankAccount: %v", err)
	}
	if err := client.DeleteBankAccount(ctx, "ba1"); err != nil {
		t.Fatalf("DeleteBankAccount: %v", err)
	}
	if biz, err := client.GetBizAccount(ctx); err != nil || !biz.IsBusiness {
		t.Fatalf("GetBizAccount = (%+v, %v)", biz, err)
	}
	if _, err := client.GetAutoReplyList(ctx); err != nil {
		t.Fatalf("GetAutoReplyList: %v", err)
	}
	if _, err := client.CreateAutoReply(ctx, AutoReplyInput{Content: "Away", Enable: true}); err != nil {
		t.Fatalf("CreateAutoReply: %v", err)
	}
	if err := client.UpdateAutoReply(ctx, "ar1", AutoReplyInput{Content: "Away2"}); err != nil {
		t.Fatalf("UpdateAutoReply: %v", err)
	}
	if err := client.DeleteAutoReply(ctx, "ar1"); err != nil {
		t.Fatalf("DeleteAutoReply: %v", err)
	}
	if err := client.RegisterCatalog(ctx); err != nil {
		t.Fatalf("RegisterCatalog: %v", err)
	}
	if _, err := client.GetCatalogList(ctx, 1, 20); err != nil {
		t.Fatalf("GetCatalogList: %v", err)
	}
	if _, err := client.CreateCatalog(ctx, CatalogInput{Name: "Cat"}); err != nil {
		t.Fatalf("CreateCatalog: %v", err)
	}
	if err := client.UpdateCatalog(ctx, "cat1", CatalogInput{Name: "Cat2"}); err != nil {
		t.Fatalf("UpdateCatalog: %v", err)
	}
	if err := client.DeleteCatalog(ctx, "cat1"); err != nil {
		t.Fatalf("DeleteCatalog: %v", err)
	}
	if _, err := client.GetProductCatalogList(ctx, "cat1", 1, 20); err != nil {
		t.Fatalf("GetProductCatalogList: %v", err)
	}
	if _, err := client.CreateProductCatalog(ctx, ProductInput{CatalogID: "cat1", Name: "P1", Price: "100"}); err != nil {
		t.Fatalf("CreateProductCatalog: %v", err)
	}
	if err := client.UpdateProductCatalog(ctx, "p1", ProductInput{CatalogID: "cat1", Name: "P2", Price: "200"}); err != nil {
		t.Fatalf("UpdateProductCatalog: %v", err)
	}
	if err := client.DeleteProductCatalog(ctx, "p1", "cat1"); err != nil {
		t.Fatalf("DeleteProductCatalog: %v", err)
	}
	if url, err := client.UploadProductPhoto(ctx, makeTestPNG(32, 32), "prod.png"); err != nil || url == "" {
		t.Fatalf("UploadProductPhoto = (%q, %v)", url, err)
	}

	// GID & WS RPC
	if gid, err := client.EncryptGlobalID(ctx, "u1"); err != nil || gid != "gid-123" {
		t.Fatalf("EncryptGlobalID = (%q, %v)", gid, err)
	}
	if m, err := client.DecryptGlobalID(ctx, []string{"gid-123"}); err != nil || m["gid-123"] != "u1" {
		t.Fatalf("DecryptGlobalID = (%+v, %v)", m, err)
	}
	var gotCmds []uint16
	client.SetWSTransport(&mockWSTransport{
		reqFn: func(_ context.Context, cmd uint16, _ uint8, _ map[string]any) (jsontext.Value, error) {
			gotCmds = append(gotCmds, cmd)
			return jsontext.Value(`{"ok":true}`), nil
		},
	})
	if _, err := client.RequestOldMessages(ctx, "g1", "group", "m-9"); err != nil {
		t.Fatalf("RequestOldMessages: %v", err)
	}
	if _, err := client.SyncMessages(ctx, "cur-1"); err != nil {
		t.Fatalf("SyncMessages: %v", err)
	}
	if len(gotCmds) != 2 || gotCmds[0] != wire.CmdOldGroupMsgs || gotCmds[1] != wire.CmdSyncV2Sync {
		t.Fatalf("unexpected WS RPC cmds: %v", gotCmds)
	}
}

func TestReadImageDimensionsWebP(t *testing.T) {
	t.Parallel()

	// Minimal valid lossless WebP (VP8L) header for 32x24 image:
	// RIFF + fileSize(4) + WEBP + VP8L + chunkSize(4) + 0x2f + 28-bit packed (width-1=31, height-1=23) + 0x00
	var vp8l bytes.Buffer
	vp8l.WriteString("RIFF")
	_ = binary.Write(&vp8l, binary.LittleEndian, uint32(25))
	vp8l.WriteString("WEBP")
	vp8l.WriteString("VP8L")
	_ = binary.Write(&vp8l, binary.LittleEndian, uint32(5))
	vp8l.WriteByte(0x2f)
	packed := uint32(31) | (uint32(23) << 14)
	_ = binary.Write(&vp8l, binary.LittleEndian, packed)

	w, h, mime, err := ValidateImageUpload(vp8l.Bytes(), 0, 16, 8192)
	if err != nil {
		t.Fatalf("ValidateImageUpload WebP: %v", err)
	}
	if w != 32 || h != 24 || mime != "image/webp" {
		t.Fatalf("WebP dims = (%d, %d, %q), want (32, 24, image/webp)", w, h, mime)
	}
}

func TestFlexibleWireParsingAndNo404BreakerTrip(t *testing.T) {
	t.Parallel()

	zpwEnk := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/convlabel/get":
			respondEnc(w, zpwEnk, map[string]any{
				"labelData": `[{"id":1,"text":"VIP","color":3,"conversations":[1001,"1002"]}]`,
				"version":   "7",
			})
		case "/api/social/friend/onlines":
			respondEnc(w, zpwEnk, map[string]any{
				"onlines": []map[string]any{{"userId": 1001, "status": "online"}, {"uid": "1002"}},
			})
		case "/api/group/pending-mems/list":
			respondEnc(w, zpwEnk, map[string]any{
				"users": []map[string]any{{"uid": 2001}},
			})
		case "/api/group/blockedmems/list":
			respondEnc(w, zpwEnk, map[string]any{
				"blocked_members": []map[string]any{{"id": "3001"}},
			})
		case "/api/cm/getrecentv2":
			respondEnc(w, zpwEnk, `{"hasMore":false,"groupMsgs":[{"msgId":"m99","cliMsgId":"c99","uidFrom":"u1","content":"Hello cloud","msgType":"webchat","ts":"1700000000000"}]}`)
		case "/api/missing/endpoint":
			http.NotFound(w, r)
		default:
			respondEnc(w, zpwEnk, map[string]any{"ok": true})
		}
	}))
	defer srv.Close()

	limiter := antiban.NewLimiter(antiban.Config{
		Capacity:         50,
		RefillPerSecond:  50,
		FailureThreshold: 3,
		OpenCooldown:     time.Minute,
	})
	client, err := NewClient(srv.Client(), limiter, auth.PersistedSession{
		UID:      "u-self",
		IMEI:     "imei-1",
		ZpwEnk:   zpwEnk,
		Language: "vi",
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	client.SetFallbackBaseURL(srv.URL)

	ctx := t.Context()

	state, err := client.GetLabelState(ctx)
	if err != nil || len(state.Labels) != 1 || state.Labels[0].ID != "1" || state.Version != 7 {
		t.Fatalf("GetLabelState numeric IDs failed: state=%+v err=%v", state, err)
	}
	onlines, err := client.GetFriendOnlines(ctx)
	if err != nil || len(onlines) != 2 || onlines[0] != "1001" || onlines[1] != "1002" {
		t.Fatalf("GetFriendOnlines object array failed: onlines=%v err=%v", onlines, err)
	}
	pending, err := client.GetPendingGroupMembers(ctx, "g1")
	if err != nil || len(pending) != 1 || pending[0] != "2001" {
		t.Fatalf("GetPendingGroupMembers object array failed: pending=%v err=%v", pending, err)
	}
	blocked, err := client.GetGroupBlockedMember(ctx, "g1", 1, 20)
	if err != nil || len(blocked) != 1 || blocked[0] != "3001" {
		t.Fatalf("GetGroupBlockedMember object array failed: blocked=%v err=%v", blocked, err)
	}
	cloudMsgs, err := client.FetchCloudHistory(ctx, "u1", "user")
	if err != nil || len(cloudMsgs) != 1 || cloudMsgs[0].Content != "Hello cloud" {
		t.Fatalf("FetchCloudHistory string-encoded groupMsgs failed: len=%d err=%v", len(cloudMsgs), err)
	}

	// Repeated HTTP 404 on an endpoint returns IsHTTPNotFound and must NOT trip the account-wide anti-ban circuit breaker.
	for range 5 {
		_, err := client.DoEncryptedGET(ctx, svcChat, "/api/missing/endpoint", nil)
		if err == nil || !IsHTTPNotFound(err) {
			t.Fatalf("expected IsHTTPNotFound error, got %v", err)
		}
	}
	if limiter.State() != antiban.StateClosed {
		t.Fatalf("HTTP 404 unexpectedly tripped circuit breaker: state=%s", limiter.State())
	}

	// Half-open probe hitting HTTP 404 must release halfOpenBusy so a subsequent valid call closes the circuit.
	halfLim := antiban.NewLimiter(antiban.Config{
		Capacity:         10,
		RefillPerSecond:  10,
		FailureThreshold: 1,
		OpenCooldown:     time.Millisecond,
	})
	halfClient, err := NewClient(srv.Client(), halfLim, auth.PersistedSession{
		UID:      "u-half",
		IMEI:     "imei-half",
		ZpwEnk:   zpwEnk,
		Language: "vi",
	})
	if err != nil {
		t.Fatalf("NewClient half-open: %v", err)
	}
	halfClient.SetFallbackBaseURL(srv.URL)
	halfLim.RecordFailure()
	time.Sleep(5 * time.Millisecond)
	if halfLim.State() != antiban.StateHalfOpen {
		t.Fatalf("expected half_open before 404 probe, got %s", halfLim.State())
	}
	if _, err := halfClient.DoEncryptedGET(ctx, svcChat, "/api/missing/endpoint", nil); !IsHTTPNotFound(err) {
		t.Fatalf("expected 404 during half-open probe, got %v", err)
	}
	if _, err := halfClient.GetFriendOnlines(ctx); err != nil {
		t.Fatalf("subsequent call after 404 half-open probe deadlocked or failed: %v", err)
	}
	if halfLim.State() != antiban.StateClosed {
		t.Fatalf("expected circuit closed after successful probe, got %s", halfLim.State())
	}
}

func TestStickerV2AndAliasListV2Pagination(t *testing.T) {
	t.Parallel()

	zpwEnk := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	var aliasCalls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/message/sticker/category/list/v2":
			respondEnc(w, zpwEnk, map[string]any{
				"list": []map[string]any{
					{"id": 10042, "name": "Ami Bụng Bự", "iconUrl": "https://zalo-api.zadn.vn/icon.png", "total": 24},
				},
			})
		case "/api/message/sticker/suggest/stickers":
			respondEnc(w, zpwEnk, map[string]any{
				"sugg_sticker": []map[string]any{
					{"sticker_id": 5001, "cate_id": 10042, "type": 1, "text": "hello"},
				},
			})
		case "/api/message/sticker/sticker_detail":
			respondEnc(w, zpwEnk, map[string]any{
				"id":         5001,
				"cateId":     10042,
				"type":       1,
				"stickerUrl": "https://zalo-api.zadn.vn/5001.png",
			})
		case "/api/alias/list/v2":
			aliasCalls++
			if aliasCalls == 1 {
				respondEnc(w, zpwEnk, map[string]any{
					"items":   []map[string]any{{"userId": "u1", "alias": "Anh A"}},
					"hasMore": 1,
				})
				return
			}
			respondEnc(w, zpwEnk, map[string]any{
				"items":   []map[string]any{{"userId": "u2", "alias": "Chị B"}},
				"hasMore": 0,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	limiter := antiban.NewLimiter(antiban.Config{
		Capacity:         50,
		RefillPerSecond:  50,
		FailureThreshold: 5,
		OpenCooldown:     time.Minute,
	})
	client, err := NewClient(srv.Client(), limiter, auth.PersistedSession{
		UID:      "u-self",
		IMEI:     "imei-1",
		ZpwEnk:   zpwEnk,
		Language: "vi",
		ServiceMapV3: map[string][]string{
			svcSticker: {srv.URL},
			svcAlias:   {srv.URL},
		},
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	ctx := t.Context()

	cats, err := client.GetStickerCategories(ctx)
	if err != nil || len(cats) != 1 || cats[0].ID != 10042 || cats[0].Name != "Ami Bụng Bự" {
		t.Fatalf("GetStickerCategories v2 = %+v, err=%v", cats, err)
	}
	stickers, err := client.GetStickers(ctx, "hello")
	if err != nil || len(stickers) != 1 || stickers[0].ID != 5001 || stickers[0].CateID != 10042 || stickers[0].WebpURL == "" {
		t.Fatalf("GetStickers suggest/stickers = %+v, err=%v", stickers, err)
	}
	details, err := client.GetStickersDetail(ctx, []int{5001})
	if err != nil || len(details) != 1 || details[0].ID != 5001 {
		t.Fatalf("GetStickersDetail singular sid = %+v, err=%v", details, err)
	}
	aliases, err := client.GetAliasList(ctx)
	if err != nil || len(aliases) != 2 || aliases["u1"] != "Anh A" || aliases["u2"] != "Chị B" {
		t.Fatalf("GetAliasList v2 paginated = %+v, err=%v", aliases, err)
	}
}

func TestSendLinkAndScanURLWireFormat(t *testing.T) {
	t.Parallel()

	zpwEnk := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	var (
		scanParams      map[string]any
		userLinkParams  map[string]any
		groupLinkParams map[string]any
		parseLinkCalls  int
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var rawEnc string
		if r.Method == http.MethodGet {
			rawEnc = r.URL.Query().Get("params")
		} else {
			_ = r.ParseForm()
			rawEnc = r.FormValue("params")
		}
		var payload map[string]any
		if rawEnc != "" {
			if plain, err := crypto.DecryptSessionPayload(zpwEnk, rawEnc); err == nil {
				_ = json.Unmarshal(plain, &payload)
			}
		}
		switch r.URL.Path {
		case "/api/message/scanurl":
			scanParams = payload
			respondEnc(w, zpwEnk, map[string]any{"isSafe": true})
		case "/api/message/parselink":
			parseLinkCalls++
			respondEnc(w, zpwEnk, map[string]any{
				"data": map[string]any{
					"href":  "https://example.com",
					"src":   "example.com",
					"title": "Example Site",
					"desc":  "Summary",
					"thumb": "https://cdn.example.com/og.jpg",
					"media": map[string]any{"type": 0, "count": 0},
				},
			})
		case "/api/message/link":
			userLinkParams = payload
			respondEnc(w, zpwEnk, map[string]any{"msgId": "link-u-1"})
		case "/api/group/sendlink":
			groupLinkParams = payload
			respondEnc(w, zpwEnk, map[string]any{"msgId": "link-g-1"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	limiter := antiban.NewLimiter(antiban.Config{
		Capacity:         50,
		RefillPerSecond:  50,
		FailureThreshold: 5,
		OpenCooldown:     time.Minute,
	})
	client, err := NewClient(srv.Client(), limiter, auth.PersistedSession{
		UID:      "u-self",
		IMEI:     "imei-link",
		ZpwEnk:   zpwEnk,
		Language: "vi",
		ServiceMapV3: map[string][]string{
			svcFile:  {srv.URL},
			svcChat:  {srv.URL},
			svcGroup: {srv.URL},
		},
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	ctx := t.Context()

	scanRes, err := client.ScanURL(ctx, "example.com")
	if err != nil || !scanRes.IsSafe || scanRes.URL != "https://example.com" {
		t.Fatalf("ScanURL = %+v, err=%v", scanRes, err)
	}
	if _, hasIMEI := scanParams["imei"]; hasIMEI {
		t.Fatalf("ScanURL must not inject imei (causes Zalo wire error 114): %+v", scanParams)
	}
	if scanParams["url"] != "https://example.com" {
		t.Fatalf("ScanURL normalized url = %v, want https://example.com", scanParams["url"])
	}

	// SendLinkWithOptions auto-populates metadata from parseLink when omitted.
	uMsgID, err := client.SendLinkWithOptions(ctx, SendLinkInput{
		ThreadID:   "u-99",
		ThreadType: "user",
		URL:        "example.com",
	})
	if err != nil || uMsgID != "link-u-1" || parseLinkCalls == 0 {
		t.Fatalf("SendLinkWithOptions(user) = %q err=%v parseCalls=%d", uMsgID, err, parseLinkCalls)
	}
	if _, hasIMEI := userLinkParams["imei"]; hasIMEI {
		t.Fatalf("user /api/message/link must omit imei: %+v", userLinkParams)
	}
	if userLinkParams["msg"] != "https://example.com" || userLinkParams["title"] != "Example Site" || userLinkParams["src"] != "example.com" {
		t.Fatalf("unexpected user link params: %+v", userLinkParams)
	}
	if mediaJSON, ok := userLinkParams["media"].(string); !ok || !strings.HasPrefix(mediaJSON, "{") {
		t.Fatalf("user link media must be JSON object string, got %#v", userLinkParams["media"])
	}

	gMsgID, err := client.SendLinkWithOptions(ctx, SendLinkInput{
		ThreadID:   "g-88",
		ThreadType: "group",
		URL:        "https://example.com",
		Message:    "Xem link",
	})
	if err != nil || gMsgID != "link-g-1" {
		t.Fatalf("SendLinkWithOptions(group) = %q err=%v", gMsgID, err)
	}
	if groupLinkParams["grid"] != "g-88" || groupLinkParams["imei"] != "imei-link" || groupLinkParams["msg"] != "Xem link https://example.com" {
		t.Fatalf("unexpected group link params: %+v", groupLinkParams)
	}
}

func TestGetUserInfoChunkingUnchangedAndGetUnreadMarkTyped(t *testing.T) {
	t.Parallel()

	zpwEnk := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	var profileBatches atomic.Int32
	client := newFullTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/social/friend/getprofiles/v2":
			profileBatches.Add(1)
			_ = r.ParseForm()
			dec, _ := crypto.DecryptSessionPayload(zpwEnk, r.FormValue("params"))
			var payload struct {
				Map []string `json:"friend_pversion_map"`
			}
			_ = json.Unmarshal(dec, &payload)
			changed := make(map[string]any)
			unchanged := make(map[string]any)
			for i, entry := range payload.Map {
				uid := strings.TrimSuffix(entry, "_0")
				switch i % 3 {
				case 0:
					changed[entry] = map[string]any{"userId": uid, "displayName": "User " + uid, "avt": "https://cdn/" + uid + ".jpg"}
				case 1:
					unchanged[entry] = map[string]any{"dName": "Unchanged " + uid}
				default:
					changed[entry] = map[string]any{"userId": uid} // empty name must NOT fall back to uid
				}
			}
			respondEnc(w, zpwEnk, map[string]any{
				"changed_profiles":   changed,
				"unchanged_profiles": unchanged,
			})
		case "/api/conv/getUnreadMark":
			respondEnc(w, zpwEnk, map[string]any{
				"data": map[string]any{
					"convsUser":  []string{"1001"},
					"convsGroup": []string{"2002"},
				},
			})
		default:
			http.NotFound(w, r)
		}
	})

	uids := make([]string, 60)
	for i := range uids {
		uids[i] = "1398368372169502" + string(rune('0'+i/10)) + string(rune('0'+i%10))
	}
	recs, err := client.GetUserInfo(t.Context(), uids)
	if err != nil {
		t.Fatalf("GetUserInfo(60): %v", err)
	}
	if profileBatches.Load() != 2 {
		t.Fatalf("expected 2 batches (50 + 10), got %d", profileBatches.Load())
	}
	if len(recs) != 60 {
		t.Fatalf("expected 60 profiles, got %d", len(recs))
	}
	byUID := make(map[string]FriendRecord, len(recs))
	for _, r := range recs {
		if strings.HasSuffix(r.UID, "_0") {
			t.Fatalf("UID retained _0 suffix: %q", r.UID)
		}
		byUID[r.UID] = r
	}
	if r0 := byUID[uids[0]]; r0.Name != "User "+uids[0] || r0.AvatarURL != "https://cdn/"+uids[0]+".jpg" {
		t.Fatalf("unexpected changed profile[0]: %+v", r0)
	}
	if r1 := byUID[uids[1]]; r1.Name != "Unchanged "+uids[1] {
		t.Fatalf("unexpected unchanged profile[1]: %+v", r1)
	}
	if r2 := byUID[uids[2]]; r2.Name != "" {
		t.Fatalf("empty profile must not poison Name with raw UID, got %+v", r2)
	}

	typed, err := client.GetUnreadMarkTyped(t.Context())
	if err != nil || len(typed) != 2 {
		t.Fatalf("GetUnreadMarkTyped = (%+v, %v)", typed, err)
	}
	if typed[0].ThreadID != "1001" || typed[0].ThreadType != "user" || typed[1].ThreadID != "2002" || typed[1].ThreadType != "group" {
		t.Fatalf("unexpected typed unread marks: %+v", typed)
	}
}

func TestFriendRequestsWireProtocolAlignment(t *testing.T) {
	t.Parallel()

	zpwEnk := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	var (
		recommendsMode atomic.Int32
		capturedParams = make(map[string]map[string]any)
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var encParams string
		if r.Method == http.MethodGet {
			encParams = r.URL.Query().Get("params")
		} else {
			_ = r.ParseForm()
			encParams = r.FormValue("params")
		}
		if encParams != "" {
			if dec, err := crypto.DecryptSessionPayload(zpwEnk, encParams); err == nil {
				var m map[string]any
				if json.Unmarshal(dec, &m) == nil {
					capturedParams[r.URL.Path] = m
				}
			}
		}

		switch r.URL.Path {
		case "/api/friend/recommendsv2/list":
			switch recommendsMode.Load() {
			case 0:
				respondEnc(w, zpwEnk, map[string]any{
					"expiredDuration": 3600,
					"collapseMsgListConfig": map[string]any{
						"collapseId":    0,
						"collapseXItem": 3,
						"collapseYItem": 3,
					},
					"recommItems": []map[string]any{
						{
							"recommItemType": 1,
							"dataInfo": map[string]any{
								"userId":      "u-in-1",
								"zaloName":    "Lan Zalo",
								"displayName": "Lan Nguyen",
								"avatar":      "https://cdn/lan.jpg",
								"type":        0,
								"recommType":  2,
								"recommSrc":   30,
								"recommTime":  1700001234,
								"recommInfo": map[string]any{
									"suggestWay": 0,
									"source":     30,
									"message":    "Xin chao ket ban",
									"customText": nil,
								},
								"isSeenFriendReq": false,
							},
						},
						{
							"recommItemType": 1,
							"dataInfo": map[string]any{
								"userId":      "u-rec-1",
								"zaloName":    "Hung",
								"displayName": "Hung Tran",
								"avatar":      "https://cdn/hung.jpg",
								"type":        0,
								"recommType":  1,
								"recommSrc":   12,
								"recommTime":  1700005678,
								"recommInfo": map[string]any{
									"suggestWay": 1,
									"source":     12,
									"message":    "",
									"customText": "Goi y ket ban",
								},
								"isSeenFriendReq": true,
							},
						},
					},
				})
			case 1:
				respondEnc(w, zpwEnk, map[string]any{
					"expiredDuration": 3600,
					"recommItems":     []any{},
				})
			case 2:
				respondEnc(w, zpwEnk, map[string]any{
					"expiredDuration": 3600,
					"recommItems":     nil,
				})
			}
		case "/api/friend/requested/list":
			env, _ := json.Marshal(map[string]any{"error_code": 112, "error_message": "No sent friend requests"})
			_, _ = w.Write(env)
		case "/api/friend/sendreq", "/api/friend/accept", "/api/friend/reject", "/api/friend/undo":
			respondEnc(w, zpwEnk, map[string]any{"ok": true})
		case "/api/friend/reqstatus":
			respondEnc(w, zpwEnk, map[string]any{
				"addFriendPrivacy": 1,
				"isSeenFriendReq":  true,
				"is_friend":        0,
				"is_requested":     false,
				"is_requesting":    true,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	lim := antiban.NewLimiter(antiban.Config{
		Capacity:              100,
		RefillPerSecond:       100,
		FailureThreshold:      2,
		OpenCooldown:          time.Minute,
		MaxWritesPerHour:      100,
		MaxDestructivePerHour: 100,
	})
	client, err := NewClient(srv.Client(), lim, auth.PersistedSession{
		UID:        "self-1",
		IMEI:       "imei-fr",
		UserAgent:  "UA/1",
		ZpwEnk:     zpwEnk,
		Language:   "vi",
		APIVersion: 695,
		APIType:    30,
		ServiceMapV3: map[string][]string{
			svcFriend: {srv.URL},
		},
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	ctx := t.Context()

	// 1. recommendsv2/list shape (nested dataInfo.recommType, recommInfo, bool isSeenFriendReq).
	items, err := client.GetFriendRecommendations(ctx)
	if err != nil {
		t.Fatalf("GetFriendRecommendations: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("got %d items, want 2: %+v", len(items), items)
	}
	if items[0].UID != "u-in-1" || items[0].Type != 2 || items[0].Message != "Xin chao ket ban" || items[0].Source != 30 || items[0].CreatedAt != 1700001234 || items[0].IsSeen {
		t.Fatalf("incoming item mismatch: %+v", items[0])
	}
	if items[1].UID != "u-rec-1" || items[1].Type != 1 || items[1].Message != "Goi y ket ban" || items[1].Source != 12 || items[1].CreatedAt != 1700005678 || !items[1].IsSeen {
		t.Fatalf("recommendation item mismatch: %+v", items[1])
	}

	// 2. Empty and null recommItems with expiredDuration must return empty slice without error.
	recommendsMode.Store(1)
	if emptyItems, err := client.GetFriendRecommendations(ctx); err != nil || len(emptyItems) != 0 {
		t.Fatalf("empty recommItems = (%+v, %v), want ([], nil)", emptyItems, err)
	}
	recommendsMode.Store(2)
	if nullItems, err := client.GetFriendRecommendations(ctx); err != nil || len(nullItems) != 0 {
		t.Fatalf("null recommItems = (%+v, %v), want ([], nil)", nullItems, err)
	}

	// 3. Error 112 on /api/friend/requested/list returns empty slice and NEVER trips limiter.
	for i := range 3 {
		sent, err := client.GetSentFriendRequest(ctx)
		if err != nil || len(sent) != 0 {
			t.Fatalf("call %d GetSentFriendRequest = (%+v, %v), want ([], nil)", i, sent, err)
		}
		if lim.State() != antiban.StateClosed {
			t.Fatalf("call %d limiter state = %s, want closed", i, lim.State())
		}
	}

	// 4. SendFriendRequest, AcceptFriendRequest, RejectFriendRequest, UndoFriendRequest payloads.
	if err := client.SendFriendRequest(ctx, "u-target", "Chao ban"); err != nil {
		t.Fatalf("SendFriendRequest: %v", err)
	}
	sendP := capturedParams["/api/friend/sendreq"]
	if sendP["toid"] != "u-target" || sendP["msg"] != "Chao ban" || sendP["imei"] != "imei-fr" || sendP["language"] != "vi" || sendP["srcParams"] != `{"uidTo":"u-target"}` {
		t.Fatalf("unexpected sendreq params: %+v", sendP)
	}

	if err := client.AcceptFriendRequest(ctx, "u-target"); err != nil {
		t.Fatalf("AcceptFriendRequest: %v", err)
	}
	acceptP := capturedParams["/api/friend/accept"]
	if _, hasIMEI := acceptP["imei"]; hasIMEI {
		t.Fatalf("accept must omit imei: %+v", acceptP)
	}
	if acceptP["fid"] != "u-target" || acceptP["language"] != "vi" || len(acceptP) != 2 {
		t.Fatalf("unexpected accept params: %+v", acceptP)
	}

	if err := client.RejectFriendRequest(ctx, "u-target"); err != nil {
		t.Fatalf("RejectFriendRequest: %v", err)
	}
	rejectP := capturedParams["/api/friend/reject"]
	if _, hasIMEI := rejectP["imei"]; hasIMEI {
		t.Fatalf("reject must omit imei: %+v", rejectP)
	}
	if rejectP["fid"] != "u-target" || len(rejectP) != 1 {
		t.Fatalf("unexpected reject params: %+v", rejectP)
	}

	if err := client.UndoFriendRequest(ctx, "u-target"); err != nil {
		t.Fatalf("UndoFriendRequest: %v", err)
	}
	undoP := capturedParams["/api/friend/undo"]
	if _, hasIMEI := undoP["imei"]; hasIMEI {
		t.Fatalf("undo must omit imei: %+v", undoP)
	}
	if undoP["fid"] != "u-target" || len(undoP) != 1 {
		t.Fatalf("unexpected undo params: %+v", undoP)
	}

	// 5. GetFriendRequestStatus decodes is_requesting into IsReceiving.
	st, err := client.GetFriendRequestStatus(ctx, "u-target")
	if err != nil {
		t.Fatalf("GetFriendRequestStatus: %v", err)
	}
	if !st.IsReceiving || st.IsRequested || st.IsFriend {
		t.Fatalf("unexpected status: %+v", st)
	}
}

func TestPhase1To4APIWirePayloads(t *testing.T) {
	t.Parallel()

	zpwEnk := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	var (
		captured       = make(map[string]map[string]any)
		qrMode         atomic.Int32
		todoReturnErr  atomic.Bool
		lastMsgsUseAlt atomic.Bool
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var encParams string
		if r.Method == http.MethodGet {
			encParams = r.URL.Query().Get("params")
		} else {
			_ = r.ParseForm()
			encParams = r.FormValue("params")
		}
		if encParams != "" {
			if dec, err := crypto.DecryptSessionPayload(zpwEnk, encParams); err == nil {
				var m map[string]any
				if json.Unmarshal(dec, &m) == nil {
					captured[r.URL.Path] = m
				}
			}
		}
		switch r.URL.Path {
		case "/api/friend/mget-qr":
			switch qrMode.Load() {
			case 0:
				respondEnc(w, zpwEnk, map[string]any{"u-card": "https://qr.zalo/u-card.png"})
			default:
				respondEnc(w, zpwEnk, map[string]any{})
			}
		case "/api/group/forward", "/api/message/forward",
			"/api/message/sendfriend", "/api/group/sendfriend",
			"/api/message/gif", "/api/group/gif":
			respondEnc(w, zpwEnk, map[string]any{"msgId": "msg-ok"})
		case "/api/group/leave", "/api/group/setting/update",
			"/api/board/unpinv2", "/api/friendboard/multi_unpin",
			"/api/message/sticker/personalized/update":
			respondEnc(w, zpwEnk, map[string]any{"ok": true})
		case "/api/board/pin/list":
			respondEnc(w, zpwEnk, map[string]any{"items": []map[string]any{
				{"id": "pin-1", "boardType": 2, "msgId": "m-1", "title": "Pinned"},
			}})
		case "/api/friendboard/create":
			respondEnc(w, zpwEnk, map[string]any{"id": "fb-pin-1"})
		case "/api/board/personal/list":
			if todoReturnErr.Load() {
				env, _ := json.Marshal(map[string]any{"error_code": -69, "error_message": "unsupported"})
				_, _ = w.Write(env)
				return
			}
			respondEnc(w, zpwEnk, map[string]any{"items": []map[string]any{
				{"id": "td-1", "title": "Review PR", "status": 0, "dueDate": 1700001000},
			}})
		case "/api/board/personal/todo/create":
			if todoReturnErr.Load() {
				env, _ := json.Marshal(map[string]any{"error_code": -69, "error_message": "unsupported"})
				_, _ = w.Write(env)
				return
			}
			respondEnc(w, zpwEnk, map[string]any{"id": "td-new"})
		case "/api/board/personal/todo/status", "/api/board/personal/delete":
			if todoReturnErr.Load() {
				env, _ := json.Marshal(map[string]any{"error_code": -69, "error_message": "unsupported"})
				_, _ = w.Write(env)
				return
			}
			respondEnc(w, zpwEnk, map[string]any{"ok": true})
		case "/api/message/getStatusMsg", "/api/group/getStatusMsg":
			respondEnc(w, zpwEnk, map[string]any{"status": 2, "seenUids": []string{"u-2"}, "deliverUids": []string{"u-2", "u-3"}})
		case "/api/preloadconvers/get-last-msgs":
			if lastMsgsUseAlt.Load() {
				http.NotFound(w, r)
				return
			}
			respondEnc(w, zpwEnk, map[string]any{
				"msgs":      []map[string]any{{"msgId": "10", "uidFrom": "u-1", "idTo": "u-self", "msgType": "webchat", "content": "hi", "ts": 1000}},
				"groupMsgs": []map[string]any{{"msgId": "11", "uidFrom": "u-2", "idTo": "g-1", "msgType": "webchat", "content": "hey", "ts": 1001}},
			})
		case "/api/message/sticker/personalized/list", "/api/message/sticker/suggestion":
			respondEnc(w, zpwEnk, map[string]any{"list": []map[string]any{{"id": 777, "cateId": 12, "type": 1}}})
		case "/api/friend/blocked/list":
			respondEnc(w, zpwEnk, map[string]any{"list": []map[string]any{{"userId": "blk-1", "displayName": "Blocked User"}}})
		case "/api/social/profile/extra":
			respondEnc(w, zpwEnk, map[string]any{"bio": "Founder", "verified": true})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	lim := antiban.NewLimiter(antiban.Config{Capacity: 100, RefillPerSecond: 100, FailureThreshold: 5, OpenCooldown: time.Minute})
	client, err := NewClient(srv.Client(), lim, auth.PersistedSession{
		UID: "u-self", IMEI: "imei-x", ZpwEnk: zpwEnk, Language: "vi",
		ServiceMapV3: map[string][]string{
			svcChat: {srv.URL}, svcGroup: {srv.URL}, svcFile: {srv.URL},
			svcFriend: {srv.URL}, svcGroupBoard: {srv.URL}, svcFriendBoard: {srv.URL},
			svcConversation: {srv.URL}, svcSticker: {srv.URL}, svcProfile: {srv.URL},
		},
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	ctx := t.Context()

	// 1. SendCard auto-GetQR + group DoClassEncryptedPOSTExact omitting imei
	if _, err := client.SendCard(ctx, SendCardInput{ThreadID: "g-1", ThreadType: "group", UserID: "u-card"}); err != nil {
		t.Fatalf("SendCard group: %v", err)
	}
	gf := captured["/api/group/forward"]
	if _, hasIMEI := gf["imei"]; hasIMEI {
		t.Fatalf("group forward SendCard must omit imei: %+v", gf)
	}
	if gf["grid"] != "g-1" || gf["visibility"] != float64(0) {
		t.Fatalf("unexpected group forward params: %+v", gf)
	}
	if msgInfo, _ := gf["msgInfo"].(string); !strings.Contains(msgInfo, "https://qr.zalo/u-card.png") {
		t.Fatalf("expected auto-populated qrCodeUrl in msgInfo, got %q", msgInfo)
	}
	qrMode.Store(1)
	if _, err := client.SendCard(ctx, SendCardInput{ThreadID: "u-1", ThreadType: "user", UserID: "u-card"}); err == nil {
		t.Fatal("expected error when QRCodeURL cannot be resolved")
	}

	// 2. SendFriendCard (1-1 + group)
	if _, err := client.SendFriendCard(ctx, SendCardNativeInput{ThreadID: "u-1", ThreadType: "user", UserID: "u-2", PhoneReq: true}); err != nil {
		t.Fatalf("SendFriendCard 1-1: %v", err)
	}
	if sf := captured["/api/message/sendfriend"]; sf["toid"] != "u-1" || sf["userId"] != "u-2" || sf["phoneReq"] != float64(1) || sf["imei"] != "imei-x" {
		t.Fatalf("unexpected /api/message/sendfriend params: %+v", sf)
	}
	if _, err := client.SendFriendCard(ctx, SendCardNativeInput{ThreadID: "g-1", ThreadType: "group", UserID: "u-2"}); err != nil {
		t.Fatalf("SendFriendCard group: %v", err)
	}
	if gf2 := captured["/api/group/sendfriend"]; gf2["grid"] != "g-1" || gf2["visibility"] != float64(0) || gf2["phoneReq"] != float64(0) {
		t.Fatalf("unexpected /api/group/sendfriend params: %+v", gf2)
	}

	// 3. LeaveGroup + LockViewMember
	if err := client.LeaveGroup(ctx, "g-1", true); err != nil {
		t.Fatalf("LeaveGroup: %v", err)
	}
	if lg := captured["/api/group/leave"]; lg["language"] != "vi" || lg["silent"] != float64(1) || lg["grids"] == nil {
		t.Fatalf("unexpected LeaveGroup params: %+v", lg)
	}
	lockView := true
	if err := client.UpdateGroupSettingsTyped(ctx, "g-1", GroupSettingsInput{LockViewMember: &lockView}); err != nil {
		t.Fatalf("UpdateGroupSettingsTyped: %v", err)
	}
	if gs := captured["/api/group/setting/update"]; gs["lockViewMember"] != float64(1) {
		t.Fatalf("expected lockViewMember=1, got %+v", gs)
	}

	// 4. ClientMessageType additions + GetMessageStatus + GetLastMsgs
	for mt, want := range map[string]int{
		"chat.link": 40, "web_link": 40,
		"chat.undo": 45, "undo": 45,
		"chat.webcontent": 52, "chat.webcontent.v2": 61,
	} {
		if got := ClientMessageType(mt); got != want {
			t.Fatalf("ClientMessageType(%q) = %d, want %d", mt, got, want)
		}
	}
	stMsg, err := client.GetMessageStatus(ctx, "g-1", "group", "m-99")
	if err != nil || stMsg.Status != 2 || len(stMsg.Seen) != 1 || len(stMsg.Delivered) != 2 {
		t.Fatalf("GetMessageStatus = (%+v, %v)", stMsg, err)
	}
	lastMsgs, err := client.GetLastMsgs(ctx, 1700000000000)
	if err != nil || len(lastMsgs) != 2 || lastMsgs[1].Cmd != int(wire.CmdGroupMsg) {
		t.Fatalf("GetLastMsgs = (%+v, %v)", lastMsgs, err)
	}

	// 5. Group & Friend pins + Personal To-Do + -69 sentinel
	pins, err := client.ListGroupPins(ctx, "g-1")
	if err != nil || len(pins) != 1 || pins[0].ID != "pin-1" {
		t.Fatalf("ListGroupPins = (%+v, %v)", pins, err)
	}
	if err := client.UnpinGroupMessage(ctx, "g-1", "pin-1"); err != nil {
		t.Fatalf("UnpinGroupMessage: %v", err)
	}
	if fbID, err := client.CreateFriendPin(ctx, FriendPinInput{FriendUID: "u-1", MsgID: "m-1", MsgType: "chat.link", Title: "Docs"}); err != nil || fbID != "fb-pin-1" {
		t.Fatalf("CreateFriendPin = (%q, %v)", fbID, err)
	}
	if fp := captured["/api/friendboard/create"]; fp["msgType"] != float64(40) {
		t.Fatalf("expected msgType=40 in friendboard/create, got %+v", fp)
	}
	if err := client.UnpinFriendMessages(ctx, "u-1", []string{"fb-pin-1"}); err != nil {
		t.Fatalf("UnpinFriendMessages: %v", err)
	}

	todos, err := client.ListPersonalTodos(ctx)
	if err != nil || len(todos) != 1 || todos[0].ID != "td-1" {
		t.Fatalf("ListPersonalTodos = (%+v, %v)", todos, err)
	}
	if id, err := client.CreatePersonalTodo(ctx, PersonalTodoInput{Title: "Ship", DueAt: 1700002000}); err != nil || id != "td-new" {
		t.Fatalf("CreatePersonalTodo = (%q, %v)", id, err)
	}
	if err := client.UpdatePersonalTodoStatus(ctx, "td-1", true); err != nil {
		t.Fatalf("UpdatePersonalTodoStatus: %v", err)
	}
	if err := client.DeletePersonalTodo(ctx, "td-1"); err != nil {
		t.Fatalf("DeletePersonalTodo: %v", err)
	}
	todoReturnErr.Store(true)
	if _, err := client.ListPersonalTodos(ctx); !errors.Is(err, ErrPersonalTodoUnsupported) {
		t.Fatalf("expected ErrPersonalTodoUnsupported on -69, got %v", err)
	}

	// 6. GIF, Personalized Stickers, Blocked Friends, Profile Extra
	if _, err := client.SendGIF(ctx, "g-1", "group", SendGIFInput{URL: "https://giphy.com/a.gif"}); err != nil {
		t.Fatalf("SendGIF: %v", err)
	}
	if pSt, err := client.GetPersonalizedStickers(ctx); err != nil || len(pSt) != 1 {
		t.Fatalf("GetPersonalizedStickers = (%+v, %v)", pSt, err)
	}
	if err := client.UpdatePersonalizedStickers(ctx, []int{777}); err != nil {
		t.Fatalf("UpdatePersonalizedStickers: %v", err)
	}
	if sSt, err := client.GetStickerSuggestion(ctx, "hi"); err != nil || len(sSt) != 1 {
		t.Fatalf("GetStickerSuggestion = (%+v, %v)", sSt, err)
	}
	if blk, err := client.GetBlockedFriends(ctx); err != nil || len(blk) != 1 || blk[0].UID != "blk-1" {
		t.Fatalf("GetBlockedFriends = (%+v, %v)", blk, err)
	}
	if ext, err := client.GetProfileExtra(ctx, "u-1"); err != nil || ext["bio"] != "Founder" {
		t.Fatalf("GetProfileExtra = (%+v, %v)", ext, err)
	}
}

func TestSanitizeFriendRequestMessageAndParseList(t *testing.T) {
	t.Parallel()

	if got := SanitizeFriendRequestMessage(
		"  ",
		`{"suggestionType":55,"enable_chat_suggestion":0}`,
		`[{"code":"meta"}]`,
		"  Xin chào, mình muốn kết bạn  ",
	); got != "Xin chào, mình muốn kết bạn" {
		t.Fatalf("SanitizeFriendRequestMessage = %q, want greeting", got)
	}
	if got := SanitizeFriendRequestMessage(`{"suggestionType":55}`, `[]`); got != "" {
		t.Fatalf("SanitizeFriendRequestMessage JSON-only = %q, want empty", got)
	}
	if got := SanitizeFriendRequestMessage("\ufeff{\"suggestionType\":55}", "\ufeff  Chào bạn \ufeff"); got != "Chào bạn" {
		t.Fatalf("SanitizeFriendRequestMessage BOM = %q, want greeting", got)
	}
	if got := SanitizeFriendRequestMessage("[VIP] Chào bạn"); got != "[VIP] Chào bạn" {
		t.Fatalf("SanitizeFriendRequestMessage bracketed text = %q", got)
	}

	raw, err := json.Marshal(map[string]any{
		"recommItems": []map[string]any{
			{
				"dataInfo": map[string]any{
					"userId":      "u-meta-only",
					"displayName": "Minh",
					"recommType":  1,
					"description": `{"suggestionType":55,"enable_chat_suggestion":0}`,
					"recommInfo": map[string]any{
						"message":    `{"suggestionType":55}`,
						"customText": `{"suggestionType":55,"enable_chat_suggestion":0}`,
					},
				},
			},
			{
				"dataInfo": map[string]any{
					"userId":      "u-fallback-desc",
					"displayName": "Lan",
					"recommType":  2,
					"description": "Em chào anh ạ",
					"recommInfo": map[string]any{
						"message":    "",
						"customText": `{"suggestionType":55,"enable_chat_suggestion":0}`,
					},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("marshal recommItems: %v", err)
	}
	items, err := parseFriendRequestList(raw)
	if err != nil {
		t.Fatalf("parseFriendRequestList recommItems: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 items, got %d", len(items))
	}
	if items[0].UID != "u-meta-only" || items[0].Message != "" {
		t.Fatalf("expected empty sanitized message for u-meta-only, got %+v", items[0])
	}
	if items[1].UID != "u-fallback-desc" || items[1].Message != "Em chào anh ạ" {
		t.Fatalf("expected greeting fallback for u-fallback-desc, got %+v", items[1])
	}

	reqWireRaw, err := json.Marshal(map[string]any{
		"list": []map[string]any{
			{
				"userId":      "u-wire-1",
				"displayName": "Hoa",
				"msg":         "Kết bạn với mình nhé",
				"fReqInfo": map[string]any{
					"message": `{"suggestionType":55,"enable_chat_suggestion":0}`,
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("marshal reqWire: %v", err)
	}
	wireItems, err := parseFriendRequestList(reqWireRaw)
	if err != nil {
		t.Fatalf("parseFriendRequestList reqWire: %v", err)
	}
	if len(wireItems) != 1 || wireItems[0].Message != "Kết bạn với mình nhé" {
		t.Fatalf("expected clean reqWire message, got %+v", wireItems)
	}
}

func TestSendCustomStickerWireFormat(t *testing.T) {
	t.Parallel()

	zpwEnk := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	var (
		userParams  map[string]any
		groupParams map[string]any
		userNRetry  string
		groupNRetry string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		_ = r.ParseForm()
		plain, err := crypto.DecryptSessionPayload(zpwEnk, r.FormValue("params"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var payload map[string]any
		if err := json.Unmarshal(plain, &payload); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		switch r.URL.Path {
		case "/api/message/photo_url":
			userParams = payload
			userNRetry = r.URL.Query().Get("nretry")
			respondEnc(w, zpwEnk, map[string]any{"msgId": "cstick-u-1"})
		case "/api/group/photo_url":
			groupParams = payload
			groupNRetry = r.URL.Query().Get("nretry")
			respondEnc(w, zpwEnk, map[string]any{"msgId": "cstick-g-1"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	limiter := antiban.NewLimiter(antiban.Config{
		Capacity:         50,
		RefillPerSecond:  50,
		FailureThreshold: 5,
		OpenCooldown:     time.Minute,
	})
	client, err := NewClient(srv.Client(), limiter, auth.PersistedSession{
		UID:      "self-1",
		IMEI:     "imei-custom-sticker",
		ZpwEnk:   zpwEnk,
		Language: "vi",
		ServiceMapV3: map[string][]string{
			svcFile: {srv.URL},
		},
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	ctx := t.Context()

	// Validation errors.
	if _, err := client.SendCustomSticker(ctx, SendCustomStickerInput{
		ThreadID:        "",
		AnimatedWebPURL: "https://cdn.example.com/s.webp",
		StaticThumbURL:  "https://cdn.example.com/s.png",
		Width:           256,
		Height:          128,
	}); err == nil {
		t.Fatalf("expected error for empty ThreadID")
	}
	if _, err := client.SendCustomSticker(ctx, SendCustomStickerInput{
		ThreadID:        "u-10",
		AnimatedWebPURL: "https://cdn.example.com/s.webp",
		StaticThumbURL:  "https://cdn.example.com/s.png",
		Width:           0,
		Height:          128,
	}); err == nil {
		t.Fatalf("expected error for non-positive Width")
	}

	// 1-1 custom sticker send.
	uMsgID, err := client.SendCustomSticker(ctx, SendCustomStickerInput{
		ThreadID:        "u-10",
		ThreadType:      "user",
		AnimatedWebPURL: "https://f.zdn.vn/sticker.webp",
		StaticThumbURL:  "https://f.zdn.vn/thumb.png",
		Width:           256,
		Height:          128,
		TTL:             60000,
	})
	if err != nil || uMsgID != "cstick-u-1" {
		t.Fatalf("SendCustomSticker(user) = (%q, %v)", uMsgID, err)
	}
	if userNRetry != "0" {
		t.Fatalf("1-1 photo_url nretry = %q, want 0", userNRetry)
	}
	if userParams["toId"] != "u-10" || userParams["oriUrl"] != "https://f.zdn.vn/sticker.webp" ||
		userParams["hdUrl"] != "https://f.zdn.vn/sticker.webp" || userParams["thumbUrl"] != "https://f.zdn.vn/thumb.png" {
		t.Fatalf("unexpected 1-1 photo_url params: %+v", userParams)
	}
	if _, hasLowerToID := userParams["toid"]; hasLowerToID {
		t.Fatalf("1-1 photo_url must use camelCase toId, not lowercase toid: %+v", userParams)
	}
	if _, hasGrid := userParams["grid"]; hasGrid {
		t.Fatalf("1-1 photo_url must not set grid: %+v", userParams)
	}

	verifyStickerPayload := func(label string, params map[string]any) {
		t.Helper()
		if _, hasIMEI := params["imei"]; hasIMEI {
			t.Fatalf("%s: photo_url must not auto-inject imei: %+v", label, params)
		}
		if params["title"] != "" || params["zsource"] != float64(-1) ||
			params["thumb_width"] != float64(256) || params["thumb_height"] != float64(128) {
			t.Fatalf("%s: missing expected metadata fields: %+v", label, params)
		}
		clientIDVal, okClient := params["clientId"].(float64)
		contentIDVal, okContent := params["contentId"].(float64)
		if !okClient || !okContent || clientIDVal <= 0 || contentIDVal <= 0 || contentIDVal == clientIDVal {
			t.Fatalf("%s: expected distinct positive numeric clientId and contentId, got clientId=%#v contentId=%#v", label, params["clientId"], params["contentId"])
		}

		webpStr, ok := params["webp"].(string)
		if !ok {
			t.Fatalf("%s: webp must be JSON string, got %#v", label, params["webp"])
		}
		var webpObj struct {
			Width  int    `json:"width"`
			Height int    `json:"height"`
			URL    string `json:"url"`
		}
		if err := json.Unmarshal([]byte(webpStr), &webpObj); err != nil {
			t.Fatalf("%s: unmarshal webp: %v", label, err)
		}
		if webpObj.Width != 256 || webpObj.Height != 128 || webpObj.URL != "https://f.zdn.vn/sticker.webp" {
			t.Fatalf("%s: unexpected webp JSON: %+v", label, webpObj)
		}

		jcpStr, ok := params["jcp"].(string)
		if !ok {
			t.Fatalf("%s: jcp must be JSON string, got %#v", label, params["jcp"])
		}
		var jcpObj struct {
			PStickerType int `json:"pStickerType"`
		}
		if err := json.Unmarshal([]byte(jcpStr), &jcpObj); err != nil {
			t.Fatalf("%s: unmarshal jcp: %v", label, err)
		}
		if jcpObj.PStickerType != 1 {
			t.Fatalf("%s: unexpected jcp JSON: %+v", label, jcpObj)
		}

		propsStr, ok := params["properties"].(string)
		if !ok {
			t.Fatalf("%s: properties must be JSON string, got %#v", label, params["properties"])
		}
		var propsObj struct {
			SubType int    `json:"subType"`
			Color   int    `json:"color"`
			Size    int    `json:"size"`
			Type    int    `json:"type"`
			Ext     string `json:"ext"`
		}
		if err := json.Unmarshal([]byte(propsStr), &propsObj); err != nil {
			t.Fatalf("%s: unmarshal properties: %v", label, err)
		}
		if propsObj.Type != 3 || propsObj.SubType != 0 || propsObj.Color != -1 || propsObj.Size != -1 || !strings.HasPrefix(propsObj.Ext, "{") {
			t.Fatalf("%s: unexpected properties JSON: %+v", label, propsObj)
		}
		var extObj struct {
			SSrcStr  string `json:"sSrcStr"`
			SSrcType int    `json:"sSrcType"`
		}
		if err := json.Unmarshal([]byte(propsObj.Ext), &extObj); err != nil {
			t.Fatalf("%s: properties.ext must be valid JSON string: %v", label, err)
		}
		if extObj.SSrcStr != "" || extObj.SSrcType != -1 {
			t.Fatalf("%s: unexpected properties.ext JSON: %+v", label, extObj)
		}
	}
	verifyStickerPayload("1-1", userParams)

	// Group custom sticker send.
	gMsgID, err := client.SendCustomSticker(ctx, SendCustomStickerInput{
		ThreadID:        "g-20",
		ThreadType:      "group",
		AnimatedWebPURL: "https://f.zdn.vn/sticker.webp",
		StaticThumbURL:  "https://f.zdn.vn/thumb.png",
		Width:           256,
		Height:          128,
	})
	if err != nil || gMsgID != "cstick-g-1" {
		t.Fatalf("SendCustomSticker(group) = (%q, %v)", gMsgID, err)
	}
	if groupNRetry != "0" {
		t.Fatalf("group photo_url nretry = %q, want 0", groupNRetry)
	}
	if groupParams["grid"] != "g-20" || groupParams["visibility"] != float64(0) {
		t.Fatalf("unexpected group photo_url params: %+v", groupParams)
	}
	if _, hasToID := groupParams["toId"]; hasToID {
		t.Fatalf("group photo_url must not set toId: %+v", groupParams)
	}
	if _, hasLowerToID := groupParams["toid"]; hasLowerToID {
		t.Fatalf("group photo_url must not set toid: %+v", groupParams)
	}
	verifyStickerPayload("group", groupParams)
}

func TestUploadAttachmentEncryptedQueryWireFormat(t *testing.T) {
	t.Parallel()

	zpwEnk := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	type capturedUpload struct {
		path       string
		queryType  string
		params     map[string]any
		formFields int
		hasChunk   bool
	}
	var got []capturedUpload

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		plain, err := crypto.DecryptSessionPayload(zpwEnk, r.URL.Query().Get("params"))
		if err != nil {
			http.Error(w, "missing/invalid encrypted query params: "+err.Error(), http.StatusBadRequest)
			return
		}
		var params map[string]any
		if err := json.Unmarshal(plain, &params); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		mr, err := r.MultipartReader()
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var (
			formFields int
			hasChunk   bool
		)
		for {
			part, pErr := mr.NextPart()
			if errors.Is(pErr, io.EOF) {
				break
			}
			if pErr != nil {
				http.Error(w, pErr.Error(), http.StatusBadRequest)
				return
			}
			if part.FormName() == "chunkContent" {
				hasChunk = true
			} else {
				formFields++
			}
			_, _ = io.Copy(io.Discard, io.LimitReader(part, 1<<20))
			_ = part.Close()
		}
		got = append(got, capturedUpload{
			path:       r.URL.Path,
			queryType:  r.URL.Query().Get("type"),
			params:     params,
			formFields: formFields,
			hasChunk:   hasChunk,
		})
		respondEnc(w, zpwEnk, map[string]any{
			"normalUrl":    "https://f40-zfcloud.zdn.vn/anim-normal",
			"hdUrl":        "https://f40-zfcloud.zdn.vn/anim-hd",
			"thumbUrl":     "https://f40-zfcloud.zdn.vn/anim-thumb",
			"photoId":      "pid-123",
			"clientFileId": "cfid-456",
		})
	}))
	defer srv.Close()

	limiter := antiban.NewLimiter(antiban.Config{Capacity: 50, RefillPerSecond: 50})
	client, err := NewClient(srv.Client(), limiter, auth.PersistedSession{
		UID:      "self-1",
		IMEI:     "imei-upload",
		ZpwEnk:   zpwEnk,
		Language: "vi",
		ServiceMapV3: map[string][]string{
			svcFile: {srv.URL},
		},
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	userRes, err := client.UploadAttachment(t.Context(), "u-55", "user", "sticker.webp", []byte("RIFF\x00\x00\x00\x00WEBP"))
	if err != nil {
		t.Fatalf("UploadAttachment(user): %v", err)
	}
	if userRes.NormalURL != "https://f40-zfcloud.zdn.vn/anim-normal" ||
		userRes.HdURL != "https://f40-zfcloud.zdn.vn/anim-hd" ||
		userRes.FileID != "pid-123" ||
		userRes.ClientFileID != "cfid-456" {
		t.Fatalf("unexpected user UploadResult: %+v", userRes)
	}

	groupRes, err := client.UploadAttachment(t.Context(), "g-77", "group", "sticker.webp", []byte("RIFF\x00\x00\x00\x00WEBP"))
	if err != nil {
		t.Fatalf("UploadAttachment(group): %v", err)
	}
	if groupRes.NormalURL != "https://f40-zfcloud.zdn.vn/anim-normal" {
		t.Fatalf("unexpected group UploadResult: %+v", groupRes)
	}

	if len(got) != 2 {
		t.Fatalf("expected 2 uploads, got %d", len(got))
	}
	uCap, gCap := got[0], got[1]
	if uCap.path != "/api/message/photo_original/upload" || uCap.queryType != "2" || uCap.formFields != 0 || !uCap.hasChunk {
		t.Fatalf("unexpected user upload capture: %+v", uCap)
	}
	if uCap.params["toid"] != "u-55" || uCap.params["jxl"] != float64(0) || uCap.params["isE2EE"] != float64(0) ||
		uCap.params["chunkId"] != float64(1) || uCap.params["totalChunk"] != float64(1) || uCap.params["imei"] != "imei-upload" {
		t.Fatalf("unexpected user upload encrypted params: %+v", uCap.params)
	}
	if cid, ok := uCap.params["clientId"].(float64); !ok || cid <= 0 {
		t.Fatalf("expected positive numeric clientId in upload params, got %#v", uCap.params["clientId"])
	}

	if gCap.path != "/api/group/photo_original/upload" || gCap.queryType != "11" || gCap.formFields != 0 || !gCap.hasChunk {
		t.Fatalf("unexpected group upload capture: %+v", gCap)
	}
	if gCap.params["grid"] != "g-77" || gCap.params["jxl"] != float64(0) || gCap.params["isE2EE"] != float64(0) {
		t.Fatalf("unexpected group upload encrypted params: %+v", gCap.params)
	}
	if _, hasToID := gCap.params["toid"]; hasToID {
		t.Fatalf("group upload must not set toid: %+v", gCap.params)
	}
}

func TestDeleteMessagesBatchAndMyDocumentsWireFormat(t *testing.T) {
	t.Parallel()

	zpwEnk := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	type capturedCall struct {
		path   string
		params map[string]any
	}
	var calls []capturedCall

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		plain, err := crypto.DecryptSessionPayload(zpwEnk, r.PostForm.Get("params"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var params map[string]any
		if err := json.Unmarshal(plain, &params); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		calls = append(calls, capturedCall{path: r.URL.Path, params: params})
		respondEnc(w, zpwEnk, map[string]any{"status": 0})
	}))
	defer srv.Close()

	limiter := antiban.NewLimiter(antiban.Config{Capacity: 50, RefillPerSecond: 50})
	client, err := NewClient(srv.Client(), limiter, auth.PersistedSession{
		UID:       "self-uid-1",
		Send2MeID: "cloud-send2me-1",
		IMEI:      "imei-del-1",
		ZpwEnk:    zpwEnk,
		Language:  "vi",
		ServiceMapV3: map[string][]string{
			svcChat:  {srv.URL},
			svcGroup: {srv.URL},
		},
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	// 1. My Documents delete coerces onlyMe=1, normalizes ownerId ("self"/"0"/"") -> selfUID,
	//    falls back non-numeric cliMsgId ("opt-abc") -> globalMsgId, and includes imei.
	if err := client.DeleteMessagesBatch(t.Context(), DeleteMessagesBatchInput{
		ThreadID:   "cloud-send2me-1",
		ThreadType: "user",
		OnlyMe:     false,
		Items: []DeleteMessageItem{
			{MsgID: "8513950793063", CliMsgID: "opt-bad-id", OwnerUID: "self"},
			{MsgID: "8513950793064", CliMsgID: "1735000000123", OwnerUID: "0"},
		},
	}); err != nil {
		t.Fatalf("DeleteMessagesBatch(My Documents): %v", err)
	}

	// 2. Normal 1-on-1 delete with onlyMe=false must fail fast before network call.
	if err := client.DeleteMessage(t.Context(), DeleteMessageInput{
		ThreadID:   "friend-2",
		ThreadType: "user",
		MsgID:      "9001",
		OwnerUID:   "friend-2",
		OnlyMe:     false,
	}); !errors.Is(err, ErrDeleteForAllUnsupported) {
		t.Fatalf("1-1 onlyMe=false err = %v, want ErrDeleteForAllUnsupported", err)
	}

	// 3. Group delete with onlyMe=false on own message must fail fast (use undo instead).
	if err := client.DeleteMessage(t.Context(), DeleteMessageInput{
		ThreadID:   "g-50",
		ThreadType: "group",
		MsgID:      "9002",
		OwnerUID:   "self",
		OnlyMe:     false,
	}); !errors.Is(err, ErrDeleteForAllUnsupported) {
		t.Fatalf("group self onlyMe=false err = %v, want ErrDeleteForAllUnsupported", err)
	}

	// 4. Group batch delete uses /api/group/deletemsg WITHOUT imei.
	if err := client.DeleteMessagesBatch(t.Context(), DeleteMessagesBatchInput{
		ThreadID:   "g-50",
		ThreadType: "group",
		OnlyMe:     false,
		Items: []DeleteMessageItem{
			{MsgID: "9003", CliMsgID: "1735000000999", OwnerUID: "member-88"},
		},
	}); err != nil {
		t.Fatalf("DeleteMessagesBatch(group): %v", err)
	}

	if len(calls) != 2 {
		t.Fatalf("expected 2 wire calls, got %d", len(calls))
	}
	cloudCall := calls[0]
	if cloudCall.path != "/api/message/delete" || cloudCall.params["toid"] != "cloud-send2me-1" ||
		cloudCall.params["onlyMe"] != float64(1) || cloudCall.params["imei"] != "imei-del-1" {
		t.Fatalf("unexpected My Documents delete wire payload: %+v", cloudCall)
	}
	msgs, ok := cloudCall.params["msgs"].([]any)
	if !ok || len(msgs) != 2 {
		t.Fatalf("expected 2 msgs in batch, got %#v", cloudCall.params["msgs"])
	}
	m0, _ := msgs[0].(map[string]any)
	m1, _ := msgs[1].(map[string]any)
	if m0["ownerId"] != "self-uid-1" || m0["cliMsgId"] != "8513950793063" || m0["destId"] != "cloud-send2me-1" {
		t.Fatalf("unexpected msg[0] wire entry: %+v", m0)
	}
	if m1["ownerId"] != "self-uid-1" || m1["cliMsgId"] != "1735000000123" {
		t.Fatalf("unexpected msg[1] wire entry: %+v", m1)
	}

	groupCall := calls[1]
	if groupCall.path != "/api/group/deletemsg" || groupCall.params["grid"] != "g-50" || groupCall.params["onlyMe"] != float64(0) {
		t.Fatalf("unexpected group delete wire payload: %+v", groupCall)
	}
	if _, hasIMEI := groupCall.params["imei"]; hasIMEI {
		t.Fatalf("group deletemsg must not include imei: %+v", groupCall.params)
	}
}

func TestForwardMessageWireFormatAndNumericClientID(t *testing.T) {
	t.Parallel()

	zpwEnk := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	type capturedCall struct {
		path   string
		params map[string]any
	}
	var calls []capturedCall

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		plain, err := crypto.DecryptSessionPayload(zpwEnk, r.PostForm.Get("params"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var params map[string]any
		if err := json.Unmarshal(plain, &params); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		calls = append(calls, capturedCall{path: r.URL.Path, params: params})
		switch r.URL.Path {
		case "/api/message/mforward":
			respondEnc(w, zpwEnk, map[string]any{
				"success": []map[string]any{
					{"clientId": "100", "msgId": "fwd-u1"},
					{"clientId": "100", "msgId": "fwd-u2"},
				},
			})
		case "/api/group/mforward":
			respondEnc(w, zpwEnk, map[string]any{
				"success": []map[string]any{
					{"clientId": "101", "msgId": "fwd-g1"},
				},
			})
		default:
			respondEnc(w, zpwEnk, map[string]any{"msgId": "sms-1"})
		}
	}))
	defer srv.Close()

	limiter := antiban.NewLimiter(antiban.Config{Capacity: 50, RefillPerSecond: 50})
	client, err := NewClient(srv.Client(), limiter, auth.PersistedSession{
		UID:      "self-uid-1",
		IMEI:     "imei-fwd-1",
		ZpwEnk:   zpwEnk,
		Language: "vi",
		ServiceMapV3: map[string][]string{
			svcChat: {srv.URL},
			svcFile: {srv.URL},
		},
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	uIDs, err := client.ForwardMessage(t.Context(), ForwardMessageInput{
		ThreadIDs:  []string{"u-10", "u-20"},
		ThreadType: "user",
		Message:    "Forwarded hello",
		TTL:        60000,
	})
	if err != nil || len(uIDs) != 2 || uIDs[0] != "fwd-u1" || uIDs[1] != "fwd-u2" {
		t.Fatalf("ForwardMessage(user) = (%v, %v)", uIDs, err)
	}

	gIDs, err := client.ForwardMessage(t.Context(), ForwardMessageInput{
		ThreadIDs:  []string{"g-90"},
		ThreadType: "group",
		Message:    "Group forward",
	})
	if err != nil || len(gIDs) != 1 || gIDs[0] != "fwd-g1" {
		t.Fatalf("ForwardMessage(group) = (%v, %v)", gIDs, err)
	}

	if _, err := client.SendText(t.Context(), SendMessageInput{
		ThreadID:    "u-10",
		ThreadType:  "user",
		Text:        "Non-numeric client id test",
		ClientMsgID: "opt-non-numeric-uuid",
	}); err != nil {
		t.Fatalf("SendText: %v", err)
	}

	if len(calls) != 3 {
		t.Fatalf("expected 3 wire calls, got %d", len(calls))
	}
	uCall, gCall, smsCall := calls[0], calls[1], calls[2]
	if uCall.path != "/api/message/mforward" || uCall.params["totalIds"] != float64(2) ||
		uCall.params["decorLog"] != "null" || uCall.params["imei"] != "imei-fwd-1" {
		t.Fatalf("unexpected user mforward params: %+v", uCall)
	}
	toIDs, ok := uCall.params["toIds"].([]any)
	if !ok || len(toIDs) != 2 {
		t.Fatalf("expected 2 toIds entries, got %#v", uCall.params["toIds"])
	}
	t0, _ := toIDs[0].(map[string]any)
	if t0["toUid"] != "u-10" || t0["ttl"] != float64(60000) || t0["clientId"] == "" {
		t.Fatalf("unexpected toIds[0]: %+v", t0)
	}

	if gCall.path != "/api/group/mforward" || gCall.params["totalIds"] != float64(1) || gCall.params["decorLog"] != "null" {
		t.Fatalf("unexpected group mforward params: %+v", gCall)
	}
	if _, hasIMEI := gCall.params["imei"]; hasIMEI {
		t.Fatalf("group mforward must not include imei: %+v", gCall.params)
	}

	cliIDStr, _ := smsCall.params["clientId"].(string)
	if !isNumericDigits(cliIDStr) {
		t.Fatalf("SendText must coerce non-numeric clientId to numeric timestamp, got %q", cliIDStr)
	}
}
