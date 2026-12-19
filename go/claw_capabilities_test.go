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
	"time"
)

func TestStaticFirstSystemPromptPrefixStability(t *testing.T) {
	runtime := newIdleRuntime(t)
	insertTestSkill(t, runtime.configStore.db, "static-index-skill", []string{"触发暗号"})

	first, err := runtime.configStore.prepareRuntime(corePreparePayload{
		Transport:         "qq_official",
		ConversationRef:   "group-1",
		ConversationKind:  "group",
		SenderRef:         "member-1",
		Message:           "你好呀",
		RelationshipStage: "新朋友",
		DetectedEmotion:   "开心",
		BotMood:           "relaxed",
		TimeOfDay:         "上午",
		IsAdmin:           false,
	})
	if err != nil {
		t.Fatalf("prepare first: %v", err)
	}
	second, err := runtime.configStore.prepareRuntime(corePreparePayload{
		Transport:         "qq_official",
		ConversationRef:   "group-1",
		ConversationKind:  "group",
		SenderRef:         "member-1",
		Message:           "今晚加班好累",
		RelationshipStage: "熟人",
		DetectedEmotion:   "疲惫",
		BotMood:           botMoodTeased,
		TimeOfDay:         "深夜",
		IsAdmin:           false,
	})
	if err != nil {
		t.Fatalf("prepare second: %v", err)
	}

	const dynamicHeader = "## 当前会话动态上下文"
	idx1 := strings.Index(first.CompiledSystemPrompt, dynamicHeader)
	idx2 := strings.Index(second.CompiledSystemPrompt, dynamicHeader)
	if idx1 <= 0 || idx2 <= 0 {
		t.Fatalf("expected %q in compiled prompts:\n1:%s\n2:%s", dynamicHeader, first.CompiledSystemPrompt, second.CompiledSystemPrompt)
	}
	if first.CompiledSystemPrompt[:idx1] != second.CompiledSystemPrompt[:idx2] {
		t.Fatalf("static prompt prefix drifted across dynamic turns:\n---1---\n%s\n---2---\n%s",
			first.CompiledSystemPrompt[:idx1], second.CompiledSystemPrompt[:idx2])
	}
	if !strings.Contains(first.CompiledSystemPrompt[:idx1], "## 可用技能索引") {
		t.Fatalf("expected skill index inside static prefix: %s", first.CompiledSystemPrompt[:idx1])
	}
	if !strings.Contains(second.CompiledSystemPrompt[idx2:], "深夜") {
		t.Fatalf("expected dynamic mood/time inside dynamic suffix: %s", second.CompiledSystemPrompt[idx2:])
	}

	ownerPrivate, err := runtime.configStore.prepareRuntime(corePreparePayload{
		Transport:        "qq_official",
		ConversationRef:  "private-owner",
		ConversationKind: "private",
		SenderRef:        "owner-1",
		Message:          "帮我安排每天巡检",
		IsAdmin:          true,
	})
	if err != nil {
		t.Fatalf("prepare owner private: %v", err)
	}
	if !strings.Contains(ownerPrivate.CompiledSystemPrompt, "主人私聊·个人助手") {
		t.Fatalf("expected owner private mode prompt guidance: %s", ownerPrivate.CompiledSystemPrompt)
	}
	var ownerMsgPolicy runtimeMessagePolicy
	if err = json.Unmarshal(ownerPrivate.MessagePolicy, &ownerMsgPolicy); err != nil {
		t.Fatalf("unmarshal owner messagePolicy: %v", err)
	}
	if ownerMsgPolicy.MaxReplyChars != 0 || ownerMsgPolicy.MaxReplySentences != 0 {
		t.Fatalf("expected owner private reply budget relaxed, got %+v", ownerMsgPolicy)
	}
	if !hasPolicyToolName(ownerPrivate.ToolPolicy.Tools, "manage_scheduled_job") {
		t.Fatalf("expected manage_scheduled_job tool exposed to admin, got %+v", ownerPrivate.ToolPolicy.Tools)
	}
	if hasPolicyToolName(first.ToolPolicy.Tools, "manage_scheduled_job") {
		t.Fatalf("manage_scheduled_job must not be exposed to group members")
	}
}

