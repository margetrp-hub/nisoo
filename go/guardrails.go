package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	toolboxGuardrailsPath   = "/api/v1/toolbox/guardrails"
	toolboxHistoryAuditPath = "/api/v1/toolbox/history-audit"
	toolboxDistillRulesPath = "/api/v1/toolbox/distill-rules"
	toolboxAdoptRulePath    = "/api/v1/toolbox/rules/adopt"
	toolboxPresetsPath      = "/api/v1/toolbox/presets"
	toolboxGuardrailsKey       = "nisoo_guardrails_v1"
	legacyToolboxGuardrailsKey = "nisoo_theo_guardrails_v1"
	sixMonthsRetentionDays  = 180
)

type guardrailsConfig struct {
	ChallengerReviewEnabled bool   `json:"challengerReviewEnabled"`
	StopLossZeroGainRounds  int    `json:"stopLossZeroGainRounds"`
	MeasureBeforePropose    bool   `json:"measureBeforePropose"`
	HighRiskApprovalGate    bool   `json:"highRiskApprovalGate"`
	UpdatedAt               string `json:"updatedAt,omitempty"`
}

func defaultGuardrails() guardrailsConfig {
	return guardrailsConfig{
		ChallengerReviewEnabled: true,
		StopLossZeroGainRounds:  2,
		MeasureBeforePropose:    true,
		HighRiskApprovalGate:    true,
	}
}

type historyToolAuditItem struct {
	ToolID         string `json:"toolId"`
	Label          string `json:"label"`
	RootPath       string `json:"rootPath"`
	Exists         bool   `json:"exists"`
	SessionCount   int    `json:"sessionCount"`
	OldestAt       string `json:"oldestAt,omitempty"`
	NewestAt       string `json:"newestAt,omitempty"`
	RetentionDays  int    `json:"retentionDays"`
	MeetsSixMonths bool   `json:"meetsSixMonths"`
	Status         string `json:"status"` // healthy | short_retention | missing
	Recommendation string `json:"recommendation"`
}

type distilledRuleCandidate struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	Occurrences  int    `json:"occurrences"`
	RiskLevel    string `json:"riskLevel"`   // high | medium | low
	ImpactLevel  string `json:"impactLevel"` // high | medium | low
	Source       string `json:"source"`
	Evidence     string `json:"evidence"`
	ProposedRule string `json:"proposedRule"`
}

type toolboxPresetItem struct {
	ID          string `json:"id"`
	Tag         string `json:"tag"`
	Title       string `json:"title"`
	Summary     string `json:"summary"`
	RiskLevel   string `json:"riskLevel"`
	ImpactLevel string `json:"impactLevel"`
	Prompt      string `json:"prompt"`
}

