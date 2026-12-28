package main

// Low-friction onboarding （入住层） backend support + privacy status.
//
// Three ways in, no slot wall:
//   - local:   a brain on this machine (Ollama-style loopback endpoint)
//   - key:     one API key through the existing quick-setup credential path
//   - partner: reuse an already-registered partner endpoint for rooms
//
// GET  /api/v1/onboarding/status  real state, nothing invented
// POST /api/v1/onboarding/choose  {mode:"local"|"key"|"partner", …}
// GET  /api/v1/privacy/status     where her memory lives, in plain words
//
// Rooms created without a lead default to leadId="persona" (her / the
// local brain) — see handlePartnerChatCreate.

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

const (
	onboardingStatusPath = "/api/v1/onboarding/status"
	onboardingChoosePath = "/api/v1/onboarding/choose"
	privacyStatusPath    = "/api/v1/privacy/status"
)

// brainState is the real configured-model picture, split local vs remote.
type brainState struct {
	hasLocalBrain bool   // enabled chat endpoint on a loopback/local host, credential ready
	hasKey        bool   // enabled chat endpoint on a remote host with a ready credential, or a bootstrap key env
	localModel    string // model name of the local endpoint, when known
	remoteModel   string
}

// chatEndpointBrainState inspects enabled chat model endpoints joined to
// their provider connections — the same tables quick-setup writes.
func (a *AgentRuntime) chatEndpointBrainState() brainState {
	var state brainState
	if hasBootstrapModelCredentials() {
		state.hasKey = true
	}
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return state
	}
	rows, err := a.configStore.readOrPrimaryDB().Query(`
		SELECT e.model, e.execution_kind, e.adapter_ref,
		       COALESCE(c.api_base, pc.api_base, ''),
		       COALESCE(c.credential_ref, pc.credential_ref, '')
		FROM model_endpoints e
		LEFT JOIN model_endpoint_connections mec ON mec.endpoint_id = e.id
		LEFT JOIN provider_connections c ON c.id = mec.connection_id AND c.enabled = 1
		LEFT JOIN provider_connections pc ON pc.provider = e.provider AND pc.enabled = 1
		WHERE e.enabled = 1 AND e.capabilities_json LIKE '%chat%'
	`)
	if err != nil {
		return state
	}
	defer rows.Close()
	for rows.Next() {
		var model, execKind, adapterRef, apiBase, credRef string
		if err := rows.Scan(&model, &execKind, &adapterRef, &apiBase, &credRef); err != nil {
			continue
		}
		if !a.endpointCredentialReady(execKind, adapterRef, apiBase, credRef) {
			continue
		}
		if isLoopbackAPIBase(apiBase) || isLocalEngineProbeHost(apiBase) {
			state.hasLocalBrain = true
			if state.localModel == "" {
				state.localModel = model
			}
		} else if strings.TrimSpace(apiBase) != "" {
			state.hasKey = true
			if state.remoteModel == "" {
				state.remoteModel = model
			}
		}
	}
	return state
}

// localSemanticConfigured reports the local semantic engine wiring without
// probing it (status must stay fast and honest: configured ≠ healthy;
// GET /api/v1/system/local-engines does the live probe).
func (a *AgentRuntime) localSemanticConfigured() bool {
	if patchSidecarBaseURL() != "" && strings.TrimSpace(os.Getenv("ERDAI_LOCAL_SEMANTIC_KEY")) != "" {
		return true
	}
	embedBase, _, _ := a.resolveLocalEmbeddingEndpoint()
	return embedBase != ""
}

