package main

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"nisoo-core/internal/relaye2e"
)

const (
	brainSyncStatusPath      = "/api/v1/brain-sync/status"
	brainSyncNodePath        = "/api/v1/brain-sync/node"
	brainSyncPeersPath       = "/api/v1/brain-sync/peers"
	brainSyncPeersPrefix     = "/api/v1/brain-sync/peers/"
	brainSyncNowPath         = "/api/v1/brain-sync/sync-now"
	brainSyncChangesPath     = "/api/v1/brain-sync/changes"
	brainSyncPairQRPath      = "/api/v1/brain-sync/pairing-qr"
	brainSyncProtocolVer     = "nisoo-brain-sync-v1"
	brainSyncPeerFetchHeader = "X-Nisoo-Peer-Fetch"
	maxBrainPeerMediaBytes   = 25 << 20
	brainSyncMaxBatch    = 400
)

type brainSyncTableSpec struct {
	Name       string
	Layer      string // "brain" (mandatory) | "presentation" (opt-in chit-chat/visual group, TECH-DEBT D6)
	AppendOnly bool
}

const (
	brainSyncLayerBrain        = "brain"
	brainSyncLayerPresentation = "presentation"
)

func (s brainSyncTableSpec) isPresentation() bool {
	return s.Layer == brainSyncLayerPresentation
}

// brainSyncTables lists every user-visible brain & optional presentation table synced across
// Cloud, Desktop, and Mobile nodes (docs/BOUNDARIES.md §4; TECH-DEBT D4 & D6).
// All node-local execution/topology tables (provider_connections, model_endpoints,
// routing_*, token_pool_*, native_bot_connections, custom_adapter_manifests, tools,
// agent_plugins, mcp_servers, local_*_provider, platform_integrations, model_health,
// audit_events, brain_sync_*, brain_dirty_tables, brain_sync_control, nisoo.lock)
// are strictly excluded so each node keeps its own physical execution layer.
var brainSyncTables = []brainSyncTableSpec{
	// 1. Canonical Brain: Roles, Partners, Profiles, Samples, Worldbooks, Styles
	{Name: "personas", Layer: brainSyncLayerBrain},
	{Name: "persona_runtime_profiles", Layer: brainSyncLayerBrain},
	{Name: "persona_samples", Layer: brainSyncLayerBrain},
	{Name: "persona_traits", Layer: brainSyncLayerBrain},
	{Name: "worldbooks", Layer: brainSyncLayerBrain},
	{Name: "worldbook_entries", Layer: brainSyncLayerBrain},
	{Name: "worldbook_book_entries", Layer: brainSyncLayerBrain},
	{Name: "persona_worldbook_links", Layer: brainSyncLayerBrain},
	{Name: "custom_reply_styles", Layer: brainSyncLayerBrain},
	// 2. Canonical Brain: Skills, Policies & Directives
	{Name: "skills", Layer: brainSyncLayerBrain},
	{Name: "agent_policy_templates", Layer: brainSyncLayerBrain},
	{Name: "admin_directives", Layer: brainSyncLayerBrain},
	// 3. Canonical Brain: Projects, Knowledge, Brain Policies & Runtime Active Pointer
	{Name: "workspace_projects", Layer: brainSyncLayerBrain},
	{Name: "workspace_goals", Layer: brainSyncLayerBrain},
	{Name: "project_candidate_assets", Layer: brainSyncLayerBrain},
	{Name: "project_client_grants", Layer: brainSyncLayerBrain},
	{Name: "workspace_budget_policies", Layer: brainSyncLayerBrain},
	{Name: "knowledge_bases", Layer: brainSyncLayerBrain},
	{Name: "knowledge_documents", Layer: brainSyncLayerBrain},
	{Name: "knowledge_chunks", Layer: brainSyncLayerBrain},
	{Name: "knowledge_candidates", Layer: brainSyncLayerBrain},
	{Name: "group_slang_lexicon", Layer: brainSyncLayerBrain},
	{Name: "integration_settings", Layer: brainSyncLayerBrain},
	{Name: "runtime_config", Layer: brainSyncLayerBrain},
	// 4. Canonical Brain: Sessions, Memories, Revocations, Governance Receipts, Work Ledger
	{Name: "companion_sessions", Layer: brainSyncLayerBrain},
	{Name: "companion_side_chats", Layer: brainSyncLayerBrain},
	{Name: "relationship_memories", Layer: brainSyncLayerBrain},
	{Name: "agent_memories", Layer: brainSyncLayerBrain},
	{Name: "memory_revocations", Layer: brainSyncLayerBrain},
	{Name: "memory_capture_queue", Layer: brainSyncLayerBrain},
	{Name: "conversation_state", Layer: brainSyncLayerBrain},
	{Name: "conversation_episodes", Layer: brainSyncLayerBrain},
	{Name: "member_relationship_state", Layer: brainSyncLayerBrain},
	{Name: "companion_core_blocks", Layer: brainSyncLayerBrain},
	{Name: "companion_reminders", Layer: brainSyncLayerBrain},
	{Name: "companion_vault_items", Layer: brainSyncLayerBrain},
	{Name: "companion_space_settings", Layer: brainSyncLayerBrain},
	{Name: "companion_persona_bonds", Layer: brainSyncLayerBrain},
	{Name: "swarm_delegations", Layer: brainSyncLayerBrain},
	{Name: "execution_receipts", Layer: brainSyncLayerBrain},
	// 5. Canonical Brain: Append-only timelines (offline chats/events across all 3 devices merge losslessly)
	{Name: "companion_messages", Layer: brainSyncLayerBrain, AppendOnly: true},
	{Name: "chat_turn_checkpoints", Layer: brainSyncLayerBrain, AppendOnly: true},
	{Name: "companion_reflection_logs", Layer: brainSyncLayerBrain, AppendOnly: true},
	{Name: "companion_party_rounds", Layer: brainSyncLayerBrain, AppendOnly: true},
	{Name: "persona_switch_history", Layer: brainSyncLayerBrain, AppendOnly: true},
	{Name: "relationship_events", Layer: brainSyncLayerBrain, AppendOnly: true},
	{Name: "conversation_events", Layer: brainSyncLayerBrain, AppendOnly: true},
	{Name: "relationship_reply_events", Layer: brainSyncLayerBrain, AppendOnly: true},
	{Name: "persona_dialogue_feedback", Layer: brainSyncLayerBrain, AppendOnly: true},
	// 6. Optional Presentation / Chit-Chat Layer (TECH-DEBT D6: skipped when peer.SyncPresentation == false)
	{Name: "appearance_libraries", Layer: brainSyncLayerPresentation},
	{Name: "appearance_library_references", Layer: brainSyncLayerPresentation},
	{Name: "persona_appearance_libraries", Layer: brainSyncLayerPresentation},
	{Name: "persona_stickers", Layer: brainSyncLayerPresentation},
	{Name: "persona_preset_photos", Layer: brainSyncLayerPresentation},
	{Name: "persona_preset_videos", Layer: brainSyncLayerPresentation},
	{Name: "persona_preset_songs", Layer: brainSyncLayerPresentation},
	{Name: "visual_scenes", Layer: brainSyncLayerPresentation},
	{Name: "companion_director_states", Layer: brainSyncLayerPresentation},
	{Name: "companion_persona_voices", Layer: brainSyncLayerPresentation},
	{Name: "companion_homestead_rooms", Layer: brainSyncLayerPresentation},
	{Name: "companion_homestead_placements", Layer: brainSyncLayerPresentation},
	{Name: "companion_homestead_layout_state", Layer: brainSyncLayerPresentation},
	{Name: "companion_homestead_unlocks", Layer: brainSyncLayerPresentation},
	{Name: "companion_studio_installs", Layer: brainSyncLayerPresentation},
	{Name: "companion_workshop_items", Layer: brainSyncLayerPresentation},
}

var brainSyncTableSpecByName = func() map[string]brainSyncTableSpec {
	m := make(map[string]brainSyncTableSpec, len(brainSyncTables))
	for _, spec := range brainSyncTables {
		m[spec.Name] = spec
	}
	return m
}()

// brainSyncAllowedIntegrationIDs is the explicit brain-policy allowlist for
// integration_settings (TECH-DEBT D2, docs/BOUNDARIES.md §4). Every other ID
// (node-local channel_runtime, provider_policy, grok_policy, bot2api_gateway,
// retrieval_policy, search_policy, system_env_policy, ops_policy, voice_policy,
// image_policy, migration markers, etc.) stays strictly node-local.
var brainSyncAllowedIntegrationIDs = map[string]bool{
	"companion_policy":               true,
	"content_boundary_policy":        true,
	"memory_policy":                  true,
	"message_policy":                 true,
	"group_chat_policy":              true,
	"document_policy":                true,
	dailyTheaterPolicyIntegrationKey: true,
	partnerPolicySettingID:           true,
	uiPreferencesIntegrationID:       true,
}

type brainNodeInfo struct {
	NodeID       string   `json:"nodeId"`
	NodeName     string   `json:"nodeName"`
	NodeKind     string   `json:"nodeKind"` // desktop | cloud | mobile
	Capabilities []string `json:"capabilities"`
	Version      string   `json:"version"`
	SchemaVer    int      `json:"schemaVersion"`
	HeadSeq      int64    `json:"headSeq"`
}

type brainSyncPeer struct {
	ID                 string   `json:"id"`
	Name               string   `json:"name"`
	BaseURL            string   `json:"baseUrl"`
	TokenRef           string   `json:"tokenRef"`
	TokenReady         bool     `json:"tokenReady"`
	Mode               string   `json:"mode"` // bidirectional | pull_only | push_only
	SyncVault          bool     `json:"syncVault"`
	SyncPresentation   bool     `json:"syncPresentation"`
	AutoSync           bool     `json:"autoSync"`
	IntervalSec        int      `json:"intervalSec"`
	Enabled            bool     `json:"enabled"`
	RemoteNodeID       string   `json:"remoteNodeId,omitempty"`
	RemoteNodeName     string   `json:"remoteNodeName,omitempty"`
	RemoteNodeKind     string   `json:"remoteNodeKind,omitempty"`
	RemoteCapabilities []string `json:"remoteCapabilities,omitempty"`
	LastPulledSeq      int64    `json:"lastPulledSeq"`
	LastPushedSeq      int64    `json:"lastPushedSeq"`
	LastSyncAt         string   `json:"lastSyncAt,omitempty"`
	LastStatus         string   `json:"lastStatus,omitempty"` // ok | error | idle
	LastError          string   `json:"lastError,omitempty"`
	LastApplied        int      `json:"lastApplied"`
	LastPushed         int      `json:"lastPushed"`
	UpdatedAt          string   `json:"updatedAt,omitempty"`
}

type brainOpRecord struct {
	Seq          int64           `json:"seq"`
	OpID         string          `json:"opId"`
	OriginNodeID string          `json:"originNodeId"`
	TableName    string          `json:"table"`
	PKJSON       string          `json:"pk"`
	OpKind       string          `json:"op"` // upsert | delete
	UpdatedAt    string          `json:"updatedAt"`
	ContentHash  string          `json:"hash"`
	Payload      json.RawMessage `json:"payload,omitempty"`
	CreatedAt    string          `json:"createdAt"`
}

