package swarmguard

import (
	"testing"
	"time"
)

func TestGuardSelfTriggerAndPingPongAndExtend(t *testing.T) {
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	g := New(BudgetConfig{
		MaxHopDepth:        3,
		MaxAutonomousTurns: 5,
		MaxPairPingPong:    2,
		DailyPairQuota:     10,
	})

	// 1. Self-trigger blocked unconditionally.
	self := g.CheckAndRecord(CheckRequest{ScopeKey: "room-1", FromAgent: "codex", ToAgent: "codex", Now: now})
	if self.Allowed || self.ReasonCode != "self_trigger_blocked" {
		t.Fatalf("expected self_trigger_blocked, got %+v", self)
	}

	// 2. Two alternating exchanges allowed (count 1 -> 2), third triggers ping_pong_blocked.
	d1 := g.CheckAndRecord(CheckRequest{ScopeKey: "room-1", FromAgent: "codex", ToAgent: "dsh", Now: now})
	d2 := g.CheckAndRecord(CheckRequest{ScopeKey: "room-1", FromAgent: "dsh", ToAgent: "codex", Now: now})
	d3 := g.CheckAndRecord(CheckRequest{ScopeKey: "room-1", FromAgent: "codex", ToAgent: "dsh", Now: now})
	if !d1.Allowed || !d2.Allowed {
		t.Fatalf("expected first two alternating hops allowed, got d1=%+v d2=%+v", d1, d2)
	}
	if d3.Allowed || !d3.Blocked || d3.ReasonCode != "ping_pong_blocked" {
		t.Fatalf("expected ping_pong_blocked on 3rd alternating hop, got %+v", d3)
	}

	// 3. Manual budget extension unblocks scope.
	snap := g.ExtendBudget("room-1", 4, 5, now.Add(time.Minute))
	if snap.Blocked || snap.ExtensionsGranted != 1 {
		t.Fatalf("expected scope unblocked after ExtendBudget, got %+v", snap)
	}
	d4 := g.CheckAndRecord(CheckRequest{ScopeKey: "room-1", FromAgent: "codex", ToAgent: "dsh", Now: now.Add(2 * time.Minute)})
	if !d4.Allowed {
		t.Fatalf("expected dispatch allowed after ExtendBudget, got %+v", d4)
	}
}

func TestGuardStructuredDelegationExemptsAutonomousTurnsButKeepsHopLimit(t *testing.T) {
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	g := New(BudgetConfig{
		MaxHopDepth:        2,
		MaxAutonomousTurns: 1,
		MaxPairPingPong:    1,
		DailyPairQuota:     5,
	})

	for i := 0; i < 3; i++ {
		dec := g.CheckAndRecord(CheckRequest{
			ScopeKey:             "swarm-1",
			FromAgent:            "aqi",
			ToAgent:              "codex",
			HopDepth:             2,
			StructuredDelegation: true,
			Now:                  now,
		})
		if !dec.Allowed {
			t.Fatalf("structured delegation #%d should be allowed within daily quota and hop depth: %+v", i+1, dec)
		}
	}

	tooDeep := g.CheckAndRecord(CheckRequest{
		ScopeKey:             "swarm-1",
		FromAgent:            "codex",
		ToAgent:              "dsh",
		HopDepth:             3,
		StructuredDelegation: true,
		Now:                  now,
	})
	if tooDeep.Allowed || tooDeep.ReasonCode != "hop_depth_exceeded" {
		t.Fatalf("expected hop_depth_exceeded, got %+v", tooDeep)
	}
}

func TestGuardHumanResetAndProgressCaps(t *testing.T) {
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	g := New(DefaultBudgetConfig())

	for i := 0; i < 3; i++ {
		if !g.AllowProgressUpdate("human-task-1", false) {
			t.Fatalf("expected human progress #%d allowed", i+1)
		}
	}
	if g.AllowProgressUpdate("human-task-1", false) {
		t.Fatal("expected 4th human progress update blocked")
	}

	if !g.AllowProgressUpdate("deleg-1", true) {
		t.Fatal("expected 1st delegation progress update allowed")
	}
	if g.AllowProgressUpdate("deleg-1", true) {
		t.Fatal("expected 2nd delegation progress update blocked")
	}

	snap := g.RecordHumanTurn("room-reset", now)
	if snap.AutonomousTurns != 0 || snap.Blocked {
		t.Fatalf("expected clean reset after RecordHumanTurn, got %+v", snap)
	}
}
