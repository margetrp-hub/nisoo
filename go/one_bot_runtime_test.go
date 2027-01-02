package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCodexJSONLTraceParsingAndReceiptTraceMerge(t *testing.T) {
	rt := newCompleteManagementRuntime(t)
	tmpDir := t.TempDir()
	sessionDir := filepath.Join(tmpDir, "2026", "12", "25")
	if err := os.MkdirAll(sessionDir, 0o755); err != nil {
		t.Fatal(err)
	}
	jsonlPath := filepath.Join(sessionDir, "rollout-test.jsonl")
	sampleLines := strings.Join([]string{
		`{"timestamp":"2026-12-25T15:00:01Z","type":"turn_context","payload":{"model":"gpt-5.3-codex"}}`,
		`{"timestamp":"2026-12-25T15:00:02Z","type":"response_item","payload":{"type":"reasoning","summary":[{"text":"先检查 auth.go 里的鉴权中间件和现有单测，不要引入额外依赖。"}]}}`,
		`{"timestamp":"2026-12-25T15:00:03Z","type":"response_item","payload":{"type":"function_call","name":"exec_command","call_id":"c1","arguments":"{\"cmd\":\"go test ./internal/auth/...\"}"}}`,
		`{"timestamp":"2026-12-25T15:00:05Z","type":"response_item","payload":{"type":"function_call_output","call_id":"c1","output":"PASS ok auth 0.21s OPENAI_API_KEY=sk-secret-1234567890abcdef"}}`,
		`{"timestamp":"2026-12-25T15:00:06Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":1400,"output_tokens":320,"reasoning_output_tokens":210}}}}`,
	}, "\n")
	if err := os.WriteFile(jsonlPath, []byte(sampleLines), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NISOO_CODEX_SESSIONS_DIR", tmpDir)

	// 1. Verify /api/v1/traces/codex/latest parses thinking + tool calls + redacts secrets
	req := httptest.NewRequest(http.MethodGet, codexTracesLatestPath, nil)
	req.Header.Set(adminTokenHeader, rt.adminToken)
	rec := httptest.NewRecorder()
	if !rt.handleNativeManagement(rec, req, codexTracesLatestPath) || rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on codex trace latest, got %d: %s", rec.Code, rec.Body.String())
	}
	var latestResp struct {
		Data struct {
			Available bool              `json:"available"`
			Trace     codexTraceSummary `json:"trace"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &latestResp); err != nil {
		t.Fatal(err)
	}
	if !latestResp.Data.Available || latestResp.Data.Trace.Model != "gpt-5.3-codex" {
		t.Fatalf("unexpected codex trace: %+v", latestResp.Data)
	}
	if len(latestResp.Data.Trace.ThinkingSteps) != 1 || len(latestResp.Data.Trace.ToolCalls) != 1 {
		t.Fatalf("expected 1 pure thinking step & 1 tool call without duplication, got %+v", latestResp.Data.Trace)
	}
	if strings.Contains(latestResp.Data.Trace.ToolCalls[0].Output, "sk-secret-1234567890abcdef") {
		t.Fatalf("expected secret redaction in tool output, got %q", latestResp.Data.Trace.ToolCalls[0].Output)
	}

	// 2. Create receipt linked to codexSessionFile and verify /trace & /rerun
	created, err := rt.upsertExecutionReceipt(context.Background(), executionReceiptRecord{
		SessionID: "sess-trace-1",
		Source:    "codex",
		EventID:   "ev-trace-1",
		Seq:       1,
		Kind:      "command_receipt",
		State:     "verified",
		Payload: map[string]any{
			"workerRole":       "工程手",
			"engineLabel":      "Codex CLI",
			"pipeline":         "重构鉴权中间件并补齐单测",
			"duration":         "18s",
			"codexSessionFile": jsonlPath,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	tracePath := executionReceiptItemPrefix + created.ID + "/trace"
	tReq := httptest.NewRequest(http.MethodGet, tracePath, nil)
	tReq.Header.Set(adminTokenHeader, rt.adminToken)
	tRec := httptest.NewRecorder()
	if !rt.handleNativeManagement(tRec, tReq, tracePath) || tRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on receipt trace, got %d: %s", tRec.Code, tRec.Body.String())
	}
	var detailResp struct {
		Data receiptTraceDetailView `json:"data"`
	}
	if err := json.Unmarshal(tRec.Body.Bytes(), &detailResp); err != nil {
		t.Fatal(err)
	}
	if detailResp.Data.WorkerRole != "工程手" || detailResp.Data.CodexSource != "rollout-test.jsonl" || len(detailResp.Data.ThinkingSteps) == 0 {
		t.Fatalf("unexpected merged trace detail: %+v", detailResp.Data)
	}

	rerunPath := executionReceiptItemPrefix + created.ID + "/rerun"
	rReq := httptest.NewRequest(http.MethodPost, rerunPath, bytes.NewBufferString(`{"overrideEngine":"Claude Code","note":"再复核边界条件"}`))
	rReq.Header.Set(adminTokenHeader, rt.adminToken)
	rRec := httptest.NewRecorder()
	if !rt.handleNativeManagement(rRec, rReq, rerunPath) || rRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 on rerun, got %d: %s", rRec.Code, rRec.Body.String())
	}
}

func TestUnifiedTokenPoolPriorityAndSlotOverrides(t *testing.T) {
	rt := newCompleteManagementRuntime(t)

	// Initial GET hydrates API keys, CLI subscriptions, and Native Bot
	req := httptest.NewRequest(http.MethodGet, tokenPoolPath, nil)
	req.Header.Set(adminTokenHeader, rt.adminToken)
	rec := httptest.NewRecorder()
	if !rt.handleNativeManagement(rec, req, tokenPoolPath) || rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET token-pool, got %d: %s", rec.Code, rec.Body.String())
	}
	var snapResp struct {
		Data tokenPoolSnapshot `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &snapResp); err != nil {
		t.Fatal(err)
	}
	if len(snapResp.Data.Items) < 3 || len(snapResp.Data.Slots) != 4 {
		t.Fatalf("expected >=3 token sources and 4 slots, got items=%d slots=%d", len(snapResp.Data.Items), len(snapResp.Data.Slots))
	}

	// User explicitly reorders: put sub:codex first, bot:muse second
	orderBody := `{"items":[
		{"id":"sub:codex","kind":"subscription_cli","refId":"codex","label":"Codex CLI 订阅账号","enabled":true},
		{"id":"bot:muse","kind":"native_bot","refId":"muse","label":"Meta Muse 原生 Bot","enabled":true}
	]}`
	oReq := httptest.NewRequest(http.MethodPut, tokenPoolOrderPath, bytes.NewBufferString(orderBody))
	oReq.Header.Set(adminTokenHeader, rt.adminToken)
	oRec := httptest.NewRecorder()
	if !rt.handleNativeManagement(oRec, oReq, tokenPoolOrderPath) || oRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on PUT order, got %d: %s", oRec.Code, oRec.Body.String())
	}
	if err := json.Unmarshal(oRec.Body.Bytes(), &snapResp); err != nil {
		t.Fatal(err)
	}
	if snapResp.Data.Items[0].ID != "sub:codex" || snapResp.Data.Items[1].ID != "bot:muse" {
		t.Fatalf("expected user priority order preserved, got %+v", snapResp.Data.Items[:2])
	}

	// Override worker slot to prefer bot:muse first
	sReq := httptest.NewRequest(http.MethodPut, tokenPoolSlotsPath, bytes.NewBufferString(`{"slot":"worker","orderedIds":["bot:muse","sub:codex"]}`))
	sReq.Header.Set(adminTokenHeader, rt.adminToken)
	sRec := httptest.NewRecorder()
	if !rt.handleNativeManagement(sRec, sReq, tokenPoolSlotsPath) || sRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on PUT slot override, got %d: %s", sRec.Code, sRec.Body.String())
	}

	workerChain, err := rt.resolveTokenPoolSlot(context.Background(), "worker")
	if err != nil || len(workerChain) < 2 || workerChain[0].ID != "bot:muse" {
		t.Fatalf("expected worker slot override to put bot:muse first, got %+v err=%v", workerChain, err)
	}
	chatChain, err := rt.resolveTokenPoolSlot(context.Background(), "chat")
	if err != nil || len(chatChain) < 1 || chatChain[0].ID != "sub:codex" {
		t.Fatalf("expected chat slot to inherit global order sub:codex first, got %+v err=%v", chatChain, err)
	}
}

