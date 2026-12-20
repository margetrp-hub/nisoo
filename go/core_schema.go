package main

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// The v90 schema adds native_dispatch_intents (Write-Intent crash recovery),
// native_context_sync (incremental prompt throttling), swarm_delegations
// (Agent Swarm P2 tracking), and extends execution_receipts for decision_card.
const nativeCoreSchemaVersion = 90
const coreSchemaMetaRev = 1

const routingUndoSchema = `CREATE TABLE IF NOT EXISTS routing_undo (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  revision TEXT NOT NULL,
  previous TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS core_schema_meta (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  rev INTEGER NOT NULL DEFAULT 0,
  idol_seeded INTEGER NOT NULL DEFAULT 0
);`

const nativeCoreTables = routingUndoSchema + `
CREATE TABLE IF NOT EXISTS local_codex_provider (
 id INTEGER PRIMARY KEY CHECK (id = 1), base TEXT NOT NULL, model TEXT NOT NULL,
 revision INTEGER NOT NULL
);
INSERT OR IGNORE INTO local_codex_provider VALUES(1,'','',0);

CREATE TABLE IF NOT EXISTS local_dsh_provider (
 id INTEGER PRIMARY KEY CHECK (id = 1), base TEXT NOT NULL, model TEXT NOT NULL,
 revision INTEGER NOT NULL
);
INSERT OR IGNORE INTO local_dsh_provider VALUES(1,'','',0);

CREATE TABLE IF NOT EXISTS local_assistant_providers (
  agent TEXT PRIMARY KEY,
  base TEXT NOT NULL DEFAULT '',
  model TEXT NOT NULL DEFAULT '',
  revision INTEGER NOT NULL DEFAULT 0,
  updated_at TEXT NOT NULL DEFAULT ''
);
INSERT OR IGNORE INTO local_assistant_providers(agent,base,model,revision,updated_at) VALUES
  ('antigravity','','',0,''),
  ('workbuddy','','',0,''),
  ('claude','','',0,''),
  ('gemini','','',0,'');

CREATE TABLE IF NOT EXISTS custom_adapter_manifests (
  id TEXT PRIMARY KEY,
  manifest_json TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'verified',
  updated_at TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS provider_connections (
  id TEXT PRIMARY KEY,
  provider TEXT NOT NULL UNIQUE,
  protocol TEXT NOT NULL DEFAULT 'openai_chat_completion',
  api_base TEXT NOT NULL,
  credential_ref TEXT NOT NULL DEFAULT '',
  pricing_url TEXT NOT NULL DEFAULT '',
  timeout_seconds INTEGER NOT NULL DEFAULT 120 CHECK (timeout_seconds BETWEEN 1 AND 600),
  enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS model_endpoints (
  id TEXT PRIMARY KEY,
  provider TEXT NOT NULL,
  model TEXT NOT NULL,
  enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
  capabilities_json TEXT NOT NULL DEFAULT '[]',
  input_cost_per_million REAL NOT NULL DEFAULT 0 CHECK (input_cost_per_million >= 0),
  output_cost_per_million REAL NOT NULL DEFAULT 0 CHECK (output_cost_per_million >= 0),
  pricing_source TEXT NOT NULL DEFAULT '',
  pricing_checked_at TEXT NOT NULL DEFAULT '',
  pricing_currency TEXT NOT NULL DEFAULT 'USD',
  quality_score REAL NOT NULL DEFAULT 0.5 CHECK (quality_score BETWEEN 0 AND 1),
  priority REAL NOT NULL DEFAULT 0,
  max_context_tokens INTEGER NOT NULL DEFAULT 0 CHECK (max_context_tokens >= 0),
  execution_kind TEXT NOT NULL DEFAULT 'llm' CHECK (execution_kind IN ('llm', 'tool', 'media')),
  adapter_ref TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  UNIQUE(provider, model)
);

CREATE TABLE IF NOT EXISTS model_health (
  endpoint_id TEXT PRIMARY KEY REFERENCES model_endpoints(id) ON DELETE CASCADE,
  healthy INTEGER NOT NULL CHECK (healthy IN (0, 1)),
  latency_ms INTEGER CHECK (latency_ms IS NULL OR latency_ms >= 0),
  error_rate REAL NOT NULL DEFAULT 0 CHECK (error_rate BETWEEN 0 AND 1),
  consecutive_failures INTEGER NOT NULL DEFAULT 0 CHECK (consecutive_failures >= 0),
  status_message TEXT NOT NULL DEFAULT '',
  checked_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS model_endpoint_connections (
  endpoint_id TEXT PRIMARY KEY REFERENCES model_endpoints(id) ON DELETE CASCADE,
  connection_id TEXT NOT NULL REFERENCES provider_connections(id) ON DELETE RESTRICT,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS model_health_samples (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  endpoint_id TEXT NOT NULL,
  healthy INTEGER NOT NULL CHECK (healthy IN (0, 1)),
  latency_ms INTEGER,
  error_rate REAL NOT NULL DEFAULT 0 CHECK (error_rate BETWEEN 0 AND 1),
  status_message TEXT NOT NULL DEFAULT '',
  checked_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS model_usage_events (
  id TEXT PRIMARY KEY,
  run_id TEXT NOT NULL DEFAULT '',
  endpoint_id TEXT NOT NULL DEFAULT '',
  provider TEXT NOT NULL DEFAULT '',
  model TEXT NOT NULL DEFAULT '',
  prompt_tokens INTEGER NOT NULL DEFAULT 0,
  completion_tokens INTEGER NOT NULL DEFAULT 0,
  total_tokens INTEGER NOT NULL DEFAULT 0,
  input_cost_per_million REAL NOT NULL DEFAULT 0,
  output_cost_per_million REAL NOT NULL DEFAULT 0,
  estimated_cost REAL NOT NULL DEFAULT 0,
  source TEXT NOT NULL DEFAULT 'runtime_observed',
  usage_source TEXT NOT NULL DEFAULT 'observed',
  project_id TEXT NOT NULL DEFAULT '',
  task_id TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_model_usage_endpoint_created
  ON model_usage_events(endpoint_id, created_at);

CREATE INDEX IF NOT EXISTS idx_model_usage_provider_created
  ON model_usage_events(provider, created_at);

CREATE TABLE IF NOT EXISTS personas (
  id TEXT PRIMARY KEY,
  namespace TEXT NOT NULL DEFAULT 'default',
  name TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  personality TEXT NOT NULL DEFAULT '',
  scenario TEXT NOT NULL DEFAULT '',
  first_message TEXT NOT NULL DEFAULT '',
  system_prompt TEXT NOT NULL DEFAULT '',
  post_history_instructions TEXT NOT NULL DEFAULT '',
  message_example TEXT NOT NULL DEFAULT '',
  alternate_greetings_json TEXT NOT NULL DEFAULT '[]',
  tags_json TEXT NOT NULL DEFAULT '[]',
  creator TEXT NOT NULL DEFAULT '',
  character_version TEXT NOT NULL DEFAULT '',
  source_format TEXT NOT NULL DEFAULT 'native',
  source_version TEXT NOT NULL DEFAULT '',
	avatar_data_uri TEXT NOT NULL DEFAULT '',
	visual_description TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS voice_model_routes (
  slot TEXT NOT NULL CHECK(slot IN ('stt','tts')),
  scope TEXT NOT NULL, connection_id TEXT NOT NULL, model TEXT NOT NULL,
  language TEXT NOT NULL, voice TEXT NOT NULL, revision INTEGER NOT NULL,
  PRIMARY KEY(slot, scope)
);
CREATE TRIGGER IF NOT EXISTS remove_persona_voice_routes AFTER DELETE ON personas
BEGIN DELETE FROM voice_model_routes WHERE scope=OLD.id AND scope<>''; END;

CREATE TABLE IF NOT EXISTS slot_model_routes (
  slot TEXT NOT NULL CHECK(slot IN ('memory','vision','embedding','chat')),
  scope TEXT NOT NULL, connection_id TEXT NOT NULL, model TEXT NOT NULL,
  revision INTEGER NOT NULL,
  PRIMARY KEY(slot, scope)
);
CREATE TRIGGER IF NOT EXISTS remove_persona_slot_routes AFTER DELETE ON personas
BEGIN DELETE FROM slot_model_routes WHERE scope=OLD.id AND scope<>''; END;

CREATE TABLE IF NOT EXISTS provider_connection_credentials (
  id TEXT PRIMARY KEY,
  connection_id TEXT NOT NULL REFERENCES provider_connections(id) ON DELETE CASCADE,
  label TEXT NOT NULL DEFAULT '',
  credential_ref TEXT NOT NULL,
  priority INTEGER NOT NULL DEFAULT 0,
  enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
  cooldown_until TEXT NOT NULL DEFAULT '',
  last_error TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS workspace_budget_policies (
  scope_type TEXT NOT NULL,
  scope_id TEXT NOT NULL,
  hard_limit_usd REAL NOT NULL DEFAULT 0 CHECK (hard_limit_usd >= 0),
  warn_ratio REAL NOT NULL DEFAULT 0.8 CHECK (warn_ratio > 0 AND warn_ratio <= 1),
  max_turn_tokens INTEGER NOT NULL DEFAULT 0 CHECK (max_turn_tokens >= 0),
  enabled INTEGER NOT NULL DEFAULT 0 CHECK (enabled IN (0, 1)),
  updated_at TEXT NOT NULL,
  PRIMARY KEY (scope_type, scope_id)
);

CREATE TABLE IF NOT EXISTS execution_receipts (
  id TEXT PRIMARY KEY,
  workspace_id TEXT NOT NULL DEFAULT 'default',
  session_id TEXT NOT NULL DEFAULT '',
  work_id TEXT NOT NULL DEFAULT '',
  run_id TEXT NOT NULL DEFAULT '',
  source TEXT NOT NULL,
  event_id TEXT NOT NULL,
  seq INTEGER NOT NULL DEFAULT 0,
  kind TEXT NOT NULL CHECK (kind IN ('approval_card','diff_card','command_receipt','decision_card')),
  state TEXT NOT NULL,
  action_version INTEGER NOT NULL DEFAULT 1,
  expires_at TEXT NOT NULL DEFAULT '',
  payload_json TEXT NOT NULL,
  decided_by TEXT NOT NULL DEFAULT '',
  decided_at TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  UNIQUE(workspace_id, source, event_id, seq)
);

CREATE TABLE IF NOT EXISTS native_dispatch_intents (
  intent_id TEXT PRIMARY KEY,
  work_id TEXT NOT NULL DEFAULT '',
  session_id TEXT NOT NULL DEFAULT '',
  executor_id TEXT NOT NULL DEFAULT 'local_core',
  agent_id TEXT NOT NULL,
  action_version INTEGER NOT NULL DEFAULT 1,
  state TEXT NOT NULL CHECK (state IN ('prepared','dispatched','running','waiting_human','completed','failed','cancelled','unknown_after_crash')),
  prompt_digest TEXT NOT NULL DEFAULT '',
  thread_id TEXT NOT NULL DEFAULT '',
  result_ref TEXT NOT NULL DEFAULT '',
  last_error TEXT NOT NULL DEFAULT '',
  heartbeat_at TEXT NOT NULL,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS native_context_sync (
  scope_key TEXT PRIMARY KEY,
  context_digest TEXT NOT NULL,
  turn_count INTEGER NOT NULL DEFAULT 0,
  last_full_turn INTEGER NOT NULL DEFAULT 0,
  last_full_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS swarm_delegations (
  delegation_id TEXT PRIMARY KEY,
  parent_run_id TEXT NOT NULL DEFAULT '',
  session_id TEXT NOT NULL DEFAULT '',
  work_id TEXT NOT NULL DEFAULT '',
  from_agent TEXT NOT NULL,
  to_agent TEXT NOT NULL,
  hop_depth INTEGER NOT NULL DEFAULT 1,
  goal TEXT NOT NULL,
  state TEXT NOT NULL CHECK (state IN ('queued','running','waiting_human','completed','failed','cancelled','budget_blocked','unknown_after_crash')),
  progress_count INTEGER NOT NULL DEFAULT 0,
  result_summary TEXT NOT NULL DEFAULT '',
  error_message TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS workspace_projects (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  root_path TEXT NOT NULL DEFAULT '',
  knowledge_base_id TEXT NOT NULL DEFAULT '',
  rules_markdown TEXT NOT NULL DEFAULT '',
  rules_revision INTEGER NOT NULL DEFAULT 1,
  sop_json TEXT NOT NULL DEFAULT '[]',
  default_steward_persona_id TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
INSERT OR IGNORE INTO workspace_projects(id, name, root_path, knowledge_base_id, rules_markdown, rules_revision, sop_json, default_steward_persona_id, created_at, updated_at)
VALUES('default', '默认工作空间', '', 'default', '', 1, '[]', '', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z');

CREATE TABLE IF NOT EXISTS project_client_grants (
  id TEXT PRIMARY KEY,
  project_id TEXT NOT NULL REFERENCES workspace_projects(id) ON DELETE CASCADE,
  client_id TEXT NOT NULL,
  client_name TEXT NOT NULL,
  access_mode TEXT NOT NULL CHECK (access_mode IN ('readonly','candidate_write','revoked')),
  token_hash TEXT NOT NULL DEFAULT '',
  connected_at TEXT NOT NULL DEFAULT '',
  last_read_at TEXT NOT NULL DEFAULT '',
  last_read_rules_rev INTEGER NOT NULL DEFAULT 0,
  last_applied_at TEXT NOT NULL DEFAULT '',
  updated_at TEXT NOT NULL,
  UNIQUE(project_id, client_id)
);

CREATE TABLE IF NOT EXISTS project_candidate_assets (
  id TEXT PRIMARY KEY,
  project_id TEXT NOT NULL REFERENCES workspace_projects(id) ON DELETE CASCADE,
  source_client TEXT NOT NULL,
  kind TEXT NOT NULL CHECK (kind IN ('artifact','rule','experience')),
  title TEXT NOT NULL,
  content TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','confirmed','rejected')),
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS persona_runtime_profiles (
  persona_id TEXT PRIMARY KEY REFERENCES personas(id) ON DELETE CASCADE,
  profile_json TEXT NOT NULL DEFAULT '{}',
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS agent_policy_templates (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL UNIQUE,
  description TEXT NOT NULL DEFAULT '',
  config_json TEXT NOT NULL DEFAULT '{}',
  version INTEGER NOT NULL DEFAULT 1 CHECK (version >= 1),
  enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS agent_instances (
  id TEXT PRIMARY KEY,
  display_name TEXT NOT NULL,
  persona_id TEXT NOT NULL REFERENCES personas(id) ON DELETE RESTRICT,
  policy_template_id TEXT REFERENCES agent_policy_templates(id) ON DELETE SET NULL,
  memory_namespace TEXT NOT NULL DEFAULT '',
  overrides_json TEXT NOT NULL DEFAULT '{}',
  enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS agent_instance_connectors (
  instance_id TEXT NOT NULL REFERENCES agent_instances(id) ON DELETE CASCADE,
  connector_id TEXT NOT NULL,
  enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
  priority INTEGER NOT NULL DEFAULT 100 CHECK (priority BETWEEN -10000 AND 10000),
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  PRIMARY KEY (instance_id, connector_id)
);

CREATE TABLE IF NOT EXISTS agent_instance_routes (
  id TEXT PRIMARY KEY,
  instance_id TEXT NOT NULL REFERENCES agent_instances(id) ON DELETE CASCADE,
  connector_id TEXT NOT NULL DEFAULT '*',
  transport TEXT NOT NULL DEFAULT '*',
  conversation_ref TEXT NOT NULL DEFAULT '*',
  priority INTEGER NOT NULL DEFAULT 100 CHECK (priority BETWEEN -10000 AND 10000),
  enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  UNIQUE (instance_id, connector_id, transport, conversation_ref)
);

CREATE TABLE IF NOT EXISTS agent_instance_capabilities (
  instance_id TEXT NOT NULL REFERENCES agent_instances(id) ON DELETE CASCADE,
  capability_id TEXT NOT NULL,
  enabled INTEGER NOT NULL DEFAULT 0 CHECK (enabled IN (0, 1)),
  config_json TEXT NOT NULL DEFAULT '{}',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  PRIMARY KEY (instance_id, capability_id)
);

CREATE TABLE IF NOT EXISTS appearance_libraries (
  id TEXT PRIMARY KEY,
  namespace TEXT NOT NULL DEFAULT 'default',
  name TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  visual_description TEXT NOT NULL DEFAULT '',
  facial_anchor TEXT NOT NULL DEFAULT '',
  daily_motif_anchor TEXT NOT NULL DEFAULT '',
  video_motion_anchor TEXT NOT NULL DEFAULT '',
  source_persona_id TEXT REFERENCES personas(id) ON DELETE SET NULL,
  enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  UNIQUE(namespace, name)
);

CREATE TABLE IF NOT EXISTS appearance_library_references (
  id TEXT PRIMARY KEY,
  library_id TEXT NOT NULL REFERENCES appearance_libraries(id) ON DELETE CASCADE,
  media_type TEXT NOT NULL CHECK (media_type IN ('image', 'video')),
  mime_type TEXT NOT NULL,
  original_name TEXT NOT NULL DEFAULT '',
  storage_name TEXT NOT NULL UNIQUE,
  byte_size INTEGER NOT NULL CHECK (byte_size >= 0),
  category TEXT NOT NULL DEFAULT 'identity',
  label TEXT NOT NULL DEFAULT '',
  prompt_notes TEXT NOT NULL DEFAULT '',
  is_primary INTEGER NOT NULL DEFAULT 0 CHECK (is_primary IN (0, 1)),
  enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
  sort_order INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS appearance_library_references_primary_idx
  ON appearance_library_references(library_id) WHERE is_primary = 1;

CREATE TABLE IF NOT EXISTS persona_appearance_libraries (
  persona_id TEXT PRIMARY KEY REFERENCES personas(id) ON DELETE CASCADE,
  library_id TEXT NOT NULL REFERENCES appearance_libraries(id) ON DELETE RESTRICT,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS persona_switch_history (
  id TEXT PRIMARY KEY,
  old_persona_id TEXT NOT NULL DEFAULT '',
  new_persona_id TEXT NOT NULL,
  actor_ref TEXT NOT NULL DEFAULT '',
  source TEXT NOT NULL DEFAULT 'qq_command',
  reverted_from_id TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS persona_switch_history_created_idx
  ON persona_switch_history(created_at DESC);

CREATE TABLE IF NOT EXISTS worldbook_entries (
  id TEXT PRIMARY KEY,
  persona_id TEXT NOT NULL REFERENCES personas(id) ON DELETE CASCADE,
  keys_json TEXT NOT NULL DEFAULT '[]',
  secondary_keys_json TEXT NOT NULL DEFAULT '[]',
  comment TEXT NOT NULL DEFAULT '',
  content TEXT NOT NULL,
  enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
  constant INTEGER NOT NULL DEFAULT 0 CHECK (constant IN (0, 1)),
  selective INTEGER NOT NULL DEFAULT 0 CHECK (selective IN (0, 1)),
  priority INTEGER NOT NULL DEFAULT 0,
  position TEXT NOT NULL DEFAULT 'before_char',
  insertion_order INTEGER NOT NULL DEFAULT 0,
  token_budget INTEGER CHECK (token_budget IS NULL OR token_budget >= 0),
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  selective_logic TEXT NOT NULL DEFAULT 'and_any',
  scan_depth INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS worldbooks (
  id TEXT PRIMARY KEY,
  namespace TEXT NOT NULL DEFAULT 'default',
  name TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
  priority INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS worldbook_book_entries (
  id TEXT PRIMARY KEY,
  book_id TEXT NOT NULL REFERENCES worldbooks(id) ON DELETE CASCADE,
  keys_json TEXT NOT NULL DEFAULT '[]',
  secondary_keys_json TEXT NOT NULL DEFAULT '[]',
  comment TEXT NOT NULL DEFAULT '',
  content TEXT NOT NULL,
  enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
  constant INTEGER NOT NULL DEFAULT 0 CHECK (constant IN (0, 1)),
  selective INTEGER NOT NULL DEFAULT 0 CHECK (selective IN (0, 1)),
  priority INTEGER NOT NULL DEFAULT 0,
  position TEXT NOT NULL DEFAULT 'after_char',
  insertion_order INTEGER NOT NULL DEFAULT 0,
  token_budget INTEGER CHECK (token_budget IS NULL OR token_budget >= 0),
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  selective_logic TEXT NOT NULL DEFAULT 'and_any',
  scan_depth INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS persona_worldbook_links (
  persona_id TEXT NOT NULL REFERENCES personas(id) ON DELETE CASCADE,
  worldbook_id TEXT NOT NULL REFERENCES worldbooks(id) ON DELETE CASCADE,
  updated_at TEXT NOT NULL,
  PRIMARY KEY (persona_id, worldbook_id)
);

CREATE TABLE IF NOT EXISTS visual_scenes (
  id TEXT PRIMARY KEY,
  namespace TEXT NOT NULL DEFAULT 'default',
  name TEXT NOT NULL,
  category TEXT NOT NULL DEFAULT 'both' CHECK (category IN ('solo', 'ensemble', 'both')),
  scene_prompt TEXT NOT NULL,
  lighting_hint TEXT NOT NULL DEFAULT '',
  action_hint TEXT NOT NULL DEFAULT '',
  camera_hint TEXT NOT NULL DEFAULT '',
  mood_hint TEXT NOT NULL DEFAULT '',
  tags_json TEXT NOT NULL DEFAULT '[]',
  persona_ids_json TEXT NOT NULL DEFAULT '[]',
  enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
  priority INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS persona_samples (
  id TEXT PRIMARY KEY,
  persona_id TEXT NOT NULL REFERENCES personas(id) ON DELETE CASCADE,
  scene_tags_json TEXT NOT NULL DEFAULT '[]',
  relationship_stage TEXT NOT NULL DEFAULT '',
  emotion TEXT NOT NULL DEFAULT '',
  context TEXT NOT NULL DEFAULT '',
  candidate_replies_json TEXT NOT NULL DEFAULT '[]',
  forbidden_expressions_json TEXT NOT NULL DEFAULT '[]',
  source TEXT NOT NULL DEFAULT '',
  weight REAL NOT NULL DEFAULT 1 CHECK (weight >= 0 AND weight <= 100),
  enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS persona_traits (
  id TEXT PRIMARY KEY,
  persona_id TEXT NOT NULL REFERENCES personas(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  description TEXT NOT NULL,
  triggers_json TEXT NOT NULL DEFAULT '[]',
  supports_json TEXT NOT NULL DEFAULT '[]',
  conflicts_json TEXT NOT NULL DEFAULT '[]',
  source TEXT NOT NULL DEFAULT '',
  weight REAL NOT NULL DEFAULT 1 CHECK (weight >= 0 AND weight <= 100),
  enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS knowledge_documents (
  id TEXT PRIMARY KEY,
  namespace TEXT NOT NULL DEFAULT 'default',
  title TEXT NOT NULL,
  source_uri TEXT NOT NULL DEFAULT '',
  content TEXT NOT NULL,
  content_hash TEXT NOT NULL,
  metadata_json TEXT NOT NULL DEFAULT '{}',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  UNIQUE(namespace, content_hash)
);

-- A knowledge base is a logical collection. The legacy namespace remains the
-- physical search key so existing documents and integrations stay compatible.
CREATE TABLE IF NOT EXISTS knowledge_bases (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  layer TEXT NOT NULL CHECK (layer IN ('global', 'domain', 'exclusive')),
  owner_kind TEXT NOT NULL DEFAULT '',
  owner_id TEXT NOT NULL DEFAULT '',
  namespace TEXT NOT NULL UNIQUE,
  enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
  auto_include INTEGER NOT NULL DEFAULT 0 CHECK (auto_include IN (0, 1)),
  priority INTEGER NOT NULL DEFAULT 0 CHECK (priority BETWEEN -10000 AND 10000),
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  CHECK ((layer = 'global' AND owner_kind = '' AND owner_id = '') OR
         (layer = 'domain' AND owner_kind = '' AND owner_id = '') OR
         (layer = 'exclusive' AND owner_kind IN ('persona', 'instance') AND owner_id <> ''))
);

CREATE INDEX IF NOT EXISTS idx_knowledge_bases_layer ON knowledge_bases(layer, enabled, auto_include, priority DESC);
CREATE INDEX IF NOT EXISTS idx_knowledge_bases_owner ON knowledge_bases(layer, owner_kind, owner_id, enabled);

CREATE VIRTUAL TABLE IF NOT EXISTS knowledge_documents_fts USING fts5(
  title,
  content,
  content='knowledge_documents',
  content_rowid='rowid',
  tokenize='trigram'
);

CREATE TABLE IF NOT EXISTS knowledge_vectors (
  document_id TEXT PRIMARY KEY REFERENCES knowledge_documents(id) ON DELETE CASCADE,
  content_hash TEXT NOT NULL,
  dimensions INTEGER NOT NULL CHECK (dimensions BETWEEN 64 AND 2048),
  vector_json TEXT NOT NULL,
  vector_blob BLOB,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS knowledge_chunks (
  id TEXT PRIMARY KEY,
  document_id TEXT NOT NULL REFERENCES knowledge_documents(id) ON DELETE CASCADE,
  namespace TEXT NOT NULL,
  ordinal INTEGER NOT NULL CHECK (ordinal >= 0),
  title TEXT NOT NULL,
  content TEXT NOT NULL,
  content_hash TEXT NOT NULL,
  token_estimate INTEGER NOT NULL DEFAULT 0 CHECK (token_estimate >= 0),
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  UNIQUE(document_id, ordinal)
);

CREATE VIRTUAL TABLE IF NOT EXISTS knowledge_chunks_fts USING fts5(
  chunk_id UNINDEXED,
  namespace UNINDEXED,
  title,
  content,
  tokenize='trigram'
);

CREATE TRIGGER IF NOT EXISTS knowledge_chunks_ai AFTER INSERT ON knowledge_chunks BEGIN
  INSERT INTO knowledge_chunks_fts(rowid, chunk_id, namespace, title, content)
  VALUES (new.rowid, new.id, new.namespace, new.title, new.content);
END;

CREATE TRIGGER IF NOT EXISTS knowledge_chunks_ad AFTER DELETE ON knowledge_chunks BEGIN
  DELETE FROM knowledge_chunks_fts WHERE rowid = old.rowid;
END;

CREATE TRIGGER IF NOT EXISTS knowledge_chunks_au AFTER UPDATE ON knowledge_chunks BEGIN
  DELETE FROM knowledge_chunks_fts WHERE rowid = old.rowid;
  INSERT INTO knowledge_chunks_fts(rowid, chunk_id, namespace, title, content)
  VALUES (new.rowid, new.id, new.namespace, new.title, new.content);
END;

CREATE TABLE IF NOT EXISTS knowledge_chunk_embeddings (
  chunk_id TEXT NOT NULL REFERENCES knowledge_chunks(id) ON DELETE CASCADE,
  endpoint_id TEXT NOT NULL REFERENCES model_endpoints(id) ON DELETE CASCADE,
  model TEXT NOT NULL,
  content_hash TEXT NOT NULL,
  dimensions INTEGER NOT NULL CHECK (dimensions > 0 AND dimensions <= 8192),
  vector_json TEXT NOT NULL,
  vector_blob BLOB,
  updated_at TEXT NOT NULL,
  PRIMARY KEY(chunk_id, endpoint_id)
);

CREATE TABLE IF NOT EXISTS persona_semantic_embeddings (
  item_kind TEXT NOT NULL,
  item_id TEXT NOT NULL,
  endpoint_id TEXT NOT NULL,
  model TEXT NOT NULL,
  content_hash TEXT NOT NULL,
  dimensions INTEGER NOT NULL CHECK (dimensions > 0 AND dimensions <= 8192),
  vector_json TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  PRIMARY KEY(item_kind, item_id, endpoint_id)
);

CREATE TABLE IF NOT EXISTS tools (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL UNIQUE,
  description TEXT NOT NULL DEFAULT '',
  capabilities_json TEXT NOT NULL DEFAULT '[]',
  risk_level INTEGER NOT NULL DEFAULT 0 CHECK (risk_level BETWEEN 0 AND 3),
  enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
  config_json TEXT NOT NULL DEFAULT '{}',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS skills (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL UNIQUE,
  description TEXT NOT NULL DEFAULT '',
  instructions TEXT NOT NULL,
  enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
  activation_mode TEXT NOT NULL DEFAULT 'any' CHECK (activation_mode IN ('any', 'all', 'always')),
  triggers_json TEXT NOT NULL DEFAULT '[]',
  attachment_kinds_json TEXT NOT NULL DEFAULT '[]',
  required_tools_json TEXT NOT NULL DEFAULT '[]',
  required_mcp_servers_json TEXT NOT NULL DEFAULT '[]',
  allowed_authorities_json TEXT NOT NULL DEFAULT '["member","admin"]',
  persona_ids_json TEXT NOT NULL DEFAULT '[]',
  priority INTEGER NOT NULL DEFAULT 0 CHECK (priority BETWEEN -1000 AND 1000),
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS agent_plugins (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL UNIQUE,
  description TEXT NOT NULL DEFAULT '',
  version TEXT NOT NULL DEFAULT '',
  author TEXT NOT NULL DEFAULT '',
  source TEXT NOT NULL DEFAULT 'builtin' CHECK (source IN ('builtin', 'external')),
  enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
  manifest_json TEXT NOT NULL DEFAULT '{}',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS mcp_servers (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL UNIQUE,
  transport TEXT NOT NULL CHECK (transport IN ('stdio', 'http', 'sse')),
  endpoint TEXT NOT NULL DEFAULT '',
  command TEXT NOT NULL DEFAULT '',
  args_json TEXT NOT NULL DEFAULT '[]',
  tool_prefix TEXT NOT NULL DEFAULT '',
  enabled INTEGER NOT NULL DEFAULT 0 CHECK (enabled IN (0, 1)),
  config_json TEXT NOT NULL DEFAULT '{}',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS runs (
  id TEXT PRIMARY KEY,
  interaction_id TEXT,
  state TEXT NOT NULL,
  lane TEXT NOT NULL,
  requested_capabilities_json TEXT NOT NULL DEFAULT '[]',
  selected_endpoint_id TEXT REFERENCES model_endpoints(id) ON DELETE SET NULL,
  fallback_endpoint_ids_json TEXT NOT NULL DEFAULT '[]',
  route_explanation_json TEXT NOT NULL DEFAULT '{}',
  error_code TEXT,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS deliveries (
  id TEXT PRIMARY KEY,
  run_id TEXT REFERENCES runs(id) ON DELETE SET NULL,
  transport_id TEXT NOT NULL,
  conversation_ref TEXT NOT NULL,
  status TEXT NOT NULL CHECK (status IN ('pending', 'sending', 'delivered', 'failed', 'cancelled')),
  payload_json TEXT NOT NULL,
  external_message_id TEXT,
  attempts INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
  next_attempt_at TEXT,
  last_error TEXT,
  idempotency_key TEXT NOT NULL UNIQUE,
  reply_handle TEXT,
  lease_owner TEXT,
  lease_expires_at TEXT,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS audit_events (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  actor TEXT NOT NULL,
  action TEXT NOT NULL,
  target_type TEXT NOT NULL,
  target_id TEXT,
  details_json TEXT NOT NULL DEFAULT '{}',
  created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS shadow_interactions (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  transport TEXT NOT NULL,
  conversation_hash TEXT NOT NULL,
  sender_hash TEXT NOT NULL,
  message_length INTEGER NOT NULL DEFAULT 0 CHECK (message_length >= 0),
  has_image INTEGER NOT NULL DEFAULT 0 CHECK (has_image IN (0, 1)),
  has_audio INTEGER NOT NULL DEFAULT 0 CHECK (has_audio IN (0, 1)),
  legacy_model TEXT NOT NULL DEFAULT '',
  lane TEXT NOT NULL,
  selected_endpoint_id TEXT REFERENCES model_endpoints(id) ON DELETE SET NULL,
  route_json TEXT NOT NULL,
  created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS routing_control (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  mode TEXT NOT NULL CHECK (mode IN ('auto', 'manual')),
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS routing_lane_locks (
  lane TEXT PRIMARY KEY,
  endpoint_id TEXT NOT NULL REFERENCES model_endpoints(id) ON DELETE CASCADE,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS runtime_config (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  active_persona_id TEXT REFERENCES personas(id) ON DELETE SET NULL,
  persona_injection_enabled INTEGER NOT NULL DEFAULT 1 CHECK (persona_injection_enabled IN (0, 1)),
  knowledge_injection_enabled INTEGER NOT NULL DEFAULT 1 CHECK (knowledge_injection_enabled IN (0, 1)),
  worldbook_injection_enabled INTEGER NOT NULL DEFAULT 1 CHECK (worldbook_injection_enabled IN (0, 1)),
  protected_rules TEXT NOT NULL DEFAULT '',
  reply_style TEXT NOT NULL DEFAULT '',
  max_reply_sentences INTEGER NOT NULL DEFAULT 2 CHECK (max_reply_sentences BETWEEN 1 AND 6),
  max_reply_chars INTEGER NOT NULL DEFAULT 40 CHECK (max_reply_chars BETWEEN 20 AND 1000),
  avoid_repetitive_openers INTEGER NOT NULL DEFAULT 1 CHECK (avoid_repetitive_openers IN (0, 1)),
  knowledge_namespace TEXT NOT NULL DEFAULT 'default',
  learning_enabled INTEGER NOT NULL DEFAULT 0 CHECK (learning_enabled IN (0, 1)),
  learning_topics_json TEXT NOT NULL DEFAULT '[]',
  learning_interval_hours INTEGER NOT NULL DEFAULT 24 CHECK (learning_interval_hours BETWEEN 6 AND 168),
  last_collected_at TEXT,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS admin_directives (
  id TEXT PRIMARY KEY,
  content TEXT NOT NULL,
  enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
  created_by_authority TEXT NOT NULL DEFAULT 'admin' CHECK (created_by_authority = 'admin'),
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS knowledge_candidates (
  id TEXT PRIMARY KEY,
  status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'approved', 'rejected')),
  title TEXT NOT NULL,
  content TEXT NOT NULL,
  source_uri TEXT NOT NULL DEFAULT '',
  tags_json TEXT NOT NULL DEFAULT '[]',
  created_at TEXT NOT NULL,
  reviewed_at TEXT
);

CREATE TABLE IF NOT EXISTS routing_lane_profiles (
  lane TEXT PRIMARY KEY,
  required_capabilities_json TEXT NOT NULL DEFAULT '[]',
  preferred_capabilities_json TEXT NOT NULL DEFAULT '[]',
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS integration_settings (
  id TEXT PRIMARY KEY,
  config_json TEXT NOT NULL DEFAULT '{}',
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS platform_integrations (
  id TEXT PRIMARY KEY,
  platform_type TEXT NOT NULL,
  display_name TEXT NOT NULL,
  enabled INTEGER NOT NULL DEFAULT 0 CHECK (enabled IN (0, 1)),
  credential_configured INTEGER NOT NULL DEFAULT 0 CHECK (credential_configured IN (0, 1)),
  settings_json TEXT NOT NULL DEFAULT '{}',
  credential_refs_json TEXT NOT NULL DEFAULT '{}',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS platform_connector_state (
  connector_id TEXT PRIMARY KEY,
  state_cipher BLOB NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS persona_bindings (
  id TEXT PRIMARY KEY,
  persona_id TEXT NOT NULL REFERENCES personas(id) ON DELETE CASCADE,
  transport TEXT NOT NULL DEFAULT '*',
  transport_instance TEXT NOT NULL DEFAULT '*',
  conversation_ref TEXT NOT NULL DEFAULT '*',
  priority INTEGER NOT NULL DEFAULT 100 CHECK (priority BETWEEN -10000 AND 10000),
  enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  UNIQUE(transport, transport_instance, conversation_ref)
);

CREATE TABLE IF NOT EXISTS transport_events (
  event_id TEXT PRIMARY KEY,
  idempotency_key TEXT NOT NULL UNIQUE,
  run_id TEXT UNIQUE REFERENCES runs(id) ON DELETE SET NULL,
  transport TEXT NOT NULL,
  transport_instance TEXT NOT NULL,
  conversation_ref TEXT NOT NULL,
  conversation_kind TEXT NOT NULL CHECK (conversation_kind IN ('group', 'private')),
  sender_ref TEXT NOT NULL,
  reply_handle TEXT NOT NULL,
  is_wake INTEGER NOT NULL CHECK (is_wake IN (0, 1)),
  occurred_at TEXT NOT NULL,
  accepted INTEGER NOT NULL CHECK (accepted IN (0, 1)),
  disposition TEXT NOT NULL CHECK (disposition IN ('observe', 'owned', 'rejected')),
  decision_state TEXT NOT NULL,
  decision_reason TEXT NOT NULL,
  created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS agent_affiliate_bindings (
  transport TEXT NOT NULL,
  transport_instance TEXT NOT NULL,
  sender_ref TEXT NOT NULL,
  affiliate_code TEXT NOT NULL,
  bound_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  PRIMARY KEY (transport, transport_instance, sender_ref)
);

CREATE TABLE IF NOT EXISTS agent_points_ledger (
  id TEXT PRIMARY KEY,
  transport TEXT NOT NULL,
  transport_instance TEXT NOT NULL,
  sender_ref TEXT NOT NULL,
  entry_type TEXT NOT NULL CHECK (entry_type IN ('check_in', 'redemption', 'adjustment')),
  points INTEGER NOT NULL CHECK (points <> 0),
  reference_key TEXT NOT NULL,
  note TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  UNIQUE (transport, transport_instance, sender_ref, reference_key)
);

CREATE TABLE IF NOT EXISTS agent_affiliate_owners (
  affiliate_code TEXT PRIMARY KEY COLLATE NOCASE,
  transport TEXT NOT NULL,
  transport_instance TEXT NOT NULL,
  sender_ref TEXT NOT NULL,
  verified_at TEXT NOT NULL,
  evidence TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS agent_points_catalog (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  cost_points INTEGER NOT NULL CHECK (cost_points > 0),
  stock INTEGER NOT NULL DEFAULT -1 CHECK (stock >= -1),
  enabled INTEGER NOT NULL DEFAULT 0 CHECK (enabled IN (0, 1)),
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
`