func (a *AgentRuntime) ensureToolboxSettingsSchema(ctx context.Context) error {
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return fmt.Errorf("config store unavailable")
	}
	_, err := a.configStore.db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS toolbox_settings (
	key TEXT PRIMARY KEY,
	value_json TEXT NOT NULL,
	updated_at TEXT NOT NULL
);`)
	return err
}

func (a *AgentRuntime) loadGuardrails(ctx context.Context) guardrailsConfig {
	cfg := defaultGuardrails()
	if err := a.ensureToolboxSettingsSchema(ctx); err != nil {
		return cfg
	}
	var raw string
	var updatedAt string
	err := a.configStore.readOrPrimaryDB().QueryRowContext(ctx,
		`SELECT value_json, updated_at FROM toolbox_settings WHERE key=?`, toolboxGuardrailsKey).Scan(&raw, &updatedAt)
	if err != nil {
		err = a.configStore.readOrPrimaryDB().QueryRowContext(ctx,
			`SELECT value_json, updated_at FROM toolbox_settings WHERE key=?`, legacyToolboxGuardrailsKey).Scan(&raw, &updatedAt)
	}
	if err != nil {
		return cfg
	}
	if jErr := json.Unmarshal([]byte(raw), &cfg); jErr != nil {
		return defaultGuardrails()
	}
	if cfg.StopLossZeroGainRounds < 1 {
		cfg.StopLossZeroGainRounds = 1
	}
	if cfg.StopLossZeroGainRounds > 5 {
		cfg.StopLossZeroGainRounds = 5
	}
	if cfg.UpdatedAt == "" {
		cfg.UpdatedAt = updatedAt
	}
	return cfg
}

func (a *AgentRuntime) saveGuardrailsConfig(ctx context.Context, cfg guardrailsConfig) (guardrailsConfig, error) {
	if err := a.ensureToolboxSettingsSchema(ctx); err != nil {
		return cfg, err
	}
	if cfg.StopLossZeroGainRounds < 1 {
		cfg.StopLossZeroGainRounds = 1
	}
	if cfg.StopLossZeroGainRounds > 5 {
		cfg.StopLossZeroGainRounds = 5
	}
	cfg.UpdatedAt = mgmtNow()
	raw, err := json.Marshal(cfg)
	if err != nil {
		return cfg, err
	}
	_, err = a.configStore.db.ExecContext(ctx, `
		INSERT INTO toolbox_settings(key, value_json, updated_at) VALUES(?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value_json=excluded.value_json, updated_at=excluded.updated_at`,
		toolboxGuardrailsKey, string(raw), cfg.UpdatedAt)
	return cfg, err
}

// formatTheoGuardrailHint injects active Theo workflow guardrails into background swarm / reviewer delegations.
func (a *AgentRuntime) formatTheoGuardrailHint(ctx context.Context, targetAgent string) string {
	cfg := a.loadGuardrails(ctx)
	lines := []string{}
	low := strings.ToLower(strings.TrimSpace(targetAgent))
	isReviewer := strings.Contains(low, "review") || strings.Contains(low, "audit") || strings.Contains(low, "challenger") || strings.Contains(low, "复核")
	if cfg.ChallengerReviewEnabled {
		if isReviewer {
			lines = append(lines, "[独立复核模式] 你的职责是逐条核查发现项与冗余改动，对照入口/配置/构建脚本验证代码必要性，拒绝无收益冗余代码。")
		} else {
			lines = append(lines, "[可复核要求] 输出须经独立复核模型交叉验证，避免无意义封装、重复注释或无法失败的假测试。")
		}
	}
	if cfg.MeasureBeforePropose {
		lines = append(lines, "[先测后改] 提出优化或性能结论前必须先给出实测基线与前后对比数据；无数据不立论。")
	}
	if cfg.StopLossZeroGainRounds > 0 {
		lines = append(lines, fmt.Sprintf("[自动止损] 连续 %d 轮没有值得交付的实质收益时立即停止并汇总，不空转耗 Token。", cfg.StopLossZeroGainRounds))
	}
	if cfg.HighRiskApprovalGate {
		lines = append(lines, "[高危审批门] 涉及删除代码/测试/数据、计费、认证、迁移或合并/推送 main 的动作一律暂停，标注「收益等级 + 风险等级（高/中/低）」送右侧看板等人工确认。")
	}
	return strings.Join(lines, "\n")
}

func scanDirectoryFootprint(root string, maxEntries int) (exists bool, count int, oldest time.Time, newest time.Time) {
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return false, 0, time.Time{}, time.Time{}
	}
	exists = true
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if p == root {
			return nil
		}
		if d.IsDir() {
			name := strings.ToLower(d.Name())
			if name == ".git" || name == "node_modules" || name == ".system_generated" {
				return filepath.SkipDir
			}
			// Top-level directories in brain/projects can also represent sessions
			rel, relErr := filepath.Rel(root, p)
			if relErr == nil && !strings.Contains(filepath.ToSlash(rel), "/") {
				if fi, fErr := d.Info(); fErr == nil {
					mt := fi.ModTime().UTC()
					count++
					if oldest.IsZero() || mt.Before(oldest) {
						oldest = mt
					}
					if newest.IsZero() || mt.After(newest) {
						newest = mt
					}
				}
			}
			return nil
		}
		ext := strings.ToLower(filepath.Ext(d.Name()))
		if ext != ".jsonl" && ext != ".json" && ext != ".md" {
			return nil
		}
		fi, fErr := d.Info()
		if fErr != nil || fi.Size() == 0 {
			return nil
		}
		mt := fi.ModTime().UTC()
		count++
		if oldest.IsZero() || mt.Before(oldest) {
			oldest = mt
		}
		if newest.IsZero() || mt.After(newest) {
			newest = mt
		}
		if count >= maxEntries {
			return fs.SkipAll
		}
		return nil
	})
	return exists, count, oldest, newest
}

func buildHistoryAuditItem(toolID, label, root string, exists bool, count int, oldest, newest time.Time) historyToolAuditItem {
	item := historyToolAuditItem{
		ToolID:       toolID,
		Label:        label,
		RootPath:     root,
		Exists:       exists,
		SessionCount: count,
	}
	if !exists {
		item.Status = "missing"
		item.Recommendation = "本机未检测到该工具历史目录（如已使用请确认历史保留配置 >= 6 个月）。"
		return item
	}
	if !oldest.IsZero() {
		item.OldestAt = oldest.Format(time.RFC3339)
		item.RetentionDays = int(time.Since(oldest).Hours() / 24)
		if item.RetentionDays < 0 {
			item.RetentionDays = 0
		}
	}
	if !newest.IsZero() {
		item.NewestAt = newest.Format(time.RFC3339)
	}
	item.MeetsSixMonths = count > 0 && item.RetentionDays >= sixMonthsRetentionDays
	if item.MeetsSixMonths {
		item.Status = "healthy"
		item.Recommendation = "已覆盖 >= 6 个月轨迹，可直接用于反复失败与慢调用审计。"
	} else if count > 0 {
		item.Status = "short_retention"
		item.Recommendation = fmt.Sprintf("当前跨度约 %d 天（建议在工具配置中将历史保留期设为至少 180 天，勿清理旧会话）。", item.RetentionDays)
	} else {
		item.Status = "short_retention"
		item.Recommendation = "目录存在但暂无会话记录，后续使用将自动累积。"
	}
	return item
}

func (a *AgentRuntime) auditLocalAgentHistories(ctx context.Context) []historyToolAuditItem {
	homeDir, _ := os.UserHomeDir()
	codexRoot := strings.TrimSpace(os.Getenv("CODEX_HOME"))
	if codexRoot == "" && homeDir != "" {
		codexRoot = filepath.Join(homeDir, ".codex")
	}
	codexSessions := filepath.Join(codexRoot, "sessions")
	claudeProjects := filepath.Join(homeDir, ".claude", "projects")
	agyBrain := filepath.Join(homeDir, ".gemini", "antigravity", "brain")

	items := []historyToolAuditItem{}
	for _, spec := range []struct {
		id, label, path string
	}{
		{"codex", "Codex CLI", codexSessions},
		{"claude_code", "Claude Code", claudeProjects},
		{"antigravity", "Antigravity", agyBrain},
	} {
		ex, cnt, oldest, newest := scanDirectoryFootprint(spec.path, 600)
		items = append(items, buildHistoryAuditItem(spec.id, spec.label, spec.path, ex, cnt, oldest, newest))
	}

	// Nisoo's own runtime SQLite history footprint
	nisooCount := 0
	var oldestStr, newestStr sql.NullString
	if a.configStore != nil && a.configStore.db != nil {
		_ = a.configStore.readOrPrimaryDB().QueryRowContext(ctx,
			`SELECT COUNT(*), MIN(created_at), MAX(created_at) FROM execution_receipts`).Scan(&nisooCount, &oldestStr, &newestStr)
		var delegCount int
		_ = a.configStore.readOrPrimaryDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM swarm_delegations`).Scan(&delegCount)
		nisooCount += delegCount
	}
	var nOld, nNew time.Time
	if oldestStr.Valid {
		nOld, _ = time.Parse(time.RFC3339, oldestStr.String)
	}
	if newestStr.Valid {
		nNew, _ = time.Parse(time.RFC3339, newestStr.String)
	}
	items = append(items, buildHistoryAuditItem("nisoo", "Nisoo 本机运行库", "sqlite://execution_receipts", true, nisooCount, nOld, nNew))
	return items
}

