package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const defaultOfficialMCPRegistryURL = "https://registry.modelcontextprotocol.io/v0.1/servers"

type mcpPresetTemplate struct {
	ID                 string   `json:"id"`
	Name               string   `json:"name"`
	Category           string   `json:"category"`
	Description        string   `json:"description"`
	DocsURL            string   `json:"docsUrl"`
	Transport          string   `json:"transport"`
	Endpoint           string   `json:"endpoint,omitempty"`
	Command            string   `json:"command,omitempty"`
	Args               []string `json:"args,omitempty"`
	ToolPrefix         string   `json:"toolPrefix"`
	SecretRef          string   `json:"secretRef,omitempty"`
	AllowedTools       []string `json:"allowedTools,omitempty"`
	AllowedAuthorities []string `json:"allowedAuthorities"`
	ApprovalMode       string   `json:"approvalMode"`
	TimeoutSeconds     int      `json:"timeoutSeconds"`
	RequiresConfig     bool     `json:"requiresConfig"`
	InstallHint        string   `json:"installHint"`
	Installed          bool     `json:"installed"`
	ExistingServerID   string   `json:"existingServerId,omitempty"`
}

func builtinMCPPresetTemplates() []mcpPresetTemplate {
	return []mcpPresetTemplate{
		{
			ID:                 "preset-openai-docs-readonly",
			Name:               "官方文档只读查询（官方 MCP）",
			Category:           "tool",
			Description:        "只读查询官方开发者文档与接口规范（仅作为工具调用，不写入本地文件，绝不混入对话助手列表）。",
			DocsURL:            "https://developers.openai.com/mcp",
			Transport:          "http",
			Endpoint:           "https://developers.openai.com/mcp",
			ToolPrefix:         "docs_",
			AllowedAuthorities: []string{"member", "admin"},
			ApprovalMode:       "auto",
			TimeoutSeconds:     20,
			RequiresConfig:     false,
			InstallHint:        "只读文档检索工具，无需填写额外密钥；停用或撤销授权后立即阻断调用。",
		},
		{
			ID:                 "preset-personal-email-imap",
			Name:               "通用私人邮箱管家（IMAP / SMTP）",
			Category:           "personal",
			Description:        "支持 QQ 邮箱、163、Gmail、Outlook、iCloud 与自建域名邮箱：自动筛选重要来信与账单，起草回复且发信前强制审批确认。",
			DocsURL:            "https://github.com/modelcontextprotocol/servers",
			Transport:          "stdio",
			Command:            "npx",
			Args:               []string{"-y", "mcp-email-server"},
			ToolPrefix:         "mail_",
			SecretRef:          "PERSONAL_EMAIL_PASSWORD",
			AllowedAuthorities: []string{"admin"},
			ApprovalMode:       "confirm",
			TimeoutSeconds:     30,
			RequiresConfig:     true,
			InstallHint:        "推荐先在「保险柜」存入 PERSONAL_EMAIL_PASSWORD（邮箱授权码）。注：云端精简容器不含 npx，请使用桌面端运行 stdio 或将传输改为自托管 HTTP MCP 端点。",
		},
		{
			ID:                 "preset-amap-maps",
			Name:               "高德地图生活雷达（官方远程 MCP）",
			Category:           "personal",
			Description:        "高德开放平台官方 MCP：查周边高分餐厅、实时路况、打车/地铁出行规划与天气位置定位。",
			DocsURL:            "https://lbs.amap.com/api/mcp-server/summary",
			Transport:          "http",
			Endpoint:           "https://mcp.amap.com/mcp",
			ToolPrefix:         "amap_",
			SecretRef:          "AMAP_MAPS_API_KEY",
			AllowedAuthorities: []string{"member", "admin"},
			ApprovalMode:       "auto",
			TimeoutSeconds:     25,
			RequiresConfig:     true,
			InstallHint:        "在「保险柜」锁入高德开放平台免费申请的 AMAP_MAPS_API_KEY 即可启用。",
		},
		{
			ID:                 "preset-personal-calendar",
			Name:               "个人日历与行程同步（CalDAV / ICS）",
			Category:           "personal",
			Description:        "对接苹果 iCloud 日历、Google 日历或共享课表/行程，聊天即可查今天安排并新增日程提醒。",
			DocsURL:            "https://github.com/modelcontextprotocol/servers",
			Transport:          "stdio",
			Command:            "npx",
			Args:               []string{"-y", "caldav-mcp"},
			ToolPrefix:         "cal_",
			SecretRef:          "PERSONAL_CALENDAR_PASSWORD",
			AllowedAuthorities: []string{"admin"},
			ApprovalMode:       "confirm",
			TimeoutSeconds:     30,
			RequiresConfig:     true,
			InstallHint:        "在「保险柜」存入应用专用口令 PERSONAL_CALENDAR_PASSWORD。注：云端精简容器不含 npx，建议在桌面端或改为自托管 HTTP MCP 端点接入。",
		},
		{
			ID:                 "preset-personal-ticktick",
			Name:               "滴答清单 / Todoist 待办同步",
			Category:           "personal",
			Description:        "双向同步个人待办 App，在对话里随口吩咐的采买与日程自动入清单，不再两头重复记。",
			DocsURL:            "https://github.com/modelcontextprotocol/servers",
			Transport:          "stdio",
			Command:            "npx",
			Args:               []string{"-y", "ticktick-mcp"},
			ToolPrefix:         "todo_",
			SecretRef:          "TICKTICK_ACCESS_TOKEN",
			AllowedAuthorities: []string{"admin"},
			ApprovalMode:       "confirm",
			TimeoutSeconds:     25,
			RequiresConfig:     true,
			InstallHint:        "在「保险柜」存入 TICKTICK_ACCESS_TOKEN 后启用。注：云端精简容器不含 npx，建议在桌面端或改为自托管 HTTP MCP 端点接入。",
		},
		{
			ID:                 "preset-personal-webdav",
			Name:               "私人网盘与 NAS（Alist / WebDAV）",
			Category:           "personal",
			Description:        "一套 WebDAV / Alist 连接器通吃阿里云盘、夸克、百度网盘与家庭 NAS，按白名单目录找合同与照片。",
			DocsURL:            "https://alist.nn.ci/zh/",
			Transport:          "http",
			Endpoint:           "http://127.0.0.1:5244/dav",
			ToolPrefix:         "drive_",
			SecretRef:          "PERSONAL_WEBDAV_PASSWORD",
			AllowedAuthorities: []string{"admin"},
			ApprovalMode:       "confirm",
			TimeoutSeconds:     30,
			RequiresConfig:     true,
			InstallHint:        "将端点改为你的 Alist/WebDAV 地址，并在「保险柜」存入 PERSONAL_WEBDAV_PASSWORD。",
		},
		{
			ID:                 "preset-personal-express",
			Name:               "快递物流实时追踪",
			Category:           "personal",
			Description:        "识别快递单号并跟踪派送与驿站签收进度，快超时取件时由角色主动催你下楼拿快递。",
			DocsURL:            "https://api.kuaidi100.com/",
			Transport:          "http",
			Endpoint:           "https://poll.kuaidi100.com/poll/query.do",
			ToolPrefix:         "express_",
			SecretRef:          "EXPRESS_API_KEY",
			AllowedAuthorities: []string{"admin"},
			ApprovalMode:       "auto",
			TimeoutSeconds:     20,
			RequiresConfig:     true,
			InstallHint:        "填入快递查询接口端点，并在「保险柜」锁入 EXPRESS_API_KEY。",
		},
		{
			ID:                 "preset-personal-homeassistant",
			Name:               "智能家居管家（Home Assistant）",
			Category:           "personal",
			Description:        "对接家里 Home Assistant：说一句“晚安要睡了”即可触发审批关灯、调空调、开晚安场景。",
			DocsURL:            "https://www.home-assistant.io/integrations/mcp_server/",
			Transport:          "http",
			Endpoint:           "http://homeassistant.local:8123/mcp_server/sse",
			ToolPrefix:         "home_",
			SecretRef:          "HA_LONG_LIVED_TOKEN",
			AllowedAuthorities: []string{"admin"},
			ApprovalMode:       "confirm",
			TimeoutSeconds:     25,
			RequiresConfig:     true,
			InstallHint:        "在「保险柜」存入 Home Assistant 长期访问令牌 HA_LONG_LIVED_TOKEN，硬件控制强制确认审批。",
		},
		{
			ID:                 "preset-official-fetch",
			Name:               "Official Fetch（网页/文档标准抓取）",
			Category:           "web",
			Description:        "Model Context Protocol 官方 Fetch 服务，标准抓取网页并转为 LLM 友好 Markdown。",
			DocsURL:            "https://github.com/modelcontextprotocol/servers/tree/main/src/fetch",
			Transport:          "stdio",
			Command:            "uvx",
			Args:               []string{"mcp-server-fetch"},
			ToolPrefix:         "fetch",
			AllowedAuthorities: []string{"admin"},
			ApprovalMode:       "admin_only",
			TimeoutSeconds:     30,
			RequiresConfig:     false,
			InstallHint:        "需宿主机具备 uvx，并将 uvx 绝对路径加入 ERDAI_MCP_STDIO_ALLOWLIST 后启用。",
		},
		{
			ID:                 "preset-searxng",
			Name:               "SearXNG（自托管免费元搜索）",
			Category:           "search",
			Description:        "聚合 70+ 搜索引擎的自托管免费联网搜索 MCP，替代付费商业搜索 API。",
			DocsURL:            "https://github.com/SecretiveShell/MCP-searxng",
			Transport:          "stdio",
			Command:            "npx",
			Args:               []string{"-y", "mcp-searxng"},
			ToolPrefix:         "searxng",
			SecretRef:          "SEARXNG_URL",
			AllowedAuthorities: []string{"admin"},
			ApprovalMode:       "admin_only",
			TimeoutSeconds:     30,
			RequiresConfig:     true,
			InstallHint:        "需先部署 SearXNG 并设置 SEARXNG_URL（或在上方改为自托管 HTTP 端点），stdio 需在 ERDAI_MCP_STDIO_ALLOWLIST 放行 npx。",
		},
		{
			ID:                 "preset-jina-reader",
			Name:               "Jina Reader MCP（动态网页与 PDF 深读）",
			Category:           "web",
			Description:        "Jina 官方远程 MCP，专克需要 JS 渲染的动态页面、PDF 与全网搜索（免 Key 即用）。",
			DocsURL:            "https://github.com/jina-ai/MCP",
			Transport:          "http",
			Endpoint:           "https://mcp.jina.ai/v1",
			ToolPrefix:         "jina_",
			AllowedTools:       []string{"read_url", "search_web", "search_arxiv", "extract_pdf", "guess_datetime_url"},
			AllowedAuthorities: []string{"member", "admin"},
			ApprovalMode:       "confirm",
			TimeoutSeconds:     30,
			RequiresConfig:     false,
			InstallHint:        "开箱即用远程 HTTP MCP；如需更高配额，可自行配置环境变量并填入 secretRef（如 JINA_API_KEY）。",
		},
		{
			ID:                 "preset-context7",
			Name:               "Context7（开源库最新文档检索）",
			Category:           "docs",
			Description:        "Upstash 开源的实时文档检索 MCP，避免写代码或排查库版本时出现幻觉。",
			DocsURL:            "https://github.com/upstash/context7",
			Transport:          "http",
			Endpoint:           "https://mcp.context7.com/mcp",
			ToolPrefix:         "docs_",
			AllowedTools:       []string{"resolve-library-id", "query-docs"},
			AllowedAuthorities: []string{"member", "admin"},
			ApprovalMode:       "confirm",
			TimeoutSeconds:     30,
			RequiresConfig:     false,
			InstallHint:        "官方远程 HTTP MCP，可直接在 WebUI 启用并执行实时工具探测。",
		},
		{
			ID:                 "preset-deepwiki",
			Name:               "DeepWiki（开源仓库架构与源码问答）",
			Category:           "docs",
			Description:        "DeepWiki 官方远程 MCP，直接阅读任意 GitHub 开源仓库的结构文档并回答技术问题。",
			DocsURL:            "https://docs.devin.ai/work-with-devin/deepwiki-mcp",
			Transport:          "http",
			Endpoint:           "https://mcp.deepwiki.com/mcp",
			ToolPrefix:         "deepwiki_",
			AllowedTools:       []string{"read_wiki_structure", "read_wiki_contents", "ask_question"},
			AllowedAuthorities: []string{"member", "admin"},
			ApprovalMode:       "confirm",
			TimeoutSeconds:     45,
			RequiresConfig:     false,
			InstallHint:        "官方免 Key 远程 HTTP MCP，可直接安装启用。",
		},
		{
			ID:                 "preset-cloudflare-docs",
			Name:               "Cloudflare Docs（Workers/Pages/R2 官方文档）",
			Category:           "docs",
			Description:        "Cloudflare 官方文档远程 MCP，实时检索 Workers、Durable Objects、R2、Tunnel 最新文档。",
			DocsURL:            "https://developers.cloudflare.com/agents/",
			Transport:          "http",
			Endpoint:           "https://docs.mcp.cloudflare.com/mcp",
			ToolPrefix:         "cloudflare_",
			AllowedTools:       []string{"search_cloudflare_documentation", "migrate_pages_to_workers_guide"},
			AllowedAuthorities: []string{"member", "admin"},
			ApprovalMode:       "confirm",
			TimeoutSeconds:     20,
			RequiresConfig:     false,
			InstallHint:        "官方免 Key 远程 HTTP MCP，可直接安装启用。",
		},
		{
			ID:                 "preset-microsoft-learn",
			Name:               "Microsoft Learn（微软官方技术文档与代码示例）",
			Category:           "docs",
			Description:        "微软官方公开学习文档 MCP，支持实时搜索与全文读取 Azure/.NET/Windows/TypeScript 文档。",
			DocsURL:            "https://learn.microsoft.com/en-us/training/support/mcp",
			Transport:          "http",
			Endpoint:           "https://learn.microsoft.com/api/mcp?maxTokenBudget=2000",
			ToolPrefix:         "mslearn_",
			AllowedTools:       []string{"microsoft_docs_search", "microsoft_docs_fetch", "microsoft_code_sample_search"},
			AllowedAuthorities: []string{"member", "admin"},
			ApprovalMode:       "confirm",
			TimeoutSeconds:     20,
			RequiresConfig:     false,
			InstallHint:        "微软官方免 Key 远程 HTTP MCP，可直接安装启用。",
		},
		{
			ID:                 "preset-rsshub",
			Name:               "RSSHub MCP（全平台订阅雷达）",
			Category:           "feeds",
			Description:        "搭配 DIYgod/RSSHub 使用，把微博、B站、知乎、X、GitHub 转为统一结构化订阅流。",
			DocsURL:            "https://github.com/DIYgod/RSSHub",
			Transport:          "stdio",
			Command:            "npx",
			Args:               []string{"-y", "rsshub-mcp"},
			ToolPrefix:         "rsshub",
			AllowedAuthorities: []string{"admin"},
			ApprovalMode:       "admin_only",
			TimeoutSeconds:     30,
			RequiresConfig:     false,
			InstallHint:        "stdio 需在 ERDAI_MCP_STDIO_ALLOWLIST 放行 npx 绝对路径；也可搭配 fetch_rss_feed 直连 RSSHub 实例。",
		},
		{
			ID:                 "preset-markitdown",
			Name:               "Microsoft MarkItDown MCP（全格式文档转 Markdown）",
			Category:           "docs",
			Description:        "微软开源文档解析工具，支持 PDF、Word、Excel、PPT、图片/音频等统一转为干净 Markdown。",
			DocsURL:            "https://github.com/microsoft/markitdown",
			Transport:          "stdio",
			Command:            "uvx",
			Args:               []string{"markitdown-mcp"},
			ToolPrefix:         "markitdown",
			AllowedAuthorities: []string{"admin"},
			ApprovalMode:       "admin_only",
			TimeoutSeconds:     45,
			RequiresConfig:     false,
			InstallHint:        "需宿主机具备 uvx，并将 uvx 绝对路径加入 ERDAI_MCP_STDIO_ALLOWLIST。",
		},
		{
			ID:                 "preset-playwright",
			Name:               "Playwright MCP（按需无头浏览器）",
			Category:           "browser",
			Description:        "微软官方无头浏览器 MCP，平时零内存占用，仅在需要操作网页、表单或截图时按需拉起。",
			DocsURL:            "https://github.com/microsoft/playwright-mcp",
			Transport:          "stdio",
			Command:            "npx",
			Args:               []string{"-y", "@playwright/mcp@latest", "--headless"},
			ToolPrefix:         "playwright",
			AllowedAuthorities: []string{"admin"},
			ApprovalMode:       "admin_only",
			TimeoutSeconds:     60,
			RequiresConfig:     false,
			InstallHint:        "高内存组件建议仅在需要时启用；stdio 需在 ERDAI_MCP_STDIO_ALLOWLIST 放行 npx。",
		},
		{
			ID:                 "preset-openmemory",
			Name:               "OpenMemory / Mem0 MCP（跨会话外部记忆库）",
			Category:           "memory",
			Description:        "对接 Mem0 / OpenMemory 自托管 MCP 服务，作为 SQLite 本机记忆与 Dream 之外的外部长记忆扩展。",
			DocsURL:            "https://github.com/mem0ai/mem0",
			Transport:          "http",
			Endpoint:           "http://127.0.0.1:8765/mcp",
			ToolPrefix:         "openmemory",
			AllowedAuthorities: []string{"admin"},
			ApprovalMode:       "admin_only",
			TimeoutSeconds:     30,
			RequiresConfig:     true,
			InstallHint:        "需先启动本地 OpenMemory MCP 服务，并替换为实际可达的非内网回环或受控端点。",
		},
		{
			ID:                 "preset-official-filesystem",
			Name:               "Official Filesystem（受控工作区文件操作）",
			Category:           "files",
			Description:        "MCP 官方文件系统服务，按白名单目录授权读取/整理工作区文件。",
			DocsURL:            "https://github.com/modelcontextprotocol/servers/tree/main/src/filesystem",
			Transport:          "stdio",
			Command:            "npx",
			Args:               []string{"-y", "@modelcontextprotocol/server-filesystem", "./data/workspace"},
			ToolPrefix:         "fs",
			AllowedAuthorities: []string{"admin"},
			ApprovalMode:       "admin_only",
			TimeoutSeconds:     30,
			RequiresConfig:     true,
			InstallHint:        "请确认白名单目录路径并将 npx 绝对路径加入 ERDAI_MCP_STDIO_ALLOWLIST。",
		},
		{
			ID:                 "preset-erdai-dev-bridge",
			Name:               "ErDai Dev Bridge（多引擎显式调度与 IDE 桥梁）",
			Category:           "files",
			Description:        "独立的纯 Go 开发机桥梁，支持你在主人私聊中显式点名指挥 agy、codex、claude、opencode、gemini 等外部引擎在独立 git worktree 沙箱干活，并按 Plan-First 审批和联动 IDE。",
			DocsURL:            "https://github.com/margetrp-hub/nisoo",
			Transport:          "http",
			Endpoint:           "http://127.0.0.1:6390/mcp",
			ToolPrefix:         "dev_",
			SecretRef:          "ERDAI_DEV_BRIDGE_TOKEN",
			AllowedTools:       []string{"dev_runners_list", "dev_task_submit", "dev_task_status", "dev_task_approve", "dev_task_cancel", "dev_ide_context", "dev_recipes_list", "dev_pipeline_submit"},
			AllowedAuthorities: []string{"admin"},
			ApprovalMode:       "admin_private_only",
			TimeoutSeconds:     45,
			RequiresConfig:     true,
			InstallHint:        "在本机或开发机运行 erdai-dev-bridge（设置 BRIDGE_AUTH_TOKEN 与 ERDAI_MCP_ALLOWED_HOSTS）；若是云端阿栖遥控本机，请填入 Tailscale 内网地址。",
		},
	}
}