type brainVaultEnvelope struct {
	Alg        string `json:"alg"`        // aes-256-gcm
	NonceB64   string `json:"nonce"`      // 12 bytes base64
	CipherB64  string `json:"ciphertext"` // encrypted JSON map[string]string
	EntryCount int    `json:"entryCount"`
	UpdatedAt  string `json:"updatedAt"`
}

type brainSyncChangesResponse struct {
	Protocol      string              `json:"protocol"`
	Node          brainNodeInfo       `json:"node"`
	HeadSeq       int64               `json:"headSeq"`
	HasMore       bool                `json:"hasMore"`
	Ops           []brainOpRecord     `json:"ops"`
	VaultEnvelope *brainVaultEnvelope `json:"vaultEnvelope,omitempty"`
}

type brainSyncPushRequest struct {
	Protocol      string              `json:"protocol"`
	Node          brainNodeInfo       `json:"node"`
	Ops           []brainOpRecord     `json:"ops"`
	VaultEnvelope *brainVaultEnvelope `json:"vaultEnvelope,omitempty"`
}

type brainSyncPushResult struct {
	Protocol         string        `json:"protocol"`
	Node             brainNodeInfo `json:"node"`
	HeadSeq          int64         `json:"headSeq"`
	Applied          int           `json:"applied"`
	Skipped          int           `json:"skipped"`
	Deleted          int           `json:"deleted"`
	FKOrphansCleaned int           `json:"fkOrphansCleaned,omitempty"`
	VaultMerged      int           `json:"vaultMerged"`
}

type brainSyncRunSummary struct {
	PeerID           string `json:"peerId"`
	PeerName         string `json:"peerName"`
	OK               bool   `json:"ok"`
	Pulled           int    `json:"pulled"`
	Applied          int    `json:"applied"`
	Pushed           int    `json:"pushed"`
	FKOrphansCleaned int    `json:"fkOrphansCleaned,omitempty"`
	VaultMerged      int    `json:"vaultMerged"`
	LatencyMs        int    `json:"latencyMs"`
	Error            string `json:"error,omitempty"`
	SyncedAt         string `json:"syncedAt"`
}

type brainSyncColumnMeta struct {
	Name   string
	Type   string
	PKPos  int
	IsBlob bool
}

type brainSyncTableSchema struct {
	Name       string
	Columns    []brainSyncColumnMeta
	ColSet     map[string]brainSyncColumnMeta
	PKColumns  []string
	HasUpdated bool
	HasCreated bool
}

type brainSyncManager struct {
	mu                sync.Mutex
	dirty             atomic.Bool
	dirtyCh           chan struct{}
	lastSyncDone      atomic.Int64
	hlcMu             sync.Mutex
	hlcPhysicalMs     int64
	hlcLogical        uint32
	installedTriggers map[string]bool
	lastScannedTables int
}

func (a *AgentRuntime) getBrainSync() *brainSyncManager {
	a.brainSyncOnce.Do(func() {
		a.brainSync = &brainSyncManager{
			dirtyCh:           make(chan struct{}, 1),
			installedTriggers: map[string]bool{},
		}
	})
	return a.brainSync
}

// nextHLC generates a monotonic Hybrid Logical Clock stamp "<16-digit unixMs>-<4-digit logical>-<nodeId>"
// so conflict ordering is immune to clock jitter and string-format skew (TECH-DEBT D5).
func (m *brainSyncManager) nextHLC(nodeID string) string {
	m.hlcMu.Lock()
	defer m.hlcMu.Unlock()
	nowMs := time.Now().UTC().UnixMilli()
	if nowMs > m.hlcPhysicalMs {
		m.hlcPhysicalMs = nowMs
		m.hlcLogical = 0
	} else {
		m.hlcLogical++
	}
	cleanNode := strings.TrimSpace(nodeID)
	if cleanNode == "" {
		cleanNode = "local"
	}
	return fmt.Sprintf("%016d-%04d-%s", m.hlcPhysicalMs, m.hlcLogical, cleanNode)
}

// observeHLC advances the local HLC upon receiving a remote timestamp (HLC or RFC3339)
// so causal follow-up edits on this node always sort strictly after the remote edit.
func (m *brainSyncManager) observeHLC(remoteTS string) {
	remNs, remLog, _, ok := parseBrainTimestamp(remoteTS)
	if !ok {
		return
	}
	remMs := remNs / int64(time.Millisecond)
	m.hlcMu.Lock()
	defer m.hlcMu.Unlock()
	nowMs := time.Now().UTC().UnixMilli()
	maxPhys := nowMs
	if m.hlcPhysicalMs > maxPhys {
		maxPhys = m.hlcPhysicalMs
	}
	if remMs > maxPhys {
		maxPhys = remMs
	}
	switch {
	case maxPhys == m.hlcPhysicalMs && maxPhys == remMs:
		if remLog > m.hlcLogical {
			m.hlcLogical = remLog + 1
		} else {
			m.hlcLogical++
		}
	case maxPhys == m.hlcPhysicalMs:
		m.hlcLogical++
	case maxPhys == remMs:
		m.hlcPhysicalMs = maxPhys
		m.hlcLogical = remLog + 1
	default:
		m.hlcPhysicalMs = maxPhys
		m.hlcLogical = 0
	}
}

// parseBrainTimestamp parses either a canonical HLC string ("<16d ms>-<4d logical>-<node>")
// or an RFC3339 / RFC3339Nano / SQLite datetime string into UTC nanoseconds + logical counter.
func parseBrainTimestamp(raw string) (wallNs int64, logical uint32, nodeTie string, ok bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, 0, "", false
	}
	// Canonical HLC: 16 digits + '-' + 4 digits + '-' + nodeId
	if len(s) >= 22 && s[16] == '-' && s[21] == '-' {
		ms, err1 := strconv.ParseInt(s[:16], 10, 64)
		lg, err2 := strconv.ParseUint(s[17:21], 10, 32)
		if err1 == nil && err2 == nil {
			return ms * int64(time.Millisecond), uint32(lg), s[22:], true
		}
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05.999999999", "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC().UnixNano(), 0, "", true
		}
	}
	return 0, 0, "", false
}

// NotifyBrainMutated signals the seamless background sync loop that local brain
// state changed so enabled peers sync within a few seconds automatically.
func (a *AgentRuntime) NotifyBrainMutated() {
	if a == nil {
		return
	}
	mgr := a.getBrainSync()
	mgr.dirty.Store(true)
	select {
	case mgr.dirtyCh <- struct{}{}:
	default:
	}
}

func detectLocalBrainNodeKind() string {
	if isTruthyEnvFlag("NISOO_ANDROID_MODE") || isTruthyEnvFlag("NISOO_MOBILE_MODE") {
		return "mobile"
	}
	if isTruthyEnvFlag("ERDAI_DESKTOP_MODE") || isTruthyEnvFlag("NISOO_DESKTOP_MODE") {
		return "desktop"
	}
	return "cloud"
}

func defaultCapabilitiesForNodeKind(kind string) []string {
	switch kind {
	case "desktop":
		return []string{"offline_standalone", "local_fs", "cli_agents", "2.5d_stage"}
	case "mobile":
		return []string{"offline_standalone", "voice_capture", "2.5d_stage", "mobile_push"}
	default:
		return []string{"24x7_hub", "channels", "cron_reminders", "bot2api_mesh"}
	}
}

func defaultNodeNameForKind(kind string) string {
	host, _ := os.Hostname()
	host = strings.TrimSpace(host)
	switch kind {
	case "mobile":
		if host != "" && !strings.EqualFold(host, "localhost") {
			return "手机 · " + truncateRunes(host, 24)
		}
		return "我的手机"
	case "desktop":
		if host != "" {
			return "电脑 · " + truncateRunes(host, 24)
		}
		return "我的电脑"
	default:
		if host != "" {
			return "云端 · " + truncateRunes(host, 24)
		}
		return "云端中枢"
	}
}

