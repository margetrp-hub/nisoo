package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPartyPrivateIsolation(t *testing.T) {
	r := newCompleteManagementRuntime(t)
	s := r.configStore
	session, e := s.createCompanionSession("aqi", "private title", "", true, false)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.appendCompanionMessage(session.ID, "user", "PRIVATE-CONTENT", "", nil, nil, nil, ""); e != nil {
		t.Fatal(e)
	}
	room, e := partyRoomID(session.ID, "aqi", []string{"b", "a"})
	if e != nil {
		t.Fatal(e)
	}
	for _, ids := range [][]string{{"a"}, {"a", "a"}, {"a", "b", "c", "d", "e"}} {
		if _, e = partyRoomID(session.ID, "aqi", ids); e == nil {
			t.Fatalf("accepted %v", ids)
		}
	}
	if e = s.savePartyRound(session.ID, room, "room question", nil, "ROOM-REPLY", []partyTurnReply{{PersonaID: "a", Text: "ROOM-REPLY"}}); e != nil {
		t.Fatal(e)
	}
	path := "/api/v1/chat/sessions/" + session.ID
	for query, expect := range map[string]string{"": "PRIVATE-CONTENT", "?personaId=aqi&party=a&party=b": "ROOM-REPLY", "?personaId=aqi&party=b&party=c": "", "?personaId=x&party=a&party=b": ""} {
		resp := managementRequest(t, r, "GET", path+query, nil, "admin")
		raw := resp.Body.String()
		if resp.Code != 200 || strings.Contains(raw, "PRIVATE-CONTENT") != (expect == "PRIVATE-CONTENT") || strings.Contains(raw, "ROOM-REPLY") != (expect == "ROOM-REPLY") {
			t.Fatalf("%s %d %s", query, resp.Code, raw)
		}
	}
	incoming := []openAIChatMsgInput{{Role: "user", Content: json.RawMessage(`"PRIVATE-CONTENT"`)}, {Role: "user", Content: json.RawMessage(`"next"`)}}
	ctx, e := s.partyContext(session.ID, room, incoming, true)
	if e != nil || len(ctx) != 3 || string(ctx[1].Content) != `"ROOM-REPLY"` || string(ctx[2].Content) != `"next"` {
		t.Fatalf("unexpected context %v %v", ctx, e)
	}
	backup, e := s.exportCompanionBackup()
	if e != nil {
		t.Fatal(e)
	}
	restored := newCompleteManagementRuntime(t).configStore
	for i := 0; i < 2; i++ {
		if _, e = restored.importCompanionBackup(backup); e != nil {
			t.Fatal(e)
		}
	}
	if rows, e := restored.partyMessages(session.ID, room, 3); e != nil || len(rows) != 2 || rows[1].Content != "ROOM-REPLY" {
		t.Fatalf("round-trip: %v %v", rows, e)
	}
	if _, rows, e := restored.getCompanionSession(session.ID); e != nil || len(rows) != 1 || rows[0].Content != "PRIVATE-CONTENT" {
		t.Fatalf("private restore: %v %v", rows, e)
	}
	if _, e = s.db.Exec("DELETE FROM companion_sessions WHERE id=?", session.ID); e != nil {
		t.Fatal(e)
	}
	if rows, e := s.partyMessages(session.ID, room, 3); e != nil || len(rows) != 0 {
		t.Fatalf("room survived delete: %v %v", rows, e)
	}
}
