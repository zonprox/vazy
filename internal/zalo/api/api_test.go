package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"vazy/internal/zalo/antiban"
	"vazy/internal/zalo/auth"
	"vazy/internal/zalo/crypto"
	"vazy/internal/zalo/ws"
)

type mockWSTransport struct {
	reqFn    func(ctx context.Context, cmd uint16, subCmd uint8, data map[string]any) (jsontext.Value, error)
	uploadFn func(ctx context.Context, clientFileID string) (ws.UploadResult, error)
}

func (m *mockWSTransport) RequestWS(ctx context.Context, cmd uint16, subCmd uint8, data map[string]any) (jsontext.Value, error) {
	if m.reqFn != nil {
		return m.reqFn(ctx, cmd, subCmd, data)
	}
	return jsontext.Value(`{"ok":true}`), nil
}

func (m *mockWSTransport) AwaitUpload(ctx context.Context, clientFileID string) (ws.UploadResult, error) {
	if m.uploadFn != nil {
		return m.uploadFn(ctx, clientFileID)
	}
	return ws.UploadResult{ClientFileID: clientFileID, FileID: "fid-ws-1", FileURL: "https://cdn.example/ws-file.pdf"}, nil
}

func makeTestPNG(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{R: 255, G: 0, B: 0, A: 255})
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func makeTestJPEG(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{R: 0, G: 128, B: 255, A: 255})
	var buf bytes.Buffer
	_ = jpeg.Encode(&buf, img, nil)
	return buf.Bytes()
}