const nativeCoreIndexes = `
CREATE INDEX IF NOT EXISTS idx_model_health_samples_endpoint ON model_health_samples(endpoint_id, id DESC);
CREATE INDEX IF NOT EXISTS idx_model_health_samples_checked ON model_health_samples(checked_at, id);
CREATE INDEX IF NOT EXISTS idx_personas_namespace ON personas(namespace, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_worldbook_persona ON worldbook_entries(persona_id, enabled, priority DESC);
CREATE INDEX IF NOT EXISTS idx_persona_samples_persona ON persona_samples(persona_id, enabled, weight DESC);
CREATE INDEX IF NOT EXISTS idx_persona_traits_persona ON persona_traits(persona_id, enabled, weight DESC);
CREATE INDEX IF NOT EXISTS idx_knowledge_namespace ON knowledge_documents(namespace, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_skills_enabled ON skills(enabled, priority DESC, id);
CREATE INDEX IF NOT EXISTS idx_deliveries_pending ON deliveries(status, next_attempt_at, created_at);
CREATE INDEX IF NOT EXISTS idx_audit_created ON audit_events(created_at DESC);
CREATE INDEX IF NOT EXISTS idx_shadow_interactions_created ON shadow_interactions(created_at DESC);
CREATE INDEX IF NOT EXISTS idx_admin_directives_enabled ON admin_directives(enabled, created_at, id);
CREATE INDEX IF NOT EXISTS idx_knowledge_candidates_status ON knowledge_candidates(status, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_platform_integrations_type ON platform_integrations(platform_type, id);
CREATE INDEX IF NOT EXISTS idx_persona_bindings_match
  ON persona_bindings(enabled, transport_instance, transport, conversation_ref, priority DESC);
CREATE INDEX IF NOT EXISTS idx_agent_instances_persona ON agent_instances(persona_id, enabled, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_agent_instance_connectors_match
  ON agent_instance_connectors(connector_id, enabled, priority DESC);
CREATE INDEX IF NOT EXISTS idx_agent_instance_routes_match
  ON agent_instance_routes(enabled, connector_id, transport, conversation_ref, priority DESC);
CREATE INDEX IF NOT EXISTS idx_transport_events_run ON transport_events(run_id);
CREATE INDEX IF NOT EXISTS idx_transport_events_conversation
  ON transport_events(transport, conversation_ref, occurred_at DESC);
CREATE INDEX IF NOT EXISTS idx_appearance_libraries_namespace
  ON appearance_libraries(namespace, enabled DESC, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_appearance_library_references_library
  ON appearance_library_references(library_id, enabled DESC, is_primary DESC, sort_order, created_at);
CREATE INDEX IF NOT EXISTS idx_persona_appearance_libraries_library
  ON persona_appearance_libraries(library_id, persona_id);
CREATE INDEX IF NOT EXISTS idx_worldbooks_namespace
  ON worldbooks(namespace, enabled DESC, priority DESC);
CREATE INDEX IF NOT EXISTS idx_worldbook_book_entries_book
  ON worldbook_book_entries(book_id, enabled DESC, priority DESC, insertion_order);
CREATE INDEX IF NOT EXISTS idx_persona_worldbook_links_book
  ON persona_worldbook_links(worldbook_id, persona_id);
CREATE INDEX IF NOT EXISTS idx_visual_scenes_namespace
  ON visual_scenes(namespace, enabled DESC, category, priority DESC);
CREATE INDEX IF NOT EXISTS idx_model_usage_created_cost
  ON model_usage_events(created_at, estimated_cost);
CREATE INDEX IF NOT EXISTS idx_model_usage_project_created_cost
  ON model_usage_events(project_id, created_at, estimated_cost);
CREATE INDEX IF NOT EXISTS idx_execution_receipts_session_created
  ON execution_receipts(session_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_execution_receipts_work_created
  ON execution_receipts(work_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_execution_receipts_created
  ON execution_receipts(created_at DESC);
CREATE INDEX IF NOT EXISTS idx_native_dispatch_intents_state_updated
  ON native_dispatch_intents(state, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_native_dispatch_intents_session_created
  ON native_dispatch_intents(session_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_swarm_delegations_session_updated
  ON swarm_delegations(session_id, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_swarm_delegations_state_updated
  ON swarm_delegations(state, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_provider_conn_creds_conn
  ON provider_connection_credentials(connection_id, enabled, priority DESC, created_at ASC);
CREATE INDEX IF NOT EXISTS idx_project_candidate_assets_project_status
  ON project_candidate_assets(project_id, status, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_knowledge_chunks_ns_doc
  ON knowledge_chunks(namespace, document_id, ordinal);
CREATE INDEX IF NOT EXISTS idx_knowledge_chunk_embeddings_endpoint
  ON knowledge_chunk_embeddings(endpoint_id, chunk_id);
CREATE INDEX IF NOT EXISTS idx_knowledge_namespace_source
  ON knowledge_documents(namespace, source_uri);
CREATE INDEX IF NOT EXISTS idx_persona_semantic_embeddings_ep_kind
  ON persona_semantic_embeddings(endpoint_id, item_kind, item_id);
CREATE INDEX IF NOT EXISTS idx_model_endpoint_connections_conn
  ON model_endpoint_connections(connection_id);
CREATE INDEX IF NOT EXISTS idx_audit_created_id
  ON audit_events(created_at, id);
CREATE INDEX IF NOT EXISTS idx_audit_events_action_created
  ON audit_events(action, created_at DESC);

CREATE TRIGGER IF NOT EXISTS knowledge_documents_ai AFTER INSERT ON knowledge_documents BEGIN
  INSERT INTO knowledge_documents_fts(rowid, title, content) VALUES (new.rowid, new.title, new.content);
END;
CREATE TRIGGER IF NOT EXISTS knowledge_documents_ad AFTER DELETE ON knowledge_documents BEGIN
  INSERT INTO knowledge_documents_fts(knowledge_documents_fts, rowid, title, content)
  VALUES ('delete', old.rowid, old.title, old.content);
END;
CREATE TRIGGER IF NOT EXISTS knowledge_documents_au AFTER UPDATE ON knowledge_documents BEGIN
  INSERT INTO knowledge_documents_fts(knowledge_documents_fts, rowid, title, content)
  VALUES ('delete', old.rowid, old.title, old.content);
  INSERT INTO knowledge_documents_fts(rowid, title, content) VALUES (new.rowid, new.title, new.content);
END;
`

