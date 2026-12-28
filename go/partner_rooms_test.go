package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func chatCallQuery(t *testing.T, rt *AgentRuntime, path, query string) (int, chatEnvelope) {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, path+"?"+query, nil)
	req.Header.Set(adminTokenHeader, rt.adminToken)
	if !rt.handleNativeManagement(rec, req, path) {
		t.Fatalf("GET %s not handled", path)
	}
	var env chatEnvelope
	_ = json.Unmarshal(rec.Body.Bytes(), &env)
	return rec.Code, env
}

func createRoom(t *testing.T, rt *AgentRuntime, body string) partnerChatSession {
	t.Helper()
	code, env := chatCall(t, rt, http.MethodPost, partnersChatsPath, body, true)
	if code != http.StatusOK || env.Data.Chat.ID == "" {
		t.Fatalf("create room %s: code=%d env=%+v", body, code, env)
	}
	return env.Data.Chat
}

func TestPartnerRoomWorkspaceAndTraversalGuard(t *testing.T) {
	a := newChatMock(t, "Muse A", "")
	b := newChatMock(t, "Muse B", "")
	rt := partnerChatTestRuntime(t, filepath.Join(t.TempDir(), "core.db"), a, b)

	room := createRoom(t, rt, `{"kind":"room","memberIds":["muse-a","muse-b"],"title":"项目房","leadId":"muse-a"}`)
	if room.Kind != "group" || room.LeadID != "muse-a" || room.Room == nil || room.Room.WorkspacePath == "" {
		t.Fatalf("room chat object: %+v", room)
	}
	for _, name := range []string{"README.md", "CONTEXT.md"} {
		if _, err := os.Stat(filepath.Join(room.Room.WorkspacePath, name)); err != nil {
			t.Fatalf("workspace %s missing: %v", name, err)
		}
	}

	code, env := chatCall(t, rt, http.MethodGet, partnersChatsPath+"/"+room.ID+"/workspace", "", true)
	if code != http.StatusOK || len(env.Data.Files) != 2 {
		t.Fatalf("workspace list: code=%d files=%+v", code, env.Data.Files)
	}
	code, env = chatCallQuery(t, rt, partnersChatsPath+"/"+room.ID+"/workspace/file", "name=README.md")
	if code != http.StatusOK || !strings.Contains(env.Data.Content, "项目房") {
		t.Fatalf("workspace file read: code=%d content=%q", code, env.Data.Content)
	}
	for _, query := range []string{
		"name=../core.db", "name=..%2Fcore.db", "name=/etc/passwd",
		"name=core.db", "name=sub%2FREADME.md", "name=",
	} {
		if code, _ := chatCallQuery(t, rt, partnersChatsPath+"/"+room.ID+"/workspace/file", query); code != http.StatusBadRequest {
			t.Fatalf("traversal %s: code=%d, want 400", query, code)
		}
	}
	if code, _ := chatCallQuery(t, rt, partnersChatsPath+"/"+room.ID+"/workspace/file", "name=nope.md"); code != http.StatusNotFound {
		t.Fatalf("missing file: code=%d, want 404", code)
	}
	// Workspace reads are sensitive reads.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, partnersChatsPath+"/"+room.ID+"/workspace", nil)
	if !rt.handleNativeManagement(rec, req, partnersChatsPath+"/"+room.ID+"/workspace") ||
		rec.Code != http.StatusUnauthorized {
		t.Fatalf("workspace without token: code=%d, want 401", rec.Code)
	}
	// Direct chats have no workspace/board/lead.
	_, env = chatCall(t, rt, http.MethodPost, partnersChatsPath, `{"kind":"direct","partnerId":"muse-a"}`, true)
	directID := env.Data.Chat.ID
	if env.Data.Chat.Room != nil {
		t.Fatalf("direct chat should have no room field: %+v", env.Data.Chat)
	}
	if code, _ := chatCall(t, rt, http.MethodGet, partnersChatsPath+"/"+directID+"/workspace", "", true); code != http.StatusBadRequest {
		t.Fatalf("direct workspace: code=%d, want 400", code)
	}
	if code, _ := chatCall(t, rt, http.MethodPost, partnersChatsPath,
		`{"kind":"group","memberIds":["muse-a"],"leadId":"nobody"}`, true); code != http.StatusBadRequest {
		t.Fatalf("invalid lead on create: code=%d, want 400", code)
	}
}

