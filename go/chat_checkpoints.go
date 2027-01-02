package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	maxCheckpointFilesPerTurn = 24
	maxCheckpointFileBytes    = 128 * 1024
)

type checkpointFileSnapshot struct {
	RelPath       string `json:"relPath"`
	Existed       bool   `json:"existed"`
	SHA256        string `json:"sha256,omitempty"`
	SizeBytes     int64  `json:"sizeBytes"`
	ContentBase64 string `json:"contentBase64,omitempty"`
}

type checkpointFileMeta struct {
	RelPath   string `json:"relPath"`
	Existed   bool   `json:"existed"`
	SizeBytes int64  `json:"sizeBytes"`
}

type chatTurnCheckpointSummary struct {
	ID            string               `json:"id"`
	SessionID     string               `json:"sessionId"`
	MessageID     string               `json:"messageId"`
	ProjectID     string               `json:"projectId,omitempty"`
	WorkspaceRoot string               `json:"workspaceRoot,omitempty"`
	GitHead       string               `json:"gitHead,omitempty"`
	FileCount     int                  `json:"fileCount"`
	Files         []checkpointFileMeta `json:"files"`
	CreatedAt     string               `json:"createdAt"`
}

type preTurnWorkspaceCapture struct {
	ProjectID     string
	WorkspaceRoot string
	GitHead       string
	Files         []checkpointFileSnapshot
}

