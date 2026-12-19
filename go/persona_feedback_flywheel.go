package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const personaDialogueFeedbackTableSQL = `
CREATE TABLE IF NOT EXISTS persona_dialogue_feedback (
  id TEXT PRIMARY KEY,
  persona_id TEXT NOT NULL,
  conversation_ref TEXT NOT NULL DEFAULT '',
  user_text TEXT NOT NULL DEFAULT '',
  assistant_text TEXT NOT NULL DEFAULT '',
  polarity TEXT NOT NULL CHECK (polarity IN ('good', 'bad')),
  note TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_persona_dialogue_feedback_lookup
  ON persona_dialogue_feedback(persona_id, polarity, created_at DESC);
`

type personaDialogueFeedbackRecord struct {
	ID              string `json:"id"`
	PersonaID       string `json:"personaId"`
	ConversationRef string `json:"conversationRef"`
	UserText        string `json:"userText"`
	AssistantText   string `json:"assistantText"`
	Polarity        string `json:"polarity"`
	Note            string `json:"note,omitempty"`
	CreatedAt       string `json:"createdAt"`
}

func (a *AgentRuntime) ensurePersonaFeedbackTable() error {
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return nil
	}
	if isSchemaReady(a.configStore.db, "persona_dialogue_feedback") {
		return nil
	}
	if _, err := a.configStore.db.Exec(personaDialogueFeedbackTableSQL); err != nil {
		return err
	}
	markSchemaReady(a.configStore.db, "persona_dialogue_feedback")
	return nil
}

func (a *AgentRuntime) recordPersonaDialogueFeedback(
	personaID, conversationRef, userText, assistantText, polarity, note string,
) (personaDialogueFeedbackRecord, error) {
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return personaDialogueFeedbackRecord{}, coreInvalid("configuration store is unavailable")
	}
	if err := a.ensurePersonaFeedbackTable(); err != nil {
		return personaDialogueFeedbackRecord{}, err
	}
	pid := canonicalCardPersonaID(personaID)
	if pid == "" {
		pid = "doubao"
	}
	pol := strings.ToLower(strings.TrimSpace(polarity))
	if pol != "good" && pol != "bad" {
		return personaDialogueFeedbackRecord{}, coreInvalid("polarity must be 'good' or 'bad'")
	}
	asst := strings.TrimSpace(assistantText)
	if asst == "" {
		return personaDialogueFeedbackRecord{}, coreInvalid("assistantText is required")
	}
	id, err := randomID("fb")
	if err != nil {
		return personaDialogueFeedbackRecord{}, err
	}
	now := companionNowISO()
	rec := personaDialogueFeedbackRecord{
		ID:              id,
		PersonaID:       pid,
		ConversationRef: truncateRunes(strings.TrimSpace(conversationRef), 240),
		UserText:        truncateRunes(strings.TrimSpace(userText), 4000),
		AssistantText:   truncateRunes(asst, 4000),
		Polarity:        pol,
		Note:            truncateRunes(strings.TrimSpace(note), 500),
		CreatedAt:       now,
	}
	if _, err := a.configStore.db.Exec(`
		INSERT INTO persona_dialogue_feedback (id, persona_id, conversation_ref, user_text, assistant_text, polarity, note, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`, rec.ID, rec.PersonaID, rec.ConversationRef, rec.UserText, rec.AssistantText, rec.Polarity, rec.Note, rec.CreatedAt); err != nil {
		return personaDialogueFeedbackRecord{}, err
	}
	if pol == "bad" {
		a.recordRecentBadPhrase(pid, asst)
	}
	return rec, nil
}

