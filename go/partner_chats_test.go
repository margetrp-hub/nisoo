package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// chatMock is a fake bot2api endpoint that records every chat payload and
// answers in its own name, so tests can assert what context actually left
// the machine. failOn makes it 502 with a raw body containing a URL, to
// prove raw upstream errors never leak into message content.
type chatMock struct {
	srv      *httptest.Server
	mu       sync.Mutex
	payloads [][]partnerWireMessage
	respond  func(joined string, turn int) string // optional custom reply
}

func newChatMock(t *testing.T, name, failOn string) *chatMock {
	t.Helper()
	m := &chatMock{}
	m.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			fmt.Fprint(w, `{"object":"list","data":[{"id":"muse-spark","object":"model"}]}`)
		case "/v1/chat/completions":
			var req struct {
				Model    string               `json:"model"`
				Messages []partnerWireMessage `json:"messages"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			m.mu.Lock()
			m.payloads = append(m.payloads, req.Messages)
			turn := len(m.payloads)
			m.mu.Unlock()
			joined := ""
			for _, msg := range req.Messages {
				joined += msg.Content + "\n"
			}
			if failOn != "" && strings.Contains(joined, failOn) {
				w.WriteHeader(http.StatusBadGateway)
				fmt.Fprint(w, `{"error":{"message":"upstream http://127.0.0.1:9999/internal boom secret-detail","type":"upstream_error"}}`)
				return
			}
			content := fmt.Sprintf("%s 回复第%d条：结论在这里", name, turn)
			if m.respond != nil {
				content = m.respond(joined, turn)
			}
			resp, _ := json.Marshal(map[string]any{
				"choices": []map[string]any{{"message": map[string]string{"role": "assistant", "content": content}}},
				"usage":   map[string]int{"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15},
			})
			w.Write(resp)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(m.srv.Close)
	return m
}

func (m *chatMock) calls() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.payloads)
}

func (m *chatMock) lastPayload() []partnerWireMessage {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.payloads) == 0 {
		return nil
	}
	return m.payloads[len(m.payloads)-1]
}

func partnerChatTestRuntime(t *testing.T, dbPath string, mocks ...*chatMock) *AgentRuntime {
	t.Helper()
	store, err := openCoreConfigStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{"muse-a", "muse-b", "muse-c"}
	names := []string{"Muse A", "Muse B", "Muse C"}
	registry := make([]partnerConfig, len(mocks))
	for i, mock := range mocks {
		registry[i] = partnerConfig{ID: ids[i], Name: names[i], BaseURL: mock.srv.URL, Model: "muse-spark", Simulated: true}
	}
	raw, _ := json.Marshal(registry)
	t.Setenv("NISOO_PARTNERS_JSON", string(raw))
	return &AgentRuntime{configStore: store, adminToken: "test-admin-token-0123456789abcdef0123"}
}

type chatEnvelope struct {
	Data struct {
		Chat     partnerChatSession    `json:"chat"`
		Chats    []partnerChatSession  `json:"chats"`
		Messages []partnerChatMessage  `json:"messages"`
		Task     partnerRoomTask       `json:"task"`
		Tasks    []partnerRoomTask     `json:"tasks"`
		Files    []partnerRoomFileInfo `json:"files"`
		Name     string                `json:"name"`
		Content  string                `json:"content"`
	} `json:"data"`
	Error *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func chatCall(t *testing.T, rt *AgentRuntime, method, path, body string, admin bool) (int, chatEnvelope) {
	t.Helper()
	var reader *strings.Reader
	if body != "" {
		reader = strings.NewReader(body)
	} else {
		reader = strings.NewReader("")
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, reader)
	if admin {
		req.Header.Set(adminTokenHeader, rt.adminToken)
	}
	if !rt.handleNativeManagement(rec, req, path) {
		t.Fatalf("%s %s not handled by management router", method, path)
	}
	var env chatEnvelope
	_ = json.Unmarshal(rec.Body.Bytes(), &env)
	return rec.Code, env
}

func TestPartnerChatDirectCreateReuseAndHistory(t *testing.T) {
	a := newChatMock(t, "Muse A", "")
	b := newChatMock(t, "Muse B", "")
	rt := partnerChatTestRuntime(t, filepath.Join(t.TempDir(), "core.db"), a, b)

	code, env := chatCall(t, rt, http.MethodPost, partnersChatsPath,
		`{"kind":"direct","partnerId":"muse-a","personaId":"xiaoman"}`, true)
	if code != http.StatusOK || env.Data.Chat.ID == "" || env.Data.Chat.Kind != "direct" ||
		env.Data.Chat.PartnerID != "muse-a" || len(env.Data.Messages) != 0 {
		t.Fatalf("create direct: code=%d env=%+v", code, env)
	}
	chatID := env.Data.Chat.ID

	// Same partner again: same room, not a new one.
	code, env = chatCall(t, rt, http.MethodPost, partnersChatsPath,
		`{"kind":"direct","partnerId":"muse-a"}`, true)
	if code != http.StatusOK || env.Data.Chat.ID != chatID {
		t.Fatalf("direct reuse: code=%d id=%s want %s", code, env.Data.Chat.ID, chatID)
	}

	code, env = chatCall(t, rt, http.MethodPost, partnersChatsPath+"/"+chatID+"/messages",
		`{"content":"第一句，记住暗号青柠"}`, true)
	if code != http.StatusOK || len(env.Data.Messages) != 2 ||
		env.Data.Messages[0].Role != "user" || env.Data.Messages[1].Role != "partner" ||
		env.Data.Messages[1].AuthorID != "muse-a" || env.Data.Messages[1].AuthorName != "Muse A" {
		t.Fatalf("direct send 1: code=%d env=%+v", code, env)
	}
	if b.calls() != 0 {
		t.Fatal("direct chat must not call other partners")
	}

	// Second round carries raw history, with no dispatch-brief wrapping.
	code, env = chatCall(t, rt, http.MethodPost, partnersChatsPath+"/"+chatID+"/messages",
		`{"content":"暗号是什么？"}`, true)
	if code != http.StatusOK || len(env.Data.Messages) != 2 {
		t.Fatalf("direct send 2: code=%d env=%+v", code, env)
	}
	payload := a.lastPayload()
	if len(payload) != 3 || payload[0].Role != "user" || !strings.Contains(payload[0].Content, "青柠") ||
		payload[1].Role != "assistant" || payload[2].Content != "暗号是什么？" {
		t.Fatalf("direct history payload: %+v", payload)
	}
	for _, m := range payload {
		if strings.Contains(m.Content, "派单") {
			t.Fatalf("direct chat leaked dispatch brief: %+v", payload)
		}
	}

	// Detail + list read back the persisted transcript.
	code, env = chatCall(t, rt, http.MethodGet, partnersChatsPath+"/"+chatID, "", true)
	if code != http.StatusOK || len(env.Data.Messages) != 4 || env.Data.Chat.LastMessage == "" {
		t.Fatalf("direct detail: code=%d messages=%d", code, len(env.Data.Messages))
	}
	code, env = chatCall(t, rt, http.MethodGet, partnersChatsPath, "", true)
	if code != http.StatusOK || len(env.Data.Chats) != 1 || env.Data.Chats[0].ID != chatID ||
		len(env.Data.Chats[0].MemberIDs) != 1 || env.Data.Chats[0].LastMessage == "" {
		t.Fatalf("chat list: code=%d chats=%+v", code, env.Data.Chats)
	}

	// Re-creating after messages exist returns the room with its history.
	code, env = chatCall(t, rt, http.MethodPost, partnersChatsPath,
		`{"kind":"direct","partnerId":"muse-a"}`, true)
	if code != http.StatusOK || env.Data.Chat.ID != chatID || len(env.Data.Messages) != 4 {
		t.Fatalf("direct reuse with history: code=%d messages=%d", code, len(env.Data.Messages))
	}
}

func TestPartnerChatCreateValidation(t *testing.T) {
	a := newChatMock(t, "Muse A", "")
	b := newChatMock(t, "Muse B", "")
	rt := partnerChatTestRuntime(t, filepath.Join(t.TempDir(), "core.db"), a, b)

	for _, body := range []string{
		`{"kind":"yolo"}`,
		`{"kind":"direct"}`,
		`{"kind":"direct","partnerId":"nobody"}`,
		`{"kind":"group","memberIds":[]}`,
		`{"kind":"group","memberIds":["muse-a","nobody"]}`,
		`{"kind":"group","memberIds":["muse-a","muse-a","muse-a","muse-a","muse-a","muse-a","muse-a","muse-a","muse-a"]}`,
	} {
		if code, _ := chatCall(t, rt, http.MethodPost, partnersChatsPath, body, true); code != http.StatusBadRequest {
			t.Fatalf("create %s: code=%d, want 400", body, code)
		}
	}
	// Duplicates within the limit dedupe instead of double-calling.
	code, env := chatCall(t, rt, http.MethodPost, partnersChatsPath,
		`{"kind":"group","memberIds":["muse-a","muse-b","muse-a"],"title":"评审组"}`, true)
	if code != http.StatusOK || len(env.Data.Chat.MemberIDs) != 2 || env.Data.Chat.Title != "评审组" {
		t.Fatalf("group dedupe: code=%d chat=%+v", code, env.Data.Chat)
	}
	if code, _ := chatCall(t, rt, http.MethodGet, partnersChatsPath+"/pchat_missing", "", true); code != http.StatusNotFound {
		t.Fatalf("missing chat detail: code=%d, want 404", code)
	}
	if code, _ := chatCall(t, rt, http.MethodPost, partnersChatsPath+"/pchat_missing/messages",
		`{"content":"hi"}`, true); code != http.StatusNotFound {
		t.Fatalf("missing chat send: code=%d, want 404", code)
	}
}

func TestPartnerChatGroupParallelRepliesAndPersonaOpinion(t *testing.T) {
	a := newChatMock(t, "Muse A", "")
	b := newChatMock(t, "Muse B", "")
	rt := partnerChatTestRuntime(t, filepath.Join(t.TempDir(), "core.db"), a, b)

	_, env := chatCall(t, rt, http.MethodPost, partnersChatsPath,
		`{"kind":"group","memberIds":["muse-a","muse-b"],"personaId":"xiaoman"}`, true)
	chatID := env.Data.Chat.ID
	if chatID == "" || env.Data.Chat.Kind != "group" || env.Data.Chat.PartnerID != "" {
		t.Fatalf("create group: %+v", env.Data.Chat)
	}
	if env.Data.Chat.LeadID != "persona" {
		t.Fatalf("new room default lead: %+v, want persona", env.Data.Chat)
	}
	// Broadcast coverage: clear the default persona lead first.
	if code, _ := chatCall(t, rt, http.MethodPost, partnersChatsPath+"/"+chatID+"/lead", `{"leadId":""}`, true); code != http.StatusOK {
		t.Fatalf("clear lead for broadcast: code=%d", code)
	}

	code, env := chatCall(t, rt, http.MethodPost, partnersChatsPath+"/"+chatID+"/messages",
		`{"content":"这个方案靠谱吗？"}`, true)
	if code != http.StatusOK || len(env.Data.Messages) != 4 {
		t.Fatalf("group send: code=%d messages=%+v", code, env.Data.Messages)
	}
	msgs := env.Data.Messages
	if msgs[0].Role != "user" || msgs[1].AuthorID != "muse-a" || msgs[2].AuthorID != "muse-b" ||
		msgs[1].Role != "partner" || msgs[2].Role != "partner" {
		t.Fatalf("group replies out of member order: %+v", msgs)
	}
	opinion := msgs[3]
	if opinion.Role != "persona" || opinion.AuthorID != "xiaoman" {
		t.Fatalf("persona opinion missing: %+v", opinion)
	}
	// No companion model channel in this runtime: honest local template
	// quoting both first lines, labelled as such.
	if !strings.Contains(opinion.Content, "本地汇总，未接模型") ||
		!strings.Contains(opinion.Content, "Muse A 回复第1条") ||
		!strings.Contains(opinion.Content, "Muse B 回复第1条") {
		t.Fatalf("template opinion: %q", opinion.Content)
	}

	// Each member saw the room roster and the labelled transcript.
	for _, mock := range []*chatMock{a, b} {
		payload := mock.lastPayload()
		if len(payload) != 2 || payload[0].Role != "system" ||
			!strings.Contains(payload[0].Content, "Muse A") ||
			!strings.Contains(payload[0].Content, "Muse B") ||
			!strings.Contains(payload[1].Content, "用户：这个方案靠谱吗？") {
			t.Fatalf("group payload: %+v", payload)
		}
	}

	// Second round: transcript includes round one, attributed by name.
	code, env = chatCall(t, rt, http.MethodPost, partnersChatsPath+"/"+chatID+"/messages",
		`{"content":"再具体一点"}`, true)
	if code != http.StatusOK || len(env.Data.Messages) != 4 {
		t.Fatalf("group send 2: code=%d", code)
	}
	transcript := a.lastPayload()[1].Content
	if !strings.Contains(transcript, "Muse B：Muse B 回复第1条") ||
		!strings.Contains(transcript, "用户：再具体一点") {
		t.Fatalf("group transcript round 2: %q", transcript)
	}
}

func TestPartnerChatGroupMemberFailureIsSystemMessage(t *testing.T) {
	a := newChatMock(t, "Muse A", "")
	b := newChatMock(t, "Muse B", "FAIL-B")
	rt := partnerChatTestRuntime(t, filepath.Join(t.TempDir(), "core.db"), a, b)

	_, env := chatCall(t, rt, http.MethodPost, partnersChatsPath,
		`{"kind":"group","memberIds":["muse-a","muse-b"]}`, true)
	chatID := env.Data.Chat.ID
	_, _ = chatCall(t, rt, http.MethodPost, partnersChatsPath+"/"+chatID+"/lead", `{"leadId":""}`, true)
	code, env := chatCall(t, rt, http.MethodPost, partnersChatsPath+"/"+chatID+"/messages",
		`{"content":"FAIL-B 这一轮"}`, true)
	if code != http.StatusOK || len(env.Data.Messages) != 4 {
		t.Fatalf("group failure send: code=%d messages=%+v", code, env.Data.Messages)
	}
	failed := env.Data.Messages[2]
	if failed.Role != "system" || failed.AuthorID != "muse-b" ||
		!strings.Contains(failed.Content, "暂时联系不上") {
		t.Fatalf("failure system message: %+v", failed)
	}
	for _, m := range env.Data.Messages {
		if strings.Contains(m.Content, "127.0.0.1") || strings.Contains(m.Content, "secret-detail") ||
			strings.Contains(m.Content, "502") || strings.Contains(m.Content, "upstream") {
			t.Fatalf("raw upstream error leaked into content: %+v", m)
		}
	}
	if !strings.Contains(env.Data.Messages[3].Content, "暂时联系不上") {
		t.Fatalf("persona opinion should note unreachable member: %q", env.Data.Messages[3].Content)
	}
}

func TestPartnerChatPersistenceAcrossReopen(t *testing.T) {
	a := newChatMock(t, "Muse A", "")
	dbPath := filepath.Join(t.TempDir(), "core.db")
	rt := partnerChatTestRuntime(t, dbPath, a)

	_, env := chatCall(t, rt, http.MethodPost, partnersChatsPath,
		`{"kind":"direct","partnerId":"muse-a"}`, true)
	chatID := env.Data.Chat.ID
	if code, _ := chatCall(t, rt, http.MethodPost, partnersChatsPath+"/"+chatID+"/messages",
		`{"content":"重启后还在吗"}`, true); code != http.StatusOK {
		t.Fatalf("send before reopen: code=%d", code)
	}
	if err := rt.configStore.Close(); err != nil {
		t.Fatal(err)
	}

	rt2 := partnerChatTestRuntime(t, dbPath, a)
	code, env := chatCall(t, rt2, http.MethodGet, partnersChatsPath+"/"+chatID, "", true)
	if code != http.StatusOK || len(env.Data.Messages) != 2 ||
		!strings.Contains(env.Data.Messages[0].Content, "重启后还在吗") {
		t.Fatalf("detail after reopen: code=%d messages=%+v", code, env.Data.Messages)
	}
	// Direct reuse also survives the restart.
	code, env = chatCall(t, rt2, http.MethodPost, partnersChatsPath,
		`{"kind":"direct","partnerId":"muse-a"}`, true)
	if code != http.StatusOK || env.Data.Chat.ID != chatID {
		t.Fatalf("direct reuse after reopen: code=%d id=%s", code, env.Data.Chat.ID)
	}
}

func TestPartnerChatSedimentLedgerAndMemory(t *testing.T) {
	a := newChatMock(t, "Muse A", "")
	b := newChatMock(t, "Muse B", "")
	rt := partnerChatTestRuntime(t, filepath.Join(t.TempDir(), "core.db"), a, b)

	_, env := chatCall(t, rt, http.MethodPost, partnersChatsPath,
		`{"kind":"group","memberIds":["muse-a","muse-b"],"personaId":"xiaoman","title":"评审组"}`, true)
	chatID := env.Data.Chat.ID
	_, _ = chatCall(t, rt, http.MethodPost, partnersChatsPath+"/"+chatID+"/lead", `{"leadId":""}`, true)
	if code, _ := chatCall(t, rt, http.MethodPost, partnersChatsPath+"/"+chatID+"/messages",
		`{"content":"沉淀这一轮"}`, true); code != http.StatusOK {
		t.Fatalf("group send: code=%d", code)
	}

	items, err := rt.listSwarmDelegations(t.Context(), chatID, "", 10)
	if err != nil || len(items) != 1 {
		t.Fatalf("ledger rows: err=%v n=%d", err, len(items))
	}
	row := items[0]
	if row.State != "completed" || !strings.Contains(row.Goal, "沉淀这一轮") {
		t.Fatalf("ledger row: %+v", row)
	}
	var summary struct {
		Kind       string `json:"kind"`
		SessionID  string `json:"sessionId"`
		Conclusion string `json:"conclusion"`
		Summary    string `json:"summary"`
	}
	if err := json.Unmarshal([]byte(row.ResultSummary), &summary); err != nil ||
		summary.Kind != "group" || summary.SessionID != chatID ||
		!strings.Contains(summary.Conclusion, "Muse A 回复") || summary.Summary == "" {
		t.Fatalf("ledger summary: err=%v %+v raw=%s", err, summary, row.ResultSummary)
	}

	memories, err := rt.configStore.listRelationshipMemories("xiaoman", "partner_chat", 10)
	if err != nil || len(memories) != 1 {
		t.Fatalf("partner_chat memories: err=%v n=%d", err, len(memories))
	}
	if !strings.Contains(memories[0].Content, chatID) ||
		!strings.Contains(memories[0].Content, "沉淀这一轮") ||
		!strings.Contains(memories[0].Title, "评审组") {
		t.Fatalf("memory sediment: %+v", memories[0])
	}

	// A second round sediments a second row each — once per round.
	if code, _ := chatCall(t, rt, http.MethodPost, partnersChatsPath+"/"+chatID+"/messages",
		`{"content":"第二轮也沉淀"}`, true); code != http.StatusOK {
		t.Fatalf("group send 2: code=%d", code)
	}
	items, _ = rt.listSwarmDelegations(t.Context(), chatID, "", 10)
	memories, _ = rt.configStore.listRelationshipMemories("xiaoman", "partner_chat", 10)
	if len(items) != 2 || len(memories) != 2 {
		t.Fatalf("per-round sediment: ledger=%d memories=%d, want 2/2", len(items), len(memories))
	}
}

func TestPartnerChatSecretScanBlocksOutbound(t *testing.T) {
	a := newChatMock(t, "Muse A", "")
	rt := partnerChatTestRuntime(t, filepath.Join(t.TempDir(), "core.db"), a)

	_, env := chatCall(t, rt, http.MethodPost, partnersChatsPath,
		`{"kind":"direct","partnerId":"muse-a"}`, true)
	chatID := env.Data.Chat.ID
	code, env := chatCall(t, rt, http.MethodPost, partnersChatsPath+"/"+chatID+"/messages",
		`{"content":"用这个 key 调接口 sk-1234567890abcdefghij"}`, true)
	if code != http.StatusBadRequest || env.Error == nil ||
		!strings.Contains(env.Error.Message, "openai-style-key") ||
		strings.Contains(env.Error.Message, "sk-1234") {
		t.Fatalf("secret send: code=%d err=%+v", code, env.Error)
	}
	if a.calls() != 0 {
		t.Fatal("secret message reached the partner")
	}
	// Nothing persisted either: the secret does not land in local history.
	_, env = chatCall(t, rt, http.MethodGet, partnersChatsPath+"/"+chatID, "", true)
	if len(env.Data.Messages) != 0 {
		t.Fatalf("secret message persisted: %+v", env.Data.Messages)
	}
}

func TestPartnerChatAuthAndPartnerCredential(t *testing.T) {
	a := newChatMock(t, "Muse A", "")
	rt := partnerChatTestRuntime(t, filepath.Join(t.TempDir(), "core.db"), a)

	// GETs are sensitive reads: no admin token, no list/detail.
	if code, _ := chatCall(t, rt, http.MethodGet, partnersChatsPath, "", false); code != http.StatusUnauthorized {
		t.Fatalf("GET chats without token: code=%d, want 401", code)
	}
	_, env := chatCall(t, rt, http.MethodPost, partnersChatsPath,
		`{"kind":"direct","partnerId":"muse-a"}`, true)
	chatID := env.Data.Chat.ID
	if code, _ := chatCall(t, rt, http.MethodGet, partnersChatsPath+"/"+chatID, "", false); code != http.StatusUnauthorized {
		t.Fatalf("GET chat detail without token: code=%d, want 401", code)
	}
	if code, _ := chatCall(t, rt, http.MethodPost, partnersChatsPath+"/"+chatID+"/messages",
		`{"content":"hi"}`, false); code != http.StatusUnauthorized {
		t.Fatalf("POST message without token: code=%d, want 401", code)
	}

	// A partner credential cannot pose as the user (handler-level second
	// line, mirroring decide).
	t.Setenv("PARTNER_CHAT_KEY_FOR_TEST", "partner-secret-key-0123456789")
	registry, _ := json.Marshal([]partnerConfig{
		{ID: "muse-a", Name: "Muse A", BaseURL: a.srv.URL, Model: "muse-spark", APIKeyEnv: "PARTNER_CHAT_KEY_FOR_TEST"},
	})
	t.Setenv("NISOO_PARTNERS_JSON", string(registry))
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, partnersChatsPath+"/"+chatID+"/messages",
		strings.NewReader(`{"content":"我是用户"}`))
	req.Header.Set("Authorization", "Bearer partner-secret-key-0123456789")
	err := rt.handlePartnerChats(rec, req, partnersChatsPath+"/"+chatID+"/messages")
	if coreStatus(err) != http.StatusForbidden {
		t.Fatalf("partner-credential send want 403, got %v", err)
	}
	if a.calls() != 0 {
		t.Fatal("partner-credential message reached the partner")
	}
}
