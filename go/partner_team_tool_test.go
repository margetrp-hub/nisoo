package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAskPartnerToolListsPeersAndEnforcesHopBrakeAndSecretGuard(t *testing.T) {
	rt := newCompleteManagementRuntime(t)
	ctx := t.Context()

	adminRun := runRecord{
		ID:              "run-team-1",
		ConversationRef: "mobile:owner",
		PersonaID:       "hajimi",
		IsAdmin:         true,
	}

	// 1. Non-admin blocked.
	if _, err := rt.executeAskPartnerTool(ctx, runRecord{IsAdmin: false}, map[string]any{"action": "list"}); err == nil {
		t.Fatal("expected non-admin ask_partner to fail")
	}

	// 2. List succeeds.
	listRes, err := rt.executeAskPartnerTool(ctx, adminRun, map[string]any{"action": "list"})
	if err != nil {
		t.Fatalf("ask_partner list failed: %v", err)
	}
	var listed struct {
		OK      bool `json:"ok"`
		MaxHops int  `json:"maxHops"`
	}
	if err := json.Unmarshal([]byte(listRes.Content), &listed); err != nil || !listed.OK || listed.MaxHops != maxPartnerCollaborationHops {
		t.Fatalf("unexpected list output: %s", listRes.Content)
	}

	// 3. Hop brake prevents runaway bot-to-bot ping-pong.
	if _, err := rt.executeAskPartnerTool(ctx, adminRun, map[string]any{
		"action":   "ask",
		"partner":  "reviewer",
		"request":  "check diff",
		"hopDepth": float64(maxPartnerCollaborationHops + 1),
	}); err == nil || !strings.Contains(err.Error(), "hop brake") {
		t.Fatalf("expected hop brake error, got %v", err)
	}

	// 4. Secret egress blocked.
	if _, err := rt.executeAskPartnerTool(ctx, adminRun, map[string]any{
		"action":  "ask",
		"partner": "reviewer",
		"request": "please test with sk-proj-1234567890abcdefghijklmnop",
	}); err == nil || !strings.Contains(err.Error(), "credential egress") {
		t.Fatalf("expected credential egress guard error, got %v", err)
	}
}
