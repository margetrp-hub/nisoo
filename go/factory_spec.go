package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"nisoo/runner"
)

const subscriptionsUsagePath = "/api/v1/subscriptions/usage"

// --- OpenFactory project factory/ spec & 9-row audit ------------------------

type factoryRoleSpec struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Path    string `json:"path"`
	Summary string `json:"summary,omitempty"`
}

type factoryWorkflowStep struct {
	Name   string   `json:"name"`
	By     string   `json:"by,omitempty"`
	Next   []string `json:"next,omitempty"`
	Asks   string   `json:"asks,omitempty"`
	Checks []string `json:"checks,omitempty"`
}

type factoryWorkflowSpec struct {
	ID                   string                `json:"id"`
	Name                 string                `json:"name"`
	Path                 string                `json:"path"`
	Steps                []factoryWorkflowStep `json:"steps"`
	RequiresSecondReview bool                  `json:"requiresSecondReview"`
	RequiresHumanMerge   bool                  `json:"requiresHumanMerge"`
}

type factoryAuditRow struct {
	ID       string `json:"id"`
	Station  string `json:"station"` // find | build | check | ship
	Label    string `json:"label"`
	Status   string `json:"status"` // pass | fail | asked
	Evidence string `json:"evidence,omitempty"`
	Note     string `json:"note,omitempty"`
}

type projectFactoryReport struct {
	Detected             bool                  `json:"detected"`
	RootPath             string                `json:"rootPath,omitempty"`
	Name                 string                `json:"name,omitempty"`
	Standard             string                `json:"standard,omitempty"`
	Roles                []factoryRoleSpec     `json:"roles"`
	Workflows            []factoryWorkflowSpec `json:"workflows"`
	Rows                 []factoryAuditRow     `json:"rows"`
	PassedCount          int                   `json:"passedCount"`
	TotalCount           int                   `json:"totalCount"`
	RequiresSecondReview bool                  `json:"requiresSecondReview"`
	DefaultReviewerRole  string                `json:"defaultReviewerRole,omitempty"`
	GitPushLocked        bool                  `json:"gitPushLocked"`
	CheckedAt            string                `json:"checkedAt"`
}

var factoryHeadingRe = regexp.MustCompile(`(?m)^##\s+(.+?)\s*$`)

func parseFactoryWorkflowMarkdown(id, relPath, raw string) factoryWorkflowSpec {
	spec := factoryWorkflowSpec{
		ID:    id,
		Name:  id,
		Path:  relPath,
		Steps: []factoryWorkflowStep{},
	}
	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "# ") {
			spec.Name = strings.TrimSpace(strings.TrimPrefix(trimmed, "# "))
			break
		}
	}
	matches := factoryHeadingRe.FindAllStringSubmatchIndex(raw, -1)
	if len(matches) == 0 {
		return spec
	}
	seenBuilders := map[string]bool{}
	seenReviewers := map[string]bool{}
	for i, loc := range matches {
		title := strings.TrimSpace(raw[loc[2]:loc[3]])
		bodyStart := loc[1]
		bodyEnd := len(raw)
		if i+1 < len(matches) {
			bodyEnd = matches[i+1][0]
		}
		body := raw[bodyStart:bodyEnd]
		step := factoryWorkflowStep{Name: title}
		for _, line := range strings.Split(body, "\n") {
			t := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "-"))
			t = strings.TrimSpace(strings.TrimPrefix(t, "*"))
			low := strings.ToLower(t)
			switch {
			case strings.HasPrefix(low, "by:"):
				step.By = strings.TrimSpace(t[3:])
			case strings.HasPrefix(low, "next:"):
				step.Next = append(step.Next, strings.TrimSpace(t[5:]))
			case strings.HasPrefix(low, "asks:"):
				step.Asks = strings.TrimSpace(t[5:])
			case strings.HasPrefix(low, "check:") || strings.HasPrefix(low, "checks:"):
				idx := strings.Index(t, ":")
				if idx >= 0 {
					step.Checks = append(step.Checks, strings.TrimSpace(t[idx+1:]))
				}
			}
		}
		lowName := strings.ToLower(step.Name)
		lowBy := strings.ToLower(step.By)
		if strings.Contains(lowName, "review") || strings.Contains(lowBy, "review") || strings.Contains(step.Name, "审") {
			seenReviewers[firstNonEmpty(lowBy, "reviewer")] = true
		} else if lowBy != "" {
			seenBuilders[lowBy] = true
		}
		if strings.Contains(strings.ToLower(step.Asks), "person") || strings.Contains(strings.ToLower(step.Asks), "human") || strings.Contains(step.Asks, "人") {
			spec.RequiresHumanMerge = true
		}
		spec.Steps = append(spec.Steps, step)
	}
	if len(seenReviewers) > 0 {
		for r := range seenReviewers {
			if !seenBuilders[r] || len(seenBuilders) == 0 {
				spec.RequiresSecondReview = true
				break
			}
		}
	}
	return spec
}

