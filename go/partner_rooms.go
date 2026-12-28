package main

// Partner rooms: a group session upgraded to a room/space (like Muse).
// One room does one project: it has a local workspace directory
// (<dataDir>/partner-rooms/<id>/ with README.md + CONTEXT.md, task
// artifacts land there), a task board (partner_room_tasks), and an optional
// lead （主） — a member partner or "persona" (her).
//
// Routing inside a room:
//   - @副 (name or id) triggers only the named members, bypassing the lead.
//   - @主, or no @ at all, goes to the lead. A partner lead first returns a
//     structured plan (answer itself / discuss / delegate [{title,
//     assigneeId}]); nisoo creates board cards, runs the subs in parallel,
//     their reports land in the room stream, then the lead accepts and
//     summarizes. Unparseable plans degrade honestly: the lead's raw words
//     go into the stream plus her note that nothing was split.
//   - Lead = her: with a model channel she plans the same way; without
//     one she does not fake intelligence — explicit list items in the
//     user's message are rule-assigned round-robin and labelled as such,
//     anything else is discuss-only with an explanation.
//   - No lead and no @ keeps the original broadcast + her opinion.
//
// Workspace reads are list + single text file only, confined to the room
// directory (no traversal, no symlinks, extension/size limits). Task runs
// and lead rounds sediment into the growth ledger + relationship memory
// exactly like chat rounds.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const partnerRoomSchemaSQL = `
CREATE TABLE IF NOT EXISTS partner_room_tasks (
  id TEXT PRIMARY KEY,
  room_id TEXT NOT NULL REFERENCES partner_chat_sessions(id),
  title TEXT NOT NULL,
  assignee_id TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'todo' CHECK (status IN ('todo', 'doing', 'done', 'blocked')),
  detail TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_partner_room_tasks_room
  ON partner_room_tasks(room_id, created_at);
`

func ensurePartnerRoomSchema(db *sql.DB) error {
	if db == nil {
		return errors.New("configuration store is unavailable")
	}
	if isSchemaReady(db, "partner_rooms_v1") {
		return nil
	}
	if _, err := db.Exec(partnerRoomSchemaSQL); err != nil {
		return err
	}
	markSchemaReady(db, "partner_rooms_v1")
	return nil
}

type partnerRoomTask struct {
	ID         string `json:"id"`
	RoomID     string `json:"roomId"`
	Title      string `json:"title"`
	AssigneeID string `json:"assigneeId,omitempty"`
	Status     string `json:"status"` // todo | doing | done | blocked
	Detail     string `json:"detail,omitempty"`
	CreatedAt  string `json:"createdAt"`
	UpdatedAt  string `json:"updatedAt"`
}

var partnerRoomIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// partnerRoomWorkspacePath is deterministic from the session id, under the
// data directory (the DB file's directory).
func (a *AgentRuntime) partnerRoomWorkspacePath(sessionID string) string {
	base := ""
	if a.configStore != nil && strings.TrimSpace(a.configStore.dbPath) != "" &&
		a.configStore.dbPath != ":memory:" {
		base = filepath.Dir(a.configStore.dbPath)
	} else {
		base = filepath.Join(os.TempDir(), "nisoo-data")
	}
	return filepath.Join(base, "partner-rooms", sessionID)
}

func (a *AgentRuntime) ensurePartnerRoomWorkspace(session partnerChatSession, byID map[string]partnerConfig) error {
	if !partnerRoomIDPattern.MatchString(session.ID) {
		return coreInvalid("房间 id 不合法")
	}
	dir := a.partnerRoomWorkspacePath(session.ID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	names := make([]string, 0, len(session.MemberIDs))
	for _, id := range session.MemberIDs {
		if p, ok := byID[id]; ok {
			names = append(names, p.Name+" ("+id+")")
		} else {
			names = append(names, id)
		}
	}
	lead := session.LeadID
	if lead == "" {
		lead = "（未设主，消息广播全体）"
	}
	files := map[string]string{
		"README.md": "# " + session.Title + "\n\n这是 nisoo 伙伴房间的工作区：一个房间专做一个项目。\n" +
			"任务产物会写到这里（task-<id>.md），房间成员干完在房间流里汇报。\n",
		"CONTEXT.md": "# 房间上下文\n\n- 房间：" + session.Title + "（" + session.ID + "）\n" +
			"- 成员：" + strings.Join(names, "、") + "\n- 主：" + lead + "\n",
	}
	for name, content := range files {
		path := filepath.Join(dir, name)
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
				return err
			}
		}
	}
	return nil
}

func (a *AgentRuntime) loadPartnerRoom(ctx context.Context, id string) (partnerChatSession, error) {
	session, err := a.loadPartnerChatSession(ctx, id)
	if err != nil {
		return session, err
	}
	if !session.isRoom() {
		return session, coreInvalid("只有房间（group）有工作区/看板/主，direct 直达没有")
	}
	return session, nil
}

type partnerRoomFileInfo struct {
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	UpdatedAt string `json:"updatedAt"`
}

func (a *AgentRuntime) listPartnerRoomFiles(session partnerChatSession) ([]partnerRoomFileInfo, error) {
	dir := a.partnerRoomWorkspacePath(session.ID)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []partnerRoomFileInfo{}, nil
		}
		return nil, err
	}
	files := []partnerRoomFileInfo{}
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue // directories and symlinks are not listed
		}
		files = append(files, partnerRoomFileInfo{
			Name: entry.Name(), Size: info.Size(),
			UpdatedAt: info.ModTime().UTC().Format(time.RFC3339),
		})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })
	return files, nil
}

func (a *AgentRuntime) handlePartnerRoomWorkspaceList(w http.ResponseWriter, r *http.Request, id string) error {
	session, err := a.loadPartnerRoom(r.Context(), id)
	if err != nil {
		return err
	}
	byID, _, _ := partnerRegistryByID()
	if err := a.ensurePartnerRoomWorkspace(session, byID); err != nil {
		return err
	}
	files, err := a.listPartnerRoomFiles(session)
	if err != nil {
		return err
	}
	a.decoratePartnerChatSession(&session)
	mgmtWriteData(w, http.StatusOK, map[string]any{"chat": session, "files": files})
	return nil
}

var partnerRoomTextExtensions = map[string]bool{
	".md": true, ".txt": true, ".json": true, ".csv": true, ".log": true,
	".yaml": true, ".yml": true, ".toml": true, ".go": true, ".py": true,
	".js": true, ".ts": true, ".html": true, ".css": true, ".sh": true,
}

const partnerRoomFileMaxBytes = 256 << 10

func (a *AgentRuntime) handlePartnerRoomWorkspaceFile(w http.ResponseWriter, r *http.Request, id string) error {
	session, err := a.loadPartnerRoom(r.Context(), id)
	if err != nil {
		return err
	}
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	// Single file name only: no separators, no traversal, no absolute paths.
	if name == "" || name != filepath.Base(name) || strings.Contains(name, "/") ||
		strings.Contains(name, "\\") || name == "." || name == ".." {
		return coreInvalid("name 只能是工作区内的单个文件名")
	}
	if !partnerRoomTextExtensions[strings.ToLower(filepath.Ext(name))] {
		return coreInvalid("只支持读取文本文件（md/txt/json/csv/log/yaml/toml/代码等）")
	}
	dir := a.partnerRoomWorkspacePath(session.ID)
	path := filepath.Join(dir, name)
	if rel, err := filepath.Rel(dir, path); err != nil || strings.HasPrefix(rel, "..") {
		return coreInvalid("name 超出工作区范围")
	}
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &coreAPIError{status: http.StatusNotFound, code: "not_found", message: "工作区文件不存在"}
		}
		return err
	}
	if !info.Mode().IsRegular() {
		return coreInvalid("只能读取普通文本文件")
	}
	if info.Size() > partnerRoomFileMaxBytes {
		return coreInvalid(fmt.Sprintf("文件过大（上限 %d KB）", partnerRoomFileMaxBytes>>10))
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	mgmtWriteData(w, http.StatusOK, map[string]any{
		"name": name, "content": string(data), "size": info.Size(),
		"updatedAt": info.ModTime().UTC().Format(time.RFC3339),
	})
	return nil
}

// --- task board -------------------------------------------------------------

func scanPartnerRoomTask(row interface{ Scan(...any) error }) (partnerRoomTask, error) {
	var t partnerRoomTask
	err := row.Scan(&t.ID, &t.RoomID, &t.Title, &t.AssigneeID, &t.Status, &t.Detail, &t.CreatedAt, &t.UpdatedAt)
	return t, err
}

const partnerRoomTaskColumns = `id, room_id, title, assignee_id, status, detail, created_at, updated_at`

func (a *AgentRuntime) loadPartnerRoomTask(ctx context.Context, roomID, taskID string) (partnerRoomTask, error) {
	row := a.configStore.db.QueryRowContext(ctx,
		`SELECT `+partnerRoomTaskColumns+` FROM partner_room_tasks WHERE room_id = ? AND id = ?`, roomID, taskID)
	t, err := scanPartnerRoomTask(row)
	if errors.Is(err, sql.ErrNoRows) {
		return t, &coreAPIError{status: http.StatusNotFound, code: "not_found", message: "任务卡不存在"}
	}
	return t, err
}

func (a *AgentRuntime) createPartnerRoomTask(ctx context.Context, roomID, title, assigneeID, detail string) (partnerRoomTask, error) {
	id, err := randomID("ptask")
	if err != nil {
		return partnerRoomTask{}, err
	}
	now := mgmtNow()
	t := partnerRoomTask{
		ID: id, RoomID: roomID, Title: title, AssigneeID: assigneeID,
		Status: "todo", Detail: detail, CreatedAt: now, UpdatedAt: now,
	}
	partnerChatWriteMu.Lock()
	defer partnerChatWriteMu.Unlock()
	_, err = a.configStore.db.ExecContext(ctx,
		`INSERT INTO partner_room_tasks (id, room_id, title, assignee_id, status, detail, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		t.ID, t.RoomID, t.Title, t.AssigneeID, t.Status, t.Detail, t.CreatedAt, t.UpdatedAt)
	return t, err
}