func TestFileSkillsProgressiveDisclosureAndSymlinkGuard(t *testing.T) {
	skillsRoot := filepath.Join(t.TempDir(), "skills")
	outsideFile := filepath.Join(t.TempDir(), "outside-SKILL.md")
	if err := os.WriteFile(outsideFile, []byte("---\nname: outside\n---\nSECRET_ESCAPE"), 0o600); err != nil {
		t.Fatal(err)
	}
	dailyDir := filepath.Join(skillsRoot, "daily-briefing")
	if err := os.MkdirAll(dailyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	skillBody := `---
name: 每日简报
description: 按固定模板汇总每日重点变化。
activation_mode: any
allowed_authorities: [member, admin]
triggers: [早报, 日报]
priority: 95
---
STEP_BY_STEP_DAILY_BRIEFING_INSTRUCTIONS
`
	if err := os.WriteFile(filepath.Join(dailyDir, "SKILL.md"), []byte(skillBody), 0o600); err != nil {
		t.Fatal(err)
	}

	oversizedDir := filepath.Join(skillsRoot, "too-large")
	if err := os.MkdirAll(oversizedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(oversizedDir, "SKILL.md"), bytes.Repeat([]byte("A"), maxFileSkillBytes+100), 0o600); err != nil {
		t.Fatal(err)
	}

	escapeDir := filepath.Join(skillsRoot, "escaped")
	if err := os.MkdirAll(escapeDir, 0o755); err == nil {
		_ = os.Symlink(outsideFile, filepath.Join(escapeDir, "SKILL.md"))
	}
	if isPathWithinRoot(skillsRoot, outsideFile) {
		t.Fatal("expected outside path to be rejected by isPathWithinRoot")
	}

	t.Setenv("ERDAI_SKILLS_DIR", skillsRoot)
	runtime := newIdleRuntime(t)

	// 1. Unmatched message should show only index summary, NOT the full SKILL.md body
	idlePrep, err := runtime.configStore.prepareRuntime(corePreparePayload{
		Transport: "qq_official", ConversationKind: "group", Message: "今晚吃什么",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(idlePrep.CompiledSystemPrompt, "每日简报: 按固定模板汇总每日重点变化") {
		t.Fatalf("expected file skill index entry in static prefix: %s", idlePrep.CompiledSystemPrompt)
	}
	if strings.Contains(idlePrep.CompiledSystemPrompt, "STEP_BY_STEP_DAILY_BRIEFING_INSTRUCTIONS") {
		t.Fatalf("progressive disclosure violated: full SKILL.md body loaded on unmatched chat")
	}
	if strings.Contains(idlePrep.CompiledSystemPrompt, "SECRET_ESCAPE") || strings.Contains(idlePrep.CompiledSystemPrompt, "too-large") {
		t.Fatalf("oversized or symlink-escaped skill leaked into prompt")
	}

	// 2. Matched message loads full SKILL.md body
	hitPrep, err := runtime.configStore.prepareRuntime(corePreparePayload{
		Transport: "qq_official", ConversationKind: "private", IsAdmin: true, Message: "帮我出一下今天的早报",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(hitPrep.CompiledSystemPrompt, "STEP_BY_STEP_DAILY_BRIEFING_INSTRUCTIONS") {
		t.Fatalf("expected full SKILL.md body injected when triggered: %s", hitPrep.CompiledSystemPrompt)
	}

	// 3. Management API exposes source:"file" and rejects mutations on file: skills
	req := httptest.NewRequest(http.MethodGet, "/api/v1/skills", nil)
	req.Header.Set(adminTokenHeader, runtime.adminToken)
	rec := httptest.NewRecorder()
	if !runtime.handleNativeManagement(rec, req, req.URL.Path) || rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/skills = %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"id":"file:daily-briefing"`) || !strings.Contains(rec.Body.String(), `"source":"file"`) {
		t.Fatalf("expected file skill in /api/v1/skills: %s", rec.Body.String())
	}

	putReq := httptest.NewRequest(http.MethodPut, "/api/v1/skills/file:daily-briefing", strings.NewReader(`{"enabled":false}`))
	putReq.Header.Set(adminTokenHeader, runtime.adminToken)
	putRec := httptest.NewRecorder()
	runtime.handleNativeManagement(putRec, putReq, putReq.URL.Path)
	if putRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 editing file skill via API, got %d: %s", putRec.Code, putRec.Body.String())
	}
}

func TestManageScheduledJobToolAndHeartbeatDelivery(t *testing.T) {
	runtime := newIdleRuntime(t)

	// Member cannot execute manage_scheduled_job
	if _, err := runtime.executeManageScheduledJobTool(context.Background(), runRecord{
		IsAdmin: false, SenderRef: "member-1",
	}, map[string]any{"action": "create", "goal": "每天汇报新闻"}); err == nil {
		t.Fatal("expected member call to manage_scheduled_job to fail")
	}

	// Admin creates daily 08:30 recurring heartbeat job with notify=true
	res, err := runtime.executeManageScheduledJobTool(context.Background(), runRecord{
		IsAdmin:         true,
		SenderRef:       "owner-1",
		Transport:       "qq_official",
		ConversationRef: "private-owner-chat",
		MessageID:       "msg-100",
		AgentInstanceID: legacyAgentInstanceID,
	}, map[string]any{
		"action":   "create",
		"title":    "每日早报巡检",
		"goal":     "汇总今日 AI 与服务运行重点",
		"schedule": "daily 08:30",
		"notify":   true,
	})
	if err != nil {
		t.Fatalf("create scheduled job failed: %v", err)
	}
	var created struct {
		OK  bool `json:"ok"`
		Job struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		} `json:"job"`
	}
	if err = json.Unmarshal([]byte(res.Content), &created); err != nil || !created.OK || created.Job.ID == "" {
		t.Fatalf("unexpected create tool output: %s err=%v", res.Content, err)
	}

	// Verify Asia/Shanghai 08:30 next run calculation
	loc := time.FixedZone("Asia/Shanghai", 8*3600)
	baseNow := time.Date(2026, 11, 28, 7, 15, 0, 0, loc)
	nextRun, ok := durableJobNextRun(map[string]any{"interval": "daily", "dailyTime": "08:30"}, baseNow)
	if !ok || nextRun.In(loc).Hour() != 8 || nextRun.In(loc).Minute() != 30 || nextRun.In(loc).Day() != 28 {
		t.Fatalf("unexpected nextRun for 08:30 same day: %v ok=%v", nextRun.In(loc), ok)
	}

	// List, pause, resume, then force run & verify outbox heartbeat delivery
	listRes, err := runtime.executeManageScheduledJobTool(context.Background(), runRecord{IsAdmin: true, SenderRef: "owner-1"}, map[string]any{"action": "list"})
	if err != nil || !strings.Contains(listRes.Content, created.Job.ID) {
		t.Fatalf("list jobs failed: %s err=%v", listRes.Content, err)
	}
	if _, err = runtime.executeManageScheduledJobTool(context.Background(), runRecord{IsAdmin: true, SenderRef: "owner-1"}, map[string]any{"action": "pause", "title": "每日早报"}); err != nil {
		t.Fatalf("pause by title failed: %v", err)
	}
	if _, err = runtime.executeManageScheduledJobTool(context.Background(), runRecord{IsAdmin: true, SenderRef: "owner-1"}, map[string]any{"action": "resume", "jobId": created.Job.ID}); err != nil {
		t.Fatalf("resume failed: %v", err)
	}

	jobRec, err := runtime.durableJobRecord(context.Background(), created.Job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = runtime.durableJobsDatabase().Exec(`UPDATE durable_jobs SET status='queued', next_run_at=NULL WHERE id=?`, jobRec.ID); err != nil {
		t.Fatal(err)
	}
	claimed, ok, err := runtime.claimDurableJob(context.Background(), "hb-worker")
	if err != nil || !ok {
		t.Fatalf("claim heartbeat job failed: ok=%v err=%v", ok, err)
	}
	if err = runtime.setDurableJobRunning(context.Background(), claimed.ID, "hb-worker"); err != nil {
		t.Fatal(err)
	}
	runRec, err := runtime.durableJobRunRecord(context.Background(), claimed)
	if err != nil {
		t.Fatal(err)
	}
	if err = runtime.finishDurableJob(context.Background(), claimed, "hb-worker", runRec, agentReply{Text: "早上好，今天核心服务全绿。"}, nil); err != nil {
		t.Fatalf("finish heartbeat job failed: %v", err)
	}

	var deliveryCount int
	if err = runtime.db.QueryRow(`SELECT count(*) FROM agent_deliveries d JOIN agent_runs r ON r.id = d.run_id WHERE d.run_id = ? AND d.phase = 'terminal' AND r.conversation_ref = 'private-owner-chat'`, runRec.ID).Scan(&deliveryCount); err != nil {
		t.Fatal(err)
	}
	if deliveryCount != 1 {
		t.Fatalf("expected 1 outbox heartbeat delivery, got %d", deliveryCount)
	}

	// Cleanup via cancel
	if _, err = runtime.executeManageScheduledJobTool(context.Background(), runRecord{IsAdmin: true, SenderRef: "owner-1"}, map[string]any{"action": "cancel", "jobId": created.Job.ID}); err != nil {
		t.Fatalf("cancel failed: %v", err)
	}
}

func TestMemoryDreamAndWorkspaceMarkdownExport(t *testing.T) {
	wsDir := filepath.Join(t.TempDir(), "workspace")
	t.Setenv("ERDAI_WORKSPACE_DIR", wsDir)
	runtime := newIdleRuntime(t)
	if runtime.memoryPruneInitialDone != nil {
		<-runtime.memoryPruneInitialDone
	}

	// Unauthorized read must fail with 401
	unauth := httptest.NewRequest(http.MethodGet, "/api/v1/workspace/markdown", nil)
	unauthRec := httptest.NewRecorder()
	runtime.handleNativeManagement(unauthRec, unauth, unauth.URL.Path)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthorized workspace markdown read, got %d", unauthRec.Code)
	}

	scope := personaMemoryScope("doubao", "user", "owner-1")
	if _, _, err := runtime.memory.AddMemoryWithMetadata(context.Background(), scope, "喜欢喝冰美式，少糖", MemoryMetadata{
		Source: "manual", Kind: "preference", Confidence: 0.95, Importance: 0.9,
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := runtime.memory.AddMemoryWithMetadata(context.Background(), scope, "喜欢喝冰美式少糖。", MemoryMetadata{
		Source: "auto", Kind: "preference", Confidence: 0.6, Importance: 0.4,
	}); err != nil {
		t.Fatal(err)
	}
	past := time.Now().UTC().Add(-2 * time.Hour)
	if _, _, err := runtime.memory.AddMemoryWithMetadata(context.Background(), scope, "今天临时测试过期记忆", MemoryMetadata{
		Source: "auto", Kind: "event", Confidence: 0.5, Importance: 0.2, ExpiresAt: &past,
	}); err != nil {
		t.Fatal(err)
	}

	// Dry run reports without deleting
	dryReq := httptest.NewRequest(http.MethodPost, "/api/v1/memory/dream?personaId=doubao&dryRun=true", nil)
	dryReq.Header.Set(adminTokenHeader, runtime.adminToken)
	dryRec := httptest.NewRecorder()
	runtime.handleNativeManagement(dryRec, dryReq, dryReq.URL.Path)
	if dryRec.Code != http.StatusOK {
		t.Fatalf("dream dryRun = %d: %s", dryRec.Code, dryRec.Body.String())
	}
	var dryBody struct {
		Data memoryDreamReport `json:"data"`
	}
	if err := json.Unmarshal(dryRec.Body.Bytes(), &dryBody); err != nil {
		t.Fatal(err)
	}
	if dryBody.Data.ExpiredCleaned != 1 || dryBody.Data.Deduplicated != 1 || dryBody.Data.Kept != 1 {
		t.Fatalf("unexpected dream dryRun report: %+v", dryBody.Data)
	}

	// Apply Dream cleanup
	applyReq := httptest.NewRequest(http.MethodPost, "/api/v1/memory/dream?personaId=doubao", nil)
	applyReq.Header.Set(adminTokenHeader, runtime.adminToken)
	applyRec := httptest.NewRecorder()
	runtime.handleNativeManagement(applyRec, applyReq, applyReq.URL.Path)
	if applyRec.Code != http.StatusOK {
		t.Fatalf("dream apply = %d: %s", applyRec.Code, applyRec.Body.String())
	}
	remaining, total, err := runtime.memory.ListPersonaMemories(context.Background(), "doubao", "", 20, 0)
	if err != nil || total != 1 || len(remaining) != 1 || remaining[0].Source != "manual" {
		t.Fatalf("expected only high-priority manual memory left, got total=%d items=%+v err=%v", total, remaining, err)
	}

	// Export & sync workspace markdown
	syncReq := httptest.NewRequest(http.MethodPost, "/api/v1/workspace/markdown/sync?personaId=doubao", nil)
	syncReq.Header.Set(adminTokenHeader, runtime.adminToken)
	syncRec := httptest.NewRecorder()
	runtime.handleNativeManagement(syncRec, syncReq, syncReq.URL.Path)
	if syncRec.Code != http.StatusOK {
		t.Fatalf("workspace sync = %d: %s", syncRec.Code, syncRec.Body.String())
	}
	if !strings.Contains(syncRec.Body.String(), "喜欢喝冰美式，少糖") || !strings.Contains(syncRec.Body.String(), "SOUL.md") {
		t.Fatalf("unexpected workspace snapshot: %s", syncRec.Body.String())
	}
	for _, filename := range []string{"SOUL.md", "MEMORY.md", "SKILLS.md"} {
		if _, statErr := os.Stat(filepath.Join(wsDir, filename)); statErr != nil {
			t.Fatalf("expected synced file %s: %v", filename, statErr)
		}
	}
}

func TestCompactToolResultForContext(t *testing.T) {
	short := `{"ok":true,"summary":"short"}`
	if got := compactToolResultForContext("web_search", short, 3600); got != short {
		t.Fatalf("short payload altered: %q", got)
	}
	long := strings.Repeat("头部正文", 900) + strings.Repeat("中间噪声", 600) + strings.Repeat("尾部结论", 400)
	compacted := compactToolResultForContext("read_document", long, 3600)
	if !strings.Contains(compacted, "头部正文") || !strings.Contains(compacted, "尾部结论") {
		t.Fatalf("compacted output dropped head or tail: %q", compacted)
	}
	if !strings.Contains(compacted, "已保留首尾摘要") {
		t.Fatalf("expected truncation notice in compacted output: %q", compacted)
	}
}