func readSmallTextFile(path string, maxBytes int64) (string, bool) {
	info, err := os.Lstat(path)
	if err != nil || info.IsDir() || (info.Mode()&os.ModeSymlink) != 0 || info.Size() > maxBytes {
		return "", false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	return string(raw), true
}

func firstSummaryLine(raw string) string {
	for _, line := range strings.Split(raw, "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "---") {
			continue
		}
		return truncateRunes(t, 120)
	}
	return ""
}

// InspectProjectFactory evaluates a local project folder against the OpenFactory
// plain-file factory standard (`factory/`, `AGENTS.md`, `.openfactory.json`, CI/tests).
func InspectProjectFactory(rootPath string) projectFactoryReport {
	report := projectFactoryReport{
		RootPath:      strings.TrimSpace(rootPath),
		Roles:         []factoryRoleSpec{},
		Workflows:     []factoryWorkflowSpec{},
		Rows:          []factoryAuditRow{},
		GitPushLocked: true,
		CheckedAt:     time.Now().UTC().Format(time.RFC3339),
	}
	root := report.RootPath
	if root == "" || !filepath.IsAbs(root) {
		return report
	}
	st, err := os.Stat(root)
	if err != nil || !st.IsDir() {
		return report
	}

	factoryDir := filepath.Join(root, "factory")
	if raw, ok := readSmallTextFile(filepath.Join(factoryDir, "factory.json"), 64<<10); ok {
		report.Detected = true
		var meta struct {
			Name     string `json:"name"`
			Standard string `json:"standard"`
		}
		if json.Unmarshal([]byte(raw), &meta) == nil {
			report.Name = strings.TrimSpace(meta.Name)
			report.Standard = strings.TrimSpace(meta.Standard)
		}
	}

	// Roles under factory/roles/*.md
	if entries, rErr := os.ReadDir(filepath.Join(factoryDir, "roles")); rErr == nil {
		report.Detected = true
		for _, ent := range entries {
			if ent.IsDir() || !strings.HasSuffix(strings.ToLower(ent.Name()), ".md") {
				continue
			}
			full := filepath.Join(factoryDir, "roles", ent.Name())
			raw, ok := readSmallTextFile(full, 64<<10)
			if !ok {
				continue
			}
			id := strings.TrimSuffix(ent.Name(), filepath.Ext(ent.Name()))
			name := id
			for _, line := range strings.Split(raw, "\n") {
				if strings.HasPrefix(strings.TrimSpace(line), "# ") {
					name = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "# "))
					break
				}
			}
			report.Roles = append(report.Roles, factoryRoleSpec{
				ID:      id,
				Name:    name,
				Path:    filepath.ToSlash(filepath.Join("factory", "roles", ent.Name())),
				Summary: firstSummaryLine(raw),
			})
		}
	}

	// Workflows under factory/workflows/*.md
	if entries, wErr := os.ReadDir(filepath.Join(factoryDir, "workflows")); wErr == nil {
		report.Detected = true
		for _, ent := range entries {
			if ent.IsDir() || !strings.HasSuffix(strings.ToLower(ent.Name()), ".md") {
				continue
			}
			full := filepath.Join(factoryDir, "workflows", ent.Name())
			raw, ok := readSmallTextFile(full, 128<<10)
			if !ok {
				continue
			}
			id := strings.TrimSuffix(ent.Name(), filepath.Ext(ent.Name()))
			wf := parseFactoryWorkflowMarkdown(id, filepath.ToSlash(filepath.Join("factory", "workflows", ent.Name())), raw)
			if wf.RequiresSecondReview {
				report.RequiresSecondReview = true
				for _, step := range wf.Steps {
					if strings.Contains(strings.ToLower(step.Name), "review") || strings.Contains(step.Name, "审") {
						report.DefaultReviewerRole = firstNonEmpty(step.By, "reviewer")
						break
					}
				}
			}
			report.Workflows = append(report.Workflows, wf)
		}
	}

	// Optional .openfactory.json answers
	answers := map[string]struct {
		Yes  string `json:"yes"`
		Skip string `json:"skip"`
		On   string `json:"on"`
	}{}
	if raw, ok := readSmallTextFile(filepath.Join(root, ".openfactory.json"), 64<<10); ok {
		var cfg struct {
			Answers map[string]struct {
				Yes  string `json:"yes"`
				Skip string `json:"skip"`
				On   string `json:"on"`
			} `json:"answers"`
		}
		if json.Unmarshal([]byte(raw), &cfg) == nil && cfg.Answers != nil {
			answers = cfg.Answers
		}
	}

	agentsMD, hasAgents := readSmallTextFile(filepath.Join(root, "AGENTS.md"), 256<<10)
	if !hasAgents {
		agentsMD, hasAgents = readSmallTextFile(filepath.Join(root, "CLAUDE.md"), 256<<10)
	}
	lowAgents := strings.ToLower(agentsMD)

	// Scan CI workflows for schedule, tests, and review.
	hasCI, hasScheduledCI, hasReviewCI := false, false, false
	ciEvidence := ""
	if entries, cErr := os.ReadDir(filepath.Join(root, ".github", "workflows")); cErr == nil {
		for _, ent := range entries {
			if ent.IsDir() {
				continue
			}
			ext := strings.ToLower(filepath.Ext(ent.Name()))
			if ext != ".yml" && ext != ".yaml" {
				continue
			}
			raw, ok := readSmallTextFile(filepath.Join(root, ".github", "workflows", ent.Name()), 128<<10)
			if !ok {
				continue
			}
			hasCI = true
			if ciEvidence == "" {
				ciEvidence = ".github/workflows/" + ent.Name()
			}
			low := strings.ToLower(raw)
			if strings.Contains(low, "schedule:") {
				hasScheduledCI = true
			}
			if strings.Contains(low, "review") {
				hasReviewCI = true
			}
		}
	}

	hasToolsConfig := false
	toolsEvidence := ""
	for _, rel := range []string{".mcp.json", ".cursor/mcp.json", "factory/extensions", "docs/BOUNDARIES.md"} {
		if _, err := os.Stat(filepath.Join(root, rel)); err == nil {
			hasToolsConfig = true
			toolsEvidence = rel
			break
		}
	}

	hasPrinciples := strings.Contains(lowAgents, "principle") || strings.Contains(agentsMD, "原则") || strings.Contains(agentsMD, "边界")
	principlesEvidence := ""
	if hasPrinciples {
		principlesEvidence = "AGENTS.md"
	} else {
		for _, rel := range []string{"docs/BOUNDARIES.md", "docs/PRINCIPLES.md", "SECURITY.md"} {
			if _, err := os.Stat(filepath.Join(root, rel)); err == nil {
				hasPrinciples = true
				principlesEvidence = rel
				break
			}
		}
	}

	hasSafety := strings.Contains(lowAgents, "ask first") || strings.Contains(lowAgents, "approval") || strings.Contains(agentsMD, "红线") || strings.Contains(agentsMD, "拍板") || strings.Contains(agentsMD, "禁止")
	hasSelfCheck := strings.Contains(lowAgents, "test") || strings.Contains(lowAgents, "verify") || strings.Contains(agentsMD, "验证") || hasCI
	hasFreshCopy := runner.IsGitRepo(root) && hasCI
	hasSecondReview := report.RequiresSecondReview || hasReviewCI || strings.Contains(lowAgents, "second review") || strings.Contains(agentsMD, "交叉审核")
	hasMergeRule := strings.Contains(lowAgents, "merge") || strings.Contains(agentsMD, "合并") || strings.Contains(agentsMD, "发布")
	for _, wf := range report.Workflows {
		if wf.RequiresHumanMerge {
			hasMergeRule = true
		}
	}

	addRow := func(id, station, label string, pass bool, evidence, missingNote string) {
		status := "fail"
		if pass {
			status = "pass"
		} else if ans, ok := answers[id]; ok && (strings.TrimSpace(ans.Yes) != "" || strings.TrimSpace(ans.Skip) != "") {
			status = "pass"
			evidence = ".openfactory.json"
			missingNote = firstNonEmpty(strings.TrimSpace(ans.Yes), strings.TrimSpace(ans.Skip))
		} else if id == "upkeep" || id == "tools" {
			status = "asked"
		}
		report.Rows = append(report.Rows, factoryAuditRow{
			ID:       id,
			Station:  station,
			Label:    label,
			Status:   status,
			Evidence: evidence,
			Note:     missingNote,
		})
	}

	addRow("upkeep", "find", "定期自查巡检", hasScheduledCI, ciEvidence, "未发现定时 CI 巡检，可在 .openfactory.json 登记外部排期")
	addRow("tools", "find", "工具上下文可见", hasToolsConfig, toolsEvidence, "未检测到仓库级 MCP 或扩展配置")
	addRow("principles", "build", "产品与安全原则", hasPrinciples, principlesEvidence, "建议在 AGENTS.md 或 docs/BOUNDARIES.md 明确边界与原则")
	addRow("instructions", "build", "真指令文档", hasAgents, "AGENTS.md", "缺少 AGENTS.md")
	addRow("safety", "build", "安全放行与高危拦截", hasSafety, "AGENTS.md", "建议注明需人工拍板的高危动作")
	addRow("fresh-copy", "build", "净拷贝可构建", hasFreshCopy, ciEvidence, "需 Git 仓库 + 干净环境 CI 验证")
	addRow("self-check", "check", "改动端到端自检", hasSelfCheck, firstNonEmpty(ciEvidence, "AGENTS.md"), "建议定义一键 verify/test 命令")
	addRow("second-review", "check", "二号模型交叉审核", hasSecondReview, "factory/workflows", "建议在 factory/workflows 配置独立 reviewer 复核")
	addRow("merge", "ship", "人工合并拍板规则", hasMergeRule, "factory/workflows", "建议明确谁有权批准最终合并")

	report.TotalCount = len(report.Rows)
	for _, row := range report.Rows {
		if row.Status == "pass" {
			report.PassedCount++
		}
	}
	return report
}