func (a *AgentRuntime) listPersonaDialogueFeedback(personaID, polarity string, limit int) ([]personaDialogueFeedbackRecord, error) {
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return nil, nil
	}
	if err := a.ensurePersonaFeedbackTable(); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	query := `SELECT id, persona_id, conversation_ref, user_text, assistant_text, polarity, note, created_at FROM persona_dialogue_feedback`
	var where []string
	var args []any
	if pid := canonicalCardPersonaID(personaID); pid != "" {
		where = append(where, "persona_id = ?")
		args = append(args, pid)
	}
	if pol := strings.ToLower(strings.TrimSpace(polarity)); pol == "good" || pol == "bad" {
		where = append(where, "polarity = ?")
		args = append(args, pol)
	}
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += " ORDER BY created_at DESC LIMIT ?"
	args = append(args, limit)
	rows, err := a.configStore.readOrPrimaryDB().Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]personaDialogueFeedbackRecord, 0, limit)
	for rows.Next() {
		var rec personaDialogueFeedbackRecord
		if scanErr := rows.Scan(&rec.ID, &rec.PersonaID, &rec.ConversationRef, &rec.UserText, &rec.AssistantText, &rec.Polarity, &rec.Note, &rec.CreatedAt); scanErr == nil {
			out = append(out, rec)
		}
	}
	return out, rows.Err()
}

func (a *AgentRuntime) recentGoodDialoguePairsForPersona(personaID string, limit int) []PersonaDialoguePair {
	if a == nil || limit <= 0 {
		return nil
	}
	recs, err := a.listPersonaDialogueFeedback(personaID, "good", limit)
	if err != nil || len(recs) == 0 {
		return nil
	}
	pairs := make([]PersonaDialoguePair, 0, len(recs))
	for i := len(recs) - 1; i >= 0; i-- {
		r := recs[i]
		if strings.TrimSpace(r.UserText) == "" || strings.TrimSpace(r.AssistantText) == "" {
			continue
		}
		pairs = append(pairs, PersonaDialoguePair{
			Scene:     "历史高分自然对白",
			User:      r.UserText,
			Assistant: r.AssistantText,
		})
	}
	return pairs
}

func (a *AgentRuntime) exportPersonaFeedbackDPOJSONL(personaID string) ([]byte, int, error) {
	recs, err := a.listPersonaDialogueFeedback(personaID, "", 500)
	if err != nil {
		return nil, 0, err
	}
	type goodPairKey struct {
		personaID string
		userText  string
	}
	goodByUser := make(map[goodPairKey]string, len(recs))
	for _, r := range recs {
		if r.Polarity != "good" {
			continue
		}
		ut := strings.TrimSpace(r.UserText)
		if ut == "" {
			continue
		}
		k := goodPairKey{personaID: r.PersonaID, userText: ut}
		if _, exists := goodByUser[k]; !exists {
			goodByUser[k] = r.AssistantText
		}
	}
	fallbackChosenByPersona := make(map[string]string)
	var buf bytes.Buffer
	count := 0
	// Emit explicit chosen+rejected DPO pairs first for bad samples.
	for _, r := range recs {
		if r.Polarity != "bad" {
			continue
		}
		chosen := ""
		if ut := strings.TrimSpace(r.UserText); ut != "" {
			chosen = goodByUser[goodPairKey{personaID: r.PersonaID, userText: ut}]
		}
		if chosen == "" {
			fb, cached := fallbackChosenByPersona[r.PersonaID]
			if !cached {
				card := a.resolvePersonaCardV4(r.PersonaID, r.ConversationRef, time.Now())
				if len(card.Soul.LiveFewShots) > 0 {
					fb = card.Soul.LiveFewShots[0].Assistant
				}
				fallbackChosenByPersona[r.PersonaID] = fb
			}
			chosen = fb
		}
		if chosen == "" {
			continue
		}
		item := map[string]any{
			"persona_id": r.PersonaID,
			"prompt":     firstNonEmpty(r.UserText, "日常群聊回应"),
			"chosen":     chosen,
			"rejected":   r.AssistantText,
			"note":       r.Note,
			"created_at": r.CreatedAt,
		}
		if line, mErr := json.Marshal(item); mErr == nil {
			buf.Write(line)
			buf.WriteByte('\n')
			count++
		}
	}
	// Also emit standalone high-quality SFT/positive records.
	for _, r := range recs {
		if r.Polarity != "good" {
			continue
		}
		item := map[string]any{
			"persona_id": r.PersonaID,
			"prompt":     firstNonEmpty(r.UserText, "日常群聊回应"),
			"chosen":     r.AssistantText,
			"note":       r.Note,
			"created_at": r.CreatedAt,
		}
		if line, mErr := json.Marshal(item); mErr == nil {
			buf.Write(line)
			buf.WriteByte('\n')
			count++
		}
	}
	return buf.Bytes(), count, nil
}