func (a *AgentRuntime) ensureBrainSyncSchema(ctx context.Context) error {
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return coreInvalid("configuration store is unavailable")
	}
	_, err := a.configStore.db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS brain_node_meta (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	node_id TEXT NOT NULL,
	node_name TEXT NOT NULL,
	node_kind TEXT NOT NULL DEFAULT 'desktop',
	capabilities_json TEXT NOT NULL DEFAULT '[]',
	updated_at TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS brain_sync_peers (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	base_url TEXT NOT NULL,
	token_ref TEXT NOT NULL,
	mode TEXT NOT NULL DEFAULT 'bidirectional' CHECK (mode IN ('bidirectional', 'pull_only', 'push_only')),
	sync_vault INTEGER NOT NULL DEFAULT 1 CHECK (sync_vault IN (0, 1)),
	sync_presentation INTEGER NOT NULL DEFAULT 1 CHECK (sync_presentation IN (0, 1)),
	auto_sync INTEGER NOT NULL DEFAULT 1 CHECK (auto_sync IN (0, 1)),
	interval_sec INTEGER NOT NULL DEFAULT 20 CHECK (interval_sec BETWEEN 5 AND 3600),
	enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
	remote_node_id TEXT NOT NULL DEFAULT '',
	remote_node_name TEXT NOT NULL DEFAULT '',
	remote_node_kind TEXT NOT NULL DEFAULT '',
	remote_capabilities_json TEXT NOT NULL DEFAULT '[]',
	last_pulled_seq INTEGER NOT NULL DEFAULT 0,
	last_pushed_seq INTEGER NOT NULL DEFAULT 0,
	last_sync_at TEXT NOT NULL DEFAULT '',
	last_status TEXT NOT NULL DEFAULT 'idle',
	last_error TEXT NOT NULL DEFAULT '',
	last_applied INTEGER NOT NULL DEFAULT 0,
	last_pushed INTEGER NOT NULL DEFAULT 0,
	updated_at TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS brain_sync_state (
	table_name TEXT NOT NULL,
	pk_json TEXT NOT NULL,
	content_hash TEXT NOT NULL,
	updated_at TEXT NOT NULL DEFAULT '',
	last_op_id TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (table_name, pk_json)
);
CREATE TABLE IF NOT EXISTS brain_oplog (
	seq INTEGER PRIMARY KEY AUTOINCREMENT,
	op_id TEXT NOT NULL UNIQUE,
	origin_node_id TEXT NOT NULL,
	table_name TEXT NOT NULL,
	pk_json TEXT NOT NULL,
	op_kind TEXT NOT NULL CHECK (op_kind IN ('upsert', 'delete')),
	updated_at TEXT NOT NULL DEFAULT '',
	content_hash TEXT NOT NULL DEFAULT '',
	payload_json TEXT NOT NULL DEFAULT '{}',
	created_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_brain_oplog_origin_seq ON brain_oplog (origin_node_id, seq);
CREATE INDEX IF NOT EXISTS idx_brain_oplog_table_pk ON brain_oplog (table_name, pk_json);
CREATE TABLE IF NOT EXISTS brain_dirty_tables (
	table_name TEXT PRIMARY KEY,
	dirty_at TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS brain_sync_control (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	suppress_triggers INTEGER NOT NULL DEFAULT 0 CHECK (suppress_triggers IN (0, 1)),
	triggers_ready INTEGER NOT NULL DEFAULT 0 CHECK (triggers_ready IN (0, 1))
);
INSERT OR IGNORE INTO brain_sync_control (id, suppress_triggers, triggers_ready) VALUES (1, 0, 0);
`)
	if err != nil {
		return err
	}
	return ensureRuntimeColumn(a.configStore.db, "brain_sync_peers", "sync_presentation", "INTEGER NOT NULL DEFAULT 1")
}

// ensureBrainSyncTriggers installs lightweight SQLite AFTER INSERT/UPDATE/DELETE
// triggers on every existing synced table so captureLocalBrainChanges only scans
// tables that actually mutated since the last sync (TECH-DEBT D5).
// Returns the list of newly instrumented tables that need an initial baseline scan.
func (a *AgentRuntime) ensureBrainSyncTriggers(ctx context.Context) ([]string, error) {
	db := a.configStore.db
	mgr := a.getBrainSync()

	existing := map[string]bool{}
	rows, err := db.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'table'`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var name string
		if rows.Scan(&name) == nil {
			existing[name] = true
		}
	}
	_ = rows.Close()

	var newlyAttached []string
	for _, spec := range brainSyncTables {
		if !existing[spec.Name] || mgr.installedTriggers[spec.Name] {
			continue
		}
		for _, event := range []struct {
			suffix string
			op     string
		}{
			{"ins", "INSERT"},
			{"upd", "UPDATE"},
			{"del", "DELETE"},
		} {
			trigName := fmt.Sprintf("trg_bsync_%s_%s", event.suffix, spec.Name)
			ddl := fmt.Sprintf(`
CREATE TRIGGER IF NOT EXISTS "%s" AFTER %s ON "%s"
WHEN COALESCE((SELECT suppress_triggers FROM brain_sync_control WHERE id = 1), 0) = 0
BEGIN
	INSERT INTO brain_dirty_tables(table_name, dirty_at)
	VALUES ('%s', strftime('%%Y-%%m-%%dT%%H:%%M:%%fZ', 'now'))
	ON CONFLICT(table_name) DO UPDATE SET dirty_at = excluded.dirty_at;
END;`, trigName, event.op, spec.Name, spec.Name)
			if _, tErr := db.ExecContext(ctx, ddl); tErr != nil {
				return nil, fmt.Errorf("install brain sync trigger %s: %w", trigName, tErr)
			}
		}
		mgr.installedTriggers[spec.Name] = true
		newlyAttached = append(newlyAttached, spec.Name)
	}
	return newlyAttached, nil
}

func (a *AgentRuntime) loadOrInitBrainNode(ctx context.Context) (brainNodeInfo, error) {
	if err := a.ensureBrainSyncSchema(ctx); err != nil {
		return brainNodeInfo{}, err
	}
	db := a.configStore.db
	var info brainNodeInfo
	var capsRaw string
	err := db.QueryRowContext(ctx, `SELECT node_id, node_name, node_kind, capabilities_json FROM brain_node_meta WHERE id = 1`).
		Scan(&info.NodeID, &info.NodeName, &info.NodeKind, &capsRaw)
	if err == sql.ErrNoRows {
		kind := detectLocalBrainNodeKind()
		nid, idErr := randomID("node")
		if idErr != nil {
			return brainNodeInfo{}, idErr
		}
		caps := defaultCapabilitiesForNodeKind(kind)
		capsBytes, _ := json.Marshal(caps)
		name := defaultNodeNameForKind(kind)
		_, insErr := db.ExecContext(ctx, `
			INSERT OR IGNORE INTO brain_node_meta (id, node_id, node_name, node_kind, capabilities_json, updated_at)
			VALUES (1, ?, ?, ?, ?, ?)
		`, nid, name, kind, string(capsBytes), mgmtNow())
		if insErr != nil {
			return brainNodeInfo{}, insErr
		}
		info = brainNodeInfo{
			NodeID:       nid,
			NodeName:     name,
			NodeKind:     kind,
			Capabilities: caps,
		}
	} else if err != nil {
		return brainNodeInfo{}, err
	} else {
		_ = json.Unmarshal([]byte(capsRaw), &info.Capabilities)
		// Keep nodeKind refreshed if runtime flags explicitly switched (e.g., copied DB to mobile/cloud)
		liveKind := detectLocalBrainNodeKind()
		if info.NodeKind == "" {
			info.NodeKind = liveKind
		}
		if len(info.Capabilities) == 0 {
			info.Capabilities = defaultCapabilitiesForNodeKind(info.NodeKind)
		}
	}
	info.Version = nisooRuntimeVersion
	info.SchemaVer = nativeCoreSchemaVersion
	_ = db.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq), 0) FROM brain_oplog`).Scan(&info.HeadSeq)
	return info, nil
}

type sqlQueryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func (a *AgentRuntime) inspectBrainTableSchema(ctx context.Context, q sqlQueryer, table string) (*brainSyncTableSchema, error) {
	if _, ok := brainSyncTableSpecByName[table]; !ok {
		return nil, fmt.Errorf("table %q not allowed in brain sync", table)
	}
	rows, err := q.QueryContext(ctx, fmt.Sprintf(`PRAGMA table_info("%s")`, table))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	schema := &brainSyncTableSchema{
		Name:   table,
		ColSet: map[string]brainSyncColumnMeta{},
	}
	type pkPair struct {
		pos  int
		name string
	}
	var pkList []pkPair
	for rows.Next() {
		var cid int
		var name, colType string
		var notnull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &colType, &notnull, &dflt, &pk); err != nil {
			continue
		}
		meta := brainSyncColumnMeta{
			Name:   name,
			Type:   strings.ToUpper(strings.TrimSpace(colType)),
			PKPos:  pk,
			IsBlob: strings.Contains(strings.ToUpper(colType), "BLOB"),
		}
		schema.Columns = append(schema.Columns, meta)
		schema.ColSet[name] = meta
		if pk > 0 {
			pkList = append(pkList, pkPair{pos: pk, name: name})
		}
		if name == "updated_at" {
			schema.HasUpdated = true
		}
		if name == "created_at" {
			schema.HasCreated = true
		}
	}
	if len(schema.Columns) == 0 || len(pkList) == 0 {
		return nil, nil
	}
	sort.Slice(pkList, func(i, j int) bool { return pkList[i].pos < pkList[j].pos })
	for _, p := range pkList {
		schema.PKColumns = append(schema.PKColumns, p.name)
	}
	return schema, nil
}

func brainEncodeCellValue(val any, isBlob bool) any {
	switch v := val.(type) {
	case nil:
		return nil
	case []byte:
		if isBlob {
			return map[string]string{"$b64": base64.StdEncoding.EncodeToString(v)}
		}
		return string(v)
	case int64:
		return v
	case float64:
		return v
	case bool:
		if v {
			return int64(1)
		}
		return int64(0)
	case string:
		return v
	case time.Time:
		return v.UTC().Format(time.RFC3339Nano)
	default:
		return fmt.Sprint(v)
	}
}

func brainDecodeCellValue(raw any, isBlob bool) any {
	switch v := raw.(type) {
	case nil:
		return nil
	case map[string]any:
		if b64, ok := v["$b64"].(string); ok {
			if decoded, err := base64.StdEncoding.DecodeString(b64); err == nil {
				return decoded
			}
		}
		b, _ := json.Marshal(v)
		return string(b)
	case json.Number:
		if i, err := v.Int64(); err == nil {
			return i
		}
		if f, err := v.Float64(); err == nil {
			return f
		}
		return v.String()
	case float64:
		if v == float64(int64(v)) {
			return int64(v)
		}
		return v
	case bool:
		if v {
			return int64(1)
		}
		return int64(0)
	case string:
		if isBlob {
			return []byte(v)
		}
		return v
	default:
		return fmt.Sprint(v)
	}
}

func brainCanonicalRowHash(payload []byte) string {
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:16])
}

func brainExtractRowTimestamp(row map[string]any) string {
	for _, k := range []string{"updated_at", "created_at"} {
		if v, ok := row[k]; ok && v != nil {
			s := strings.TrimSpace(fmt.Sprint(v))
			if s != "" {
				return s
			}
		}
	}
	return ""
}

func brainShouldSkipRow(table string, row map[string]any) bool {
	if table == "integration_settings" {
		id := strings.TrimSpace(fmt.Sprint(row["id"]))
		return !brainSyncAllowedIntegrationIDs[id]
	}
	return false
}

// captureLocalBrainChanges diffs mutated shared brain tables (tracked by
// SQLite change triggers in brain_dirty_tables, TECH-DEBT D5) against
// brain_sync_state and appends compact HLC-stamped upsert/delete ops to
// brain_oplog. Steady-state calls with no writes return in O(1) with 0 table scans.
func (a *AgentRuntime) captureLocalBrainChanges(ctx context.Context) (int, error) {
	if err := a.ensureBrainSyncSchema(ctx); err != nil {
		return 0, err
	}
	node, err := a.loadOrInitBrainNode(ctx)
	if err != nil {
		return 0, err
	}
	db := a.configStore.db
	mgr := a.getBrainSync()

	newlyAttached, err := a.ensureBrainSyncTriggers(ctx)
	if err != nil {
		return 0, err
	}

	var triggersReady int
	_ = db.QueryRowContext(ctx, `SELECT COALESCE(triggers_ready, 0) FROM brain_sync_control WHERE id = 1`).Scan(&triggersReady)

	dirtySet := map[string]bool{}
	for _, tbl := range newlyAttached {
		dirtySet[tbl] = true
	}
	if triggersReady == 0 {
		for _, spec := range brainSyncTables {
			dirtySet[spec.Name] = true
		}
	} else {
		if dRows, dErr := db.QueryContext(ctx, `SELECT table_name FROM brain_dirty_tables`); dErr == nil {
			for dRows.Next() {
				var tbl string
				if dRows.Scan(&tbl) == nil && tbl != "" {
					dirtySet[tbl] = true
				}
			}
			_ = dRows.Close()
		}
	}

	if len(dirtySet) == 0 {
		mgr.lastScannedTables = 0
		return 0, nil
	}

	// Build ordered slice of candidate specs to scan.
	candidateSpecs := make([]brainSyncTableSpec, 0, len(dirtySet))
	for _, spec := range brainSyncTables {
		if dirtySet[spec.Name] {
			candidateSpecs = append(candidateSpecs, spec)
		}
	}
	mgr.lastScannedTables = len(candidateSpecs)

	// Load existing tracked state ONLY for dirty tables: table -> pk_json -> content_hash
	tracked := map[string]map[string]string{}
	for _, spec := range candidateSpecs {
		if stRows, sErr := db.QueryContext(ctx, `SELECT pk_json, content_hash FROM brain_sync_state WHERE table_name = ?`, spec.Name); sErr == nil {
			m := map[string]string{}
			for stRows.Next() {
				var pk, h string
				if stRows.Scan(&pk, &h) == nil {
					m[pk] = h
				}
			}
			_ = stRows.Close()
			if len(m) > 0 {
				tracked[spec.Name] = m
			}
		}
	}

	type pendingOp struct {
		table     string
		pkJSON    string
		opKind    string
		updatedAt string
		hash      string
		payload   string
	}
	var pending []pendingOp
	now := mgmtNow()

	for _, spec := range candidateSpecs {
		schema, scErr := a.inspectBrainTableSchema(ctx, db, spec.Name)
		if scErr != nil || schema == nil {
			continue
		}
		colExprs := make([]string, len(schema.Columns))
		for i, c := range schema.Columns {
			colExprs[i] = `"` + c.Name + `"`
		}
		query := fmt.Sprintf(`SELECT %s FROM "%s"`, strings.Join(colExprs, ", "), spec.Name)
		rows, qErr := db.QueryContext(ctx, query)
		if qErr != nil {
			continue
		}
		prevMap := tracked[spec.Name]
		seenPKs := make(map[string]bool, len(prevMap))

		rawVals := make([]any, len(schema.Columns))
		scanPtrs := make([]any, len(schema.Columns))
		for i := range rawVals {
			scanPtrs[i] = &rawVals[i]
		}
		for rows.Next() {
			for i := range rawVals {
				rawVals[i] = nil
			}
			if rows.Scan(scanPtrs...) != nil {
				continue
			}
			rowMap := make(map[string]any, len(schema.Columns))
			for i, col := range schema.Columns {
				rowMap[col.Name] = brainEncodeCellValue(rawVals[i], col.IsBlob)
			}
			if brainShouldSkipRow(spec.Name, rowMap) {
				continue
			}
			pkMap := make(map[string]any, len(schema.PKColumns))
			for _, pkc := range schema.PKColumns {
				pkMap[pkc] = rowMap[pkc]
			}
			pkBytes, _ := json.Marshal(pkMap)
			pkStr := string(pkBytes)
			seenPKs[pkStr] = true

			payloadBytes, _ := json.Marshal(rowMap)
			hash := brainCanonicalRowHash(payloadBytes)
			if prevMap != nil && prevMap[pkStr] == hash {
				continue
			}
			// Stamp with monotonic HLC (observing row timestamp first if present)
			if rowTS := brainExtractRowTimestamp(rowMap); rowTS != "" {
				mgr.observeHLC(rowTS)
			}
			hlcTS := mgr.nextHLC(node.NodeID)
			pending = append(pending, pendingOp{
				table:     spec.Name,
				pkJSON:    pkStr,
				opKind:    "upsert",
				updatedAt: hlcTS,
				hash:      hash,
				payload:   string(payloadBytes),
			})
		}
		_ = rows.Close()

		// Detect deletions for non-append-only tables (tombstones)
		if !spec.AppendOnly && prevMap != nil {
			for pkStr := range prevMap {
				if !seenPKs[pkStr] {
					pending = append(pending, pendingOp{
						table:     spec.Name,
						pkJSON:    pkStr,
						opKind:    "delete",
						updatedAt: mgr.nextHLC(node.NodeID),
						hash:      "deleted",
						payload:   "{}",
					})
				}
			}
		}
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	for _, item := range pending {
		opID, idErr := randomID("op")
		if idErr != nil {
			return 0, idErr
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO brain_oplog (op_id, origin_node_id, table_name, pk_json, op_kind, updated_at, content_hash, payload_json, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, opID, node.NodeID, item.table, item.pkJSON, item.opKind, item.updatedAt, item.hash, item.payload, now); err != nil {
			return 0, err
		}
		if item.opKind == "delete" {
			if _, err := tx.ExecContext(ctx, `DELETE FROM brain_sync_state WHERE table_name = ? AND pk_json = ?`, item.table, item.pkJSON); err != nil {
				return 0, err
			}
		} else {
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO brain_sync_state (table_name, pk_json, content_hash, updated_at, last_op_id)
				VALUES (?, ?, ?, ?, ?)
				ON CONFLICT(table_name, pk_json) DO UPDATE SET
					content_hash = excluded.content_hash,
					updated_at = excluded.updated_at,
					last_op_id = excluded.last_op_id
			`, item.table, item.pkJSON, item.hash, item.updatedAt, opID); err != nil {
				return 0, err
			}
		}
	}

	for tbl := range dirtySet {
		_, _ = tx.ExecContext(ctx, `DELETE FROM brain_dirty_tables WHERE table_name = ?`, tbl)
	}
	if triggersReady == 0 {
		_, _ = tx.ExecContext(ctx, `UPDATE brain_sync_control SET triggers_ready = 1 WHERE id = 1`)
	}

	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return len(pending), nil
}

