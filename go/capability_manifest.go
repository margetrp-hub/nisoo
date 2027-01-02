package main

import (
	"context"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"nisoo/runner"
)

const systemCapabilitiesPath = "/api/v1/system/capabilities"

type capabilityItem struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Category       string `json:"category"`       // cli | mcp | voice | local_engine | bridge | desktop_shell
	Location       string `json:"location"`       // local_core | paired_bridge | cloud_api | unavailable
	Status         string `json:"status"`         // ready | unconfigured | unauthorized | disconnected | unsupported | conflict_blocked
	Reason         string `json:"reason"`
	RecoveryAction string `json:"recoveryAction,omitempty"`
}

type runtimeCapabilityManifest struct {
	SchemaVersion  int              `json:"schemaVersion"`
	Revision       uint64           `json:"revision"`
	WorkspaceID    string           `json:"workspaceId"`
	DeploymentForm string           `json:"deploymentForm"` // desktop_local | android_offline | remote_control | docker_headless
	SafeMode       bool             `json:"safeMode"`
	CheckedAt      time.Time        `json:"checkedAt"`
	ExpiresAt      time.Time        `json:"expiresAt"`
	EnvConflicts   []string         `json:"envConflicts"`
	Items          []capabilityItem `json:"items"`
}

type capabilityManifestCacheEntry struct {
	manifest  runtimeCapabilityManifest
	localView bool
	expiresAt time.Time
}

var capabilityManifestSeq atomic.Uint64

func detectDeploymentForm(r *http.Request) string {
	clientHint := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("client")))
	if clientHint == "android_offline" {
		return "android_offline"
	}
	if isTruthyEnvFlag("ERDAI_HEADLESS_CLOUD") {
		return "docker_headless"
	}
	if isTruthyEnvFlag("ERDAI_DESKTOP_MODE") || isTruthyEnvFlag("ERDAI_LITE_MODE") {
		if !localAssistantRequest(r) {
			return "remote_control"
		}
		return "desktop_local"
	}
	if !localAssistantRequest(r) {
		return "remote_control"
	}
	return "docker_headless"
}