func (a *AgentRuntime) onboardingStatus() map[string]any {
	brain := a.chatEndpointBrainState()
	partners, registryErr := partnerLoadRegistry()
	hasPartners := registryErr == nil && len(partners) > 0
	partnerNames := []string{}
	for _, p := range partners {
		partnerNames = append(partnerNames, p.Name)
	}

	memoryCount := 0
	roomCount := 0
	if a.configStore != nil && a.configStore.db != nil {
		_ = a.configStore.readOrPrimaryDB().QueryRow(
			`SELECT count(*) FROM relationship_memories WHERE COALESCE(valid_until, '') = ''`).Scan(&memoryCount)
		if err := ensurePartnerChatSchema(a.configStore.db); err == nil {
			_ = a.configStore.readOrPrimaryDB().QueryRow(
				`SELECT count(*) FROM partner_chat_sessions WHERE kind = 'group'`).Scan(&roomCount)
		}
	}

	herReady := brain.hasLocalBrain || brain.hasKey
	readyToChat := herReady || hasPartners
	readyForRoom := hasPartners

	brainHint := "三选一：本地脑子（Ollama，不出本机）、一个 API Key、或复用已注册的伙伴端点"
	if herReady || hasPartners {
		brainHint = "已经能聊了，之后随时能换"
	}
	steps := []map[string]any{
		{
			"id": "brain", "title": "给她一个脑子", "done": readyToChat, "hint": brainHint,
			"modes": []string{"local", "key", "partner"},
		},
		{
			"id": "memory", "title": "把以前的记忆带过来", "done": memoryCount > 0,
			"hint": "导入 ChatGPT/Claude/Gemini 导出或粘贴文本，本地解析不上传（POST /api/v1/memory/import）",
		},
		{
			"id": "room", "title": "建第一个房间", "done": roomCount > 0,
			"hint": "房间默认她当主（leadId=persona），伙伴在里面干活汇报",
		},
	}

	status := map[string]any{
		"hasLocalBrain": brain.hasLocalBrain,
		"hasKey":        brain.hasKey,
		"hasPartners":   hasPartners,
		"partnerCount":  len(partners),
		"partnerNames":  partnerNames,
		"readyToChat":   readyToChat,
		"readyForRoom":  readyForRoom,
		"herModelReady": herReady,
		"localSemantic": a.localSemanticConfigured(),
		"memoryCount":   memoryCount,
		"roomCount":     roomCount,
		"defaultLeadId": "persona",
		"steps":         steps,
	}
	if brain.localModel != "" {
		status["localModel"] = brain.localModel
	}
	if brain.remoteModel != "" {
		status["remoteModel"] = brain.remoteModel
	}
	if registryErr != nil {
		status["partnerRegistryError"] = registryErr.Error()
	}
	if choice := a.onboardingChoice(); choice != nil {
		status["choice"] = choice
	}
	return status
}

func (a *AgentRuntime) handleOnboardingStatus(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		return mgmtMethodNotAllowed()
	}
	mgmtWriteData(w, http.StatusOK, a.onboardingStatus())
	return nil
}

type onboardingChooseRequest struct {
	Mode           string `json:"mode"` // local | key | partner
	ProviderPreset string `json:"providerPreset,omitempty"`
	APIBase        string `json:"apiBase,omitempty"`
	APIKey         string `json:"apiKey,omitempty"`
	Model          string `json:"model,omitempty"`
	PartnerID      string `json:"partnerId,omitempty"`
}

func (a *AgentRuntime) handleOnboardingChoose(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		return mgmtMethodNotAllowed()
	}
	if err := a.rejectPartnerCredential(r); err != nil {
		return err
	}
	var req onboardingChooseRequest
	if _, err := decodeCoreObject(r, coreFieldSet(
		"mode", "providerPreset", "apiBase", "apiKey", "model", "partnerId",
	), "onboarding choose", &req); err != nil {
		return err
	}

	result := map[string]any{"mode": req.Mode}
	switch req.Mode {
	case "local":
		// Local means local: a remote apiBase here would silently turn the
		// "never leaves this machine" path into an upload.
		if base := strings.TrimSpace(req.APIBase); base != "" &&
			!isLoopbackAPIBase(base) && !isLocalEngineProbeHost(base) {
			return coreInvalid("local 模式的 apiBase 必须是本机/局域网地址（远程请用 key 模式）")
		}
		applied, err := a.applyQuickModelSetup(quickSetupPayload{
			ProviderPreset: "ollama", APIBase: req.APIBase, Model: req.Model,
		}, true)
		if err != nil {
			return err
		}
		result["setup"] = applied
		result["note"] = "本地脑子已配置（Ollama 兼容端点）；若本机还没装/没拉模型，她暂时答不上来，装好即通"
	case "key":
		if strings.TrimSpace(req.APIKey) == "" {
			return coreInvalid("key 模式需要 apiKey（只存本机凭据文件，不回显）")
		}
		preset := strings.ToLower(strings.TrimSpace(req.ProviderPreset))
		if preset == "ollama" {
			return coreInvalid("ollama 是本地模式，请用 mode=local")
		}
		applied, err := a.applyQuickModelSetup(quickSetupPayload{
			ProviderPreset: req.ProviderPreset, APIBase: req.APIBase,
			APIKey: req.APIKey, Model: req.Model,
		}, true)
		if err != nil {
			return err
		}
		// applyQuickModelSetup never echoes the key (credentialRef only).
		result["setup"] = applied
		result["note"] = "Key 已存本机凭据机制，响应不回显"
	case "partner":
		partners, err := partnerLoadRegistry()
		if err != nil {
			return coreInvalid(err.Error())
		}
		if len(partners) == 0 {
			return coreInvalid("伙伴注册表为空：先设置 NISOO_PARTNERS_JSON/FILE 或 NISOO_BOT2API_BASE_URL")
		}
		partnerID := strings.TrimSpace(req.PartnerID)
		if partnerID == "" && len(partners) == 1 {
			partnerID = partners[0].ID
		}
		found := false
		for _, p := range partners {
			if p.ID == partnerID {
				found = true
				result["partnerId"] = p.ID
				result["partnerName"] = p.Name
			}
		}
		if !found {
			return coreInvalid("partnerId 不在伙伴注册表")
		}
		result["note"] = "复用已注册伙伴端点；建房间默认她当主，伙伴干活汇报"
	default:
		return coreInvalid("mode 需为 local、key 或 partner")
	}

	a.recordOnboardingChoice(req.Mode, strings.TrimSpace(req.PartnerID))
	result["status"] = a.onboardingStatus()
	mgmtWriteData(w, http.StatusOK, result)
	return nil
}

