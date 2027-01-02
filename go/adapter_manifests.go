package main

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"time"
)

const (
	adapterManifestsPath         = "/api/v1/adapters/manifests"
	adapterManifestsValidatePath = "/api/v1/adapters/manifests/validate"
)

type declarativeAdapterManifest struct {
	ID                   string   `json:"id"`
	DisplayName          string   `json:"displayName"`
	Kind                 string   `json:"kind"`     // cli | mcp | native_bot
	Category             string   `json:"category"` // assistant | tool
	Protocol             string   `json:"protocol"` // local_responses_cli | acp_stdio | streamable_http | stdio | meta_responses_api | muse_space_webhook
	Binary               string   `json:"binary,omitempty"`
	Args                 []string `json:"args,omitempty"`
	Capabilities         []string `json:"capabilities"`
	PermissionLevel      string   `json:"permissionLevel"` // read_only | confirm_write | local_scoped
	VersionRange         string   `json:"versionRange"`
	ReadOnly             bool     `json:"readOnly"`
	CloudComputerManaged bool     `json:"cloudComputerManaged"`
	InteractionMode      string   `json:"interactionMode,omitempty"` // full_session | single_turn | async_webhook | readonly_tool
	Custom               bool     `json:"custom,omitempty"`
}

var adapterIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,63}$`)
var safeBinaryPattern = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,64}$`)

func builtinAdapterManifests() []declarativeAdapterManifest {
	return []declarativeAdapterManifest{
		{
			ID:              "codex-cli",
			DisplayName:     "Codex 原生助手",
			Kind:            "cli",
			Category:        "assistant",
			Protocol:        "local_responses_cli",
			Binary:          "codex",
			Args:            []string{"app-server", "--listen", "stdio://"},
			Capabilities:    []string{"text_turn", "thread_resume", "work_context_preview"},
			PermissionLevel: "local_scoped",
			VersionRange:    ">=0.1.0",
			ReadOnly:        false,
		},
		{
			ID:              "dsh-cli",
			DisplayName:     "DSH 原生助手",
			Kind:            "cli",
			Category:        "assistant",
			Protocol:        "acp_stdio",
			Binary:          "dsh",
			Args:            []string{"--profile", "acp"},
			Capabilities:    []string{"text_turn", "thread_resume", "work_context_preview"},
			PermissionLevel: "local_scoped",
			VersionRange:    ">=0.2.0",
			ReadOnly:        false,
		},
		{
			ID:              "antigravity",
			DisplayName:     "Antigravity (agy acp)",
			Kind:            "cli",
			Category:        "assistant",
			Protocol:        "acp_stdio",
			Binary:          "agy",
			Args:            []string{"acp"},
			Capabilities:    []string{"text_turn", "thread_resume", "work_context_preview"},
			PermissionLevel: "local_scoped",
			VersionRange:    ">=0.1.0",
			ReadOnly:        false,
		},
		{
			ID:              "workbuddy",
			DisplayName:     "WorkBuddy Code (buddy --acp)",
			Kind:            "cli",
			Category:        "assistant",
			Protocol:        "acp_stdio",
			Binary:          "buddy",
			Args:            []string{"--acp"},
			Capabilities:    []string{"text_turn", "thread_resume", "work_context_preview"},
			PermissionLevel: "local_scoped",
			VersionRange:    ">=5.0.0",
			ReadOnly:        false,
		},
		{
			ID:              "claude",
			DisplayName:     "Claude Code (--acp)",
			Kind:            "cli",
			Category:        "assistant",
			Protocol:        "acp_stdio",
			Binary:          "claude",
			Args:            []string{"--acp"},
			Capabilities:    []string{"text_turn", "thread_resume", "work_context_preview"},
			PermissionLevel: "local_scoped",
			VersionRange:    ">=1.0.0",
			ReadOnly:        false,
		},
		{
			ID:              "gemini",
			DisplayName:     "Gemini CLI (--experimental-acp)",
			Kind:            "cli",
			Category:        "assistant",
			Protocol:        "acp_stdio",
			Binary:          "gemini",
			Args:            []string{"--experimental-acp"},
			Capabilities:    []string{"text_turn", "thread_resume", "work_context_preview"},
			PermissionLevel: "local_scoped",
			VersionRange:    ">=0.1.0",
			ReadOnly:        false,
		},
		{
			ID:              "opencode",
			DisplayName:     "OpenCode (opencode acp)",
			Kind:            "cli",
			Category:        "assistant",
			Protocol:        "acp_stdio",
			Binary:          "opencode",
			Args:            []string{"acp"},
			Capabilities:    []string{"text_turn", "thread_resume", "work_context_preview"},
			PermissionLevel: "local_scoped",
			VersionRange:    ">=0.1.0",
			ReadOnly:        false,
		},
		{
			ID:              "cursor",
			DisplayName:     "Cursor Agent (cursor-agent acp)",
			Kind:            "cli",
			Category:        "assistant",
			Protocol:        "acp_stdio",
			Binary:          "cursor-agent",
			Args:            []string{"acp"},
			Capabilities:    []string{"text_turn", "thread_resume", "work_context_preview"},
			PermissionLevel: "local_scoped",
			VersionRange:    ">=0.1.0",
			ReadOnly:        false,
		},
		{
			ID:              "grok",
			DisplayName:     "Grok Build (grok acp)",
			Kind:            "cli",
			Category:        "assistant",
			Protocol:        "acp_stdio",
			Binary:          "grok",
			Args:            []string{"acp"},
			Capabilities:    []string{"text_turn", "thread_resume", "work_context_preview"},
			PermissionLevel: "local_scoped",
			VersionRange:    ">=0.1.0",
			ReadOnly:        false,
		},
		{
			ID:              "codync",
			DisplayName:     "Codync Host (codync-host 桥接)",
			Kind:            "cli",
			Category:        "assistant",
			Protocol:        "codync_cli",
			Binary:          "codync-host",
			Args:            []string{"send", "--wait", "--json"},
			Capabilities:    []string{"text_turn", "multi_bot", "worktree_threads"},
			PermissionLevel: "local_scoped",
			VersionRange:    ">=0.1.0",
			ReadOnly:        false,
		},
		{
			ID:                   "muse",
			DisplayName:          "Meta Muse 原生 Bot",
			Kind:                 "native_bot",
			Category:             "assistant",
			Protocol:             "meta_responses_api",
			Capabilities:         []string{"text_turn", "thread_resume", "work_context_preview", "space_webhook_optional"},
			PermissionLevel:      "read_only",
			VersionRange:         ">=1.0.0",
			ReadOnly:             false,
			CloudComputerManaged: false,
			InteractionMode:      "full_session",
		},
		{
			ID:              "openai-docs-readonly",
			DisplayName:     "官方文档只读查询 (MCP)",
			Kind:            "mcp",
			Category:        "tool",
			Protocol:        "streamable_http",
			Capabilities:    []string{"docs_search", "docs_read"},
			PermissionLevel: "read_only",
			VersionRange:    ">=1.0.0",
			ReadOnly:        true,
			InteractionMode: "readonly_tool",
		},
	}
}