type coreSchemaTx interface {
	Exec(query string, args ...any) (sql.Result, error)
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
}

func dropRetiredCoreTables(tx coreSchemaTx) error {
	for _, table := range []string{
		"private_bot_activities",
		"private_bot_sessions",
		"private_bot_acl",
		"private_bot_idempotency",
		"private_bots",
		"persona_visual_references",
		"trusted_adapter_health",
		"trusted_adapters",
		"capability_bindings",
		"capability_manifests",
	} {
		if _, err := tx.Exec("DROP TABLE IF EXISTS " + table); err != nil {
			return err
		}
	}
	return nil
}

func sanitizeExternalPluginManifest(value any) map[string]any {
	manifest, ok := value.(map[string]any)
	if !ok || manifest == nil {
		manifest = map[string]any{}
	}
	reserved := map[string]struct{}{
		"integrationid": {}, "togglemode": {}, "configpath": {}, "configview": {},
		"health": {}, "healthmode": {}, "healthtable": {}, "healthtables": {}, "requiredtoolids": {},
	}
	var clean func(any) any
	clean = func(current any) any {
		switch typed := current.(type) {
		case map[string]any:
			result := map[string]any{}
			for key, child := range typed {
				if _, skip := reserved[strings.ToLower(strings.TrimSpace(key))]; !skip {
					result[key] = clean(child)
				}
			}
			return result
		case []any:
			result := make([]any, 0, len(typed))
			for _, child := range typed {
				result = append(result, clean(child))
			}
			return result
		default:
			return current
		}
	}
	result, _ := clean(manifest).(map[string]any)
	if result == nil {
		result = map[string]any{}
	}
	if _, ok := result["category"]; !ok {
		result["category"] = "extension"
	}
	result["manifestSchemaVersion"] = 1
	result["toggleMode"] = "readonly"
	result["healthMode"] = "registration"
	return result
}

