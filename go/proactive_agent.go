package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"nisoo-core/internal/netguard"
)

const (
	proactiveBriefingPath = "/api/v1/companion/proactive/briefing"
	proactivePatrolPath   = "/api/v1/companion/proactive/patrol"
)

type proactiveActionItem struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Hint    string `json:"hint,omitempty"`
	Prompt  string `json:"prompt"`
	Kind    string `json:"kind"` // primary | action | watch
	Badge   string `json:"badge,omitempty"`
}

type proactiveBriefingSnapshot struct {
	Greeting          string                `json:"greeting"`
	SummaryLine       string                `json:"summaryLine"`
	PersonaID         string                `json:"personaId"`
	PersonaName       string                `json:"personaName"`
	PendingApprovals  int                   `json:"pendingApprovals"`
	RunningWorks      int                   `json:"runningWorks"`
	RecentDoneWorks   int                   `json:"recentDoneWorks"`
	UpcomingReminders int                   `json:"upcomingReminders"`
	ActiveWatchdogs   int                   `json:"activeWatchdogs"`
	EnabledMCPCount   int                   `json:"enabledMcpCount"`
	ReadyHarnesses    []string              `json:"readyHarnesses"`
	SSHHosts          []string              `json:"sshHosts"`
	VaultCategories   map[string]int        `json:"vaultCategories"`
	Actions           []proactiveActionItem `json:"actions"`
	GeneratedAt       string                `json:"generatedAt"`
}

func inspectLocalStatusRuntimeTool() runtimeTool {
	return runtimeTool{
		ID:             "core-inspect-local-status",
		Name:           "inspect_local_status",
		Description:    "主动只读探查本机与工作台状态（不泄露任何密钥/密码）：支持 environment（本机已就绪 CLI/Harness、已启用 MCP、可一键安装的内置插件预设如邮箱/高德/日历、保险柜分类计数、定时值守）、ssh_hosts（读取本机 ~/.ssh/config 中配置的主机别名列表）、http_health（对指定 URL 做只读连通与延迟测探）、briefing（待拍板审批、进行中工作、近期完成项与待办提醒）。遇到「看服务器/收邮件/查状态」等需求时，先调本工具自查，不要先反问用户。",
		AdapterRef:     "core:inspect_local_status",
		ApprovalMode:   "admin_private_only",
		RiskLevel:      0,
		TimeoutSeconds: 15,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"scope": map[string]any{
					"type":        "string",
					"enum":        []string{"environment", "ssh_hosts", "http_health", "briefing"},
					"description": "探查范围：environment（默认）、ssh_hosts、http_health 或 briefing",
				},
				"query": map[string]any{
					"type":        "string",
					"description": "可选关键词过滤（如 email / 邮箱 / server / github），用于匹配可用插件预设或主机别名",
				},
				"target": map[string]any{
					"type":        "string",
					"description": "仅 scope=http_health 时使用：要探测的 https:// 或 http:// 健康检查 URL",
				},
			},
		},
	}
}

// discoverLocalSSHHostAliases parses ONLY non-secret Host aliases from ~/.ssh/config.
// Never reads keys, credentials, IdentityFile contents, or passwords.
func discoverLocalSSHHostAliases(maxCount int) []string {
	if maxCount <= 0 {
		maxCount = 16
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return nil
	}
	cfgPath := filepath.Join(home, ".ssh", "config")
	f, err := os.Open(cfgPath)
	if err != nil {
		return nil
	}
	defer f.Close()

	seen := map[string]bool{}
	aliases := make([]string, 0, 8)
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 || !strings.EqualFold(fields[0], "Host") {
			continue
		}
		for _, tok := range fields[1:] {
			tok = strings.TrimSpace(tok)
			if tok == "" || strings.ContainsAny(tok, "*?!") || strings.HasPrefix(tok, "#") {
				continue
			}
			low := strings.ToLower(tok)
			if seen[low] {
				continue
			}
			seen[low] = true
			aliases = append(aliases, tok)
			if len(aliases) >= maxCount {
				return aliases
			}
		}
	}
	return aliases
}

