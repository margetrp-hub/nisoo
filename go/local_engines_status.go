package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"
)

type singleFlightCall[T any] struct {
	done chan struct{}
	val  T
	err  error
}

type singleFlight[T any] struct {
	mu    sync.Mutex
	calls map[string]*singleFlightCall[T]
}

func (g *singleFlight[T]) Do(key string, fn func() (T, error)) (T, error) {
	g.mu.Lock()
	if g.calls == nil {
		g.calls = make(map[string]*singleFlightCall[T])
	}
	if c, ok := g.calls[key]; ok {
		g.mu.Unlock()
		<-c.done
		return c.val, c.err
	}
	c := &singleFlightCall[T]{done: make(chan struct{})}
	g.calls[key] = c
	g.mu.Unlock()

	defer func() {
		g.mu.Lock()
		delete(g.calls, key)
		g.mu.Unlock()
		close(c.done)
	}()
	c.val, c.err = fn()
	return c.val, c.err
}

const localEnginesProbeCacheTTL = 10 * time.Second

type localEnginesCacheKey struct {
	patchBase      string
	mediaCheckBase string
	embedBase      string
	embedModel     string
	embedCredRef   string
	semanticHash   [32]byte
	hasSemanticKey bool
}

type localEnginesSnapshot struct {
	checkedAt  string
	engines    []localEngineProbeResult
	configured int
	healthy    int
	expiresAt  time.Time
}

var (
	localEnginesCacheMu sync.RWMutex
	localEnginesCache   = make(map[localEnginesCacheKey]localEnginesSnapshot)
	localEnginesFlight  singleFlight[localEnginesSnapshot]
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
		MaxIdleConns:        16,
		MaxIdleConnsPerHost: 8,
		IdleConnTimeout:     60 * time.Second,
	},
}

func isLocalEngineProbeHost(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u == nil {
		return false
	}
	host := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(u.Hostname())), ".")
	if host == "" {
		return false
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") ||
		strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return true
	}
	if addr, parseErr := netip.ParseAddr(host); parseErr == nil {
		addr = addr.Unmap()
		return addr.IsLoopback() || addr.IsPrivate()
	}
	return false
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

func (a *AgentRuntime) resolveLocalEmbeddingEndpoint() (string, string, string) {
	if a == nil || a.configStore == nil {
		return "", "", ""
	}
	rdb := a.configStore.readOrPrimaryDB()
	if rdb == nil {
		return "", "", ""
	}
	rows, err := rdb.Query(`
		SELECT c.id, c.api_base, COALESCE(m.model, ''), COALESCE(c.credential_ref, '')
		FROM provider_connections c
		LEFT JOIN model_endpoint_connections b ON b.connection_id = c.id
		LEFT JOIN model_endpoints m ON m.id = b.endpoint_id AND m.enabled = 1
		WHERE c.enabled = 1
		  AND (c.credential_ref = 'ERDAI_LOCAL_SEMANTIC_KEY' OR lower(c.provider) LIKE '%local%' OR lower(c.id) LIKE '%embed%' OR lower(c.api_base) LIKE '%embedding%')
		ORDER BY CASE WHEN lower(COALESCE(m.capabilities_json, '')) LIKE '%embedding%' THEN 0 ELSE 1 END, c.id
		LIMIT 4
	`)
	if err != nil {
		return "", "", ""
	}
	defer rows.Close()
	for rows.Next() {
		var id, apiBase, modelName, credRef string
		if scanErr := rows.Scan(&id, &apiBase, &modelName, &credRef); scanErr != nil {
			continue
		}
		if strings.TrimSpace(apiBase) != "" {
			return strings.TrimRight(strings.TrimSpace(apiBase), "/"), strings.TrimSpace(modelName), strings.TrimSpace(credRef)
		}
	}
	return "", "", ""
}

