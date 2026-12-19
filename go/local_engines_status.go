package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

type localEngineProbeResult struct {
	ID         string         `json:"id"`
	Name       string         `json:"name"`
	Role       string         `json:"role"`
	Configured bool           `json:"configured"`
	Healthy    bool           `json:"healthy"`
	Status     string         `json:"status"`
	LatencyMs  int64          `json:"latencyMs,omitempty"`
	Endpoint   string         `json:"endpoint,omitempty"`
	Message    string         `json:"message,omitempty"`
	Details    map[string]any `json:"details,omitempty"`
}

var localEngineProbeClient = &http.Client{
	Timeout: 1200 * time.Millisecond,
	Transport: &http.Transport{
		DisableKeepAlives: true,
	},
}

func sanitizeProbeHost(rawURL string) string {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" {
		return "已配置"
	}
	return u.Scheme + "://" + u.Host
}

func probeLocalHTTPJSON(ctx context.Context, targetURL string, bearer string) (int, []byte, int64, error) {
	start := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return 0, nil, 0, err
	}
	if strings.TrimSpace(bearer) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(bearer))
	}
	resp, err := localEngineProbeClient.Do(req)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		return 0, nil, latency, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	return resp.StatusCode, body, latency, nil
}

func (a *AgentRuntime) resolveLocalEmbeddingEndpoint() (string, string) {
	if a == nil || a.configStore == nil {
		return "", ""
	}
	rdb := a.configStore.readOrPrimaryDB()
	if rdb == nil {
		return "", ""
	}
	rows, err := rdb.Query(`
		SELECT c.id, c.api_base, COALESCE(m.model, '')
		FROM provider_connections c
		LEFT JOIN model_endpoints m ON m.connection_id = c.id AND m.enabled = 1
		WHERE c.enabled = 1
		  AND (c.credential_ref = 'ERDAI_LOCAL_SEMANTIC_KEY' OR lower(c.provider) LIKE '%local%' OR lower(c.id) LIKE '%embed%' OR lower(c.api_base) LIKE '%embedding%')
		ORDER BY CASE WHEN lower(COALESCE(m.capabilities_json, '')) LIKE '%embedding%' THEN 0 ELSE 1 END, c.id
		LIMIT 4
	`)
	if err != nil {
		return "", ""
	}
	defer rows.Close()
	for rows.Next() {
		var id, apiBase, modelName string
		if scanErr := rows.Scan(&id, &apiBase, &modelName); scanErr != nil {
			continue
		}
		if strings.TrimSpace(apiBase) != "" {
			return strings.TrimRight(strings.TrimSpace(apiBase), "/"), strings.TrimSpace(modelName)
		}
	}
	return "", ""
}