func TestPartnerRoomTaskBoardRunAndArtifact(t *testing.T) {
	a := newChatMock(t, "Muse A", "")
	b := newChatMock(t, "Muse B", "FAIL-TASK")
	rt := partnerChatTestRuntime(t, filepath.Join(t.TempDir(), "core.db"), a, b)
	room := createRoom(t, rt, `{"kind":"group","memberIds":["muse-a","muse-b"],"title":"看板房"}`)

	code, env := chatCall(t, rt, http.MethodPost, partnersChatsPath+"/"+room.ID+"/tasks",
		`{"title":"写方案","assigneeId":"muse-a","detail":"三页以内"}`, true)
	if code != http.StatusOK || env.Data.Task.Status != "todo" || env.Data.Task.ID == "" {
		t.Fatalf("create task: code=%d task=%+v", code, env.Data.Task)
	}
	taskID := env.Data.Task.ID
	if code, _ := chatCall(t, rt, http.MethodPost, partnersChatsPath+"/"+room.ID+"/tasks",
		`{"title":"x","assigneeId":"nobody"}`, true); code != http.StatusBadRequest {
		t.Fatalf("task invalid assignee: code=%d, want 400", code)
	}

	// Manual status flow, then run to done with report + artifact.
	code, env = chatCall(t, rt, http.MethodPatch, partnersChatsPath+"/"+room.ID+"/tasks/"+taskID,
		`{"status":"doing"}`, true)
	if code != http.StatusOK || env.Data.Task.Status != "doing" {
		t.Fatalf("patch task: code=%d task=%+v", code, env.Data.Task)
	}
	code, env = chatCall(t, rt, http.MethodPost, partnersChatsPath+"/"+room.ID+"/tasks/"+taskID+"/run", "", true)
	if code != http.StatusOK || env.Data.Task.Status != "done" || len(env.Data.Messages) != 1 ||
		env.Data.Messages[0].Role != "partner" ||
		!strings.Contains(env.Data.Messages[0].Content, "【任务汇报】写方案") {
		t.Fatalf("run task: code=%d task=%+v messages=%+v", code, env.Data.Task, env.Data.Messages)
	}
	// Assignee saw the room context, task brief and workspace file list.
	payload := a.lastPayload()
	if len(payload) != 2 || !strings.Contains(payload[1].Content, "任务：写方案") ||
		!strings.Contains(payload[1].Content, "README.md") {
		t.Fatalf("task payload: %+v", payload)
	}
	code, env = chatCallQuery(t, rt, partnersChatsPath+"/"+room.ID+"/workspace/file",
		"name=task-"+taskID+".md")
	if code != http.StatusOK || !strings.Contains(env.Data.Content, "Muse A 回复") {
		t.Fatalf("artifact file: code=%d content=%q", code, env.Data.Content)
	}
	// Report is in the room stream.
	_, env = chatCall(t, rt, http.MethodGet, partnersChatsPath+"/"+room.ID, "", true)
	found := false
	for _, m := range env.Data.Messages {
		found = found || strings.Contains(m.Content, "【任务汇报】写方案")
	}
	if !found {
		t.Fatalf("report not in room stream: %+v", env.Data.Messages)
	}

	// Failing assignee: blocked + system report, no raw error leak.
	_, env = chatCall(t, rt, http.MethodPost, partnersChatsPath+"/"+room.ID+"/tasks",
		`{"title":"FAIL-TASK 的活","assigneeId":"muse-b"}`, true)
	failTaskID := env.Data.Task.ID
	code, env = chatCall(t, rt, http.MethodPost, partnersChatsPath+"/"+room.ID+"/tasks/"+failTaskID+"/run", "", true)
	if code != http.StatusOK || env.Data.Task.Status != "blocked" ||
		env.Data.Messages[0].Role != "system" ||
		strings.Contains(env.Data.Messages[0].Content, "secret-detail") {
		t.Fatalf("run failing task: code=%d task=%+v messages=%+v", code, env.Data.Task, env.Data.Messages)
	}
	code, env = chatCall(t, rt, http.MethodGet, partnersChatsPath+"/"+room.ID+"/tasks", "", true)
	if code != http.StatusOK || len(env.Data.Tasks) != 2 ||
		env.Data.Tasks[0].Status != "done" || env.Data.Tasks[1].Status != "blocked" {
		t.Fatalf("task list: code=%d tasks=%+v", code, env.Data.Tasks)
	}
}