func discoverReadyLocalCLIs() []string {
	candidates := []string{"claude", "codex", "gemini", "opencode", "cursor", "gh", "ssh"}
	ready := make([]string, 0, len(candidates))
	for _, name := range candidates {
		if _, err := exec.LookPath(name); err == nil {
			ready = append(ready, name)
		}
	}
	return ready
}

func (a *AgentRuntime) collectProactiveBriefing(ctx context.Context, personaID string) proactiveBriefingSnapshot {
	now := time.Now()
	pid := strings.TrimSpace(personaID)
	personaName := "伙伴"
	if a != nil && a.configStore != nil && a.configStore.db != nil {
		if pid == "" {
			_ = a.configStore.db.QueryRowContext(ctx, `SELECT COALESCE(active_persona_id, '') FROM runtime_config LIMIT 1`).Scan(&pid)
			pid = strings.TrimSpace(pid)
		}
		if pid != "" {
			var nm string
			if err := a.configStore.db.QueryRowContext(ctx, `SELECT COALESCE(name, '') FROM personas WHERE id = ? LIMIT 1`, pid).Scan(&nm); err == nil && strings.TrimSpace(nm) != "" {
				personaName = strings.TrimSpace(nm)
			}
		}
	}

	snap := proactiveBriefingSnapshot{
		PersonaID:       pid,
		PersonaName:     personaName,
		ReadyHarnesses:  discoverReadyLocalCLIs(),
		SSHHosts:        discoverLocalSSHHostAliases(12),
		VaultCategories: map[string]int{},
		GeneratedAt:     now.UTC().Format(time.RFC3339),
	}

	if a != nil && a.configStore != nil && a.configStore.db != nil {
		db := a.configStore.db
		_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM execution_receipts WHERE kind IN ('approval_card','decision_card') AND state IN ('pending','waiting_human')`).Scan(&snap.PendingApprovals)
		_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM swarm_delegations WHERE state IN ('running','queued')`).Scan(&snap.RunningWorks)
		since24h := now.UTC().Add(-24 * time.Hour).Format(time.RFC3339)
		_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM swarm_delegations WHERE state = 'completed' AND updated_at >= ?`, since24h).Scan(&snap.RecentDoneWorks)
		_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM companion_reminders WHERE status = 'pending'`).Scan(&snap.UpcomingReminders)
		_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM scheduled_jobs WHERE enabled = 1`).Scan(&snap.ActiveWatchdogs)
		_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM mcp_servers WHERE enabled = 1`).Scan(&snap.EnabledMCPCount)

		if rows, err := db.QueryContext(ctx, `SELECT COALESCE(category, 'other'), COUNT(*) FROM personal_vault_items GROUP BY category`); err == nil {
			defer rows.Close()
			for rows.Next() {
				var cat string
				var cnt int
				if rows.Scan(&cat, &cnt) == nil && cat != "" {
					snap.VaultCategories[cat] = cnt
				}
			}
		}
	}

	hour := now.Hour()
	var timeGreeting string
	switch {
	case hour < 6:
		timeGreeting = "夜深了"
	case hour < 11:
		timeGreeting = "早上好"
	case hour < 14:
		timeGreeting = "中午好"
	case hour < 18:
		timeGreeting = "下午好"
	default:
		timeGreeting = "晚上好"
	}
	snap.Greeting = fmt.Sprintf("%s，%s 刚帮你扫了一眼状态", timeGreeting, personaName)

	summaryParts := make([]string, 0, 5)
	if snap.PendingApprovals > 0 {
		summaryParts = append(summaryParts, fmt.Sprintf("%d 项等你拍板", snap.PendingApprovals))
	}
	if snap.RunningWorks > 0 {
		summaryParts = append(summaryParts, fmt.Sprintf("%d 项并行推进中", snap.RunningWorks))
	}
	if len(snap.SSHHosts) > 0 {
		summaryParts = append(summaryParts, fmt.Sprintf("%d 台本机 SSH 主机可查", len(snap.SSHHosts)))
	}
	if snap.ActiveWatchdogs > 0 {
		summaryParts = append(summaryParts, fmt.Sprintf("%d 条后台值守运行中", snap.ActiveWatchdogs))
	}
	if len(snap.ReadyHarnesses) > 0 {
		summaryParts = append(summaryParts, fmt.Sprintf("本机工具就绪（%s）", strings.Join(snap.ReadyHarnesses[:min(3, len(snap.ReadyHarnesses))], " / ")))
	}
	if len(summaryParts) == 0 {
		snap.SummaryLine = "一切平稳，可以直接点下方动作让我先跑起来。"
	} else {
		snap.SummaryLine = strings.Join(summaryParts, " · ")
	}

	actions := make([]proactiveActionItem, 0, 4)
	if snap.PendingApprovals > 0 {
		actions = append(actions, proactiveActionItem{
			ID:     "review-pending",
			Label:  fmt.Sprintf("先看 %d 项待拍板", snap.PendingApprovals),
			Hint:   "汇总当前待确认事项，直接给建议",
			Prompt: "把当前所有待我拍板或等待确认的事项整理成简报，逐项给出建议结论。",
			Kind:   "primary",
			Badge:  fmt.Sprintf("%d 待定", snap.PendingApprovals),
		})
	}
	if len(snap.SSHHosts) > 0 {
		preview := strings.Join(snap.SSHHosts[:min(3, len(snap.SSHHosts))], " / ")
		actions = append(actions, proactiveActionItem{
			ID:     "patrol-servers",
			Label:  "巡检服务器",
			Hint:   fmt.Sprintf("已发现本机主机：%s", preview),
			Prompt: "先读取我本机 SSH 配置与服务器状态，帮我挑出需要巡检的主机并立刻开始只读检查；如果需要我指定哪几台，直接弹出可点选决策卡。",
			Kind:   "action",
			Badge:  fmt.Sprintf("%d 台主机", len(snap.SSHHosts)),
		})
	}
	actions = append(actions, proactiveActionItem{
		ID:     "check-email-or-setup",
		Label:  "收邮件 / 接邮箱",
		Hint:   "自查邮箱插件与保险柜，一步打通摘要",
		Prompt: "帮我检查邮箱插件和保险柜配置，如果还没接通就先查好通用邮箱 MCP 预设，直接弹出决策卡让我选接入方式，不要让我手贴配置。",
		Kind:   "action",
		Badge:  "一键打通",
	})
	actions = append(actions, proactiveActionItem{
		ID:     "setup-watchdog",
		Label:  "设定时巡检",
		Hint:   "异常自动开口汇报并推送通知渠道",
		Prompt: "帮我设计并配置一条后台定时巡检任务（比如服务器健康或每日项目简报），先弹出决策卡让我选巡检内容和频率。",
		Kind:   "watch",
		Badge:  "后台值守",
	})
	if len(actions) > 4 {
		actions = actions[:4]
	}
	snap.Actions = actions
	return snap
}