// brainRowNewerOrTieWins compares HLC or RFC3339 timestamps numerically in UTC
// with deterministic (logical, nodeTie, opID) tie-breaking (TECH-DEBT D5).
func brainRowNewerOrTieWins(inTS, inOpID, curTS, curOpID string) bool {
	inTS = strings.TrimSpace(inTS)
	curTS = strings.TrimSpace(curTS)
	if curTS == "" {
		return true
	}
	if inTS == "" {
		return false
	}
	inNs, inLog, inNode, inOK := parseBrainTimestamp(inTS)
	curNs, curLog, curNode, curOK := parseBrainTimestamp(curTS)
	if inOK && curOK {
		if inNs != curNs {
			return inNs > curNs
		}
		if inLog != curLog {
			return inLog > curLog
		}
		if inNode != curNode {
			return inNode > curNode
		}
		return inOpID >= curOpID
	}
	if inTS != curTS {
		return inTS > curTS
	}
	return inOpID >= curOpID
}

// applyRemoteBrainOpsFiltered transactionally merges remote ops into the local SQLite DB
// using append-only semantics for timelines, HLC LWW semantics for mutable state,
// opt-in presentation filtering (D6), trigger suppression, and post-merge PRAGMA
// foreign_key_check orphan pruning (D5).
func (a *AgentRuntime) applyRemoteBrainOpsFiltered(ctx context.Context, ops []brainOpRecord, includePresentation bool) (applied int, skipped int, deleted int, fkOrphans int, err error) {
	if len(ops) == 0 {
		return 0, 0, 0, 0, nil
	}
	if err = a.ensureBrainSyncSchema(ctx); err != nil {
		return 0, 0, 0, 0, err
	}
	// Ensure local uncommitted writes are journaled before merging remote ops
	if _, capErr := a.captureLocalBrainChanges(ctx); capErr != nil {
		return 0, 0, 0, 0, capErr
	}

	db := a.configStore.db
	mgr := a.getBrainSync()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, 0, 0, err
	}
	defer func() { _ = tx.Rollback() }()
	// Keep foreign keys enabled and defer enforcement to COMMIT so out-of-order
	// parent/child rows within a batch merge cleanly and orphans are caught before COMMIT.
	_, _ = tx.ExecContext(ctx, `PRAGMA defer_foreign_keys = ON`)
	_, _ = tx.ExecContext(ctx, `UPDATE brain_sync_control SET suppress_triggers = 1 WHERE id = 1`)

	schemaCache := map[string]*brainSyncTableSchema{}
	getSchema := func(tbl string) (*brainSyncTableSchema, error) {
		if sc, ok := schemaCache[tbl]; ok {
			return sc, nil
		}
		sc, sErr := a.inspectBrainTableSchema(ctx, tx, tbl)
		if sErr != nil {
			return nil, sErr
		}
		schemaCache[tbl] = sc
		return sc, nil
	}

	now := mgmtNow()
	touchedTables := map[string]bool{}
	for _, op := range ops {
		spec, allowed := brainSyncTableSpecByName[op.TableName]
		if !allowed || strings.TrimSpace(op.OpID) == "" || strings.TrimSpace(op.PKJSON) == "" {
			skipped++
			continue
		}
		if !includePresentation && spec.isPresentation() {
			skipped++
			continue
		}
		mgr.observeHLC(op.UpdatedAt)
		// Deduplicate already-seen op_id
		var exists int
		if qErr := tx.QueryRowContext(ctx, `SELECT 1 FROM brain_oplog WHERE op_id = ? LIMIT 1`, op.OpID).Scan(&exists); qErr == nil && exists == 1 {
			skipped++
			continue
		}
		schema, scErr := getSchema(op.TableName)
		if scErr != nil || schema == nil {
			skipped++
			continue
		}

		// Decode PK map
		decPK := json.NewDecoder(strings.NewReader(op.PKJSON))
		decPK.UseNumber()
		pkMap := map[string]any{}
		if decPK.Decode(&pkMap) != nil || len(pkMap) == 0 {
			skipped++
			continue
		}
		// Enforce row-level allowlist on inbound remote ops too (defends against older peers).
		if brainShouldSkipRow(op.TableName, pkMap) {
			skipped++
			continue
		}

		// Compare against existing tracked timestamp for LWW conflict resolution
		var curHash, curUpdated, curOpID string
		hasTracked := tx.QueryRowContext(ctx,
			`SELECT content_hash, updated_at, last_op_id FROM brain_sync_state WHERE table_name = ? AND pk_json = ?`,
			op.TableName, op.PKJSON,
		).Scan(&curHash, &curUpdated, &curOpID) == nil

		if op.OpKind == "delete" {
			if spec.AppendOnly {
				skipped++
				continue
			}
			if hasTracked && !brainRowNewerOrTieWins(op.UpdatedAt, op.OpID, curUpdated, curOpID) {
				skipped++
				continue
			}
			whereParts := make([]string, 0, len(schema.PKColumns))
			whereArgs := make([]any, 0, len(schema.PKColumns))
			validPK := true
			for _, pkc := range schema.PKColumns {
				v, ok := pkMap[pkc]
				if !ok {
					validPK = false
					break
				}
				whereParts = append(whereParts, fmt.Sprintf(`"%s" = ?`, pkc))
				whereArgs = append(whereArgs, brainDecodeCellValue(v, schema.ColSet[pkc].IsBlob))
			}
			if !validPK {
				skipped++
				continue
			}
			if _, dErr := tx.ExecContext(ctx, fmt.Sprintf(`DELETE FROM "%s" WHERE %s`, op.TableName, strings.Join(whereParts, " AND ")), whereArgs...); dErr != nil {
				skipped++
				continue
			}
			_, _ = tx.ExecContext(ctx, `DELETE FROM brain_sync_state WHERE table_name = ? AND pk_json = ?`, op.TableName, op.PKJSON)
			_, _ = tx.ExecContext(ctx, `
				INSERT OR IGNORE INTO brain_oplog (op_id, origin_node_id, table_name, pk_json, op_kind, updated_at, content_hash, payload_json, created_at)
				VALUES (?, ?, ?, ?, 'delete', ?, 'deleted', '{}', ?)
			`, op.OpID, op.OriginNodeID, op.TableName, op.PKJSON, op.UpdatedAt, firstNonEmpty(op.CreatedAt, now))
			deleted++
			touchedTables[op.TableName] = true
			continue
		}

		// Upsert operation
		decRow := json.NewDecoder(bytes.NewReader(op.Payload))
		decRow.UseNumber()
		rowMap := map[string]any{}
		if decRow.Decode(&rowMap) != nil || len(rowMap) == 0 {
			skipped++
			continue
		}
		if brainShouldSkipRow(op.TableName, rowMap) {
			skipped++
			continue
		}
		if hasTracked {
			if curHash == op.ContentHash {
				skipped++
				continue
			}
			if spec.AppendOnly {
				skipped++
				continue
			}
			if !brainRowNewerOrTieWins(op.UpdatedAt, op.OpID, curUpdated, curOpID) {
				skipped++
				continue
			}
		}

		// Filter to columns that actually exist in local schema (forward-compatible!)
		cols := make([]string, 0, len(schema.Columns))
		placeholders := make([]string, 0, len(schema.Columns))
		args := make([]any, 0, len(schema.Columns))
		updateAssigns := make([]string, 0, len(schema.Columns))
		pkSet := map[string]bool{}
		for _, pkc := range schema.PKColumns {
			pkSet[pkc] = true
		}
		for _, col := range schema.Columns {
			rawVal, ok := rowMap[col.Name]
			if !ok {
				continue
			}
			cols = append(cols, `"`+col.Name+`"`)
			placeholders = append(placeholders, "?")
			args = append(args, brainDecodeCellValue(rawVal, col.IsBlob))
			if !pkSet[col.Name] {
				updateAssigns = append(updateAssigns, fmt.Sprintf(`"%s" = excluded."%s"`, col.Name, col.Name))
			}
		}
		if len(cols) == 0 {
			skipped++
			continue
		}
		pkQuoted := make([]string, len(schema.PKColumns))
		for i, pkc := range schema.PKColumns {
			pkQuoted[i] = `"` + pkc + `"`
		}
		var sqlStmt string
		if spec.AppendOnly || len(updateAssigns) == 0 {
			sqlStmt = fmt.Sprintf(`INSERT OR IGNORE INTO "%s" (%s) VALUES (%s)`,
				op.TableName, strings.Join(cols, ", "), strings.Join(placeholders, ", "))
		} else {
			sqlStmt = fmt.Sprintf(`INSERT INTO "%s" (%s) VALUES (%s) ON CONFLICT(%s) DO UPDATE SET %s`,
				op.TableName, strings.Join(cols, ", "), strings.Join(placeholders, ", "),
				strings.Join(pkQuoted, ", "), strings.Join(updateAssigns, ", "))
		}
		if _, exErr := tx.ExecContext(ctx, sqlStmt, args...); exErr != nil {
			skipped++
			continue
		}
		// Compute local stored hash for the exact row we wrote so captureLocalBrainChanges never re-emits it
		canonicalPayload, _ := json.Marshal(rowMap)
		storedHash := firstNonEmpty(op.ContentHash, brainCanonicalRowHash(canonicalPayload))
		_, _ = tx.ExecContext(ctx, `
			INSERT INTO brain_sync_state (table_name, pk_json, content_hash, updated_at, last_op_id)
			VALUES (?, ?, ?, ?, ?)
			ON CONFLICT(table_name, pk_json) DO UPDATE SET
				content_hash = excluded.content_hash,
				updated_at = excluded.updated_at,
				last_op_id = excluded.last_op_id
		`, op.TableName, op.PKJSON, storedHash, op.UpdatedAt, op.OpID)
		_, _ = tx.ExecContext(ctx, `
			INSERT OR IGNORE INTO brain_oplog (op_id, origin_node_id, table_name, pk_json, op_kind, updated_at, content_hash, payload_json, created_at)
			VALUES (?, ?, ?, ?, 'upsert', ?, ?, ?, ?)
		`, op.OpID, op.OriginNodeID, op.TableName, op.PKJSON, op.UpdatedAt, storedHash, string(canonicalPayload), firstNonEmpty(op.CreatedAt, now))
		applied++
		touchedTables[op.TableName] = true
	}

	// TECH-DEBT D5: verify foreign key integrity after merge and prune any orphan rows
	// (e.g. child row whose parent was deleted or absent) so the DB never commits dangling FKs.
	for tbl := range touchedTables {
		if _, allowed := brainSyncTableSpecByName[tbl]; !allowed {
			continue
		}
		fkRows, fkErr := tx.QueryContext(ctx, fmt.Sprintf(`PRAGMA foreign_key_check("%s")`, tbl))
		if fkErr != nil {
			continue
		}
		type fkViolation struct {
			table string
			rowid sql.NullInt64
		}
		var viols []fkViolation
		for fkRows.Next() {
			var vTbl, parent string
			var rowid sql.NullInt64
			var fkid int
			if fkRows.Scan(&vTbl, &rowid, &parent, &fkid) == nil && rowid.Valid {
				viols = append(viols, fkViolation{table: vTbl, rowid: rowid})
			}
		}
		_ = fkRows.Close()
		if len(viols) == 0 {
			continue
		}
		sc, _ := getSchema(tbl)
		seenRowID := map[int64]bool{}
		for _, v := range viols {
			if seenRowID[v.rowid.Int64] {
				continue
			}
			seenRowID[v.rowid.Int64] = true
			// Remove matching brain_sync_state entry before deleting the orphan row so it can re-sync if parent arrives later.
			if sc != nil && len(sc.PKColumns) > 0 {
				pkCols := make([]string, len(sc.PKColumns))
				pkVals := make([]any, len(sc.PKColumns))
				pkPtrs := make([]any, len(sc.PKColumns))
				for i, pkc := range sc.PKColumns {
					pkCols[i] = `"` + pkc + `"`
					pkPtrs[i] = &pkVals[i]
				}
				if tx.QueryRowContext(ctx, fmt.Sprintf(`SELECT %s FROM "%s" WHERE rowid = ?`, strings.Join(pkCols, ", "), tbl), v.rowid.Int64).Scan(pkPtrs...) == nil {
					pkMap := make(map[string]any, len(sc.PKColumns))
					for i, pkc := range sc.PKColumns {
						pkMap[pkc] = brainEncodeCellValue(pkVals[i], sc.ColSet[pkc].IsBlob)
					}
					if pkB, mErr := json.Marshal(pkMap); mErr == nil {
						_, _ = tx.ExecContext(ctx, `DELETE FROM brain_sync_state WHERE table_name = ? AND pk_json = ?`, tbl, string(pkB))
					}
				}
			}
			if _, delErr := tx.ExecContext(ctx, fmt.Sprintf(`DELETE FROM "%s" WHERE rowid = ?`, tbl), v.rowid.Int64); delErr == nil {
				fkOrphans++
			}
		}
	}

	_, _ = tx.ExecContext(ctx, `UPDATE brain_sync_control SET suppress_triggers = 0 WHERE id = 1`)
	if err = tx.Commit(); err != nil {
		return 0, 0, 0, fkOrphans, err
	}
	return applied, skipped, deleted, fkOrphans, nil
}

