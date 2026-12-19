package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Room identity does not depend on speaking order or @mentions.
func partyRoomID(session, persona string, ids []string) (string, error) {
	members := normalizePartyPersonaOrder(ids, "", nil)
	if len(members) < 2 || len(members) != len(ids) {
		return "", coreInvalid("圆桌需要 2 至 4 位不同角色。")
	}
	sort.Strings(members)
	raw, _ := json.Marshal([]any{strings.TrimSpace(session), strings.TrimSpace(persona), members})
	return fmt.Sprintf("party_%x", sha256.Sum256(raw)), nil
}

func (s *coreConfigStore) savePartyRound(session, room, user string, images []string, reply string, turns []partyTurnReply) error {
	imageJSON, _ := json.Marshal(images)
	turnJSON, _ := json.Marshal(turns)
	_, err := s.db.Exec(`INSERT INTO companion_party_rounds(session_id,room,user_text,images,reply,turns,created_at) VALUES(?,?,?,?,?,?,?)`, session, room, user, string(imageJSON), reply, string(turnJSON), companionNowISO())
	return err
}

func (s *coreConfigStore) partyMessages(session, room string, limit int) ([]companionMessageRecord, error) {
	rows, err := s.readOrPrimaryDB().Query(`SELECT id,user_text,images,reply,turns,created_at FROM (SELECT * FROM companion_party_rounds WHERE session_id=? AND room=? ORDER BY id DESC LIMIT ?) ORDER BY id`, session, room, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	messages := []companionMessageRecord{}
	for rows.Next() {
		var id, user, images, reply, turns, created string
		if err = rows.Scan(&id, &user, &images, &reply, &turns, &created); err != nil {
			return nil, err
		}
		u := companionMessageRecord{ID: "party_user_" + id, Role: "user", Content: user, CreatedAt: created}
		a := companionMessageRecord{ID: "party_reply_" + id, Role: "assistant", Content: reply, CreatedAt: created}
		if err = json.Unmarshal([]byte(images), &u.Images); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(turns), &a.PartyReplies); err != nil {
			return nil, err
		}
		messages = append(messages, u, a)
	}
	return messages, rows.Err()
}

// Old clients may send a private conversation as context. Only accept the new
// user turn. Reconstruct previous turns from this room's own persisted history.
func (s *coreConfigStore) partyContext(session, room string, incoming []openAIChatMsgInput, persisted bool) ([]openAIChatMsgInput, error) {
	if len(incoming) == 0 || !strings.EqualFold(strings.TrimSpace(incoming[len(incoming)-1].Role), "user") {
		return nil, coreInvalid("圆桌需要新的用户消息。")
	}
	var out []openAIChatMsgInput
	if persisted {
		history, err := s.partyMessages(session, room, 3)
		if err != nil {
			return nil, err
		}
		for _, m := range history {
			raw, _ := json.Marshal(m.Content)
			out = append(out, openAIChatMsgInput{Role: m.Role, Content: raw})
		}
	}
	return append(out, incoming[len(incoming)-1]), nil
}