func (s *coreConfigStore) mcpPresetsWithStatus() ([]mcpPresetTemplate, error) {
	presets := builtinMCPPresetTemplates()
	if s == nil || s.db == nil {
		return presets, nil
	}
	existing, err := s.mgmtMCPServers()
	if err != nil {
		return presets, err
	}
	byID := make(map[string]mgmtMCPServer, len(existing))
	byPrefix := make(map[string]mgmtMCPServer, len(existing))
	byEndpoint := make(map[string]mgmtMCPServer, len(existing))
	for _, srv := range existing {
		byID[srv.ID] = srv
		if srv.ToolPrefix != "" {
			byPrefix[srv.ToolPrefix] = srv
		}
		if srv.Endpoint != "" {
			byEndpoint[strings.TrimSuffix(srv.Endpoint, "/")] = srv
		}
	}
	for i := range presets {
		if srv, ok := byID[presets[i].ID]; ok {
			presets[i].Installed = true
			presets[i].ExistingServerID = srv.ID
			continue
		}
		if presets[i].Endpoint != "" {
			if srv, ok := byEndpoint[strings.TrimSuffix(presets[i].Endpoint, "/")]; ok {
				presets[i].Installed = true
				presets[i].ExistingServerID = srv.ID
				continue
			}
		}
		if presets[i].ToolPrefix != "" {
			if srv, ok := byPrefix[presets[i].ToolPrefix]; ok {
				presets[i].Installed = true
				presets[i].ExistingServerID = srv.ID
			}
		}
	}
	return presets, nil
}