func (a *AgentRuntime) distillFailureRules(ctx context.Context) ([]distilledRuleCandidate, error) {
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return nil, fmt.Errorf("config store unavailable")
	}
	type bucket struct {
		title    string
		source   string
		count    int
		evidence string
		risk     string
	}
	buckets := map[string]*bucket{}
	addSample := func(sig, title, source, evidence, risk string) {
		sig = strings.ToLower(strings.TrimSpace(sig))
		if sig == "" {
			return
		}
		if b, ok := buckets[sig]; ok {
			b.count++
			if b.evidence == "" && evidence != "" {
				b.evidence = evidence
			}
			return
		}
		buckets[sig] = &bucket{
			title:    title,
			source:   source,
			count:    1,
			evidence: truncateRunes(strings.TrimSpace(evidence), 180),
			risk:     risk,
		}
	}

	// 1. Scan execution_receipts for failed / rejected / unknown_after_crash items
	rows, err := a.configStore.readOrPrimaryDB().QueryContext(ctx, `
		SELECT source, kind, state, payload_json
		FROM execution_receipts
		WHERE state IN ('failed', 'rejected', 'error', 'unknown_after_crash', 'timeout')
		ORDER BY updated_at DESC LIMIT 200`)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var source, kind, state, payloadRaw string
			if scanErr := rows.Scan(&source, &kind, &state, &payloadRaw); scanErr != nil {
				continue
			}
			var payload map[string]any
			_ = json.Unmarshal([]byte(payloadRaw), &payload)
			target := strings.TrimSpace(fmt.Sprint(payload["target"]))
			if target == "" || target == "<nil>" {
				target = strings.TrimSpace(fmt.Sprint(payload["command"]))
			}
			if target == "" || target == "<nil>" {
				target = strings.TrimSpace(fmt.Sprint(payload["summary"]))
			}
			if target == "" || target == "<nil>" {
				target = kind + ":" + state
			}
			errMsg := strings.TrimSpace(fmt.Sprint(payload["error"]))
			if errMsg == "" || errMsg == "<nil>" {
				errMsg = strings.TrimSpace(fmt.Sprint(payload["summary"]))
			}
			if errMsg == "<nil>" {
				errMsg = ""
			}
			sig := source + "|" + state + "|" + truncateRunes(target, 64)
			risk := "medium"
			if state == "unknown_after_crash" || strings.Contains(strings.ToLower(target), "delete") || strings.Contains(strings.ToLower(target), "rm ") {
				risk = "high"
			}
			title := fmt.Sprintf("防再犯：%s（%s）", truncateRunes(target, 42), state)
			addSample(sig, title, source, errMsg, risk)
		}
	}

	// 2. Scan swarm_delegations for failed or budget-blocked loops
	dRows, dErr := a.configStore.readOrPrimaryDB().QueryContext(ctx, `
		SELECT to_agent, state, goal, error_message
		FROM swarm_delegations
		WHERE state IN ('failed', 'budget_blocked')
		ORDER BY updated_at DESC LIMIT 100`)
	if dErr == nil {
		defer dRows.Close()
		for dRows.Next() {
			var toAgent, state, goal, errMsg string
			if scanErr := dRows.Scan(&toAgent, &state, &goal, &errMsg); scanErr != nil {
				continue
			}
			sig := "swarm|" + toAgent + "|" + state
			title := fmt.Sprintf("防再犯：后台工种 %s 触发 %s", toAgent, state)
			addSample(sig, title, "swarm:"+toAgent, firstNonEmpty(errMsg, goal), "medium")
		}
	}

	out := make([]distilledRuleCandidate, 0, len(buckets))
	for sig, b := range buckets {
		h := sha256.Sum256([]byte(sig))
		id := "rule_" + hex.EncodeToString(h[:6])
		impact := "medium"
		if b.count >= 3 {
			impact = "high"
		} else if b.count == 1 {
			impact = "low"
		}
		proposed := fmt.Sprintf("- **%s**（历史命中 %d 次）：执行前先做前置条件与基线检查；若触发「%s」，先走最小复现并经独立复核后再动代码。",
			b.title, b.count, firstNonEmpty(b.evidence, b.source))
		out = append(out, distilledRuleCandidate{
			ID:           id,
			Title:        b.title,
			Occurrences:  b.count,
			RiskLevel:    b.risk,
			ImpactLevel:  impact,
			Source:       b.source,
			Evidence:     b.evidence,
			ProposedRule: proposed,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Occurrences != out[j].Occurrences {
			return out[i].Occurrences > out[j].Occurrences
		}
		return out[i].Title < out[j].Title
	})
	if len(out) > 15 {
		out = out[:15]
	}
	return out, nil
}