func (a *AgentRuntime) buildCapabilityManifest(ctx context.Context, r *http.Request, activeProbe bool) runtimeCapabilityManifest {
	now := time.Now().UTC()
	form := detectDeploymentForm(r)
	isLocal := localAssistantRequest(r)
	envDiag := collectNisooEnvDiagnostics()

	items := make([]capabilityItem, 0, 10)

	// 1. Native CLIs (Codex & DSH): non-executing discovery unless activeProbe=true.
	var fallbackDir string
	if a.configStore != nil && a.configStore.dbPath != "" && a.configStore.dbPath != ":memory:" && !strings.HasPrefix(a.configStore.dbPath, "file:") {
		fallbackDir, _ = filepath.Abs(filepath.Dir(a.configStore.dbPath))
	}
	if isLocal && form != "android_offline" {
		assistants := runner.Inspect(ctx, activeProbe, fallbackDir)
		for _, item := range assistants {
			cfg, _ := a.localProvider(r, item.ID)
			capStatus := "unconfigured"
			reason := "尚未在本机发现该 CLI"
			if item.Status == "initialized" || item.Status == "found" || item.Status == "ready" || item.Status == "detected" {
				if cfg != nil && item.Status != "detected" {
					capStatus = "ready"
					reason = "已配置本机连接并可用"
				} else if cfg != nil {
					capStatus = "ready"
					reason = "已检测到本机 CLI 并保存端口配置"
				} else {
					capStatus = "unconfigured"
					reason = "已检测到本机 CLI，需在设置中保存本机端口连接"
				}
			}
			items = append(items, capabilityItem{
				ID:             item.ID,
				Name:           strings.ToUpper(item.ID) + " 原生助手",
				Category:       "cli",
				Location:       "local_core",
				Status:         capStatus,
				Reason:         reason,
				RecoveryAction: "settings:tools",
			})
		}
	} else {
		for _, id := range []string{"codex", "dsh"} {
			status := "unsupported"
			reason := "当前形态不支持直接调用宿主机本机 CLI"
			location := "unavailable"
			if form == "remote_control" {
				status = "disconnected"
				reason = "需在桌面端配对 Bridge 或通过本机回环执行"
				location = "paired_bridge"
			}
			items = append(items, capabilityItem{
				ID:             id,
				Name:           strings.ToUpper(id) + " 原生助手",
				Category:       "cli",
				Location:       location,
				Status:         status,
				Reason:         reason,
				RecoveryAction: "settings:tools",
			})
		}
	}

	// 1b. Native Bot: Meta Muse (explicitly cloud_api, cloudComputerManaged=false).
	if a.configStore != nil {
		museCfg, _ := a.loadMuseNativeBotConfig(ctx)
		museStatus := "unconfigured"
		museReason := "Meta Muse 原生 Bot 未启用（厂商云电脑不由 Nisoo 接管）"
		if museCfg.Enabled {
			if museCfg.Mode == "responses_api" && !museCfg.CredentialReady {
				museStatus = "unauthorized"
				museReason = "已启用 Muse，但尚未配置凭据引用 " + museCfg.CredentialRef
			} else if museCfg.Mode == "space_webhook" && museCfg.SpaceWebhookURL == "" {
				museStatus = "unconfigured"
				museReason = "已启用 Muse Space 模式，需填写 Webhook 地址"
			} else {
				museStatus = "ready"
				museReason = "Meta Muse 连接已就绪（仅连接与回执，厂商云电脑由厂商自行管理）"
			}
		}
		items = append(items, capabilityItem{
			ID:             "muse",
			Name:           "Meta Muse 原生 Bot",
			Category:       "native_bot",
			Location:       "cloud_api",
			Status:         museStatus,
			Reason:         museReason,
			RecoveryAction: "settings:tools",
		})
	}

	// 2. Local MCP Host & External MCP summary.
	mcpStatus := "ready"
	mcpReason := "本机项目共享 MCP 端点 (/mcp) 已就绪"
	if a.safeMode {
		mcpStatus = "disconnected"
		mcpReason = "安全模式下已暂停外部 MCP 自动连接"
	}
	items = append(items, capabilityItem{
		ID:             "mcp_host",
		Name:           "共享工作空间 MCP Host",
		Category:       "mcp",
		Location:       "local_core",
		Status:         mcpStatus,
		Reason:         mcpReason,
		RecoveryAction: "materials:projects",
	})

	// 3. Voice STT & TTS & Memory Extraction Route.
	if a.configStore != nil {
		sttView, _, _ := a.voiceRoute(ctx, "stt", "")
		sttStatus, sttReason := "unconfigured", "未配置语音转写服务"
		if sttView.Ready {
			sttStatus, sttReason = "ready", "语音转写路由已就绪"
		}
		items = append(items, capabilityItem{
			ID:             "voice_stt",
			Name:           "语音转写 (STT)",
			Category:       "voice",
			Location:       "cloud_api",
			Status:         sttStatus,
			Reason:         sttReason,
			RecoveryAction: "settings:models",
		})

		ttsView, _, _ := a.voiceRoute(ctx, "tts", "")
		ttsStatus, ttsReason := "unconfigured", "未配置自定义朗读连接（可回退默认声线）"
		if ttsView.Ready {
			ttsStatus, ttsReason = "ready", "语音合成路由已就绪"
		}
		items = append(items, capabilityItem{
			ID:             "voice_tts",
			Name:           "语音朗读 (TTS)",
			Category:       "voice",
			Location:       "cloud_api",
			Status:         ttsStatus,
			Reason:         ttsReason,
			RecoveryAction: "settings:models",
		})

		memView, _, _ := a.slotModelRoute(ctx, "memory", "")
		memStatus, memReason := "ready", "记忆提炼将继承主对话模型"
		if memView.Source == "default" || memView.Source == "persona" {
			if memView.Ready {
				memReason = "已配置独立记忆提炼模型路由"
			} else {
				memStatus = "unconfigured"
				memReason = "已指定记忆模型槽位，但所选连接缺少可用凭据"
			}
		}
		items = append(items, capabilityItem{
			ID:             "memory_route",
			Name:           "记忆提炼模型槽位",
			Category:       "voice",
			Location:       "cloud_api",
			Status:         memStatus,
			Reason:         memReason,
			RecoveryAction: "settings:models",
		})
	}

	// 4. Local engines (Patch Sidecar & Local Embedding).
	semanticKeySet := nisooEnv("LOCAL_SEMANTIC_KEY") != ""
	patchStatus, patchReason := "unconfigured", "未配置本地语义补丁服务"
	if patchSidecarBaseURL() != "" && semanticKeySet {
		patchStatus, patchReason = "ready", "本地补丁引擎凭据已就绪"
	} else if patchSidecarBaseURL() != "" {
		patchStatus, patchReason = "unauthorized", "本地补丁引擎缺少认证密钥"
	}
	items = append(items, capabilityItem{
		ID:             "patch_sidecar",
		Name:           "本地 Patch Sidecar",
		Category:       "local_engine",
		Location:       "local_core",
		Status:         patchStatus,
		Reason:         patchReason,
		RecoveryAction: "settings:device",
	})

	embStatus, embReason := "unconfigured", "未启用本地向量检索，默认使用关键词/摘要检索"
	if semanticKeySet {
		embStatus, embReason = "ready", "本地向量检索服务已配置"
	}
	items = append(items, capabilityItem{
		ID:             "local_embedding",
		Name:           "本地语义索引",
		Category:       "local_engine",
		Location:       "local_core",
		Status:         embStatus,
		Reason:         embReason,
		RecoveryAction: "settings:device",
	})

	// 5. Desktop Shell / Pet Window capability (explicitly hidden on headless & Android offline).
	petStatus, petReason, petLoc := "unsupported", "当前运行形态不支持桌面悬浮窗与系统托盘", "unavailable"
	if form == "desktop_local" {
		petStatus, petReason, petLoc = "ready", "桌面窗口、系统托盘与双形态悬浮桌宠可用", "local_core"
	}
	items = append(items, capabilityItem{
		ID:             "desktop_pet_window",
		Name:           "桌面窗口与悬浮桌宠",
		Category:       "desktop_shell",
		Location:       petLoc,
		Status:         petStatus,
		Reason:         petReason,
		RecoveryAction: "settings:device",
	})

	if len(envDiag.SensitiveConflicts) > 0 {
		items = append(items, capabilityItem{
			ID:             "env_alias_guard",
			Name:           "环境变量迁移冲突检查",
			Category:       "local_engine",
			Location:       "local_core",
			Status:         "conflict_blocked",
			Reason:         "检测到 NISOO_* 与旧 ERDAI_* 敏感环境变量值不一致，受影响操作已暂停",
			RecoveryAction: "settings:device",
		})
	}

	return runtimeCapabilityManifest{
		SchemaVersion:  1,
		Revision:       capabilityManifestSeq.Add(1),
		WorkspaceID:    "default",
		DeploymentForm: form,
		SafeMode:       a.safeMode,
		CheckedAt:      now,
		ExpiresAt:      now.Add(30 * time.Second),
		EnvConflicts:   envDiag.SensitiveConflicts,
		Items:          items,
	}
}

func (a *AgentRuntime) handleSystemCapabilities(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		return mgmtMethodNotAllowed()
	}
	forceProbe := r.Method == http.MethodPost
	isLocal := localAssistantRequest(r)
	form := detectDeploymentForm(r)

	cacheKey := form + ":" + strconv.FormatBool(isLocal)
	if !forceProbe {
		a.capabilityCacheMu.RLock()
		cached := a.capabilityCacheMap[cacheKey]
		a.capabilityCacheMu.RUnlock()
		if cached != nil && time.Now().UTC().Before(cached.expiresAt) {
			mgmtWriteData(w, http.StatusOK, cached.manifest)
			return nil
		}
	}

	manifest := a.buildCapabilityManifest(r.Context(), r, forceProbe)
	a.capabilityCacheMu.Lock()
	if a.capabilityCacheMap == nil {
		a.capabilityCacheMap = map[string]*capabilityManifestCacheEntry{}
	}
	a.capabilityCacheMap[cacheKey] = &capabilityManifestCacheEntry{
		manifest:  manifest,
		localView: isLocal,
		expiresAt: manifest.ExpiresAt,
	}
	a.capabilityCacheMu.Unlock()
	mgmtWriteData(w, http.StatusOK, manifest)
	return nil
}
