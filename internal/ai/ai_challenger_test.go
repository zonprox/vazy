package ai

import (
	"context"
	"strings"
	"testing"
	"testing/synctest"
	"time"
	"uuid"

	"vazy/internal/policy"
	"vazy/internal/task"
	"vazy/internal/zalo"
	"vazy/internal/zalobot"
)

func TestChallengerSmileyEdgeCases(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name         string
		raw          string
		customPrompt string
		want         string
	}{
		{
			name: "multiple unicode deadpan smileys",
			raw:  "🙂🙃☺☺️ Chào anh 🙂 nhé 🙃☺☺️",
			want: "Chào anh nhé",
		},
		{
			name: "ascii smiley at start end and after punctuation",
			raw:  ":) Dạ vâng! :) Em gửi rồi, :) anh xem nhé :)",
			want: "Dạ vâng! Em gửi rồi, anh xem nhé",
		},
		{
			name: "vietnamese laughing emoticons preserved",
			raw:  "Haha :)) vui quá :-))) mai nhé :)))",
			want: "Haha :)) vui quá :-))) mai nhé :)))",
		},
		{
			name: "urls and timestamps preserved",
			raw:  "Lúc 10:30 vào https://example.com/a:)b hoặc https://example.com/:) nhé :)",
			want: "Lúc 10:30 vào https://example.com/a:)b hoặc https://example.com/:) nhé",
		},
		{
			name: "parenthetical laughing preserved",
			raw:  "(parenthetical :)) ok",
			want: "(parenthetical :)) ok",
		},
		{
			name: "parenthetical note with smiley",
			raw:  "Em gửi rồi (note :) nha",
			want: "Em gửi rồi (note) nha",
		},
		{
			name: "closed parenthetical with smiley inside",
			raw:  "foo (bar :) baz)",
			want: "foo (bar baz)",
		},
		{
			name: "parenthetical laughing followed by trailing smiley",
			raw:  "(test :)) ok :)",
			want: "(test :)) ok",
		},
		{
			name: "adjacent smileys stripped cleanly",
			raw:  "🙂:) Ok :):) :-):-) 👍:)",
			want: "Ok 👍",
		},
		{
			name: "markdown bold and inline code",
			raw:  "Dùng `x := \":)\"` và **Ok**:) nhé :)",
			want: "Dùng `x := \":)\"` và **Ok** nhé",
		},
		{
			name:         "custom_prompt requesting ascii :-)",
			raw:          "Chào anh 🙂 :) :-)",
			customPrompt: "Please use :-) to be friendly",
			want:         "Chào anh :) :-)",
		},
		{
			name:         "custom_prompt requesting 🙂 only",
			raw:          "Chào anh 🙂 🙃 ☺ ☺️ :)",
			customPrompt: "Dùng icon 🙂 nhé",
			want:         "Chào anh 🙂",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.customPrompt == "" {
				if got := cleanDraftedReplyText(tc.raw); got != tc.want {
					t.Errorf("cleanDraftedReplyText(%q) = %q, want %q", tc.raw, got, tc.want)
				}
			}
			if got := cleanReplyForScope(tc.raw, tc.customPrompt); got != tc.want {
				t.Errorf("cleanReplyForScope(%q, %q) = %q, want %q", tc.raw, tc.customPrompt, got, tc.want)
			}
		})
	}
}

