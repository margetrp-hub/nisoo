package main

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"nisoo-core/internal/swarmguard"
)

func TestE8SecurityStatePersistsAcrossRestart(t *testing.T) {
	t.Parallel()
	rt1 := newCompleteManagementRuntime(t)
	g1 := rt1.swarmGuardInstance()
	now := time.Now().UTC()
	// Trigger ping-pong block after exceeding default MaxPairPingPong=3.
	for i := 0; i < 4; i++ {
		from, to := "alpha", "beta"
		if i%2 == 1 {
			from, to = "beta", "alpha"
		}
		g1.CheckAndRecord(swarmguard.CheckRequest{
			ScopeKey:  "session-e8",
			FromAgent: from,
			ToAgent:   to,
			HopDepth:  1,
			Now:       now,
		})
	}
	// Simulate process restart with brand-new AgentRuntime pointing at the same SQLite store.
	rt2 := &AgentRuntime{configStore: rt1.configStore}
	g2 := rt2.swarmGuardInstance()
	dec := g2.CheckAndRecord(swarmguard.CheckRequest{
		ScopeKey:  "session-e8",
		FromAgent: "alpha",
		ToAgent:   "beta",
		HopDepth:  1,
		Now:       now.Add(time.Second),
	})
	if dec.Allowed || !dec.Blocked || dec.ReasonCode != "ping_pong_blocked" {
		t.Fatalf("expected persisted ping_pong_blocked after restart, got %+v", dec)
	}

	// Verify partner idempotency survives restart without re-executing fn.
	var calls atomic.Int32
	idemKey := "idem-e8-restart-" + time.Now().UTC().Format("150405.000000000")
	res1 := rt1.dispatchIdempotentPersistent(context.Background(), idemKey, func() partnerDispatchResult {
		calls.Add(1)
		return partnerDispatchResult{State: "completed", Mode: "propose", Result: "cached-once"}
	})
	if calls.Load() != 1 || res1.Result != "cached-once" {
		t.Fatalf("unexpected first dispatch result: calls=%d res=%+v", calls.Load(), res1)
	}
	// Clear in-memory map entry to simulate a fresh process restart.
	partnerIdempotency.Lock()
	delete(partnerIdempotency.m, idemKey)
	partnerIdempotency.Unlock()

	res2 := rt2.dispatchIdempotentPersistent(context.Background(), idemKey, func() partnerDispatchResult {
		calls.Add(1)
		return partnerDispatchResult{State: "completed", Mode: "propose", Result: "should-not-run"}
	})
	if calls.Load() != 1 || res2.Result != "cached-once" {
		t.Fatalf("expected SQLite idempotency replay after restart, got calls=%d res=%+v", calls.Load(), res2)
	}
}