func validateAdapterManifest(m declarativeAdapterManifest) []string {
	var errs []string
	if !adapterIDPattern.MatchString(strings.TrimSpace(m.ID)) {
		errs = append(errs, "id 必须为 2-64 位小写字母、数字或 ._-")
	}
	name := strings.TrimSpace(m.DisplayName)
	if name == "" || len([]rune(name)) > 64 {
		errs = append(errs, "displayName 不能为空且不超过 64 字")
	}
	if sensitiveWorkText(name + " " + m.VersionRange) {
		errs = append(errs, "声明文件禁止包含任何明文凭据或密钥")
	}
	switch m.Kind {
	case "cli", "mcp", "native_bot":
	default:
		errs = append(errs, "kind 必须为 cli、mcp 或 native_bot")
	}
	if m.Kind == "native_bot" && m.CloudComputerManaged {
		errs = append(errs, "厂商原生 Bot 的云电脑不归 Nisoo 管理，cloudComputerManaged 必须为 false")
	}
	// MCP servers are tools and must never declare themselves as chat assistants (A33).
	if m.Kind == "mcp" && m.Category == "assistant" {
		errs = append(errs, "MCP 连接器仅允许归类为 tool，禁止混入对话助手列表")
	}
	switch m.Protocol {
	case "local_responses_cli", "acp_stdio", "codync_cli", "streamable_http", "stdio", "meta_responses_api", "muse_space_webhook":
	default:
		errs = append(errs, "protocol 必须为 local_responses_cli、acp_stdio、codync_cli、streamable_http、stdio、meta_responses_api 或 muse_space_webhook")
	}
	if m.Protocol == "acp_stdio" && strings.TrimSpace(m.Binary) != "" && !safeBinaryPattern.MatchString(strings.TrimSpace(m.Binary)) {
		errs = append(errs, "binary 仅允许安全程序名，禁止包含路径分隔符或 Shell 字符")
	}
	for _, arg := range m.Args {
		if strings.ContainsAny(arg, ";|&`$<>") || sensitiveWorkText(arg) {
			errs = append(errs, "args 包含非法字符或敏感文本")
		}
	}
	switch m.PermissionLevel {
	case "read_only", "confirm_write", "local_scoped":
	default:
		errs = append(errs, "permissionLevel 必须为 read_only、confirm_write 或 local_scoped")
	}
	if len(m.Capabilities) == 0 || len(m.Capabilities) > 24 {
		errs = append(errs, "capabilities 需声明 1-24 项具体能力")
	}
	for _, capName := range m.Capabilities {
		if strings.ContainsAny(capName, ";|&`$<>") || sensitiveWorkText(capName) {
			errs = append(errs, "capability 包含非法字符或敏感文本: "+capName)
		}
	}
	return errs
}