func TestPersonalWikiMountOrganizeKickstartAndPrimaryPromotion(t *testing.T) {
	rt := newCompleteManagementRuntime(t)

	// 1. Mount a temporary local Wiki directory with markdown notes
	wikiDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(wikiDir, "架构规范.md"), []byte("# Nisoo 长期规范\n\n坚持静奢留白，所有工具输出必须诚实三态验真。"), 0o600); err != nil {
		t.Fatal(err)
	}
	mountPayload, _ := json.Marshal(map[string]any{
		"label":      "我的工作 Wiki",
		"rootPath":   wikiDir,
		"autoInject": true,
	})
	mReq := httptest.NewRequest(http.MethodPost, assetsWikiMountsPath, bytes.NewReader(mountPayload))
	mReq.Header.Set(adminTokenHeader, rt.adminToken)
	mRec := httptest.NewRecorder()
	if !rt.handleNativeManagement(mRec, mReq, assetsWikiMountsPath) || mRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 mounting wiki, got %d: %s", mRec.Code, mRec.Body.String())
	}
	var mounted struct {
		Data personalWikiMount `json:"data"`
	}
	if err := json.Unmarshal(mRec.Body.Bytes(), &mounted); err != nil {
		t.Fatal(err)
	}
	if mounted.Data.DocCount != 1 {
		t.Fatalf("expected 1 wiki doc indexed, got %+v", mounted.Data)
	}

	// 2. Import historical Markdown notes -> creates searchable knowledge + shared fact (persona_id == '')
	iReq := httptest.NewRequest(http.MethodPost, assetsImportHistoryPath, bytes.NewBufferString(`{"source":"markdown","title":"个人工作习惯","content":"# 个人工作习惯\n回答尽量简洁直接，代码优先复用现有模块。"}`))
	iReq.Header.Set(adminTokenHeader, rt.adminToken)
	iRec := httptest.NewRecorder()
	if !rt.handleNativeManagement(iRec, iReq, assetsImportHistoryPath) || iRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 importing history, got %d: %s", iRec.Code, iRec.Body.String())
	}

	// Verify shared facts are visible to ANY secondary persona while persona-specific relations stay isolated
	_, err := rt.configStore.upsertRelationshipMemory(relationshipMemoryRecord{
		PersonaID: "aqi",
		Category:  "nickname",
		Title:     "阿栖专属称呼",
		Content:   "只允许阿栖叫我老板",
	})
	if err != nil {
		t.Fatal(err)
	}
	otherMems, err := rt.configStore.listRelationshipMemories("xiaoman", "", 20)
	if err != nil {
		t.Fatal(err)
	}
	foundShared := false
	foundAqiSecret := false
	for _, m := range otherMems {
		if m.PersonaID == "" && strings.Contains(m.Title, "个人工作习惯") {
			foundShared = true
		}
		if m.Title == "阿栖专属称呼" {
			foundAqiSecret = true
		}
	}
	if !foundShared || foundAqiSecret {
		t.Fatalf("expected shared facts visible and persona relations isolated: foundShared=%v foundAqiSecret=%v", foundShared, foundAqiSecret)
	}

	// 3. Organize pass (rescan + dream + markdown sync)
	orgReq := httptest.NewRequest(http.MethodPost, assetsOrganizePath, nil)
	orgReq.Header.Set(adminTokenHeader, rt.adminToken)
	orgRec := httptest.NewRecorder()
	if !rt.handleNativeManagement(orgRec, orgReq, assetsOrganizePath) || orgRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on organize, got %d: %s", orgRec.Code, orgRec.Body.String())
	}

	// 4. Kickstart a new project inheriting Wiki & shared facts
	ksPayload, _ := json.Marshal(map[string]any{
		"name":        "新项目 Alpha",
		"wikiMountId": mounted.Data.ID,
	})
	ksReq := httptest.NewRequest(http.MethodPost, projectsKickstartPath, bytes.NewReader(ksPayload))
	ksReq.Header.Set(adminTokenHeader, rt.adminToken)
	ksRec := httptest.NewRecorder()
	if !rt.handleNativeManagement(ksRec, ksReq, projectsKickstartPath) || ksRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 on kickstart project, got %d: %s", ksRec.Code, ksRec.Body.String())
	}
	var projResp struct {
		Data workspaceProject `json:"data"`
	}
	if err := json.Unmarshal(ksRec.Body.Bytes(), &projResp); err != nil {
		t.Fatal(err)
	}
	if projResp.Data.KnowledgeBaseID != mounted.Data.Namespace || !strings.Contains(projResp.Data.RulesMarkdown, "我的工作 Wiki") {
		t.Fatalf("expected kickstarted project to inherit Wiki KB and rules, got %+v", projResp.Data)
	}

	// 5. Explicit long-term primary persona promotion
	pReq := httptest.NewRequest(http.MethodPut, companionPrimaryPath, bytes.NewBufferString(`{"personaId":"aqi"}`))
	pReq.Header.Set(adminTokenHeader, rt.adminToken)
	pRec := httptest.NewRecorder()
	if !rt.handleNativeManagement(pRec, pReq, companionPrimaryPath) || pRec.Code != http.StatusOK {
		t.Fatalf("expected 200 promoting primary persona, got %d: %s", pRec.Code, pRec.Body.String())
	}
}
