package main

// Partner chats: the two ways the user talks to partner Bots besides dispatch.
//
//   - direct: one partner, one continuing conversation. No dispatch brief
//     wrapping — the raw multi-turn history goes to that partner as-is, so
//     context carries across visits. Creating a direct chat for a partner
//     that already has one returns the existing session.
//   - group: several partners in one room. The user speaks once, every
//     member is called in parallel with the labelled group transcript (who
//     is in the room, who said what), each reply lands under its own name,
//     and she (the companion persona) adds one opinion message — via the
//     companion model channel when one is configured, otherwise an honest
//     local template summary that only quotes first lines.
//
// Sessions and messages persist in local SQLite (partner_chat_sessions /
// partner_chat_messages), so refresh and restart keep the conversation.
// Every completed round auto-sediments without user confirmation: one
// growth-ledger row (swarm_delegations, state=completed) and one
// relationship memory (category=partner_chat). Distillation/decay of those
// memories is a later step; see docs/PARTNER-DISPATCH.md.
//
// Safety is unchanged from dispatch: admin-token auth (GETs are sensitive
// reads), a partner credential can never pose as the user, outbound context
// is secret-scanned fail-closed before anything leaves, and partner traffic
// rides the hardened partnerRequest channel (baseUrl policy, no cross-host
// redirect). A failed member becomes a system message saying it is
// temporarily unreachable; raw upstream errors (which can carry URLs) go to
// the server log only, never into message content.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
)

const partnersChatsPath = "/api/v1/partners/chats"

const (
	partnerChatHistoryLimit   = 40    // messages of context sent outbound
	partnerChatContextRunes   = 24000 // total outbound context budget (runes)
	partnerChatMessageRunes   = 20000 // max user message length (runes)
	partnerChatGroupMax       = 8
	partnerChatPersonaTimeout = 25 * time.Second
)

const partnerChatSchemaSQL = `
CREATE TABLE IF NOT EXISTS partner_chat_sessions (
  id TEXT PRIMARY KEY,
  kind TEXT NOT NULL CHECK (kind IN ('direct', 'group')),
  partner_id TEXT NOT NULL DEFAULT '',
  title TEXT NOT NULL DEFAULT '',
  member_ids_json TEXT NOT NULL DEFAULT '[]',
  persona_id TEXT NOT NULL DEFAULT '',
  lead_id TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_partner_chat_direct_partner
  ON partner_chat_sessions(partner_id) WHERE kind = 'direct';
CREATE INDEX IF NOT EXISTS idx_partner_chat_sessions_updated
  ON partner_chat_sessions(updated_at DESC);
CREATE TABLE IF NOT EXISTS partner_chat_messages (
  seq INTEGER PRIMARY KEY AUTOINCREMENT,
  id TEXT NOT NULL UNIQUE,
  session_id TEXT NOT NULL REFERENCES partner_chat_sessions(id),
  role TEXT NOT NULL CHECK (role IN ('user', 'partner', 'persona', 'system')),
  author_id TEXT NOT NULL DEFAULT '',
  author_name TEXT NOT NULL DEFAULT '',
  content TEXT NOT NULL,
  created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_partner_chat_messages_session
  ON partner_chat_messages(session_id, seq);
`

