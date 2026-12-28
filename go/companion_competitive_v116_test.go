package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCompanionInnerThoughtExtractionAndStreamingFilter(t *testing.T) {
	raw := "熬到三点自找苦吃，小账本又给你记一笔。[thought:明明眼底都青了还嘴硬，明天中午得盯着他睡午觉。][mood:pout]"
	clean, thought := extractCompanionInnerThought(raw)
	if thought != "明明眼底都青了还嘴硬，明天中午得盯着他睡午觉。" {
		t.Fatalf("unexpected inner thought: %q", thought)
	}
	clean, moodCode, moodLabel := extractCompanionMoodTag(clean)
	if clean != "熬到三点自找苦吃，小账本又给你记一笔。" {
		t.Fatalf("unexpected clean text: %q", clean)
	}
	if moodCode != "pout" || moodLabel == "" {
		t.Fatalf("unexpected mood: %q / %q", moodCode, moodLabel)
	}

	// Ensure streamingThinkFilter silently hides [thought:...] across split chunks.
	var f streamingThinkFilter
	chunks := []string{"早点睡吧。", "[tho", "ught:其实很担心你", "]", "晚安。"}
	var visible string
	for _, c := range chunks {
		visible += f.Push(c)
	}
	visible += f.Flush()
	if visible != "早点睡吧。晚安。" {
		t.Fatalf("streaming filter leaked thought tag: %q", visible)
	}
}

func TestCompanionPartyUpToFourAndProactiveCareWithMemory(t *testing.T) {
	rt := newManagementRuntime(t)

	ordered := normalizePartyPersonaOrder(
		[]string{"aqi", "doubao", "dafeiyu", "cmei", "gmei"},
		"问问 @C妹 这段代码行不行",
		func(id string) string {
			if id == "cmei" {
				return "C妹"
			}
			return id
		},
	)
	if len(ordered) != 4 || ordered[0] != "cmei" {
		t.Fatalf("expected 4 ordered party personas with @cmei first, got %v", ordered)
	}

	// Seed a relationship memory via API for aqi and trigger proactive care.
	memBody, _ := json.Marshal(map[string]any{
		"personaId":  "aqi",
		"category":   "preference",
		"title":      "咖啡忌口",
		"content":    "乳糖不耐受，平时只喝冰美式",
		"importance": 5,
		"pinned":     true,
	})
	memReq := httptest.NewRequest(http.MethodPost, "/api/v1/relationship/memories", bytes.NewReader(memBody))
	memReq.Header.Set("Content-Type", "application/json")
	memReq.Header.Set(adminTokenHeader, managementAdminToken)
	memRec := httptest.NewRecorder()
	if !rt.handleNativeManagement(memRec, memReq, "/api/v1/relationship/memories") || memRec.Code >= 300 {
		t.Fatalf("seed memory failed: code=%d body=%s", memRec.Code, memRec.Body.String())
	}

	body, _ := json.Marshal(map[string]any{"personaId": "aqi"})
	// Manual trigger: force=1 bypasses the proactive-care policy gate
	// (disabled/quiet), which scheduled calls must honor.
	req := httptest.NewRequest(http.MethodPost, "/api/v1/companion/proactive/care?force=1", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(adminTokenHeader, managementAdminToken)
	rec := httptest.NewRecorder()
	if !rt.handleNativeManagement(rec, req, "/api/v1/companion/proactive/care") {
		t.Fatalf("route not handled")
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("unexpected status %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Data struct {
			SessionID    string `json:"sessionId"`
			Text         string `json:"text"`
			InnerThought string `json:"innerThought"`
			MemoryUsed   string `json:"memoryUsed"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response failed: %v", err)
	}
	if resp.Data.InnerThought == "" || resp.Data.MemoryUsed == "" || resp.Data.SessionID == "" {
		t.Fatalf("expected memory-aware proactive care with inner thought, got %+v", resp.Data)
	}

	// Confirm persisted message retains innerThought.
	_, msgs, err := rt.configStore.getCompanionSession(resp.Data.SessionID)
	if err != nil || len(msgs) == 0 {
		t.Fatalf("expected persisted proactive care message, err=%v len=%d", err, len(msgs))
	}
	if msgs[len(msgs)-1].InnerThought != resp.Data.InnerThought {
		t.Fatalf("innerThought not persisted: got %q want %q", msgs[len(msgs)-1].InnerThought, resp.Data.InnerThought)
	}
}
