package server

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/coder/websocket"

	"vazy/internal/policy"
)

func TestR3ScopeSaveChallengerBackendProbes(t *testing.T) {
	t.Parallel()

	db, ts := setupTestServer(t, nil)

	setupReq, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL+"/api/v1/setup/admin",
		strings.NewReader(`{"username":"admin","password":"StrongPassword123!","display_name":"Owner","preferred_locale":"en"}`))
	setupReq.Header.Set("Content-Type", "application/json")
	setupResp, err := ts.Client().Do(setupReq)
	if err != nil {
		t.Fatalf("setup: %v", err)
	}
	cookie := setupResp.Cookies()[0]
	_ = setupResp.Body.Close()

	acctID := uuid.NewV7().String()
	now := time.Now().Unix()
	if _, err := db.SQL().ExecContext(t.Context(), `
		INSERT INTO zalo_accounts (id, label, imei, user_agent, created_at, updated_at)
		VALUES (?, 'PersonalAcct', 'imei-r3', 'ua-r3', ?, ?)
	`, acctID, now, now); err != nil {
		t.Fatalf("seed account: %v", err)
	}

	doJSON := func(method, path, body string) (int, []byte) {
		var r io.Reader
		if body != "" {
			r = strings.NewReader(body)
		}
		req, _ := http.NewRequestWithContext(t.Context(), method, ts.URL+path, r)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		req.AddCookie(cookie)
		resp, err := ts.Client().Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, b
	}

	t.Run("get_default_personal_scope_before_save", func(t *testing.T) {
		st, body := doJSON(http.MethodGet, "/api/v1/scopes/"+acctID+"/user-new-1", "")
		if st != http.StatusOK {
			t.Fatalf("GET default scope status=%d body=%s", st, body)
		}
		var res struct {
			Scope policy.Scope `json:"scope"`
			Found bool         `json:"found"`
		}
		if err := json.Unmarshal(body, &res); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if res.Found {
			t.Fatalf("expected found=false for unconfigured thread, got true")
		}
		if res.Scope.ThreadType != "user" || res.Scope.TaskCreationMode != policy.TaskCreationAuto || len(res.Scope.Labels) != 0 {
			t.Fatalf("unexpected defaults: %+v", res.Scope)
		}
	})

	t.Run("invalid_task_creation_mode_rejected_without_mutation", func(t *testing.T) {
		threadID := "user-invalid-tcm"
		st, _ := doJSON(http.MethodPut, "/api/v1/scopes/"+acctID+"/"+threadID, `{
			"thread_type": "user",
			"mode": "copilot",
			"allow_auto_task": true,
			"task_creation_mode": "confirm"
		}`)
		if st != http.StatusOK {
			t.Fatalf("seed valid scope status=%d", st)
		}

		for _, bad := range []string{`""`, `"manual"`, `"AUTO"`, `"ask"`} {
			st, errBody := doJSON(http.MethodPut, "/api/v1/scopes/"+acctID+"/"+threadID,
				`{"thread_type":"user","task_creation_mode":`+bad+`}`)
			if st != http.StatusBadRequest || !strings.Contains(string(errBody), "invalid_scope") {
				t.Fatalf("PUT task_creation_mode=%s status=%d body=%s, want 400 invalid_scope", bad, st, errBody)
			}
		}

		// Verify prior persisted scope remained intact.
		st, getBody := doJSON(http.MethodGet, "/api/v1/scopes/"+acctID+"/"+threadID, "")
		if st != http.StatusOK {
			t.Fatalf("GET after invalid PUT status=%d", st)
		}
		var res struct {
			Scope policy.Scope `json:"scope"`
			Found bool         `json:"found"`
		}
		if err := json.Unmarshal(getBody, &res); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if !res.Found || res.Scope.TaskCreationMode != policy.TaskCreationConfirm || res.Scope.Mode != policy.ModeCopilot {
			t.Fatalf("scope mutated after invalid PUT: %+v", res.Scope)
		}
	})

	t.Run("empty_labels_and_partial_updates_preserve_unrelated_fields", func(t *testing.T) {
		threadID := "user-partial-1"
		st, _ := doJSON(http.MethodPut, "/api/v1/scopes/"+acctID+"/"+threadID, `{
			"thread_type": "user",
			"labels": ["vip", "client"],
			"mode": "copilot",
			"relation_role": "client",
			"pronouns_profile": "em_anh",
			"allow_auto_task": true,
			"task_creation_mode": "confirm",
			"allow_status_query": true,
			"confidence_threshold": 0.9,
			"quiet_hours": {"enabled": true, "start": "22:30", "end": "06:30", "timezone": "Asia/Ho_Chi_Minh"},
			"custom_prompt": "Always confirm deliverables",
			"reply_tone": "concise",
			"reply_language": "vi",
			"reply_length": "short",
			"quote_reply": false,
			"takeover_cooldown_minutes": 60
		}`)
		if st != http.StatusOK {
			t.Fatalf("full PUT status=%d", st)
		}

		// Partial update omitting labels & task_creation_mode must preserve them.
		st, body := doJSON(http.MethodPut, "/api/v1/scopes/"+acctID+"/"+threadID, `{"mode":"autonomous"}`)
		if st != http.StatusOK {
			t.Fatalf("partial PUT status=%d body=%s", st, body)
		}
		var partialRes struct {
			Scope policy.Scope `json:"scope"`
		}
		if err := json.Unmarshal(body, &partialRes); err != nil {
			t.Fatalf("unmarshal partial: %v", err)
		}
		s := partialRes.Scope
		if s.Mode != policy.ModeAutonomous || s.TaskCreationMode != policy.TaskCreationConfirm ||
			!s.AllowAutoTask || !s.AllowStatusQuery || s.CustomPrompt != "Always confirm deliverables" ||
			s.ReplyTone != policy.ReplyToneConcise || s.QuoteReply || s.TakeoverCooldownMinutes != 60 ||
			s.QuietHours == nil || !s.QuietHours.Enabled || s.QuietHours.Start != "22:30" ||
			len(s.Labels) != 2 || s.Labels[0] != "vip" || s.Labels[1] != "client" {
			t.Fatalf("partial update dropped/corrupted fields: %+v", s)
		}

		// Explicit empty labels [] must clear labels to [] (non-null).
		st, emptyBody := doJSON(http.MethodPut, "/api/v1/scopes/"+acctID+"/"+threadID, `{"labels":[]}`)
		if st != http.StatusOK {
			t.Fatalf("empty labels PUT status=%d body=%s", st, emptyBody)
		}
		if !strings.Contains(string(emptyBody), `"labels":[]`) {
			t.Fatalf("expected non-null empty labels array in JSON, got %s", emptyBody)
		}
		var emptyRes struct {
			Scope policy.Scope `json:"scope"`
		}
		if err := json.Unmarshal(emptyBody, &emptyRes); err != nil {
			t.Fatalf("unmarshal empty labels: %v", err)
		}
		if len(emptyRes.Scope.Labels) != 0 || emptyRes.Scope.TaskCreationMode != policy.TaskCreationConfirm {
			t.Fatalf("empty labels update corrupted scope: %+v", emptyRes.Scope)
		}
	})

	t.Run("ws_event_zalo_scopes_updated_fidelity", func(t *testing.T) {
		wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/v1/events"
		hdr := http.Header{
			"Origin": {"https://vazy.example.com"},
			"Cookie": {cookie.Name + "=" + cookie.Value},
		}
		conn, resp, err := websocket.Dial(t.Context(), wsURL, &websocket.DialOptions{HTTPHeader: hdr})
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		if err != nil {
			t.Fatalf("ws dial: %v", err)
		}
		defer func() { _ = conn.Close(websocket.StatusNormalClosure, "done") }()

		threadID := "user-ws-1"
		st, putBody := doJSON(http.MethodPut, "/api/v1/scopes/"+acctID+"/"+threadID, `{
			"thread_type": "user",
			"mode": "copilot",
			"allow_auto_task": true,
			"task_creation_mode": "confirm",
			"custom_prompt": "WS fidelity check"
		}`)
		if st != http.StatusOK {
			t.Fatalf("PUT status=%d body=%s", st, putBody)
		}

		readCtx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		var gotEvent struct {
			Type      string         `json:"type"`
			AccountID string         `json:"account_id"`
			Timestamp int64          `json:"timestamp"`
			Payload   map[string]any `json:"payload"`
		}
		for {
			_, data, err := conn.Read(readCtx)
			if err != nil {
				t.Fatalf("ws read waiting for zalo.scopes_updated: %v", err)
			}
			if err := json.Unmarshal(data, &gotEvent); err != nil {
				t.Fatalf("unmarshal ws event: %v", err)
			}
			if gotEvent.Type == eventScopesUpdated && gotEvent.Payload["thread_id"] == threadID {
				break
			}
		}

		if gotEvent.AccountID != acctID ||
			gotEvent.Payload["account_id"] != acctID ||
			gotEvent.Payload["mode"] != "copilot" ||
			gotEvent.Payload["allow_auto_task"] != true ||
			gotEvent.Payload["task_creation_mode"] != "confirm" {
			t.Fatalf("unexpected WS payload top-level fields: %+v", gotEvent)
		}
		rawScope, ok := gotEvent.Payload["scope"].(map[string]any)
		if !ok {
			t.Fatalf("expected payload.scope object, got %T", gotEvent.Payload["scope"])
		}
		if rawScope["custom_prompt"] != "WS fidelity check" ||
			rawScope["task_creation_mode"] != "confirm" ||
			rawScope["thread_type"] != "user" {
			t.Fatalf("unexpected payload.scope fields: %+v", rawScope)
		}
	})

	t.Run("special_characters_in_thread_id", func(t *testing.T) {
		for _, tid := range []string{"user+tag@1", "user.name_2", "user space", "user/sub"} {
			encoded := url.PathEscape(tid)
			st, putBody := doJSON(http.MethodPut, "/api/v1/scopes/"+acctID+"/"+encoded,
				`{"thread_type":"user","mode":"copilot","task_creation_mode":"confirm"}`)
			if st != http.StatusOK {
				t.Errorf("PUT special thread_id=%q (encoded=%q) status=%d body=%s", tid, encoded, st, putBody)
				continue
			}
			stGet, getBody := doJSON(http.MethodGet, "/api/v1/scopes/"+acctID+"/"+encoded, "")
			if stGet != http.StatusOK {
				t.Errorf("GET special thread_id=%q (encoded=%q) status=%d body=%s", tid, encoded, stGet, getBody)
				continue
			}
			var res struct {
				Scope policy.Scope `json:"scope"`
				Found bool         `json:"found"`
			}
			if err := json.Unmarshal(getBody, &res); err != nil {
				t.Errorf("unmarshal special thread_id=%q: %v", tid, err)
				continue
			}
			if !res.Found || res.Scope.ThreadID != tid || res.Scope.TaskCreationMode != "confirm" {
				t.Errorf("mismatch for thread_id=%q: found=%v got_tid=%q tcm=%q", tid, res.Found, res.Scope.ThreadID, res.Scope.TaskCreationMode)
			}
		}
	})

	t.Run("concurrent_same_thread_updates_no_errors", func(t *testing.T) {
		threadID := "user-concurrent-1"
		const workers = 12
		var wg sync.WaitGroup
		errs := make(chan error, workers)
		for i := range workers {
			wg.Go(func() {
				tcm := "auto"
				if i%2 == 1 {
					tcm = "confirm"
				}
				payload := fmt.Sprintf(`{"thread_type":"user","mode":"copilot","allow_auto_task":true,"task_creation_mode":%q,"custom_prompt":"prompt-%d"}`, tcm, i)
				req, _ := http.NewRequestWithContext(t.Context(), http.MethodPut, ts.URL+"/api/v1/scopes/"+acctID+"/"+threadID, strings.NewReader(payload))
				req.Header.Set("Content-Type", "application/json")
				req.AddCookie(cookie)
				resp, err := ts.Client().Do(req)
				if err != nil {
					errs <- err
					return
				}
				b, _ := io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				if resp.StatusCode != http.StatusOK {
					errs <- fmt.Errorf("worker %d status=%d body=%s", i, resp.StatusCode, b)
				}
			})
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Fatal(err)
		}

		st, getBody := doJSON(http.MethodGet, "/api/v1/scopes/"+acctID+"/"+threadID, "")
		if st != http.StatusOK {
			t.Fatalf("GET after concurrent PUT status=%d body=%s", st, getBody)
		}
		var res struct {
			Scope policy.Scope `json:"scope"`
			Found bool         `json:"found"`
		}
		if err := json.Unmarshal(getBody, &res); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if !res.Found || res.Scope.Mode != policy.ModeCopilot {
			t.Fatalf("unexpected state after concurrent PUTs: %+v", res.Scope)
		}
	})

	t.Run("concurrent_disjoint_partial_updates_preserve_both_fields", func(t *testing.T) {
		for round := range 5 {
			threadID := fmt.Sprintf("user-disjoint-%d", round)
			st, _ := doJSON(http.MethodPut, "/api/v1/scopes/"+acctID+"/"+threadID,
				`{"thread_type":"user","mode":"observe","task_creation_mode":"auto","custom_prompt":""}`)
			if st != http.StatusOK {
				t.Fatalf("seed status=%d", st)
			}

			var wg sync.WaitGroup
			start := make(chan struct{})
			wg.Go(func() {
				<-start
				st1, b1 := doJSON(http.MethodPut, "/api/v1/scopes/"+acctID+"/"+threadID, `{"mode":"copilot"}`)
				if st1 != http.StatusOK {
					t.Errorf("worker1 status=%d body=%s", st1, b1)
				}
			})
			wg.Go(func() {
				<-start
				st2, b2 := doJSON(http.MethodPut, "/api/v1/scopes/"+acctID+"/"+threadID, `{"task_creation_mode":"confirm","custom_prompt":"keep-me"}`)
				if st2 != http.StatusOK {
					t.Errorf("worker2 status=%d body=%s", st2, b2)
				}
			})
			close(start)
			wg.Wait()

			st, getBody := doJSON(http.MethodGet, "/api/v1/scopes/"+acctID+"/"+threadID, "")
			if st != http.StatusOK {
				t.Fatalf("GET status=%d", st)
			}
			var res struct {
				Scope policy.Scope `json:"scope"`
			}
			if err := json.Unmarshal(getBody, &res); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if res.Scope.Mode != policy.ModeCopilot ||
				res.Scope.TaskCreationMode != policy.TaskCreationConfirm ||
				res.Scope.CustomPrompt != "keep-me" {
				t.Fatalf("round %d lost concurrent disjoint partial update: got mode=%s task_creation_mode=%s custom_prompt=%q",
					round, res.Scope.Mode, res.Scope.TaskCreationMode, res.Scope.CustomPrompt)
			}
		}
	})
}
