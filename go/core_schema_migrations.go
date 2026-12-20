package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
)

func migratePersonaBindingsV57(tx coreSchemaTx) error {
	rows, err := tx.Query("PRAGMA table_info(persona_bindings)")
	if err != nil {
		return err
	}
	defer rows.Close()
	hasInstance := false
	for rows.Next() {
		var cid int
		var name, columnType string
		var notNull, pk int
		var defaultValue any
		if err = rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &pk); err != nil {
			return err
		}
		if name == "transport_instance" {
			hasInstance = true
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if hasInstance {
		return nil
	}
	if _, err = tx.Exec(`DROP INDEX IF EXISTS idx_persona_bindings_match`); err != nil {
		return err
	}
	if _, err = tx.Exec(`ALTER TABLE persona_bindings RENAME TO persona_bindings_v56`); err != nil {
		return err
	}
	if _, err = tx.Exec(`
		CREATE TABLE persona_bindings (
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
		)`); err != nil {
		return err
	}
	if _, err = tx.Exec(`
		INSERT INTO persona_bindings
			(id, persona_id, transport, transport_instance, conversation_ref, priority, enabled, created_at, updated_at)
		SELECT id, persona_id, transport, '*', conversation_ref, priority, enabled, created_at, updated_at
		FROM persona_bindings_v56`); err != nil {
		return err
	}
	if _, err = tx.Exec(`DROP TABLE persona_bindings_v56`); err != nil {
		return err
	}
	_, err = tx.Exec(`CREATE INDEX IF NOT EXISTS idx_persona_bindings_match
		ON persona_bindings(enabled, transport_instance, transport, conversation_ref, priority DESC)`)
	return err
}

func syncProviderConnection(tx coreSchemaTx) error {
	var raw string
	if err := tx.QueryRow("SELECT config_json FROM integration_settings WHERE id = 'provider_policy'").Scan(&raw); err != nil {
		return err
	}
	var policy struct {
		ProviderID    string `json:"providerId"`
		ProviderType  string `json:"providerType"`
		APIBase       string `json:"apiBase"`
		CredentialRef string `json:"credentialRef"`
	}
	if err := json.Unmarshal([]byte(raw), &policy); err != nil {
		return fmt.Errorf("decode provider policy: %w", err)
	}
	provider := strings.TrimSpace(policy.ProviderID)
	apiBase := strings.TrimRight(strings.TrimSpace(policy.APIBase), "/")
	if provider == "" || apiBase == "" {
		return nil
	}
	now := "strftime('%Y-%m-%dT%H:%M:%fZ', 'now')"
	connectionID := "connection-" + provider
	if _, err := tx.Exec(`
		INSERT INTO provider_connections (id, provider, protocol, api_base, credential_ref, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, `+now+`, `+now+`)
		ON CONFLICT(provider) DO UPDATE SET protocol = excluded.protocol,
			api_base = excluded.api_base, credential_ref = excluded.credential_ref, updated_at = excluded.updated_at
	`, connectionID, provider, policy.ProviderType, apiBase, policy.CredentialRef); err != nil {
		return fmt.Errorf("sync provider connection: %w", err)
	}
	_, err := tx.Exec(`INSERT OR IGNORE INTO model_endpoint_connections (endpoint_id, connection_id, updated_at)
		SELECT id, ?, `+now+` FROM model_endpoints WHERE enabled = 1 AND execution_kind = 'llm'`, connectionID)
	return err
}

func ensureCoreSchemaColumn(tx coreSchemaTx, table, column, definition string) error {
	return ensureCoreSchemaColumnCached(tx, nil, table, column, definition)
}

func ensureCoreSchemaColumnCached(tx coreSchemaTx, cache map[string]map[string]bool, table, column, definition string) error {
	var cols map[string]bool
	if cache != nil {
		cols = cache[table]
	}
	if cols == nil {
		rows, err := tx.Query("PRAGMA table_info(" + table + ")")
		if err != nil {
			return err
		}
		cols = map[string]bool{}
		for rows.Next() {
			var cid, notNull, primaryKey int
			var name, kind string
			var defaultValue any
			if err = rows.Scan(&cid, &name, &kind, &notNull, &defaultValue, &primaryKey); err != nil {
				rows.Close()
				return err
			}
			cols[name] = true
		}
		if err = rows.Close(); err != nil {
			return err
		}
		if cache != nil {
			cache[table] = cols
		}
	}
	if cols[column] {
		return nil
	}
	if _, err := tx.Exec("ALTER TABLE " + table + " ADD COLUMN " + column + " " + definition); err != nil {
		return fmt.Errorf("add %s.%s: %w", table, column, err)
	}
	cols[column] = true
	return nil
}

func migratePluginContractsV72(tx coreSchemaTx, now string) error {
	manifests := map[string]string{
		"sub2api-channel-monitor": `{"manifestSchemaVersion":1,"category":"monitoring","integrationId":"ops_policy","toggleMode":"policy_field","configView":"integrations","configPath":"/api/v1/integrations/ops_policy","healthMode":"live","commands":["/渠道","/雷达","/分组名"],"capabilities":["近90分钟真实监控卡片截图","单组详情","模型评分雷达"],"toolIds":["ops-status"],"references":[]}`,
		"affiliate-invite":        `{"manifestSchemaVersion":1,"category":"growth","integrationId":"affiliate_policy","toggleMode":"policy_field","configView":"integrations","configPath":"/api/v1/integrations/affiliate_policy","healthMode":"readiness","commands":["/绑定 邀请码","/邀请链接","/签到","/查询积分","/积分查询","/积分兑换","/抽奖"],"capabilities":["QQ 邀请码绑定","签到积分","统一积分账户","积分兑换入口","薅乐马抽奖入口"],"toolIds":[],"references":[]}`,
		"group-conversation":      `{"manifestSchemaVersion":1,"category":"conversation","integrationId":"group_chat_policy","toggleMode":"policy_field","configView":"integrations","configPath":"/api/v1/integrations/group_chat_policy","healthMode":"readiness","commands":[],"capabilities":["群聊参与决策","智能批量上下文","主动对话冷却","低价值消息过滤"],"toolIds":[],"dependencies":["companion-context"]}`,
		"memory-relationship":     `{"manifestSchemaVersion":1,"category":"memory","integrationId":"memory_policy","toggleMode":"policy_field","configView":"memories","configPath":"/api/v1/integrations/memory_policy","healthMode":"readiness","commands":[],"capabilities":["自动记忆采集","关系脉冲","群组记忆隔离","互动反馈"],"toolIds":["memory-recall","memory-remember","memory-forget"]}`,
		"knowledge-retrieval":     `{"manifestSchemaVersion":1,"category":"knowledge","integrationId":"retrieval_policy","toggleMode":"policy_field","configView":"knowledge","configPath":"/api/v1/integrations/retrieval_policy","healthMode":"readiness","commands":[],"capabilities":["混合检索","Embedding 向量","知识候选审核","相似度阈值"],"toolIds":[]}`,
		"document-multimodal":     `{"manifestSchemaVersion":1,"category":"media","integrationId":"document_policy","toggleMode":"policy_field","configView":"knowledge","configPath":"/api/v1/integrations/document_policy","healthMode":"readiness","commands":[],"capabilities":["图片理解","文档提取","附件上下文续接","媒体回收"],"toolIds":["read-document"]}`,
		"image-generation":        `{"manifestSchemaVersion":1,"category":"media","integrationId":"image_policy","toggleMode":"policy_field","configView":"integrations","configPath":"/api/v1/integrations/image_policy","healthMode":"readiness","commands":[],"capabilities":["图片生成","视觉导演","任务并发限制","提示词审计"],"toolIds":["image-generate","grok-generate-image"]}`,
		"web-search-learning":     `{"manifestSchemaVersion":1,"category":"research","integrationId":"grok_policy","toggleMode":"policy_field","configView":"integrations","configPath":"/api/v1/integrations/grok_policy","healthMode":"readiness","commands":[],"capabilities":["联网搜索","来源摘要","图片与视频","TTS","学习 worker"],"toolIds":["grok-web-search"]}`,
		"companion-context":       `{"manifestSchemaVersion":1,"category":"conversation","integrationId":"companion_policy","toggleMode":"policy_field","configView":"integrations","configPath":"/api/v1/integrations/companion_policy","healthMode":"readiness","commands":[],"capabilities":["主题状态","上下文预算","会话摘要","冷回忆"],"toolIds":[]}`,
		"message-experience":      `{"manifestSchemaVersion":1,"category":"conversation","integrationId":"message_policy","toggleMode":"readonly","configView":"integrations","configPath":"/api/v1/integrations/message_policy","healthMode":"readiness","commands":[],"capabilities":["分段回复","工具进度","图片与视频进度","文档进度"],"toolIds":[]}`,
		"content-safety":          `{"manifestSchemaVersion":1,"category":"governance","integrationId":"content_boundary_policy","toggleMode":"policy_field","configView":"security","configPath":"/api/v1/integrations/content_boundary_policy","healthMode":"readiness","commands":[],"capabilities":["内容边界","风险分级回复","触发词与例外","模型安全指令"],"toolIds":[]}`,
		"tools-and-mcp":           `{"manifestSchemaVersion":1,"category":"extension","toggleMode":"readonly","configView":"tools","configPath":"/api/v1/tools","healthMode":"resources","commands":[],"capabilities":["工具目录","风险等级","审批模式","MCP 服务"],"toolIds":[],"healthTables":["tools","mcp_servers"]}`,
		"skills-library":          `{"manifestSchemaVersion":1,"category":"extension","toggleMode":"readonly","configView":"skills","configPath":"/api/v1/skills","healthMode":"resources","commands":[],"capabilities":["技能触发器","角色授权","工具依赖","优先级编排"],"toolIds":[],"healthTables":["skills"]}`,
	}
	for id, manifest := range manifests {
		if _, err := tx.Exec(`UPDATE agent_plugins SET version = '1.1.0', manifest_json = ?, updated_at = ? WHERE id = ? AND source = 'builtin'`, manifest, now, id); err != nil {
			return fmt.Errorf("update plugin contract %s: %w", id, err)
		}
	}
	rows, err := tx.Query(`SELECT id, manifest_json FROM agent_plugins WHERE source = 'external'`)
	if err != nil {
		return err
	}
	type externalManifest struct{ id, raw string }
	external := []externalManifest{}
	for rows.Next() {
		var item externalManifest
		if err = rows.Scan(&item.id, &item.raw); err != nil {
			rows.Close()
			return err
		}
		external = append(external, item)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err = rows.Close(); err != nil {
		return err
	}
	for _, item := range external {
		decoded := map[string]any{}
		_ = json.Unmarshal([]byte(item.raw), &decoded)
		manifest := sanitizeExternalPluginManifest(decoded)
		if _, err = tx.Exec(`UPDATE agent_plugins SET enabled = 1, manifest_json = ?, updated_at = ? WHERE id = ?`, mgmtJSON(manifest), now, item.id); err != nil {
			return fmt.Errorf("sanitize external plugin %s: %w", item.id, err)
		}
	}
	return nil
}

func migrateTrustedAdaptersV73(tx coreSchemaTx, now string) error {
	var raw string
	if err := tx.QueryRow("SELECT config_json FROM integration_settings WHERE id = 'affiliate_policy'").Scan(&raw); err != nil {
		return fmt.Errorf("read affiliate aliases for v73: %w", err)
	}
	config := map[string]any{}
	if err := json.Unmarshal([]byte(raw), &config); err != nil {
		return fmt.Errorf("decode affiliate aliases for v73: %w", err)
	}
	aliases, _ := config["pointsAliases"].([]any)
	found := false
	for _, value := range aliases {
		alias, ok := value.(string)
		if ok && strings.EqualFold(strings.TrimSpace(alias), "/积分查询") {
			found = true
			break
		}
	}
	if !found {
		config["pointsAliases"] = append(aliases, "/积分查询")
		if _, err := tx.Exec("UPDATE integration_settings SET config_json = ?, updated_at = ? WHERE id = 'affiliate_policy'", mgmtJSON(config), now); err != nil {
			return fmt.Errorf("add affiliate points alias for v73: %w", err)
		}
	}
	var manifestRaw string
	if err := tx.QueryRow("SELECT manifest_json FROM agent_plugins WHERE id = 'affiliate-invite'").Scan(&manifestRaw); err != nil {
		if err == sql.ErrNoRows {
			return nil
		}
		return fmt.Errorf("read affiliate plugin manifest for v73: %w", err)
	}
	manifest := map[string]any{}
	if err := json.Unmarshal([]byte(manifestRaw), &manifest); err != nil {
		return fmt.Errorf("decode affiliate plugin manifest for v73: %w", err)
	}
	commands, _ := manifest["commands"].([]any)
	found = false
	for _, value := range commands {
		command, ok := value.(string)
		if ok && strings.EqualFold(strings.TrimSpace(command), "/积分查询") {
			found = true
			break
		}
	}
	if !found {
		manifest["commands"] = append(commands, "/积分查询")
	}
	if _, err := tx.Exec("UPDATE agent_plugins SET version = '1.1.1', manifest_json = ?, updated_at = ? WHERE id = 'affiliate-invite'", mgmtJSON(manifest), now); err != nil {
		return fmt.Errorf("update affiliate plugin manifest for v73: %w", err)
	}
	return nil
}

func migratePluginRuntimeHealthV76(tx coreSchemaTx, now string) error {
	imageManifest := `{"manifestSchemaVersion":1,"category":"media","integrationId":"image_policy","toggleMode":"policy_field","configView":"integrations","configPath":"/api/v1/integrations/image_policy","healthMode":"media_image","commands":[],"capabilities":["图片生成","视觉导演","真实成品校验","任务并发限制","提示词审计"],"toolIds":["image-generate","grok-generate-image"]}`
	searchManifest := `{"manifestSchemaVersion":1,"category":"research","integrationId":"grok_policy","toggleMode":"policy_field","configView":"integrations","configPath":"/api/v1/integrations/grok_policy","healthMode":"readiness","commands":[],"capabilities":["联网搜索","来源摘要","TTS","学习 worker"],"toolIds":["grok-web-search"]}`
	videoManifest := `{"manifestSchemaVersion":1,"category":"media","integrationId":"image_policy","toggleMode":"readonly","configView":"integrations","configPath":"/api/v1/integrations/grok_policy","healthMode":"media_video","commands":[],"capabilities":["视频生成","异步任务追踪","真实成品校验","追问恢复"],"toolIds":["grok-generate-video"],"dependencies":["image-generation"]}`
	statements := []struct {
		query string
		args  []any
	}{
		{`UPDATE agent_plugins SET version = '1.2.0', manifest_json = ?, updated_at = ` + now + ` WHERE id = 'image-generation' AND source = 'builtin'`, []any{imageManifest}},
		{`UPDATE agent_plugins SET name = '搜索与学习', description = '接入联网搜索、来源摘要、TTS 和学习 worker，按角色与策略开放。', version = '1.2.0', manifest_json = ?, updated_at = ` + now + ` WHERE id = 'web-search-learning' AND source = 'builtin'`, []any{searchManifest}},
		{`INSERT OR IGNORE INTO agent_plugins
			(id, name, description, version, author, source, enabled, manifest_json, created_at, updated_at)
			VALUES ('video-generation', '视频生成', '独立展示视频创建、轮询、下载和附件成品的真实运行状态。', '1.0.0', 'ohlao', 'builtin', 1, ?, ` + now + `, ` + now + `)`, []any{videoManifest}},
	}
	for _, statement := range statements {
		if _, err := tx.Exec(statement.query, statement.args...); err != nil {
			return fmt.Errorf("migrate plugin runtime health v76: %w", err)
		}
	}
	return nil
}

func migrateAppearanceLibrariesV77(tx coreSchemaTx, now string) error {
	rows, err := tx.Query(`SELECT id, namespace, name, visual_description FROM personas ORDER BY id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var personaID, namespace, name, visualDescription string
		if err := rows.Scan(&personaID, &namespace, &name, &visualDescription); err != nil {
			return err
		}
		libraryID := "persona-appearance-" + personaID
		libraryName := strings.TrimSpace(name)
		if libraryName == "" {
			libraryName = personaID
		}
		libraryName += " 默认外观库"
		var nameExists int
		if err := tx.QueryRow(`SELECT count(*) FROM appearance_libraries WHERE namespace = ? AND name = ? AND id <> ?`, namespace, libraryName, libraryID).Scan(&nameExists); err != nil {
			return err
		}
		if nameExists > 0 {
			libraryName += " · " + personaID
		}
		if _, err := tx.Exec(`INSERT OR IGNORE INTO appearance_libraries
			(id, namespace, name, description, visual_description, source_persona_id, enabled, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, 1, `+now+`, `+now+`)`, libraryID, namespace, libraryName,
			"沿用角色卡已有视觉素材；可被多个角色共用。", visualDescription, personaID); err != nil {
			return fmt.Errorf("seed appearance library for %s: %w", personaID, err)
		}
		if _, err := tx.Exec(`INSERT OR IGNORE INTO persona_appearance_libraries
			(persona_id, library_id, updated_at) VALUES (?, ?, `+now+`)`, personaID, libraryID); err != nil {
			return fmt.Errorf("bind appearance library for %s: %w", personaID, err)
		}
	}
	return rows.Err()
}

func migrateRewardsV78(tx coreSchemaTx, now string) error {
	var raw string
	if err := tx.QueryRow("SELECT config_json FROM integration_settings WHERE id = 'affiliate_policy'").Scan(&raw); err != nil {
		return fmt.Errorf("read affiliate policy for v78: %w", err)
	}
	config := map[string]any{}
	if err := json.Unmarshal([]byte(raw), &config); err != nil {
		return fmt.Errorf("decode affiliate policy for v78: %w", err)
	}
	defaults := map[string]any{
		"checkInPoints":  float64(10),
		"checkInAliases": []any{"/签到"},
		"redeemAliases":  []any{"/积分兑换"},
		"lotteryUrl":     "",
		"lotteryAliases": []any{"/抽奖"},
	}
	changed := false
	for key, value := range defaults {
		if _, exists := config[key]; !exists {
			config[key] = value
			changed = true
		}
	}
	if changed {
		if _, err := tx.Exec("UPDATE integration_settings SET config_json = ?, updated_at = ? WHERE id = 'affiliate_policy'", mgmtJSON(config), now); err != nil {
			return fmt.Errorf("update affiliate policy for v78: %w", err)
		}
	}
	manifest := `{"manifestSchemaVersion":1,"category":"growth","integrationId":"affiliate_policy","toggleMode":"policy_field","configView":"integrations","configPath":"/api/v1/integrations/affiliate_policy","healthMode":"readiness","commands":["/绑定 邀请码","/邀请链接","/签到","/查询积分","/积分查询","/积分兑换","/抽奖"],"capabilities":["QQ 邀请码绑定","签到积分","统一积分账户","积分兑换入口","薅乐马抽奖入口"],"toolIds":[],"references":[]}`
	if _, err := tx.Exec("UPDATE agent_plugins SET name = '积分与活动', description = '统一签到积分、邀请奖励和活动入口，准备积分兑换。', version = '1.2.0', manifest_json = ?, updated_at = ? WHERE id = 'affiliate-invite' AND source = 'builtin'", manifest, now); err != nil {
		return fmt.Errorf("update affiliate plugin for v78: %w", err)
	}
	return nil
}

func migrateDoubaoVisualIdentityV79(tx coreSchemaTx, now string) error {
	legacyPredicate := `(
		instr(visual_description, '可使用米白色交领上衣配浅青色滚边') > 0 OR
		(instr(visual_description, '服装随季节、天气、地点和活动合理变化') > 0 AND
		 instr(visual_description, '乌黑柔顺的中长发') > 0)
	)`
	if _, err := tx.Exec(`UPDATE personas SET visual_description = ?, updated_at = ?
		WHERE id = 'doubao' AND `+legacyPredicate, canonicalDoubaoVisualDescription, now); err != nil {
		return fmt.Errorf("update Doubao visual identity for v79: %w", err)
	}
	if _, err := tx.Exec(`UPDATE appearance_libraries SET visual_description = ?, updated_at = ?
		WHERE id = 'persona-appearance-doubao' AND `+legacyPredicate, canonicalDoubaoVisualDescription, now); err != nil {
		return fmt.Errorf("update Doubao appearance library for v79: %w", err)
	}
	return nil
}

func migrateXiaomanShorterOutfitV80(tx coreSchemaTx, now string) error {
	legacyPredicate := `(
		(
			instr(visual_description, '修身运动装、短裙、长靴、各类丝袜') > 0 OR
			instr(visual_description, '穿搭有审美和边界感') > 0 OR
			instr(visual_description, '场景、天气、时间、机位、表情和衣服随当下变化') > 0 OR
			instr(visual_description, '服装随时间与话题自然变化') > 0
		)
		AND instr(visual_description, '膝盖以上') = 0
	)`
	if _, err := tx.Exec(`UPDATE personas SET visual_description = ?, character_version = '1.3.2', source_version = 'go-schema-80', updated_at = ?
		WHERE id = 'xiaoman' AND source_version IN ('go-seed-0.9.3', 'go-schema-63', 'go-schema-64', 'go-schema-74') AND `+legacyPredicate, canonicalXiaomanVisualDescription, now); err != nil {
		return fmt.Errorf("update Xiaoman visual identity for v80: %w", err)
	}
	if _, err := tx.Exec(`UPDATE appearance_libraries SET visual_description = ?, updated_at = ?
		WHERE id = 'persona-appearance-xiaoman' AND `+legacyPredicate, canonicalXiaomanVisualDescription, now); err != nil {
		return fmt.Errorf("update Xiaoman appearance library for v80: %w", err)
	}
	return nil
}

func migrateGrokPaidChatTimeoutV81(tx coreSchemaTx, now string) error {
	if _, err := tx.Exec(`UPDATE provider_connections
		SET timeout_seconds = 20, updated_at = ?
		WHERE id = 'connection-grok-paid-chat' AND timeout_seconds = 10`, now); err != nil {
		return fmt.Errorf("update Grok paid chat timeout for v81: %w", err)
	}
	return nil
}

func migrateCodexRadarSourceV82(tx coreSchemaTx, now string) error {
	const radarURL = "https://api.codexradar.com/api/v1/intelligence-efficiency?v=20260823-trend-cohort-v1"
	const legacyFamilyJSON = `["GPT-5.6 Sol","GPT-5.6 Terra","GPT-5.6 Luna","GPT-5.5","DeepSeek V4 Flash"]`
	var raw string
	if err := tx.QueryRow(`SELECT config_json FROM integration_settings WHERE id = 'ops_policy'`).Scan(&raw); err != nil {
		if err == sql.ErrNoRows {
			return nil
		}
		return fmt.Errorf("read CodexRadar policy for v82: %w", err)
	}
	var config map[string]any
	if err := json.Unmarshal([]byte(raw), &config); err != nil {
		return fmt.Errorf("decode CodexRadar policy for v82: %w", err)
	}
	currentURL, _ := config["radarUrl"].(string)
	if currentURL != "https://codexradar.com/api/intelligence-efficiency-metrics" &&
		currentURL != "https://codex-radar.roixw.com/api/model-ratings?history=14" {
		return nil
	}
	config["radarUrl"] = radarURL
	if family, ok := config["radarFamilyOrder"].([]any); !ok {
		config["radarFamilyOrder"] = []string{"GPT-6 Astra", "GPT-5.6 Sol", "GPT-5.6 Terra", "GPT-5.6 Luna", "GPT-5.5", "DeepSeek V4 Flash"}
	} else if encoded, err := json.Marshal(family); err == nil && string(encoded) == legacyFamilyJSON {
		config["radarFamilyOrder"] = []string{"GPT-6 Astra", "GPT-5.6 Sol", "GPT-5.6 Terra", "GPT-5.6 Luna", "GPT-5.5", "DeepSeek V4 Flash"}
	}
	updated, err := json.Marshal(config)
	if err != nil {
		return fmt.Errorf("encode CodexRadar policy for v82: %w", err)
	}
	if _, err := tx.Exec(`UPDATE integration_settings SET config_json = ?, updated_at = ? WHERE id = 'ops_policy'`, string(updated), now); err != nil {
		return fmt.Errorf("update CodexRadar source for v82: %w", err)
	}
	return nil
}

func migrateDoubaoParticipationV86(tx coreSchemaTx, now string) error {
	// v65/v67 converted the legacy Doubao profile and its seeded template to
	// addressed_only. When an operator has since explicitly enabled the
	// doubao-qq instance as social, restore the old fallback layers to the same
	// intent so unmatched legacy traffic does not become silently quiet.
	const socialInstance = `EXISTS (
		SELECT 1 FROM agent_instances
		WHERE id = 'doubao-qq' AND persona_id = 'doubao'
		  AND json_extract(overrides_json, '$.participationMode') = 'social'
	)`
	const legacyProfile = `persona_id = 'doubao'
		AND json_extract(profile_json, '$.participationMode') = 'addressed_only'
		AND json_extract(profile_json, '$.unaddressedMode') = 'off'
		AND COALESCE(json_extract(profile_json, '$.proactiveEnabled'), 0) = 1`
	if _, err := tx.Exec(`UPDATE persona_runtime_profiles
		SET profile_json = json_set(COALESCE(profile_json, '{}'),
			'$.participationMode', 'social',
			'$.participationStyle', 'social',
			'$.unaddressedMode', 'adaptive',
			'$.proactiveEnabled', json('true')),
			updated_at = ?
		WHERE `+legacyProfile+` AND `+socialInstance, now); err != nil {
		return fmt.Errorf("restore Doubao participation profile for v86: %w", err)
	}
	if _, err := tx.Exec(`UPDATE agent_policy_templates
		SET config_json = json_set(COALESCE(config_json, '{}'),
			'$.participationMode', 'social',
			'$.participationStyle', 'social',
			'$.unaddressedMode', 'adaptive',
			'$.proactiveEnabled', json('true')),
			updated_at = ?
		WHERE id = 'doubao-default'
		  AND name = '豆包默认策略'
		  AND description = '由旧角色运行档案迁移'
		  AND json_extract(config_json, '$.participationMode') = 'addressed_only'
		  AND `+socialInstance, now); err != nil {
		return fmt.Errorf("restore Doubao participation template for v86: %w", err)
	}
	return nil
}

func migrateDoubaoHumanizationV87(tx coreSchemaTx, now string) error {
	// The QQ instance was deliberately moved back to social participation in
	// v86, but the legacy profile still constrained replies to 30 characters
	// and carried a confirmation-heavy expression hint. Upgrade only that
	// recognizable social profile, its seeded template, and the matching QQ
	// instance override; operator-edited addressed-only records or records
	// without the legacy expression hint remain untouched.
	const expression = "像熟人说话，不像客服或答题机：先接住这句里最具体的一点，再按当下情绪自然回应。可以有偏好、犹豫、轻微吐槽或一句没说完的话，不必每次解释完整、追问或总结；不要固定“收到/好的/明白了/可以为你…”开场，也别把用户的话换词复述。轻松聊天通常一两句，需要时再展开；根据关系和话题换语气，不要把这些规则说出来。"
	legacyWhere := `persona_id = 'doubao'
		AND json_extract(profile_json, '$.participationMode') = 'social'
		AND json_extract(profile_json, '$.maxReplyChars') = 30
		AND (instr(profile_json, '年轻、清透、灵动') > 0
			OR instr(profile_json, '甜妹式撒娇') > 0
			OR instr(profile_json, '群里没被明确叫到') > 0)`
	if _, err := tx.Exec(`UPDATE persona_runtime_profiles
		SET profile_json = json_set(COALESCE(profile_json, '{}'),
			'$.maxReplyChars', 64,
			'$.maxReplySentences', 3,
			'$.expressionPrompt', ?),
			updated_at = ?
		WHERE `+legacyWhere, expression, now); err != nil {
		return fmt.Errorf("upgrade Doubao expression profile for v87: %w", err)
	}
	if _, err := tx.Exec(`UPDATE agent_policy_templates
		SET config_json = json_set(COALESCE(config_json, '{}'),
			'$.maxReplyChars', 64,
			'$.maxReplySentences', 3,
			'$.expressionPrompt', ?),
			updated_at = ?
		WHERE id = 'doubao-default'
		  AND json_extract(config_json, '$.participationMode') = 'social'
		  AND json_extract(config_json, '$.maxReplyChars') = 30
		  AND (instr(config_json, '年轻、清透、灵动') > 0
			OR instr(config_json, '甜妹式撒娇') > 0
			OR instr(config_json, '群里没被明确叫到') > 0)`, expression, now); err != nil {
		return fmt.Errorf("upgrade Doubao expression template for v87: %w", err)
	}
	if _, err := tx.Exec(`UPDATE agent_instances
		SET overrides_json = json_set(COALESCE(overrides_json, '{}'),
			'$.maxReplyChars', 64,
			'$.maxReplySentences', 3,
			'$.expressionPrompt', ?),
			updated_at = ?
		WHERE id = 'doubao-qq'
		  AND persona_id = 'doubao'
		  AND json_extract(overrides_json, '$.participationMode') = 'social'
		  AND (instr(overrides_json, '年轻、清透、灵动') > 0
			OR instr(overrides_json, '甜妹式撒娇') > 0
			OR instr(overrides_json, '群里没被明确叫到') > 0)`, expression, now); err != nil {
		return fmt.Errorf("upgrade Doubao expression instance for v87: %w", err)
	}
	return nil
}

func migrateDoubaoPromptSofteningV88(tx coreSchemaTx, now string) error {
	// The role profile is only one prompt layer. Older installs also retain
	// rigid one/two-sentence wording in the global reply style and group policy,
	// which can override the softer persona expression prompt. Replace only the
	// recognizable seeded phrases; operator-written policy remains untouched.
	const legacyStyle = "普通聊天默认一句，必要时最多两句；先压缩表达，再按完整句组织，不硬截断、不留残句、不复读。"
	const softenedStyle = "普通闲聊可以简短，但根据情绪、话题和用户要求自然伸缩；不要把一句话、两句话或固定长度当成硬规则。先说清楚，再决定是否展开。"
	if _, err := tx.Exec(`UPDATE runtime_config
		SET reply_style = replace(reply_style, ?, ?), updated_at = ?
		WHERE id = 1 AND instr(reply_style, ?) > 0`, legacyStyle, softenedStyle, now, legacyStyle); err != nil {
		return fmt.Errorf("soften global Doubao reply style for v88: %w", err)
	}
	const legacyGroupPrompt = "这是自然群聊，不是客服答复。默认一句，必要时最多两句；说完整，不复述、不总结、不列点。"
	const softenedGroupPrompt = "这是自然群聊，不是客服答复。先回应当前具体内容；一句能说清就短说，需要承接情绪、解释或多项细节时自然展开。不要复述、总结或列点，也不要把固定句数当硬规则。"
	if _, err := tx.Exec(`UPDATE integration_settings
		SET config_json = json_set(COALESCE(config_json, '{}'), '$.replyExtraPrompt', ?), updated_at = ?
		WHERE id = 'group_chat_policy'
		  AND json_extract(config_json, '$.replyExtraPrompt') = ?`, softenedGroupPrompt, now, legacyGroupPrompt); err != nil {
		return fmt.Errorf("soften Doubao group reply prompt for v88: %w", err)
	}
	return nil
}

func migrateDoubaoPromptSofteningV89(tx coreSchemaTx, now string) error {
	// Some installs already passed the earlier prompt migrations but still have
	// the older approximate 8-35/45 character guidance and the compact group
	// reply hint. Remove those exact seeded phrases without touching custom text.
	const legacyStyle = "普通聊天默认一句，通常八到三十五个汉字；确实需要补充时最多两句，总字数尽量不超过四十五个汉字。"
	const softenedStyle = "普通闲聊可以简短，但按当前情绪、话题和用户要求自然伸缩；需要承接或解释时完整说清，不把固定字数和句数当硬规则。"
	if _, err := tx.Exec(`UPDATE runtime_config
		SET reply_style = replace(reply_style, ?, ?), updated_at = ?
		WHERE id = 1 AND instr(reply_style, ?) > 0`, legacyStyle, softenedStyle, now, legacyStyle); err != nil {
		return fmt.Errorf("soften approximate global reply style for v89: %w", err)
	}
	const legacyGroupPrompt = "顺着当前群聊自然接话。完整优先，闲聊可以短；别复述，也别为了显得能干而展开。"
	const softenedGroupPrompt = "顺着当前群聊自然接话：先回应具体内容，闲聊可以短，需要承接情绪或解释时自然展开；别复述，也不要为了显得能干强行扩展。"
	if _, err := tx.Exec(`UPDATE integration_settings
		SET config_json = json_set(COALESCE(config_json, '{}'), '$.replyExtraPrompt', ?), updated_at = ?
		WHERE id = 'group_chat_policy'
		  AND json_extract(config_json, '$.replyExtraPrompt') = ?`, softenedGroupPrompt, now, legacyGroupPrompt); err != nil {
		return fmt.Errorf("soften compact group reply prompt for v89: %w", err)
	}
	return nil
}

func migrateLegacyPlatformRegistry(tx coreSchemaTx, now string) error {
	var raw string
	err := tx.QueryRow(`SELECT config_json FROM integration_settings WHERE id = 'astrbot_platforms'`).Scan(&raw)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	var registry struct {
		Instances []struct {
			ID                   string         `json:"id"`
			Type                 string         `json:"type"`
			DisplayName          string         `json:"displayName"`
			Enabled              bool           `json:"enabled"`
			CredentialConfigured bool           `json:"credentialConfigured"`
			Settings             map[string]any `json:"settings"`
			CredentialRefs       map[string]any `json:"credentialRefs"`
		} `json:"instances"`
	}
	if err = json.Unmarshal([]byte(raw), &registry); err != nil {
		return fmt.Errorf("decode legacy platform registry: %w", err)
	}
	for _, instance := range registry.Instances {
		instance.ID = strings.TrimSpace(instance.ID)
		instance.Type = strings.TrimSpace(instance.Type)
		if instance.ID == "" || instance.Type == "" || instance.ID == "qq_official" {
			continue
		}
		if instance.DisplayName == "" {
			instance.DisplayName = instance.ID
		}
		settings, err := json.Marshal(instance.Settings)
		if err != nil {
			return err
		}
		credentialRefs, err := json.Marshal(instance.CredentialRefs)
		if err != nil {
			return err
		}
		credentialJSON := strings.ReplaceAll(string(credentialRefs), "ASTRBOT_", "ERDAI_")
		if _, err = tx.Exec(`INSERT INTO platform_integrations (
			id, platform_type, display_name, enabled, credential_configured,
			settings_json, credential_refs_json, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, `+now+`, `+now+`)
		ON CONFLICT(id) DO NOTHING`,
			instance.ID, instance.Type, instance.DisplayName, instance.Enabled,
			instance.CredentialConfigured, string(settings), credentialJSON,
		); err != nil {
			return err
		}
	}
	_, err = tx.Exec(`DELETE FROM integration_settings WHERE id = 'astrbot_platforms'`)
	return err
}

func mergeCoreIntegrationDefaults(tx coreSchemaTx, id, defaultsJSON string, drop []string) error {
	var currentJSON string
	err := tx.QueryRow("SELECT config_json FROM integration_settings WHERE id = ?", id).Scan(&currentJSON)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	defaults := map[string]any{}
	current := map[string]any{}
	if json.Unmarshal([]byte(defaultsJSON), &defaults) != nil {
		return fmt.Errorf("invalid built-in integration defaults for %s", id)
	}
	if err == nil {
		_ = json.Unmarshal([]byte(currentJSON), &current)
	}
	for _, field := range drop {
		delete(current, field)
	}
	for key, value := range current {
		defaults[key] = value
	}
	encoded, err := json.Marshal(defaults)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO integration_settings (id, config_json, updated_at)
		VALUES (?, ?, strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
		ON CONFLICT(id) DO UPDATE SET config_json = excluded.config_json`, id, string(encoded))
	return err
}

func migrateCompanionEndpointReferences(tx coreSchemaTx) error {
	var raw string
	if err := tx.QueryRow("SELECT config_json FROM integration_settings WHERE id = 'companion_policy'").Scan(&raw); err != nil {
		return err
	}
	policy := map[string]any{}
	if err := json.Unmarshal([]byte(raw), &policy); err != nil {
		return err
	}
	for _, field := range []string{"chatModel", "taskModel"} {
		value, _ := policy[field].(string)
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		var endpointID string
		err := tx.QueryRow(`SELECT id FROM model_endpoints
			WHERE enabled = 1 AND (id = ? OR model = ?)
			ORDER BY CASE WHEN id = ? THEN 0 ELSE 1 END, priority DESC LIMIT 1`, value, value, value).Scan(&endpointID)
		if err == nil {
			policy[field] = endpointID
		} else if err != sql.ErrNoRows {
			return err
		}
	}
	for _, field := range []string{"summaryProviderId", "summaryModel", "summaryTimeoutSeconds", "summaryMinIntervalSeconds"} {
		delete(policy, field)
	}
	encoded, err := json.Marshal(policy)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`UPDATE integration_settings SET config_json = ?,
		updated_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now') WHERE id = 'companion_policy'`, string(encoded))
	return err
}

func migrateIntegrationEndpointReferences(tx coreSchemaTx, integrationID string, fields ...string) error {
	var raw string
	if err := tx.QueryRow("SELECT config_json FROM integration_settings WHERE id = ?", integrationID).Scan(&raw); err != nil {
		return err
	}
	config := map[string]any{}
	if err := json.Unmarshal([]byte(raw), &config); err != nil {
		return err
	}
	for _, field := range fields {
		value, _ := config[field].(string)
		value = strings.TrimSpace(value)
		if value == "ohlaoo-gpt-5-4-mini" {
			value = "ohlaoo-gpt-5.4-mini"
		}
		if value == "" {
			continue
		}
		var endpointID string
		err := tx.QueryRow(`SELECT id FROM model_endpoints WHERE enabled = 1 AND (id = ? OR model = ?)
			ORDER BY CASE WHEN id = ? THEN 0 ELSE 1 END, priority DESC LIMIT 1`, value, value, value).Scan(&endpointID)
		if err == nil {
			config[field] = endpointID
		} else if err != sql.ErrNoRows {
			return err
		}
	}
	encoded, err := json.Marshal(config)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`UPDATE integration_settings SET config_json = ?,
		updated_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now') WHERE id = ?`, string(encoded), integrationID)
	return err
}

