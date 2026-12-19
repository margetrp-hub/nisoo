package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image/color"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestShouldSuppressSilentFailureMatrix(t *testing.T) {
	t.Parallel()
	suppressed := []struct {
		name         string
		run          runRecord
		errorCode    string
		failureClass string
		err          error
	}{
		{
			name:         "timeout_even_when_wake_required",
			run:          runRecord{IsWake: true, OwnershipReason: "wake_required"},
			errorCode:    "generation_timeout",
			failureClass: failureClassTimeout,
			err:          context.DeadlineExceeded,
		},
		{
			name:         "empty_content_no_tokens",
			run:          runRecord{IsMentionBot: true, OwnershipReason: "direct_address"},
			errorCode:    "generation_failed",
			failureClass: failureClassUnknown,
			err:          errors.New("provider returned empty content"),
		},
		{
			name:         "upstream_quota_or_rate_limit",
			run:          runRecord{ConversationKind: "private", OwnershipReason: "direct_continuation"},
			errorCode:    "provider_quota_exhausted",
			failureClass: failureClassQuota,
			err:          errors.New("quota exhausted"),
		},
	}
	for _, tc := range suppressed {
		t.Run(tc.name, func(t *testing.T) {
			if !shouldSuppressSilentFailure(tc.run, tc.errorCode, tc.failureClass, tc.err) {
				t.Fatalf("expected silent failure suppression for %s", tc.name)
			}
		})
	}

	notSuppressed := []struct {
		name         string
		run          runRecord
		errorCode    string
		failureClass string
		err          error
	}{
		{
			name:         "explicit_slash_command",
			run:          runRecord{IsAdmin: true, OwnershipReason: "direct_command"},
			errorCode:    "generation_timeout",
			failureClass: failureClassTimeout,
			err:          context.DeadlineExceeded,
		},
		{
			name:         "checkpoint_mismatch",
			run:          runRecord{IsWake: true, OwnershipReason: "wake_required"},
			errorCode:    "task_plan_unavailable",
			failureClass: failureClassUnknown,
			err:          errTaskModelCheckpoint,
		},
	}
	for _, tc := range notSuppressed {
		t.Run(tc.name, func(t *testing.T) {
			if shouldSuppressSilentFailure(tc.run, tc.errorCode, tc.failureClass, tc.err) {
				t.Fatalf("expected visible failure notice preserved for %s", tc.name)
			}
		})
	}
}