func findMCPPresetByID(id string) (mcpPresetTemplate, bool) {
	trimmed := strings.TrimSpace(id)
	for _, item := range builtinMCPPresetTemplates() {
		if strings.EqualFold(item.ID, trimmed) {
			return item, true
		}
	}
	return mcpPresetTemplate{}, false
}

type mcpPresetInstallRequest struct {
	PresetID       string   `json:"presetId"`
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Transport      string   `json:"transport"`
	Endpoint       string   `json:"endpoint"`
	Command        string   `json:"command"`
	Args           []string `json:"args"`
	ToolPrefix     string   `json:"toolPrefix"`
	SecretRef      string   `json:"secretRef"`
	AllowedTools   []string `json:"allowedTools"`
	Enabled        *bool    `json:"enabled"`
	TimeoutSeconds *int     `json:"timeoutSeconds"`
	AutoDiscover   bool     `json:"autoDiscover"`
}

type mcpRegisterOutcome struct {
	Server               mgmtMCPServer     `json:"server"`
	AlreadyInstalled     bool              `json:"alreadyInstalled,omitempty"`
	PendingHostAllowlist bool              `json:"pendingHostAllowlist,omitempty"`
	AllowlistHint        string            `json:"allowlistHint,omitempty"`
	Discovery            *mgmtMCPDiscovery `json:"discovery,omitempty"`
	DiscoveryError       string            `json:"discoveryError,omitempty"`
}