func (a *AgentRuntime) captureLatestDialoguePairForFeedback(ctx context.Context, run runRecord) (userText, assistantText, targetPersona string) {
	targetPersona = canonicalCardPersonaID(run.PersonaID)
	if targetPersona == "" && a != nil && a.configStore != nil {
		if cfg, err := a.configStore.runtimeConfig(); err == nil && cfg.ActivePersonaID != nil {
			targetPersona = canonicalCardPersonaID(*cfg.ActivePersonaID)
		}
	}
	if targetPersona == "" {
		targetPersona = "doubao"
	}
	if a == nil || a.memory == nil {
		return "", "", targetPersona
	}
	scope := runtimeScopeFromRun(run)
	convRef := scope.memoryConversationRef()
	if convRef == "" {
		convRef = strings.TrimSpace(run.ConversationRef)
	}
	if convRef == "" {
		return "", "", targetPersona
	}
	events, err := a.memory.RecentPersonaGroupEvents(ctx, convRef, targetPersona, 16)
	if err != nil || len(events) == 0 {
		return "", "", targetPersona
	}
	asstIdx := -1
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].Role == "assistant" && strings.TrimSpace(events[i].UntrustedText) != "" {
			asstIdx = i
			assistantText = strings.TrimSpace(events[i].UntrustedText)
			break
		}
	}
	if asstIdx > 0 {
		for j := asstIdx - 1; j >= 0; j-- {
			if events[j].Role == "user" && strings.TrimSpace(events[j].UntrustedText) != "" &&
				!strings.HasPrefix(strings.TrimSpace(events[j].UntrustedText), "/好句") &&
				!strings.HasPrefix(strings.TrimSpace(events[j].UntrustedText), "/太假") {
				userText = strings.TrimSpace(events[j].UntrustedText)
				break
			}
		}
	}
	return userText, assistantText, targetPersona
}

func (a *AgentRuntime) handleCompanionPersonaFeedback(w http.ResponseWriter, r *http.Request) error {
	switch r.Method {
	case http.MethodGet:
		pid := strings.TrimSpace(r.URL.Query().Get("personaId"))
		polarity := strings.TrimSpace(r.URL.Query().Get("polarity"))
		items, err := a.listPersonaDialogueFeedback(pid, polarity, 100)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, map[string]any{"items": items, "count": len(items)})
		return nil
	case http.MethodPost:
		var body struct {
			PersonaID       string `json:"personaId"`
			ConversationRef string `json:"conversationRef"`
			UserText        string `json:"userText"`
			AssistantText   string `json:"assistantText"`
			Polarity        string `json:"polarity"`
			Note            string `json:"note"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&body); err != nil {
			return coreInvalid("invalid request body")
		}
		rec, err := a.recordPersonaDialogueFeedback(body.PersonaID, body.ConversationRef, body.UserText, body.AssistantText, body.Polarity, body.Note)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusCreated, rec)
		return nil
	default:
		return mgmtMethodNotAllowed()
	}
}

func (a *AgentRuntime) handleCompanionPersonaFeedbackExport(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodGet {
		return mgmtMethodNotAllowed()
	}
	pid := strings.TrimSpace(r.URL.Query().Get("personaId"))
	data, count, err := a.exportPersonaFeedbackDPOJSONL(pid)
	if err != nil {
		return err
	}
	if strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("format")), "jsonl") {
		safeID := strings.Map(func(ch rune) rune {
			if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '-' || ch == '_' {
				return ch
			}
			return '_'
		}, canonicalCardPersonaID(pid))
		if safeID == "" {
			safeID = "all"
		}
		w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="persona-feedback-%s.jsonl"`, safeID))
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
		return nil
	}
	mgmtWriteData(w, http.StatusOK, map[string]any{
		"personaId": canonicalCardPersonaID(pid),
		"count":     count,
		"jsonl":     string(data),
	})
	return nil
}
