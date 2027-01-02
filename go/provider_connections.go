package main

import (
	"database/sql"
	"errors"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"
)

type providerConnectionView struct {
	ID              string               `json:"id"`
	Provider        string               `json:"provider"`
	Protocol        string               `json:"protocol"`
	APIBase         string               `json:"apiBase"`
	CredentialRef   string               `json:"credentialRef"`
	PricingURL      string               `json:"pricingUrl"`
	CredentialReady bool                 `json:"credentialConfigured"`
	TimeoutSeconds  int                  `json:"timeoutSeconds"`
	Enabled         bool                 `json:"enabled"`
	Usage           providerUsageSummary `json:"usage"`
	CreatedAt       string               `json:"createdAt"`
	UpdatedAt       string               `json:"updatedAt"`
}

type providerConnectionPayload struct {
	Provider       *string `json:"provider"`
	Protocol       *string `json:"protocol"`
	APIBase        *string `json:"apiBase"`
	CredentialRef  *string `json:"credentialRef"`
	PricingURL     *string `json:"pricingUrl"`
	TimeoutSeconds *int    `json:"timeoutSeconds"`
	Enabled        *bool   `json:"enabled"`
}

func (s *coreConfigStore) listProviderConnections() ([]providerConnectionView, error) {
	rdb := s.readOrPrimaryDB()
	rows, err := rdb.Query(`SELECT id, provider, protocol, api_base, credential_ref, pricing_url,
		timeout_seconds, enabled, created_at, updated_at FROM provider_connections ORDER BY provider`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []providerConnectionView{}
	for rows.Next() {
		var value providerConnectionView
		var enabled int
		if err := rows.Scan(&value.ID, &value.Provider, &value.Protocol, &value.APIBase,
			&value.CredentialRef, &value.PricingURL, &value.TimeoutSeconds, &enabled, &value.CreatedAt, &value.UpdatedAt); err != nil {
			return nil, err
		}
		value.Enabled = enabled == 1
		value.CredentialReady = strings.TrimSpace(value.CredentialRef) != "" && strings.TrimSpace(getenv(value.CredentialRef)) != ""
		values = append(values, value)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	usageByConn, err := providerUsageByConnectionMap(s.db, rdb)
	if err != nil {
		return nil, err
	}
	for index := range values {
		if usage, ok := usageByConn[values[index].ID]; ok {
			values[index].Usage = usage
		} else {
			values[index].Usage = providerUsageSummary{Source: "runtime_observed"}
		}
	}
	return values, nil
}

func getenv(name string) string {
	if strings.TrimSpace(name) == "" {
		return ""
	}
	value, _ := os.LookupEnv(name)
	return strings.TrimSpace(value)
}

func (s *coreConfigStore) handleProviderConnections(w http.ResponseWriter, r *http.Request, path string) error {
	if path == "/api/v1/provider-connections" {
		if r.Method != http.MethodGet {
			return mgmtMethodNotAllowed()
		}
		values, err := s.listProviderConnections()
		if err == nil {
			mgmtWriteData(w, http.StatusOK, values)
		}
		return err
	}
	if !strings.HasPrefix(path, "/api/v1/provider-connections/") {
		return mgmtNotFound("provider connection")
	}
	rest := strings.TrimPrefix(path, "/api/v1/provider-connections/")
	if strings.HasSuffix(rest, "/test") || strings.HasSuffix(rest, "/pricing-sync") {
		return mgmtNotFound("provider connection action")
	}
	id, err := parseCorePathID(rest)
	if err != nil {
		return err
	}
	if r.Method == http.MethodDelete {
		result, err := s.db.Exec("DELETE FROM provider_connections WHERE id = ?", id)
		if err != nil {
			return err
		}
		changed, _ := result.RowsAffected()
		if changed == 0 {
			return mgmtNotFound("provider connection")
		}
		mgmtWriteData(w, http.StatusOK, map[string]any{"id": id, "deleted": true})
		return nil
	}
	if r.Method != http.MethodPut {
		return mgmtMethodNotAllowed()
	}
	var input providerConnectionPayload
	if _, err := decodeCoreObject(r, coreFieldSet("provider", "protocol", "apiBase", "credentialRef", "pricingUrl", "timeoutSeconds", "enabled"), "provider connection", &input); err != nil {
		return err
	}
	var current providerConnectionView
	var enabled int
	err = s.db.QueryRow(`SELECT id, provider, protocol, api_base, credential_ref, pricing_url, timeout_seconds,
		enabled, created_at, updated_at FROM provider_connections WHERE id = ?`, id).Scan(
		&current.ID, &current.Provider, &current.Protocol, &current.APIBase, &current.CredentialRef,
		&current.PricingURL, &current.TimeoutSeconds, &enabled, &current.CreatedAt, &current.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		current = providerConnectionView{ID: id, Protocol: "openai_chat_completion", TimeoutSeconds: 120, Enabled: true}
	} else if err != nil {
		return err
	} else {
		current.Enabled = enabled == 1
	}
	if input.Provider != nil {
		current.Provider = strings.TrimSpace(*input.Provider)
	}
	if input.Protocol != nil {
		current.Protocol = strings.TrimSpace(*input.Protocol)
	}
	if input.APIBase != nil {
		current.APIBase = strings.TrimRight(strings.TrimSpace(*input.APIBase), "/")
	}
	if input.CredentialRef != nil {
		current.CredentialRef = strings.TrimSpace(*input.CredentialRef)
	}
	if input.PricingURL != nil {
		current.PricingURL = strings.TrimSpace(*input.PricingURL)
	}
	if input.TimeoutSeconds != nil {
		current.TimeoutSeconds = *input.TimeoutSeconds
	}
	if input.Enabled != nil {
		current.Enabled = *input.Enabled
	}
	if current.Provider == "" || current.APIBase == "" || current.TimeoutSeconds < 1 || current.TimeoutSeconds > 600 {
		return coreInvalid("provider, apiBase and timeoutSeconds are required; timeout must be 1-600 seconds")
	}
	switch current.Protocol {
	case "openai_chat_completion", "google_gemini", "openai_chat_rerank", "openai_compatible", "openai_embeddings", "cohere_rerank", "xai_responses", providerProtocolMuseMedia, providerProtocolComfyUI:
	default:
		return coreInvalid("protocol is not supported")
	}
	if current.APIBase, err = secureServiceBase(current.APIBase); err != nil {
		return coreInvalid("apiBase must use HTTPS or an approved private HTTP host")
	}
	if current.CredentialRef != "" && !validRuntimeCredentialReference(current.CredentialRef) {
		return coreInvalid("credentialRef is invalid")
	}
	if current.PricingURL != "" {
		if current.PricingURL, err = secureServiceBase(current.PricingURL); err != nil {
			return coreInvalid("pricingUrl must use HTTPS or an approved private HTTP host")
		}
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = s.db.Exec(`INSERT INTO provider_connections
		(id, provider, protocol, api_base, credential_ref, pricing_url, timeout_seconds, enabled, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET provider=excluded.provider, protocol=excluded.protocol,
		api_base=excluded.api_base, credential_ref=excluded.credential_ref, pricing_url=excluded.pricing_url,
		timeout_seconds=excluded.timeout_seconds, enabled=excluded.enabled, updated_at=excluded.updated_at`,
		id, current.Provider, current.Protocol, current.APIBase, current.CredentialRef, current.PricingURL,
		current.TimeoutSeconds, boolInt(current.Enabled), coalesceTime(current.CreatedAt, now), now)
	if err != nil {
		return mgmtConstraintError(err, "provider connection already exists")
	}
	current.UpdatedAt = now
	current.CreatedAt = coalesceTime(current.CreatedAt, now)
	current.CredentialReady = getenv(current.CredentialRef) != ""
	mgmtWriteData(w, http.StatusOK, current)
	return nil
}

func (a *AgentRuntime) handleProviderConnectionTest(w http.ResponseWriter, r *http.Request, path string) error {
	if r.Method != http.MethodPost {
		return mgmtMethodNotAllowed()
	}
	rest := strings.TrimSuffix(strings.TrimPrefix(path, "/api/v1/provider-connections/"), "/test")
	id, err := parseCorePathID(rest)
	if err != nil {
		return err
	}
	var provider string
	if err = a.configStore.db.QueryRow("SELECT provider FROM provider_connections WHERE id = ? AND enabled = 1", id).Scan(&provider); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return mgmtNotFound("provider connection")
		}
		return err
	}
	var endpointID, model, executionKind, capabilities string
	if err = a.configStore.db.QueryRow(`SELECT endpoint.id, endpoint.model,
		endpoint.execution_kind, endpoint.capabilities_json
		FROM model_endpoint_connections binding
		JOIN model_endpoints endpoint ON endpoint.id = binding.endpoint_id
		WHERE binding.connection_id = ? AND endpoint.enabled = 1
		ORDER BY CASE WHEN endpoint.execution_kind = 'media' THEN 1 ELSE 0 END,
			endpoint.priority DESC, endpoint.id LIMIT 1`, id).
		Scan(&endpointID, &model, &executionKind, &capabilities); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return coreInvalid("provider connection has no enabled endpoint")
		}
		return err
	}
	_ = a.checkOneProviderDirect(r.Context(), endpointID, provider, model, executionKind, capabilities)
	var routingHealthy, checkedHealthy int
	var latency, failures int
	var message, checkedAt string
	if err = a.configStore.db.QueryRow(`SELECT healthy, latency_ms, consecutive_failures, status_message, checked_at
		FROM model_health WHERE endpoint_id = ?`, endpointID).Scan(&routingHealthy, &latency, &failures, &message, &checkedAt); err != nil {
		return err
	}
	if err = a.configStore.db.QueryRow(`SELECT healthy FROM model_health_samples
		WHERE endpoint_id = ? ORDER BY id DESC LIMIT 1`, endpointID).Scan(&checkedHealthy); err != nil {
		return err
	}
	mgmtWriteData(w, http.StatusOK, map[string]any{"endpointId": endpointID, "healthy": checkedHealthy == 1,
		"routingEligible": routingHealthy == 1, "latencyMs": latency, "consecutiveFailures": failures,
		"statusMessage": message, "checkedAt": checkedAt})
	return nil
}