func (a *AgentRuntime) handleSystemLocalEngines(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodGet {
		return mgmtMethodNotAllowed()
	}

	semanticKey := patchSidecarKey()
	patchBase := patchSidecarBaseURL()

	mediaCheckBase := ""
	a.systemEnvMu.RLock()
	mediaCheckBase = strings.TrimRight(strings.TrimSpace(a.systemEnv.MediaCheckURL), "/")
	a.systemEnvMu.RUnlock()
	if mediaCheckBase == "" {
		mediaCheckBase = strings.TrimRight(nisooEnv("MEDIA_CHECK_URL"), "/")
	}

	embedBase, embedModel, embedCredRef := a.resolveLocalEmbeddingEndpoint()

	cacheKey := localEnginesCacheKey{
		patchBase:      patchBase,
		mediaCheckBase: mediaCheckBase,
		embedBase:      embedBase,
		embedModel:     embedModel,
		embedCredRef:   embedCredRef,
		hasSemanticKey: semanticKey != "",
	}
	if semanticKey != "" {
		cacheKey.semanticHash = sha256.Sum256([]byte(semanticKey))
	}

	refreshParam := strings.TrimSpace(r.URL.Query().Get("refresh"))
	bypassCache := refreshParam == "1" || strings.EqualFold(refreshParam, "true")
	now := time.Now()
	if !bypassCache {
		localEnginesCacheMu.RLock()
		cached, ok := localEnginesCache[cacheKey]
		localEnginesCacheMu.RUnlock()
		if ok && now.Before(cached.expiresAt) {
			enginesCopy := make([]localEngineProbeResult, len(cached.engines))
			copy(enginesCopy, cached.engines)
			mgmtWriteData(w, http.StatusOK, map[string]any{
				"checkedAt": cached.checkedAt,
				"engines":   enginesCopy,
				"summary": map[string]any{
					"total":      len(enginesCopy),
					"configured": cached.configured,
					"healthy":    cached.healthy,
				},
			})
			return nil
		}
	}

	flightKey := patchBase + "\x00" + mediaCheckBase + "\x00" + embedBase + "\x00" + embedModel + "\x00" + embedCredRef + "\x00" + string(cacheKey.semanticHash[:])
	snapshot, _ := localEnginesFlight.Do(flightKey, func() (localEnginesSnapshot, error) {
		parentCtx := context.Background()
		if a != nil && a.lifecycle != nil {
			parentCtx = a.lifecycle
		}
		probeCtx, cancel := context.WithTimeout(parentCtx, 1500*time.Millisecond)
		defer cancel()

		embedBearer := ""
		if embedCredRef == "ERDAI_LOCAL_SEMANTIC_KEY" || isLocalEngineProbeHost(embedBase) {
			embedBearer = semanticKey
		}

		results := make([]localEngineProbeResult, 3)
		var wg sync.WaitGroup

		// 1. Patch Sidecar / Unified Nisoo-Sense (4-in-1 embed + router + guard + reranker)
		wg.Add(1)
		go func() {
			defer wg.Done()
			item := localEngineProbeResult{
				ID:         "patch-sidecar",
				Name:       "Nisoo-Sense 语义增强引擎",
				Role:       "意图路由 / 拟人守卫 / 记忆重排 / 专属向量",
				Configured: patchBase != "" && semanticKey != "",
				Endpoint:   sanitizeProbeHost(patchBase),
				Status:     "unconfigured",
			}
			if patchBase == "" {
				item.Message = "轻量免部署模式：当前无需本地边车，填 API Key 即可直接对话、记事与免费语音（可选进阶接入 Nisoo-Sense）"
				results[0] = item
				return
			}
			if semanticKey == "" {
				item.Message = "未配置语义访问密钥，已自动回退轻量免部署模式"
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
					item.Message = "已配置语义凭据，尚未绑定独立向量连接（如已启用四合一 Nisoo-Sense 可直接复用）"
				} else {
					item.Message = "已启用内建纯 Go 混合检索（免部署，无需额外向量服务）"
				}
				results[1] = item
				return
			}
			probeURL := embedBase + "/healthz"
			if strings.HasSuffix(embedBase, "/v1") {
				probeURL = strings.TrimSuffix(embedBase, "/v1") + "/healthz"
			}
			code, body, latency, err := probeLocalHTTPJSON(probeCtx, probeURL, embedBearer)
			if err != nil || code >= 400 {
				modelsURL := embedBase + "/models"
				if !strings.HasSuffix(embedBase, "/v1") {
					modelsURL = embedBase + "/v1/models"
				}
				code2, body2, latency2, err2 := probeLocalHTTPJSON(probeCtx, modelsURL, embedBearer)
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
				for k, v := range payload {
					if k == "model" || k == "model_name" || k == "dim" || k == "device" || k == "ok" {
						item.Details[k] = v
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
				item.Message = "可选视觉质检组件，未部署不影响正常生图与对话"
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

		snap := localEnginesSnapshot{
			checkedAt:  time.Now().UTC().Format(time.RFC3339),
			engines:    results,
			configured: configuredCount,
			healthy:    healthyCount,
			expiresAt:  time.Now().Add(localEnginesProbeCacheTTL),
		}
		localEnginesCacheMu.Lock()
		if len(localEnginesCache) >= 16 {
			nowClear := time.Now()
			for k, v := range localEnginesCache {
				if nowClear.After(v.expiresAt) {
					delete(localEnginesCache, k)
				}
			}
			if len(localEnginesCache) >= 16 {
				localEnginesCache = make(map[localEnginesCacheKey]localEnginesSnapshot)
			}
		}
		localEnginesCache[cacheKey] = snap
		localEnginesCacheMu.Unlock()
		return snap, nil
	})

	deploymentStyle := "lightweight_api_key"
	if snapshot.healthy > 0 {
		deploymentStyle = "enhanced_local_models"
	} else if snapshot.configured > 0 {
		deploymentStyle = "partial_local_models"
	}
	enginesCopy := make([]localEngineProbeResult, len(snapshot.engines))
	copy(enginesCopy, snapshot.engines)
	mgmtWriteData(w, http.StatusOK, map[string]any{
		"checkedAt":       snapshot.checkedAt,
		"deploymentStyle": deploymentStyle,
		"engines":         enginesCopy,
		"summary": map[string]any{
			"total":      len(enginesCopy),
			"configured": snapshot.configured,
			"healthy":    snapshot.healthy,
		},
	})
	return nil
}

// handleSystemNisooModelsProbe safely probes optional local Nisoo-Sense (:8092) and
// local Ollama (:11434) strictly on loopback when an advanced user opts in.
func (a *AgentRuntime) handleSystemNisooModelsProbe(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodGet {
		return mgmtMethodNotAllowed()
	}
	parentCtx := context.Background()
	if a != nil && a.lifecycle != nil {
		parentCtx = a.lifecycle
	}
	probeCtx, cancel := context.WithTimeout(parentCtx, 1200*time.Millisecond)
	defer cancel()

	senseURL := patchSidecarBaseURL()
	if senseURL == "" {
		senseURL = "http://127.0.0.1:8092"
	}
	senseKey := patchSidecarKey()

	var (
		wg         sync.WaitGroup
		senseRes   map[string]any
		ollamaRes  map[string]any
	)

	wg.Add(2)
	go func() {
		defer wg.Done()
		code, body, latency, err := probeLocalHTTPJSON(probeCtx, senseURL+"/healthz", senseKey)
		if err != nil || code != http.StatusOK {
			senseRes = map[string]any{
				"detected":  false,
				"endpoint":  sanitizeProbeHost(senseURL),
				"latencyMs": latency,
			}
			return
		}
		var payload map[string]any
		_ = json.Unmarshal(body, &payload)
		senseRes = map[string]any{
			"detected":  true,
			"endpoint":  sanitizeProbeHost(senseURL),
			"latencyMs": latency,
			"details":   payload,
		}
	}()

	go func() {
		defer wg.Done()
		const ollamaBase = "http://127.0.0.1:11434"
		code, body, latency, err := probeLocalHTTPJSON(probeCtx, ollamaBase+"/api/tags", "")
		if err != nil || code != http.StatusOK {
			ollamaRes = map[string]any{
				"detected":    false,
				"endpoint":    ollamaBase + "/v1",
				"latencyMs":   latency,
				"models":      []string{},
				"nisooModels": []string{},
			}
			return
		}
		var parsed struct {
			Models []struct {
				Name string `json:"name"`
			} `json:"models"`
		}
		_ = json.Unmarshal(body, &parsed)
		allNames := make([]string, 0, len(parsed.Models))
		nisooNames := make([]string, 0, 4)
		for _, m := range parsed.Models {
			n := strings.TrimSpace(m.Name)
			if n == "" {
				continue
			}
			allNames = append(allNames, n)
			lower := strings.ToLower(n)
			if strings.Contains(lower, "nisoo") || strings.Contains(lower, "erdai") {
				nisooNames = append(nisooNames, n)
			}
		}
		ollamaRes = map[string]any{
			"detected":    true,
			"endpoint":    ollamaBase + "/v1",
			"latencyMs":   latency,
			"models":      allNames,
			"nisooModels": nisooNames,
		}
	}()
	wg.Wait()

	mgmtWriteData(w, http.StatusOK, map[string]any{
		"checkedAt": time.Now().UTC().Format(time.RFC3339),
		"sense":     senseRes,
		"ollama":    ollamaRes,
	})
	return nil
}