// recordOnboardingChoice persists only the mode (+partner id) — never a key.
func (a *AgentRuntime) recordOnboardingChoice(mode, partnerID string) {
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return
	}
	raw, _ := json.Marshal(map[string]any{
		"mode": mode, "partnerId": partnerID, "chosenAt": mgmtNow(),
	})
	_, _ = a.configStore.db.Exec(`
		INSERT INTO integration_settings (id, config_json, updated_at) VALUES ('onboarding_choice', ?, ?)
		ON CONFLICT(id) DO UPDATE SET config_json = excluded.config_json, updated_at = excluded.updated_at
	`, string(raw), mgmtNow())
}

func (a *AgentRuntime) onboardingChoice() map[string]any {
	if a == nil || a.configStore == nil {
		return nil
	}
	raw, err := a.configStore.integrationRaw("onboarding_choice")
	if err != nil || len(raw) == 0 {
		return nil
	}
	var choice map[string]any
	if json.Unmarshal(raw, &choice) != nil {
		return nil
	}
	return choice
}

// --- privacy status ----------------------------------------------------------

func (a *AgentRuntime) handlePrivacyStatus(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		return mgmtMethodNotAllowed()
	}
	dbPath := ""
	if a.configStore != nil {
		dbPath = strings.TrimSpace(a.configStore.dbPath)
	}
	dataDir := ""
	if dbPath != "" && dbPath != ":memory:" {
		dataDir = filepath.Dir(dbPath)
	}
	roomsDir := ""
	if dataDir != "" {
		roomsDir = filepath.Join(dataDir, "partner-rooms")
	} else {
		roomsDir = filepath.Join(os.TempDir(), "nisoo-data", "partner-rooms")
	}

	folders := []map[string]any{}
	if dataDir != "" {
		folders = append(folders, map[string]any{
			"path": dataDir, "purpose": "nisoo 数据目录（全部本地状态）", "upload": "never",
		})
	}
	if dbPath != "" {
		folders = append(folders, map[string]any{
			"path": dbPath, "purpose": "本地数据库：关系记忆（relationship_memories）、房间会话、成长账本都在这里", "upload": "never",
		})
	}
	folders = append(folders,
		map[string]any{"path": roomsDir, "purpose": "伙伴房间工作区（每房一个目录，任务产物落这里）", "upload": "never"},
		map[string]any{"path": managedCredentialPath(), "purpose": "本机凭据文件（Key 只存这里，不回显、不进日志）", "upload": "never"},
	)

	memoryCount := 0
	if a.configStore != nil && a.configStore.db != nil {
		_ = a.configStore.readOrPrimaryDB().QueryRow(
			`SELECT count(*) FROM relationship_memories WHERE COALESCE(valid_until, '') = ''`).Scan(&memoryCount)
	}

	mgmtWriteData(w, http.StatusOK, map[string]any{
		"localFolders": folders,
		"memoryLocal":  true,
		"memoryCount":  memoryCount,
		"rules": []string{
			"她的记忆只存在你这台机器的本地数据库里，不上传、不云同步。",
			"导入以前的对话（ChatGPT/Claude/Gemini/粘贴）只在本机解析提炼；只有本机回环的本地模型通道才可能参与提炼，远程模型永不参与导入。",
			"给伙伴派单/房间消息出站前会扫描凭据形态文本，命中就拒绝外发，只报类型不回显内容。",
			"伙伴只拿到这一单的简报或这个房间的上下文，拿不到她的全部记忆。",
			"API Key 只存本机凭据文件，接口响应不回显；伙伴的 Key 只从环境变量读，不落库。",
			"账本（GET /api/v1/partners/ledger）如实显示伙伴回报的用量；没有真实价格表时费用显示为未知，不编造。",
		},
	})
	return nil
}