func coalesceTime(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

// providerDriver describes the protocol contract, not a vendor account.
// Connections and model endpoints remain user-owned data in SQLite.
type providerDriver struct {
	ID             string   `json:"id"`
	Label          string   `json:"label"`
	Description    string   `json:"description"`
	Capabilities   []string `json:"capabilities"`
	ExecutionKinds []string `json:"executionKinds"`
	ProbePath      string   `json:"probePath"`
}

func providerDriverCatalog() []providerDriver {
	values := []providerDriver{
		{ID: "openai_chat_completion", Label: "OpenAI Chat Completions", Description: "兼容 /chat/completions 的文本、视觉和工具调用", Capabilities: []string{"chat", "vision", "tool_calling", "json_output"}, ExecutionKinds: []string{"llm", "tool"}, ProbePath: "/chat/completions"},
		{ID: "google_gemini", Label: "Google Gemini 原生接口", Description: "兼容 Gemini v1beta generateContent 的文本、视觉与工具调用", Capabilities: []string{"chat", "vision", "tool_calling", "json_output"}, ExecutionKinds: []string{"llm", "tool"}, ProbePath: "/models"},
		{ID: "xai_responses", Label: "xAI Responses", Description: "兼容 /responses，可挂 web_search 等原生工具", Capabilities: []string{"chat", "web_search", "tool_calling"}, ExecutionKinds: []string{"llm", "tool"}, ProbePath: "/models"},
		{ID: "openai_compatible", Label: "OpenAI Compatible", Description: "通用 OpenAI 风格网关，也可承载图像和视频端点", Capabilities: []string{"chat", "vision", "tool_calling", "image_generation", "video_generation"}, ExecutionKinds: []string{"llm", "tool", "media"}, ProbePath: "/models"},
		{ID: providerProtocolMuseMedia, Label: "Muse Image / Video", Description: "对接 muse2api / AI2Key / Meta Muse 兼容网关（支持 /v1/videos、多图参考 images[]、4–30s 与 16KB 导演提示词）", Capabilities: []string{"image_generation", "video_generation"}, ExecutionKinds: []string{"media"}, ProbePath: "/models"},
		{ID: providerProtocolComfyUI, Label: "ComfyUI 工作流 (本地 / 自托管)", Description: "对接本地或自托管 ComfyUI API（/prompt + /history + /view），支持导入自定义节点工作流与 LoRA 分场景路由", Capabilities: []string{"image_generation"}, ExecutionKinds: []string{"media"}, ProbePath: "/system_stats"},
		{ID: "openai_embeddings", Label: "OpenAI Embeddings", Description: "Embedding 向量服务", Capabilities: []string{"embedding"}, ExecutionKinds: []string{"tool"}, ProbePath: "/embeddings"},
		{ID: "openai_chat_rerank", Label: "OpenAI Chat Rerank", Description: "用聊天协议完成候选重排", Capabilities: []string{"rerank"}, ExecutionKinds: []string{"tool"}, ProbePath: "/chat/completions"},
		{ID: "cohere_rerank", Label: "Cohere Rerank", Description: "Cohere 风格 rerank 接口", Capabilities: []string{"rerank"}, ExecutionKinds: []string{"tool"}, ProbePath: "/rerank"},
	}
	sort.Slice(values, func(i, j int) bool { return values[i].ID < values[j].ID })
	return values
}

func (s *coreConfigStore) handleProviderDrivers(w http.ResponseWriter, r *http.Request, path string) error {
	if path != "/api/v1/provider-drivers" || r.Method != http.MethodGet {
		return mgmtMethodNotAllowed()
	}
	mgmtWriteData(w, http.StatusOK, providerDriverCatalog())
	return nil
}