func migrateExecutionReceiptsV90(tx coreSchemaTx) error {
	var createSQL string
	if err := tx.QueryRow(`SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'execution_receipts'`).Scan(&createSQL); err != nil {
		if err == sql.ErrNoRows {
			return nil
		}
		return err
	}
	if strings.Contains(createSQL, "'decision_card'") {
		return nil
	}
	if _, err := tx.Exec(`DROP INDEX IF EXISTS idx_execution_receipts_session_created`); err != nil {
		return err
	}
	if _, err := tx.Exec(`DROP INDEX IF EXISTS idx_execution_receipts_work_created`); err != nil {
		return err
	}
	if _, err := tx.Exec(`DROP INDEX IF EXISTS idx_execution_receipts_created`); err != nil {
		return err
	}
	if _, err := tx.Exec(`ALTER TABLE execution_receipts RENAME TO execution_receipts_v89`); err != nil {
		return err
	}
	if _, err := tx.Exec(`
		CREATE TABLE execution_receipts (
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
		)`); err != nil {
		return err
	}
	if _, err := tx.Exec(`
		INSERT INTO execution_receipts (
			id, workspace_id, session_id, work_id, run_id, source, event_id, seq, kind, state,
			action_version, expires_at, payload_json, decided_by, decided_at, created_at, updated_at
		)
		SELECT
			id, workspace_id, session_id, work_id, run_id, source, event_id, seq, kind, state,
			action_version, expires_at, payload_json, decided_by, decided_at, created_at, updated_at
		FROM execution_receipts_v89`); err != nil {
		return err
	}
	_, err := tx.Exec(`DROP TABLE execution_receipts_v89`)
	return err
}