func ensurePartnerChatSchema(db *sql.DB) error {
	if db == nil {
		return errors.New("configuration store is unavailable")
	}
	if !isSchemaReady(db, "partner_chats_v1") {
		if _, err := db.Exec(partnerChatSchemaSQL); err != nil {
			return err
		}
		markSchemaReady(db, "partner_chats_v1")
	}
	// Rooms added lead_id after the first cut; migrate older local DBs.
	if err := ensureRuntimeColumn(db, "partner_chat_sessions", "lead_id", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	return ensurePartnerRoomSchema(db)
}

// partnerRoomInfo marks a group session as a room: one room per project,
// with its own local workspace directory and task board (partner_rooms.go).
type partnerRoomInfo struct {
	WorkspacePath string `json:"workspacePath,omitempty"`
}

type partnerChatSession struct {
	ID          string           `json:"id"`
	Kind        string           `json:"kind"` // direct | group (group = room; "room" accepted on create)
	Title       string           `json:"title"`
	PartnerID   string           `json:"partnerId,omitempty"`
	MemberIDs   []string         `json:"memberIds"`
	LeadID      string           `json:"leadId,omitempty"` // member partner id or "persona"; empty = no lead
	Room        *partnerRoomInfo `json:"room,omitempty"`
	CreatedAt   string           `json:"createdAt"`
	UpdatedAt   string           `json:"updatedAt"`
	LastMessage string           `json:"lastMessage,omitempty"` // first line of the latest message, truncated

	personaID string // stored persona, not part of the wire contract
}

func (s partnerChatSession) isRoom() bool { return s.Kind == "group" }

type partnerChatMessage struct {
	ID         string `json:"id"`
	SessionID  string `json:"sessionId"`
	Role       string `json:"role"` // user | partner | persona | system
	AuthorID   string `json:"authorId"`
	AuthorName string `json:"authorName"`
	Content    string `json:"content"`
	CreatedAt  string `json:"createdAt"`
}

// One in-flight round per session: concurrent sends to the same room would
// otherwise interleave history assembly and replies.
var partnerChatSessionLocks sync.Map // sessionID -> *sync.Mutex

func partnerChatLock(sessionID string) func() {
	mu, _ := partnerChatSessionLocks.LoadOrStore(sessionID, &sync.Mutex{})
	lock := mu.(*sync.Mutex)
	lock.Lock()
	return lock.Unlock
}

// Direct-session creation is check-then-insert; serialize it in-process and
// keep the partial unique index as the durable backstop.
var partnerChatCreateMu sync.Mutex

func (a *AgentRuntime) handlePartnerChats(w http.ResponseWriter, r *http.Request, path string) error {
	w.Header().Set("Cache-Control", "no-store")
	if a.configStore == nil || a.configStore.db == nil {
		return errors.New("configuration store is unavailable")
	}
	if err := ensurePartnerChatSchema(a.configStore.db); err != nil {
		return err
	}
	if path == partnersChatsPath {
		switch r.Method {
		case http.MethodGet:
			return a.handlePartnerChatList(w, r)
		case http.MethodPost:
			if err := a.rejectPartnerCredential(r); err != nil {
				return err
			}
			return a.handlePartnerChatCreate(w, r)
		default:
			return mgmtMethodNotAllowed()
		}
	}
	rest := strings.TrimPrefix(path, partnersChatsPath+"/")
	segments := strings.Split(rest, "/")
	id, err := parseCorePathID(segments[0])
	if err != nil {
		return mgmtNotFound("route")
	}
	if len(segments) == 1 {
		if r.Method != http.MethodGet {
			return mgmtMethodNotAllowed()
		}
		return a.handlePartnerChatDetail(w, r, id)
	}
	// Every mutating sub-route gets the partner-credential second line.
	if r.Method != http.MethodGet {
		if err := a.rejectPartnerCredential(r); err != nil {
			return err
		}
	}
	switch {
	case len(segments) == 2 && segments[1] == "messages":
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		return a.handlePartnerChatSend(w, r, id)
	case len(segments) == 2 && segments[1] == "workspace":
		if r.Method != http.MethodGet {
			return mgmtMethodNotAllowed()
		}
		return a.handlePartnerRoomWorkspaceList(w, r, id)
	case len(segments) == 3 && segments[1] == "workspace" && segments[2] == "file":
		if r.Method != http.MethodGet {
			return mgmtMethodNotAllowed()
		}
		return a.handlePartnerRoomWorkspaceFile(w, r, id)
	case len(segments) == 2 && segments[1] == "tasks":
		switch r.Method {
		case http.MethodGet:
			return a.handlePartnerRoomTaskList(w, r, id)
		case http.MethodPost:
			return a.handlePartnerRoomTaskCreate(w, r, id)
		default:
			return mgmtMethodNotAllowed()
		}
	case len(segments) == 3 && segments[1] == "tasks":
		taskID, err := parseCorePathID(segments[2])
		if err != nil {
			return mgmtNotFound("route")
		}
		if r.Method != http.MethodPatch && r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		return a.handlePartnerRoomTaskUpdate(w, r, id, taskID)
	case len(segments) == 4 && segments[1] == "tasks" && segments[3] == "run":
		taskID, err := parseCorePathID(segments[2])
		if err != nil {
			return mgmtNotFound("route")
		}
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		return a.handlePartnerRoomTaskRun(w, r, id, taskID)
	case len(segments) == 2 && segments[1] == "lead":
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		return a.handlePartnerRoomLeadSet(w, r, id)
	default:
		return mgmtNotFound("route")
	}
}

// decoratePartnerChatSession fills wire-only fields (room workspace path).
func (a *AgentRuntime) decoratePartnerChatSession(s *partnerChatSession) {
	if s.isRoom() {
		s.Room = &partnerRoomInfo{WorkspacePath: a.partnerRoomWorkspacePath(s.ID)}
	}
}

// rejectPartnerCredential mirrors the decide gate: a partner's own API key
// is for outbound calls only and can never pose as the user. (Upstream
// management auth already requires the admin token for POSTs; this is the
// explicit second line, same as decide.)
func (a *AgentRuntime) rejectPartnerCredential(r *http.Request) error {
	if partnerCredentialPresented(r) && !tokenMatches(r.Header.Get(adminTokenHeader), a.adminToken) {
		return &coreAPIError{status: http.StatusForbidden, code: "partner_cannot_chat", message: "伙伴凭证不能冒充用户发消息"}
	}
	return nil
}

func partnerRegistryByID() (map[string]partnerConfig, []partnerConfig, error) {
	partners, err := partnerLoadRegistry()
	if err != nil {
		return nil, nil, err
	}
	byID := make(map[string]partnerConfig, len(partners))
	for _, p := range partners {
		byID[p.ID] = p
	}
	return byID, partners, nil
}

func scanPartnerChatSession(row interface{ Scan(...any) error }) (partnerChatSession, error) {
	var s partnerChatSession
	var membersJSON string
	err := row.Scan(&s.ID, &s.Kind, &s.PartnerID, &s.Title, &membersJSON, &s.personaID, &s.LeadID, &s.CreatedAt, &s.UpdatedAt)
	if err != nil {
		return s, err
	}
	s.MemberIDs = []string{}
	_ = json.Unmarshal([]byte(membersJSON), &s.MemberIDs)
	if s.MemberIDs == nil {
		s.MemberIDs = []string{}
	}
	if s.Kind == "direct" && len(s.MemberIDs) == 0 && s.PartnerID != "" {
		s.MemberIDs = []string{s.PartnerID}
	}
	return s, nil
}

const partnerChatSessionColumns = `id, kind, partner_id, title, member_ids_json, persona_id, lead_id, created_at, updated_at`

func (a *AgentRuntime) loadPartnerChatSession(ctx context.Context, id string) (partnerChatSession, error) {
	row := a.configStore.db.QueryRowContext(ctx,
		`SELECT `+partnerChatSessionColumns+` FROM partner_chat_sessions WHERE id = ?`, id)
	s, err := scanPartnerChatSession(row)
	if errors.Is(err, sql.ErrNoRows) {
		return s, &coreAPIError{status: http.StatusNotFound, code: "not_found", message: "会话不存在"}
	}
	return s, err
}

func (a *AgentRuntime) loadPartnerChatMessages(ctx context.Context, sessionID string, limit int) ([]partnerChatMessage, error) {
	query := `SELECT id, session_id, role, author_id, author_name, content, created_at
		FROM partner_chat_messages WHERE session_id = ? ORDER BY seq ASC`
	args := []any{sessionID}
	if limit > 0 {
		// Most recent `limit`, still chronological.
		query = `SELECT id, session_id, role, author_id, author_name, content, created_at FROM (
			SELECT seq, id, session_id, role, author_id, author_name, content, created_at
			FROM partner_chat_messages WHERE session_id = ? ORDER BY seq DESC LIMIT ?
		) ORDER BY seq ASC`
		args = append(args, limit)
	}
	rows, err := a.configStore.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	messages := []partnerChatMessage{}
	for rows.Next() {
		var m partnerChatMessage
		if err := rows.Scan(&m.ID, &m.SessionID, &m.Role, &m.AuthorID, &m.AuthorName, &m.Content, &m.CreatedAt); err != nil {
			return nil, err
		}
		messages = append(messages, m)
	}
	return messages, rows.Err()
}

// Serializes chat-message writes: room task reports land from parallel
// goroutines and must not collide on SQLite locking.
var partnerChatWriteMu sync.Mutex

func (a *AgentRuntime) insertPartnerChatMessage(ctx context.Context, sessionID, role, authorID, authorName, content string) (partnerChatMessage, error) {
	partnerChatWriteMu.Lock()
	defer partnerChatWriteMu.Unlock()
	id, err := randomID("pmsg")
	if err != nil {
		return partnerChatMessage{}, err
	}
	now := mgmtNow()
	m := partnerChatMessage{
		ID: id, SessionID: sessionID, Role: role,
		AuthorID: authorID, AuthorName: authorName, Content: content, CreatedAt: now,
	}
	if _, err := a.configStore.db.ExecContext(ctx,
		`INSERT INTO partner_chat_messages (id, session_id, role, author_id, author_name, content, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		m.ID, m.SessionID, m.Role, m.AuthorID, m.AuthorName, m.Content, m.CreatedAt); err != nil {
		return partnerChatMessage{}, err
	}
	_, _ = a.configStore.db.ExecContext(ctx,
		`UPDATE partner_chat_sessions SET updated_at = ? WHERE id = ?`, now, sessionID)
	return m, nil
}

func (a *AgentRuntime) handlePartnerChatList(w http.ResponseWriter, r *http.Request) error {
	rows, err := a.configStore.db.QueryContext(r.Context(),
		`SELECT `+partnerChatSessionColumns+`,
			COALESCE((SELECT content FROM partner_chat_messages m
				WHERE m.session_id = partner_chat_sessions.id ORDER BY m.seq DESC LIMIT 1), '')
		 FROM partner_chat_sessions ORDER BY updated_at DESC, created_at DESC LIMIT 200`)
	if err != nil {
		return err
	}
	defer rows.Close()
	chats := []partnerChatSession{}
	for rows.Next() {
		var s partnerChatSession
		var membersJSON, last string
		if err := rows.Scan(&s.ID, &s.Kind, &s.PartnerID, &s.Title, &membersJSON, &s.personaID, &s.LeadID, &s.CreatedAt, &s.UpdatedAt, &last); err != nil {
			return err
		}
		s.MemberIDs = []string{}
		_ = json.Unmarshal([]byte(membersJSON), &s.MemberIDs)
		if s.MemberIDs == nil {
			s.MemberIDs = []string{}
		}
		if s.Kind == "direct" && len(s.MemberIDs) == 0 && s.PartnerID != "" {
			s.MemberIDs = []string{s.PartnerID}
		}
		if last != "" {
			s.LastMessage = truncateRunes(partnerChatFirstLine(last), 80)
		}
		a.decoratePartnerChatSession(&s)
		chats = append(chats, s)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	mgmtWriteData(w, http.StatusOK, map[string]any{"chats": chats})
	return nil
}

type partnerChatCreateRequest struct {
	Kind      string   `json:"kind"`
	PartnerID string   `json:"partnerId"`
	MemberIDs []string `json:"memberIds"`
	Title     string   `json:"title"`
	PersonaID string   `json:"personaId"`
	LeadID    string   `json:"leadId"`
}

func (a *AgentRuntime) handlePartnerChatCreate(w http.ResponseWriter, r *http.Request) error {
	var req partnerChatCreateRequest
	if _, err := decodeCoreObject(r, coreFieldSet("kind", "partnerId", "memberIds", "title", "personaId", "leadId"), "partner chat create", &req); err != nil {
		return err
	}
	byID, _, err := partnerRegistryByID()
	if err != nil {
		return coreInvalid(err.Error())
	}
	title := truncateRunes(strings.TrimSpace(req.Title), 120)
	personaID := truncateRunes(strings.TrimSpace(req.PersonaID), 120)
	leadID := strings.TrimSpace(req.LeadID)

	switch req.Kind {
	case "direct":
		if leadID != "" {
			return coreInvalid("direct 直达不设主，leadId 只用于房间")
		}
		partnerID := strings.TrimSpace(req.PartnerID)
		p, ok := byID[partnerID]
		if partnerID == "" || !ok {
			return coreInvalid("direct 会话需要注册表内的 partnerId")
		}
		partnerChatCreateMu.Lock()
		defer partnerChatCreateMu.Unlock()
		row := a.configStore.db.QueryRowContext(r.Context(),
			`SELECT `+partnerChatSessionColumns+` FROM partner_chat_sessions WHERE kind = 'direct' AND partner_id = ?`, partnerID)
		if existing, scanErr := scanPartnerChatSession(row); scanErr == nil {
			// Context continuity: hand back the same room with its history.
			messages, err := a.loadPartnerChatMessages(r.Context(), existing.ID, 0)
			if err != nil {
				return err
			}
			if len(messages) > 0 {
				existing.LastMessage = truncateRunes(partnerChatFirstLine(messages[len(messages)-1].Content), 80)
			}
			a.decoratePartnerChatSession(&existing)
			mgmtWriteData(w, http.StatusOK, map[string]any{"chat": existing, "messages": messages})
			return nil
		} else if !errors.Is(scanErr, sql.ErrNoRows) {
			return scanErr
		}
		session, err := a.createPartnerChatSession(r.Context(), "direct", partnerID,
			firstNonEmpty(title, p.Name), []string{partnerID}, personaID, "")
		if err != nil {
			return err
		}
		a.decoratePartnerChatSession(&session)
		mgmtWriteData(w, http.StatusOK, map[string]any{"chat": session, "messages": []partnerChatMessage{}})
		return nil
	case "group", "room":
		if len(req.MemberIDs) == 0 || len(req.MemberIDs) > partnerChatGroupMax {
			return coreInvalid(fmt.Sprintf("group 会话 memberIds 需为 1-%d 个", partnerChatGroupMax))
		}
		memberIDs := []string{}
		seen := map[string]bool{}
		names := []string{}
		for _, raw := range req.MemberIDs {
			id := strings.TrimSpace(raw)
			p, ok := byID[id]
			if !ok {
				return coreInvalid("group 成员不在伙伴注册表: " + truncateRunes(id, 80))
			}
			if seen[id] {
				continue
			}
			seen[id] = true
			memberIDs = append(memberIDs, id)
			names = append(names, p.Name)
		}
		if leadID != "" && leadID != "persona" && !seen[leadID] {
			return coreInvalid("leadId 必须是房间成员或 persona")
		}
		if leadID == "" {
			// Low-friction default: she (the local brain) leads the room
			// unless the user picks a partner lead or clears it later
			// (POST …/lead {leadId:""} returns to broadcast).
			leadID = "persona"
		}
		// kind stays "group" on the wire for compatibility; the room field
		// (workspace + task board) is what makes it a room.
		session, err := a.createPartnerChatSession(r.Context(), "group", "",
			firstNonEmpty(title, strings.Join(names, "、")), memberIDs, personaID, leadID)
		if err != nil {
			return err
		}
		if err := a.ensurePartnerRoomWorkspace(session, byID); err != nil {
			return err
		}
		a.decoratePartnerChatSession(&session)
		mgmtWriteData(w, http.StatusOK, map[string]any{"chat": session, "messages": []partnerChatMessage{}})
		return nil
	default:
		return coreInvalid("kind 需为 direct、group 或 room")
	}
}

func (a *AgentRuntime) createPartnerChatSession(ctx context.Context, kind, partnerID, title string, memberIDs []string, personaID, leadID string) (partnerChatSession, error) {
	id, err := randomID("pchat")
	if err != nil {
		return partnerChatSession{}, err
	}
	now := mgmtNow()
	membersJSON, _ := json.Marshal(memberIDs)
	session := partnerChatSession{
		ID: id, Kind: kind, Title: title, PartnerID: partnerID,
		MemberIDs: memberIDs, LeadID: leadID, CreatedAt: now, UpdatedAt: now, personaID: personaID,
	}
	_, err = a.configStore.db.ExecContext(ctx,
		`INSERT INTO partner_chat_sessions (id, kind, partner_id, title, member_ids_json, persona_id, lead_id, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		session.ID, session.Kind, session.PartnerID, session.Title, string(membersJSON), personaID, leadID, now, now)
	return session, err
}

func (a *AgentRuntime) handlePartnerChatDetail(w http.ResponseWriter, r *http.Request, id string) error {
	session, err := a.loadPartnerChatSession(r.Context(), id)
	if err != nil {
		return err
	}
	messages, err := a.loadPartnerChatMessages(r.Context(), id, 0)
	if err != nil {
		return err
	}
	if len(messages) > 0 {
		session.LastMessage = truncateRunes(partnerChatFirstLine(messages[len(messages)-1].Content), 80)
	}
	a.decoratePartnerChatSession(&session)
	mgmtWriteData(w, http.StatusOK, map[string]any{"chat": session, "messages": messages})
	return nil
}

type partnerChatSendRequest struct {
	Content   string `json:"content"`
	PersonaID string `json:"personaId"`
}

// memberOutcome is one member's result this round, in member order.
type memberOutcome struct {
	partner partnerConfig
	known   bool // still present in the registry
	content string
	err     error
	usage   map[string]any // partner-reported token usage, when returned
}

func (a *AgentRuntime) handlePartnerChatSend(w http.ResponseWriter, r *http.Request, sessionID string) error {
	var req partnerChatSendRequest
	if _, err := decodeCoreObject(r, coreFieldSet("content", "personaId"), "partner chat message", &req); err != nil {
		return err
	}
	content := strings.TrimSpace(req.Content)
	if content == "" {
		return coreInvalid("缺少 content")
	}
	if len([]rune(content)) > partnerChatMessageRunes {
		return coreInvalid(fmt.Sprintf("content 过长（上限 %d 字）", partnerChatMessageRunes))
	}

	unlock := partnerChatLock(sessionID)
	defer unlock()

	ctx := r.Context()
	session, err := a.loadPartnerChatSession(ctx, sessionID)
	if err != nil {
		return err
	}
	byID, _, err := partnerRegistryByID()
	if err != nil {
		return coreInvalid(err.Error())
	}
	history, err := a.loadPartnerChatMessages(ctx, sessionID, partnerChatHistoryLimit)
	if err != nil {
		return err
	}
	personaID := firstNonEmpty(strings.TrimSpace(req.PersonaID), session.personaID)
	personaName := firstNonEmpty(personaID, "她")

	// Room routing: @-mentions trigger only the named members (bypassing
	// the lead); no @ goes to the lead when one is set; no lead and no @
	// keeps the original broadcast. @她 alone triggers no partner.
	targetedIDs := []string(nil)
	if session.isRoom() {
		mentioned, personaMentioned := parsePartnerMentions(content, session, byID, personaID, personaName)
		switch {
		case len(mentioned) == 0 && !personaMentioned && session.LeadID != "":
			return a.handlePartnerRoomLeadSend(w, r, session, byID, history, personaID, personaName, content)
		case len(mentioned) == 1 && mentioned[0] == session.LeadID:
			return a.handlePartnerRoomLeadSend(w, r, session, byID, history, personaID, personaName, content)
		case len(mentioned) == 0 && personaMentioned && session.LeadID == "persona":
			return a.handlePartnerRoomLeadSend(w, r, session, byID, history, personaID, personaName, content)
		case len(mentioned) == 0 && personaMentioned:
			return a.handlePartnerPersonaOnlySend(w, r, session, personaID, personaName, content)
		case len(mentioned) > 0:
			targetedIDs = mentioned
		}
	}

	// Assemble exactly what would leave the machine, then scan it all
	// fail-closed. A hit rejects the round before anything is persisted or
	// sent, and only the credential kind is reported.
	memberIDs := session.MemberIDs
	if session.Kind == "direct" {
		memberIDs = []string{session.PartnerID}
	}
	if targetedIDs != nil {
		memberIDs = targetedIDs
	}
	outbound := make(map[string][]partnerWireMessage, len(memberIDs))
	var scanText strings.Builder
	scanText.WriteString(content)
	for _, memberID := range memberIDs {
		p, known := byID[memberID]
		if !known {
			continue
		}
		var wire []partnerWireMessage
		if session.Kind == "direct" {
			wire = partnerDirectWire(history, content)
		} else {
			wire = partnerGroupWire(session, byID, personaName, p, history, content)
		}
		outbound[memberID] = wire
		for _, m := range wire {
			scanText.WriteString("\n")
			scanText.WriteString(m.Content)
		}
	}
	if kind := scanPartnerBrief(scanText.String()); kind != "" {
		return coreInvalid("消息疑似包含凭据（" + kind + "），已拒绝外发；请移除密钥/token/cookie 后重试")
	}

	userMsg, err := a.insertPartnerChatMessage(ctx, sessionID, "user", "user", "用户", content)
	if err != nil {
		return err
	}
	round := []partnerChatMessage{userMsg}

	// Call members in parallel; replies are stored in member order so the
	// transcript is deterministic regardless of who answered first.
	outcomes := make([]memberOutcome, len(memberIDs))
	var wg sync.WaitGroup
	for i, memberID := range memberIDs {
		p, known := byID[memberID]
		if !known {
			outcomes[i] = memberOutcome{
				partner: partnerConfig{ID: memberID, Name: memberID},
				err:     errors.New("partner no longer in registry"),
			}
			continue
		}
		outcomes[i].partner = p
		outcomes[i].known = true
		wg.Add(1)
		go func(i int, p partnerConfig) {
			defer wg.Done()
			reply, usage, _, callErr := partnerChatMessages(ctx, p, outbound[p.ID], false)
			outcomes[i].content = strings.TrimSpace(reply)
			outcomes[i].usage = usage
			outcomes[i].err = callErr
		}(i, p)
	}
	wg.Wait()

	for _, outcome := range outcomes {
		if outcome.err != nil || outcome.content == "" {
			if outcome.err != nil {
				log.Printf("partner chat %s: member %s unreachable: %s",
					sessionID, outcome.partner.ID, sanitizePartnerErrorForLog(outcome.err, outcome.partner))
			}
			msg, err := a.insertPartnerChatMessage(ctx, sessionID, "system",
				outcome.partner.ID, outcome.partner.Name,
				"「"+outcome.partner.Name+"」暂时联系不上，这条先记下了，稍后再试。")
			if err != nil {
				return err
			}
			round = append(round, msg)
			continue
		}
		msg, err := a.insertPartnerChatMessage(ctx, sessionID, "partner",
			outcome.partner.ID, outcome.partner.Name, outcome.content)
		if err != nil {
			return err
		}
		round = append(round, msg)
	}

	// Group rounds end with her opinion. Direct rounds stay one-to-one.
	personaOpinion := ""
	if session.Kind == "group" {
		var opinionUsage map[string]any
		var opinionModel string
		personaOpinion, opinionUsage, opinionModel = a.partnerGroupPersonaOpinionWithUsage(ctx, personaName, content, outcomes)
		if opinionUsage != nil {
			outcomes = append(outcomes, personaUsageOutcome(personaName, opinionUsage, opinionModel))
		}
		msg, err := a.insertPartnerChatMessage(ctx, sessionID, "persona",
			firstNonEmpty(personaID, "erdai"), personaName, personaOpinion)
		if err != nil {
			return err
		}
		round = append(round, msg)
	}

	a.sedimentPartnerChatRound(ctx, session, personaID, content, userMsg.ID, outcomes, personaOpinion)

	updated, err := a.loadPartnerChatSession(ctx, sessionID)
	if err != nil {
		return err
	}
	updated.LastMessage = truncateRunes(partnerChatFirstLine(round[len(round)-1].Content), 80)
	a.decoratePartnerChatSession(&updated)
	mgmtWriteData(w, http.StatusOK, map[string]any{"chat": updated, "messages": round})
	return nil
}

// partnerDirectWire maps stored history onto a raw one-to-one conversation:
// no dispatch brief, no system wrapper. System notes (unreachable markers)
// are UI state, not conversation, so they are skipped.
func partnerDirectWire(history []partnerChatMessage, content string) []partnerWireMessage {
	wire := []partnerWireMessage{}
	budget := partnerChatContextRunes
	// Walk newest-first to fit the budget, then restore order.
	kept := []partnerWireMessage{}
	for i := len(history) - 1; i >= 0; i-- {
		m := history[i]
		var role string
		switch m.Role {
		case "user":
			role = "user"
		case "partner":
			role = "assistant"
		default:
			continue
		}
		text := truncateRunes(m.Content, 4000)
		if len([]rune(text)) > budget {
			break
		}
		budget -= len([]rune(text))
		kept = append(kept, partnerWireMessage{Role: role, Content: text})
	}
	for i := len(kept) - 1; i >= 0; i-- {
		wire = append(wire, kept[i])
	}
	return append(wire, partnerWireMessage{Role: "user", Content: content})
}

// partnerGroupWire gives one member the room: who is in it, and the labelled
// transcript including the user's new message. The member answers as itself.
func partnerGroupWire(session partnerChatSession, byID map[string]partnerConfig, personaName string, self partnerConfig, history []partnerChatMessage, content string) []partnerWireMessage {
	names := make([]string, 0, len(session.MemberIDs))
	for _, id := range session.MemberIDs {
		if p, ok := byID[id]; ok {
			names = append(names, p.Name)
		} else {
			names = append(names, id)
		}
	}
	system := "你正在一个群聊里。群成员：" + strings.Join(names, "、") +
		"（伙伴 Bot）和用户，陪伴角色「" + personaName + "」也在群里旁听并会发表意见。" +
		"你是其中的「" + self.Name + "」，只以你自己的身份回复用户，不要冒充其他成员，也不要替别人发言。"

	var transcript strings.Builder
	transcript.WriteString("群聊记录（按时间）：\n")
	budget := partnerChatContextRunes
	lines := []string{}
	for i := len(history) - 1; i >= 0; i-- {
		m := history[i]
		if m.Role == "system" {
			continue
		}
		who := m.AuthorName
		if m.Role == "user" {
			who = "用户"
		}
		line := who + "：" + truncateRunes(strings.ReplaceAll(m.Content, "\n", " "), 1000)
		if len([]rune(line)) > budget {
			break
		}
		budget -= len([]rune(line))
		lines = append(lines, line)
	}
	for i := len(lines) - 1; i >= 0; i-- {
		transcript.WriteString(lines[i] + "\n")
	}
	transcript.WriteString("用户：" + content + "\n\n请以「" + self.Name + "」的身份回复用户最新这条消息。")
	return []partnerWireMessage{
		{Role: "system", Content: system},
		{Role: "user", Content: transcript.String()},
	}
}

func partnerChatFirstLine(content string) string {
	return strings.TrimSpace(strings.SplitN(strings.TrimSpace(content), "\n", 2)[0])
}

var partnerURLPattern = regexp.MustCompile(`https?://\S+`)

// sanitizePartnerErrorForLog keeps error detail server-side without echoing
// partner URLs (baseUrl, redirect targets) into logs verbatim.
func sanitizePartnerErrorForLog(err error, p partnerConfig) string {
	msg := err.Error()
	if p.BaseURL != "" {
		msg = strings.ReplaceAll(msg, p.BaseURL, "[partner]")
	}
	msg = partnerURLPattern.ReplaceAllString(msg, "[url]")
	return truncateRunes(msg, 300)
}

// partnerGroupPersonaOpinion produces her one opinion message for a group
// round. When a companion model channel is configured (the same reasoning/
// chat route subagent delegation uses), she actually reads the replies and
// opines. Otherwise — or if the channel errors or the prompt trips the
// secret scan — an honest local template quotes each member's first line
// and flags literal agreement/disagreement without inventing a view.
func (a *AgentRuntime) partnerGroupPersonaOpinion(ctx context.Context, personaName, userContent string, outcomes []memberOutcome) string {
	opinion, _, _ := a.partnerGroupPersonaOpinionWithUsage(ctx, personaName, userContent, outcomes)
	return opinion
}

func (a *AgentRuntime) partnerGroupPersonaOpinionWithUsage(ctx context.Context, personaName, userContent string, outcomes []memberOutcome) (string, map[string]any, string) {
	if opinion, usage, model, ok := a.partnerGroupModelOpinion(ctx, personaName, userContent, outcomes); ok {
		return opinion, usage, model
	}
	var b strings.Builder
	b.WriteString("（本地汇总，未接模型）我先帮你对一下这轮：")
	firstLines := []string{}
	unreachable := []string{}
	for _, outcome := range outcomes {
		if outcome.err != nil || outcome.content == "" {
			unreachable = append(unreachable, outcome.partner.Name)
			continue
		}
		first := partnerChatFirstLine(outcome.content)
		firstLines = append(firstLines, first)
		b.WriteString("\n- " + outcome.partner.Name + "：" + truncateRunes(first, 160))
	}
	switch {
	case len(firstLines) == 0:
		b.WriteString("\n这轮大家都没接上，等他们回来我再帮你对。")
	case len(firstLines) == 1:
		b.WriteString("\n这轮只有一位回了，先以他的说法为准，你可以再追问。")
	default:
		same := true
		for _, line := range firstLines[1:] {
			if line != firstLines[0] {
				same = false
				break
			}
		}
		if same {
			b.WriteString("\n几位首行结论一致，看起来没什么分歧。")
		} else {
			b.WriteString("\n几位说法不完全一致，差异就在上面几行，你可以追问让他们对齐。")
		}
	}
	if len(unreachable) > 0 && len(firstLines) > 0 {
		b.WriteString("\n还有 " + strings.Join(unreachable, "、") + " 暂时联系不上，等他们回来再补。")
	}
	return b.String(), nil, ""
}

func (a *AgentRuntime) partnerGroupModelOpinion(ctx context.Context, personaName, userContent string, outcomes []memberOutcome) (string, map[string]any, string, bool) {
	answered := 0
	for _, outcome := range outcomes {
		if outcome.err == nil && outcome.content != "" {
			answered++
		}
	}
	if answered == 0 {
		return "", nil, "", false
	}
	var prompt strings.Builder
	prompt.WriteString("用户在群里问：" + truncateRunes(userContent, 1000) + "\n\n伙伴们的回复：")
	for _, outcome := range outcomes {
		if outcome.err != nil || outcome.content == "" {
			prompt.WriteString("\n- " + outcome.partner.Name + "：暂时联系不上")
			continue
		}
		prompt.WriteString("\n- " + outcome.partner.Name + "：" + truncateRunes(outcome.content, 800))
	}
	return a.personaModelCompleteWithUsage(ctx,
		"你是陪伴角色「"+personaName+"」，正在旁听用户和伙伴 Bot 的群聊。基于伙伴们的回复，用你自己的口吻给用户一条简短看法：指出共识或分歧、你更倾向哪边及理由。不要编造回复里没有的信息，不要冒充任何伙伴，不要复述全文。",
		prompt.String(), 400)
}

// personaModelComplete is her model channel: the same reasoning/chat route
// subagent delegation uses. ok=false means no channel is configured, the
// prompt tripped the secret scan, or the call failed — callers fall back to
// an honest local template instead of pretending she thought it through.
func (a *AgentRuntime) personaModelComplete(ctx context.Context, system, user string, maxTokens int) (string, bool) {
	text, _, _, ok := a.personaModelCompleteWithUsage(ctx, system, user, maxTokens)
	return text, ok
}

// personaModelCompleteWithUsage also returns the channel's token usage and
// model so room rounds can land her own consumption in the ledger too.
func (a *AgentRuntime) personaModelCompleteWithUsage(ctx context.Context, system, user string, maxTokens int) (string, map[string]any, string, bool) {
	if scanPartnerBrief(system+"\n"+user) != "" {
		return "", nil, "", false
	}
	targets, err := a.subagentProviderTargets()
	if err != nil || len(targets) == 0 {
		return "", nil, "", false
	}
	var picked *runtimeProviderTarget
	for i := range targets {
		t := targets[i]
		if strings.TrimSpace(t.Model) != "" && strings.TrimSpace(t.APIBase) != "" &&
			!strings.EqualFold(strings.TrimSpace(t.Protocol), "google_gemini") {
			picked = &t
			break
		}
	}
	if picked == nil {
		return "", nil, "", false
	}
	callCtx, cancel := context.WithTimeout(ctx, partnerChatPersonaTimeout)
	defer cancel()
	payload := map[string]any{
		"model": picked.Model,
		"messages": []map[string]any{
			{"role": "system", "content": system},
			{"role": "user", "content": user},
		},
		"temperature": 0.7,
		"max_tokens":  maxTokens,
		"stream":      false,
	}
	var completion chatCompletion
	if err := a.postProviderJSON(callCtx,
		providerEndpointURL(picked.Protocol, picked.APIBase, "/chat/completions"),
		picked.APIKey, payload, &completion); err != nil || len(completion.Choices) == 0 {
		if err != nil {
			log.Printf("partner chat persona model: channel failed, using local fallback: %s",
				partnerURLPattern.ReplaceAllString(truncateRunes(err.Error(), 200), "[url]"))
		}
		return "", nil, "", false
	}
	text := strings.TrimSpace(completion.Choices[0].Message.Content)
	if text == "" {
		return "", nil, "", false
	}
	promptTokens, completionTokens, totalTokens := completion.Usage.normalized()
	var usage map[string]any
	if totalTokens > 0 {
		usage = map[string]any{
			"prompt_tokens": promptTokens, "completion_tokens": completionTokens, "total_tokens": totalTokens,
		}
	}
	return text, usage, picked.Model, true
}

// personaUsageOutcome carries her model-channel usage into sediment
// without posing as a partner reply (empty content).
func personaUsageOutcome(personaName string, usage map[string]any, model string) memberOutcome {
	return memberOutcome{
		partner: partnerConfig{ID: "persona", Name: personaName, Model: model},
		known:   true,
		usage:   usage,
	}
}

// sedimentPartnerChatRound auto-writes the growth ledger + relationship
// memory for one completed round, exactly once, with no user confirmation.
// Failures are logged, not surfaced: the conversation itself already landed.
func (a *AgentRuntime) sedimentPartnerChatRound(ctx context.Context, session partnerChatSession, personaID, userContent, userMsgID string, outcomes []memberOutcome, personaOpinion string) {
	conclusion := ""
	answeredNames := []string{}
	for _, outcome := range outcomes {
		if outcome.err == nil && outcome.content != "" {
			answeredNames = append(answeredNames, outcome.partner.Name)
			if conclusion == "" {
				conclusion = partnerChatFirstLine(outcome.content)
			}
		}
	}
	summary := strings.TrimSpace(personaOpinion)
	if summary == "" {
		summary = conclusion
	}
	if conclusion == "" {
		if len(outcomes) == 0 && summary != "" {
			// Discuss-only / persona-only round: her message is the record.
			conclusion = partnerChatFirstLine(summary)
		} else {
			conclusion = "本轮伙伴暂时联系不上"
		}
		if summary == "" {
			summary = conclusion
		}
	}
	toAgent := session.PartnerID
	if session.Kind == "group" {
		toAgent = strings.Join(session.MemberIDs, ",")
	}
	ledgerMap := map[string]any{
		"source":     "partner_chat",
		"kind":       session.Kind,
		"sessionId":  session.ID,
		"partnerId":  session.PartnerID,
		"memberIds":  session.MemberIDs,
		"conclusion": truncateRunes(conclusion, 300),
		"summary":    truncateRunes(summary, 1000),
	}
	if usage := aggregateOutcomeUsage(outcomes); usage != nil {
		ledgerMap["usage"] = usage
	}
	ledger, _ := json.Marshal(ledgerMap)
	if _, err := a.upsertSwarmDelegation(context.WithoutCancel(ctx), swarmDelegationRecord{
		SessionID:     session.ID,
		FromAgent:     firstNonEmpty(personaID, "erdai"),
		ToAgent:       truncateRunes(toAgent, 200),
		Goal:          truncateRunes(userContent, 500),
		State:         "completed",
		ResultSummary: truncateRunes(string(ledger), 4000),
	}); err != nil {
		log.Printf("partner chat %s: growth ledger sediment failed: %v", session.ID, err)
	}

	kindLabel := "伙伴直达"
	if session.Kind == "group" {
		kindLabel = "伙伴群聊"
	}
	suffix := userMsgID
	if len(suffix) > 8 {
		suffix = suffix[len(suffix)-8:]
	}
	title := truncateRunes(kindLabel+"·"+session.Title+"·"+partnerChatFirstLine(userContent), 48) + " #" + suffix
	content := kindLabel + "「" + session.Title + "」（会话 " + session.ID + "）用户问：" +
		truncateRunes(userContent, 160) + "；结论：" + truncateRunes(conclusion, 200)
	if len(answeredNames) > 0 {
		content += "；回复伙伴：" + strings.Join(answeredNames, "、")
	}
	if _, err := a.configStore.upsertRelationshipMemory(relationshipMemoryRecord{
		PersonaID:  firstNonEmpty(personaID, "erdai"),
		Category:   "partner_chat",
		Title:      title,
		Content:    content,
		Importance: 2,
	}); err != nil {
		log.Printf("partner chat %s: relationship memory sediment failed: %v", session.ID, err)
	}
}