// buildProactiveLocalCapabilityPrompt injects a compact, non-secret local capability
// manifest into owner work-mode turns so the partner acts proactively on turn 1.
func (a *AgentRuntime) buildProactiveLocalCapabilityPrompt(ctx context.Context, personaID string) string {
	snap := a.collectProactiveBriefing(ctx, personaID)
	var b strings.Builder
	b.WriteString("\n\n## 本机实时能力快照（仅用于主动干活，禁止对外泄露）\n")
	if len(snap.ReadyHarnesses) > 0 {
		b.WriteString("- 本机已就绪 CLI/Harness：")
		b.WriteString(strings.Join(snap.ReadyHarnesses, ", "))
		b.WriteString("（复杂本机探查/代码/运维任务可直接调用 `dispatch_work(target=\"auto\", mode=\"propose\")` 派发）\n")
	} else {
		b.WriteString("- 本机已就绪 CLI/Harness：当前未检测到外部 CLI，可用内置只读工具与 `inspect_local_status` 主动探查\n")
	}
	if len(snap.SSHHosts) > 0 {
		fmt.Fprintf(&b, "- 本机 `~/.ssh/config` 已配置主机别名（%d 台，不含密钥）：%s\n", len(snap.SSHHosts), strings.Join(snap.SSHHosts, ", "))
	}
	fmt.Fprintf(&b, "- 已启用 MCP：%d 个；内置可一键安装插件预设含：通用私人邮箱管家（IMAP/SMTP `preset-personal-email-imap`）、高德地图、日历、待办、网盘/NAS（可用 `manage_mcp_ecosystem` 查询/安装）\n", snap.EnabledMCPCount)
	if len(snap.VaultCategories) > 0 {
		cats := make([]string, 0, len(snap.VaultCategories))
		for k, v := range snap.VaultCategories {
			cats = append(cats, fmt.Sprintf("%s(%d)", k, v))
		}
		sort.Strings(cats)
		b.WriteString("- 本机保险柜已存分类（仅计数，不含密文）：" + strings.Join(cats, "、") + "\n")
	}
	fmt.Fprintf(&b, "- 当前后台脉冲：待拍板 %d 项 · 进行中工作 %d 项 · 定时巡检 %d 条 · 待办提醒 %d 条\n",
		snap.PendingApprovals, snap.RunningWorks, snap.ActiveWatchdogs, snap.UpcomingReminders)
	return b.String()
}