const idolPackPresenceSQL = `SELECT EXISTS(SELECT 1 FROM personas WHERE id IN ('doubao-ai','dafeiyu','hajimi','cmei','gmei','kmei','luna-lab'))`

func migrateCoreConfig(db *sql.DB) error {
	// Warm-boot fast-path: avoid opening a write transaction or re-running DDL/seeding
	// when the database is already at nativeCoreSchemaVersion and coreSchemaMetaRev.
	var fastCurrent int
	if err := db.QueryRow("PRAGMA user_version").Scan(&fastCurrent); err != nil {
		return err
	}
	if fastCurrent > nativeCoreSchemaVersion {
		return fmt.Errorf("database schema %d is newer than supported %d", fastCurrent, nativeCoreSchemaVersion)
	}
	if fastCurrent == nativeCoreSchemaVersion {
		var rev, idolSeeded int
		if err := db.QueryRow("SELECT rev, idol_seeded FROM core_schema_meta WHERE id = 1").Scan(&rev, &idolSeeded); err == nil && rev == coreSchemaMetaRev {
			if idolSeeded == 1 {
				return nil
			}
			var hasIdol int
			if err := db.QueryRow(idolPackPresenceSQL).Scan(&hasIdol); err == nil && hasIdol == 0 {
				return nil
			}
		}
	}

	tx, err := db.BeginTx(context.Background(), nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var current int
	if err = tx.QueryRow("PRAGMA user_version").Scan(&current); err != nil {
		return err
	}
	if current > nativeCoreSchemaVersion {
		return fmt.Errorf("database schema %d is newer than supported %d", current, nativeCoreSchemaVersion)
	}
	var prevMetaRev, prevIdolSeeded int
	if scanErr := tx.QueryRow("SELECT rev, idol_seeded FROM core_schema_meta WHERE id = 1").Scan(&prevMetaRev, &prevIdolSeeded); scanErr != nil {
		_ = tx.QueryRow("SELECT rev FROM core_schema_meta WHERE id = 1").Scan(&prevMetaRev)
	}
	if current == nativeCoreSchemaVersion && prevMetaRev == coreSchemaMetaRev {
		if prevIdolSeeded == 1 {
			return nil
		}
		var hasIdol int
		if err = tx.QueryRow(idolPackPresenceSQL).Scan(&hasIdol); err != nil {
			return err
		}
		if hasIdol == 0 {
			return nil
		}
		if err = seedIdolPersonaTuningAll(tx, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
		if _, err = tx.Exec(`UPDATE core_schema_meta SET idol_seeded = 1 WHERE id = 1`); err != nil {
			return err
		}
		return tx.Commit()
	}
	if _, err = tx.Exec(nativeCoreTables); err != nil {
		return fmt.Errorf("create Core schema: %w", err)
	}
	if err = dropRetiredCoreTables(tx); err != nil {
		return fmt.Errorf("drop retired Core schema tables: %w", err)
	}
	if current > 0 && current < 57 {
		if err = migratePersonaBindingsV57(tx); err != nil {
			return err
		}
	}
	if current > 0 && current < 90 {
		if err = migrateExecutionReceiptsV90(tx); err != nil {
			return err
		}
	}
	tableCols := map[string]map[string]bool{}
	for _, column := range []struct{ table, name, definition string }{
		{"personas", "namespace", "TEXT NOT NULL DEFAULT 'default'"},
		{"personas", "avatar_data_uri", "TEXT NOT NULL DEFAULT ''"},
		{"personas", "visual_description", "TEXT NOT NULL DEFAULT ''"},
		{"worldbook_entries", "selective_logic", "TEXT NOT NULL DEFAULT 'and_any'"},
		{"worldbook_entries", "scan_depth", "INTEGER NOT NULL DEFAULT 0"},
		{"appearance_libraries", "outfit_length", "TEXT NOT NULL DEFAULT 'auto' CHECK (outfit_length IN ('auto', 'short', 'long'))"},
		{"appearance_libraries", "facial_anchor", "TEXT NOT NULL DEFAULT ''"},
		{"appearance_libraries", "daily_motif_anchor", "TEXT NOT NULL DEFAULT ''"},
		{"appearance_libraries", "video_motion_anchor", "TEXT NOT NULL DEFAULT ''"},
		{"model_endpoints", "execution_kind", "TEXT NOT NULL DEFAULT 'llm' CHECK (execution_kind IN ('llm', 'tool', 'media'))"},
		{"model_endpoints", "adapter_ref", "TEXT NOT NULL DEFAULT ''"},
		{"model_endpoints", "pricing_source", "TEXT NOT NULL DEFAULT ''"},
		{"model_endpoints", "pricing_checked_at", "TEXT NOT NULL DEFAULT ''"},
		{"model_endpoints", "pricing_currency", "TEXT NOT NULL DEFAULT 'USD'"},
		{"provider_connections", "pricing_url", "TEXT NOT NULL DEFAULT ''"},
		{"model_health", "status_message", "TEXT NOT NULL DEFAULT ''"},
		{"runtime_config", "worldbook_injection_enabled", "INTEGER NOT NULL DEFAULT 1 CHECK (worldbook_injection_enabled IN (0, 1))"},
		{"runtime_config", "reply_style", "TEXT NOT NULL DEFAULT ''"},
		{"runtime_config", "max_reply_sentences", "INTEGER NOT NULL DEFAULT 2 CHECK (max_reply_sentences BETWEEN 1 AND 6)"},
		{"runtime_config", "max_reply_chars", "INTEGER NOT NULL DEFAULT 40 CHECK (max_reply_chars BETWEEN 20 AND 1000)"},
		{"runtime_config", "avoid_repetitive_openers", "INTEGER NOT NULL DEFAULT 1 CHECK (avoid_repetitive_openers IN (0, 1))"},
		{"platform_integrations", "settings_json", "TEXT NOT NULL DEFAULT '{}'"},
		{"platform_integrations", "credential_refs_json", "TEXT NOT NULL DEFAULT '{}'"},
		{"deliveries", "reply_handle", "TEXT"},
		{"deliveries", "lease_owner", "TEXT"},
		{"deliveries", "lease_expires_at", "TEXT"},
		{"model_usage_events", "usage_source", "TEXT NOT NULL DEFAULT 'observed'"},
		{"model_usage_events", "project_id", "TEXT NOT NULL DEFAULT ''"},
		{"model_usage_events", "task_id", "TEXT NOT NULL DEFAULT ''"},
		{"knowledge_vectors", "vector_blob", "BLOB"},
		{"knowledge_chunk_embeddings", "vector_blob", "BLOB"},
		{"core_schema_meta", "idol_seeded", "INTEGER NOT NULL DEFAULT 0"},
	} {
		if err = ensureCoreSchemaColumnCached(tx, tableCols, column.table, column.name, column.definition); err != nil {
			return err
		}
	}
	if prevMetaRev < 1 {
		if _, err = tx.Exec(`
			DROP TRIGGER IF EXISTS knowledge_chunks_ai;
			DROP TRIGGER IF EXISTS knowledge_chunks_ad;
			DROP TRIGGER IF EXISTS knowledge_chunks_au;
			CREATE TRIGGER knowledge_chunks_ai AFTER INSERT ON knowledge_chunks BEGIN
			  INSERT INTO knowledge_chunks_fts(rowid, chunk_id, namespace, title, content)
			  VALUES (new.rowid, new.id, new.namespace, new.title, new.content);
			END;
			CREATE TRIGGER knowledge_chunks_ad AFTER DELETE ON knowledge_chunks BEGIN
			  DELETE FROM knowledge_chunks_fts WHERE rowid = old.rowid;
			END;
			CREATE TRIGGER knowledge_chunks_au AFTER UPDATE ON knowledge_chunks BEGIN
			  DELETE FROM knowledge_chunks_fts WHERE rowid = old.rowid;
			  INSERT INTO knowledge_chunks_fts(rowid, chunk_id, namespace, title, content)
			  VALUES (new.rowid, new.id, new.namespace, new.title, new.content);
			END;
			DELETE FROM knowledge_chunks_fts;
			INSERT INTO knowledge_chunks_fts(rowid, chunk_id, namespace, title, content)
			  SELECT rowid, id, namespace, title, content FROM knowledge_chunks;
		`); err != nil {
			return fmt.Errorf("upgrade knowledge_chunks_fts rowid triggers: %w", err)
		}
	}
	if _, err = tx.Exec(nativeCoreIndexes); err != nil {
		return fmt.Errorf("create Core schema indexes: %w", err)
	}
	if current < nativeCoreSchemaVersion {
		if err = syncKnowledgeBases(tx); err != nil {
			return err
		}
		if err = seedCoreConfig(tx, current); err != nil {
			return err
		}
		if current < 41 && (current > 0 || hasBootstrapModelCredentials()) {
			if err = syncProviderConnection(tx); err != nil {
				return err
			}
		}
		if _, err = tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", nativeCoreSchemaVersion)); err != nil {
			return err
		}
	}
	idolSeeded := prevIdolSeeded
	if idolSeeded == 0 {
		var hasIdol int
		if err = tx.QueryRow(idolPackPresenceSQL).Scan(&hasIdol); err != nil {
			return err
		}
		if hasIdol == 1 {
			if current == nativeCoreSchemaVersion {
				if err = seedIdolPersonaTuningAll(tx, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
					return err
				}
			}
			idolSeeded = 1
		}
	}
	if _, err = tx.Exec(`INSERT INTO core_schema_meta(id, rev, idol_seeded) VALUES (1, ?, ?) ON CONFLICT(id) DO UPDATE SET rev = excluded.rev, idol_seeded = excluded.idol_seeded`, coreSchemaMetaRev, idolSeeded); err != nil {
		return err
	}
	return tx.Commit()
}
