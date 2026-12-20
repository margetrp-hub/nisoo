package main

import (
	"context"
	"encoding/json"
	"image/color"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompanionAvatarTryOnAndApplyLoopAllPersonas(t *testing.T) {
	rt := newManagementRuntime(t)
	rt.mediaDir = filepath.Join(t.TempDir(), "media")

	pngBytes := encodeSolidPNG(t, 128, 128, color.NRGBA{240, 210, 220, 255})
	var seenPersona, seenAccessory string
	rt.avatarTryOnGenFunc = func(_ context.Context, personaID, accessory string) ([]byte, string, error) {
		seenPersona = personaID
		seenAccessory = accessory
		return pngBytes, "image/png", nil
	}

	subCh, unsubscribe := rt.eventHub().Subscribe()
	defer unsubscribe()

	run := runRecord{
		ID:              "run-tryon-1",
		Transport:       webchatTransport,
		ConversationRef: "mobile:sess-muse-1",
		PersonaID:       "hajimi",
		IsAdmin:         true,
	}

	// Step 1: Conversational try-on ("试试给我戴副墨镜")
	previewReply, ok := rt.tryHandleAvatarTryOnCommand(context.Background(), run, "试试给我戴副墨镜")
	if !ok {
		t.Fatal("expected tryHandleAvatarTryOnCommand to match")
	}
	if seenPersona != "hajimi" || !strings.Contains(seenAccessory, "墨镜") {
		t.Fatalf("unexpected tryon args: persona=%q accessory=%q", seenPersona, seenAccessory)
	}
	if len(previewReply.Attachments) != 1 || previewReply.Attachments[0].AvatarCandidateID == "" || !strings.HasPrefix(previewReply.Attachments[0].URL, "/api/v1/companion/media/") {
		t.Fatalf("unexpected preview attachments: %+v", previewReply.Attachments)
	}
	if !strings.Contains(previewReply.Text, "去换上") {
		t.Fatalf("expected preview reply to guide user with 去换上, got %q", previewReply.Text)
	}

	// Step 2: Confirm ("去换上") -> updates avatar-pack states/idle, emits avatar_updated SSE, records Today activity
	applyReply, applied := rt.tryHandleAvatarApplyCommand(context.Background(), run, "去换上")
	if !applied {
		t.Fatal("expected tryHandleAvatarApplyCommand to match 去换上")
	}
	if len(applyReply.Attachments) != 1 || !applyReply.Attachments[0].AvatarApplied || !strings.Contains(applyReply.Text, "通话") {
		t.Fatalf("unexpected applied reply: text=%q atts=%+v", applyReply.Text, applyReply.Attachments)
	}

	packRec := managementRequest(t, rt, http.MethodGet, "/api/v1/companion/avatar-pack?personaId=hajimi", nil, "admin")
	if packRec.Code != http.StatusOK {
		t.Fatalf("avatar-pack GET code=%d body=%s", packRec.Code, packRec.Body.String())
	}
	var packEnv struct {
		Data avatarPackResponse `json:"data"`
	}
	if err := json.Unmarshal(packRec.Body.Bytes(), &packEnv); err != nil {
		t.Fatal(err)
	}
	if packEnv.Data.Mode != avatarModeStates || packEnv.Data.States["idle"] == "" {
		t.Fatalf("expected avatar-pack switched to states with idle slot, got %+v", packEnv.Data)
	}

	actRec := managementRequest(t, rt, http.MethodGet, "/api/v1/companion/activity?personaId=hajimi", nil, "admin")
	if actRec.Code != http.StatusOK || !strings.Contains(actRec.Body.String(), "换上新形象") {
		t.Fatalf("expected companion activity to contain 换上新形象, code=%d body=%s", actRec.Code, actRec.Body.String())
	}

	select {
	case evt := <-subCh:
		if evt.Type != "avatar_updated" || evt.PersonaID != "hajimi" {
			t.Fatalf("unexpected SSE event: %+v", evt)
		}
	default:
		t.Fatal("expected avatar_updated SSE event published")
	}

	// Step 3: Direct HTTP apply-media endpoint for another persona (cmei)
	directRec := managementRequest(t, rt, http.MethodPost, "/api/v1/companion/avatar-pack/apply-media", map[string]any{
		"personaId": "cmei",
		"mediaUrl":  previewReply.Attachments[0].URL,
		"label":     "金丝平光镜造型",
	}, "admin")
	if directRec.Code != http.StatusOK || !strings.Contains(directRec.Body.String(), `"mode":"states"`) {
		t.Fatalf("apply-media POST failed: code=%d body=%s", directRec.Code, directRec.Body.String())
	}
}

func TestPersonaTryOnRepliesCoverAllTwentyTwoPersonas(t *testing.T) {
	allPersonas := []string{
		"aqi",
		"doubao", "glm", "qwen", "grok", "cmei", "gmei", "hajimi", "kmei", "dafeiyu",
		"su-wan", "xia-xingye", "lin-zhixia", "shen-qinghan", "chen-jianan",
		"bai-luowei", "taotaonai", "zero-cyber", "gu-yan", "lu-yao",
		"xiaoman", "luna-lab",
	}
	_, defaultPreview := personaTryOnPreviewReply("__unknown__", "金丝眼镜")
	_, defaultApplied := personaTryOnAppliedReply("__unknown__", "金丝眼镜")
	seenPreview := map[string]string{}
	seenApplied := map[string]string{}
	for _, pid := range allPersonas {
		segsP, fullP := personaTryOnPreviewReply(pid, "金丝眼镜")
		if len(segsP) != 2 || fullP == defaultPreview || !strings.Contains(fullP, "去换上") {
			t.Fatalf("persona %s invalid tryon preview reply: %q", pid, fullP)
		}
		if prev, dup := seenPreview[fullP]; dup {
			t.Fatalf("duplicate tryon preview reply between %s and %s", prev, pid)
		}
		seenPreview[fullP] = pid

		segsA, fullA := personaTryOnAppliedReply(pid, "金丝眼镜")
		if len(segsA) != 2 || fullA == defaultApplied || !strings.Contains(fullA, "通话") {
			t.Fatalf("persona %s invalid tryon applied reply: %q", pid, fullA)
		}
		if prev, dup := seenApplied[fullA]; dup {
			t.Fatalf("duplicate tryon applied reply between %s and %s", prev, pid)
		}
		seenApplied[fullA] = pid
	}
}
