package main

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

func TestParseNaturalReminderExpressions(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 30, 6, 0, 0, 0, time.UTC) // 14:00 CST

	if tr, rep, ok := parseNaturalReminder("20分钟后提醒我喝水", now); !ok || rep != "" || tr.Sub(now) != 20*time.Minute {
		t.Fatalf("20分钟后 parse = (%v, %q, %v)", tr, rep, ok)
	}
	if tr, rep, ok := parseNaturalReminder("2小时后看编译", now); !ok || rep != "" || tr.Sub(now) != 2*time.Hour {
		t.Fatalf("2小时后 parse = (%v, %q, %v)", tr, rep, ok)
	}
	if tr, rep, ok := parseNaturalReminder("每天 23:00 叫我休息", now); !ok || rep != "daily" || tr.In(shanghaiLocation).Hour() != 23 {
		t.Fatalf("daily parse = (%v, %q, %v)", tr, rep, ok)
	}
}

func TestCompanionRemindersCRUDDueQuietAndPersistence(t *testing.T) {
	t.Parallel()
	rt := newManagementRuntime(t)
	if err := ensureCompanionSchema(rt.configStore.db); err != nil {
		t.Fatal(err)
	}

	sess, err := rt.configStore.createCompanionSession("erdai", "提醒测试会话", "", true, false)
	if err != nil {
		t.Fatal(err)
	}

	// Create reminder via API with delayMinutes
	createRec := managementRequest(t, rt, http.MethodPost, "/api/v1/companion/reminders", map[string]any{
		"title":        "开会提醒",
		"message":      "该去开项目周会啦！",
		"personaId":    "erdai",
		"sessionId":    sess.ID,
		"delayMinutes": 15,
		"quietRespect": false,
	}, "admin")
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create reminder = %d: %s", createRec.Code, createRec.Body.String())
	}

	listRec := managementRequest(t, rt, http.MethodGet, "/api/v1/companion/reminders?personaId=erdai", nil, "admin")
	if listRec.Code != http.StatusOK {
		t.Fatalf("list reminder = %d: %s", listRec.Code, listRec.Body.String())
	}
	var listed struct {
		Data struct {
			Items []companionReminderRecord `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Data.Items) != 1 {
		t.Fatalf("expected 1 reminder, got %+v", listed.Data.Items)
	}
	id := listed.Data.Items[0].ID

	// Subscribe SSE before manual trigger
	ch, unsub := rt.eventHub().Subscribe()
	defer unsub()

	trigRec := managementRequest(t, rt, http.MethodPost, "/api/v1/companion/reminders/"+id+"/trigger", nil, "admin")
	if trigRec.Code != http.StatusOK {
		t.Fatalf("trigger reminder = %d: %s", trigRec.Code, trigRec.Body.String())
	}
	select {
	case evt := <-ch:
		if evt.Type != "reminder" || evt.Text != "该去开项目周会啦！" || evt.SessionID != sess.ID {
			t.Fatalf("unexpected triggered event: %+v", evt)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for triggered reminder SSE event")
	}

	// Confirm message was persisted into companion_messages
	_, msgs, err := rt.configStore.getCompanionSession(sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 || msgs[0].Role != "assistant" || msgs[0].Content == "" {
		t.Fatalf("expected persisted reminder message in session, got %+v", msgs)
	}

	// Quiet-hours deferral test: 01:00 CST should defer instead of firing when quietRespect=true
	dueTime := time.Date(2026, 11, 29, 17, 0, 0, 0, time.UTC) // 01:00 CST
	quietRec, err := rt.configStore.createCompanionReminder(companionReminderRecord{
		PersonaID:    "erdai",
		SessionID:    sess.ID,
		Title:        "深夜测试",
		Message:      "晚安提醒",
		TriggerAt:    dueTime.Add(-time.Minute).Format(time.RFC3339Nano),
		RepeatRule:   "daily",
		QuietRespect: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if fired := rt.processDueCompanionReminders(context.Background(), dueTime); fired != 0 {
		t.Fatalf("expected 0 fired during quiet hours, got %d", fired)
	}
	updatedQuiet, err := rt.configStore.getCompanionReminder(quietRec.ID)
	if err != nil {
		t.Fatal(err)
	}
	parsedNext, err := time.Parse(time.RFC3339Nano, updatedQuiet.TriggerAt)
	if err != nil || parsedNext.In(shanghaiLocation).Hour() != 7 || parsedNext.In(shanghaiLocation).Minute() != 30 {
		t.Fatalf("expected deferred to 07:30 CST, got %v (err=%v)", updatedQuiet.TriggerAt, err)
	}

	// Day-time due daily reminder should fire and roll forward +24h
	dayTime := time.Date(2026, 11, 30, 7, 35, 0, 0, time.UTC) // 15:35 CST
	if _, err := rt.configStore.db.Exec(`UPDATE companion_reminders SET trigger_at = ? WHERE id = ?`, dayTime.Add(-time.Minute).Format(time.RFC3339Nano), quietRec.ID); err != nil {
		t.Fatal(err)
	}
	if fired := rt.processDueCompanionReminders(context.Background(), dayTime); fired != 1 {
		t.Fatalf("expected 1 daily reminder fired, got %d", fired)
	}
	afterRoll, err := rt.configStore.getCompanionReminder(quietRec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if afterRoll.Status != "pending" {
		t.Fatalf("daily reminder should stay pending after firing, got %s", afterRoll.Status)
	}

	// Update reminder status to done -> should not trigger when due, then resume to pending.
	doneRec := managementRequest(t, rt, http.MethodPut, "/api/v1/companion/reminders/"+quietRec.ID, map[string]any{
		"status": "done",
	}, "admin")
	if doneRec.Code != http.StatusOK {
		t.Fatalf("mark reminder done = %d: %s", doneRec.Code, doneRec.Body.String())
	}
	afterDone, err := rt.configStore.getCompanionReminder(quietRec.ID)
	if err != nil || afterDone.Status != "done" {
		t.Fatalf("expected status done, got %+v (err=%v)", afterDone, err)
	}
	badStatusRec := managementRequest(t, rt, http.MethodPut, "/api/v1/companion/reminders/"+quietRec.ID, map[string]any{
		"status": "invalid",
	}, "admin")
	if badStatusRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid reminder status, got %d", badStatusRec.Code)
	}
	resumeRec := managementRequest(t, rt, http.MethodPut, "/api/v1/companion/reminders/"+quietRec.ID, map[string]any{
		"status": "pending",
	}, "admin")
	if resumeRec.Code != http.StatusOK {
		t.Fatalf("resume reminder pending = %d: %s", resumeRec.Code, resumeRec.Body.String())
	}

	delRec := managementRequest(t, rt, http.MethodDelete, "/api/v1/companion/reminders/"+id, nil, "admin")
	if delRec.Code != http.StatusOK {
		t.Fatalf("delete reminder = %d: %s", delRec.Code, delRec.Body.String())
	}
}
