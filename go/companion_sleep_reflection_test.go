package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestCoreMemoryBlocksEncryptionCapAndPrompt(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()

	longText := strings.Repeat("爱喝冰美式和乌龙茶，", 45)
	saved, err := rt.configStore.upsertCoreMemoryBlock("doubao", coreBlockOwnerPortrait, longText)
	if err != nil {
		t.Fatal(err)
	}
	if len([]rune(saved.Content)) > maxCoreBlockRunes {
		t.Fatalf("expected core block capped at %d runes, got %d", maxCoreBlockRunes, len([]rune(saved.Content)))
	}
	if saved.Version != 1 {
		t.Fatalf("expected version 1, got %d", saved.Version)
	}

	// Verify encryption in SQLite when AEAD is enabled on store.
	if rt.configStore.aead != nil {
		var raw string
		if err := rt.configStore.db.QueryRow(`SELECT content FROM companion_core_blocks WHERE persona_id='doubao' AND block_key=?`, coreBlockOwnerPortrait).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		if raw != "" {
			t.Fatalf("expected plaintext column empty when AEAD enabled, got %q", raw)
		}
	}

	section := rt.configStore.compileCoreMemoryPromptSection("doubao")
	if !strings.Contains(section, "主人侧写") || !strings.Contains(section, "爱喝冰美式") {
		t.Fatalf("unexpected compiled core memory section: %q", section)
	}
}

func TestMemorySalienceEbbinghausDecayAndPinnedRetention(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	old := now.Add(-45 * 24 * time.Hour).Format(time.RFC3339Nano)

	pinned := relationshipMemoryRecord{
		ID: "m1", Category: "preference", Title: "常规偏好", Content: "喜欢安静",
		Pinned: true, UpdatedAt: old,
	}
	milestone := relationshipMemoryRecord{
		ID: "m2", Category: "milestone", Title: "相识纪念日", Content: "每年十月",
		Pinned: false, UpdatedAt: old,
	}
	stale := relationshipMemoryRecord{
		ID: "m3", Category: "recent", Title: "昨天加班", Content: "临时加班到九点",
		Pinned: false, UpdatedAt: old,
	}

	if s := effectiveMemorySalience(pinned, now); s != 1.0 {
		t.Fatalf("pinned salience = %.2f, want 1.0", s)
	}
	if s := effectiveMemorySalience(milestone, now); s != 1.0 {
		t.Fatalf("milestone salience = %.2f, want 1.0", s)
	}
	if s := effectiveMemorySalience(stale, now); s >= 0.4 || s < minMemorySalience {
		t.Fatalf("stale salience = %.2f, want in [%.2f, 0.40)", s, minMemorySalience)
	}
}

func TestSleepReflectionIdempotencyRollbackBackupAndAPI(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()
	rt.adminToken = managementAdminToken

	// Seed baseline block + memories.
	if _, err := rt.configStore.upsertCoreMemoryBlock("doubao", coreBlockOwnerPortrait, "叫我阿哲"); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.upsertRelationshipMemory(relationshipMemoryRecord{
		PersonaID: "doubao", Category: "preference", Title: "咖啡偏好", Content: "只喝冰美式不加糖", Importance: 4, Pinned: true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.configStore.upsertRelationshipMemory(relationshipMemoryRecord{
		PersonaID: "doubao", Category: "milestone", Title: "入驻纪念", Content: "一起调试到深夜上线", Importance: 5,
	}); err != nil {
		t.Fatal(err)
	}

	// First reflection on a date runs and updates core blocks.
	report1, err := rt.configStore.runSleepReflection(context.Background(), "doubao", "2026-12-01", false, false)
	if err != nil {
		t.Fatal(err)
	}
	if report1.Skipped || report1.Log == nil {
		t.Fatalf("expected reflection to run, got %+v", report1)
	}

	// Second run on the same date without force is idempotently skipped.
	report2, err := rt.configStore.runSleepReflection(context.Background(), "doubao", "2026-12-01", false, false)
	if err != nil {
		t.Fatal(err)
	}
	if !report2.Skipped || report2.Reason != "already_reflected_today" {
		t.Fatalf("expected idempotent skip, got %+v", report2)
	}

	blocksAfter, err := rt.configStore.listCoreMemoryBlocks("doubao")
	if err != nil {
		t.Fatal(err)
	}
	var portraitText string
	for _, b := range blocksAfter {
		if b.BlockKey == coreBlockOwnerPortrait {
			portraitText = b.Content
		}
	}
	if !strings.Contains(portraitText, "叫我阿哲") || !strings.Contains(portraitText, "冰美式") {
		t.Fatalf("expected merged portrait, got %q", portraitText)
	}

	// Backup export & import round-trip preserves coreBlocks.
	bundle, err := rt.configStore.exportCompanionBackup()
	if err != nil {
		t.Fatal(err)
	}
	if len(bundle.CoreBlocks) < 3 {
		t.Fatalf("expected coreBlocks in backup bundle, got %d", len(bundle.CoreBlocks))
	}

	// Rollback via API restores original owner_portrait.
	rec := managementRequest(t, rt, http.MethodPost, "/api/v1/relationship/reflections/"+report1.Log.ID+"/rollback", nil, "admin")
	if rec.Code != http.StatusOK {
		t.Fatalf("rollback failed: %d %s", rec.Code, rec.Body.String())
	}
	blocksRolled, err := rt.configStore.listCoreMemoryBlocks("doubao")
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range blocksRolled {
		if b.BlockKey == coreBlockOwnerPortrait && b.Content != "叫我阿哲" {
			t.Fatalf("expected rolled back content '叫我阿哲', got %q", b.Content)
		}
	}

	// Core-blocks GET & PUT API check.
	putRec := managementRequest(t, rt, http.MethodPut, "/api/v1/relationship/core-blocks/recent_arc", map[string]any{
		"personaId": "doubao",
		"content":   "这周在冲刺 v0.32",
	}, "admin")
	if putRec.Code != http.StatusOK || !strings.Contains(putRec.Body.String(), "v0.32") {
		t.Fatalf("PUT core block failed: %d %s", putRec.Code, putRec.Body.String())
	}
	getRec := managementRequest(t, rt, http.MethodGet, "/api/v1/relationship/core-blocks?personaId=doubao", nil, "admin")
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET core blocks failed: %d", getRec.Code)
	}
	var listed struct {
		Data struct {
			Items []companionCoreBlock `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(getRec.Body.Bytes(), &listed); err != nil || len(listed.Data.Items) != 3 {
		t.Fatalf("decode core blocks = %v items=%d", err, len(listed.Data.Items))
	}
}