func (a *AgentRuntime) registerMCPServerRecord(
	ctx context.Context,
	payload mgmtMCPPayload,
	allowDuplicateReturnExisting bool,
	autoDiscover bool,
) (mcpRegisterOutcome, error) {
	if a == nil || a.configStore == nil {
		return mcpRegisterOutcome{}, coreInvalid("configuration store is unavailable")
	}
	s := a.configStore

	id := ""
	var err error
	if payload.ID != nil && strings.TrimSpace(*payload.ID) != "" {
		id, err = mgmtIdentifier(*payload.ID, "id")
		if err != nil {
			return mcpRegisterOutcome{}, err
		}
	} else {
		id, err = newCoreUUID()
		if err != nil {
			return mcpRegisterOutcome{}, err
		}
	}

	if allowDuplicateReturnExisting {
		if existing, found, readErr := s.mgmtMCPServer(id); readErr == nil && found {
			return mcpRegisterOutcome{
				Server:           existing,
				AlreadyInstalled: true,
			}, nil
		}
	}

	value, err := mgmtMCPValues(payload, nil)
	if err != nil {
		return mcpRegisterOutcome{}, err
	}

	// Enforce SSRF guard for enabled remote HTTP/SSE endpoints before persistence.
	if (value.Transport == "http" || value.Transport == "sse") && value.Enabled {
		if _, ssrfErr := validateSafePublicURL(ctx, value.Endpoint, a.webFetchAllowLoopbackForTest); ssrfErr != nil {
			return mcpRegisterOutcome{}, coreInvalid("blocked or unsafe MCP endpoint: " + ssrfErr.Error())
		}
	}

	now := mgmtNow()
	_, err = s.db.Exec(`
		INSERT INTO mcp_servers (
			id, name, transport, endpoint, command, args_json, tool_prefix, enabled,
			config_json, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, id, value.Name, value.Transport, value.Endpoint, value.Command, mgmtJSON(value.Args),
		value.ToolPrefix, boolInt(value.Enabled), mgmtJSON(mgmtMCPConfigFor(value)), now, now)
	if err != nil {
		return mcpRegisterOutcome{}, mgmtConstraintError(err, "MCP server id or name already exists")
	}
	if err = s.mgmtAudit("create", "mcp_server", id, []string{"mcp_ecosystem"}); err != nil {
		return mcpRegisterOutcome{}, err
	}
	created, _, err := s.mgmtMCPServer(id)
	if err != nil {
		return mcpRegisterOutcome{}, err
	}

	outcome := mcpRegisterOutcome{Server: created}
	if autoDiscover && created.Enabled {
		discovery, _, discErr := a.mgmtDiscoverMCP(ctx, created.ID)
		if discErr != nil {
			outcome.DiscoveryError = discErr.Error()
		} else {
			outcome.Discovery = &discovery
		}
	}
	return outcome, nil
}

func (a *AgentRuntime) installMCPPreset(ctx context.Context, req mcpPresetInstallRequest, allowDuplicateReturnExisting bool) (mcpRegisterOutcome, error) {
	preset, ok := findMCPPresetByID(req.PresetID)
	if !ok {
		return mcpRegisterOutcome{}, coreInvalid("unknown MCP preset id: " + strings.TrimSpace(req.PresetID))
	}

	id := strings.TrimSpace(req.ID)
	if id == "" {
		id = preset.ID
	}
	name := firstNonEmpty(strings.TrimSpace(req.Name), preset.Name)
	transport := strings.ToLower(firstNonEmpty(strings.TrimSpace(req.Transport), preset.Transport))
	endpoint := firstNonEmpty(strings.TrimSpace(req.Endpoint), preset.Endpoint)
	command := firstNonEmpty(strings.TrimSpace(req.Command), preset.Command)
	args := preset.Args
	if len(req.Args) > 0 {
		args = req.Args
	}
	if args == nil {
		args = []string{}
	}
	toolPrefix := firstNonEmpty(strings.TrimSpace(req.ToolPrefix), preset.ToolPrefix)
	secretRef := firstNonEmpty(strings.TrimSpace(req.SecretRef), preset.SecretRef)
	allowedTools := preset.AllowedTools
	if len(req.AllowedTools) > 0 {
		allowedTools = req.AllowedTools
	}
	if allowedTools == nil {
		allowedTools = []string{}
	}
	timeoutSeconds := preset.TimeoutSeconds
	if req.TimeoutSeconds != nil {
		timeoutSeconds = *req.TimeoutSeconds
	}

	desiredEnabled := false
	if req.Enabled != nil {
		desiredEnabled = *req.Enabled
	} else if (transport == "http" || transport == "sse") && !preset.RequiresConfig {
		desiredEnabled = true
	}

	pendingAllowlist := false
	allowlistHint := ""
	if transport == "stdio" && !nativeMCPStdioCommandAllowed(command) {
		if desiredEnabled {
			pendingAllowlist = true
		}
		desiredEnabled = false
		allowlistHint = "已按草稿态预制该 stdio MCP：宿主机需将命令的绝对路径写入 ERDAI_MCP_STDIO_ALLOWLIST 后才可启用。"
	}

	approvalMode := "admin_only"
	if strings.TrimSpace(preset.ApprovalMode) == "admin_private_only" {
		approvalMode = "admin_private_only"
	}
	payload := mgmtMCPPayload{
		ID:                 &id,
		Name:               &name,
		Transport:          &transport,
		ToolPrefix:         &toolPrefix,
		Enabled:            &desiredEnabled,
		SecretRef:          &secretRef,
		AllowedTools:       &allowedTools,
		AllowedAuthorities: &[]string{"admin"},
		ApprovalMode:       strPtr(approvalMode),
		TimeoutSeconds:     &timeoutSeconds,
	}
	if transport == "stdio" {
		payload.Command = &command
		payload.Args = &args
	} else {
		payload.Endpoint = &endpoint
	}

	outcome, err := a.registerMCPServerRecord(ctx, payload, allowDuplicateReturnExisting, req.AutoDiscover)
	if err != nil {
		return mcpRegisterOutcome{}, err
	}
	if outcome.Server.Enabled && len(outcome.Server.AllowedTools) == 0 {
		syncCtx, syncCancel := context.WithTimeout(ctx, 6*time.Second)
		if synced, found, syncErr := a.syncMCPServerAllowedTools(syncCtx, outcome.Server.ID, nil); syncErr == nil && found {
			if srv, ok := synced["server"].(mgmtMCPServer); ok {
				outcome.Server = srv
			}
		}
		syncCancel()
	}
	if pendingAllowlist || (transport == "stdio" && !outcome.Server.Enabled && !nativeMCPStdioCommandAllowed(outcome.Server.Command)) {
		outcome.PendingHostAllowlist = true
		if allowlistHint == "" {
			allowlistHint = "已安全预制为未启用草稿；请在服务端配置 ERDAI_MCP_STDIO_ALLOWLIST 后再启用。"
		}
		outcome.AllowlistHint = allowlistHint
	}
	return outcome, nil
}

type officialMCPRegistryCandidate struct {
	Name                 string         `json:"name"`
	Description          string         `json:"description"`
	Version              string         `json:"version,omitempty"`
	RepositoryURL        string         `json:"repositoryUrl,omitempty"`
	RemoteEndpoints      []string       `json:"remoteEndpoints,omitempty"`
	Packages             []string       `json:"packages,omitempty"`
	RecommendedTransport string         `json:"recommendedTransport"`
	SuggestedPayload     map[string]any `json:"suggestedPayload"`
}

func (a *AgentRuntime) searchOfficialMCPRegistry(ctx context.Context, query string, limit int) ([]officialMCPRegistryCandidate, error) {
	query = strings.TrimSpace(query)
	if limit <= 0 {
		limit = 8
	}
	if limit > 20 {
		limit = 20
	}
	base := defaultOfficialMCPRegistryURL
	if a != nil && strings.TrimSpace(a.mcpRegistryBaseURL) != "" {
		base = strings.TrimRight(strings.TrimSpace(a.mcpRegistryBaseURL), "/")
	}
	params := url.Values{}
	if query != "" {
		params.Set("search", query)
	}
	params.Set("limit", fmt.Sprintf("%d", limit))
	searchURL := base + "?" + params.Encode()

	_, _, body, err := a.safeFetchURL(ctx, searchURL)
	if err != nil {
		return nil, fmt.Errorf("failed to query MCP registry: %w", err)
	}

	var decoded struct {
		Servers []struct {
			Server struct {
				Name        string `json:"name"`
				Description string `json:"description"`
				Version     string `json:"version"`
				Repository  struct {
					URL string `json:"url"`
				} `json:"repository"`
				Remotes []struct {
					Type string `json:"type"`
					URL  string `json:"url"`
				} `json:"remotes"`
				Packages []struct {
					Registry     string `json:"registry"`
					RegistryType string `json:"registryType"`
					Identifier   string `json:"identifier"`
					Version      string `json:"version"`
				} `json:"packages"`
			} `json:"server"`
			// Support flattened format if returned by mirrors/custom registries
			Name        string `json:"name"`
			Description string `json:"description"`
			Version     string `json:"version"`
		} `json:"servers"`
	}
	if err = json.Unmarshal(body, &decoded); err != nil {
		return nil, fmt.Errorf("invalid MCP registry JSON response: %w", err)
	}

	candidates := make([]officialMCPRegistryCandidate, 0, len(decoded.Servers))
	for _, entry := range decoded.Servers {
		srv := entry.Server
		if strings.TrimSpace(srv.Name) == "" {
			srv.Name = strings.TrimSpace(entry.Name)
		}
		if strings.TrimSpace(srv.Description) == "" {
			srv.Description = strings.TrimSpace(entry.Description)
		}
		if strings.TrimSpace(srv.Version) == "" {
			srv.Version = strings.TrimSpace(entry.Version)
		}
		if srv.Name == "" {
			continue
		}
		remoteEndpoints := make([]string, 0, len(srv.Remotes))
		recommendedTransport := "stdio"
		primaryEndpoint := ""
		for _, rem := range srv.Remotes {
			remURL := strings.TrimSpace(rem.URL)
			if remURL == "" {
				continue
			}
			remoteEndpoints = append(remoteEndpoints, remURL)
			if primaryEndpoint == "" {
				primaryEndpoint = remURL
				if strings.EqualFold(strings.TrimSpace(rem.Type), "sse") {
					recommendedTransport = "sse"
				} else {
					recommendedTransport = "http"
				}
			}
		}
		packages := make([]string, 0, len(srv.Packages))
		primaryCommand := ""
		var primaryArgs []string
		for _, pkg := range srv.Packages {
			reg := firstNonEmpty(strings.TrimSpace(pkg.RegistryType), strings.TrimSpace(pkg.Registry))
			id := strings.TrimSpace(pkg.Identifier)
			if id == "" {
				continue
			}
			if reg != "" {
				packages = append(packages, reg+":"+id)
			} else {
				packages = append(packages, id)
			}
			if primaryCommand == "" {
				switch strings.ToLower(reg) {
				case "npm":
					primaryCommand = "npx"
					primaryArgs = []string{"-y", id}
				case "pypi":
					primaryCommand = "uvx"
					primaryArgs = []string{id}
				}
			}
		}

		prefix := sanitizeToolPrefixFromRegistryName(srv.Name)
		suggested := map[string]any{
			"name":       srv.Name,
			"transport":  recommendedTransport,
			"toolPrefix": prefix,
		}
		if primaryEndpoint != "" {
			suggested["endpoint"] = primaryEndpoint
			suggested["enabled"] = true
		} else if primaryCommand != "" {
			suggested["command"] = primaryCommand
			suggested["args"] = primaryArgs
			suggested["enabled"] = false
		}

		candidates = append(candidates, officialMCPRegistryCandidate{
			Name:                 srv.Name,
			Description:          truncateRunes(collapseInlineSpace(srv.Description), 220),
			Version:              srv.Version,
			RepositoryURL:        strings.TrimSpace(srv.Repository.URL),
			RemoteEndpoints:      remoteEndpoints,
			Packages:             packages,
			RecommendedTransport: recommendedTransport,
			SuggestedPayload:     suggested,
		})
	}
	return candidates, nil
}

func sanitizeToolPrefixFromRegistryName(name string) string {
	lower := strings.ToLower(strings.TrimSpace(name))
	if idx := strings.LastIndex(lower, "/"); idx >= 0 && idx+1 < len(lower) {
		lower = lower[idx+1:]
	}
	var b strings.Builder
	for _, r := range lower {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else if r == '.' || r == ' ' {
			b.WriteByte('-')
		}
		if b.Len() >= 24 {
			break
		}
	}
	out := strings.Trim(b.String(), "-_")
	if out == "" {
		return "mcp"
	}
	return out
}

func (a *AgentRuntime) handleManagementMCPEcosystem(w http.ResponseWriter, r *http.Request, path string) error {
	switch path {
	case "/api/v1/mcp/presets":
		if r.Method != http.MethodGet {
			return mgmtMethodNotAllowed()
		}
		presets, err := a.configStore.mcpPresetsWithStatus()
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, presets)
		return nil

	case "/api/v1/mcp/presets/install":
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		var req mcpPresetInstallRequest
		fields, err := decodeCoreObject(r, coreFieldSet(
			"presetId", "id", "name", "transport", "endpoint", "command", "args",
			"toolPrefix", "secretRef", "allowedTools", "enabled", "timeoutSeconds", "autoDiscover",
		), "MCP preset install", &req)
		if err != nil {
			return err
		}
		if err = mgmtRejectNullFields(fields); err != nil {
			return err
		}
		if strings.TrimSpace(req.PresetID) == "" {
			return coreInvalid("presetId is required")
		}
		outcome, err := a.installMCPPreset(r.Context(), req, false)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusCreated, outcome)
		return nil

	case "/api/v1/mcp/registry/search":
		if r.Method != http.MethodGet {
			return mgmtMethodNotAllowed()
		}
		q := r.URL.Query().Get("q")
		limit := 8
		if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
			if parsed, convErr := fmt.Sscanf(rawLimit, "%d", &limit); parsed != 1 || convErr != nil {
				limit = 8
			}
		}
		candidates, err := a.searchOfficialMCPRegistry(r.Context(), q, limit)
		if err != nil {
			return &coreAPIError{status: http.StatusBadGateway, code: "registry_search_failed", message: err.Error()}
		}
		mgmtWriteData(w, http.StatusOK, map[string]any{
			"query":   q,
			"count":   len(candidates),
			"servers": candidates,
		})
		return nil

	default:
		return mgmtNotFound("route")
	}
}

func manageMCPEcosystemRuntimeTool() runtimeTool {
	return runtimeTool{
		ID:             "core-manage-mcp-ecosystem",
		Name:           "manage_mcp_ecosystem",
		Description:    "查询开源 MCP 预制模板目录、实时搜索官方 MCP Registry、一键预制安装或注册外部 MCP 服务并探测可用工具（仅管理员可用）。",
		AdapterRef:     "core:manage_mcp_ecosystem",
		ApprovalMode:   "admin_only",
		RiskLevel:      1,
		TimeoutSeconds: 30,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action": map[string]any{
					"type":        "string",
					"enum":        []string{"list_presets", "search_registry", "install_preset", "register_server", "discover", "sync_tools"},
					"description": "操作类型：list_presets / search_registry / install_preset / register_server / discover / sync_tools",
				},
				"presetId": map[string]any{
					"type":        "string",
					"description": "install_preset 时填写，如 preset-jina-reader、preset-context7、preset-searxng",
				},
				"query": map[string]any{
					"type":        "string",
					"description": "search_registry 时的搜索关键词，如 github、postgres、search、fetch",
				},
				"limit": map[string]any{
					"type":        "integer",
					"description": "search_registry 返回结果上限，默认 8，最大 20",
				},
				"serverId": map[string]any{
					"type":        "string",
					"description": "discover 时的已安装 MCP 服务 ID",
				},
				"name": map[string]any{
					"type":        "string",
					"description": "register_server 时必填，MCP 服务名称",
				},
				"transport": map[string]any{
					"type":        "string",
					"enum":        []string{"http", "sse", "stdio"},
					"description": "传输协议：http / sse / stdio",
				},
				"endpoint": map[string]any{
					"type":        "string",
					"description": "http / sse 协议的服务端 URL",
				},
				"command": map[string]any{
					"type":        "string",
					"description": "stdio 协议的命令",
				},
				"args": map[string]any{
					"type":        "array",
					"items":       map[string]any{"type": "string"},
					"description": "stdio 协议的命令参数",
				},
				"toolPrefix": map[string]any{
					"type":        "string",
					"description": "工具前缀标识，如 jina、context7",
				},
				"secretRef": map[string]any{
					"type":        "string",
					"description": "服务端环境变量名（不可填密钥明文）",
				},
				"enabled": map[string]any{
					"type":        "boolean",
					"description": "是否启用",
				},
				"autoDiscover": map[string]any{
					"type":        "boolean",
					"description": "安装或注册成功后是否立即探测可用工具列表",
				},
				"allowedTools": map[string]any{
					"type":        "array",
					"items":       map[string]any{"type": "string"},
					"description": "sync_tools 时同步写入的工具白名单；留空则先探测服务端可用工具并同步写入",
				},
			},
			"required": []string{"action"},
		},
	}
}

func (a *AgentRuntime) executeManageMCPEcosystemTool(ctx context.Context, run runRecord, args map[string]any) (toolResult, error) {
	if !run.IsAdmin {
		return toolResult{}, errors.New("manage_mcp_ecosystem is restricted to administrators")
	}
	if a == nil || a.configStore == nil {
		return toolResult{}, errors.New("configuration store is unavailable")
	}
	action := strings.ToLower(strings.TrimSpace(stringArgument(args, "action")))
	if isSubagentContext(ctx) && action != "list_presets" && action != "search_registry" {
		return toolResult{}, errors.New("subagent may only run read-only manage_mcp_ecosystem actions (list_presets/search_registry)")
	}

	switch action {
	case "list_presets":
		presets, err := a.configStore.mcpPresetsWithStatus()
		if err != nil {
			return toolResult{}, err
		}
		encoded, _ := json.Marshal(map[string]any{
			"ok":      true,
			"action":  "list_presets",
			"count":   len(presets),
			"presets": presets,
		})
		return toolResult{Content: string(encoded)}, nil

	case "search_registry":
		query := stringArgument(args, "query")
		limit := intArgument(args, "limit", 8)
		candidates, err := a.searchOfficialMCPRegistry(ctx, query, limit)
		if err != nil {
			return toolResult{}, err
		}
		encoded, _ := json.Marshal(map[string]any{
			"ok":      true,
			"action":  "search_registry",
			"query":   query,
			"count":   len(candidates),
			"servers": candidates,
		})
		return toolResult{Content: string(encoded)}, nil

	case "install_preset":
		req := mcpPresetInstallRequest{
			PresetID:   stringArgument(args, "presetId"),
			ID:         stringArgument(args, "serverId"),
			Name:       stringArgument(args, "name"),
			Transport:  stringArgument(args, "transport"),
			Endpoint:   stringArgument(args, "endpoint"),
			Command:    stringArgument(args, "command"),
			Args:       stringSliceArgument(args, "args"),
			ToolPrefix: stringArgument(args, "toolPrefix"),
			SecretRef:  stringArgument(args, "secretRef"),
		}
		if rawEnabled, exists := args["enabled"]; exists {
			if b, ok := rawEnabled.(bool); ok {
				req.Enabled = &b
			}
		}
		if rawDiscover, exists := args["autoDiscover"]; exists {
			if b, ok := rawDiscover.(bool); ok {
				req.AutoDiscover = b
			}
		}
		outcome, err := a.installMCPPreset(ctx, req, true)
		if err != nil {
			return toolResult{}, err
		}
		encoded, _ := json.Marshal(map[string]any{
			"ok":                   true,
			"action":               "install_preset",
			"alreadyInstalled":     outcome.AlreadyInstalled,
			"pendingHostAllowlist": outcome.PendingHostAllowlist,
			"allowlistHint":        outcome.AllowlistHint,
			"server":               outcome.Server,
			"discovery":            outcome.Discovery,
			"discoveryError":       outcome.DiscoveryError,
		})
		return toolResult{Content: string(encoded)}, nil

	case "register_server":
		name := strings.TrimSpace(stringArgument(args, "name"))
		transport := strings.ToLower(firstNonEmpty(strings.TrimSpace(stringArgument(args, "transport")), "http"))
		endpoint := strings.TrimSpace(stringArgument(args, "endpoint"))
		command := strings.TrimSpace(stringArgument(args, "command"))
		cmdArgs := stringSliceArgument(args, "args")
		toolPrefix := firstNonEmpty(strings.TrimSpace(stringArgument(args, "toolPrefix")), sanitizeToolPrefixFromRegistryName(name))
		secretRef := strings.TrimSpace(stringArgument(args, "secretRef"))

		desiredEnabled := transport != "stdio"
		if rawEnabled, exists := args["enabled"]; exists {
			if b, ok := rawEnabled.(bool); ok {
				desiredEnabled = b
			}
		}
		pendingAllowlist := false
		allowlistHint := ""
		if transport == "stdio" && !nativeMCPStdioCommandAllowed(command) {
			if desiredEnabled {
				pendingAllowlist = true
			}
			desiredEnabled = false
			allowlistHint = "已按草稿态注册该 stdio MCP；请在服务端 ERDAI_MCP_STDIO_ALLOWLIST 放行命令绝对路径后启用。"
		}

		payload := mgmtMCPPayload{
			Name:               &name,
			Transport:          &transport,
			ToolPrefix:         &toolPrefix,
			Enabled:            &desiredEnabled,
			SecretRef:          &secretRef,
			AllowedTools:       &[]string{},
			AllowedAuthorities: &[]string{"admin"},
			ApprovalMode:       strPtr("admin_only"),
			TimeoutSeconds:     intPtr(30),
		}
		if id := strings.TrimSpace(stringArgument(args, "serverId")); id != "" {
			payload.ID = &id
		}
		if transport == "stdio" {
			payload.Command = &command
			payload.Args = &cmdArgs
		} else {
			payload.Endpoint = &endpoint
		}
		autoDiscover := false
		if rawDiscover, exists := args["autoDiscover"]; exists {
			if b, ok := rawDiscover.(bool); ok {
				autoDiscover = b
			}
		}
		outcome, err := a.registerMCPServerRecord(ctx, payload, false, autoDiscover)
		if err != nil {
			return toolResult{}, err
		}
		encoded, _ := json.Marshal(map[string]any{
			"ok":                   true,
			"action":               "register_server",
			"pendingHostAllowlist": pendingAllowlist,
			"allowlistHint":        allowlistHint,
			"server":               outcome.Server,
			"discovery":            outcome.Discovery,
			"discoveryError":       outcome.DiscoveryError,
		})
		return toolResult{Content: string(encoded)}, nil

	case "discover":
		serverID := strings.TrimSpace(stringArgument(args, "serverId"))
		if serverID == "" {
			return toolResult{}, errors.New("serverId is required for discover")
		}
		discovery, found, err := a.mgmtDiscoverMCP(ctx, serverID)
		if err != nil {
			return toolResult{}, err
		}
		if !found {
			return toolResult{}, fmt.Errorf("MCP server %q not found", serverID)
		}
		// Touch net.DefaultResolver symbol availability implicitly validated inside mgmtDiscoverMCP
		_ = net.DefaultResolver
		encoded, _ := json.Marshal(map[string]any{
			"ok":        true,
			"action":    "discover",
			"discovery": discovery,
		})
		return toolResult{Content: string(encoded)}, nil

	case "sync_tools":
		serverID := strings.TrimSpace(stringArgument(args, "serverId"))
		if serverID == "" {
			return toolResult{}, errors.New("serverId is required for sync_tools")
		}
		requestedTools := stringSliceArgument(args, "allowedTools")
		result, found, err := a.syncMCPServerAllowedTools(ctx, serverID, requestedTools)
		if err != nil {
			return toolResult{}, err
		}
		if !found {
			return toolResult{}, fmt.Errorf("MCP server %q not found", serverID)
		}
		encoded, _ := json.Marshal(result)
		return toolResult{Content: string(encoded)}, nil

	default:
		return toolResult{}, fmt.Errorf("unsupported manage_mcp_ecosystem action %q", action)
	}
}

func (a *AgentRuntime) syncMCPServerAllowedTools(ctx context.Context, serverID string, requestedTools []string) (map[string]any, bool, error) {
	if a == nil || a.configStore == nil {
		return nil, false, errors.New("configuration store is unavailable")
	}
	server, found, err := a.configStore.mgmtMCPServer(serverID)
	if err != nil || !found {
		return nil, found, err
	}

	candidates := make([]string, 0, len(requestedTools))
	for _, item := range requestedTools {
		trimmed := strings.TrimSpace(item)
		if trimmed != "" {
			candidates = append(candidates, trimmed)
		}
	}
	source := "manual"
	if len(candidates) == 0 {
		source = "discover"
		discovery, _, discErr := a.mgmtDiscoverMCP(ctx, serverID)
		if discErr != nil {
			return nil, true, discErr
		}
		for _, tool := range discovery.Tools {
			trimmed := strings.TrimSpace(tool.Name)
			if trimmed != "" {
				candidates = append(candidates, trimmed)
			}
		}
	}

	deduped := make([]string, 0, len(candidates))
	seen := make(map[string]struct{}, len(candidates))
	for _, item := range candidates {
		if _, exists := seen[item]; exists {
			continue
		}
		seen[item] = struct{}{}
		deduped = append(deduped, item)
	}
	normalized, err := normalizeCoreStrings(deduped, "allowedTools", 100, 160)
	if err != nil {
		return nil, true, err
	}

	server.AllowedTools = normalized
	if _, err = a.configStore.db.Exec(
		`UPDATE mcp_servers SET config_json = ?, updated_at = ? WHERE id = ?`,
		mgmtJSON(mgmtMCPConfigFor(server)), mgmtNow(), serverID,
	); err != nil {
		return nil, true, err
	}
	if err = a.configStore.mgmtAudit("sync_tools", "mcp_server", serverID, []string{"allowedTools"}); err != nil {
		return nil, true, err
	}
	updated, _, err := a.configStore.mgmtMCPServer(serverID)
	if err != nil {
		return nil, true, err
	}
	return map[string]any{
		"ok":           true,
		"action":       "sync_tools",
		"source":       source,
		"serverId":     serverID,
		"count":        len(updated.AllowedTools),
		"allowedTools": updated.AllowedTools,
		"server":       updated,
	}, true, nil
}

func strPtr(v string) *string { return &v }
func intPtr(v int) *int       { return &v }