func TestAPIClientGoldenVectorsAndServiceRouting(t *testing.T) {
	t.Parallel()

	zpwEnk := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	var mu sync.Mutex
	var visitedPaths []string

	respondEncrypted := func(w http.ResponseWriter, code int, data any) {
		raw, _ := json.Marshal(data)
		enc, _ := crypto.EncryptSessionPayload(zpwEnk, raw)
		env, _ := json.Marshal(map[string]any{"error_code": code, "error_message": "", "data": enc})
		_, _ = w.Write(env)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		visitedPaths = append(visitedPaths, r.URL.Path)
		mu.Unlock()

		if r.URL.Path == "/api/group/history" {
			t.Fatal("FORBIDDEN deprecated endpoint /api/group/history called")
		}

		if r.Header.Get("Origin") != "https://chat.zalo.me" {
			t.Fatalf("path %s missing Origin header: %q", r.URL.Path, r.Header.Get("Origin"))
		}
		if r.Header.Get("Referer") != "https://chat.zalo.me/" {
			t.Fatalf("path %s missing Referer header: %q", r.URL.Path, r.Header.Get("Referer"))
		}

		var decryptedParams []byte
		if strings.HasSuffix(r.URL.Path, "/api/group/getlg/v4") {
			if r.URL.Query().Get("params") != "" {
				t.Fatalf("path %s must not send encrypted params query (getAllGroups uses unencrypted GET)", r.URL.Path)
			}
		} else if !strings.Contains(r.Header.Get("Content-Type"), "multipart/form-data") {
			var encParam string
			if r.Method == http.MethodGet {
				encParam = r.URL.Query().Get("params")
			} else {
				_ = r.ParseForm()
				encParam = r.Form.Get("params")
			}
			var decErr error
			decryptedParams, decErr = crypto.DecryptSessionPayload(zpwEnk, encParam)
			if decErr != nil {
				t.Fatalf("path %s failed param decryption: %v", r.URL.Path, decErr)
			}
		}

		switch r.URL.Path {
		case "/svc/chat/api/message/sms",
			"/svc/group/api/group/sendmsg",
			"/svc/chat/api/message/link":
			respondEncrypted(w, 0, map[string]any{"msgId": "msg-999"})
		case "/svc/chat/api/message/quote":
			var p map[string]any
			_ = json.Unmarshal(decryptedParams, &p)
			if p["qmsgId"] != "q-1" || p["qmsgOwner"] != "u-owner" {
				t.Fatalf("quote payload missing qmsgId/qmsgOwner: %s", decryptedParams)
			}
			if _, hasAttach := p["qmsgAttach"]; hasAttach {
				t.Fatalf("1-on-1 DM quote must omit qmsgAttach: %s", decryptedParams)
			}
			respondEncrypted(w, 0, map[string]any{"msgId": "msg-quote-1"})
		case "/svc/group/api/group/quote":
			var p map[string]any
			_ = json.Unmarshal(decryptedParams, &p)
			if p["qmsgId"] != "qg-1" || p["qmsgOwner"] != "u-owner" {
				t.Fatalf("group quote payload missing qmsgId/qmsgOwner: %s", decryptedParams)
			}
			if _, hasAttach := p["qmsgAttach"]; !hasAttach {
				t.Fatalf("group quote must include qmsgAttach: %s", decryptedParams)
			}
			respondEncrypted(w, 0, map[string]any{"msgId": "msg-gquote-1"})
		case "/svc/group/api/group/mention":
			var p struct {
				MentionInfo string `json:"mentionInfo"`
			}
			if err := json.Unmarshal(decryptedParams, &p); err != nil || !strings.Contains(p.MentionInfo, `"-1"`) {
				t.Fatalf("group mention must serialize mentionInfo as JSON string with @All: %s", decryptedParams)
			}
			respondEncrypted(w, 0, map[string]any{"msgId": "msg-mention-1"})
		case "/svc/group/api/group/sendlink":
			respondEncrypted(w, 0, map[string]any{"msgId": "msg-glink-1"})
		case "/svc/file/api/message/forward", "/svc/file/api/group/forward":
			var p map[string]any
			_ = json.Unmarshal(decryptedParams, &p)
			mt := p["msgType"]
			if mt != float64(5) && mt != float64(3) {
				t.Fatalf("file/forward expected msgType 5 or 3, got %v (%s)", mt, decryptedParams)
			}
			respondEncrypted(w, 0, map[string]any{"msgId": "msg-fwd-media"})
		case "/svc/reaction/api/message/reaction":
			var p struct {
				ReactList []struct {
					Message  string `json:"message"`
					ClientID int64  `json:"clientId"`
				} `json:"react_list"`
				ToID string `json:"toid"`
			}
			if err := json.Unmarshal(decryptedParams, &p); err != nil || len(p.ReactList) != 1 || p.ToID == "" || p.ReactList[0].ClientID == 0 ||
				!strings.Contains(p.ReactList[0].Message, `"rType":5`) || !strings.Contains(p.ReactList[0].Message, `"rIcon":"/-heart"`) {
				t.Fatalf("unexpected reaction payload: %s", decryptedParams)
			}
			respondEncrypted(w, 0, map[string]any{"msgIds": "[1001]"})
		case "/svc/group/api/group/undomsg":
			var p map[string]any
			_ = json.Unmarshal(decryptedParams, &p)
			if p["cliMsgIdUndo"] != "cli-1" || p["visibility"] != float64(0) {
				t.Fatalf("group undomsg missing cliMsgIdUndo/visibility: %s", decryptedParams)
			}
			respondEncrypted(w, 0, map[string]any{"ok": true})
		case "/svc/chat/api/message/undo", "/svc/chat/api/message/typing":
			respondEncrypted(w, 0, map[string]any{"ok": true})
		case "/svc/chat/api/message/seenv2":
			var p struct {
				MsgInfos string `json:"msgInfos"`
			}
			if err := json.Unmarshal(decryptedParams, &p); err != nil || r.URL.Query().Get("nretry") != "0" ||
				!strings.Contains(p.MsgInfos, `"senderId":`) || !strings.Contains(p.MsgInfos, `"si":`) || !strings.Contains(p.MsgInfos, `"di":`) {
				t.Fatalf("seenv2 invalid payload: %s query=%s", decryptedParams, r.URL.RawQuery)
			}
			respondEncrypted(w, 0, map[string]any{"ok": true})
		case "/svc/chat/api/message/deliveredv2":
			var p struct {
				MsgInfos string `json:"msgInfos"`
			}
			if err := json.Unmarshal(decryptedParams, &p); err != nil ||
				!strings.Contains(p.MsgInfos, `"seen":`) || !strings.Contains(p.MsgInfos, `"si":`) || !strings.Contains(p.MsgInfos, `"di":`) {
				t.Fatalf("deliveredv2 invalid payload: %s", decryptedParams)
			}
			respondEncrypted(w, 0, map[string]any{"ok": true})
		case "/svc/group_cloud_message/api/cm/getrecentv2":
			var p map[string]any
			_ = json.Unmarshal(decryptedParams, &p)
			if p["groupId"] != "12345" || p["src"] != float64(1) || p["globalMsgId"] != "0" || r.URL.Query().Get("nretry") != "0" {
				t.Fatalf("cm/getrecentv2 unexpected params (groupId must strip 'g'): %s query=%s", decryptedParams, r.URL.RawQuery)
			}
			respondEncrypted(w, 0, map[string]any{
				"hasMore": 1,
				"msgs": []map[string]any{
					{"msgId": "m-2", "uidFrom": "u1", "content": "Mới nhất", "ts": 200},
				},
			})
		case "/svc/group_cloud_message/api/cm/getoldv2":
			if strings.Contains(string(decryptedParams), `"m-2"`) {
				respondEncrypted(w, 0, map[string]any{
					"hasMore": 1,
					"msgs": []map[string]any{
						{"msgId": "m-1", "uidFrom": "u1", "content": "Cũ hơn", "ts": 100},
					},
				})
				return
			}
			env, _ := json.Marshal(map[string]any{"error_code": -69, "error_message": "no more", "data": nil})
			_, _ = w.Write(env)
		case "/svc/profile/api/social/friend/getfriends":
			respondEncrypted(w, 0, []map[string]any{{"userId": "u1", "displayName": "Lan", "avatar": "https://img/lan.jpg"}})
		case "/svc/group_poll/api/group/getlg/v4":
			respondEncrypted(w, 0, map[string]any{"gridVerMap": map[string]any{"g1": 1}})
		case "/svc/group/api/group/getmg-v2":
			respondEncrypted(w, 0, map[string]any{
				"gridInfoMap": map[string]any{
					"g1": map[string]any{"groupId": "g1", "name": "Team Alpha", "memberIds": []string{"u1", "u2"}},
				},
			})
		case "/svc/profile/api/social/group/members":
			if r.Method != http.MethodGet || !strings.Contains(string(decryptedParams), `"u1_0"`) {
				t.Fatalf("GetGroupMembersInfo must use GET with _0 suffix, got %s %s", r.Method, decryptedParams)
			}
			respondEncrypted(w, 0, map[string]any{
				"profiles": map[string]any{
					"u1": map[string]any{"userId": "u1", "displayName": "Lan"},
				},
			})
		case "/svc/group/api/group/invite/v2":
			var p map[string]any
			_ = json.Unmarshal(decryptedParams, &p)
			if p["grid"] != "g1" || p["clientLang"] == nil {
				t.Fatalf("AddUserToGroup invite/v2 missing params: %s", decryptedParams)
			}
			respondEncrypted(w, 0, map[string]any{"ok": true})
		case "/svc/group/api/group/link/ginfo":
			if r.Method != http.MethodGet {
				t.Fatalf("GetGroupLinkInfo must use GET, got %s", r.Method)
			}
			respondEncrypted(w, 0, map[string]any{"groupId": "g99", "name": "Public Group"})
		case "/svc/group/api/group/setting/update":
			if r.Method != http.MethodGet || !strings.Contains(string(decryptedParams), `"blocked_members"`) {
				t.Fatalf("UpdateGroupSettings must use GET with blocked_members: %s %s", r.Method, decryptedParams)
			}
			respondEncrypted(w, 0, map[string]any{"ok": true})
		case "/svc/chat/keepalive":
			respondEncrypted(w, 0, map[string]any{"config_vesion": 1})
		case "/svc/group_board/api/board/oneone/create":
			respondEncrypted(w, 0, map[string]any{"reminderId": "rem-1"})
		case "/svc/group_board/api/board/listReminder":
			if r.Method != http.MethodGet {
				t.Fatalf("listReminder must use GET")
			}
			respondEncrypted(w, 0, map[string]any{"items": []map[string]any{{"id": "rem-g1", "title": "Standup", "startTime": 1700000}}})
		case "/svc/group_board/api/board/topic/listResponseEvent":
			if r.Method != http.MethodGet || !strings.Contains(string(decryptedParams), `"eventId"`) {
				t.Fatalf("listResponseEvent must use GET with eventId: %s", decryptedParams)
			}
			respondEncrypted(w, 0, map[string]any{"items": []map[string]any{{"userId": "u1", "status": 1}}})
		case "/svc/group_board/api/board/topic/createv2":
			respondEncrypted(w, 0, map[string]any{"id": "note-1"})
		case "/svc/group_board/api/board/list":
			respondEncrypted(w, 0, map[string]any{
				"items": []map[string]any{{"id": "b1", "boardType": 0, "title": "Sprint Note", "createdTime": 1700}},
			})
		case "/svc/group/api/poll/create":
			respondEncrypted(w, 0, map[string]any{"poll_id": "poll-1"})
		case "/svc/group/api/poll/vote":
			if r.Method != http.MethodGet {
				t.Fatalf("VotePoll must use GET, got %s", r.Method)
			}
			respondEncrypted(w, 0, map[string]any{"ok": true})
		case "/svc/label/api/convlabel/get":
			respondEncrypted(w, 0, map[string]any{
				"labelData": `[{"id":"l1","text":"VIP","color":"#ff0000"}]`,
				"version":   7,
			})
		case "/svc/label/api/convlabel/update":
			var p struct {
				LabelData string `json:"labelData"`
				Version   int64  `json:"version"`
			}
			if err := json.Unmarshal(decryptedParams, &p); err != nil || p.Version != 7 || !strings.HasPrefix(p.LabelData, "[") {
				t.Fatalf("convlabel/update must pass nested JSON string labelData + version: %s", decryptedParams)
			}
			respondEncrypted(w, 0, map[string]any{"ok": true})
		case "/svc/file/api/message/photo_original/upload":
			respondEncrypted(w, 0, map[string]any{"hdUrl": "https://cdn.example/photo.png"})
		case "/svc/file/api/message/parselink":
			if r.Method != http.MethodGet {
				t.Fatalf("ParseLink must use GET, got %s", r.Method)
			}
			respondEncrypted(w, 0, map[string]any{"href": "https://example.com", "title": "Example", "desc": "Desc", "thumb": "https://example.com/t.png"})
		case "/svc/friend/api/friend/profile/get":
			var p map[string]any
			_ = json.Unmarshal(decryptedParams, &p)
			if p["reqSrc"] != float64(40) {
				t.Fatalf("FindUser must include reqSrc=40: %s", decryptedParams)
			}
			if p["phone"] == "84999999999" {
				env, _ := json.Marshal(map[string]any{"error_code": 216, "error_message": "not found", "data": nil})
				_, _ = w.Write(env)
				return
			}
			if p["phone"] != "84901234567" {
				t.Fatalf("expected VN phone normalization 0901234567 -> 84901234567, got %v", p["phone"])
			}
			respondEncrypted(w, 0, map[string]any{"userId": "u-found", "displayName": "Found User"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	lim := antiban.NewLimiter(antiban.Config{Capacity: 100, RefillPerSecond: 100, MinJitter: 0, MaxJitter: 0})
	serviceMap := map[string][]string{
		svcChat:              {srv.URL + "/svc/chat"},
		svcGroup:             {srv.URL + "/svc/group"},
		svcGroupBoard:        {srv.URL + "/svc/group_board"},
		svcGroupPoll:         {srv.URL + "/svc/group_poll"},
		svcGroupCloudMessage: {srv.URL + "/svc/group_cloud_message"},
		svcProfile:           {srv.URL + "/svc/profile"},
		svcFriend:            {srv.URL + "/svc/friend"},
		svcAlias:             {srv.URL + "/svc/alias"},
		svcLabel:             {srv.URL + "/svc/label"},
		svcFile:              {srv.URL + "/svc/file"},
		svcReaction:          {srv.URL + "/svc/reaction"},
	}

	client, err := NewClient(srv.Client(), lim, auth.PersistedSession{
		UID:          "self-1",
		IMEI:         "imei-1",
		UserAgent:    "UA/1",
		ZpwEnk:       zpwEnk,
		Language:     "vi",
		APIVersion:   695,
		APIType:      30,
		ServiceMapV3: serviceMap,
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	ctx := t.Context()

	msgID, err := client.SendText(ctx, SendMessageInput{ThreadID: "u1", ThreadType: "user", Text: "Xin chào"})
	if err != nil || msgID != "msg-999" {
		t.Fatalf("SendText = (%q, %v)", msgID, err)
	}
	if _, err := client.SendText(ctx, SendMessageInput{
		ThreadID:   "u1",
		ThreadType: "user",
		Text:       "Reply",
		Quote:      &QuoteSpec{MsgID: "q-1", CliMsgID: "qc-1", OwnerUID: "u-owner", MsgType: 1, Timestamp: 100, Text: "Orig"},
	}); err != nil {
		t.Fatalf("SendText quote: %v", err)
	}
	// Incomplete QuoteMsgID without a full QuoteSpec must degrade cleanly to plain /api/message/sms.
	if plainID, err := client.SendText(ctx, SendMessageInput{
		ThreadID:   "u1",
		ThreadType: "user",
		Text:       "Fallback reply without full quote metadata",
		QuoteMsgID: "only-id-no-owner",
	}); err != nil || plainID != "msg-999" {
		t.Fatalf("SendText incomplete quote fallback = (%q, %v), want (msg-999, nil)", plainID, err)
	}
	if gqID, err := client.SendText(ctx, SendMessageInput{
		ThreadID:   "g1",
		ThreadType: "group",
		Text:       "Group quote reply",
		Quote:      &QuoteSpec{MsgID: "qg-1", CliMsgID: "qgc-1", OwnerUID: "u-owner", MsgType: ClientMessageType("chat.photo"), Timestamp: 200, Text: "Pic", Attach: "{}"},
	}); err != nil || gqID != "msg-gquote-1" {
		t.Fatalf("SendText group quote = (%q, %v), want (msg-gquote-1, nil)", gqID, err)
	}
	if ClientMessageType("chat.photo") != 32 || ClientMessageType("chat.voice") != 31 || ClientMessageType("share.file") != 46 || ClientMessageType("webchat") != 1 {
		t.Fatalf("ClientMessageType mapping mismatch")
	}
	if _, err := client.SendText(ctx, SendMessageInput{
		ThreadID:   "g1",
		ThreadType: "group",
		Text:       "@All Hi team",
		Mentions:   []MentionSpec{{UID: "-1", Pos: 0, Len: 4, Type: 1}},
		Urgency:    "urgent",
	}); err != nil {
		t.Fatalf("SendText group mention: %v", err)
	}
	if err := client.SendSeen(ctx, "u1", "user", "msg-999"); err != nil {
		t.Fatalf("SendSeen: %v", err)
	}
	if err := client.SendDelivered(ctx, "u1", "user", "msg-999"); err != nil {
		t.Fatalf("SendDelivered: %v", err)
	}
	if err := client.SendTyping(ctx, "u1", "user"); err != nil {
		t.Fatalf("SendTyping: %v", err)
	}
	if err := client.AddReaction(ctx, "u1", "user", "msg-999", "/-heart"); err != nil {
		t.Fatalf("AddReaction: %v", err)
	}
	if err := client.UndoMessage(ctx, "g1", "group", "msg-999", "cli-1"); err != nil {
		t.Fatalf("UndoMessage group: %v", err)
	}

	hist, err := client.FetchCloudHistory(ctx, "g12345", "group")
	if err != nil || len(hist) != 2 || hist[0].MsgID != "m-2" || hist[1].MsgID != "m-1" {
		t.Fatalf("FetchCloudHistory = (%+v, %v)", hist, err)
	}

	if _, err := client.SendVideo(ctx, "u1", "user", "https://cdn/v.mp4", "https://cdn/t.jpg", 5000); err != nil {
		t.Fatalf("SendVideo: %v", err)
	}
	if _, err := client.SendVoice(ctx, "g1", "group", "https://cdn/v.aac", 0); err != nil {
		t.Fatalf("SendVoice: %v", err)
	}
	if _, err := client.SendLink(ctx, "g1", "group", "https://example.com", "Link"); err != nil {
		t.Fatalf("SendLink group: %v", err)
	}

	friends, err := client.GetAllFriends(ctx)
	if err != nil || len(friends) != 1 || friends[0].Name != "Lan" {
		t.Fatalf("GetAllFriends = (%+v, %v)", friends, err)
	}
	groups, err := client.GetAllGroups(ctx)
	if err != nil || len(groups) != 1 || groups[0].Name != "Team Alpha" {
		t.Fatalf("GetAllGroups = (%+v, %v)", groups, err)
	}
	mems, err := client.GetGroupMembersInfo(ctx, []string{"u1"})
	if err != nil || len(mems) != 1 {
		t.Fatalf("GetGroupMembersInfo = (%+v, %v)", mems, err)
	}
	if err := client.AddUserToGroup(ctx, "g1", []string{"u3"}); err != nil {
		t.Fatalf("AddUserToGroup: %v", err)
	}
	linkInfo, err := client.GetGroupLinkInfo(ctx, "https://zalo.me/g/abc")
	if err != nil || linkInfo.GroupID != "g99" {
		t.Fatalf("GetGroupLinkInfo = (%+v, %v)", linkInfo, err)
	}
	if err := client.UpdateGroupSettings(ctx, "g1", map[string]any{"blockName": 1}); err != nil {
		t.Fatalf("UpdateGroupSettings: %v", err)
	}

	remID, err := client.CreateReminder(ctx, "u1", "user", "Review PR", 1700001000)
	if err != nil || remID != "rem-1" {
		t.Fatalf("CreateReminder = (%q, %v)", remID, err)
	}
	if rems, err := client.GetReminders(ctx, "g1", "group"); err != nil || len(rems) != 1 {
		t.Fatalf("GetReminders group = (%+v, %v)", rems, err)
	}
	if resps, err := client.GetReminderResponses(ctx, "rem-1"); err != nil || len(resps) != 1 {
		t.Fatalf("GetReminderResponses = (%+v, %v)", resps, err)
	}
	if noteID, err := client.CreateNote(ctx, "g1", "Note", true); err != nil || noteID != "note-1" {
		t.Fatalf("CreateNote = (%q, %v)", noteID, err)
	}
	if pollID, err := client.CreatePoll(ctx, "g1", "Lunch?", []string{"Pho", "Bun"}, false); err != nil || pollID != "poll-1" {
		t.Fatalf("CreatePoll = (%q, %v)", pollID, err)
	}
	if err := client.VotePoll(ctx, "poll-1", []int{1}); err != nil {
		t.Fatalf("VotePoll: %v", err)
	}
	board, err := client.GetBoardList(ctx, "g1")
	if err != nil || len(board) != 1 || board[0].Type != "note" {
		t.Fatalf("GetBoardList = (%+v, %v)", board, err)
	}

	lblState, err := client.GetLabelState(ctx)
	if err != nil || len(lblState.Labels) != 1 || lblState.Version != 7 {
		t.Fatalf("GetLabelState = (%+v, %v)", lblState, err)
	}
	if err := client.UpdateLabelState(ctx, lblState); err != nil {
		t.Fatalf("UpdateLabelState: %v", err)
	}

	up, err := client.UploadAttachment(ctx, "u1", "user", "photo.png", makeTestPNG(32, 32))
	if err != nil || up.FileURL != "https://cdn.example/photo.png" || up.Width != 32 || up.Height != 32 {
		t.Fatalf("UploadAttachment = (%+v, %v)", up, err)
	}
	preview, err := client.ParseLink(ctx, "https://example.com")
	if err != nil || preview.Title != "Example" {
		t.Fatalf("ParseLink = (%+v, %v)", preview, err)
	}

	found, err := client.FindUser(ctx, "0901234567")
	if err != nil || found.UID != "u-found" {
		t.Fatalf("FindUser = (%+v, %v)", found, err)
	}
	// Error code 216 must map to ErrUserNotFound and MUST NOT open the Anti-Ban circuit breaker.
	for range 6 {
		_, notFoundErr := client.FindUser(ctx, "0999999999")
		if !errors.Is(notFoundErr, ErrUserNotFound) {
			t.Fatalf("FindUser 216 = %v, want ErrUserNotFound", notFoundErr)
		}
	}
	if lim.State() != antiban.StateClosed {
		t.Fatalf("limiter state after 216 = %s, want closed", lim.State())
	}

	if err := client.KeepAlive(ctx); err != nil {
		t.Fatalf("KeepAlive: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(visitedPaths) < 25 {
		t.Fatalf("expected >= 25 API requests, got %d", len(visitedPaths))
	}
}

func TestUploadChunkingAndWSWaiterAndImageValidation(t *testing.T) {
	t.Parallel()

	zpwEnk := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	var chunkCount atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/group/asyncfile/upload" {
			if r.URL.Query().Get("type") != "11" {
				http.Error(w, "missing group type=11", http.StatusBadRequest)
				return
			}
			plain, err := crypto.DecryptSessionPayload(zpwEnk, r.URL.Query().Get("params"))
			if err != nil {
				http.Error(w, "invalid encrypted upload params", http.StatusBadRequest)
				return
			}
			var p map[string]any
			if err := json.Unmarshal(plain, &p); err != nil || p["grid"] != "g1" || p["jxl"] != float64(0) || p["isE2EE"] != float64(0) {
				http.Error(w, "unexpected upload params", http.StatusBadRequest)
				return
			}
			chunkCount.Add(1)
			raw, _ := json.Marshal(map[string]any{"fileId": "f-pending"})
			enc, _ := crypto.EncryptSessionPayload(zpwEnk, raw)
			env, _ := json.Marshal(map[string]any{"error_code": 0, "data": enc})
			_, _ = w.Write(env)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	lim := antiban.NewLimiter(antiban.Config{Capacity: 100, RefillPerSecond: 100, MinJitter: 0, MaxJitter: 0})
	client, err := NewClient(srv.Client(), lim, auth.PersistedSession{
		UID:    "self-1",
		IMEI:   "imei-1",
		ZpwEnk: zpwEnk,
		SharefileSettings: auth.SharefileSettings{
			ChunkSizeFile: 256 << 10, // 256 KiB
		},
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	client.SetFallbackBaseURL(srv.URL)

	payload := bytes.Repeat([]byte("A"), (256<<10)+100) // 2 chunks

	// Without WSTransport, async file upload returning no fileUrl fails with ErrWSNotConnected.
	if _, err := client.UploadAttachment(t.Context(), "g1", "group", "doc.pdf", payload); !errors.Is(err, ErrWSNotConnected) {
		t.Fatalf("expected ErrWSNotConnected without WSTransport, got %v", err)
	}

	// With WSTransport attached, chunked upload succeeds and resolves via AwaitUpload keyed by server fileId.
	var awaitedKey string
	client.SetWSTransport(&mockWSTransport{
		uploadFn: func(_ context.Context, key string) (ws.UploadResult, error) {
			awaitedKey = key
			return ws.UploadResult{FileID: "f-pending", FileURL: "https://cdn.example/ws-file.pdf"}, nil
		},
	})
	chunkCount.Store(0)
	up, err := client.UploadAttachment(t.Context(), "g1", "group", "doc.pdf", payload)
	if err != nil {
		t.Fatalf("UploadAttachment with WSTransport: %v", err)
	}
	if chunkCount.Load() != 2 {
		t.Fatalf("expected 2 chunks, got %d", chunkCount.Load())
	}
	if awaitedKey != "f-pending" {
		t.Fatalf("AwaitUpload key = %q, want f-pending", awaitedKey)
	}
	if up.FileURL != "https://cdn.example/ws-file.pdf" || up.FileID != "f-pending" {
		t.Fatalf("unexpected async upload result: %+v", up)
	}

	// Image dimension & upload validation tests.
	if w, h, mime, err := ValidateImageUpload(makeTestJPEG(64, 48), 0, 16, 8192); err != nil || w != 64 || h != 48 || mime != "image/jpeg" {
		t.Fatalf("ValidateImageUpload valid JPEG = (%d, %d, %q, %v)", w, h, mime, err)
	}
	// Minimal valid WebP VP8X / lossless (RIFF....WEBP) test via ReadImageDimensions rejection of invalid bytes + SVG rejection.
	if _, _, _, err := ValidateImageUpload([]byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`), 0, 16, 8192); !errors.Is(err, ErrInvalidImage) {
		t.Fatalf("expected ErrInvalidImage for SVG, got %v", err)
	}
	if _, _, _, err := ValidateImageUpload([]byte(`<html><script>alert(1)</script></html>`), 0, 16, 8192); !errors.Is(err, ErrInvalidImage) {
		t.Fatalf("expected ErrInvalidImage for HTML, got %v", err)
	}
	if _, _, _, err := ValidateImageUpload(makeTestPNG(8, 8), 0, 16, 8192); !errors.Is(err, ErrInvalidImage) {
		t.Fatalf("expected ErrInvalidImage for 8x8 PNG below minDim, got %v", err)
	}
}

func TestSendMessageWithPreUploadedAttachments(t *testing.T) {
	t.Parallel()

	zpwEnk := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	var mu sync.Mutex
	var called []string
	var uploadCalls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/upload") {
			uploadCalls.Add(1)
		}
		_ = r.ParseForm()
		dec, err := crypto.DecryptSessionPayload(zpwEnk, r.Form.Get("params"))
		if err != nil {
			t.Fatalf("decrypt params on %s: %v", r.URL.Path, err)
		}
		mu.Lock()
		called = append(called, r.URL.Path)
		mu.Unlock()

		switch r.URL.Path {
		case "/api/message/sms":
			respondEnc(w, zpwEnk, map[string]any{"msgId": "txt-1"})
		case "/api/group/sendmsg":
			respondEnc(w, zpwEnk, map[string]any{"msgId": "gtxt-1"})
		case "/api/message/photo_original/send":
			var p map[string]any
			_ = json.Unmarshal(dec, &p)
			if p["hdUrl"] != "https://cdn.example/img.png" || p["width"] != float64(640) || p["height"] != float64(480) {
				t.Fatalf("unexpected 1-1 photo_original/send payload: %s", dec)
			}
			respondEnc(w, zpwEnk, map[string]any{"msgId": "img-1"})
		case "/api/message/asyncfile/msg":
			var p map[string]any
			_ = json.Unmarshal(dec, &p)
			if p["fileUrl"] != "https://cdn.example/doc.pdf" || p["fileId"] != "fid-1" || p["fileName"] != "doc.pdf" {
				t.Fatalf("unexpected 1-1 asyncfile/msg payload: %s", dec)
			}
			respondEnc(w, zpwEnk, map[string]any{"msgId": "file-1"})
		case "/api/group/photo_original/send":
			var p map[string]any
			_ = json.Unmarshal(dec, &p)
			if p["grid"] != "g1" || p["hdUrl"] != "https://cdn.example/gimg.png" {
				t.Fatalf("unexpected group photo_original/send payload: %s", dec)
			}
			respondEnc(w, zpwEnk, map[string]any{"msgId": "gimg-1"})
		case "/api/group/asyncfile/msg":
			var p map[string]any
			_ = json.Unmarshal(dec, &p)
			if p["grid"] != "g1" || p["fileUrl"] != "https://cdn.example/gdoc.pdf" || p["fileId"] != "gfid-1" {
				t.Fatalf("unexpected group asyncfile/msg payload: %s", dec)
			}
			respondEnc(w, zpwEnk, map[string]any{"msgId": "gfile-1"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	lim := antiban.NewLimiter(antiban.Config{Capacity: 100, RefillPerSecond: 100, MinJitter: 0, MaxJitter: 0})
	client, err := NewClient(srv.Client(), lim, auth.PersistedSession{
		UID:    "self-1",
		IMEI:   "imei-1",
		ZpwEnk: zpwEnk,
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	client.SetFallbackBaseURL(srv.URL)

	ctx := t.Context()

	// 1-1 thread with text + pre-uploaded image + pre-uploaded file (defaulting non-"image" FileType -> "file").
	res1, err := client.SendMessage(ctx, SendMessageInput{
		ThreadID:   "u1",
		ThreadType: "user",
		Text:       "Attached files",
		TTL:        30000,
		Attachments: []AttachmentInput{
			{
				FileName: "img.png",
				FileURL:  "https://cdn.example/img.png",
				FileType: "image",
				FileSize: 12345,
				Width:    640,
				Height:   480,
			},
			{
				FileName: "doc.pdf",
				FileURL:  "https://cdn.example/doc.pdf",
				FileID:   "fid-1",
				FileType: "",
				FileSize: 54321,
			},
		},
	})
	if err != nil {
		t.Fatalf("SendMessage 1-1 pre-uploaded: %v", err)
	}
	if res1.MsgID != "txt-1" || len(res1.Attachments) != 2 || res1.Attachments[0].MsgID != "img-1" || res1.Attachments[1].MsgID != "file-1" {
		t.Fatalf("unexpected 1-1 SendMessage result: %+v", res1)
	}

	// Group thread with text + pre-uploaded image + pre-uploaded file.
	res2, err := client.SendMessage(ctx, SendMessageInput{
		ThreadID:   "g1",
		ThreadType: "group",
		Text:       "Group files",
		Attachments: []AttachmentInput{
			{
				FileName: "gimg.png",
				FileURL:  "https://cdn.example/gimg.png",
				FileType: "image",
				FileSize: 1000,
				Width:    320,
				Height:   240,
			},
			{
				FileName: "gdoc.pdf",
				FileURL:  "https://cdn.example/gdoc.pdf",
				FileID:   "gfid-1",
				FileType: "file",
				FileSize: 2000,
			},
		},
	})
	if err != nil {
		t.Fatalf("SendMessage group pre-uploaded: %v", err)
	}
	if res2.MsgID != "gtxt-1" || len(res2.Attachments) != 2 || res2.Attachments[0].MsgID != "gimg-1" || res2.Attachments[1].MsgID != "gfile-1" {
		t.Fatalf("unexpected group SendMessage result: %+v", res2)
	}

	if uploadCalls.Load() != 0 {
		t.Fatalf("expected 0 upload calls for pre-uploaded attachments, got %d", uploadCalls.Load())
	}

	mu.Lock()
	defer mu.Unlock()
	wantPaths := []string{
		"/api/message/sms",
		"/api/message/photo_original/send",
		"/api/message/asyncfile/msg",
		"/api/group/sendmsg",
		"/api/group/photo_original/send",
		"/api/group/asyncfile/msg",
	}
	if len(called) != len(wantPaths) {
		t.Fatalf("called paths = %v, want %v", called, wantPaths)
	}
	for i, p := range wantPaths {
		if called[i] != p {
			t.Fatalf("called[%d] = %q, want %q", i, called[i], p)
		}
	}
}
