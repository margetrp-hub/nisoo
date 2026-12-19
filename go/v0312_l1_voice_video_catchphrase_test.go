package main

import (
	"context"
	"encoding/json"
	"erdai-agent-core/internal/voice"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestV0312StyleAndRoleCatchphrasesAndPromptInjection(t *testing.T) {
	// 1. All 6 built-in reply style presets must define non-empty catchphrases.
	presets := builtinReplyStylePresets()
	if len(presets) != 6 {
		t.Fatalf("expected 6 builtin reply style presets, got %d", len(presets))
	}
	for _, p := range presets {
		if len(p.Catchphrases) == 0 {
			t.Fatalf("reply style preset %s missing Catchphrases", p.ID)
		}
	}

	// 2. V9 migration seeds distinct catchphrases for all 7 canonical personas and preserves custom overrides.
	rt := newIdleRuntime(t)
	defer rt.Close()

	now := time.Now().UTC().Format(time.RFC3339Nano)
	sevenIDs := []string{"doubao", "xiaoman", "dafeiyu", "hajimi", "cmei", "gmei", "luna-lab"}
	for _, pid := range sevenIDs {
		_, _ = rt.configStore.db.Exec(
			`INSERT OR REPLACE INTO personas (id, namespace, name, description, created_at, updated_at) VALUES (?, 'default', ?, 'desc', ?, ?)`,
			pid, pid, now, now,
		)
	}
	// Pre-seed custom catchphrases for doubao and baseline runtime profile rows for the rest.
	_, _ = rt.configStore.db.Exec(`DELETE FROM integration_settings WHERE id = ?`, idolPersonaTuningV9MarkerID)
	for _, pid := range sevenIDs[1:] {
		_, _ = rt.configStore.db.Exec(
			`INSERT OR REPLACE INTO persona_runtime_profiles (persona_id, profile_json, updated_at) VALUES (?, '{}', ?)`,
			pid, now,
		)
	}
	_, _ = rt.configStore.db.Exec(
		`INSERT OR REPLACE INTO persona_runtime_profiles (persona_id, profile_json, updated_at) VALUES ('doubao', '{"personaId":"doubao","catchphrases":["自定义口癖"]}', ?)`,
		now,
	)

	tx, err := rt.configStore.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := seedIdolPersonaTuningV9(tx, now); err != nil {
		_ = tx.Rollback()
		t.Fatalf("seedIdolPersonaTuningV9 failed: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	var markerCount int
	_ = rt.configStore.db.QueryRow(`SELECT count(*) FROM integration_settings WHERE id = ?`, idolPersonaTuningV9MarkerID).Scan(&markerCount)
	if markerCount != 1 {
		t.Fatalf("expected v9 marker count 1, got %d", markerCount)
	}

	doubaoProfile, err := rt.configStore.personaRuntimeProfile("doubao")
	if err != nil {
		t.Fatal(err)
	}
	if len(doubaoProfile.Catchphrases) != 1 || doubaoProfile.Catchphrases[0] != "自定义口癖" {
		t.Fatalf("expected custom catchphrases preserved for doubao, got %v", doubaoProfile.Catchphrases)
	}

	for _, pid := range sevenIDs[1:] {
		prof, pErr := rt.configStore.personaRuntimeProfile(pid)
		if pErr != nil || len(prof.Catchphrases) < 3 {
			t.Fatalf("expected seeded catchphrases for %s, got %+v err=%v", pid, prof.Catchphrases, pErr)
		}
		prompt := rt.configStore.personaRuntimePrompt(&pid, "")
		if !strings.Contains(prompt, "专属口头禅池：") || !strings.Contains(prompt, "严禁每句机械复读") {
			t.Fatalf("expected catchphrase pool prompt section for %s, got %q", pid, prompt)
		}
	}
	// Also verify defaultPersonaCatchphrases runtime fallback when profile row is absent.
	_, _ = rt.configStore.db.Exec(`DELETE FROM persona_runtime_profiles WHERE persona_id = 'luna-lab'`)
	lunaID := "luna-lab"
	if fallbackPrompt := rt.configStore.personaRuntimePrompt(&lunaID, ""); !strings.Contains(fallbackPrompt, "冰美式还没凉") {
		t.Fatalf("expected runtime catchphrase fallback when profile row absent, got %q", fallbackPrompt)
	}
}

func TestV0312VoiceCadenceAndPrivatePersonaPackOverrides(t *testing.T) {
	resetPrivatePersonaRegistryForTest()
	voice.ResetPersonaVoiceProfileOverridesForTest()
	defer func() {
		resetPrivatePersonaRegistryForTest()
		voice.ResetPersonaVoiceProfileOverridesForTest()
	}()

	// 1. Edge natural cadence formatting preserves clean speech without unsupported SSML.
	edgeText := voice.FormatEdgeNaturalSpeechText("luna-lab", "过来（轻笑）站近点... *看看这个*——别紧张。")
	if strings.Contains(edgeText, "*") || strings.Contains(edgeText, "...") || strings.Contains(edgeText, "（轻笑）") {
		t.Fatalf("FormatEdgeNaturalSpeechText left raw noise: %q", edgeText)
	}
	if !strings.Contains(edgeText, "……") || !strings.HasPrefix(edgeText, "过来，") {
		t.Fatalf("FormatEdgeNaturalSpeechText unexpected cadence: %q", edgeText)
	}

	// 2. Grok expressive text covers lively/poised/cyber breath cues cleanly.
	if got := voice.FormatGrokExpressiveText("doubao", "哈哈今天真有意思呀！"); !strings.Contains(got, "[giggle]") {
		t.Fatalf("expected lively giggle cue, got %q", got)
	}
	if got := voice.FormatGrokExpressiveText("gmei", "呵，这局让我来看看。"); !strings.Contains(got, "[pause]") {
		t.Fatalf("expected poised pause cue, got %q", got)
	}

	// 3. Private persona pack applies voiceProfile, catchphrases, and presetVideos together.
	rt := newIdleRuntime(t)
	defer rt.Close()

	tmpRoot := t.TempDir()
	mediaDir := filepath.Join(tmpRoot, "media")
	packsDir := filepath.Join(tmpRoot, "persona-packs")
	if err := os.MkdirAll(mediaDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(packsDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mediaDir, "custom_showcase.mp4"), []byte("mp4-bytes"), 0o640); err != nil {
		t.Fatal(err)
	}
	rt.mediaDir = mediaDir
	rt.configStore.mediaDir = mediaDir

	packDoc := map[string]any{
		"personaId": "nova-lab",
		"name":      "Nova",
		"voiceProfile": map[string]any{
			"edgeVoice":       "en-US-AvaMultilingualNeural",
			"edgeRate":        "-3%",
			"edgePitch":       "-3Hz",
			"grokVoice":       "una",
			"grokPauseStyle":  "cyber",
			"geminiVoice":     "Kore",
			"geminiStyleHint": "冷静精准的虚拟架构师女声：",
		},
		"catchphrases": []string{"系统已接管", "权限不足"},
		"presetVideos": []map[string]any{
			{
				"id":          "nova-showcase-1",
				"title":       "赛博巡检变装",
				"triggers":    []string{"变装大片", "赛博变装"},
				"storageName": "custom_showcase.mp4",
				"caption":     "协议已切换。",
			},
		},
	}
	packBytes, _ := json.Marshal(packDoc)
	packFile := filepath.Join(packsDir, "nova-lab.json")
	if err := os.WriteFile(packFile, packBytes, 0o640); err != nil {
		t.Fatal(err)
	}

	if err := rt.applyPrivatePersonaPackFile(packFile); err != nil {
		t.Fatalf("applyPrivatePersonaPackFile failed: %v", err)
	}

	// Check dynamic voice override + DB companion_persona_voices persistence.
	prof := voice.DefaultPersonaVoiceProfile("nova-lab")
	if prof.EdgeVoice != "en-US-AvaMultilingualNeural" || prof.GrokPauseStyle != "cyber" {
		t.Fatalf("expected private voice override, got %+v", prof)
	}
	savedVoice, found, err := rt.configStore.getPersonaVoiceSetting("nova-lab")
	if err != nil || !found || savedVoice.VoiceID != "en-US-AvaMultilingualNeural" {
		t.Fatalf("expected companion_persona_voices saved, found=%v rec=%+v err=%v", found, savedVoice, err)
	}

	// Check catchphrases applied to persona_runtime_profiles.
	rtProf, err := rt.configStore.personaRuntimeProfile("nova-lab")
	if err != nil || len(rtProf.Catchphrases) != 2 || rtProf.Catchphrases[0] != "系统已接管" {
		t.Fatalf("expected private pack catchphrases, got %+v err=%v", rtProf.Catchphrases, err)
	}

	// Check preset video registered and deliverable.
	reply, ok := rt.tryServePresetVideo(context.Background(), runRecord{
		PersonaID:       "nova-lab",
		ConversationRef: "webchat:test",
	}, "来一条赛博变装大片", false)
	if !ok || len(reply.Attachments) != 1 || reply.Attachments[0].Name != "custom_showcase.mp4" {
		t.Fatalf("expected private pack preset video served, ok=%v reply=%+v", ok, reply)
	}
}
