package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestChatTurnCheckpointAndDualModeRewind(t *testing.T) {
	rt := newCompleteManagementRuntime(t)
	ctx := context.Background()

	// 1. Create a real temporary workspace directory with an initial file
	wsDir := t.TempDir()
	origFile := filepath.Join(wsDir, "notes.md")
	if err := os.WriteFile(origFile, []byte("# Version 1\nOriginal content\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	now := mgmtNow()
	_, err := rt.configStore.db.ExecContext(ctx, `
		INSERT OR REPLACE INTO workspace_projects(id, name, root_path, knowledge_base_id, rules_markdown, rules_revision, sop_json, default_steward_persona_id, created_at, updated_at)
		VALUES('proj_ckpt', 'Checkpoint测试项目', ?, '', '', 1, '[]', 'aqi', ?, ?)`, wsDir, now, now)
	if err != nil {
		t.Fatalf("seed project: %v", err)
	}

	// 2. Create session bound to proj_ckpt + seed 2 conversation turns (4 messages)
	sess, err := rt.configStore.createCompanionSession("aqi", "回退测试会话", "", false, false)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	if _, err := rt.configStore.db.ExecContext(ctx, `UPDATE companion_sessions SET project_id='proj_ckpt' WHERE id=?`, sess.ID); err != nil {
		t.Fatalf("bind session project: %v", err)
	}
	u1, _ := rt.configStore.appendCompanionMessage(sess.ID, "user", "第一轮问题", "", nil, nil, nil, "")
	a1, _ := rt.configStore.appendCompanionMessage(sess.ID, "assistant", "第一轮回答", "", nil, nil, nil, "")
	u2, _ := rt.configStore.appendCompanionMessage(sess.ID, "user", "把 notes.md 改掉并新建 extra.txt", "", nil, nil, nil, "")

	// Snapshot pre-turn state of notes.md (existed) + extra.txt (did not exist yet)
	snap1, ok1 := snapshotSingleFile(wsDir, "notes.md")
	snap2, ok2 := snapshotSingleFile(wsDir, "extra.txt")
	if !ok1 || !snap1.Existed || !ok2 || snap2.Existed {
		t.Fatalf("unexpected pre-turn snapshots: %+v %+v", snap1, snap2)
	}
	if _, err := rt.saveTurnCheckpoint(ctx, sess.ID, u2.ID, preTurnWorkspaceCapture{
		ProjectID:     "proj_ckpt",
		WorkspaceRoot: wsDir,
		Files:         []checkpointFileSnapshot{snap1, snap2},
	}); err != nil {
		t.Fatalf("save checkpoint: %v", err)
	}

	// Simulate turn 2 editing notes.md and creating extra.txt + assistant reply
	if err := os.WriteFile(origFile, []byte("# Version 2\nAI modified content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	extraFile := filepath.Join(wsDir, "extra.txt")
	if err := os.WriteFile(extraFile, []byte("created by AI"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _ = rt.configStore.appendCompanionMessage(sess.ID, "assistant", "已修改 notes.md 并新建 extra.txt", "", nil, nil, nil, "")

	// 3. GET checkpoints metadata returns 1 checkpoint with 2 files
	ckRec := managementRequest(t, rt, http.MethodGet, "/api/v1/chat/sessions/"+sess.ID+"/checkpoints", nil, "admin")
	if ckRec.Code != http.StatusOK {
		t.Fatalf("GET checkpoints = %d: %s", ckRec.Code, ckRec.Body.String())
	}
	var ckEnv struct {
		Data struct {
			Total int                         `json:"total"`
			Items []chatTurnCheckpointSummary `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(ckRec.Body.Bytes(), &ckEnv); err != nil {
		t.Fatalf("decode checkpoints: %v", err)
	}
	if ckEnv.Data.Total != 1 || ckEnv.Data.Items[0].FileCount != 2 {
		t.Fatalf("expected 1 checkpoint with 2 files, got %+v", ckEnv.Data)
	}

	// 4. Test Mode A: Rewind to assistant reply a1 with restoreFiles=false (only truncate chat, files stay modified)
	// First add a temporary 3rd turn so we can test restoreFiles=false without losing u2's checkpoint yet
	u3, _ := rt.configStore.appendCompanionMessage(sess.ID, "user", "第三轮临时消息", "", nil, nil, nil, "")
	_, _ = rt.configStore.appendCompanionMessage(sess.ID, "assistant", "第三轮临时回复", "", nil, nil, nil, "")

	rwChatOnly := managementRequest(t, rt, http.MethodPost, "/api/v1/chat/sessions/"+sess.ID+"/rewind", map[string]any{
		"messageId":    u3.ID,
		"restoreFiles": false,
	}, "admin")
	if rwChatOnly.Code != http.StatusOK {
		t.Fatalf("POST rewind chat-only = %d: %s", rwChatOnly.Code, rwChatOnly.Body.String())
	}
	curBytes, _ := os.ReadFile(origFile)
	if string(curBytes) != "# Version 2\nAI modified content\n" {
		t.Fatalf("chat-only rewind should NOT touch disk files, got: %q", string(curBytes))
	}

	// 5. Test Mode B: Rewind to u2 with restoreFiles=true -> restores notes.md, removes extra.txt, returns restoredPrompt
	rwWithFiles := managementRequest(t, rt, http.MethodPost, "/api/v1/chat/sessions/"+sess.ID+"/rewind", map[string]any{
		"messageId":    u2.ID,
		"restoreFiles": true,
	}, "admin")
	if rwWithFiles.Code != http.StatusOK {
		t.Fatalf("POST rewind with files = %d: %s", rwWithFiles.Code, rwWithFiles.Body.String())
	}
	var rwEnv struct {
		Data struct {
			OK              bool                     `json:"ok"`
			DeletedMessages int64                    `json:"deletedMessages"`
			FilesRestored   int                      `json:"filesRestored"`
			FilesRemoved    int                      `json:"filesRemoved"`
			RestoredPrompt  string                   `json:"restoredPrompt"`
			Messages        []companionMessageRecord `json:"messages"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rwWithFiles.Body.Bytes(), &rwEnv); err != nil {
		t.Fatalf("decode rewind response: %v", err)
	}
	if !rwEnv.Data.OK || rwEnv.Data.DeletedMessages != 2 || rwEnv.Data.FilesRestored != 1 || rwEnv.Data.FilesRemoved != 1 {
		t.Fatalf("unexpected rewind outcome: %+v", rwEnv.Data)
	}
	if rwEnv.Data.RestoredPrompt != "把 notes.md 改掉并新建 extra.txt" {
		t.Fatalf("unexpected restoredPrompt: %q", rwEnv.Data.RestoredPrompt)
	}
	if len(rwEnv.Data.Messages) != 2 || rwEnv.Data.Messages[0].ID != u1.ID || rwEnv.Data.Messages[1].ID != a1.ID {
		t.Fatalf("expected 2 remaining messages (u1, a1), got %d", len(rwEnv.Data.Messages))
	}

	// Confirm disk state truly rolled back
	afterBytes, _ := os.ReadFile(origFile)
	if string(afterBytes) != "# Version 1\nOriginal content\n" {
		t.Fatalf("notes.md not restored, got: %q", string(afterBytes))
	}
	if _, err := os.Stat(extraFile); !os.IsNotExist(err) {
		t.Fatalf("extra.txt should have been removed by file rewind")
	}

	// 6. Security check: path traversal rejected
	if _, ok := isSafeRelCheckpointPath("../outside.txt"); ok {
		t.Fatal("expected traversal path to be rejected")
	}
	if _, ok := isSafeRelCheckpointPath(".git/config"); ok {
		t.Fatal("expected .git path to be rejected")
	}
}