func TestNoTokenFailureSuppressedEndToEndUnlessProgressShipped(t *testing.T) {
	rt := newDormantRuntime(t)
	rt.lifecycle, rt.cancel = context.WithCancel(context.Background())

	now := time.Now().UTC().Format(time.RFC3339Nano)
	// Clean default seed endpoints so routing strictly selects our mock endpoint.
	_, _ = rt.configStore.db.Exec(`DELETE FROM model_endpoint_connections`)
	_, _ = rt.configStore.db.Exec(`DELETE FROM model_health`)
	_, _ = rt.configStore.db.Exec(`DELETE FROM model_endpoints`)
	insertTestEndpoint(t, rt.configStore.db, "ep-empty", "gpt-6.1-sol", []string{"chat", "reasoning"}, "llm", "")
	if _, err := rt.configStore.db.Exec(
		`INSERT OR REPLACE INTO provider_connections (id, provider, protocol, api_base, credential_ref, timeout_seconds, enabled, created_at, updated_at)
		 VALUES ('conn-empty', 'ohlao', 'openai', 'https://mock-silent.invalid', 'ERDAI_MODEL_API_KEY', 10, 1, ?, ?)`,
		now, now,
	); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.db.Exec(
		`INSERT OR REPLACE INTO model_endpoint_connections (endpoint_id, connection_id, updated_at) VALUES ('ep-empty', 'conn-empty', ?)`,
		now,
	); err != nil {
		t.Fatal(err)
	}
	rt.modelAPIKey = "test-key"
	rt.client = &http.Client{Transport: modelStepBudgetTransport(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"choices":[{"message":{"role":"assistant","content":""}}]}`)),
			Request:    req,
		}, nil
	})}

	// Case 1: no progress shipped + empty completion -> must suppress delivery silently.
	cipherSilent, err := rt.encrypt([]byte("今天怎么突然下雨了，聊聊看"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt.db.Exec(
		`INSERT INTO agent_runs (id, event_id, reply_handle, transport, conversation_ref, conversation_kind, sender_ref, persona_id, ownership_reason, is_wake, is_mention_bot, input_cipher, state, created_at, updated_at)
		 VALUES ('run-silent-1', 'evt-silent-1', 'rh-1', 'qq_official', 'group-1', 'group', 'user-1', 'doubao', 'wake_required', 1, 1, ?, 'queued', ?, ?)`,
		cipherSilent, now, now,
	); err != nil {
		t.Fatal(err)
	}
	if processed := rt.processNext(context.Background()); !processed {
		t.Fatal("expected queued run-silent-1 to be processed")
	}
	var runState, runErrCode string
	_ = rt.db.QueryRow(`SELECT state, COALESCE(error_code, '') FROM agent_runs WHERE id = 'run-silent-1'`).Scan(&runState, &runErrCode)
	var deliveryCount int
	if err := rt.db.QueryRow(`SELECT count(*) FROM agent_deliveries WHERE run_id = 'run-silent-1'`).Scan(&deliveryCount); err != nil {
		t.Fatal(err)
	}
	if deliveryCount != 0 {
		t.Fatalf("expected 0 deliveries when no token & no progress shipped, got %d (state=%s err=%s)", deliveryCount, runState, runErrCode)
	}
	var suppressedStage int
	if err := rt.db.QueryRow(`SELECT count(*) FROM run_stage_events WHERE run_id = 'run-silent-1' AND stage = 'failure_suppressed'`).Scan(&suppressedStage); err != nil || suppressedStage == 0 {
		t.Fatalf("expected failure_suppressed stage recorded, got count=%d err=%v (state=%s errCode=%s)", suppressedStage, err, runState, runErrCode)
	}

	// Case 2: progress already delivered -> failure still delivers an honest terminal closing notice.
	if _, err := rt.db.Exec(
		`INSERT INTO agent_runs (id, event_id, reply_handle, transport, conversation_ref, conversation_kind, sender_ref, persona_id, ownership_reason, is_wake, is_mention_bot, input_cipher, state, created_at, updated_at)
		 VALUES ('run-progress-2', 'evt-progress-2', 'rh-2', 'qq_official', 'group-1', 'group', 'user-2', 'doubao', 'wake_required', 1, 1, ?, 'queued', ?, ?)`,
		cipherSilent, now, now,
	); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.db.Exec(
		`INSERT INTO agent_deliveries (id, run_id, reply_handle, phase, payload_json, status, created_at, updated_at)
		 VALUES ('del-prog-2', 'run-progress-2', 'rh-2', 'progress', '{"text":"稍等我去看看"}', 'delivered', ?, ?)`,
		now, now,
	); err != nil {
		t.Fatal(err)
	}
	if processed := rt.processNext(context.Background()); !processed {
		t.Fatal("expected queued run-progress-2 to be processed")
	}
	var terminalCount int
	if err := rt.db.QueryRow(`SELECT count(*) FROM agent_deliveries WHERE run_id = 'run-progress-2' AND phase = 'terminal'`).Scan(&terminalCount); err != nil {
		t.Fatal(err)
	}
	if terminalCount != 1 {
		t.Fatalf("expected 1 terminal closing delivery after progress was already shipped, got %d", terminalCount)
	}
}

func TestSinglePeerCandidPhotoSwitchesAppearanceAndPrompt(t *testing.T) {
	for _, prompt := range []string{
		"去偷拍一下g妹",
		"帮我悄悄抓拍一下大肥鱼",
		"拍张哈吉米全身照",
	} {
		if !explicitImageGenerationIntent(prompt) {
			t.Fatalf("expected explicitImageGenerationIntent(%q) = true", prompt)
		}
		if lane := inferNativeLane(prompt, false, false, false); lane != "image" {
			t.Fatalf("inferNativeLane(%q) = %q, want image", prompt, lane)
		}
		if !personaVisualImageRequest(runRecord{IsMentionBot: true, ConversationKind: "group"}, prompt) {
			t.Fatalf("expected personaVisualImageRequest(%q) = true", prompt)
		}
	}

	targetID, targetName, ok := detectSinglePeerPhotoTarget("xiaoman", "去偷拍一下g妹")
	if !ok || targetID != "gmei" || targetName != "G妹" {
		t.Fatalf("detectSinglePeerPhotoTarget(xiaoman, g妹) = (%q, %q, %v), want (gmei, G妹, true)", targetID, targetName, ok)
	}
	if _, _, ok := detectSinglePeerPhotoTarget("xiaoman", "拍张女团团照，徽章别好"); ok {
		t.Fatal("ensemble prompt must not resolve as single peer target")
	}
	if _, _, ok := detectSinglePeerPhotoTarget("xiaoman", "拍张自己的日常穿搭照"); ok {
		t.Fatal("self outfit prompt must not switch target away from self")
	}

	rt := newIdleRuntime(t)
	defer rt.Close()
	mediaDir := filepath.Join(t.TempDir(), "media")
	if err := os.MkdirAll(mediaDir, 0o700); err != nil {
		t.Fatal(err)
	}
	rt.mediaDir = mediaDir
	rt.configStore.mediaDir = mediaDir
	seedEnsembleTestRoster(t, rt, mediaDir)

	// Add xiaoman (assistant) persona & distinct appearance ref so we prove gmei's image is selected instead.
	now := time.Now().UTC().Format(time.RFC3339Nano)
	assistantPNG := encodeSolidPNG(t, 120, 180, color.NRGBA{40, 50, 90, 255})
	if err := os.WriteFile(filepath.Join(mediaDir, "appearance-ref-xiaoman.png"), assistantPNG, 0o600); err != nil {
		t.Fatal(err)
	}
	_, _ = rt.configStore.db.Exec(`INSERT INTO personas (id, namespace, name, personality, created_at, updated_at) VALUES ('xiaoman', 'default', '小助理（阿栖）', 'assistant', ?, ?) ON CONFLICT(id) DO UPDATE SET name = excluded.name, personality = excluded.personality, updated_at = excluded.updated_at`, now, now)
	_, _ = rt.configStore.db.Exec(`INSERT INTO appearance_libraries (id, name, visual_description, outfit_length, enabled, created_at, updated_at) VALUES ('persona-appearance-xiaoman', '小助理库', '小助理形象', 'short', 1, ?, ?) ON CONFLICT(id) DO UPDATE SET name = excluded.name, visual_description = excluded.visual_description, outfit_length = excluded.outfit_length, enabled = 1, updated_at = excluded.updated_at`, now, now)
	_, _ = rt.configStore.db.Exec(`INSERT OR REPLACE INTO persona_appearance_libraries (persona_id, library_id, updated_at) VALUES ('xiaoman', 'persona-appearance-xiaoman', ?)`, now)
	_, _ = rt.configStore.db.Exec(
		`INSERT OR REPLACE INTO appearance_library_references
		 (id, library_id, media_type, mime_type, original_name, storage_name, byte_size, category, label, prompt_notes, is_primary, enabled, sort_order, created_at, updated_at)
		 VALUES ('ref-xiaoman', 'persona-appearance-xiaoman', 'image', 'image/png', 'appearance-ref-xiaoman.png', 'appearance-ref-xiaoman.png', ?, 'identity', '小助理', '', 1, 1, 0, ?, ?)`,
		len(assistantPNG), now, now,
	)

	gmeiBytes, err := os.ReadFile(filepath.Join(mediaDir, "appearance-ref-gmei.png"))
	if err != nil {
		t.Fatal(err)
	}
	gmeiSum := sha256.Sum256(gmeiBytes)
	wantGmeiDigest := hex.EncodeToString(gmeiSum[:])

	run := runRecord{PersonaID: "xiaoman", ConversationKind: "group", IsMentionBot: true}
	snap, err := rt.resolveVisualAppearance(context.Background(), run, "去偷拍一下g妹", "image")
	if err != nil {
		t.Fatalf("resolveVisualAppearance failed: %v", err)
	}
	if snap.SubjectPersonaID != "gmei" || snap.SubjectName != "G妹" || snap.AppearanceID != "persona-appearance-gmei" {
		t.Fatalf("unexpected candid snapshot subject: %+v", snap)
	}
	if len(snap.EnsembleMembers) != 0 {
		t.Fatalf("solo candid shot should not build multi-person grid, got %v", snap.EnsembleMembers)
	}
	if snap.ReferenceDigest != wantGmeiDigest {
		t.Fatalf("expected gmei reference digest %s, got %s", wantGmeiDigest, snap.ReferenceDigest)
	}

	compiled, err := compileVisualGenerationPrompt(visualGenerationPlan{
		MediaType:        "image",
		AppearanceID:     snap.AppearanceID,
		Identity:         snap.Identity,
		UserPrompt:       "去偷拍一下g妹",
		SubjectPersonaID: snap.SubjectPersonaID,
		SubjectName:      snap.SubjectName,
		PhotographerName: snap.PhotographerName,
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(compiled, "跨角色日常抓拍单人照（画面仅出现【G妹】本人 1 人）") {
		t.Fatalf("missing solo candid rule in compiled prompt: %s", compiled)
	}
	caption := peerCandidCompletionText("xiaoman", "G妹", "去偷拍一下g妹")
	if !strings.Contains(caption, "G妹") {
		t.Fatalf("expected photographer caption mentioning G妹, got %q", caption)
	}
}

func TestFollowUpOutfitContinuationPrompt(t *testing.T) {
	t.Parallel()
	recentSelf := []string{
		"大毛：拍张好看的穿搭照看看",
		"当前角色：刚换好衣服拍完发你啦，看看行不行？",
	}
	enriched, ok := followUpImageGenerationPrompt(recentSelf, "黑色吊带裙配黑丝，藏青外套搭在肩上，徽章也得别好")
	if !ok || !explicitImageGenerationIntent(enriched) {
		t.Fatalf("expected follow-up outfit to promote into image intent, got (%q, %v)", enriched, ok)
	}
	if strings.Contains(enriched, "给G妹") {
		t.Fatalf("self outfit follow-up must keep current assistant subject, got %q", enriched)
	}

	recentPeer := []string{
		"大毛：去偷拍一下g妹",
		"当前角色：嘘——偷偷拍了一张发你。",
	}
	enrichedPeer, ok := followUpImageGenerationPrompt(recentPeer, "黑色吊带裙配黑丝，藏青外套搭在肩上")
	if !ok || !strings.Contains(enrichedPeer, "G妹") {
		t.Fatalf("expected peer candid follow-up to preserve G妹, got (%q, %v)", enrichedPeer, ok)
	}

	for _, neg := range []string{
		"黑色吊带裙配黑丝好看吗？",
		"不要拍黑色吊带裙配黑丝，换个话题",
		"今天吃什么晚饭好呢",
	} {
		if _, matched := followUpImageGenerationPrompt(recentSelf, neg); matched {
			t.Fatalf("non-request %q must not falsely trigger follow-up image generation", neg)
		}
	}
}

func TestBuildConversationTurnsDedupAndHTTPPayload(t *testing.T) {
	baseTime := time.Now().UTC().Add(-4 * time.Minute)
	events := []RecalledGroupEvent{
		{ID: "e0", Role: "assistant", PersonaID: "doubao", UntrustedText: "孤立开场", OccurredAt: baseTime},
		{ID: "e1", Role: "user", SenderRef: "u1", SenderDisplayName: "大毛", PersonaID: "doubao", UntrustedText: "你好呀", OccurredAt: baseTime.Add(10 * time.Second)},
		{ID: "e2", Role: "assistant", PersonaID: "doubao", UntrustedText: "刚刚卡超时断线了，重新丢过来我立马接。", OccurredAt: baseTime.Add(20 * time.Second)},
		{ID: "e3", Role: "user", SenderRef: "u1", SenderDisplayName: "大毛", PersonaID: "doubao", UntrustedText: "去偷拍一下g妹", OccurredAt: baseTime.Add(30 * time.Second)},
		{ID: "e4", Role: "assistant", PersonaID: "doubao", UntrustedText: "嘘——偷偷给你拍了一张。", OccurredAt: baseTime.Add(40 * time.Second)},
		{ID: "e5", Role: "user", SenderRef: "u1", SenderDisplayName: "大毛", PersonaID: "doubao", UntrustedText: "还不够酷，想看她穿风衣", OccurredAt: baseTime.Add(50 * time.Second)},
		{ID: "e6", Role: "user", SenderRef: "u1", SenderDisplayName: "大毛", PersonaID: "doubao", UntrustedText: "黑色风衣带墨镜呢？", OccurredAt: baseTime.Add(60 * time.Second)},
	}
	turns, consumed := buildConversationTurns(events, "e6", "group", 10, 2200)
	// e0 isolated leading assistant dropped; e2 boilerplate filtered so e1+e3 merge as user, paired with e4 assistant; e5 trailing unpaired user left out of turns!
	if len(turns) != 2 {
		t.Fatalf("expected 2 alternating turns [user, assistant], got %d: %+v", len(turns), turns)
	}
	if turns[0].Role != "user" || !strings.Contains(turns[0].Content, "去偷拍一下g妹") || turns[1].Role != "assistant" {
		t.Fatalf("unexpected alternating turn structure: %+v", turns)
	}
	if _, hasE2 := consumed["e2"]; hasE2 {
		t.Fatal("filtered failure boilerplate event should not be marked consumed")
	}
	if _, hasE5 := consumed["e5"]; hasE5 {
		t.Fatal("trailing unpaired user event must stay in untrusted_conversation_context rather than consumed native turns")
	}
	if _, hasE3 := consumed["e3"]; !hasE3 {
		t.Fatal("expected e3 to be marked consumed in native turns")
	}

	rt := newIdleRuntime(t)
	defer rt.Close()
	var capturedMessages []map[string]any
	rt.client = &http.Client{Transport: modelStepBudgetTransport(func(req *http.Request) (*http.Response, error) {
		var body struct {
			Messages []map[string]any `json:"messages"`
		}
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		capturedMessages = body.Messages
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"choices":[{"message":{"role":"assistant","content":"行，我再盯一眼她风衣。"}}]}`)),
			Request:    req,
		}, nil
	})}

	reply, err := rt.runAgentLoopWithTargetsAndHistory(
		context.Background(),
		runRecord{PersonaID: "doubao"},
		"黑色风衣带墨镜呢？",
		"保持姐妹熟人连续口吻。",
		turns,
		[]runtimeProviderTarget{{EndpointID: "t1", Model: "gpt-6.1-sol", APIBase: "https://mock-turn.invalid", APIKey: "k", TimeoutSeconds: 10}},
		runtimeToolPolicy{Authority: "member", MaxAgentSteps: 1},
		runtimeMessagePolicy{},
	)
	if err != nil {
		t.Fatalf("runAgentLoopWithTargetsAndHistory failed: %v", err)
	}
	if reply.Text == "" {
		t.Fatal("expected non-empty reply")
	}
	// system + 2 history turns + current user = 4 messages
	if len(capturedMessages) != 4 {
		t.Fatalf("expected 4 messages [system, user, assistant, user], got %d: %+v", len(capturedMessages), capturedMessages)
	}
	wantRoles := []string{"system", "user", "assistant", "user"}
	for i, want := range wantRoles {
		if got, _ := capturedMessages[i]["role"].(string); got != want {
			t.Fatalf("message[%d] role=%q want=%q", i, got, want)
		}
	}
}
