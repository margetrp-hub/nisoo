package main

import (
	"context"
	"testing"
)

// Web-chat delegations persist SessionID = run.ConversationRef
// ("mobile:<sessionId>") while the UI queries by the bare sessionId.
// listSwarmDelegations must match both forms, or the companion task
// banner never sees the delegation.
func TestListSwarmDelegationsMatchesMobilePrefixedSession(t *testing.T) {
	rt := newTestSwarmRuntime(t)
	defer rt.Close()
	ctx := context.Background()

	if _, err := rt.upsertSwarmDelegation(ctx, swarmDelegationRecord{
		ParentRunID: "run-1",
		SessionID:   "mobile:sess-42",
		FromAgent:   "aqi",
		ToAgent:     "doubao",
		Goal:        "核查资料",
		State:       "running",
	}); err != nil {
		t.Fatalf("upsertSwarmDelegation: %v", err)
	}

	for _, query := range []string{"sess-42", "mobile:sess-42"} {
		items, err := rt.listSwarmDelegations(ctx, query, "", 40)
		if err != nil {
			t.Fatalf("listSwarmDelegations(%q): %v", query, err)
		}
		if len(items) != 1 || items[0].SessionID != "mobile:sess-42" {
			t.Fatalf("listSwarmDelegations(%q) = %+v, want the mobile-prefixed delegation", query, items)
		}
	}

	items, err := rt.listSwarmDelegations(ctx, "sess-other", "", 40)
	if err != nil {
		t.Fatalf("listSwarmDelegations(other): %v", err)
	}
	if len(items) != 0 {
		t.Fatalf("listSwarmDelegations(other) = %+v, want none", items)
	}
}