func TestPartnerRoomMentionTriggersOnlyNamed(t *testing.T) {
	a := newChatMock(t, "Muse A", "")
	b := newChatMock(t, "Muse B", "")
	rt := partnerChatTestRuntime(t, filepath.Join(t.TempDir(), "core.db"), a, b)
	room := createRoom(t, rt, `{"kind":"group","memberIds":["muse-a","muse-b"],"leadId":"muse-a"}`)

	// @副 bypasses the lead entirely.
	code, env := chatCall(t, rt, http.MethodPost, partnersChatsPath+"/"+room.ID+"/messages",
		`{"content":"@muse-b 你单独修一下这个"}`, true)
	if code != http.StatusOK || a.calls() != 0 || b.calls() != 1 {
		t.Fatalf("@sub bypass: code=%d a=%d b=%d", code, a.calls(), b.calls())
	}
	if len(env.Data.Messages) != 3 || env.Data.Messages[1].AuthorID != "muse-b" {
		t.Fatalf("@sub messages: %+v", env.Data.Messages)
	}

	// @ by display name works too.
	code, _ = chatCall(t, rt, http.MethodPost, partnersChatsPath+"/"+room.ID+"/messages",
		`{"content":"@Muse B 再看一眼"}`, true)
	if code != http.StatusOK || a.calls() != 0 || b.calls() != 2 {
		t.Fatalf("@name: code=%d a=%d b=%d", code, a.calls(), b.calls())
	}

	// @她 triggers no partner.
	code, env = chatCall(t, rt, http.MethodPost, partnersChatsPath+"/"+room.ID+"/messages",
		`{"content":"@她 你觉得呢"}`, true)
	if code != http.StatusOK || a.calls() != 0 || b.calls() != 2 ||
		len(env.Data.Messages) != 2 || env.Data.Messages[1].Role != "persona" {
		t.Fatalf("@persona: code=%d a=%d b=%d messages=%+v", code, a.calls(), b.calls(), env.Data.Messages)
	}
}

func leadMock(t *testing.T) *chatMock {
	t.Helper()
	m := newChatMock(t, "Muse A", "")
	m.respond = func(joined string, turn int) string {
		// History rides in the transcript, so key off the latest trigger.
		latest := ""
		for _, token := range []string{"DELEGATE", "ANSWER", "GARBAGE"} {
			if idx := strings.LastIndex(joined, token); idx >= 0 &&
				(latest == "" || idx > strings.LastIndex(joined, latest)) {
				latest = token
			}
		}
		switch {
		case strings.Contains(joined, "验收汇总"):
			return "主验收：两件都完成了，结论对齐，可以落地。"
		case latest == "DELEGATE":
			return `{"action":"delegate","note":"我拆成两件并行","plan":[{"title":"做方案","assigneeId":"muse-b","detail":"先出大纲"},{"title":"做测试","assigneeId":"muse-c"}]}`
		case latest == "ANSWER":
			return `{"action":"answer","reply":"这件不用调度，我自己答：结论是可行。"}`
		case latest == "GARBAGE":
			return "我觉得吧，这事得慢慢来，先聊聊再说。"
		default:
			return "Muse A 回复：收到"
		}
	}
	return m
}