func TestChallengerSmileyStrippedInAllReplyPaths(t *testing.T) {
	t.Parallel()

	turn := 0
	prov := &scriptedProvider{
		triageRes: TriageResult{Intent: "reply_needed", NeedsReply: true, Confidence: 0.95},
		reasonFn: func(req ReasonRequest) ReasonResponse {
			if strings.Contains(req.SystemInstruction, "personal multi-account Zalo & task assistant") {
				return ReasonResponse{Text: "Đây là tóm tắt 🙂 nhé :)"}
			}
			if strings.Contains(req.SystemInstruction, "JSON") {
				return ReasonResponse{Text: `{"suggestions":[{"label":"S1","text":"Dạ ok anh 🙂 :)"}]}`}
			}
			turn++
			if turn == 1 {
				return ReasonResponse{
					ToolCalls: []ToolCall{{
						ID:   "tc-quote",
						Name: "quote_reply",
						Arguments: map[string]any{
							"text":         "Em nhận rồi ạ 🙂 :)",
							"quote_msg_id": "msg-q1",
						},
					}},
				}
			}
			return ReasonResponse{}
		},
	}
	_, agent, pol, appQ, _, fakeZ, acctID := setupAIAgentHarness(t, prov)

	modeCopilot := policy.ModeCopilot
	if _, err := pol.UpsertScope(t.Context(), acctID, "t-clean", policy.ScopeUpdate{Mode: &modeCopilot}); err != nil {
		t.Fatalf("UpsertScope: %v", err)
	}

	// 1. executeContactTool quote_reply strips smileys.
	agent.ProcessBatchNow(t.Context(), CoalescedBatch{
		AccountID: acctID, ThreadID: "t-clean", ThreadType: "user", Combined: "Gửi giúp anh",
		Events: []zalo.IncomingEvent{{AccountID: acctID, ThreadID: "t-clean", ThreadType: "user", ZaloMsgID: "msg-q1", SenderUID: "u-1", Text: "Gửi giúp anh"}},
	})
	pending, err := appQ.List(t.Context(), acctID, "pending")
	if err != nil || len(pending) != 1 {
		t.Fatalf("expected 1 queued quote_reply approval, got %+v (err=%v)", pending, err)
	}
	if got, _ := pending[0].Payload["text"].(string); got != "Em nhận rồi ạ" {
		t.Fatalf("quote_reply payload text = %q, want %q", got, "Em nhận rồi ạ")
	}

	// 2. StudioChat strips smileys.
	studioOut, _, err := agent.StudioChat(t.Context(), acctID, "Tóm tắt công việc")
	if err != nil {
		t.Fatalf("StudioChat: %v", err)
	}
	if studioOut != "Đây là tóm tắt nhé" {
		t.Fatalf("StudioChat = %q, want %q", studioOut, "Đây là tóm tắt nhé")
	}
	fakeZ.mu.Lock()
	sentCount := len(fakeZ.sent)
	fakeZ.mu.Unlock()
	if sentCount != 0 {
		t.Fatalf("expected 0 outbound Zalo sends, got %d", sentCount)
	}
}

type blockingReasonProvider struct {
	scriptedProvider
	reasonStarted chan struct{}
	releaseReason chan struct{}
}

func (b *blockingReasonProvider) Reason(ctx context.Context, req ReasonRequest) (ReasonResponse, error) {
	select {
	case <-b.reasonStarted:
	default:
		close(b.reasonStarted)
	}
	select {
	case <-b.releaseReason:
	case <-ctx.Done():
		return ReasonResponse{}, ctx.Err()
	}
	return b.scriptedProvider.Reason(ctx, req)
}

func TestChallengerOwnerTakeoverMidFlightDuringReason(t *testing.T) {
	t.Parallel()

	prov := &blockingReasonProvider{
		reasonStarted: make(chan struct{}),
		releaseReason: make(chan struct{}),
	}
	prov.triageRes = TriageResult{Intent: "reply_needed", NeedsReply: true, Confidence: 0.95}
	prov.reasonRes = ReasonResponse{Text: "Em gửi báo giá ngay ạ"}
	_, agent, pol, appQ, _, fakeZ, acctID := setupAIAgentHarness(t, prov)

	modeAuto := policy.ModeAutonomous
	allowTaskFalse := false
	cooldown := 30
	if _, err := pol.UpsertScope(t.Context(), acctID, "t-race", policy.ScopeUpdate{
		Mode:                    &modeAuto,
		AllowAutoTask:           &allowTaskFalse,
		TakeoverCooldownMinutes: &cooldown,
	}); err != nil {
		t.Fatalf("UpsertScope: %v", err)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		agent.ProcessBatchNow(t.Context(), CoalescedBatch{
			AccountID: acctID, ThreadID: "t-race", ThreadType: "user", Combined: "Báo giá giúp anh",
			Events: []zalo.IncomingEvent{{
				AccountID: acctID, ThreadID: "t-race", ThreadType: "user",
				ZaloMsgID: "c-race-1", SenderUID: "t-race", Text: "Báo giá giúp anh", TimestampMs: time.Now().UnixMilli(),
			}},
		})
	}()

	<-prov.reasonStarted

	// Owner sends manual reply on phone WHILE Reason is in-flight!
	if err := agent.HandleZaloEvent(t.Context(), zalo.IncomingEvent{
		AccountID: acctID, Type: zalo.EventMessage, ThreadID: "t-race", ThreadType: "user",
		ZaloMsgID: "o-race-1", SenderUID: "self-uid", IsSelf: true, Text: "Anh đang xử lý rồi em", TimestampMs: time.Now().UnixMilli(),
	}); err != nil {
		t.Fatalf("HandleZaloEvent owner takeover: %v", err)
	}

	close(prov.releaseReason)
	<-done

	fakeZ.mu.Lock()
	sentCount := len(fakeZ.sent)
	fakeZ.mu.Unlock()
	if sentCount != 0 {
		t.Fatalf("TOCTOU race: autonomous reply sent (%d msgs) even though owner took over mid-flight during Reason!", sentCount)
	}
	if pending, _ := appQ.List(t.Context(), acctID, "pending"); len(pending) != 0 {
		t.Fatalf("expected 0 pending approvals after mid-flight takeover, got %d", len(pending))
	}
}