func (a *AgentRuntime) handleProjectFactory(w http.ResponseWriter, r *http.Request, proj workspaceProject) error {
	if r.Method != http.MethodGet {
		return mgmtMethodNotAllowed()
	}
	report := InspectProjectFactory(proj.RootPath)
	if report.Name == "" {
		report.Name = proj.Name
	}
	mgmtWriteData(w, http.StatusOK, report)
	return nil
}

// --- Multi-Account Subscription Usage Reader (/api/v1/subscriptions/usage) ---

type subscriptionUsageAccount struct {
	ID              string  `json:"id"`
	Name            string  `json:"name"`
	Source          string  `json:"source"` // openfactory_snapshot | nisoo_provider | native_cli
	Status          string  `json:"status"` // active | detected | idle
	Tokens5h        int64   `json:"tokens5h"`
	Tokens7d        int64   `json:"tokens7d"`
	EstimatedCost7d float64 `json:"estimatedCost7d"`
	RequestCount7d  int     `json:"requestCount7d"`
	LastModel       string  `json:"lastModel,omitempty"`
	PaceNote        string  `json:"paceNote,omitempty"`
}

type openFactoryUsageFile struct {
	Version    int  `json:"version"`
	Incomplete bool `json:"incomplete"`
	Days       []struct {
		Day     string `json:"day"`
		Model   string `json:"model"`
		Project string `json:"project"`
		Input   int64  `json:"input"`
		Cached  int64  `json:"cached"`
		Output  int64  `json:"output"`
	} `json:"days"`
}