func TestPartnerRoomLeadDelegateParallelAndSummary(t *testing.T) {
	a := leadMock(t)
	b := newChatMock(t, "Muse B", "")
	c := newChatMock(t, "Muse C", "")
	rt := partnerChatTestRuntime(t, filepath.Join(t.TempDir(), "core.db"), a, b, c)
	room := createRoom(t, rt, `{"kind":"room","memberIds":["muse-a","muse-b","muse-c"],"title":"主调度房","leadId":"muse-a"}`)

	code, env := chatCall(t, rt, http.MethodPost, partnersChatsPath+"/"+room.ID+"/messages",
		`{"content":"DELEGATE 这个项目"}`, true)
	if code != http.StatusOK {
		t.Fatalf("lead delegate send: code=%d err=%+v", code, env.Error)
	}
	msgs := env.Data.Messages
	// user, plan(lead), report B, report C (either order), lead summary, persona opinion
	if len(msgs) != 6 || msgs[0].Role != "user" ||
		msgs[1].AuthorID != "muse-a" || !strings.Contains(msgs[1].Content, "拆分计划") ||
		!strings.Contains(msgs[1].Content, "做方案 → Muse B") ||
		!strings.Contains(msgs[1].Content, "做测试 → Muse C") {
		t.Fatalf("lead plan message: %+v", msgs)
	}
	reports := map[string]bool{}
	for _, m := range msgs[2:4] {
		if m.Role != "partner" || !strings.Contains(m.Content, "【任务汇报】") {
			t.Fatalf("sub report: %+v", m)
		}
		reports[m.AuthorID] = true
	}
	if !reports["muse-b"] || !reports["muse-c"] {
		t.Fatalf("sub reports missing: %+v", msgs)
	}
	if msgs[4].AuthorID != "muse-a" || !strings.Contains(msgs[4].Content, "主验收") {
		t.Fatalf("lead summary: %+v", msgs[4])
	}
	if msgs[5].Role != "persona" {
		t.Fatalf("persona opinion after lead round: %+v", msgs[5])
	}
	if a.calls() != 2 || b.calls() != 1 || c.calls() != 1 {
		t.Fatalf("calls: lead=%d b=%d c=%d, want 2/1/1", a.calls(), b.calls(), c.calls())
	}
	_, env = chatCall(t, rt, http.MethodGet, partnersChatsPath+"/"+room.ID+"/tasks", "", true)
	if len(env.Data.Tasks) != 2 || env.Data.Tasks[0].Status != "done" || env.Data.Tasks[1].Status != "done" ||
		env.Data.Tasks[0].AssigneeID != "muse-b" || env.Data.Tasks[1].AssigneeID != "muse-c" {
		t.Fatalf("board after delegate: %+v", env.Data.Tasks)
	}
	// Artifacts landed in the workspace.
	_, env = chatCall(t, rt, http.MethodGet, partnersChatsPath+"/"+room.ID+"/workspace", "", true)
	artifacts := 0
	for _, f := range env.Data.Files {
		if strings.HasPrefix(f.Name, "task-") {
			artifacts++
		}
	}
	if artifacts != 2 {
		t.Fatalf("workspace artifacts=%d, want 2: %+v", artifacts, env.Data.Files)
	}
}