func (a *AgentRuntime) buildToolboxPresets(cfg guardrailsConfig) []toolboxPresetItem {
	stopRounds := cfg.StopLossZeroGainRounds
	if stopRounds <= 0 {
		stopRounds = 2
	}
	ironRules := fmt.Sprintf(
		"基本铁律：在独立分支工作，绝不直接推送 main；未经确认不删除代码/测试/数据；涉及计费、认证、迁移或外发动作先停在右侧看板等人工确认；改动前后必须给实测数字（无数字不立论）；连续 %d 轮无实质收益即自动止损。",
		stopRounds,
	)
	return []toolboxPresetItem{
		{
			ID:          "compute_and_tool_wins",
			Tag:         "COMPUTE / TOOL WINS",
			Title:       "算力与慢工具调用审计",
			Summary:     "扫描近 6 个月历史中的 CPU/RAM 瓶颈与慢调用等待，按「收益 × 风险」排序输出改进清单。",
			RiskLevel:   "low",
			ImpactLevel: "high",
			Prompt:      "请运行【算力与慢工具调用审计】：检查当前项目与历史轨迹中耗时最长的命令、构建或工具等待，量化耗时占比并列出可提速 2x-10x 的低风险改动，按「收益大小 + 风险等级（高/中/低）」排序报告。" + ironRules,
		},
		{
			ID:          "slop_audit_report_only",
			Tag:         "SLOP AUDIT · 只报告",
			Title:       "冗余代码双视角排查",
			Summary:     "找出无意义封装、重复逻辑、死分支与无效测试，并由独立复核模型交叉核验必要性；只出报告不改代码。",
			RiskLevel:   "low",
			ImpactLevel: "high",
			Prompt:      "请运行【冗余代码双视角排查（仅报告，不改代码）】：1) 完整阅读核心源码与测试，标记无作用封装、重复逻辑、无人使用的遗留分支与无法失败的假测试；2) 由独立复核模型逐条核查配置/入口/构建脚本确认必要性；3) 输出冗余类型、位置、可删行数、风险等级与发现的真实缺陷。" + ironRules,
		},
		{
			ID:          "history_to_rules",
			Tag:         "HISTORY → RULES",
			Title:       "历史反复失败转项目防再犯规则",
			Summary:     "把最近项目里重复踩坑的报错、回滚和卡壳沉淀成可复现检查项与项目规则。",
			RiskLevel:   "low",
			ImpactLevel: "high",
			Prompt:      "请运行【历史失败转防再犯规则】：汇总当前项目最近反复出现的构建失败、脚本报错、UI 错位或工具超时，归纳成 3-5 条可落地的检查项或项目规则候选，说明每条对应的真实失败案例与验证方式，确认后再写入项目规则。" + ironRules,
		},
		{
			ID:          "cost_and_wait_stoploss",
			Tag:         fmt.Sprintf("COST & WAIT · %d 轮止损", stopRounds),
			Title:       "成本与等待时间止损巡检",
			Summary:     "定位重复查询、缺缓存、大载荷与闲置轮询，每项先经独立复核质疑并附前后实测数据，无收益即停。",
			RiskLevel:   "medium",
			ImpactLevel: "high",
			Prompt:      fmt.Sprintf("请运行【成本与等待时间止损巡检】：挖掘当前项目里花钱或让用户等待的位置（重复请求、缺缓存、大载荷、高频无效重绘/轮询）。动手前先经独立复核质疑每项方案，只执行经得起验证的低风险小改动并附前后实测数据；连续 %d 轮没有值得交付的改进就立即停止汇报。", stopRounds) + ironRules,
		},
	}
}

