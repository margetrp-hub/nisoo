package main

import (
	"testing"
	"time"
)

func TestCompanionAutoCaptureRemindersAndMemories(t *testing.T) {
	t.Parallel()
	rt := newManagementRuntime(t)
	if err := ensureCompanionSchema(rt.configStore.db); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 30, 6, 0, 0, 0, time.UTC)

	// 1. Natural reminder capture
	res := rt.captureCompanionChatIntents("erdai", "sess_1", "20分钟后提醒我去楼下拿外卖", now)
	if res == nil || res.Reminder == nil {
		t.Fatalf("expected reminder auto-capture, got %+v", res)
	}
	if res.Reminder.Message != "去楼下拿外卖" {
		t.Fatalf("reminder message = %q, want 去楼下拿外卖", res.Reminder.Message)
	}

	// 2. Explicit memory capture + duplicate protection
	memRes := rt.captureCompanionChatIntents("erdai", "sess_1", "帮我记住我平时只喝冰美式不加糖", now)
	if memRes == nil || memRes.Memory == nil || memRes.Memory.Content != "我平时只喝冰美式不加糖" {
		t.Fatalf("expected memory auto-capture, got %+v", memRes)
	}
	dupRes := rt.captureCompanionChatIntents("erdai", "sess_1", "请记住我平时只喝冰美式不加糖", now)
	if dupRes != nil && dupRes.Memory != nil {
		t.Fatalf("expected duplicate memory capture to be skipped, got %+v", dupRes.Memory)
	}

	// 3. Nickname capture
	nickRes := rt.captureCompanionChatIntents("erdai", "sess_1", "以后请叫我阿哲就好", now)
	if nickRes == nil || nickRes.Memory == nil || nickRes.Memory.Category != "nickname" {
		t.Fatalf("expected nickname memory capture, got %+v", nickRes)
	}

	// 4. Sensitive secret rejection
	secRes := rt.captureCompanionChatIntents("erdai", "sess_1", "帮我记住我的 api_key 是 sk-1234567890abcdef", now)
	if secRes != nil && secRes.Memory != nil {
		t.Fatalf("expected sensitive memory to be rejected, got %+v", secRes.Memory)
	}

	// 5. Question should not false-trigger
	qRes := rt.captureCompanionChatIntents("erdai", "sess_1", "20分钟后提醒我怎么用呀？", now)
	if qRes != nil {
		t.Fatalf("expected interrogative not to trigger auto-capture, got %+v", qRes)
	}

	// 6. Event hub subscriber count check
	if got := rt.eventHub().SubscriberCount(); got != 0 {
		t.Fatalf("SubscriberCount = %d, want 0", got)
	}
	_, unsub := rt.eventHub().Subscribe()
	if got := rt.eventHub().SubscriberCount(); got != 1 {
		t.Fatalf("SubscriberCount after subscribe = %d, want 1", got)
	}
	unsub()
	if got := rt.eventHub().SubscriberCount(); got != 0 {
		t.Fatalf("SubscriberCount after unsub = %d, want 0", got)
	}
}