// --- Seamless E2EE Credential Vault Sync (AES-256-GCM) ----------------------

func brainSyncVaultKeyAllowed(name string) bool {
	name = strings.TrimSpace(name)
	if !managedCredentialNameAllowed(name) {
		return false
	}
	upper := strings.ToUpper(name)
	// Never sync node-local admin/sync/runtime/sidecar/ops tokens or IM channel bot secrets
	// (TECH-DEBT D2, docs/BOUNDARIES.md §4). Only partner/model API keys may cross nodes.
	for _, blocked := range []string{
		"NISOO_SYNC_PEER_",
		"ADMIN_TOKEN",
		"ADMIN_PASSWORD",
		"MOBILE_API_TOKEN",
		"RUNTIME_IDENTITY_SECRET",
		"RUN_ENCRYPTION_KEY",
		"RUNTIME_TOKEN",
		"LOCAL_SEMANTIC_KEY",
		"MEDIA_CHECK_TOKEN",
		"PATCH_SIDECAR_",
		"OHLAO_WATCH_",
		"OPS_TOKEN",
		"QQ_",
		"FEISHU_",
		"LARK_",
		"TELEGRAM_",
		"DISCORD_",
		"ONEBOT_",
		"WECOM_",
	} {
		if strings.Contains(upper, blocked) {
			return false
		}
	}
	return true
}

func brainDeriveVaultAESKey(sharedSecret string) []byte {
	sum := sha256.Sum256([]byte("nisoo-brain-vault-e2ee-v1:" + strings.TrimSpace(sharedSecret)))
	return sum[:]
}