func readOpenFactoryUsageSnapshots() []subscriptionUsageAccount {
	base := strings.TrimSpace(os.Getenv("OPENFACTORY_HOME"))
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return nil
		}
		base = filepath.Join(home, ".openfactory")
	}
	usageDir := filepath.Join(base, "usage")
	entries, err := os.ReadDir(usageDir)
	if err != nil {
		return nil
	}
	cutoff7d := time.Now().AddDate(0, 0, -7).Format("2006-01-02")
	today := time.Now().Format("2006-01-02")
	out := make([]subscriptionUsageAccount, 0, len(entries))
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(strings.ToLower(ent.Name()), ".json") {
			continue
		}
		full := filepath.Join(usageDir, ent.Name())
		raw, ok := readSmallTextFile(full, 1<<20)
		if !ok {
			continue
		}
		var doc openFactoryUsageFile
		if json.Unmarshal([]byte(raw), &doc) != nil || doc.Version != 1 {
			continue
		}
		name := strings.TrimSuffix(ent.Name(), filepath.Ext(ent.Name()))
		var tToday, t7d int64
		lastModel := ""
		for _, d := range doc.Days {
			if d.Input < 0 || d.Cached < 0 || d.Output < 0 {
				continue
			}
			sum := d.Input + d.Cached + d.Output
			if d.Day >= cutoff7d {
				t7d += sum
				if d.Model != "" {
					lastModel = d.Model
				}
			}
			if d.Day == today {
				tToday += sum
			}
		}
		status := "idle"
		if t7d > 0 {
			status = "active"
		}
		note := "本机 OpenFactory 统计"
		if doc.Incomplete {
			note = "部分请求未回报用量"
		}
		out = append(out, subscriptionUsageAccount{
			ID:        "of:" + name,
			Name:      name,
			Source:    "openfactory_snapshot",
			Status:    status,
			Tokens5h:  tToday,
			Tokens7d:  t7d,
			LastModel: lastModel,
			PaceNote:  note,
		})
	}
	return out
}

