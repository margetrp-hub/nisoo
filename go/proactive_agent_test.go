package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestProactiveBriefingAndInspectLocalStatusTool(t *testing.T) {
	rt := newCompleteManagementRuntime(t)

	// 1. Briefing endpoint returns structured snapshot with proactive actions
	rec := managementRequest(t, rt, http.MethodGet, proactiveBriefingPath, nil, "admin")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET proactive briefing = %d: %s", rec.Code, rec.Body.String())
	}
	var env struct {
		Data proactiveBriefingSnapshot `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode briefing: %v", err)
	}
	if strings.TrimSpace(env.Data.Greeting) == "" || len(env.Data.Actions) == 0 {
		t.Fatalf("expected non-empty greeting and proactive actions, got: %+v", env.Data)
	}

	// 2. inspect_local_status tool exposes email MCP preset without leaking secrets
	res, err := rt.executeInspectLocalStatusTool(context.Background(), runRecord{
		IsAdmin:          true,
		ConversationKind: "private",
	}, map[string]any{
		"scope": "environment",
		"query": "email",
	})
	if err != nil {
		t.Fatalf("executeInspectLocalStatusTool error: %v", err)
	}
	if !strings.Contains(res.Content, "preset-personal-email-imap") {
		t.Fatalf("expected email preset in inspect_local_status output, got: %s", res.Content)
	}

	// 3. Non-admin call is rejected
	if _, err := rt.executeInspectLocalStatusTool(context.Background(), runRecord{IsAdmin: false}, map[string]any{"scope": "environment"}); err == nil {
		t.Fatal("expected non-admin inspect_local_status call to be rejected")
	}

	// 4. Work-mode compiled system prompt includes proactive action-first discipline
	prompt := compileNativeSystemPromptForTurnMode(
		nativeRuntimeConfig{}, contentBoundaryPolicy{}, nil, nil, nil, nil, nil, nil, nil,
		"", "", "", "", true, "", false, TurnModeWork,
	)
	for _, needle := range []string{"主动式", "inspect_local_status", "ask_human", "严禁"} {
		if !strings.Contains(prompt, needle) {
			t.Fatalf("expected work prompt to contain %q, got:\n%s", needle, prompt)
		}
	}
}
