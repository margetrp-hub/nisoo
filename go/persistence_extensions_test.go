package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPersistenceExtensionsGoalsSideChatsNotificationsAndPrefs(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "nisoo.sqlite3")
	encKey := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x42}, 32))
	rt, err := NewAgentRuntime(RuntimeConfig{
		DatabasePath:       dbPath,
		ConfigDatabasePath: dbPath,
		AdminToken:         "test-admin-token",
		EncryptionKey:      encKey,
	})
	if err != nil {
		t.Fatalf("NewAgentRuntime failed: %v", err)
	}
	defer rt.Close()

	reqJSON := func(method, path string, payload any) *httptest.ResponseRecorder {
		var body []byte
		if payload != nil {
			var mErr error
			body, mErr = json.Marshal(payload)
			if mErr != nil {
				t.Fatalf("marshal %s: %v", path, mErr)
			}
		}
		req := httptest.NewRequest(method, path, bytes.NewReader(body))
		req.Header.Set(adminTokenHeader, "test-admin-token")
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		if !rt.handleNativeManagement(rec, req, req.URL.Path) {
			t.Fatalf("route %s %s not handled", method, path)
		}
		return rec
	}

	// 1. Goals batch migration + CRUD
	rec := reqJSON(http.MethodPost, workspaceGoalsPath, map[string]any{
		"items": []map[string]any{
			{"id": "g_1", "title": "完成持久化闭环", "category": "career", "note": "覆盖 SQLite + 同步", "done": false},
			{"id": "g_2", "title": "每天运动 30 分钟", "category": "health", "done": true},
		},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST goals batch status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = reqJSON(http.MethodPut, workspaceGoalsPrefix+"g_1", map[string]any{"done": true, "note": "已完成"})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT goal status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = reqJSON(http.MethodGet, workspaceGoalsPath, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET goals status=%d", rec.Code)
	}
	var goalsResp struct {
		Data struct {
			Items []workspaceGoalRecord `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &goalsResp); err != nil {
		t.Fatalf("decode goals: %v", err)
	}
	if len(goalsResp.Data.Items) != 2 {
		t.Fatalf("expected 2 goals, got %d", len(goalsResp.Data.Items))
	}

	// 2. SideChat upsert + list + delete
	rec = reqJSON(http.MethodPut, companionSideChatsPrefix+"side_anchor_1", map[string]any{
		"sessionId":       "sess_main",
		"anchorMessageId": "msg_42",
		"anchorRole":      "assistant",
		"anchorText":      "架构评审结论",
		"sessionTitle":    "发版检查",
		"personaId":       "hajimi",
		"messages": []map[string]any{
			{"id": "su_1", "role": "user", "text": "展开讲下风险"},
			{"id": "sa_1", "role": "assistant", "text": "主要有两点：锁文件与跨端同步边界。"},
		},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT side-chat status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = reqJSON(http.MethodGet, companionSideChatsPath+"?sessionId=sess_main", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET side-chats status=%d", rec.Code)
	}
	var sideResp struct {
		Data struct {
			Items []companionSideChatRecord `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &sideResp); err != nil {
		t.Fatalf("decode side-chats: %v", err)
	}
	if len(sideResp.Data.Items) != 1 || len(sideResp.Data.Items[0].Messages) != 2 {
		t.Fatalf("unexpected side-chat items: %+v", sideResp.Data.Items)
	}

	// 3. UI preferences merge & read
	rec = reqJSON(http.MethodPut, companionUIPreferencesPath, map[string]any{
		"mode":             "dark",
		"pack":             "frost-gold",
		"shellMode":        "work",
		"workAutonomyMode": "approve_risky",
		"ignoredSecret":    "must-not-store",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT ui-preferences status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = reqJSON(http.MethodGet, companionUIPreferencesPath, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET ui-preferences status=%d", rec.Code)
	}
	if bytes.Contains(rec.Body.Bytes(), []byte("must-not-store")) {
		t.Fatalf("non-whitelisted key leaked into ui_preferences: %s", rec.Body.String())
	}

	// 4. Notification inbox auto-recorded from publishCompanionEvent + read-all
	rt.publishCompanionEvent(companionEvent{
		Type:     "approval_required",
		Title:    "需要确认执行",
		Text:     "准备修改生产配置",
		Severity: "warn",
	})
	rec = reqJSON(http.MethodGet, notificationsPath+"?unreadOnly=1", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET notifications status=%d", rec.Code)
	}
	var notifResp struct {
		Data struct {
			Items       []notificationInboxItem `json:"items"`
			UnreadCount int                     `json:"unreadCount"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &notifResp); err != nil {
		t.Fatalf("decode notifications: %v", err)
	}
	if notifResp.Data.UnreadCount != 1 || len(notifResp.Data.Items) != 1 {
		t.Fatalf("expected 1 unread notification, got %+v", notifResp.Data)
	}
	rec = reqJSON(http.MethodPost, notificationsReadPath, map[string]any{"all": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST notifications/read status=%d", rec.Code)
	}
	rec = reqJSON(http.MethodGet, notificationsPath+"?unreadOnly=1", nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &notifResp); err != nil {
		t.Fatalf("decode notifications after read: %v", err)
	}
	if notifResp.Data.UnreadCount != 0 {
		t.Fatalf("expected 0 unread after mark all, got %d", notifResp.Data.UnreadCount)
	}

	// Verify 30-day retention prunes old notifications (either via explicit call or background retention tick)
	oldISO := time.Now().UTC().Add(-45 * 24 * time.Hour).Format(time.RFC3339Nano)
	if _, err := rt.configStore.db.Exec(`
		INSERT INTO notification_inbox (id, event_type, title, body, severity, created_at)
		VALUES ('ntf_old', 'work_updated', 'old', 'old', 'info', ?)
	`, oldISO); err != nil {
		t.Fatalf("insert old notification: %v", err)
	}
	if _, err := rt.pruneHistoricalRuntimeTables(context.Background(), time.Now()); err != nil {
		t.Fatalf("pruneHistoricalRuntimeTables: %v", err)
	}
	var remainingOld int
	if err := rt.configStore.db.QueryRow(`SELECT COUNT(*) FROM notification_inbox WHERE id = 'ntf_old'`).Scan(&remainingOld); err != nil {
		t.Fatalf("query remaining old notification: %v", err)
	}
	if remainingOld != 0 {
		t.Fatalf("expected old notification ntf_old to be pruned, remaining=%d", remainingOld)
	}
}

func TestRollingDailyBackupAndSafeStagedRestore(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "nisoo.sqlite3")
	encKey := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x42}, 32))
	rt, err := NewAgentRuntime(RuntimeConfig{
		DatabasePath:       dbPath,
		ConfigDatabasePath: dbPath,
		AdminToken:         "test-admin-token",
		EncryptionKey:      encKey,
	})
	if err != nil {
		t.Fatalf("NewAgentRuntime failed: %v", err)
	}

	closed := false
	defer func() {
		if !closed {
			rt.Close()
		}
	}()

	// Seed goal #1 before backup
	if err := ensurePersistenceExtensionsSchema(rt.configStore.db); err != nil {
		t.Fatalf("ensure schema: %v", err)
	}
	now := time.Now().UTC()
	_, err = rt.configStore.db.Exec(`
		INSERT INTO workspace_goals (id, title, category, note, done, created_at, updated_at)
		VALUES ('goal_before', '备份前的目标', 'career', '', 0, ?, ?)
	`, now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
	if err != nil {
		t.Fatalf("seed goal: %v", err)
	}

	// Rolling backup creates 1 snapshot, then respects 24h cooldown, and prunes beyond 5 when forced
	p1, err := ensureRollingDailyBackupAt(rt.db, dbPath, now, false)
	if err != nil || p1 == "" {
		t.Fatalf("first rolling backup failed: path=%q err=%v", p1, err)
	}
	pSkip, err := ensureRollingDailyBackupAt(rt.db, dbPath, now.Add(2*time.Hour), false)
	if err != nil || pSkip != "" {
		t.Fatalf("expected 24h cooldown skip, got path=%q err=%v", pSkip, err)
	}
	for i := 0; i < 6; i++ {
		if _, err := ensureRollingDailyBackupAt(rt.db, dbPath, now.Add(time.Duration(i+1)*time.Second), true); err != nil {
			t.Fatalf("forced rolling backup %d failed: %v", i, err)
		}
	}
	entries, err := os.ReadDir(backupDirForDB(dbPath))
	if err != nil {
		t.Fatalf("readdir backups: %v", err)
	}
	autoCount := 0
	var pickedBackup string
	for _, e := range entries {
		if !e.IsDir() && classifyBackupKind(e.Name()) == "auto" {
			autoCount++
			pickedBackup = e.Name()
		}
	}
	if autoCount != maxRetainedAutoRollingBackups {
		t.Fatalf("expected %d auto backups retained, got %d", maxRetainedAutoRollingBackups, autoCount)
	}

	// Mutate DB after backup (add a second goal that should vanish after restore)
	_, err = rt.configStore.db.Exec(`
		INSERT INTO workspace_goals (id, title, category, note, done, created_at, updated_at)
		VALUES ('goal_after', '备份后的临时目标', 'custom', '', 0, ?, ?)
	`, now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
	if err != nil {
		t.Fatalf("insert second goal: %v", err)
	}

	// Restore without confirm=true must be rejected
	reqBad := httptest.NewRequest(http.MethodPost, systemBackupsRestorePath, bytes.NewBufferString(`{"filename":"`+pickedBackup+`","confirm":false}`))
	reqBad.Header.Set(adminTokenHeader, "test-admin-token")
	recBad := httptest.NewRecorder()
	rt.handleNativeManagement(recBad, reqBad, reqBad.URL.Path)
	if recBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when confirm=false, got %d", recBad.Code)
	}

	// Restore with confirm=true stages restore + writes safety snapshot
	reqOK := httptest.NewRequest(http.MethodPost, systemBackupsRestorePath, bytes.NewBufferString(`{"filename":"`+pickedBackup+`","confirm":true}`))
	reqOK.Header.Set(adminTokenHeader, "test-admin-token")
	recOK := httptest.NewRecorder()
	rt.handleNativeManagement(recOK, reqOK, reqOK.URL.Path)
	if recOK.Code != http.StatusOK {
		t.Fatalf("expected 200 for staged restore, got %d body=%s", recOK.Code, recOK.Body.String())
	}

	// Close runtime and reopen — maybeApplyPendingBackupRestore must swap cleanly!
	rt.Close()
	closed = true
	rt2, err := NewAgentRuntime(RuntimeConfig{
		DatabasePath:       dbPath,
		ConfigDatabasePath: dbPath,
		AdminToken:         "test-admin-token",
		EncryptionKey:      encKey,
	})
	if err != nil {
		t.Fatalf("reopen after staged restore failed: %v", err)
	}
	defer rt2.Close()

	var beforeCnt, afterCnt int
	_ = rt2.configStore.db.QueryRow(`SELECT count(*) FROM workspace_goals WHERE id = 'goal_before'`).Scan(&beforeCnt)
	_ = rt2.configStore.db.QueryRow(`SELECT count(*) FROM workspace_goals WHERE id = 'goal_after'`).Scan(&afterCnt)
	if beforeCnt != 1 || afterCnt != 0 {
		t.Fatalf("restore mismatch: goal_before=%d goal_after=%d", beforeCnt, afterCnt)
	}
}