func (a *AgentRuntime) handleSubscriptionsUsage(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodGet {
		return mgmtMethodNotAllowed()
	}
	w.Header().Set("Cache-Control", "no-store")
	ctx := r.Context()

	accounts := make([]subscriptionUsageAccount, 0, 12)
	var total5h, total7d int64

	// 1. OpenFactory local usage snapshots (~/.openfactory/usage/*.json), zero secrets.
	for _, acc := range readOpenFactoryUsageSnapshots() {
		accounts = append(accounts, acc)
		total5h += acc.Tokens5h
		total7d += acc.Tokens7d
	}

	// 2. Nisoo local model_usage_events grouped by provider (last 5h & last 7d).
	if a != nil && a.configStore != nil && a.configStore.db != nil {
		cutoff7d := time.Now().UTC().Add(-7 * 24 * time.Hour).Format(time.RFC3339)
		cutoff5h := time.Now().UTC().Add(-5 * time.Hour).Format(time.RFC3339)
		rows, err := a.configStore.db.QueryContext(ctx, `
			SELECT
				COALESCE(NULLIF(TRIM(provider), ''), 'default') AS prov,
				COALESCE(SUM(CASE WHEN created_at >= ? THEN total_tokens ELSE 0 END), 0) AS tok5h,
				COALESCE(SUM(total_tokens), 0) AS tok7d,
				COALESCE(SUM(estimated_cost), 0) AS cost7d,
				COUNT(*) AS reqs,
				COALESCE(MAX(model), '') AS last_model
			FROM model_usage_events
			WHERE created_at >= ?
			GROUP BY prov
			ORDER BY tok7d DESC, prov ASC
			LIMIT 24
		`, cutoff5h, cutoff7d)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var acc subscriptionUsageAccount
				if rows.Scan(&acc.Name, &acc.Tokens5h, &acc.Tokens7d, &acc.EstimatedCost7d, &acc.RequestCount7d, &acc.LastModel) == nil {
					acc.ID = "provider:" + acc.Name
					acc.Source = "nisoo_provider"
					acc.Status = "active"
					if acc.Tokens5h == 0 && acc.Tokens7d == 0 {
						acc.Status = "idle"
					}
					if acc.Tokens5h > 0 {
						acc.PaceNote = "近 5 小时活跃"
					} else {
						acc.PaceNote = "近 7 天有调用"
					}
					accounts = append(accounts, acc)
					total5h += acc.Tokens5h
					total7d += acc.Tokens7d
				}
			}
		}
	}

	// 3. Local detected CLI subscriptions (non-blocking binary probe only, never touches secrets).
	seenNames := map[string]bool{}
	for _, acc := range accounts {
		seenNames[strings.ToLower(acc.Name)] = true
	}
	if localAssistantRequest(r) {
		var fallback string
		if a != nil && a.configStore != nil && a.configStore.dbPath != "" && a.configStore.dbPath != ":memory:" {
			fallback, _ = filepath.Abs(filepath.Dir(a.configStore.dbPath))
		}
		cliItems := runner.Inspect(ctx, false, fallback)
		if codync := runner.InspectCodync(ctx, false); codync.Status != "missing" {
			cliItems = append(cliItems, codync)
		}
		for _, item := range cliItems {
			if item.Status == "missing" || seenNames[strings.ToLower(item.ID)] {
				continue
			}
			accounts = append(accounts, subscriptionUsageAccount{
				ID:       "cli:" + item.ID,
				Name:     item.ID,
				Source:   "native_cli",
				Status:   "detected",
				PaceNote: "本机订阅引擎就绪（" + item.Protocol + "）",
			})
		}
	}

	sort.SliceStable(accounts, func(i, j int) bool {
		if accounts[i].Tokens7d != accounts[j].Tokens7d {
			return accounts[i].Tokens7d > accounts[j].Tokens7d
		}
		return accounts[i].Name < accounts[j].Name
	})

	mgmtWriteData(w, http.StatusOK, map[string]any{
		"accounts":      accounts,
		"totalTokens5h": total5h,
		"totalTokens7d": total7d,
		"checkedAt":     time.Now().UTC().Format(time.RFC3339),
	})
	return nil
}