func TestChallengerCooldownAllowAutoTaskAndFYIGateSynctest(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		prov := &scriptedProvider{
			triageRes: TriageResult{
				Intent:     "fyi",
				NeedsReply: false,
				HasTask:    true,
				Confidence: 0.9,
				Summary:    "Finalize invoice #42",
			},
		}
		_, agent, pol, appQ, taskSvc, fakeZ, acctID := setupAIAgentHarness(t, prov)
		agent.Start(t.Context())
		defer agent.Stop(false)

		modeAuto := policy.ModeAutonomous
		allowTaskTrue := true
		autoCreate := policy.TaskCreationAuto
		cooldown := 30
		if _, err := pol.UpsertScope(t.Context(), acctID, "t-cool-task", policy.ScopeUpdate{
			Mode:                    &modeAuto,
			AllowAutoTask:           &allowTaskTrue,
			TaskCreationMode:        &autoCreate,
			TakeoverCooldownMinutes: &cooldown,
		}); err != nil {
			t.Fatalf("UpsertScope: %v", err)
		}

		// Owner takes over -> human_takeover_cooldown active.
		if err := agent.HandleZaloEvent(t.Context(), zalo.IncomingEvent{
			AccountID: acctID, Type: zalo.EventMessage, ThreadID: "t-cool-task", ThreadType: "user",
			ZaloMsgID: "o1", SenderUID: "self-uid", IsSelf: true, Text: "Để anh xem", TimestampMs: time.Now().UnixMilli(),
		}); err != nil {
			t.Fatalf("HandleZaloEvent owner: %v", err)
		}

		// Contact sends message with NeedsReply=true in triage during cooldown -> observe extracts task, zero Reason calls, zero replies.
		prov.triageRes = TriageResult{
			Intent:     "reply_needed",
			NeedsReply: true,
			HasTask:    true,
			Confidence: 0.9,
			Summary:    "Send updated contract",
		}
		if err := agent.HandleZaloEvent(t.Context(), zalo.IncomingEvent{
			AccountID: acctID, Type: zalo.EventMessage, ThreadID: "t-cool-task", ThreadType: "user",
			ZaloMsgID: "c1", SenderUID: "u-contact", Text: "Anh gửi lại hợp đồng nhé", TimestampMs: time.Now().UnixMilli(),
		}); err != nil {
			t.Fatalf("HandleZaloEvent contact: %v", err)
		}
		time.Sleep(9 * time.Second)
		synctest.Wait()

		prov.mu.Lock()
		tc, rc := prov.triageCalls, prov.reasonCalls
		prov.mu.Unlock()
		if tc != 1 || rc != 0 {
			t.Fatalf("cooldown with AllowAutoTask=true: triage=%d (want 1), reason=%d (want 0)", tc, rc)
		}
		tasks, _ := taskSvc.ListTasks(t.Context(), acctID)
		if len(tasks) != 1 || tasks[0].Title != "Send updated contract" {
			t.Fatalf("expected 1 auto-created task during cooldown, got %+v", tasks)
		}
		if pending, _ := appQ.List(t.Context(), acctID, "pending"); len(pending) != 0 {
			t.Fatalf("expected 0 pending reply approvals during cooldown, got %+v", pending)
		}

		// Now test fyi + needs_reply=false + has_task=true on an active copilot thread.
		modeCopilot := policy.ModeCopilot
		if _, err := pol.UpsertScope(t.Context(), acctID, "t-fyi-task", policy.ScopeUpdate{
			Mode:             &modeCopilot,
			AllowAutoTask:    &allowTaskTrue,
			TaskCreationMode: &autoCreate,
		}); err != nil {
			t.Fatalf("UpsertScope fyi: %v", err)
		}
		prov.triageRes = TriageResult{
			Intent:     "fyi",
			NeedsReply: false,
			HasTask:    true,
			Confidence: 0.85,
			Summary:    "Review Q4 tax report",
		}
		agent.ProcessBatchNow(t.Context(), CoalescedBatch{
			AccountID: acctID, ThreadID: "t-fyi-task", ThreadType: "user", Combined: "FYI nhớ xem báo cáo thuế Q4 nha",
			Events: []zalo.IncomingEvent{{AccountID: acctID, ThreadID: "t-fyi-task", ThreadType: "user", ZaloMsgID: "c2", SenderUID: "u-contact", Text: "FYI nhớ xem báo cáo thuế Q4 nha"}},
		})
		prov.mu.Lock()
		rc = prov.reasonCalls
		prov.mu.Unlock()
		if rc != 0 {
			t.Fatalf("fyi + needs_reply=false + has_task=true must skip Reason, got reason=%d", rc)
		}
		tasks, _ = taskSvc.ListTasks(t.Context(), acctID)
		if len(tasks) != 2 {
			t.Fatalf("expected 2 total tasks after fyi+has_task, got %d", len(tasks))
		}
		fakeZ.mu.Lock()
		sent := len(fakeZ.sent)
		fakeZ.mu.Unlock()
		if sent != 0 {
			t.Fatalf("expected 0 outbound Zalo sends, got %d", sent)
		}
	})
}