func (a *AgentRuntime) ensureChatCheckpointsSchema(ctx context.Context) error {
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return fmt.Errorf("config store unavailable")
	}
	_, err := a.configStore.db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS chat_turn_checkpoints (
	id TEXT PRIMARY KEY,
	session_id TEXT NOT NULL,
	message_id TEXT NOT NULL,
	project_id TEXT NOT NULL DEFAULT '',
	workspace_root TEXT NOT NULL DEFAULT '',
	git_head TEXT NOT NULL DEFAULT '',
	files_json TEXT NOT NULL DEFAULT '[]',
	created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_chat_turn_checkpoints_session ON chat_turn_checkpoints(session_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_chat_turn_checkpoints_msg ON chat_turn_checkpoints(session_id, message_id);`)
	return err
}

// resolveSessionWorkspaceRoot finds the workspace root directory bound to a chat session's project.
func (a *AgentRuntime) resolveSessionWorkspaceRoot(ctx context.Context, sessionID string) (projectID string, rootDir string) {
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return "", ""
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return "", ""
	}
	_ = a.configStore.readOrPrimaryDB().QueryRowContext(ctx,
		`SELECT COALESCE(project_id, '') FROM companion_sessions WHERE id=?`, sid).Scan(&projectID)
	projectID = strings.TrimSpace(projectID)
	if projectID == "" {
		projectID = "default"
	}
	var rawRoot string
	_ = a.configStore.readOrPrimaryDB().QueryRowContext(ctx,
		`SELECT COALESCE(root_path, '') FROM workspace_projects WHERE id=?`, projectID).Scan(&rawRoot)
	rawRoot = strings.TrimSpace(rawRoot)
	if rawRoot != "" {
		if info, err := os.Stat(rawRoot); err == nil && info.IsDir() {
			return projectID, filepath.Clean(rawRoot)
		}
	}
	return projectID, ""
}

func runGitQuick(ctx context.Context, dir string, args ...string) (string, bool) {
	gCtx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(gCtx, "git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return "", false
	}
	return string(out), true
}

func isSafeRelCheckpointPath(rel string) (string, bool) {
	clean := filepath.ToSlash(filepath.Clean(strings.TrimSpace(rel)))
	if clean == "" || clean == "." || strings.HasPrefix(clean, "/") || strings.HasPrefix(clean, "../") || strings.Contains(clean, "/../") || clean == ".." {
		return "", false
	}
	if strings.HasPrefix(strings.ToLower(clean), ".git/") || strings.ToLower(clean) == ".git" {
		return "", false
	}
	return clean, true
}

func snapshotSingleFile(rootDir, relPath string) (checkpointFileSnapshot, bool) {
	cleanRel, ok := isSafeRelCheckpointPath(relPath)
	if !ok {
		return checkpointFileSnapshot{}, false
	}
	absPath := filepath.Join(rootDir, filepath.FromSlash(cleanRel))
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return checkpointFileSnapshot{}, false
	}
	absTarget, err := filepath.Abs(absPath)
	if err != nil {
		return checkpointFileSnapshot{}, false
	}
	relCheck, err := filepath.Rel(absRoot, absTarget)
	if err != nil || strings.HasPrefix(relCheck, "..") {
		return checkpointFileSnapshot{}, false
	}
	info, statErr := os.Stat(absTarget)
	if errors.Is(statErr, os.ErrNotExist) {
		return checkpointFileSnapshot{
			RelPath: cleanRel,
			Existed: false,
		}, true
	}
	if statErr != nil || info.IsDir() || info.Size() > maxCheckpointFileBytes {
		return checkpointFileSnapshot{}, false
	}
	raw, readErr := os.ReadFile(absTarget)
	if readErr != nil {
		return checkpointFileSnapshot{}, false
	}
	sum := sha256.Sum256(raw)
	return checkpointFileSnapshot{
		RelPath:       cleanRel,
		Existed:       true,
		SHA256:        hex.EncodeToString(sum[:]),
		SizeBytes:     int64(len(raw)),
		ContentBase64: base64.StdEncoding.EncodeToString(raw),
	}, true
}

// snapshotWorkspaceForSession captures pre-turn git status & modified/untracked file contents (bounded, fast).
func (a *AgentRuntime) snapshotWorkspaceForSession(ctx context.Context, sessionID string) preTurnWorkspaceCapture {
	projID, rootDir := a.resolveSessionWorkspaceRoot(ctx, sessionID)
	capData := preTurnWorkspaceCapture{
		ProjectID:     projID,
		WorkspaceRoot: rootDir,
		Files:         []checkpointFileSnapshot{},
	}
	if rootDir == "" {
		return capData
	}
	if headOut, ok := runGitQuick(ctx, rootDir, "rev-parse", "--short", "HEAD"); ok {
		capData.GitHead = strings.TrimSpace(headOut)
	}
	statusOut, ok := runGitQuick(ctx, rootDir, "status", "--porcelain=v1", "-uall")
	if !ok {
		return capData
	}
	seen := map[string]bool{}
	for _, line := range strings.Split(statusOut, "\n") {
		if len(line) < 4 {
			continue
		}
		pathPart := strings.TrimSpace(line[3:])
		if idx := strings.LastIndex(pathPart, " -> "); idx >= 0 {
			pathPart = strings.TrimSpace(pathPart[idx+4:])
		}
		pathPart = strings.Trim(pathPart, `"`)
		if pathPart == "" || seen[pathPart] {
			continue
		}
		seen[pathPart] = true
		if snap, ok := snapshotSingleFile(rootDir, pathPart); ok {
			capData.Files = append(capData.Files, snap)
			if len(capData.Files) >= maxCheckpointFilesPerTurn {
				break
			}
		}
	}
	return capData
}

func (a *AgentRuntime) saveTurnCheckpoint(ctx context.Context, sessionID, messageID string, capData preTurnWorkspaceCapture) (string, error) {
	if strings.TrimSpace(sessionID) == "" || strings.TrimSpace(messageID) == "" {
		return "", nil
	}
	if err := a.ensureChatCheckpointsSchema(ctx); err != nil {
		return "", err
	}
	filesJSON, err := json.Marshal(capData.Files)
	if err != nil {
		filesJSON = []byte("[]")
	}
	now := mgmtNow()
	h := sha256.Sum256([]byte(sessionID + "|" + messageID + "|" + now))
	id := "ckpt_" + hex.EncodeToString(h[:8])
	_, err = a.configStore.db.ExecContext(ctx, `
		INSERT OR REPLACE INTO chat_turn_checkpoints(id, session_id, message_id, project_id, workspace_root, git_head, files_json, created_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?)`,
		id, strings.TrimSpace(sessionID), strings.TrimSpace(messageID),
		capData.ProjectID, capData.WorkspaceRoot, capData.GitHead, string(filesJSON), now)
	return id, err
}

