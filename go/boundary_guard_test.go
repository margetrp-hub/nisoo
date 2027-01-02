package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestBrainSyncLayerBoundaryRatchet enforces the three-layer data boundary defined in docs/BOUNDARIES.md §4.
// Every table in brainSyncTables must be explicitly classified into one of:
//   - brain (canonical synced tables)
//   - presentation (chit-chat layer; tracked as TECH-DEBT D6 to move into an opt-in sync group)
//   - knownLegacyExecutionLeak (TECH-DEBT D1; ratchet only shrinks toward 0, never grows)
//
// Any new execution-layer or unclassified table entering brainSyncTables fails CI immediately.
// When a legacy leaked execution table is removed from brainSyncTables, remove it from
// knownLegacyExecutionLeak below in the same commit to lock the ratchet permanently.
func TestBrainSyncLayerBoundaryRatchet(t *testing.T) {
	t.Parallel()

	brainTables := map[string]bool{
		"personas":                   true,
		"persona_runtime_profiles":   true,
		"persona_samples":            true,
		"persona_traits":             true,
		"worldbooks":                 true,
		"worldbook_entries":          true,
		"worldbook_book_entries":     true,
		"persona_worldbook_links":    true,
		"custom_reply_styles":        true,
		"skills":                     true,
		"agent_policy_templates":     true,
		"workspace_projects":         true,
		"workspace_goals":            true,
		"project_candidate_assets":   true,
		"project_client_grants":      true,
		"workspace_budget_policies":  true,
		"knowledge_bases":            true,
		"knowledge_chunks":           true,
		"group_slang_lexicon":        true,
		"integration_settings":       true,
		"runtime_config":             true,
		"companion_sessions":         true,
		"companion_side_chats":       true,
		"relationship_memories":      true,
		"companion_core_blocks":      true,
		"companion_reminders":        true,
		"companion_vault_items":      true,
		"companion_space_settings":   true,
		"companion_persona_bonds":    true,
		"swarm_delegations":          true,
		"companion_messages":         true,
		"chat_turn_checkpoints":      true,
		"companion_reflection_logs":  true,
		"companion_party_rounds":     true,
		"persona_switch_history":     true,
		"relationship_events":        true,
		// Canonical brain tables planned to be added under TECH-DEBT D4:
		"execution_receipts":         true,
		"knowledge_documents":        true,
		"agent_memories":             true,
		"memory_revocations":         true,
		"conversation_events":        true,
		"conversation_state":         true,
		"conversation_episodes":      true,
		"member_relationship_state":  true,
		"relationship_reply_events":  true,
		"persona_dialogue_feedback":  true,
		"admin_directives":           true,
		"knowledge_candidates":       true,
		"memory_capture_queue":       true,
	}

	presentationTables := map[string]bool{
		"appearance_libraries":             true,
		"appearance_library_references":    true,
		"persona_appearance_libraries":     true,
		"persona_stickers":                 true,
		"persona_preset_photos":            true,
		"persona_preset_videos":            true,
		"persona_preset_songs":             true,
		"visual_scenes":                    true,
		"companion_director_states":        true,
		"companion_persona_voices":         true,
		"companion_homestead_rooms":        true,
		"companion_homestead_placements":   true,
		"companion_homestead_layout_state": true,
		"companion_homestead_unlocks":      true,
		"companion_studio_installs":        true,
		"companion_workshop_items":         true,
	}

	// TECH-DEBT D1 ratchet: LOCKED AT 0 execution-layer tables in brainSyncTables.
	// Never add any execution/node-local table back into brainSyncTables.
	knownLegacyExecutionLeak := map[string]bool{}

	// Execution/node-local tables that must NEVER enter brainSyncTables under any circumstance.
	forbiddenNodeLocalTables := map[string]bool{
		"provider_connections":            true,
		"provider_connection_credentials": true,
		"model_endpoints":                 true,
		"model_endpoint_connections":      true,
		"token_pool_entries":              true,
		"token_pool_slots":                true,
		"routing_pools":                   true,
		"routing_control":                 true,
		"routing_lane_profiles":           true,
		"routing_lane_locks":              true,
		"slot_model_routes":               true,
		"voice_model_routes":              true,
		"native_bot_connections":          true,
		"custom_adapter_manifests":        true,
		"tools":                           true,
		"agent_plugins":                   true,
		"mcp_servers":                     true,
		"local_codex_provider":            true,
		"local_dsh_provider":              true,
		"local_assistant_providers":       true,
		"personal_wiki_mounts":            true,
		"toolbox_settings":                true,
		"model_health":                    true,
		"model_health_samples":            true,
		"model_usage_events":              true,
		"media_quota_config":              true,
		"media_quota_usage":               true,
		"durable_jobs":                    true,
		"durable_job_checkpoints":         true,
		"durable_job_events":              true,
		"durable_job_results":             true,
		"native_dispatch_intents":         true,
		"native_context_sync":             true,
		"brain_node_meta":                 true,
		"brain_sync_peers":                true,
		"brain_sync_state":                true,
		"brain_oplog":                     true,
		"brain_dirty_tables":              true,
		"brain_sync_control":              true,
		"mobile_relay_config":             true,
		"mobile_paired_devices":           true,
		"mobile_revoked_devices":          true,
		"platform_integrations":           true,
		"notification_inbox":              true,
		"audit_events":                    true,
	}

	seen := make(map[string]bool, len(brainSyncTables))
	activeLegacyLeaks := make(map[string]bool)

	for _, spec := range brainSyncTables {
		name := strings.TrimSpace(spec.Name)
		if name == "" {
			t.Fatal("brainSyncTables contains an empty table name")
		}
		if seen[name] {
			t.Fatalf("brainSyncTables contains duplicate table %q", name)
		}
		seen[name] = true

		if forbiddenNodeLocalTables[name] {
			t.Fatalf("node-local execution table %q entered brainSyncTables; violates docs/BOUNDARIES.md §4", name)
		}
		if knownLegacyExecutionLeak[name] {
			activeLegacyLeaks[name] = true
			continue
		}
		if !brainTables[name] && !presentationTables[name] {
			t.Fatalf("unclassified table %q in brainSyncTables: classify it in docs/BOUNDARIES.md §4 and go/boundary_guard_test.go (execution/node-local tables must NOT be synced)", name)
		}
		if brainTables[name] && spec.Layer != brainSyncLayerBrain {
			t.Fatalf("canonical brain table %q must declare Layer=%q, got %q", name, brainSyncLayerBrain, spec.Layer)
		}
		if presentationTables[name] && spec.Layer != brainSyncLayerPresentation {
			t.Fatalf("presentation table %q must declare Layer=%q, got %q (TECH-DEBT D6)", name, brainSyncLayerPresentation, spec.Layer)
		}
	}

	// Verify TECH-DEBT D4: every active canonical brain table is registered in brainSyncTables.
	for requiredBrain := range brainTables {
		if !seen[requiredBrain] {
			t.Fatalf("canonical brain table %q is missing from brainSyncTables (TECH-DEBT D4)", requiredBrain)
		}
	}

	// Tighten ratchet: if any leaked execution table was fixed and removed from brainSyncTables,
	// require removing it from knownLegacyExecutionLeak so it can never regress back in.
	for leaked := range knownLegacyExecutionLeak {
		if !activeLegacyLeaks[leaked] {
			t.Errorf("ratchet ready to tighten: %q is no longer in brainSyncTables; remove it from knownLegacyExecutionLeak in go/boundary_guard_test.go (TECH-DEBT D1)", leaked)
		}
	}
}