func TestPartnerRoomLeadAnswerAndGarbageDegrade(t *testing.T) {
	a := leadMock(t)
	b := newChatMock(t, "Muse B", "")
	rt := partnerChatTestRuntime(t, filepath.Join(t.TempDir(), "core.db"), a, b)
	room := createRoom(t, rt, `{"kind":"group","memberIds":["muse-a","muse-b"],"leadId":"muse-a"}`)

	// Lead decides not to schedule: answers itself, no cards, sub untouched.
	code, env := chatCall(t, rt, http.MethodPost, partnersChatsPath+"/"+room.ID+"/messages",
		`{"content":"ANSWER 一个小问题"}`, true)
	if code != http.StatusOK || b.calls() != 0 {
		t.Fatalf("lead answer: code=%d b=%d", code, b.calls())
	}
	found := false
	for _, m := range env.Data.Messages {
		found = found || (m.AuthorID == "muse-a" && strings.Contains(m.Content, "我自己答"))
	}
	if !found {
		t.Fatalf("lead answer message missing: %+v", env.Data.Messages)
	}
	_, env = chatCall(t, rt, http.MethodGet, partnersChatsPath+"/"+room.ID+"/tasks", "", true)
	if len(env.Data.Tasks) != 0 {
		t.Fatalf("lead answer created cards: %+v", env.Data.Tasks)
	}

	// Unparseable plan: raw words in stream + her note, still no cards.
	code, env = chatCall(t, rt, http.MethodPost, partnersChatsPath+"/"+room.ID+"/messages",
		`{"content":"GARBAGE 随便聊聊"}`, true)
	if code != http.StatusOK || b.calls() != 0 {
		t.Fatalf("lead garbage: code=%d b=%d", code, b.calls())
	}
	raw, note := false, false
	for _, m := range env.Data.Messages {
		raw = raw || strings.Contains(m.Content, "慢慢来")
		note = note || strings.Contains(m.Content, "未拆分调度")
	}
	if !raw || !note {
		t.Fatalf("garbage degrade messages: %+v", env.Data.Messages)
	}
	_, env = chatCall(t, rt, http.MethodGet, partnersChatsPath+"/"+room.ID+"/tasks", "", true)
	if len(env.Data.Tasks) != 0 {
		t.Fatalf("garbage created cards: %+v", env.Data.Tasks)
	}
}

func TestPartnerRoomLeadSetChangePreservesRoom(t *testing.T) {
	a := newChatMock(t, "Muse A", "")
	b := newChatMock(t, "Muse B", "")
	rt := partnerChatTestRuntime(t, filepath.Join(t.TempDir(), "core.db"), a, b)
	room := createRoom(t, rt, `{"kind":"group","memberIds":["muse-a","muse-b"],"title":"换主房"}`)
	if room.LeadID != "persona" {
		t.Fatalf("new room default lead: %+v, want persona (her / local brain)", room)
	}
	_, _ = chatCall(t, rt, http.MethodPost, partnersChatsPath+"/"+room.ID+"/tasks",
		`{"title":"已有卡","assigneeId":"muse-b"}`, true)
	_, _ = chatCall(t, rt, http.MethodPost, partnersChatsPath+"/"+room.ID+"/messages",
		`{"content":"@muse-b 先聊一句"}`, true)

	code, env := chatCall(t, rt, http.MethodPost, partnersChatsPath+"/"+room.ID+"/lead",
		`{"leadId":"muse-a"}`, true)
	if code != http.StatusOK || env.Data.Chat.LeadID != "muse-a" {
		t.Fatalf("set lead: code=%d chat=%+v", code, env.Data.Chat)
	}
	if code, _ := chatCall(t, rt, http.MethodPost, partnersChatsPath+"/"+room.ID+"/lead",
		`{"leadId":"nobody"}`, true); code != http.StatusBadRequest {
		t.Fatalf("invalid lead: code=%d, want 400", code)
	}
	code, env = chatCall(t, rt, http.MethodPost, partnersChatsPath+"/"+room.ID+"/lead",
		`{"leadId":"persona"}`, true)
	if code != http.StatusOK || env.Data.Chat.LeadID != "persona" {
		t.Fatalf("change lead to persona: code=%d chat=%+v", code, env.Data.Chat)
	}
	// Context, board and workspace survive lead changes.
	_, env = chatCall(t, rt, http.MethodGet, partnersChatsPath+"/"+room.ID, "", true)
	if len(env.Data.Messages) == 0 || env.Data.Chat.LeadID != "persona" {
		t.Fatalf("room after lead change: %+v", env.Data.Chat)
	}
	_, env = chatCall(t, rt, http.MethodGet, partnersChatsPath+"/"+room.ID+"/tasks", "", true)
	if len(env.Data.Tasks) != 1 {
		t.Fatalf("board after lead change: %+v", env.Data.Tasks)
	}
	_, env = chatCall(t, rt, http.MethodGet, partnersChatsPath+"/"+room.ID+"/workspace", "", true)
	if len(env.Data.Files) == 0 {
		t.Fatal("workspace after lead change is empty")
	}
	// Clearing the lead returns to broadcast.
	code, env = chatCall(t, rt, http.MethodPost, partnersChatsPath+"/"+room.ID+"/lead",
		`{"leadId":""}`, true)
	if code != http.StatusOK || env.Data.Chat.LeadID != "" {
		t.Fatalf("clear lead: code=%d chat=%+v", code, env.Data.Chat)
	}
}