func (a *AgentRuntime) captureTurnCheckpoint(ctx context.Context, sessionID, messageID string) {
	capData := a.snapshotWorkspaceForSession(ctx, sessionID)
	_, _ = a.saveTurnCheckpoint(ctx, sessionID, messageID, capData)
}

func (a *AgentRuntime) listSessionCheckpoints(ctx context.Context, sessionID string) ([]chatTurnCheckpointSummary, error) {
	if err := a.ensureChatCheckpointsSchema(ctx); err != nil {
		return nil, err
	}
	rows, err := a.configStore.readOrPrimaryDB().QueryContext(ctx, `
		SELECT id, session_id, message_id, project_id, workspace_root, git_head, files_json, created_at
		FROM chat_turn_checkpoints
		WHERE session_id=?
		ORDER BY created_at DESC LIMIT 80`, strings.TrimSpace(sessionID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []chatTurnCheckpointSummary{}
	for rows.Next() {
		var item chatTurnCheckpointSummary
		var filesRaw string
		if err := rows.Scan(&item.ID, &item.SessionID, &item.MessageID, &item.ProjectID, &item.WorkspaceRoot, &item.GitHead, &filesRaw, &item.CreatedAt); err != nil {
			return nil, err
		}
		var snaps []checkpointFileSnapshot
		_ = json.Unmarshal([]byte(filesRaw), &snaps)
		item.Files = make([]checkpointFileMeta, 0, len(snaps))
		for _, f := range snaps {
			item.Files = append(item.Files, checkpointFileMeta{
				RelPath:   f.RelPath,
				Existed:   f.Existed,
				SizeBytes: f.SizeBytes,
			})
		}
		item.FileCount = len(item.Files)
		out = append(out, item)
	}
	return out, rows.Err()
}

// restoreCheckpointFiles restores snapshotted files and removes newly created untracked files recorded after the checkpoint.
func restoreCheckpointFiles(ctx context.Context, workspaceRoot string, snaps []checkpointFileSnapshot) (restored int, removed int, err error) {
	rootClean := filepath.Clean(strings.TrimSpace(workspaceRoot))
	if rootClean == "" {
		return 0, 0, nil
	}
	absRoot, err := filepath.Abs(rootClean)
	if err != nil {
		return 0, 0, err
	}
	if info, statErr := os.Stat(absRoot); statErr != nil || !info.IsDir() {
		return 0, 0, coreInvalid("项目工作区目录不存在，无法还原文件：" + absRoot)
	}

	snapByRel := make(map[string]checkpointFileSnapshot, len(snaps))
	for _, snap := range snaps {
		cleanRel, ok := isSafeRelCheckpointPath(snap.RelPath)
		if !ok {
			continue
		}
		snap.RelPath = cleanRel
		snapByRel[cleanRel] = snap

		absTarget, absErr := filepath.Abs(filepath.Join(absRoot, filepath.FromSlash(cleanRel)))
		if absErr != nil {
			continue
		}
		relCheck, relErr := filepath.Rel(absRoot, absTarget)
		if relErr != nil || strings.HasPrefix(relCheck, "..") {
			continue
		}

		if !snap.Existed {
			if _, stErr := os.Stat(absTarget); stErr == nil {
				if rmErr := os.Remove(absTarget); rmErr == nil {
					removed++
				}
			}
			continue
		}

		rawBytes, decErr := base64.StdEncoding.DecodeString(snap.ContentBase64)
		if decErr != nil {
			continue
		}
		// Skip write if on-disk file already matches exact bytes
		if cur, rErr := os.ReadFile(absTarget); rErr == nil && bytes.Equal(cur, rawBytes) {
			continue
		}
		if mkErr := os.MkdirAll(filepath.Dir(absTarget), 0o755); mkErr != nil {
			return restored, removed, mkErr
		}
		tmpFile := absTarget + ".nisoo-rewind.tmp"
		if wErr := os.WriteFile(tmpFile, rawBytes, 0o644); wErr != nil {
			return restored, removed, wErr
		}
		if rnErr := os.Rename(tmpFile, absTarget); rnErr != nil {
			_ = os.Remove(tmpFile)
			if wErr2 := os.WriteFile(absTarget, rawBytes, 0o644); wErr2 != nil {
				return restored, removed, wErr2
			}
		}
		restored++
	}

	// If workspace is a git repo, also restore any tracked file modified AFTER checkpoint that wasn't dirty before,
	// and remove newly created untracked files that didn't exist in the pre-turn snapshot.
	if statusOut, ok := runGitQuick(ctx, absRoot, "status", "--porcelain=v1", "-uall"); ok {
		for _, line := range strings.Split(statusOut, "\n") {
			if len(line) < 4 {
				continue
			}
			xy := line[:2]
			pathPart := strings.Trim(strings.TrimSpace(line[3:]), `"`)
			if idx := strings.LastIndex(pathPart, " -> "); idx >= 0 {
				pathPart = strings.Trim(strings.TrimSpace(pathPart[idx+4:]), `"`)
			}
			cleanRel, safe := isSafeRelCheckpointPath(pathPart)
			if !safe {
				continue
			}
			if _, wasSnapshotted := snapByRel[cleanRel]; wasSnapshotted {
				continue
			}
			absTarget, absErr := filepath.Abs(filepath.Join(absRoot, filepath.FromSlash(cleanRel)))
			if absErr != nil {
				continue
			}
			relCheck, relErr := filepath.Rel(absRoot, absTarget)
			if relErr != nil || strings.HasPrefix(relCheck, "..") {
				continue
			}
			if xy == "??" {
				// Newly created untracked file during/after the turn
				if info, stErr := os.Stat(absTarget); stErr == nil && !info.IsDir() {
					if rmErr := os.Remove(absTarget); rmErr == nil {
						removed++
					}
				}
			} else {
				// Tracked file that was clean at checkpoint time -> restore from git HEAD
				if _, coOK := runGitQuick(ctx, absRoot, "checkout", "--", cleanRel); coOK {
					restored++
				}
			}
		}
	}
	return restored, removed, nil
}

func (a *AgentRuntime) handleChatSessionCheckpoints(w http.ResponseWriter, r *http.Request, sessionID string) error {
	if r.Method != http.MethodGet {
		return mgmtMethodNotAllowed()
	}
	if !a.configStore.companionSessionExists(sessionID) {
		return mgmtNotFound("chat session")
	}
	items, err := a.listSessionCheckpoints(r.Context(), sessionID)
	if err != nil {
		return err
	}
	mgmtWriteData(w, http.StatusOK, map[string]any{
		"sessionId": sessionID,
		"items":     items,
		"total":     len(items),
	})
	return nil
}

func (a *AgentRuntime) handleChatSessionRewind(w http.ResponseWriter, r *http.Request, sessionID string) error {
	if r.Method != http.MethodPost {
		return mgmtMethodNotAllowed()
	}
	if !a.configStore.companionSessionExists(sessionID) {
		return mgmtNotFound("chat session")
	}
	var req struct {
		MessageID         string `json:"messageId"`
		RestoreFiles      bool   `json:"restoreFiles"`
		KeepTargetMessage *bool  `json:"keepTargetMessage"`
	}
	if _, err := decodeCoreObject(r, coreFieldSet("messageId", "restoreFiles", "keepTargetMessage"), "chat rewind", &req); err != nil {
		return err
	}
	targetMsgID := strings.TrimSpace(req.MessageID)
	if targetMsgID == "" {
		return coreInvalid("messageId 不能为空")
	}

	ctx := r.Context()
	if err := a.ensureChatCheckpointsSchema(ctx); err != nil {
		return err
	}

	// Look up target message rowid, role, content
	var targetRowID int64
	var targetRole, targetContent string
	err := a.configStore.readOrPrimaryDB().QueryRowContext(ctx,
		`SELECT rowid, role, content FROM companion_messages WHERE session_id=? AND id=?`,
		sessionID, targetMsgID).Scan(&targetRowID, &targetRole, &targetContent)
	if errors.Is(err, sql.ErrNoRows) {
		return mgmtNotFound("chat message")
	}
	if err != nil {
		return err
	}

	// Default behavior:
	// - Rewinding to a user message: remove that user message + everything after it, returning restoredPrompt so the user can edit & resend cleanly.
	// - Rewinding to an assistant message: keep that assistant reply and remove everything after it.
	keepTarget := targetRole != "user"
	if req.KeepTargetMessage != nil {
		keepTarget = *req.KeepTargetMessage
	}

	// Optionally restore workspace files using checkpoint bound to target message (or earliest checkpoint after rewind boundary).
	filesRestored := 0
	filesRemoved := 0
	if req.RestoreFiles {
		var wsRoot, filesRaw string
		ckErr := a.configStore.readOrPrimaryDB().QueryRowContext(ctx,
			`SELECT workspace_root, files_json FROM chat_turn_checkpoints WHERE session_id=? AND message_id=? ORDER BY created_at DESC LIMIT 1`,
			sessionID, targetMsgID).Scan(&wsRoot, &filesRaw)
		if errors.Is(ckErr, sql.ErrNoRows) {
			// Fallback to the earliest checkpoint whose message is at or after targetRowID
			ckErr = a.configStore.readOrPrimaryDB().QueryRowContext(ctx, `
				SELECT c.workspace_root, c.files_json
				FROM chat_turn_checkpoints c
				JOIN companion_messages m ON m.session_id = c.session_id AND m.id = c.message_id
				WHERE c.session_id=? AND m.rowid >= ?
				ORDER BY m.rowid ASC LIMIT 1`, sessionID, targetRowID).Scan(&wsRoot, &filesRaw)
		}
		if ckErr == nil && strings.TrimSpace(wsRoot) != "" {
			var snaps []checkpointFileSnapshot
			_ = json.Unmarshal([]byte(filesRaw), &snaps)
			rCount, rmCount, rErr := restoreCheckpointFiles(ctx, wsRoot, snaps)
			if rErr != nil {
				return rErr
			}
			filesRestored = rCount
			filesRemoved = rmCount
		}
	}

	// Delete messages and invalidated checkpoints atomically
	op := ">"
	if !keepTarget {
		op = ">="
	}
	tx, err := a.configStore.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	_, _ = tx.ExecContext(ctx, fmt.Sprintf(`
		DELETE FROM chat_turn_checkpoints
		WHERE session_id=? AND message_id IN (
			SELECT id FROM companion_messages WHERE session_id=? AND rowid %s ?
		)`, op), sessionID, sessionID, targetRowID)

	res, err := tx.ExecContext(ctx, fmt.Sprintf(`
		DELETE FROM companion_messages WHERE session_id=? AND rowid %s ?`, op),
		sessionID, targetRowID)
	if err != nil {
		return err
	}
	deletedCount, _ := res.RowsAffected()

	// Recompute session message_count & last_message_preview
	var remainingCount int
	_ = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM companion_messages WHERE session_id=?`, sessionID).Scan(&remainingCount)
	var lastPreview string
	_ = tx.QueryRowContext(ctx,
		`SELECT content FROM companion_messages WHERE session_id=? ORDER BY created_at DESC, rowid DESC LIMIT 1`,
		sessionID).Scan(&lastPreview)
	lastPreview = truncateRunes(strings.TrimSpace(lastPreview), 120)
	_, err = tx.ExecContext(ctx,
		`UPDATE companion_sessions SET message_count=?, last_message_preview=?, updated_at=? WHERE id=?`,
		remainingCount, lastPreview, mgmtNow(), sessionID)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}

	session, messages, err := a.configStore.getCompanionSession(sessionID)
	if err != nil {
		return err
	}
	restoredPrompt := ""
	if !keepTarget && targetRole == "user" {
		restoredPrompt = targetContent
	}
	mgmtWriteData(w, http.StatusOK, map[string]any{
		"ok":               true,
		"sessionId":        sessionID,
		"rewoundMessageId": targetMsgID,
		"deletedMessages":  deletedCount,
		"restoreFiles":     req.RestoreFiles,
		"filesRestored":    filesRestored,
		"filesRemoved":     filesRemoved,
		"restoredPrompt":   restoredPrompt,
		"session":          session,
		"messages":         messages,
	})
	return nil
}