func (a *AgentRuntime) handleSystemLocalEngines(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodGet {
		return mgmtMethodNotAllowed()
	}

	probeCtx, cancel := context.WithTimeout(r.Context(), 1500*time.Millisecond)
	defer cancel()

	semanticKey := strings.TrimSpace(os.Getenv("ERDAI_LOCAL_SEMANTIC_KEY"))
	patchBase := patchSidecarBaseURL()

	mediaCheckBase := ""
	a.systemEnvMu.RLock()
	mediaCheckBase = strings.TrimRight(strings.TrimSpace(a.systemEnv.MediaCheckURL), "/")
	a.systemEnvMu.RUnlock()
	if mediaCheckBase == "" {
		mediaCheckBase = strings.TrimRight(strings.TrimSpace(os.Getenv("ERDAI_MEDIA_CHECK_URL")), "/")
	}

	embedBase, embedModel := a.resolveLocalEmbeddingEndpoint()

	results := make([]localEngineProbeResult, 3)
	var wg sync.WaitGroup

	// 1. Patch Sidecar (4-head router + context-aware human guard + reranker)
	wg.Add(1)
	go func() {
		defer wg.Done()
		item := localEngineProbeResult{
			ID:         "patch-sidecar",
			Name:       "本地语义路由与护栏边车",
			Role:       "意图路由 / 拟人守卫 / 记忆重排",
			Configured: patchBase != "" && semanticKey != "",
			Endpoint:   sanitizeProbeHost(patchBase),
			Status:     "unconfigured",
		}
		if patchBase == "" {
			item.Message = "未配置 ERDAI_PATCH_SIDECAR_URL，当前仅使用主模型推理"
			results[0] = item
			return
		}
		if semanticKey == "" {
			item.Message = "未配置本地语义密钥，已停用路由与护栏增强"
			results[0] = item
			return
		}
		code, body, latency, err := probeLocalHTTPJSON(probeCtx, patchBase+"/healthz", semanticKey)
		item.LatencyMs = latency
		if err != nil {
			item.Status = "offline"
			item.Message = "探活失败：服务不可达或超时"
			results[0] = item
			return
		}
		var payload map[string]any
		_ = json.Unmarshal(body, &payload)
		if code == http.StatusOK && (payload == nil || payload["ok"] != false) {
			item.Healthy = true
			item.Status = "healthy"
			item.Message = "在线运行中"
			item.Details = payload
		} else {
			item.Status = "degraded"
			item.Message = "健康检查返回异常状态"
			item.Details = payload
		}
		results[0] = item
	}()

	// 2. Local Embedding Service (bge-base-erdai)
	wg.Add(1)
	go func() {
		defer wg.Done()
		item := localEngineProbeResult{
			ID:         "embedding",
			Name:       "本地向量检索引擎",
			Role:       "语义向量 Embedding / 记忆与知识召回",
			Configured: embedBase != "" || semanticKey != "",
			Endpoint:   sanitizeProbeHost(embedBase),
			Status:     "unconfigured",
			Details:    map[string]any{},
		}
		if embedModel != "" {
			item.Details["model"] = embedModel
		}
		if embedBase == "" {
			if semanticKey != "" {
				item.Status = "standby"
				item.Message = "已配置语义凭据，尚未绑定本地 Embedding 供应商连接"
			} else {
				item.Message = "未配置本地 Embedding 连接，检索将走关键词或远程模型"
			}
			results[1] = item
			return
		}
		probeURL := embedBase + "/healthz"
		if strings.HasSuffix(embedBase, "/v1") {
			probeURL = strings.TrimSuffix(embedBase, "/v1") + "/healthz"
		}
		code, body, latency, err := probeLocalHTTPJSON(probeCtx, probeURL, semanticKey)
		if err != nil || code >= 400 {
			modelsURL := embedBase + "/models"
			if !strings.HasSuffix(embedBase, "/v1") {
				modelsURL = embedBase + "/v1/models"
			}
			code2, body2, latency2, err2 := probeLocalHTTPJSON(probeCtx, modelsURL, semanticKey)
			if err2 == nil && code2 == http.StatusOK {
				code, body, latency, err = code2, body2, latency2, nil
			}
		}
		item.LatencyMs = latency
		if err != nil {
			item.Status = "offline"
			item.Message = "探活失败：本地向量服务不可达"
			results[1] = item
			return
		}
		var payload map[string]any
		_ = json.Unmarshal(body, &payload)
		if code == http.StatusOK {
			item.Healthy = true
			item.Status = "healthy"
			item.Message = "在线运行中"
			if payload != nil {
				for k, v := range payload {
					if k == "model" || k == "model_name" || k == "dim" || k == "device" || k == "ok" {
						item.Details[k] = v
					}
				}
			}
		} else {
			item.Status = "degraded"
			item.Message = "健康检查返回异常状态"
		}
		results[1] = item
	}()

	// 3. Media Check Sidecar (image consistency & quality check)
	wg.Add(1)
	go func() {
		defer wg.Done()
		item := localEngineProbeResult{
			ID:         "media-check",
			Name:       "视觉一致性质检边车",
			Role:       "出图人脸/画风防跑偏质检",
			Configured: mediaCheckBase != "",
			Endpoint:   sanitizeProbeHost(mediaCheckBase),
			Status:     "unconfigured",
		}
		if mediaCheckBase == "" {
			item.Message = "未配置 ERDAI_MEDIA_CHECK_URL（可选加速组件）"
			results[2] = item
			return
		}
		code, body, latency, err := probeLocalHTTPJSON(probeCtx, mediaCheckBase+"/healthz", semanticKey)
		if err != nil || code >= 400 {
			code2, body2, latency2, err2 := probeLocalHTTPJSON(probeCtx, mediaCheckBase+"/health", semanticKey)
			if err2 == nil && code2 == http.StatusOK {
				code, body, latency, err = code2, body2, latency2, nil
			}
		}
		item.LatencyMs = latency
		if err != nil {
			item.Status = "offline"
			item.Message = "探活失败：质检服务不可达"
			results[2] = item
			return
		}
		var payload map[string]any
		_ = json.Unmarshal(body, &payload)
		if code == http.StatusOK {
			item.Healthy = true
			item.Status = "healthy"
			item.Message = "在线运行中"
			item.Details = payload
		} else {
			item.Status = "degraded"
			item.Message = "健康检查返回异常状态"
		}
		results[2] = item
	}()

	wg.Wait()

	configuredCount := 0
	healthyCount := 0
	for _, item := range results {
		if item.Configured {
			configuredCount++
		}
		if item.Healthy {
			healthyCount++
		}
	}

	mgmtWriteData(w, http.StatusOK, map[string]any{
		"checkedAt": time.Now().UTC().Format(time.RFC3339),
		"engines":   results,
		"summary": map[string]any{
			"total":      len(results),
			"configured": configuredCount,
			"healthy":    healthyCount,
		},
	})
	return nil
}