func TestPartnerRoomPersonaLeadRuleSplitAndDiscuss(t *testing.T) {
	a := newChatMock(t, "Muse A", "")
	b := newChatMock(t, "Muse B", "")
	rt := partnerChatTestRuntime(t, filepath.Join(t.TempDir(), "core.db"), a, b)
	room := createRoom(t, rt, `{"kind":"group","memberIds":["muse-a","muse-b"],"leadId":"persona","personaId":"xiaoman"}`)

	// No model channel in this runtime: explicit list items are
	// rule-assigned round-robin and labelled as such.
	code, env := chatCall(t, rt, http.MethodPost, partnersChatsPath+"/"+room.ID+"/messages",
		`{"content":"写方案大纲；做测试用例"}`, true)
	if code != http.StatusOK || a.calls() != 1 || b.calls() != 1 {
		t.Fatalf("persona lead rule split: code=%d a=%d b=%d", code, a.calls(), b.calls())
	}
	planFound := false
	for _, m := range env.Data.Messages {
		planFound = planFound || strings.Contains(m.Content, "本地规则分配，未接模型")
	}
	if !planFound {
		t.Fatalf("rule plan message missing: %+v", env.Data.Messages)
	}
	_, env = chatCall(t, rt, http.MethodGet, partnersChatsPath+"/"+room.ID+"/tasks", "", true)
	if len(env.Data.Tasks) != 2 || env.Data.Tasks[0].Status != "done" || env.Data.Tasks[1].Status != "done" {
		t.Fatalf("persona lead board: %+v", env.Data.Tasks)
	}

	// A single sentence is not fake-split: discuss-only with explanation.
	code, env = chatCall(t, rt, http.MethodPost, partnersChatsPath+"/"+room.ID+"/messages",
		`{"content":"这个项目整体怎么推进比较好"}`, true)
	if code != http.StatusOK || a.calls() != 1 || b.calls() != 1 {
		t.Fatalf("persona lead discuss: code=%d a=%d b=%d", code, a.calls(), b.calls())
	}
	discuss := false
	for _, m := range env.Data.Messages {
		discuss = discuss || strings.Contains(m.Content, "只讨论不调度")
	}
	if !discuss {
		t.Fatalf("discuss message missing: %+v", env.Data.Messages)
	}
	_, env = chatCall(t, rt, http.MethodGet, partnersChatsPath+"/"+room.ID+"/tasks", "", true)
	if len(env.Data.Tasks) != 2 {
		t.Fatalf("discuss created cards: %+v", env.Data.Tasks)
	}
}