func TestChallengerR2ConfirmModeAndProgressCrossAccountIsolation(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	prov := &scriptedProvider{}
	db, agent, _, _, taskSvc, fakeZ, acct1 := setupAIAgentHarness(t, prov)

	acct2 := uuid.NewV7().String()
	now := time.Now().Unix()
	if _, err := db.SQL().ExecContext(ctx, `
		INSERT INTO zalo_accounts (id, zalo_uid, label, imei, user_agent, status, enabled, created_at, updated_at)
		VALUES (?, 'self-2', 'Personal', 'imei-2', 'ua-2', 'connected', 1, ?, ?)
	`, acct2, now, now); err != nil {
		t.Fatalf("insert acct2: %v", err)
	}

	// Task on acct1 with number in title ("Phase 2 rollout") and task on acct2.
	t1, err := taskSvc.CreateTask(ctx, task.CreateInput{
		AccountID: acct1,
		Title:     "Phase 2 rollout",
	})
	if err != nil {
		t.Fatalf("create t1: %v", err)
	}
	t2, err := taskSvc.CreateTask(ctx, task.CreateInput{
		AccountID: acct2,
		Title:     "Secret acct2 payroll",
	})
	if err != nil {
		t.Fatalf("create t2: %v", err)
	}

	// 1. executeOwnerTool cross-account guards:
	// 1a. Explicit foreign account_id denied.
	if res, isErr := agent.executeOwnerTool(ctx, acct1, ToolCall{
		ID: "tc1", Name: "update_task_progress",
		Arguments: map[string]any{"account_id": acct2, "task_id": t2.ID, "progress_pct": float64(40)},
	}); !isErr {
		t.Fatalf("expected explicit foreign account_id denial, got %s", res)
	}
	// 1b. Foreign prefix denied (use 24-char prefix to avoid same-millisecond UUIDv7 timestamp collision).
	if res, isErr := agent.executeOwnerTool(ctx, acct1, ToolCall{
		ID: "tc2", Name: "update_task_progress",
		Arguments: map[string]any{"task_id": t2.ID[:24], "progress_pct": float64(40)},
	}); !isErr {
		t.Fatalf("expected foreign prefix denial, got %s", res)
	}
	// 1c. Foreign query denied.
	if res, isErr := agent.executeOwnerTool(ctx, acct1, ToolCall{
		ID: "tc3", Name: "update_task_progress",
		Arguments: map[string]any{"query": "payroll", "progress_pct": float64(40)},
	}); !isErr {
		t.Fatalf("expected foreign title query denial, got %s", res)
	}
	// 1d. Foreign full task_id WITH local matching query must NOT mutate local task!
	if res, isErr := agent.executeOwnerTool(ctx, acct1, ToolCall{
		ID: "tc4", Name: "update_task_progress",
		Arguments: map[string]any{"task_id": t2.ID, "query": "Phase", "progress_pct": float64(99)},
	}); !isErr {
		t.Errorf("expected foreign task_id + local query to deny instead of mutating local task, got %s", res)
	}
	if gotT1, _ := taskSvc.GetTask(ctx, t1.ID); gotT1.ProgressPct != 0 {
		t.Errorf("t1 was mutated to %d%% when foreign task_id was supplied!", gotT1.ProgressPct)
	}

	// 2. /progress Bot command cross-account + numeric title probe.
	if err := agent.handleBotProgressCommand(ctx, &zalobot.CallbackContext{
		BoundAccountID: acct1,
		Args:           []string{t2.ID, "50%"},
	}); err == nil {
		t.Errorf("expected /progress on foreign task ID to fail, got nil")
	}
	if err := agent.handleBotProgressCommand(ctx, &zalobot.CallbackContext{
		BoundAccountID: acct1,
		Args:           []string{t2.ID[:24], "50%"},
	}); err == nil {
		t.Errorf("expected /progress on foreign task prefix to fail, got nil")
	}
	if err := agent.handleBotProgressCommand(ctx, &zalobot.CallbackContext{
		BoundAccountID: acct1,
		Args:           []string{"payroll", "50%"},
	}); err == nil {
		t.Errorf("expected /progress on foreign task title to fail, got nil")
	}
	// Numeric task title probe: "/progress Phase 2 80% done"
	if err := agent.handleBotProgressCommand(ctx, &zalobot.CallbackContext{
		BoundAccountID: acct1,
		Args:           []string{"Phase", "2", "80%", "done"},
	}); err != nil {
		t.Logf("handleBotProgressCommand returned err (likely missing manager for ReplyMarkdown): %v", err)
	}
	gotT1After, _ := taskSvc.GetTask(ctx, t1.ID)
	if gotT1After.ProgressPct != 80 {
		t.Errorf("numeric title /progress Phase 2 80%% done set ProgressPct=%d, want 80", gotT1After.ProgressPct)
	}
	fakeZ.mu.Lock()
	sentCount := len(fakeZ.sent)
	fakeZ.mu.Unlock()
	if sentCount != 0 {
		t.Fatalf("expected 0 outbound Zalo sends, got %d", sentCount)
	}

	// 3. SQLite LIKE wildcard probes (%, %%, ____) must NOT match arbitrary tasks.
	for _, wildcard := range []string{"%", "%%%%", "____", "%Phase%"} {
		if res, isErr := agent.executeOwnerTool(ctx, acct1, ToolCall{
			ID: "tc-wc", Name: "update_task_progress",
			Arguments: map[string]any{"task_id": wildcard, "query": wildcard, "progress_pct": float64(15)},
		}); !isErr {
			t.Fatalf("wildcard probe %q must fail closed, got %s", wildcard, res)
		}
	}
	if gotT1Wild, _ := taskSvc.GetTask(ctx, t1.ID); gotT1Wild.ProgressPct != 80 {
		t.Fatalf("wildcard probe mutated t1 to %d%%, want 80%%", gotT1Wild.ProgressPct)
	}

	// 4. Ambiguous title query matching 2 tasks in the same account must fail closed without mutating either task.
	t1b, err := taskSvc.CreateTask(ctx, task.CreateInput{
		AccountID: acct1,
		Title:     "Phase 3 rollout checklist",
	})
	if err != nil {
		t.Fatalf("create t1b: %v", err)
	}
	if res, isErr := agent.executeOwnerTool(ctx, acct1, ToolCall{
		ID: "tc-ambig", Name: "update_task_progress",
		Arguments: map[string]any{"query": "Phase", "progress_pct": float64(100)},
	}); !isErr || !strings.Contains(strings.ToLower(res), "ambiguous") {
		t.Fatalf("expected ambiguous title query error, got isErr=%v res=%q", isErr, res)
	}
	if gotT1AfterAmbig, _ := taskSvc.GetTask(ctx, t1.ID); gotT1AfterAmbig.ProgressPct != 80 {
		t.Fatalf("ambiguous query mutated t1 to %d%%, want 80%%", gotT1AfterAmbig.ProgressPct)
	}
	if gotT1bAfterAmbig, _ := taskSvc.GetTask(ctx, t1b.ID); gotT1bAfterAmbig.ProgressPct != 0 {
		t.Fatalf("ambiguous query mutated t1b to %d%%, want 0%%", gotT1bAfterAmbig.ProgressPct)
	}
}