func (a *AgentRuntime) handleToolboxRoutes(w http.ResponseWriter, r *http.Request, path string) error {
	w.Header().Set("Cache-Control", "no-store")
	ctx := r.Context()
	switch path {
	case toolboxGuardrailsPath:
		switch r.Method {
		case http.MethodGet:
			mgmtWriteData(w, http.StatusOK, a.loadGuardrails(ctx))
			return nil
		case http.MethodPut:
			var req guardrailsConfig
			if _, err := decodeCoreObject(r, coreFieldSet("challengerReviewEnabled", "stopLossZeroGainRounds", "measureBeforePropose", "highRiskApprovalGate", "updatedAt"), "toolbox guardrails", &req); err != nil {
				return err
			}
			saved, err := a.saveGuardrailsConfig(ctx, req)
			if err != nil {
				return err
			}
			mgmtWriteData(w, http.StatusOK, saved)
			return nil
		default:
			return mgmtMethodNotAllowed()
		}

	case toolboxHistoryAuditPath:
		if r.Method != http.MethodGet {
			return mgmtMethodNotAllowed()
		}
		items := a.auditLocalAgentHistories(ctx)
		healthyCount := 0
		for _, it := range items {
			if it.MeetsSixMonths {
				healthyCount++
			}
		}
		mgmtWriteData(w, http.StatusOK, map[string]any{
			"targetDays":   sixMonthsRetentionDays,
			"healthyCount": healthyCount,
			"totalTools":   len(items),
			"items":        items,
			"auditedAt":    mgmtNow(),
		})
		return nil

	case toolboxDistillRulesPath:
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		items, err := a.distillFailureRules(ctx)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, map[string]any{
			"count":       len(items),
			"items":       items,
			"distilledAt": mgmtNow(),
		})
		return nil

	case toolboxAdoptRulePath:
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		var req struct {
			ProjectID    string `json:"projectId"`
			Title        string `json:"title"`
			ProposedRule string `json:"proposedRule"`
		}
		if _, err := decodeCoreObject(r, coreFieldSet("projectId", "title", "proposedRule"), "adopt toolbox rule", &req); err != nil {
			return err
		}
		title := strings.TrimSpace(req.Title)
		ruleLine := strings.TrimSpace(req.ProposedRule)
		if title == "" || ruleLine == "" {
			return coreInvalid("title 与 proposedRule 不能为空")
		}
		projectID := strings.TrimSpace(req.ProjectID)
		if projectID == "" {
			projectID = "default"
		}
		now := mgmtNow()
		h := sha256.Sum256([]byte(projectID + title + now))
		candID := "cand_rule_" + hex.EncodeToString(h[:6])

		// Check if target project exists; ensure default project exists if needed.
		var rulesMD string
		var rev int
		err := a.configStore.readOrPrimaryDB().QueryRowContext(ctx,
			`SELECT rules_markdown, rules_revision FROM workspace_projects WHERE id=?`, projectID).Scan(&rulesMD, &rev)
		if errors.Is(err, sql.ErrNoRows) {
			_, _ = a.configStore.db.ExecContext(ctx, `
				INSERT INTO workspace_projects(id, name, root_path, knowledge_base_id, rules_markdown, rules_revision, sop_json, default_steward_persona_id, created_at, updated_at)
				VALUES(?, '默认工作空间', '', '', '', 1, '[]', 'aqi', ?, ?)`, projectID, now, now)
			rulesMD = ""
			rev = 1
		} else if err != nil {
			return err
		}

		// Record confirmed candidate asset & append cleanly to project rules markdown (idempotent).
		_, _ = a.configStore.db.ExecContext(ctx, `
			INSERT INTO project_candidate_assets(id, project_id, source_client, kind, title, content, status, created_at, updated_at)
			VALUES(?, ?, 'nisoo-toolbox', 'rule', ?, ?, 'confirmed', ?, ?)`,
			candID, projectID, title, ruleLine, now, now)

		nextRules := strings.TrimRight(rulesMD, "\n")
		if !strings.Contains(nextRules, ruleLine) {
			if nextRules != "" {
				nextRules += "\n"
			}
			nextRules += ruleLine + "\n"
			rev++
			_, err = a.configStore.db.ExecContext(ctx,
				`UPDATE workspace_projects SET rules_markdown=?, rules_revision=?, updated_at=? WHERE id=?`,
				nextRules, rev, now, projectID)
			if err != nil {
				return err
			}
		}

		mgmtWriteData(w, http.StatusOK, map[string]any{
			"ok":            true,
			"projectId":     projectID,
			"candidateId":   candID,
			"rulesRevision": rev,
		})
		return nil

	case toolboxPresetsPath:
		if r.Method != http.MethodGet {
			return mgmtMethodNotAllowed()
		}
		cfg := a.loadGuardrails(ctx)
		mgmtWriteData(w, http.StatusOK, map[string]any{
			"guardrails": cfg,
			"items":      a.buildToolboxPresets(cfg),
		})
		return nil

	default:
		return coreNotFound("未找到工具箱接口")
	}
}
