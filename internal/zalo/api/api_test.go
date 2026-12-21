package api

import (
	"encoding/base64"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"vazy/internal/zalo/antiban"
	"vazy/internal/zalo/auth"
	"vazy/internal/zalo/crypto"
)

func TestAPIClientTier1AndTier2Endpoints(t *testing.T) {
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

		// Verify browser anti-ban headers on every request.
		if r.Header.Get("Origin") != "https://chat.zalo.me" {
			t.Fatalf("path %s missing Origin header: %q", r.URL.Path, r.Header.Get("Origin"))
		}
		if r.Header.Get("Referer") != "https://chat.zalo.me/" {
			t.Fatalf("path %s missing Referer header: %q", r.URL.Path, r.Header.Get("Referer"))
		}

		// Verify encrypted params for endpoints that send encrypted params (getlg/v4 is plain GET per zca-js).
		var decryptedParams []byte
		if r.URL.Path == "/api/group/getlg/v4" {
			if r.URL.Query().Get("params") != "" {
				t.Fatalf("path %s must not send encrypted params query (matches zca-js getAllGroups)", r.URL.Path)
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
		case "/api/message/sms", "/api/group/sendmsg", "/api/message/voice", "/api/message/link":
			respondEncrypted(w, 0, map[string]any{"msgId": "msg-999"})
		case "/api/message/seenv2", "/api/message/deliveredv2", "/api/message/typing", "/api/message/reaction", "/api/message/undo", "/api/conv/label/update":
			respondEncrypted(w, 0, map[string]any{"ok": true})
		case "/api/cm/getrecentv2":
			respondEncrypted(w, 0, map[string]any{
				"hasMore": 1,
				"msgs": []map[string]any{
					{"msgId": "m-2", "uidFrom": "u1", "content": "Mới nhất", "ts": 200},
				},
			})
		case "/api/cm/getoldv2":
			q, _ := crypto.DecryptSessionPayload(zpwEnk, r.URL.Query().Get("params"))
			if strings.Contains(string(q), `"m-2"`) {
				respondEncrypted(w, 0, map[string]any{
					"hasMore": 1,
					"msgs": []map[string]any{
						{"msgId": "m-1", "uidFrom": "u1", "content": "Cũ hơn", "ts": 100},
					},
				})
				return
			}
			// Second page terminates cleanly with -69
			env, _ := json.Marshal(map[string]any{"error_code": -69, "error_message": "no more", "data": nil})
			_, _ = w.Write(env)
		case "/api/social/friend/getfriends":
			var p map[string]any
			if err := json.Unmarshal(decryptedParams, &p); err != nil {
				t.Fatalf("getfriends params decode: %v", err)
			}
			if _, ok := p["avatar_size"]; !ok {
				t.Fatalf("getfriends missing avatar_size param: %s", decryptedParams)
			}
			if _, ok := p["actiontime"]; !ok {
				t.Fatalf("getfriends missing actiontime param: %s", decryptedParams)
			}
			respondEncrypted(w, 0, []map[string]any{{"userId": "u1", "displayName": "Lan", "avatar": "https://img/lan.jpg"}})
		case "/api/group/getlg/v4":
			respondEncrypted(w, 0, map[string]any{"gridVerMap": map[string]any{"g1": 1}})
		case "/api/group/getmg-v2":
			var p struct {
				GridVerMap string `json:"gridVerMap"`
			}
			if err := json.Unmarshal(decryptedParams, &p); err != nil || !strings.Contains(p.GridVerMap, `"g1":0`) {
				t.Fatalf("getmg-v2 gridVerMap must be JSON-encoded string per zca-js, got: %s (err=%v)", decryptedParams, err)
			}
			respondEncrypted(w, 0, map[string]any{
				"gridInfoMap": map[string]any{
					"g1": map[string]any{"groupId": "g1", "name": "Team Alpha", "memberIds": []string{"u1", "u2"}},
				},
			})
		case "/keepalive":
			respondEncrypted(w, 0, map[string]any{"config_vesion": 1})
		case "/api/reminder/create":
			respondEncrypted(w, 0, map[string]any{"reminderId": "rem-1"})
		case "/api/board/list":
			respondEncrypted(w, 0, map[string]any{
				"items": []map[string]any{{"id": "b1", "boardType": 0, "title": "Sprint Note", "createdTime": 1700}},
			})
		case "/api/conv/label/get":
			respondEncrypted(w, 0, map[string]any{
				"labelData": []map[string]any{{"id": "l1", "text": "VIP", "color": "#ff0000"}},
			})
		case "/api/message/photo_original/upload":
			respondEncrypted(w, 0, map[string]any{"hdUrl": "https://cdn.example/photo.png"})
		case "/api/link/parse":
			respondEncrypted(w, 0, map[string]any{"href": "https://example.com", "title": "Example", "desc": "Desc", "thumb": "https://example.com/t.png"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	lim := antiban.NewLimiter(antiban.Config{Capacity: 100, RefillPerSecond: 100, MinJitter: 0, MaxJitter: 0})
	client, err := NewClient(srv.Client(), lim, auth.PersistedSession{
		UID:        "self-1",
		IMEI:       "imei-1",
		UserAgent:  "UA/1",
		ZpwEnk:     zpwEnk,
		APIVersion: 695,
		APIType:    30,
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	client.SetFallbackBaseURL(srv.URL)

	ctx := t.Context()

	msgID, err := client.SendText(ctx, SendMessageInput{ThreadID: "u1", ThreadType: "user", Text: "Xin chào"})
	if err != nil || msgID != "msg-999" {
		t.Fatalf("SendText = (%q, %v)", msgID, err)
	}
	if _, err := client.SendText(ctx, SendMessageInput{ThreadID: "g1", ThreadType: "group", Text: "Hi team", Urgency: "urgent"}); err != nil {
		t.Fatalf("SendText group: %v", err)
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
	if err := client.UndoMessage(ctx, "u1", "user", "msg-999", "123"); err != nil {
		t.Fatalf("UndoMessage: %v", err)
	}

	hist, err := client.FetchCloudHistory(ctx, "g1", "group")
	if err != nil || len(hist) != 2 || hist[0].MsgID != "m-2" || hist[1].MsgID != "m-1" {
		t.Fatalf("FetchCloudHistory = (%+v, %v)", hist, err)
	}

	friends, err := client.GetAllFriends(ctx)
	if err != nil || len(friends) != 1 || friends[0].Name != "Lan" {
		t.Fatalf("GetAllFriends = (%+v, %v)", friends, err)
	}
	groups, err := client.GetAllGroups(ctx)
	if err != nil || len(groups) != 1 || groups[0].Name != "Team Alpha" {
		t.Fatalf("GetAllGroups = (%+v, %v)", groups, err)
	}
	remID, err := client.CreateReminder(ctx, "u1", "user", "Review PR", 1700001000)
	if err != nil || remID != "rem-1" {
		t.Fatalf("CreateReminder = (%q, %v)", remID, err)
	}
	board, err := client.GetBoardList(ctx, "g1")
	if err != nil || len(board) != 1 || board[0].Type != "note" {
		t.Fatalf("GetBoardList = (%+v, %v)", board, err)
	}
	labels, err := client.GetLabels(ctx)
	if err != nil || len(labels) != 1 || labels[0].Text != "VIP" {
		t.Fatalf("GetLabels = (%+v, %v)", labels, err)
	}
	up, err := client.UploadAttachment(ctx, "u1", "user", "photo.png", []byte("pngbytes"))
	if err != nil || up.FileURL != "https://cdn.example/photo.png" {
		t.Fatalf("UploadAttachment = (%+v, %v)", up, err)
	}
	preview, err := client.ParseLink(ctx, "https://example.com")
	if err != nil || preview.Title != "Example" {
		t.Fatalf("ParseLink = (%+v, %v)", preview, err)
	}
	if err := client.KeepAlive(ctx); err != nil {
		t.Fatalf("KeepAlive: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(visitedPaths) < 15 {
		t.Fatalf("expected >= 15 API requests, got %d", len(visitedPaths))
	}
}