func (a *AgentRuntime) listCustomAdapterManifests(ctx context.Context) []declarativeAdapterManifest {
	if a.configStore == nil || a.configStore.db == nil {
		return nil
	}
	rows, err := a.configStore.db.QueryContext(ctx, `SELECT manifest_json FROM custom_adapter_manifests ORDER BY updated_at DESC, id`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []declarativeAdapterManifest
	for rows.Next() {
		var raw string
		if rows.Scan(&raw) != nil {
			continue
		}
		var m declarativeAdapterManifest
		if json.Unmarshal([]byte(raw), &m) == nil {
			m.Custom = true
			out = append(out, m)
		}
	}
	return out
}

func (a *AgentRuntime) lookupAdapterManifest(ctx context.Context, id string) (declarativeAdapterManifest, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, m := range a.listCustomAdapterManifests(ctx) {
		if strings.ToLower(m.ID) == id {
			return m, true
		}
	}
	for _, m := range builtinAdapterManifests() {
		if strings.ToLower(m.ID) == id || (id == "codex" && m.ID == "codex-cli") || (id == "dsh" && m.ID == "dsh-cli") {
			return m, true
		}
	}
	return declarativeAdapterManifest{}, false
}

func manifestHasCapability(m declarativeAdapterManifest, capability string) bool {
	for _, c := range m.Capabilities {
		if strings.EqualFold(strings.TrimSpace(c), capability) {
			return true
		}
	}
	return false
}

func (a *AgentRuntime) handleAdapterManifests(w http.ResponseWriter, r *http.Request, path string) error {
	w.Header().Set("Cache-Control", "no-store")
	if path == adapterManifestsPath {
		if r.Method == http.MethodGet {
			items := builtinAdapterManifests()
			items = append(items, a.listCustomAdapterManifests(r.Context())...)
			mgmtWriteData(w, http.StatusOK, map[string]any{"items": items})
			return nil
		}
		if r.Method == http.MethodPost {
			var m declarativeAdapterManifest
			if _, err := decodeCoreObject(r, coreFieldSet(
				"id", "displayName", "kind", "category", "protocol", "binary", "args",
				"capabilities", "permissionLevel", "versionRange", "readOnly",
				"cloudComputerManaged", "interactionMode",
			), "adapter manifest", &m); err != nil {
				return err
			}
			m.ID = strings.ToLower(strings.TrimSpace(m.ID))
			if errs := validateAdapterManifest(m); len(errs) > 0 {
				writeJSON(w, http.StatusBadRequest, map[string]any{
					"error": map[string]any{
						"code":    "invalid_adapter_manifest",
						"message": strings.Join(errs, "；"),
						"fields":  errs,
					},
				})
				return nil
			}
			m.Custom = true
			raw, _ := json.Marshal(m)
			now := time.Now().UTC().Format(time.RFC3339)
			if _, err := a.configStore.db.ExecContext(r.Context(), `
INSERT INTO custom_adapter_manifests(id, manifest_json, status, updated_at)
VALUES(?, ?, 'verified', ?)
ON CONFLICT(id) DO UPDATE SET manifest_json=excluded.manifest_json, status='verified', updated_at=excluded.updated_at`,
				m.ID, string(raw), now); err != nil {
				return err
			}
			if m.Protocol == "acp_stdio" {
				_, _ = a.configStore.db.ExecContext(r.Context(),
					`INSERT OR IGNORE INTO local_assistant_providers(agent,base,model,revision,updated_at) VALUES(?,'','',0,?)`,
					m.ID, now)
			}
			mgmtWriteData(w, http.StatusCreated, map[string]any{"registered": true, "manifest": m})
			return nil
		}
		return mgmtMethodNotAllowed()
	}
	if path == adapterManifestsValidatePath {
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		var m declarativeAdapterManifest
		if _, err := decodeCoreObject(r, coreFieldSet(
			"id", "displayName", "kind", "category", "protocol", "binary", "args",
			"capabilities", "permissionLevel", "versionRange", "readOnly",
			"cloudComputerManaged", "interactionMode",
		), "adapter manifest", &m); err != nil {
			return err
		}
		errs := validateAdapterManifest(m)
		if len(errs) > 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error": map[string]any{
					"code":    "invalid_adapter_manifest",
					"message": strings.Join(errs, "；"),
					"fields":  errs,
				},
			})
			return nil
		}
		mgmtWriteData(w, http.StatusOK, map[string]any{"valid": true, "manifest": m})
		return nil
	}
	return mgmtNotFound("route")
}