func (a *AgentRuntime) setPartnerRoomTaskStatus(ctx context.Context, taskID, status string) {
	partnerChatWriteMu.Lock()
	defer partnerChatWriteMu.Unlock()
	_, _ = a.configStore.db.ExecContext(ctx,
		`UPDATE partner_room_tasks SET status = ?, updated_at = ? WHERE id = ?`,
		status, mgmtNow(), taskID)
}

func validatePartnerRoomAssignee(session partnerChatSession, assigneeID string) error {
	if assigneeID == "" {
		return nil
	}
	for _, id := range session.MemberIDs {
		if id == assigneeID {
			return nil
		}
	}
	return coreInvalid("assigneeId 必须是房间成员伙伴")
}

func (a *AgentRuntime) handlePartnerRoomTaskList(w http.ResponseWriter, r *http.Request, id string) error {
	if _, err := a.loadPartnerRoom(r.Context(), id); err != nil {
		return err
	}
	rows, err := a.configStore.db.QueryContext(r.Context(),
		`SELECT `+partnerRoomTaskColumns+` FROM partner_room_tasks WHERE room_id = ? ORDER BY created_at ASC, id ASC`, id)
	if err != nil {
		return err
	}
	defer rows.Close()
	tasks := []partnerRoomTask{}
	for rows.Next() {
		t, err := scanPartnerRoomTask(rows)
		if err != nil {
			return err
		}
		tasks = append(tasks, t)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	mgmtWriteData(w, http.StatusOK, map[string]any{"tasks": tasks})
	return nil
}

func (a *AgentRuntime) handlePartnerRoomTaskCreate(w http.ResponseWriter, r *http.Request, id string) error {
	session, err := a.loadPartnerRoom(r.Context(), id)
	if err != nil {
		return err
	}
	var body struct {
		Title      string `json:"title"`
		AssigneeID string `json:"assigneeId"`
		Detail     string `json:"detail"`
	}
	if _, err := decodeCoreObject(r, coreFieldSet("title", "assigneeId", "detail"), "partner room task", &body); err != nil {
		return err
	}
	title := truncateRunes(strings.TrimSpace(body.Title), 200)
	if title == "" {
		return coreInvalid("缺少 title")
	}
	assigneeID := strings.TrimSpace(body.AssigneeID)
	if err := validatePartnerRoomAssignee(session, assigneeID); err != nil {
		return err
	}
	task, err := a.createPartnerRoomTask(r.Context(), id, title, assigneeID,
		truncateRunes(strings.TrimSpace(body.Detail), 4000))
	if err != nil {
		return err
	}
	mgmtWriteData(w, http.StatusOK, map[string]any{"task": task})
	return nil
}

func (a *AgentRuntime) handlePartnerRoomTaskUpdate(w http.ResponseWriter, r *http.Request, id, taskID string) error {
	session, err := a.loadPartnerRoom(r.Context(), id)
	if err != nil {
		return err
	}
	var body struct {
		Status     *string `json:"status"`
		AssigneeID *string `json:"assigneeId"`
		Title      *string `json:"title"`
		Detail     *string `json:"detail"`
	}
	if _, err := decodeCoreObject(r, coreFieldSet("status", "assigneeId", "title", "detail"), "partner room task update", &body); err != nil {
		return err
	}
	unlock := partnerChatLock(id)
	defer unlock()
	task, err := a.loadPartnerRoomTask(r.Context(), id, taskID)
	if err != nil {
		return err
	}
	if body.Status != nil {
		switch *body.Status {
		case "todo", "doing", "done", "blocked":
			task.Status = *body.Status
		default:
			return coreInvalid("status 需为 todo|doing|done|blocked")
		}
	}
	if body.AssigneeID != nil {
		task.AssigneeID = strings.TrimSpace(*body.AssigneeID)
		if err := validatePartnerRoomAssignee(session, task.AssigneeID); err != nil {
			return err
		}
	}
	if body.Title != nil {
		task.Title = truncateRunes(strings.TrimSpace(*body.Title), 200)
		if task.Title == "" {
			return coreInvalid("title 不能为空")
		}
	}
	if body.Detail != nil {
		task.Detail = truncateRunes(strings.TrimSpace(*body.Detail), 4000)
	}
	task.UpdatedAt = mgmtNow()
	partnerChatWriteMu.Lock()
	_, err = a.configStore.db.ExecContext(r.Context(),
		`UPDATE partner_room_tasks SET title = ?, assignee_id = ?, status = ?, detail = ?, updated_at = ? WHERE id = ?`,
		task.Title, task.AssigneeID, task.Status, task.Detail, task.UpdatedAt, task.ID)
	partnerChatWriteMu.Unlock()
	if err != nil {
		return err
	}
	mgmtWriteData(w, http.StatusOK, map[string]any{"task": task})
	return nil
}

func (a *AgentRuntime) handlePartnerRoomLeadSet(w http.ResponseWriter, r *http.Request, id string) error {
	session, err := a.loadPartnerRoom(r.Context(), id)
	if err != nil {
		return err
	}
	var body struct {
		LeadID string `json:"leadId"`
	}
	if _, err := decodeCoreObject(r, coreFieldSet("leadId"), "partner room lead", &body); err != nil {
		return err
	}
	leadID := strings.TrimSpace(body.LeadID)
	if leadID != "" && leadID != "persona" {
		member := false
		for _, memberID := range session.MemberIDs {
			member = member || memberID == leadID
		}
		if !member {
			return coreInvalid("leadId 必须是房间成员或 persona（空字符串清除主）")
		}
	}
	unlock := partnerChatLock(id)
	defer unlock()
	// Changing the lead touches nothing else: context, board and workspace stay.
	if _, err := a.configStore.db.ExecContext(r.Context(),
		`UPDATE partner_chat_sessions SET lead_id = ?, updated_at = ? WHERE id = ?`,
		leadID, mgmtNow(), id); err != nil {
		return err
	}
	updated, err := a.loadPartnerChatSession(r.Context(), id)
	if err != nil {
		return err
	}
	a.decoratePartnerChatSession(&updated)
	mgmtWriteData(w, http.StatusOK, map[string]any{"chat": updated})
	return nil
}

// --- running a task ---------------------------------------------------------

var errPartnerRoomSecret = errors.New("partner room outbound secret")

// runPartnerRoomTask executes one card: doing → call assignee with room
// context + workspace file list → artifact file → done/blocked → report
// message in the room stream. A secret-scan hit returns errPartnerRoomSecret
// before any status change or outbound call; the caller decides whether that
// is a 400 (manual run) or a blocked card (lead delegation).
func (a *AgentRuntime) runPartnerRoomTask(ctx context.Context, session partnerChatSession, task partnerRoomTask, byID map[string]partnerConfig, personaName string, history []partnerChatMessage) (partnerRoomTask, memberOutcome, partnerChatMessage, error) {
	assignee, known := byID[task.AssigneeID]
	outcome := memberOutcome{partner: assignee, known: known}
	if !known {
		outcome.partner = partnerConfig{ID: task.AssigneeID, Name: task.AssigneeID}
		outcome.err = errors.New("assignee no longer in registry")
		a.setPartnerRoomTaskStatus(ctx, task.ID, "blocked")
		report, err := a.insertPartnerChatMessage(ctx, session.ID, "system",
			task.AssigneeID, task.AssigneeID,
			"【任务汇报】"+task.Title+"：负责人暂时联系不上，已标记 blocked，稍后再试。")
		task.Status = "blocked"
		return task, outcome, report, err
	}
	if err := a.ensurePartnerRoomWorkspace(session, byID); err != nil {
		return task, outcome, partnerChatMessage{}, err
	}
	files, _ := a.listPartnerRoomFiles(session)
	fileNames := make([]string, len(files))
	for i, f := range files {
		fileNames[i] = f.Name
	}
	brief := "任务：" + task.Title
	if strings.TrimSpace(task.Detail) != "" {
		brief += "\n详情：" + task.Detail
	}
	brief += "\n房间工作区文件：" + firstNonEmpty(strings.Join(fileNames, "、"), "（空）") +
		"\n请完成这件任务并汇报结果，结论先行。产物文本会存进房间工作区。"
	wire := partnerGroupWire(session, byID, personaName, assignee, history, brief)
	scanText := brief
	for _, m := range wire {
		scanText += "\n" + m.Content
	}
	if kind := scanPartnerBrief(scanText); kind != "" {
		return task, outcome, partnerChatMessage{}, fmt.Errorf("%w: %s", errPartnerRoomSecret, kind)
	}

	a.setPartnerRoomTaskStatus(ctx, task.ID, "doing")
	reply, usage, _, callErr := partnerChatMessages(ctx, assignee, wire, false)
	outcome.content = strings.TrimSpace(reply)
	outcome.usage = usage
	outcome.err = callErr

	artifactName := "task-" + task.ID + ".md"
	var artifact strings.Builder
	artifact.WriteString("# " + task.Title + "\n\n- 负责人：" + assignee.Name + " (" + assignee.ID + ")\n")
	var report partnerChatMessage
	var err error
	if callErr != nil || outcome.content == "" {
		if callErr != nil {
			log.Printf("partner room %s task %s: assignee %s unreachable: %s",
				session.ID, task.ID, assignee.ID, sanitizePartnerErrorForLog(callErr, assignee))
		}
		artifact.WriteString("- 状态：blocked（暂时联系不上）\n")
		a.setPartnerRoomTaskStatus(ctx, task.ID, "blocked")
		task.Status = "blocked"
		report, err = a.insertPartnerChatMessage(ctx, session.ID, "system",
			assignee.ID, assignee.Name,
			"【任务汇报】"+task.Title+"：暂时联系不上，已标记 blocked，稍后再试。")
	} else {
		artifact.WriteString("- 状态：done\n\n" + outcome.content + "\n")
		a.setPartnerRoomTaskStatus(ctx, task.ID, "done")
		task.Status = "done"
		report, err = a.insertPartnerChatMessage(ctx, session.ID, "partner",
			assignee.ID, assignee.Name,
			"【任务汇报】"+task.Title+"\n"+outcome.content)
	}
	if writeErr := os.WriteFile(filepath.Join(a.partnerRoomWorkspacePath(session.ID), artifactName),
		[]byte(artifact.String()), 0o644); writeErr != nil {
		log.Printf("partner room %s task %s: artifact write failed: %v", session.ID, task.ID, writeErr)
	}
	task.UpdatedAt = mgmtNow()
	return task, outcome, report, err
}

func (a *AgentRuntime) handlePartnerRoomTaskRun(w http.ResponseWriter, r *http.Request, id, taskID string) error {
	session, err := a.loadPartnerRoom(r.Context(), id)
	if err != nil {
		return err
	}
	// Body is optional; ignore an empty one, reject unknown fields if sent.
	if r.ContentLength > 0 {
		var body struct{}
		if _, err := decodeCoreObject(r, coreFieldSet(), "partner room task run", &body); err != nil {
			return err
		}
	}
	unlock := partnerChatLock(id)
	defer unlock()
	ctx := r.Context()
	task, err := a.loadPartnerRoomTask(ctx, id, taskID)
	if err != nil {
		return err
	}
	if task.AssigneeID == "" {
		return coreInvalid("任务卡还没有负责人，先指派 assigneeId 再 run")
	}
	byID, _, err := partnerRegistryByID()
	if err != nil {
		return coreInvalid(err.Error())
	}
	history, err := a.loadPartnerChatMessages(ctx, id, partnerChatHistoryLimit)
	if err != nil {
		return err
	}
	personaName := firstNonEmpty(session.personaID, "她")
	task, outcome, report, err := a.runPartnerRoomTask(ctx, session, task, byID, personaName, history)
	if errors.Is(err, errPartnerRoomSecret) {
		kind := strings.TrimPrefix(err.Error(), errPartnerRoomSecret.Error()+": ")
		return coreInvalid("任务疑似包含凭据（" + kind + "），已拒绝外发；请移除密钥/token/cookie 后重试")
	}
	if err != nil {
		return err
	}
	a.sedimentPartnerChatRound(ctx, session, session.personaID,
		task.Title, task.ID, []memberOutcome{outcome}, report.Content)
	updated, err := a.loadPartnerChatSession(ctx, id)
	if err != nil {
		return err
	}
	a.decoratePartnerChatSession(&updated)
	mgmtWriteData(w, http.StatusOK, map[string]any{
		"chat": updated, "task": task, "messages": []partnerChatMessage{report},
	})
	return nil
}

// --- @ mentions ---------------------------------------------------------------

// parsePartnerMentions finds @伙伴名 / @partnerId mentions (member order) and
// whether she was mentioned (@她 / @persona / @personaId). Only room members
// count; mentioning a non-member triggers nobody.
func parsePartnerMentions(content string, session partnerChatSession, byID map[string]partnerConfig, personaID, personaName string) ([]string, bool) {
	mentioned := []string{}
	for _, memberID := range session.MemberIDs {
		candidates := []string{memberID}
		if p, ok := byID[memberID]; ok && p.Name != "" {
			candidates = append(candidates, p.Name, strings.ReplaceAll(p.Name, " ", ""))
		}
		for _, candidate := range candidates {
			if partnerMentionPresent(content, candidate) {
				mentioned = append(mentioned, memberID)
				break
			}
		}
	}
	personaMentioned := false
	for _, candidate := range []string{"她", "persona", personaID, personaName} {
		if candidate != "" && partnerMentionPresent(content, candidate) {
			personaMentioned = true
			break
		}
	}
	return mentioned, personaMentioned
}

func partnerMentionPresent(content, candidate string) bool {
	needle := "@" + candidate
	for start := 0; ; {
		idx := strings.Index(content[start:], needle)
		if idx < 0 {
			return false
		}
		after := start + idx + len(needle)
		if after >= len(content) {
			return true
		}
		next, _ := utf8.DecodeRuneInString(content[after:])
		if !unicode.IsLetter(next) && !unicode.IsDigit(next) && next != '_' && next != '-' {
			return true
		}
		start += idx + len(needle)
	}
}

// handlePartnerPersonaOnlySend: @她 with no partner named — nobody is
// triggered; she answers herself (model channel when available, honest
// local note otherwise).
func (a *AgentRuntime) handlePartnerPersonaOnlySend(w http.ResponseWriter, r *http.Request, session partnerChatSession, personaID, personaName, content string) error {
	ctx := r.Context()
	if kind := scanPartnerBrief(content); kind != "" {
		return coreInvalid("消息疑似包含凭据（" + kind + "），已拒绝外发；请移除密钥/token/cookie 后重试")
	}
	userMsg, err := a.insertPartnerChatMessage(ctx, session.ID, "user", "user", "用户", content)
	if err != nil {
		return err
	}
	reply, replyUsage, replyModel, ok := a.personaModelCompleteWithUsage(ctx,
		"你是陪伴角色「"+personaName+"」，在伙伴房间里。用户这条只 @ 了你，没有点名伙伴。直接回应用户，简短自然；如果这事适合派给伙伴，提议 @ 谁或设个主。",
		content, 400)
	if !ok {
		reply = "（本地汇总，未接模型）我在。这一条没点名伙伴，我先记下了；要调度的话 @ 某位伙伴，或给房间设个主让我来分。"
	}
	msg, err := a.insertPartnerChatMessage(ctx, session.ID, "persona",
		firstNonEmpty(personaID, "erdai"), personaName, reply)
	if err != nil {
		return err
	}
	var outcomes []memberOutcome
	if replyUsage != nil {
		outcomes = []memberOutcome{personaUsageOutcome(personaName, replyUsage, replyModel)}
	}
	a.sedimentPartnerChatRound(ctx, session, personaID, content, userMsg.ID, outcomes, reply)
	return a.writePartnerChatRound(w, ctx, session.ID, []partnerChatMessage{userMsg, msg})
}

func (a *AgentRuntime) writePartnerChatRound(w http.ResponseWriter, ctx context.Context, sessionID string, round []partnerChatMessage) error {
	updated, err := a.loadPartnerChatSession(ctx, sessionID)
	if err != nil {
		return err
	}
	if len(round) > 0 {
		updated.LastMessage = truncateRunes(partnerChatFirstLine(round[len(round)-1].Content), 80)
	}
	a.decoratePartnerChatSession(&updated)
	mgmtWriteData(w, http.StatusOK, map[string]any{"chat": updated, "messages": round})
	return nil
}

// --- lead （主） ----------------------------------------------------------------

type partnerLeadPlanItem struct {
	Title      string `json:"title"`
	AssigneeID string `json:"assigneeId"`
	Detail     string `json:"detail,omitempty"`
}

type partnerLeadPlan struct {
	Action string                `json:"action"` // answer | discuss | delegate
	Reply  string                `json:"reply,omitempty"`
	Note   string                `json:"note,omitempty"`
	Plan   []partnerLeadPlanItem `json:"plan,omitempty"`
}

const partnerLeadProtocol = `只回复一个 JSON 对象，不要加任何解释或代码围栏，三选一：
{"action":"answer","reply":"你自己直接回答用户的话"}
{"action":"discuss","reply":"只讨论不调度时你说的话"}
{"action":"delegate","note":"一句话说明怎么分","plan":[{"title":"子任务标题","assigneeId":"副的id","detail":"给副的细节"}]}
delegate 时 assigneeId 只能是房间里的副（不能是你自己），plan 最多 8 件。`

// parsePartnerLeadPlan extracts the plan JSON from a lead reply. Anything
// unparseable or invalid returns ok=false so the caller can degrade
// honestly instead of inventing a split.
func parsePartnerLeadPlan(raw string, session partnerChatSession, leadID string) (partnerLeadPlan, bool) {
	text := strings.TrimSpace(raw)
	start := strings.Index(text, "{")
	end := strings.LastIndex(text, "}")
	if start < 0 || end <= start {
		return partnerLeadPlan{}, false
	}
	var plan partnerLeadPlan
	if json.Unmarshal([]byte(text[start:end+1]), &plan) != nil {
		return partnerLeadPlan{}, false
	}
	switch plan.Action {
	case "answer", "discuss":
		if strings.TrimSpace(plan.Reply) == "" {
			return partnerLeadPlan{}, false
		}
		return plan, true
	case "delegate":
		members := map[string]bool{}
		for _, id := range session.MemberIDs {
			members[id] = true
		}
		valid := []partnerLeadPlanItem{}
		for _, item := range plan.Plan {
			item.Title = truncateRunes(strings.TrimSpace(item.Title), 200)
			item.AssigneeID = strings.TrimSpace(item.AssigneeID)
			item.Detail = truncateRunes(strings.TrimSpace(item.Detail), 4000)
			if item.Title == "" || !members[item.AssigneeID] || item.AssigneeID == leadID {
				continue
			}
			valid = append(valid, item)
			if len(valid) >= partnerChatGroupMax {
				break
			}
		}
		if len(valid) == 0 {
			return partnerLeadPlan{}, false
		}
		plan.Plan = valid
		return plan, true
	default:
		return partnerLeadPlan{}, false
	}
}

func (a *AgentRuntime) handlePartnerRoomLeadSend(w http.ResponseWriter, r *http.Request, session partnerChatSession, byID map[string]partnerConfig, history []partnerChatMessage, personaID, personaName, content string) error {
	ctx := r.Context()
	// Fail-closed scan of everything that may leave this round, before
	// anything is persisted (same rule as broadcast).
	scanText := content
	for _, m := range history {
		scanText += "\n" + m.Content
	}
	if kind := scanPartnerBrief(scanText); kind != "" {
		return coreInvalid("消息疑似包含凭据（" + kind + "），已拒绝外发；请移除密钥/token/cookie 后重试")
	}
	if err := a.ensurePartnerRoomWorkspace(session, byID); err != nil {
		return err
	}
	userMsg, err := a.insertPartnerChatMessage(ctx, session.ID, "user", "user", "用户", content)
	if err != nil {
		return err
	}
	round := []partnerChatMessage{userMsg}

	if session.LeadID == "persona" {
		round, err = a.runPersonaLeadRound(ctx, session, byID, history, personaID, personaName, content, round)
	} else {
		round, err = a.runPartnerLeadRound(ctx, session, byID, history, personaID, personaName, content, round)
	}
	if err != nil {
		return err
	}
	return a.writePartnerChatRound(w, ctx, session.ID, round)
}

// delegatePlanItems creates the board cards, posts the plan into the stream,
// runs the subs in parallel (reports land as they finish), and returns the
// outcomes in plan order.
func (a *AgentRuntime) delegatePlanItems(ctx context.Context, session partnerChatSession, byID map[string]partnerConfig, personaName string, history []partnerChatMessage, planMessage partnerChatMessage, items []partnerLeadPlanItem, round []partnerChatMessage) ([]partnerChatMessage, []memberOutcome, error) {
	tasks := make([]partnerRoomTask, len(items))
	for i, item := range items {
		task, err := a.createPartnerRoomTask(ctx, session.ID, item.Title, item.AssigneeID, item.Detail)
		if err != nil {
			return round, nil, err
		}
		tasks[i] = task
	}
	round = append(round, planMessage)

	outcomes := make([]memberOutcome, len(tasks))
	reports := make([]partnerChatMessage, len(tasks))
	var wg sync.WaitGroup
	for i, task := range tasks {
		wg.Add(1)
		go func(i int, task partnerRoomTask) {
			defer wg.Done()
			_, outcome, report, err := a.runPartnerRoomTask(ctx, session, task, byID, personaName, history)
			if errors.Is(err, errPartnerRoomSecret) {
				a.setPartnerRoomTaskStatus(ctx, task.ID, "blocked")
				outcome.err = err
				report, _ = a.insertPartnerChatMessage(ctx, session.ID, "system",
					task.AssigneeID, outcome.partner.Name,
					"【任务汇报】"+task.Title+"：内容疑似包含凭据，已拒绝外发并标记 blocked。")
			}
			outcomes[i] = outcome
			reports[i] = report
		}(i, task)
	}
	wg.Wait()
	for _, report := range reports {
		if report.ID != "" {
			round = append(round, report)
		}
	}
	return round, outcomes, nil
}

func partnerLeadPlanMessageText(note string, items []partnerLeadPlanItem, byID map[string]partnerConfig) string {
	var b strings.Builder
	if strings.TrimSpace(note) != "" {
		b.WriteString(strings.TrimSpace(note) + "\n")
	}
	b.WriteString("拆分计划：")
	for _, item := range items {
		name := item.AssigneeID
		if p, ok := byID[item.AssigneeID]; ok {
			name = p.Name
		}
		b.WriteString("\n- " + item.Title + " → " + name)
	}
	return b.String()
}

func (a *AgentRuntime) runPartnerLeadRound(ctx context.Context, session partnerChatSession, byID map[string]partnerConfig, history []partnerChatMessage, personaID, personaName, content string, round []partnerChatMessage) ([]partnerChatMessage, error) {
	lead, known := byID[session.LeadID]
	userMsg := round[0]
	if !known {
		msg, err := a.insertPartnerChatMessage(ctx, session.ID, "system",
			session.LeadID, session.LeadID,
			"房间的主「"+session.LeadID+"」暂时联系不上，这条先记下了；可以换个主或 @ 某位伙伴。")
		if err != nil {
			return round, err
		}
		round = append(round, msg)
		a.sedimentPartnerChatRound(ctx, session, personaID, content, userMsg.ID, nil, msg.Content)
		return round, nil
	}

	// Ask the lead to understand intent and return a structured plan.
	wire := partnerGroupWire(session, byID, personaName, lead, history, content)
	subs := []string{}
	for _, id := range session.MemberIDs {
		if id != lead.ID {
			name := id
			if p, ok := byID[id]; ok {
				name = p.Name
			}
			subs = append(subs, name+" (id: "+id+")")
		}
	}
	wire[0].Content += "\n你是这个房间的主（lead），负责理解用户意图、拆分任务、调度副 agent，也可以决定不调度自己答。" +
		"房间里的副：" + firstNonEmpty(strings.Join(subs, "、"), "（没有副）") + "。\n" + partnerLeadProtocol
	rawReply, leadUsage, _, callErr := partnerChatMessages(ctx, lead, wire, false)
	if callErr != nil || strings.TrimSpace(rawReply) == "" {
		if callErr != nil {
			log.Printf("partner room %s: lead %s unreachable: %s",
				session.ID, lead.ID, sanitizePartnerErrorForLog(callErr, lead))
		}
		msg, err := a.insertPartnerChatMessage(ctx, session.ID, "system",
			lead.ID, lead.Name,
			"房间的主「"+lead.Name+"」暂时联系不上，这条先记下了；可以换个主或 @ 某位伙伴。")
		if err != nil {
			return round, err
		}
		round = append(round, msg)
		a.sedimentPartnerChatRound(ctx, session, personaID, content, userMsg.ID,
			[]memberOutcome{{partner: lead, known: true, err: callErr}}, msg.Content)
		return round, nil
	}

	plan, ok := parsePartnerLeadPlan(rawReply, session, lead.ID)
	if !ok {
		// Honest degrade: lead's raw words into the stream, her note that
		// nothing was split. No invented plan, no cards.
		leadMsg, err := a.insertPartnerChatMessage(ctx, session.ID, "partner",
			lead.ID, lead.Name, strings.TrimSpace(rawReply))
		if err != nil {
			return round, err
		}
		round = append(round, leadMsg)
		note := "（本地汇总，未接模型）主的回复没按拆分格式来，我先原样放进房间了，这轮未拆分调度。"
		noteMsg, err := a.insertPartnerChatMessage(ctx, session.ID, "persona",
			firstNonEmpty(personaID, "erdai"), personaName, note)
		if err != nil {
			return round, err
		}
		round = append(round, noteMsg)
		a.sedimentPartnerChatRound(ctx, session, personaID, content, userMsg.ID,
			[]memberOutcome{{partner: lead, known: true, content: strings.TrimSpace(rawReply), usage: leadUsage}}, note)
		return round, nil
	}

	if plan.Action == "answer" || plan.Action == "discuss" {
		leadMsg, err := a.insertPartnerChatMessage(ctx, session.ID, "partner",
			lead.ID, lead.Name, strings.TrimSpace(plan.Reply))
		if err != nil {
			return round, err
		}
		round = append(round, leadMsg)
		opinion, opinionUsage, opinionModel := a.partnerGroupPersonaOpinionWithUsage(ctx, personaName, content,
			[]memberOutcome{{partner: lead, known: true, content: strings.TrimSpace(plan.Reply)}})
		opinionMsg, err := a.insertPartnerChatMessage(ctx, session.ID, "persona",
			firstNonEmpty(personaID, "erdai"), personaName, opinion)
		if err != nil {
			return round, err
		}
		round = append(round, opinionMsg)
		sedimentOutcomes := []memberOutcome{{partner: lead, known: true, content: strings.TrimSpace(plan.Reply), usage: leadUsage}}
		if opinionUsage != nil {
			sedimentOutcomes = append(sedimentOutcomes, personaUsageOutcome(personaName, opinionUsage, opinionModel))
		}
		a.sedimentPartnerChatRound(ctx, session, personaID, content, userMsg.ID, sedimentOutcomes, opinion)
		return round, nil
	}

	// Delegate: plan into the stream, cards on the board, subs in parallel.
	planMsg, err := a.insertPartnerChatMessage(ctx, session.ID, "partner",
		lead.ID, lead.Name, partnerLeadPlanMessageText(plan.Note, plan.Plan, byID))
	if err != nil {
		return round, err
	}
	round, outcomes, err := a.delegatePlanItems(ctx, session, byID, personaName, history, planMsg, plan.Plan, round)
	if err != nil {
		return round, err
	}

	// Lead acceptance summary over the subs' reports; template if the lead
	// cannot be reached again, labelled as not lead-accepted.
	summary, summaryUsage := a.partnerLeadAcceptanceSummary(ctx, session, byID, personaName, history, lead, content, outcomes)
	summaryMsg, err := a.insertPartnerChatMessage(ctx, session.ID, "partner",
		lead.ID, lead.Name, summary)
	if err != nil {
		return round, err
	}
	round = append(round, summaryMsg)

	opinion, opinionUsage, opinionModel := a.partnerGroupPersonaOpinionWithUsage(ctx, personaName, content, outcomes)
	opinionMsg, err := a.insertPartnerChatMessage(ctx, session.ID, "persona",
		firstNonEmpty(personaID, "erdai"), personaName, opinion)
	if err != nil {
		return round, err
	}
	round = append(round, opinionMsg)
	// Lead plan + acceptance calls and her opinion land in the same ledger
	// row as the subs' usage (appended last so conclusion stays the subs').
	sedimentOutcomes := append([]memberOutcome{}, outcomes...)
	sedimentOutcomes = append(sedimentOutcomes,
		memberOutcome{partner: lead, known: true, usage: leadUsage},
		memberOutcome{partner: lead, known: true, usage: summaryUsage})
	if opinionUsage != nil {
		sedimentOutcomes = append(sedimentOutcomes, personaUsageOutcome(personaName, opinionUsage, opinionModel))
	}
	a.sedimentPartnerChatRound(ctx, session, personaID, content, userMsg.ID, sedimentOutcomes,
		summary+"\n"+opinion)
	return round, nil
}

func (a *AgentRuntime) partnerLeadAcceptanceSummary(ctx context.Context, session partnerChatSession, byID map[string]partnerConfig, personaName string, history []partnerChatMessage, lead partnerConfig, content string, outcomes []memberOutcome) (string, map[string]any) {
	var reports strings.Builder
	for _, outcome := range outcomes {
		if outcome.err != nil || outcome.content == "" {
			reports.WriteString("\n- " + outcome.partner.Name + "：暂时联系不上（blocked）")
			continue
		}
		reports.WriteString("\n- " + outcome.partner.Name + "：" + truncateRunes(outcome.content, 800))
	}
	brief := "你是房间的主，副 agent 们已经汇报完毕。用户原话：" + truncateRunes(content, 500) +
		"\n副的汇报：" + reports.String() +
		"\n请做验收汇总：谁完成了什么、结论是什么、还有什么没解决。直接说，不要 JSON。"
	wire := partnerGroupWire(session, byID, personaName, lead, history, brief)
	scanText := brief
	for _, m := range wire {
		scanText += "\n" + m.Content
	}
	if scanPartnerBrief(scanText) == "" {
		if reply, usage, _, err := partnerChatMessages(ctx, lead, wire, false); err == nil &&
			strings.TrimSpace(reply) != "" {
			return strings.TrimSpace(reply), usage
		} else if err != nil {
			log.Printf("partner room %s: lead summary failed: %s",
				session.ID, sanitizePartnerErrorForLog(err, lead))
		}
	}
	var b strings.Builder
	b.WriteString("（本地汇总，主未验收）副的汇报齐了：")
	for _, outcome := range outcomes {
		if outcome.err != nil || outcome.content == "" {
			b.WriteString("\n- " + outcome.partner.Name + "：暂时联系不上（blocked）")
			continue
		}
		b.WriteString("\n- " + outcome.partner.Name + "：" + truncateRunes(partnerChatFirstLine(outcome.content), 160))
	}
	return b.String(), nil
}

// runPersonaLeadRound: she is the lead. Model channel → she plans with the
// same JSON protocol. No channel → no fake intelligence: explicit list
// items are rule-assigned round-robin (labelled), anything else is
// discuss-only with an explanation.
func (a *AgentRuntime) runPersonaLeadRound(ctx context.Context, session partnerChatSession, byID map[string]partnerConfig, history []partnerChatMessage, personaID, personaName, content string, round []partnerChatMessage) ([]partnerChatMessage, error) {
	userMsg := round[0]
	personaAuthorID := firstNonEmpty(personaID, "erdai")

	subs := []string{}
	for _, id := range session.MemberIDs {
		name := id
		if p, ok := byID[id]; ok {
			name = p.Name
		}
		subs = append(subs, name+" (id: "+id+")")
	}
	rawPlan, planUsage, planModel, modelOK := a.personaModelCompleteWithUsage(ctx,
		"你是陪伴角色「"+personaName+"」，是这个伙伴房间的主，负责理解用户意图、拆分任务、调度副 agent，也可以决定不调度自己答。房间里的副："+
			strings.Join(subs, "、")+"。\n"+partnerLeadProtocol,
		"用户在房间里说："+content, 800)
	if modelOK {
		if plan, ok := parsePartnerLeadPlan(rawPlan, session, "persona"); ok {
			if plan.Action == "answer" || plan.Action == "discuss" {
				msg, err := a.insertPartnerChatMessage(ctx, session.ID, "persona",
					personaAuthorID, personaName, strings.TrimSpace(plan.Reply))
				if err != nil {
					return round, err
				}
				round = append(round, msg)
				var outcomes []memberOutcome
				if planUsage != nil {
					outcomes = []memberOutcome{personaUsageOutcome(personaName, planUsage, planModel)}
				}
				a.sedimentPartnerChatRound(ctx, session, personaID, content, userMsg.ID, outcomes, plan.Reply)
				return round, nil
			}
			planMsg, err := a.insertPartnerChatMessage(ctx, session.ID, "persona",
				personaAuthorID, personaName, partnerLeadPlanMessageText(plan.Note, plan.Plan, byID))
			if err != nil {
				return round, err
			}
			round, outcomes, err := a.delegatePlanItems(ctx, session, byID, personaName, history, planMsg, plan.Plan, round)
			if err != nil {
				return round, err
			}
			summary, summaryUsage, summaryModel := a.personaLeadSummaryWithUsage(ctx, personaName, content, outcomes)
			summaryMsg, err := a.insertPartnerChatMessage(ctx, session.ID, "persona",
				personaAuthorID, personaName, summary)
			if err != nil {
				return round, err
			}
			round = append(round, summaryMsg)
			sedimentOutcomes := append([]memberOutcome{}, outcomes...)
			if planUsage != nil {
				sedimentOutcomes = append(sedimentOutcomes, personaUsageOutcome(personaName, planUsage, planModel))
			}
			if summaryUsage != nil {
				sedimentOutcomes = append(sedimentOutcomes, personaUsageOutcome(personaName, summaryUsage, summaryModel))
			}
			a.sedimentPartnerChatRound(ctx, session, personaID, content, userMsg.ID, sedimentOutcomes, summary)
			return round, nil
		}
		// Model answered but not in plan format: raw words + honest note.
		msg, err := a.insertPartnerChatMessage(ctx, session.ID, "persona",
			personaAuthorID, personaName, strings.TrimSpace(rawPlan))
		if err != nil {
			return round, err
		}
		round = append(round, msg)
		note := "（本地汇总）我刚才没按拆分格式来，这轮未拆分调度；把要做的事按条列出来我再分。"
		noteMsg, err := a.insertPartnerChatMessage(ctx, session.ID, "persona",
			personaAuthorID, personaName, note)
		if err != nil {
			return round, err
		}
		round = append(round, noteMsg)
		var outcomes []memberOutcome
		if planUsage != nil {
			outcomes = []memberOutcome{personaUsageOutcome(personaName, planUsage, planModel)}
		}
		a.sedimentPartnerChatRound(ctx, session, personaID, content, userMsg.ID, outcomes, note)
		return round, nil
	}

	// No model channel: rule assignment only for explicit list items.
	items := splitPartnerRuleItems(content)
	if len(items) >= 2 && len(session.MemberIDs) > 0 {
		planItems := make([]partnerLeadPlanItem, 0, len(items))
		for i, item := range items {
			planItems = append(planItems, partnerLeadPlanItem{
				Title:      truncateRunes(item, 200),
				AssigneeID: session.MemberIDs[i%len(session.MemberIDs)],
				Detail:     "用户原话：" + truncateRunes(content, 500),
			})
		}
		planMsg, err := a.insertPartnerChatMessage(ctx, session.ID, "persona",
			personaAuthorID, personaName,
			partnerLeadPlanMessageText("（本地规则分配，未接模型）我按你列的条目轮流分给伙伴：", planItems, byID))
		if err != nil {
			return round, err
		}
		round, outcomes, err := a.delegatePlanItems(ctx, session, byID, personaName, history, planMsg, planItems, round)
		if err != nil {
			return round, err
		}
		summary, summaryUsage, summaryModel := a.personaLeadSummaryWithUsage(ctx, personaName, content, outcomes)
		summaryMsg, err := a.insertPartnerChatMessage(ctx, session.ID, "persona",
			personaAuthorID, personaName, summary)
		if err != nil {
			return round, err
		}
		round = append(round, summaryMsg)
		sedimentOutcomes := append([]memberOutcome{}, outcomes...)
		if summaryUsage != nil {
			sedimentOutcomes = append(sedimentOutcomes, personaUsageOutcome(personaName, summaryUsage, summaryModel))
		}
		a.sedimentPartnerChatRound(ctx, session, personaID, content, userMsg.ID, sedimentOutcomes, summary)
		return round, nil
	}

	reply := "（未接模型）我是这个房间的主，但现在没有模型通道，我没法可靠拆分这条。这一轮先只讨论不调度：" +
		"你可以把要做的事按条列出来（分号或换行分隔），我按规则分给伙伴；或 @ 某位伙伴直接让他做；或给房间换个伙伴当主。"
	msg, err := a.insertPartnerChatMessage(ctx, session.ID, "persona",
		personaAuthorID, personaName, reply)
	if err != nil {
		return round, err
	}
	round = append(round, msg)
	a.sedimentPartnerChatRound(ctx, session, personaID, content, userMsg.ID, nil, reply)
	return round, nil
}

func (a *AgentRuntime) personaLeadSummaryWithUsage(ctx context.Context, personaName, content string, outcomes []memberOutcome) (string, map[string]any, string) {
	if opinion, usage, model, ok := a.partnerGroupModelOpinion(ctx, personaName, content, outcomes); ok {
		return opinion, usage, model
	}
	var b strings.Builder
	b.WriteString("（本地汇总，未接模型）这轮汇报齐了：")
	for _, outcome := range outcomes {
		if outcome.err != nil || outcome.content == "" {
			b.WriteString("\n- " + outcome.partner.Name + "：暂时联系不上（blocked）")
			continue
		}
		b.WriteString("\n- " + outcome.partner.Name + "：" + truncateRunes(partnerChatFirstLine(outcome.content), 160))
	}
	return b.String(), nil, ""
}

var partnerRuleItemPrefix = regexp.MustCompile(`^\s*(?:[-*•]|\d+\s*[.、)）])\s*`)

// splitPartnerRuleItems splits an explicit list (newlines / semicolons /
// numbered items). A single sentence stays one item — no fake splitting.
func splitPartnerRuleItems(content string) []string {
	text := strings.TrimSpace(content)
	// Drop a leading @她/@persona mention so it does not become an item.
	for _, mention := range []string{"@她", "@persona"} {
		text = strings.TrimSpace(strings.TrimPrefix(text, mention))
	}
	parts := strings.FieldsFunc(text, func(r rune) bool {
		return r == '\n' || r == '；' || r == ';'
	})
	items := []string{}
	for _, part := range parts {
		item := strings.TrimSpace(partnerRuleItemPrefix.ReplaceAllString(part, ""))
		item = strings.Trim(item, "。 ")
		if len([]rune(item)) >= 2 {
			items = append(items, item)
		}
		if len(items) >= partnerChatGroupMax {
			break
		}
	}
	return items
}