func (a *AgentRuntime) buildEncryptedVaultEnvelope(sharedSecret string) (*brainVaultEnvelope, error) {
	if strings.TrimSpace(sharedSecret) == "" {
		return nil, nil
	}
	credPath := managedCredentialPath()
	lines, exists, err := managedEnvLines(credPath)
	if err != nil || !exists {
		return nil, nil
	}
	entries := map[string]string{}
	for _, line := range lines {
		s := strings.TrimSpace(line)
		if s == "" || strings.HasPrefix(s, "#") {
			continue
		}
		k, v, ok := strings.Cut(s, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		if v == "" || !brainSyncVaultKeyAllowed(k) {
			continue
		}
		entries[k] = v
	}
	if len(entries) == 0 {
		return nil, nil
	}
	plain, err := json.Marshal(entries)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(brainDeriveVaultAESKey(sharedSecret))
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	ct := gcm.Seal(nil, nonce, plain, []byte(brainSyncProtocolVer))
	return &brainVaultEnvelope{
		Alg:        "aes-256-gcm",
		NonceB64:   base64.StdEncoding.EncodeToString(nonce),
		CipherB64:  base64.StdEncoding.EncodeToString(ct),
		EntryCount: len(entries),
		UpdatedAt:  mgmtNow(),
	}, nil
}

func (a *AgentRuntime) mergeEncryptedVaultEnvelope(env *brainVaultEnvelope, sharedSecret string) (int, error) {
	if env == nil || strings.TrimSpace(env.CipherB64) == "" || strings.TrimSpace(sharedSecret) == "" {
		return 0, nil
	}
	if !strings.EqualFold(env.Alg, "aes-256-gcm") {
		return 0, fmt.Errorf("unsupported vault cipher %q", env.Alg)
	}
	nonce, err := base64.StdEncoding.DecodeString(env.NonceB64)
	if err != nil {
		return 0, err
	}
	ct, err := base64.StdEncoding.DecodeString(env.CipherB64)
	if err != nil {
		return 0, err
	}
	block, err := aes.NewCipher(brainDeriveVaultAESKey(sharedSecret))
	if err != nil {
		return 0, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return 0, err
	}
	plain, err := gcm.Open(nil, nonce, ct, []byte(brainSyncProtocolVer))
	if err != nil {
		return 0, fmt.Errorf("vault decrypt failed: %w", err)
	}
	entries := map[string]string{}
	if err := json.Unmarshal(plain, &entries); err != nil {
		return 0, err
	}
	credPath := managedCredentialPath()
	merged := 0
	for k, v := range entries {
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if v == "" || !brainSyncVaultKeyAllowed(k) {
			continue
		}
		if cur := strings.TrimSpace(a.providerCredential(k)); cur == v {
			continue
		}
		if strings.TrimSpace(credPath) != "" {
			if wErr := updateManagedEnvFile(credPath, k, v); wErr != nil && nisooEnv("MANAGED_CREDENTIALS_FILE") != "" {
				continue
			}
		}
		a.applyManagedCredential(k, v)
		merged++
	}
	return merged, nil
}

// --- Peer Storage & Bidirectional Sync Execution ----------------------------

func (a *AgentRuntime) listBrainSyncPeers(ctx context.Context) ([]brainSyncPeer, error) {
	if err := a.ensureBrainSyncSchema(ctx); err != nil {
		return nil, err
	}
	rows, err := a.configStore.db.QueryContext(ctx, `
		SELECT id, name, base_url, token_ref, mode, sync_vault, COALESCE(sync_presentation, 1), auto_sync, interval_sec, enabled,
			remote_node_id, remote_node_name, remote_node_kind, remote_capabilities_json,
			last_pulled_seq, last_pushed_seq, last_sync_at, last_status, last_error, last_applied, last_pushed, updated_at
		FROM brain_sync_peers
		ORDER BY updated_at DESC, id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []brainSyncPeer{}
	for rows.Next() {
		var p brainSyncPeer
		var sv, sp, as, en int
		var capsRaw string
		if rows.Scan(
			&p.ID, &p.Name, &p.BaseURL, &p.TokenRef, &p.Mode, &sv, &sp, &as, &p.IntervalSec, &en,
			&p.RemoteNodeID, &p.RemoteNodeName, &p.RemoteNodeKind, &capsRaw,
			&p.LastPulledSeq, &p.LastPushedSeq, &p.LastSyncAt, &p.LastStatus, &p.LastError,
			&p.LastApplied, &p.LastPushed, &p.UpdatedAt,
		) != nil {
			continue
		}
		p.SyncVault = sv != 0
		p.SyncPresentation = sp != 0
		p.AutoSync = as != 0
		p.Enabled = en != 0
		p.TokenReady = strings.TrimSpace(a.providerCredential(p.TokenRef)) != ""
		_ = json.Unmarshal([]byte(capsRaw), &p.RemoteCapabilities)
		if p.RemoteCapabilities == nil {
			p.RemoteCapabilities = []string{}
		}
		out = append(out, p)
	}
	return out, nil
}

func (a *AgentRuntime) loadBrainOpLogBatch(ctx context.Context, sinceSeq int64, limit int, excludeNodeID string, includePresentation bool) ([]brainOpRecord, int64, bool, error) {
	if limit <= 0 || limit > brainSyncMaxBatch {
		limit = brainSyncMaxBatch
	}
	var headSeq int64
	_ = a.configStore.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq), 0) FROM brain_oplog`).Scan(&headSeq)

	var rows *sql.Rows
	var err error
	if strings.TrimSpace(excludeNodeID) != "" {
		rows, err = a.configStore.db.QueryContext(ctx, `
			SELECT seq, op_id, origin_node_id, table_name, pk_json, op_kind, updated_at, content_hash, payload_json, created_at
			FROM brain_oplog
			WHERE seq > ? AND origin_node_id <> ?
			ORDER BY seq ASC
			LIMIT ?
		`, sinceSeq, strings.TrimSpace(excludeNodeID), limit+1)
	} else {
		rows, err = a.configStore.db.QueryContext(ctx, `
			SELECT seq, op_id, origin_node_id, table_name, pk_json, op_kind, updated_at, content_hash, payload_json, created_at
			FROM brain_oplog
			WHERE seq > ?
			ORDER BY seq ASC
			LIMIT ?
		`, sinceSeq, limit+1)
	}
	if err != nil {
		return nil, headSeq, false, err
	}
	defer func() { _ = rows.Close() }()

	rawOps := make([]brainOpRecord, 0, limit+1)
	for rows.Next() {
		var op brainOpRecord
		var payloadStr string
		if rows.Scan(&op.Seq, &op.OpID, &op.OriginNodeID, &op.TableName, &op.PKJSON, &op.OpKind, &op.UpdatedAt, &op.ContentHash, &payloadStr, &op.CreatedAt) != nil {
			continue
		}
		if strings.TrimSpace(payloadStr) != "" {
			op.Payload = json.RawMessage(payloadStr)
		}
		rawOps = append(rawOps, op)
	}
	hasMore := false
	if len(rawOps) > limit {
		hasMore = true
		rawOps = rawOps[:limit]
	}
	if includePresentation {
		return rawOps, headSeq, hasMore, nil
	}
	ops := make([]brainOpRecord, 0, len(rawOps))
	for _, op := range rawOps {
		if spec, ok := brainSyncTableSpecByName[op.TableName]; ok && spec.isPresentation() {
			continue
		}
		ops = append(ops, op)
	}
	return ops, headSeq, hasMore, nil
}

func (a *AgentRuntime) syncWithPeer(ctx context.Context, peer brainSyncPeer) brainSyncRunSummary {
	started := time.Now()
	summary := brainSyncRunSummary{
		PeerID:   peer.ID,
		PeerName: peer.Name,
		SyncedAt: mgmtNow(),
	}
	mgr := a.getBrainSync()
	mgr.mu.Lock()
	defer mgr.mu.Unlock()

	recordOutcome := func(syncErr error, remoteNode *brainNodeInfo, nextPulled, nextPushed int64) brainSyncRunSummary {
		summary.LatencyMs = int(time.Since(started).Milliseconds())
		summary.OK = syncErr == nil
		status := "ok"
		errMsg := ""
		if syncErr != nil {
			status = "error"
			errMsg = truncateRunes(syncErr.Error(), 240)
			summary.Error = errMsg
		}
		remID := peer.RemoteNodeID
		remName := peer.RemoteNodeName
		remKind := peer.RemoteNodeKind
		remCaps := peer.RemoteCapabilities
		if remoteNode != nil && remoteNode.NodeID != "" {
			remID = remoteNode.NodeID
			remName = remoteNode.NodeName
			remKind = remoteNode.NodeKind
			remCaps = remoteNode.Capabilities
		}
		capsBytes, _ := json.Marshal(remCaps)
		_, _ = a.configStore.db.ExecContext(ctx, `
			UPDATE brain_sync_peers
			SET remote_node_id=?, remote_node_name=?, remote_node_kind=?, remote_capabilities_json=?,
				last_pulled_seq=?, last_pushed_seq=?, last_sync_at=?, last_status=?, last_error=?,
				last_applied=?, last_pushed=?, updated_at=?
			WHERE id=?
		`, remID, remName, remKind, string(capsBytes),
			nextPulled, nextPushed, summary.SyncedAt, status, errMsg,
			summary.Applied, summary.Pushed, summary.SyncedAt, peer.ID)
		return summary
	}

	token := strings.TrimSpace(a.providerCredential(peer.TokenRef))
	if token == "" {
		return recordOutcome(fmt.Errorf("缺少对端同步密钥（%s）", peer.TokenRef), nil, peer.LastPulledSeq, peer.LastPushedSeq)
	}
	localNode, err := a.loadOrInitBrainNode(ctx)
	if err != nil {
		return recordOutcome(err, nil, peer.LastPulledSeq, peer.LastPushedSeq)
	}
	if _, err := a.captureLocalBrainChanges(ctx); err != nil {
		return recordOutcome(err, nil, peer.LastPulledSeq, peer.LastPushedSeq)
	}

	client := partnerHardenedClient()
	client.Timeout = 25 * time.Second
	base := strings.TrimRight(strings.TrimSpace(peer.BaseURL), "/")

	nextPulled := peer.LastPulledSeq
	nextPushed := peer.LastPushedSeq
	var remoteNode *brainNodeInfo

	// 1. Pull delta from remote peer
	if peer.Mode == "bidirectional" || peer.Mode == "pull_only" {
		for round := 0; round < 10; round++ {
			pullURL := fmt.Sprintf("%s%s?since=%d&limit=%d&excludeNode=%s&includeVault=%d&includePresentation=%d",
				base, brainSyncChangesPath, nextPulled, brainSyncMaxBatch,
				url.QueryEscape(localNode.NodeID),
				boolToInt(peer.SyncVault && round == 0),
				boolToInt(peer.SyncPresentation))
			req, rErr := http.NewRequestWithContext(ctx, http.MethodGet, pullURL, nil)
			if rErr != nil {
				return recordOutcome(rErr, remoteNode, nextPulled, nextPushed)
			}
			req.Header.Set(adminTokenHeader, token)
			req.Header.Set(legacyAdminTokenHeader, token)
			resp, dErr := client.Do(req)
			if dErr != nil {
				return recordOutcome(dErr, remoteNode, nextPulled, nextPushed)
			}
			raw, _ := io.ReadAll(io.LimitReader(resp.Body, 16*1024*1024))
			_ = resp.Body.Close()
			if resp.StatusCode < 200 || resp.StatusCode >= 300 {
				return recordOutcome(fmt.Errorf("拉取失败 HTTP %d: %s", resp.StatusCode, truncateRunes(string(raw), 160)), remoteNode, nextPulled, nextPushed)
			}
			var env struct {
				Data brainSyncChangesResponse `json:"data"`
			}
			if uErr := json.Unmarshal(raw, &env); uErr != nil {
				return recordOutcome(uErr, remoteNode, nextPulled, nextPushed)
			}
			rn := env.Data.Node
			remoteNode = &rn
			if rn.NodeID != "" && rn.NodeID == localNode.NodeID {
				return recordOutcome(fmt.Errorf("对端与本机为同一节点（%s），已跳过自同步", rn.NodeID), remoteNode, nextPulled, nextPushed)
			}
			if len(env.Data.Ops) > 0 {
				summary.Pulled += len(env.Data.Ops)
				ap, _, del, fkCleaned, aErr := a.applyRemoteBrainOpsFiltered(ctx, env.Data.Ops, peer.SyncPresentation)
				if aErr != nil {
					return recordOutcome(aErr, remoteNode, nextPulled, nextPushed)
				}
				summary.Applied += ap + del
				summary.FKOrphansCleaned += fkCleaned
				lastSeq := env.Data.Ops[len(env.Data.Ops)-1].Seq
				if lastSeq > nextPulled {
					nextPulled = lastSeq
				}
			} else if env.Data.HeadSeq > nextPulled {
				nextPulled = env.Data.HeadSeq
			}
			if peer.SyncVault && env.Data.VaultEnvelope != nil {
				if vm, vErr := a.mergeEncryptedVaultEnvelope(env.Data.VaultEnvelope, token); vErr == nil {
					summary.VaultMerged += vm
				}
			}
			if !env.Data.HasMore {
				break
			}
		}
	}

	// 2. Push local delta to remote peer
	if peer.Mode == "bidirectional" || peer.Mode == "push_only" {
		excludeID := ""
		if remoteNode != nil && remoteNode.NodeID != "" {
			excludeID = remoteNode.NodeID
		} else if peer.RemoteNodeID != "" {
			excludeID = peer.RemoteNodeID
		}
		for round := 0; round < 10; round++ {
			ops, headSeq, hasMore, lErr := a.loadBrainOpLogBatch(ctx, nextPushed, brainSyncMaxBatch, excludeID, peer.SyncPresentation)
			if lErr != nil {
				return recordOutcome(lErr, remoteNode, nextPulled, nextPushed)
			}
			var vaultEnv *brainVaultEnvelope
			if peer.SyncVault && round == 0 {
				vaultEnv, _ = a.buildEncryptedVaultEnvelope(token)
			}
			if len(ops) == 0 && vaultEnv == nil {
				if headSeq > nextPushed {
					nextPushed = headSeq
				}
				break
			}
			localNode.HeadSeq = headSeq
			bodyBytes, _ := json.Marshal(brainSyncPushRequest{
				Protocol:      brainSyncProtocolVer,
				Node:          localNode,
				Ops:           ops,
				VaultEnvelope: vaultEnv,
			})
			req, rErr := http.NewRequestWithContext(ctx, http.MethodPost, base+brainSyncChangesPath, bytes.NewReader(bodyBytes))
			if rErr != nil {
				return recordOutcome(rErr, remoteNode, nextPulled, nextPushed)
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set(adminTokenHeader, token)
			req.Header.Set(legacyAdminTokenHeader, token)
			resp, dErr := client.Do(req)
			if dErr != nil {
				return recordOutcome(dErr, remoteNode, nextPulled, nextPushed)
			}
			raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
			_ = resp.Body.Close()
			if resp.StatusCode < 200 || resp.StatusCode >= 300 {
				return recordOutcome(fmt.Errorf("推送失败 HTTP %d: %s", resp.StatusCode, truncateRunes(string(raw), 160)), remoteNode, nextPulled, nextPushed)
			}
			var env struct {
				Data brainSyncPushResult `json:"data"`
			}
			if json.Unmarshal(raw, &env) == nil && env.Data.Node.NodeID != "" {
				rn := env.Data.Node
				remoteNode = &rn
			}
			summary.Pushed += len(ops)
			if len(ops) > 0 {
				lastSeq := ops[len(ops)-1].Seq
				if lastSeq > nextPushed {
					nextPushed = lastSeq
				}
			} else if headSeq > nextPushed {
				nextPushed = headSeq
			}
			if !hasMore {
				break
			}
		}
	}

	mgr.lastSyncDone.Store(time.Now().Unix())
	return recordOutcome(nil, remoteNode, nextPulled, nextPushed)
}

// StartBrainSyncLoop runs seamless background auto-sync with all enabled peers
// (immediate debounced push on local writes + periodic pull/push heartbeat).
func (a *AgentRuntime) StartBrainSyncLoop(ctx context.Context) {
	if a == nil || a.safeMode {
		return
	}
	mgr := a.getBrainSync()
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		// Initial settle delay so startup completes before hitting network
		select {
		case <-ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
		runEnabled := func(force bool) {
			peers, err := a.listBrainSyncPeers(ctx)
			if err != nil || len(peers) == 0 {
				return
			}
			now := time.Now()
			for _, p := range peers {
				if !p.Enabled || !p.AutoSync || !p.TokenReady {
					continue
				}
				if !force && p.LastSyncAt != "" {
					if lastT, pErr := time.Parse(time.RFC3339Nano, p.LastSyncAt); pErr == nil {
						interval := time.Duration(max(5, p.IntervalSec)) * time.Second
						if now.Sub(lastT) < interval {
							continue
						}
					}
				}
				runCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
				res := a.syncWithPeer(runCtx, p)
				cancel()
				if !res.OK {
					log.Printf("[brain-sync] peer %s (%s) sync deferred: %s", p.Name, p.BaseURL, res.Error)
				}
			}
		}

		// Sync once right after startup so resuming Desktop/Mobile catches up immediately
		runEnabled(true)

		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-mgr.dirtyCh:
				// Coalesce bursty writes for 2.5s before pushing seamlessly
				select {
				case <-ctx.Done():
					return
				case <-time.After(2500 * time.Millisecond):
				}
				if mgr.dirty.Swap(false) {
					runEnabled(true)
				}
			case <-ticker.C:
				runEnabled(false)
			}
		}
	}()
}