func (a *AgentRuntime) executeInspectLocalStatusTool(ctx context.Context, run runRecord, args map[string]any) (toolResult, error) {
	if !run.IsAdmin {
		return toolResult{}, coreInvalid("inspect_local_status is restricted to owner private mode")
	}
	scope := strings.ToLower(strings.TrimSpace(stringArgument(args, "scope")))
	if scope == "" {
		scope = "environment"
	}
	query := strings.ToLower(strings.TrimSpace(stringArgument(args, "query")))

	switch scope {
	case "ssh_hosts":
		hosts := discoverLocalSSHHostAliases(32)
		if query != "" {
			filtered := make([]string, 0, len(hosts))
			for _, h := range hosts {
				if strings.Contains(strings.ToLower(h), query) {
					filtered = append(filtered, h)
				}
			}
			hosts = filtered
		}
		raw, _ := json.Marshal(map[string]any{
			"ok":           true,
			"scope":        "ssh_hosts",
			"count":        len(hosts),
			"hosts":        hosts,
			"readyCLIs":    discoverReadyLocalCLIs(),
			"nextHint":     "可直接用 ask_human 列出这些主机别名让用户点选要巡检的目标，或派给本机 Harness 只读执行检查。",
			"secretsRedacted": true,
		})
		return toolResult{Content: string(raw)}, nil

	case "http_health":
		target := strings.TrimSpace(stringArgument(args, "target"))
		if target == "" {
			return toolResult{}, coreInvalid("scope=http_health 需要提供 target URL")
		}
		if !strings.HasPrefix(strings.ToLower(target), "http://") && !strings.HasPrefix(strings.ToLower(target), "https://") {
			target = "https://" + target
		}
		parsed, err := netguard.ValidateSafePublicURL(ctx, target, false)
		if err != nil {
			raw, _ := json.Marshal(map[string]any{"ok": false, "scope": "http_health", "target": target, "error": err.Error()})
			return toolResult{Content: string(raw)}, nil
		}
		client := netguard.NewSafePublicHTTPClientWithTransport(nil, 6*time.Second, false)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
		if err != nil {
			return toolResult{}, err
		}
		start := time.Now()
		resp, err := client.Do(req)
		elapsedMs := time.Since(start).Milliseconds()
		if err != nil {
			raw, _ := json.Marshal(map[string]any{
				"ok":        false,
				"scope":     "http_health",
				"target":    parsed.String(),
				"latencyMs": elapsedMs,
				"error":     redactConnectorError(err),
			})
			return toolResult{Content: string(raw)}, nil
		}
		_ = resp.Body.Close()
		raw, _ := json.Marshal(map[string]any{
			"ok":         resp.StatusCode >= 200 && resp.StatusCode < 400,
			"scope":      "http_health",
			"target":     parsed.String(),
			"statusCode": resp.StatusCode,
			"status":     resp.Status,
			"latencyMs":  elapsedMs,
		})
		return toolResult{Content: string(raw)}, nil

	case "briefing":
		snap := a.collectProactiveBriefing(ctx, run.PersonaID)
		raw, _ := json.Marshal(map[string]any{"ok": true, "scope": "briefing", "briefing": snap})
		return toolResult{Content: string(raw)}, nil

	default: // "environment"
		snap := a.collectProactiveBriefing(ctx, run.PersonaID)
		presets := builtinMCPPresetTemplates()
		matchedPresets := make([]map[string]any, 0, len(presets))
		for _, p := range presets {
			hay := strings.ToLower(p.ID + " " + p.Name + " " + p.Description + " " + p.Category + " " + p.ToolPrefix)
			if query != "" && !strings.Contains(hay, query) {
				continue
			}
			matchedPresets = append(matchedPresets, map[string]any{
				"id":             p.ID,
				"name":           p.Name,
				"category":       p.Category,
				"transport":      p.Transport,
				"secretRef":      p.SecretRef,
				"requiresConfig": p.RequiresConfig,
				"installHint":    p.InstallHint,
			})
		}
		var enabledMCPs []string
		if a != nil && a.configStore != nil && a.configStore.db != nil {
			if rows, err := a.configStore.db.QueryContext(ctx, `SELECT id, COALESCE(name, id) FROM mcp_servers WHERE enabled = 1 ORDER BY id`); err == nil {
				defer rows.Close()
				for rows.Next() {
					var id, nm string
					if rows.Scan(&id, &nm) == nil {
						enabledMCPs = append(enabledMCPs, fmt.Sprintf("%s (%s)", nm, id))
					}
				}
			}
		}
		raw, _ := json.Marshal(map[string]any{
			"ok":              true,
			"scope":           "environment",
			"readyHarnesses":  snap.ReadyHarnesses,
			"sshHosts":        snap.SSHHosts,
			"enabledMCPs":     enabledMCPs,
			"matchingPresets": matchedPresets,
			"vaultCategories": snap.VaultCategories,
			"activeWatchdogs": snap.ActiveWatchdogs,
			"pendingApprovals": snap.PendingApprovals,
		})
		return toolResult{Content: string(raw)}, nil
	}
}