// TestBrainSyncIntegrationAndVaultBoundaryGuard verifies the brain-policy allowlist
// for integration_settings and node-local secret isolation in the encrypted vault (TECH-DEBT D2).
func TestBrainSyncIntegrationAndVaultBoundaryGuard(t *testing.T) {
	t.Parallel()

	requiredBrainIntegrations := []string{
		"companion_policy",
		"content_boundary_policy",
		"memory_policy",
		"message_policy",
		"group_chat_policy",
		"document_policy",
		dailyTheaterPolicyIntegrationKey,
		partnerPolicySettingID,
	}
	for _, id := range requiredBrainIntegrations {
		if brainShouldSkipRow("integration_settings", map[string]any{"id": id}) {
			t.Fatalf("brain policy %q must be allowed in brain sync", id)
		}
	}

	mustSkipNodeLocalIntegrations := []string{
		"mobile_relay_config",
		"channel_runtime",
		"qq_official",
		"napcat",
		"telegram_bot",
		"feishu_bot",
		"discord_bot",
		"wecom_bot",
		"provider_policy",
		"grok_policy",
		"bot2api_gateway",
		"retrieval_policy",
		"search_policy",
		"system_env_policy",
		"ops_policy",
		"affiliate_policy",
		"notify_policy",
		"image_policy",
		"media_policy",
		"voice_policy",
		"persona_idol_tuning_v17",
	}
	for _, id := range mustSkipNodeLocalIntegrations {
		if !brainShouldSkipRow("integration_settings", map[string]any{"id": id}) {
			t.Fatalf("node-local integration %q must be skipped by brain sync (docs/BOUNDARIES.md §4)", id)
		}
	}

	mustBlockVaultKeys := []string{
		"ADMIN_TOKEN",
		"ERDAI_ADMIN_TOKEN",
		"NISOO_ADMIN_TOKEN",
		"ADMIN_PASSWORD",
		"MOBILE_API_TOKEN",
		"RUNTIME_IDENTITY_SECRET",
		"RUN_ENCRYPTION_KEY",
		"NISOO_SYNC_PEER_ALPHA",
		"ERDAI_RUNTIME_TOKEN",
		"NISOO_RUNTIME_TOKEN",
		"ERDAI_LOCAL_SEMANTIC_KEY",
		"ERDAI_MEDIA_CHECK_TOKEN",
		"ERDAI_OHLAO_WATCH_MCP_TOKEN",
		"ERDAI_OPS_TOKEN",
		"ERDAI_QQ_SECRET",
		"ERDAI_FEISHU_APP_SECRET",
		"ERDAI_TELEGRAM_BOT_TOKEN",
		"ERDAI_DISCORD_BOT_TOKEN",
		"ERDAI_ONEBOT_TOKEN",
	}
	for _, key := range mustBlockVaultKeys {
		if brainSyncVaultKeyAllowed(key) {
			t.Fatalf("node-local secret %q must NOT be allowed in encrypted brain sync vault", key)
		}
	}
	for _, allowed := range []string{"NISOO_BOT2API_API_KEY", "ERDAI_MODEL_API_KEY", "ERDAI_GEMINI_API_KEY"} {
		if !brainSyncVaultKeyAllowed(allowed) {
			t.Fatalf("partner/model API key %q should remain allowed in encrypted brain sync vault", allowed)
		}
	}
}