// --- HTTP Management & Peer Protocol Handlers -------------------------------

func (a *AgentRuntime) handleBrainSyncRoutes(w http.ResponseWriter, r *http.Request, path string) error {
	w.Header().Set("Cache-Control", "no-store")
	ctx := r.Context()
	if err := a.ensureBrainSyncSchema(ctx); err != nil {
		return err
	}

	switch {
	case path == brainSyncStatusPath:
		if r.Method != http.MethodGet {
			return mgmtMethodNotAllowed()
		}
		node, err := a.loadOrInitBrainNode(ctx)
		if err != nil {
			return err
		}
		peers, err := a.listBrainSyncPeers(ctx)
		if err != nil {
			return err
		}
		var stateRows int
		_ = a.configStore.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM brain_sync_state`).Scan(&stateRows)
		brainCount, presentationCount := 0, 0
		for _, spec := range brainSyncTables {
			if spec.isPresentation() {
				presentationCount++
			} else {
				brainCount++
			}
		}
		mgmtWriteData(w, http.StatusOK, map[string]any{
			"protocol":                brainSyncProtocolVer,
			"node":                    node,
			"peers":                   peers,
			"trackedRows":             stateRows,
			"syncedTables":            len(brainSyncTables),
			"brainTablesCount":        brainCount,
			"presentationTablesCount": presentationCount,
			"vaultReady":              strings.TrimSpace(managedCredentialPath()) != "",
		})
		return nil

	case path == brainSyncNodePath:
		if r.Method != http.MethodPut {
			return mgmtMethodNotAllowed()
		}
		var body struct {
			NodeName string `json:"nodeName"`
		}
		if _, err := decodeCoreObject(r, coreFieldSet("nodeName"), "brain node update", &body); err != nil {
			return err
		}
		name := truncateRunes(strings.TrimSpace(body.NodeName), 48)
		if name == "" {
			return coreInvalid("请填写节点名称")
		}
		if _, err := a.loadOrInitBrainNode(ctx); err != nil {
			return err
		}
		if _, err := a.configStore.db.ExecContext(ctx, `UPDATE brain_node_meta SET node_name = ?, updated_at = ? WHERE id = 1`, name, mgmtNow()); err != nil {
			return err
		}
		node, err := a.loadOrInitBrainNode(ctx)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, node)
		return nil

	case path == brainSyncPeersPath:
		if r.Method == http.MethodGet {
			peers, err := a.listBrainSyncPeers(ctx)
			if err != nil {
				return err
			}
			mgmtWriteData(w, http.StatusOK, map[string]any{"items": peers})
			return nil
		}
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		var body struct {
			ID               string `json:"id"`
			Name             string `json:"name"`
			BaseURL          string `json:"baseUrl"`
			Token            string `json:"token"`
			Mode             string `json:"mode"`
			SyncVault        *bool  `json:"syncVault"`
			SyncPresentation *bool  `json:"syncPresentation"`
			AutoSync         *bool  `json:"autoSync"`
			IntervalSec      *int   `json:"intervalSec"`
			Enabled          *bool  `json:"enabled"`
			SyncNow          *bool  `json:"syncNow"`
		}
		if _, err := decodeCoreObject(r, coreFieldSet(
			"id", "name", "baseUrl", "token", "mode", "syncVault", "syncPresentation", "autoSync", "intervalSec", "enabled", "syncNow",
		), "brain sync peer", &body); err != nil {
			return err
		}
		baseURL := strings.TrimRight(strings.TrimSpace(body.BaseURL), "/")
		if err := validatePartnerBaseURL(baseURL); err != nil {
			return coreInvalid("对端地址不合法：" + err.Error())
		}
		if strings.Contains(strings.ToLower(baseURL), "169.254.") || strings.Contains(strings.ToLower(baseURL), "metadata.google.internal") {
			return coreInvalid("禁止访问云元数据地址")
		}
		peerID := strings.TrimSpace(body.ID)
		if peerID == "" {
			var idErr error
			peerID, idErr = randomID("peer")
			if idErr != nil {
				return idErr
			}
			peerID = strings.ToLower(strings.ReplaceAll(peerID, "_", "-"))
		}
		name := truncateRunes(strings.TrimSpace(body.Name), 48)
		if name == "" {
			if u, uErr := url.Parse(baseURL); uErr == nil && u.Host != "" {
				name = u.Host
			} else {
				name = "远端大脑节点"
			}
		}
		mode := strings.ToLower(strings.TrimSpace(body.Mode))
		if mode == "" {
			mode = "bidirectional"
		}
		if mode != "bidirectional" && mode != "pull_only" && mode != "push_only" {
			return coreInvalid("mode 仅支持 bidirectional、pull_only 或 push_only")
		}
		syncVault := true
		if body.SyncVault != nil {
			syncVault = *body.SyncVault
		}
		syncPresentation := true
		if body.SyncPresentation != nil {
			syncPresentation = *body.SyncPresentation
		}
		autoSync := true
		if body.AutoSync != nil {
			autoSync = *body.AutoSync
		}
		enabled := true
		if body.Enabled != nil {
			enabled = *body.Enabled
		}
		intervalSec := 20
		if body.IntervalSec != nil && *body.IntervalSec >= 5 && *body.IntervalSec <= 3600 {
			intervalSec = *body.IntervalSec
		}

		// Safe uppercase credential reference in managed-credentials.env
		var refBuf strings.Builder
		for _, ch := range strings.ToUpper(peerID) {
			if (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') {
				refBuf.WriteRune(ch)
			}
		}
		tokenRef := "NISOO_SYNC_PEER_" + refBuf.String() + "_TOKEN"
		if len(tokenRef) > 64 {
			tokenRef = tokenRef[:58] + "_TOKEN"
		}
		if !managedCredentialNameAllowed(tokenRef) {
			return coreInvalid("无法生成合法的同步凭据引用名")
		}
		if cleanTok := strings.TrimSpace(body.Token); cleanTok != "" {
			if len(cleanTok) > 4096 {
				return coreInvalid("同步密钥长度超限")
			}
			if credPath := managedCredentialPath(); strings.TrimSpace(credPath) != "" {
				if wErr := updateManagedEnvFile(credPath, tokenRef, cleanTok); wErr != nil && nisooEnv("MANAGED_CREDENTIALS_FILE") != "" {
					return wErr
				}
			}
			a.applyManagedCredential(tokenRef, cleanTok)
		}

		now := mgmtNow()
		if _, err := a.configStore.db.ExecContext(ctx, `
			INSERT INTO brain_sync_peers (id, name, base_url, token_ref, mode, sync_vault, sync_presentation, auto_sync, interval_sec, enabled, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET
				name = excluded.name,
				base_url = excluded.base_url,
				token_ref = excluded.token_ref,
				mode = excluded.mode,
				sync_vault = excluded.sync_vault,
				sync_presentation = excluded.sync_presentation,
				auto_sync = excluded.auto_sync,
				interval_sec = excluded.interval_sec,
				enabled = excluded.enabled,
				updated_at = excluded.updated_at
		`, peerID, name, baseURL, tokenRef, mode, boolToInt(syncVault), boolToInt(syncPresentation), boolToInt(autoSync), intervalSec, boolToInt(enabled), now); err != nil {
			return err
		}

		var syncSummary *brainSyncRunSummary
		shouldSyncNow := enabled && (body.SyncNow == nil || *body.SyncNow)
		if shouldSyncNow {
			if peers, pErr := a.listBrainSyncPeers(ctx); pErr == nil {
				for _, p := range peers {
					if p.ID == peerID {
						res := a.syncWithPeer(ctx, p)
						syncSummary = &res
						break
					}
				}
			}
		}
		peers, _ := a.listBrainSyncPeers(ctx)
		mgmtWriteData(w, http.StatusOK, map[string]any{
			"ok":          true,
			"peerId":      peerID,
			"peers":       peers,
			"syncSummary": syncSummary,
		})
		return nil

	case strings.HasPrefix(path, brainSyncPeersPrefix):
		if r.Method != http.MethodDelete {
			return mgmtMethodNotAllowed()
		}
		peerID := strings.TrimSpace(strings.TrimPrefix(path, brainSyncPeersPrefix))
		if peerID == "" {
			return coreInvalid("peer id is required")
		}
		if _, err := a.configStore.db.ExecContext(ctx, `DELETE FROM brain_sync_peers WHERE id = ?`, peerID); err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, map[string]any{"ok": true, "deleted": peerID})
		return nil

	case path == brainSyncNowPath:
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		var body struct {
			PeerID string `json:"peerId"`
		}
		if r.Body != nil {
			raw, _ := io.ReadAll(io.LimitReader(r.Body, 16*1024))
			if len(strings.TrimSpace(string(raw))) > 0 {
				_ = json.Unmarshal(raw, &body)
			}
		}
		peers, err := a.listBrainSyncPeers(ctx)
		if err != nil {
			return err
		}
		results := make([]brainSyncRunSummary, 0, len(peers))
		for _, p := range peers {
			if !p.Enabled {
				continue
			}
			if strings.TrimSpace(body.PeerID) != "" && p.ID != strings.TrimSpace(body.PeerID) {
				continue
			}
			results = append(results, a.syncWithPeer(ctx, p))
		}
		node, _ := a.loadOrInitBrainNode(ctx)
		updatedPeers, _ := a.listBrainSyncPeers(ctx)
		mgmtWriteData(w, http.StatusOK, map[string]any{
			"ok":      true,
			"node":    node,
			"peers":   updatedPeers,
			"results": results,
		})
		return nil

	case path == brainSyncPairQRPath:
		if r.Method != http.MethodGet {
			return mgmtMethodNotAllowed()
		}
		node, err := a.loadOrInitBrainNode(ctx)
		if err != nil {
			return err
		}
		peers, _ := a.listBrainSyncPeers(ctx)
		targetName := node.NodeName
		targetKind := node.NodeKind
		targetURL := ""
		targetToken := strings.TrimSpace(a.adminToken)
		source := "local"

		// Prefer an active 24x7 cloud hub peer when paired so new phones/PCs join the always-on hub directly.
		for _, p := range peers {
			if p.Enabled && strings.TrimSpace(p.BaseURL) != "" {
				tok := strings.TrimSpace(a.providerCredential(p.TokenRef))
				if tok != "" && (p.RemoteNodeKind == "cloud" || source == "local") {
					targetName = strings.TrimSpace(p.Name)
					if targetName == "" {
						targetName = strings.TrimSpace(p.RemoteNodeName)
					}
					targetKind = p.RemoteNodeKind
					if targetKind == "" {
						targetKind = "cloud"
					}
					targetURL = strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
					targetToken = tok
					source = "cloud_peer"
					if p.RemoteNodeKind == "cloud" {
						break
					}
				}
			}
		}
		if targetURL == "" {
			if lanURLs := detectLocalLANURLs(r); len(lanURLs) > 0 {
				targetURL = strings.TrimRight(lanURLs[0], "/")
			} else if r.Host != "" {
				scheme := "http"
				if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
					scheme = "https"
				}
				targetURL = scheme + "://" + r.Host
			}
		}
		if targetURL == "" || targetToken == "" {
			return coreInvalid("当前节点缺少可分享的地址或同步密钥")
		}
		q := url.Values{}
		q.Set("name", targetName)
		q.Set("url", targetURL)
		q.Set("token", targetToken)
		pairingURI := "nisoo-brain://pair?" + q.Encode()
		qrDataURI := ""
		if svgURI, qrErr := relaye2e.RenderQRSVGDataURI(pairingURI); qrErr == nil {
			qrDataURI = svgURI
		}
		mgmtWriteData(w, http.StatusOK, map[string]any{
			"source":       source,
			"targetName":   targetName,
			"targetKind":   targetKind,
			"targetUrl":    targetURL,
			"pairingUri":   pairingURI,
			"qrSvgDataUri": qrDataURI,
		})
		return nil

	case path == brainSyncChangesPath:
		if r.Method == http.MethodGet {
			mgr := a.getBrainSync()
			mgr.mu.Lock()
			_, capErr := a.captureLocalBrainChanges(ctx)
			mgr.mu.Unlock()
			if capErr != nil {
				return capErr
			}
			sinceSeq, _ := strconv.ParseInt(strings.TrimSpace(r.URL.Query().Get("since")), 10, 64)
			limit, _ := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("limit")))
			excludeNode := strings.TrimSpace(r.URL.Query().Get("excludeNode"))
			includeVault := strings.TrimSpace(r.URL.Query().Get("includeVault")) == "1"
			includePresentation := strings.TrimSpace(r.URL.Query().Get("includePresentation")) != "0"

			node, err := a.loadOrInitBrainNode(ctx)
			if err != nil {
				return err
			}
			ops, headSeq, hasMore, err := a.loadBrainOpLogBatch(ctx, sinceSeq, limit, excludeNode, includePresentation)
			if err != nil {
				return err
			}
			node.HeadSeq = headSeq
			var vaultEnv *brainVaultEnvelope
			if includeVault {
				sharedTok := strings.TrimSpace(requestAdminToken(r))
				if sharedTok == "" {
					sharedTok = a.adminToken
				}
				vaultEnv, _ = a.buildEncryptedVaultEnvelope(sharedTok)
			}
			mgmtWriteData(w, http.StatusOK, brainSyncChangesResponse{
				Protocol:      brainSyncProtocolVer,
				Node:          node,
				HeadSeq:       headSeq,
				HasMore:       hasMore,
				Ops:           ops,
				VaultEnvelope: vaultEnv,
			})
			return nil
		}
		if r.Method == http.MethodPost {
			var req brainSyncPushRequest
			raw, err := io.ReadAll(io.LimitReader(r.Body, 16*1024*1024))
			if err != nil {
				return coreInvalid("failed to read sync payload")
			}
			if err := json.Unmarshal(raw, &req); err != nil {
				return coreInvalid("invalid sync payload: " + err.Error())
			}
			mgr := a.getBrainSync()
			mgr.mu.Lock()
			applied, skipped, deleted, fkCleaned, applyErr := a.applyRemoteBrainOpsFiltered(ctx, req.Ops, true)
			vaultMerged := 0
			if applyErr == nil && req.VaultEnvelope != nil {
				sharedTok := strings.TrimSpace(requestAdminToken(r))
				if sharedTok == "" {
					sharedTok = a.adminToken
				}
				if vm, vErr := a.mergeEncryptedVaultEnvelope(req.VaultEnvelope, sharedTok); vErr == nil {
					vaultMerged = vm
				}
			}
			mgr.mu.Unlock()
			if applyErr != nil {
				return applyErr
			}
			node, _ := a.loadOrInitBrainNode(ctx)
			mgmtWriteData(w, http.StatusOK, brainSyncPushResult{
				Protocol:         brainSyncProtocolVer,
				Node:             node,
				HeadSeq:          node.HeadSeq,
				Applied:          applied,
				Skipped:          skipped,
				Deleted:          deleted,
				FKOrphansCleaned: fkCleaned,
				VaultMerged:      vaultMerged,
			})
			return nil
		}
		return mgmtMethodNotAllowed()
	}

	return mgmtNotFound("route")
}

// fetchMissingMediaFromPeers lazily hydrates a synced media/avatar/reference file
// from paired brain peers on first read and caches it permanently on local disk.
// A loop-guard header prevents peer-to-peer recursive proxying.
func (a *AgentRuntime) fetchMissingMediaFromPeers(ctx context.Context, requestURI, destPath string, isPeerFetch bool) bool {
	if isPeerFetch || a == nil || a.configStore == nil {
		return false
	}
	uri := strings.TrimSpace(requestURI)
	dest := filepath.Clean(strings.TrimSpace(destPath))
	if uri == "" || !strings.HasPrefix(uri, "/api/v1/") || dest == "" || dest == "." {
		return false
	}
	peers, err := a.listBrainSyncPeers(ctx)
	if err != nil || len(peers) == 0 {
		return false
	}
	client := &http.Client{Timeout: 15 * time.Second}
	for _, peer := range peers {
		if !peer.Enabled || strings.TrimSpace(peer.BaseURL) == "" {
			continue
		}
		token := strings.TrimSpace(a.providerCredential(peer.TokenRef))
		if token == "" {
			continue
		}
		targetURL := strings.TrimRight(strings.TrimSpace(peer.BaseURL), "/") + uri
		reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		req, reqErr := http.NewRequestWithContext(reqCtx, http.MethodGet, targetURL, nil)
		if reqErr != nil {
			cancel()
			continue
		}
		req.Header.Set(adminTokenHeader, token)
			req.Header.Set(legacyAdminTokenHeader, token)
		req.Header.Set(brainSyncPeerFetchHeader, "1")
		resp, doErr := client.Do(req)
		if doErr != nil {
			cancel()
			continue
		}
		if resp.StatusCode != http.StatusOK {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			cancel()
			continue
		}
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, maxBrainPeerMediaBytes+1))
		_ = resp.Body.Close()
		cancel()
		if readErr != nil || len(data) == 0 || len(data) > maxBrainPeerMediaBytes {
			continue
		}
		parent := filepath.Dir(dest)
		if mkErr := os.MkdirAll(parent, 0o700); mkErr != nil {
			continue
		}
		tmp, tmpErr := os.CreateTemp(parent, ".brain-media-*")
		if tmpErr != nil {
			continue
		}
		tmpName := tmp.Name()
		_, wErr := tmp.Write(data)
		cErr := tmp.Close()
		if wErr != nil || cErr != nil {
			_ = os.Remove(tmpName)
			continue
		}
		if renErr := os.Rename(tmpName, dest); renErr != nil {
			_ = os.Remove(tmpName)
			continue
		}
		return true
	}
	return false
}