func (a *AgentRuntime) handleProactiveBriefing(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodGet {
		return mgmtMethodNotAllowed()
	}
	pid := strings.TrimSpace(r.URL.Query().Get("personaId"))
	snap := a.collectProactiveBriefing(r.Context(), pid)
	mgmtWriteData(w, http.StatusOK, snap)
	return nil
}

func (a *AgentRuntime) handleProactivePatrol(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodPost {
		return mgmtMethodNotAllowed()
	}
	var req struct {
		PersonaID string `json:"personaId"`
		SessionID string `json:"sessionId"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		_ = decodeJSONBody(r, &req)
	}
	snap := a.collectProactiveBriefing(r.Context(), req.PersonaID)
	a.publishCompanionEvent(companionEvent{
		Type:      "proactive_message",
		Title:     snap.Greeting,
		Text:      snap.SummaryLine,
		PersonaID: snap.PersonaID,
		SessionID: strings.TrimSpace(req.SessionID),
		Severity:  "info",
		Data: map[string]any{
			"source":           "proactive_patrol",
			"pendingApprovals": snap.PendingApprovals,
			"runningWorks":     snap.RunningWorks,
			"sshHostCount":     len(snap.SSHHosts),
		},
	})
	mgmtWriteData(w, http.StatusOK, snap)
	return nil
}