// TestNoStaleErdaiRuntimeVersionInScriptsAndCI guards against TECH-DEBT S2 regressions where
// build/release scripts or GitHub Actions reference the retired erdaiRuntimeVersion symbol.
func TestNoStaleErdaiRuntimeVersionInScriptsAndCI(t *testing.T) {
	t.Parallel()
	repoRoot := filepath.Clean("..")

	scanDirs := []string{"scripts", filepath.Join(".github", "workflows")}
	for _, relDir := range scanDirs {
		dirPath := filepath.Join(repoRoot, relDir)
		err := filepath.WalkDir(dirPath, func(path string, d os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				return nil
			}
			raw, readErr := os.ReadFile(path)
			if readErr != nil {
				return readErr
			}
			if strings.Contains(string(raw), "erdaiRuntimeVersion") {
				t.Errorf("stale identifier erdaiRuntimeVersion found in %s; use nisooRuntimeVersion", path)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", relDir, err)
		}
	}
}

// TestBoundaryAndNamingDocsConsistent ensures docs/BOUNDARIES.md, docs/TECH-DEBT.md,
// docs/NAMING.md, and CONTEXT.md remain present, aligned, and free of retired defaults.
func TestBoundaryAndNamingDocsConsistent(t *testing.T) {
	t.Parallel()
	repoRoot := filepath.Clean("..")

	readDoc := func(rel string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(repoRoot, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		s := strings.TrimSpace(string(b))
		if s == "" {
			t.Fatalf("%s is empty", rel)
		}
		return s
	}

	boundaries := readDoc("docs/BOUNDARIES.md")
	techDebt := readDoc("docs/TECH-DEBT.md")
	naming := readDoc("docs/NAMING.md")
	ctxDoc := readDoc("CONTEXT.md")

	for _, marker := range []string{"**伙伴**", "**干活 / 闲聊**", "**工作**", "TurnMode", "go/boundary_guard_test.go", "go/webui/tests/css-ratchet.mjs"} {
		if !strings.Contains(boundaries, marker) {
			t.Fatalf("docs/BOUNDARIES.md missing required contract marker %q", marker)
		}
	}
	for _, marker := range []string{"BOUNDARIES.md", "## P0", "## P1", "## P2"} {
		if !strings.Contains(techDebt, marker) {
			t.Fatalf("docs/TECH-DEBT.md missing required section/reference %q", marker)
		}
	}
	for _, marker := range []string{"docs/BOUNDARIES.md", "docs/TECH-DEBT.md", "docs/NAMING.md", "三大用户名词"} {
		if !strings.Contains(ctxDoc, marker) {
			t.Fatalf("CONTEXT.md missing required reference %q", marker)
		}
	}
	for _, forbidden := range []string{"Default Companion | **阿栖**", "Full Brand Signature | **Nisoo · 阿栖**", "go/webui/src/lib/consoleNav.ts"} {
		if strings.Contains(naming, forbidden) {
			t.Fatalf("docs/NAMING.md resurrected retired default %q", forbidden)
		}
	}

	// Verify guard files cited in docs/BOUNDARIES.md actually exist.
	for _, rel := range []string{
		"go/boundary_guard_test.go",
		"go/version_and_license_guard_test.go",
		"go/webui/tests/css-ratchet.mjs",
	} {
		if _, err := os.Stat(filepath.Join(repoRoot, rel)); err != nil {
			t.Fatalf("guard path cited in docs/BOUNDARIES.md does not exist: %s (%v)", rel, err)
		}
	}
}

// TestCleanFreshDatabaseSeedsZeroLegacyIdols ensures a brand-new Nisoo database starts
// genuinely clean (zero hardcoded Doubao/Xiaoman/Aqi/idol-ensemble personas, samples,
// worldbooks, or persona_idol_tuning_* markers) unless NISOO_SEED_LEGACY_IDOLS=1 is set.
func TestCleanFreshDatabaseSeedsZeroLegacyIdols(t *testing.T) {
	t.Setenv("NISOO_SEED_LEGACY_IDOLS", "")
	if shouldSeedLegacyIdols() {
		t.Fatal("shouldSeedLegacyIdols() must be false when NISOO_SEED_LEGACY_IDOLS is empty")
	}
	store, err := openCoreConfigStore(filepath.Join(t.TempDir(), "clean.sqlite3"))
	if err != nil {
		t.Fatalf("openCoreConfigStore: %v", err)
	}
	defer func() { _ = store.Close() }()

	for _, check := range []struct {
		name  string
		query string
	}{
		{"personas", `SELECT COUNT(*) FROM personas`},
		{"persona_samples", `SELECT COUNT(*) FROM persona_samples`},
		{"worldbook_entries", `SELECT COUNT(*) FROM worldbook_entries`},
		{"idol_tuning_markers", `SELECT COUNT(*) FROM integration_settings WHERE id LIKE 'persona_idol_tuning_%'`},
	} {
		var n int
		if qErr := store.db.QueryRow(check.query).Scan(&n); qErr != nil {
			t.Fatalf("%s query failed: %v", check.name, qErr)
		}
		if n != 0 {
			t.Fatalf("fresh DB must have 0 %s, got %d (legacy idol auto-seed leaked!)", check.name, n)
		}
	}
	var activePersona string
	_ = store.db.QueryRow(`SELECT COALESCE(active_persona_id, '') FROM runtime_config WHERE id = 1`).Scan(&activePersona)
	if activePersona != "" {
		t.Fatalf("fresh DB active_persona_id must be empty, got %q", activePersona)
	}

	// Regression guard: importing ONLY hajimi and reopening the DB must NEVER
	// trigger seedIdolPersonaTuningAll or resurrect luna-lab / other legacy idols.
	dbPath := store.dbPath
	if _, err := store.db.Exec(
		`INSERT INTO personas (id, namespace, name, description, created_at, updated_at) VALUES ('hajimi', 'default', '哈吉米', 'desc', '2026-12-31T00:00:00Z', '2026-12-31T00:00:00Z')`,
	); err != nil {
		t.Fatalf("insert hajimi: %v", err)
	}
	_ = store.Close()

	reopened, err := openCoreConfigStore(dbPath)
	if err != nil {
		t.Fatalf("reopen clean DB after hajimi import: %v", err)
	}
	defer func() { _ = reopened.Close() }()

	rows, err := reopened.db.Query(`SELECT id FROM personas ORDER BY id`)
	if err != nil {
		t.Fatalf("query personas after reopen: %v", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	if len(ids) != 1 || ids[0] != "hajimi" {
		t.Fatalf("reopening DB with hajimi resurrected legacy personas: %v", ids)
	}
}

// TestNoDirectLegacyErdaiEnvReads enforces TECH-DEBT D10: all production Go code
// in go/*.go must read NISOO_* via nisooEnv()/envOr()/lookupCredentialEnv() rather
// than calling os.Getenv("ERDAI_...") / os.Setenv("ERDAI_...") directly.
func TestNoDirectLegacyErdaiEnvReads(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read go dir: %v", err)
	}
	re := regexp.MustCompile(`\b(os\.Getenv|os\.LookupEnv|os\.Setenv|envOr|getenv)\("ERDAI_`)
	var violations []string
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		data, rErr := os.ReadFile(name)
		if rErr != nil {
			t.Fatalf("read %s: %v", name, rErr)
		}
		for _, m := range re.FindAllString(string(data), -1) {
			violations = append(violations, name+": "+m)
		}
	}
	if len(violations) > 0 {
		t.Fatalf("direct legacy ERDAI_* env reads found in production Go code (use nisooEnv instead): %v", violations)
	}
}
