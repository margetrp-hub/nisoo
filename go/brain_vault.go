package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
)

const (
	brainVaultStatusPath   = "/api/v1/brain-vault/status"
	brainVaultReindexPath  = "/api/v1/brain-vault/reindex"
	brainVaultReflectPath  = "/api/v1/brain-vault/reflect"
	brainVaultMeditatePath = "/api/v1/brain-vault/meditate"
	brainVaultRuminatePath = "/api/v1/brain-vault/ruminate"

	maxBrainIndexPromptRunes = 1400
	maxBrainNoteAuditBytes   = 6144
	maxSkillBodyAuditBytes   = 8192
)

var (
	brainWikilinkRe = regexp.MustCompile(`\[\[([^\]|#]+)(?:[#|][^\]]*)?\]\]`)
	brainCodeSpanRe = regexp.MustCompile("`[^`]*`")
	brainSecretRe   = regexp.MustCompile(`(?i)(sk-[a-z0-9_-]{12,}|ghp_[a-z0-9]{16,}|bearer\s+[a-z0-9._-]{16,}|token["']?\s*[:=]\s*["']?[a-z0-9._-]{16,})`)
)

type brainVaultStarterPrinciple struct {
	Slug    string
	Title   string
	Content string
}

var brainVaultStarterPrinciples = []brainVaultStarterPrinciple{
	{
		Slug:  "encode-lessons-in-structure",
		Title: "纠偏上移：能写进代码门禁的绝不只写文档",
		Content: "# 纠偏上移（Encode Lessons in Structure）\n\n" +
			"同类错误出现第二次时，优先沿「架构边界 → 类型/Lint → 自动化测试 → 极简规则」选择最高可行层根治。\n" +
			"- 规则若能变成编译器错误、Lint 规则或单测断言，就直接写代码并删除冗余散文。\n" +
			"- 只把真正依赖人类判断与取舍的边界留在 `brain/` 笔记中。\n",
	},
	{
		Slug:  "subtract-before-you-add",
		Title: "先减后加：重构先清旧壳再加新功能",
		Content: "# 先减后加（Subtract Before You Add）\n\n" +
			"- 新增页面、入口或同步机制前，先检查是否已有承接点；绝不制造平行双入口。\n" +
			"- 废弃路径先迁完调用方再整块删除，保持单真源与零死代码。\n",
	},
	{
		Slug:  "prove-it-works",
		Title: "三态验真：只拿实测证据说话",
		Content: "# 三态验真（Prove It Works）\n\n" +
			"- 验证结论严格区分 `VERIFIED` / `NOT VERIFIED` / `INCONCLUSIVE`。\n" +
			"- 页面改动必查渲染与控制台报错；桌面端改动必实机拉起并核对退出清理。\n",
	},
	{
		Slug:  "guard-the-context-window",
		Title: "守护上下文窗口：裸索引按需展开",
		Content: "# 守护上下文窗口（Guard the Context Window）\n\n" +
			"- `brain/index.md` 只保留裸 `[[wikilink]]` 目录，绝不内联长段正文或 LLM 摘要。\n" +
			"- 会话启动只注入极简索引，相关专题按需读取对应 `.md` 文件。\n",
	},
	{
		Slug:  "fix-root-causes",
		Title: "治根不治表：连败两次先验隐含前提",
		Content: "# 治根不治表（Fix Root Causes）\n\n" +
			"- 禁止用 `sleep`、`catch {}` 或兜底分支掩盖真实故障。\n" +
			"- 同一修复连续两次未生效时，先列出共享隐含前提并逐项验证，再动第三次代码。\n",
	},
	{
		Slug:  "migrate-callers-then-delete-legacy-apis",
		Title: "先迁调用方再删旧接口",
		Content: "# 先迁调用方再删旧接口（Migrate Callers Then Delete Legacy APIs）\n\n" +
			"- 清理旧壳或旧页面前，先全仓搜索所有调用方、样式依赖、CI 与契约测试。\n" +
			"- 完成平滑迁移并锁进防回潮单测后，彻底删除旧目录，不留半死壳。\n",
	},
}

type brainScheduledSkillSummary struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Schedule string `json:"schedule"`
	Enabled  bool   `json:"enabled"`
}

type brainVaultStatus struct {
	VaultRoot       string                       `json:"vaultRoot"`
	IndexPath       string                       `json:"indexPath"`
	StatusFilePath  string                       `json:"statusFilePath"`
	NoteCount       int                          `json:"noteCount"`
	Categories      map[string]int               `json:"categories"`
	IndexMarkdown   string                       `json:"indexMarkdown"`
	ScheduledSkills []brainScheduledSkillSummary `json:"scheduledSkills"`
	MountedWikis    []string                     `json:"mountedWikis"`
	UpdatedAt       string                       `json:"updatedAt"`
}

type brainReflectRequest struct {
	Title         string `json:"title"`
	Category      string `json:"category"` // principles | preferences | codebase | plans | ruminations
	Content       string `json:"content"`
	PersistMemory bool   `json:"persistMemory"`
	SessionID     string `json:"sessionId,omitempty"`
}

type brainReflectResult struct {
	OK                   bool   `json:"ok"`
	RelPath              string `json:"relPath"`
	AbsPath              string `json:"absPath"`
	Wikilink             string `json:"wikilink"`
	StructuralCandidate  bool   `json:"structuralCandidate"`
	StructuralSuggestion string `json:"structuralSuggestion,omitempty"`
	PersistedMemory      bool   `json:"persistedMemory"`
	NoteCount            int    `json:"noteCount"`
	UpdatedAt            string `json:"updatedAt"`
}

type brainMeditateFinding struct {
	Kind       string `json:"kind"` // stub | duplicate | oversized | broken_link | skill_bloat | skill_duplicate_trigger | structural_hint
	Severity   string `json:"severity"`
	Path       string `json:"path"`
	Detail     string `json:"detail"`
	AutoPruned bool   `json:"autoPruned,omitempty"`
}

type brainMeditateReport struct {
	DryRun          bool                   `json:"dryRun"`
	VaultNotes      int                    `json:"vaultNotes"`
	PrunedNotes     int                    `json:"prunedNotes"`
	BrokenLinks     int                    `json:"brokenLinks"`
	OversizedNotes  int                    `json:"oversizedNotes"`
	SkillsAudited   int                    `json:"skillsAudited"`
	ScheduledSkills int                    `json:"scheduledSkills"`
	MemoryDream     *memoryDreamReport     `json:"memoryDream,omitempty"`
	Findings        []brainMeditateFinding `json:"findings"`
	ExecutedAt      string                 `json:"executedAt"`
}

type brainRuminateCandidate struct {
	ID            string   `json:"id"`
	Summary       string   `json:"summary"`
	Category      string   `json:"category"`
	Occurrences   int      `json:"occurrences"`
	Sources       []string `json:"sources"`
	SampleText    string   `json:"sampleText"`
	SuggestedSlug string   `json:"suggestedSlug"`
}

type brainRuminateReport struct {
	DaysScanned      int                      `json:"daysScanned"`
	SourcesScanned   []string                 `json:"sourcesScanned"`
	MessagesScanned  int                      `json:"messagesScanned"`
	Candidates       []brainRuminateCandidate `json:"candidates"`
	ReportRelPath    string                   `json:"reportRelPath,omitempty"`
	VaultNoteCount   int                      `json:"vaultNoteCount"`
	ExecutedAt       string                   `json:"executedAt"`
}

func (a *AgentRuntime) resolveBrainVaultRoot() string {
	if custom := strings.TrimSpace(os.Getenv("NISOO_BRAIN_VAULT_DIR")); custom != "" {
		return filepath.Clean(custom)
	}
	if a == nil || a.configStore == nil {
		return ""
	}
	wsDir := resolveWorkspaceDir(a.configStore.dbPath)
	if wsDir == "" {
		return ""
	}
	return filepath.Join(wsDir, "brain")
}

func sanitizeBrainCategory(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "principles", "principle", "原则":
		return "principles"
	case "preferences", "preference", "偏好":
		return "preferences"
	case "codebase", "project", "项目", "代码库":
		return "codebase"
	case "plans", "plan", "计划":
		return "plans"
	case "ruminations", "ruminate", "反刍":
		return "ruminations"
	default:
		return "preferences"
	}
}

func slugifyBrainTitle(raw string) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if unicode.Is(unicode.Han, r) {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
		if b.Len() >= 64 {
			break
		}
	}
	slug := strings.Trim(b.String(), "-")
	if slug == "" {
		sum := sha256.Sum256([]byte(raw))
		slug = "note-" + hex.EncodeToString(sum[:4])
	}
	return slug
}

func ensureBrainVaultScaffold(root string) error {
	if strings.TrimSpace(root) == "" {
		return errors.New("brain vault directory unavailable for in-memory database")
	}
	for _, sub := range []string{"principles", "preferences", "codebase", "plans", "ruminations"} {
		if err := os.MkdirAll(filepath.Join(root, sub), 0o750); err != nil {
			return err
		}
	}
	// Seed concise starter principles only when principles/ has no markdown notes yet.
	prDir := filepath.Join(root, "principles")
	entries, err := os.ReadDir(prDir)
	if err == nil {
		hasMD := false
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".md") {
				hasMD = true
				break
			}
		}
		if !hasMD {
			for _, p := range brainVaultStarterPrinciples {
				target := filepath.Join(prDir, p.Slug+".md")
				_ = os.WriteFile(target, []byte(p.Content), 0o600)
			}
		}
	}
	return nil
}

func writeAtomicTextFile(path, content string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".nisoo-brain-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if chErr := tmp.Chmod(0o600); chErr != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return chErr
	}
	if _, wErr := tmp.WriteString(content); wErr != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return wErr
	}
	if cErr := tmp.Close(); cErr != nil {
		_ = os.Remove(tmpName)
		return cErr
	}
	if rErr := os.Rename(tmpName, path); rErr != nil {
		_ = os.Remove(tmpName)
		return rErr
	}
	return nil
}

// rebuildBrainVaultIndex deterministically regenerates brain/index.md with bare [[wikilink]] entries only.
func rebuildBrainVaultIndex(root string) (indexMD string, noteCount int, categories map[string]int, err error) {
	if err = ensureBrainVaultScaffold(root); err != nil {
		return "", 0, nil, err
	}
	categories = map[string]int{}
	grouped := map[string][]string{}
	standalone := []string{}

	walkErr := filepath.WalkDir(root, func(p string, d fs.DirEntry, wErr error) error {
		if wErr != nil {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if p != root && strings.HasPrefix(name, ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(strings.ToLower(name), ".md") {
			return nil
		}
		rel, rErr := filepath.Rel(root, p)
		if rErr != nil {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		if strings.EqualFold(relSlash, "index.md") {
			return nil
		}
		noExt := strings.TrimSuffix(relSlash, filepath.Ext(relSlash))
		noteCount++
		if idx := strings.IndexByte(noExt, '/'); idx > 0 {
			cat := noExt[:idx]
			grouped[cat] = append(grouped[cat], noExt)
			categories[cat]++
		} else {
			standalone = append(standalone, noExt)
			categories["other"]++
		}
		return nil
	})
	if walkErr != nil {
		return "", 0, nil, walkErr
	}

	sectionOrder := []string{"principles", "preferences", "codebase", "plans", "ruminations"}
	seenSection := map[string]bool{}
	var extraSections []string
	for k := range grouped {
		found := false
		for _, std := range sectionOrder {
			if k == std {
				found = true
				break
			}
		}
		if !found {
			extraSections = append(extraSections, k)
		}
	}
	sort.Strings(extraSections)
	ordered := append(sectionOrder, extraSections...)

	var sb strings.Builder
	sb.WriteString("# Brain\n")
	for _, sec := range ordered {
		items := grouped[sec]
		if len(items) == 0 || seenSection[sec] {
			continue
		}
		seenSection[sec] = true
		sort.Strings(items)
		title := strings.ToUpper(sec[:1]) + sec[1:]
		sb.WriteString("\n## ")
		sb.WriteString(title)
		sb.WriteString("\n")
		for _, item := range items {
			sb.WriteString("- [[")
			sb.WriteString(item)
			sb.WriteString("]]\n")
		}
	}
	if len(standalone) > 0 {
		sort.Strings(standalone)
		sb.WriteString("\n## Other\n")
		for _, item := range standalone {
			sb.WriteString("- [[")
			sb.WriteString(item)
			sb.WriteString("]]\n")
		}
	}
	indexMD = sb.String()
	indexPath := filepath.Join(root, "index.md")
	// Skip rewrite when identical to preserve mtime and prevent redundant disk churn.
	if existing, rErr := os.ReadFile(indexPath); rErr != nil || string(existing) != indexMD {
		if wErr := writeAtomicTextFile(indexPath, indexMD); wErr != nil {
			return "", 0, nil, wErr
		}
	}
	return indexMD, noteCount, categories, nil
}

func (a *AgentRuntime) listScheduledSkills() []brainScheduledSkillSummary {
	if a == nil || a.configStore == nil {
		return nil
	}
	all, err := a.configStore.mgmtSkills()
	if err != nil {
		return nil
	}
	out := make([]brainScheduledSkillSummary, 0)
	for _, sk := range all {
		if strings.TrimSpace(sk.Schedule) != "" {
			out = append(out, brainScheduledSkillSummary{
				ID:       sk.ID,
				Name:     sk.Name,
				Schedule: strings.TrimSpace(sk.Schedule),
				Enabled:  sk.Enabled,
			})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (a *AgentRuntime) syncBrainVaultAndStatus(ctx context.Context) (brainVaultStatus, string, int, error) {
	root := a.resolveBrainVaultRoot()
	if root == "" {
		return brainVaultStatus{}, "", 0, coreInvalid("brain vault unavailable for in-memory database")
	}
	indexMD, count, cats, err := rebuildBrainVaultIndex(root)
	if err != nil {
		return brainVaultStatus{}, "", 0, err
	}
	scheduled := a.listScheduledSkills()
	var mounted []string
	if mounts, mErr := a.listPersonalWikiMounts(ctx); mErr == nil {
		for _, m := range mounts {
			if m.Enabled && strings.TrimSpace(m.RootPath) != "" {
				mounted = append(mounted, m.RootPath)
			}
		}
	}

	wsDir := filepath.Dir(root)
	statusPath := filepath.Join(wsDir, ".nisoo", "status.json")
	now := time.Now().UTC().Format(time.RFC3339)
	peerCount := 0
	if peers, pErr := a.listBrainSyncPeers(ctx); pErr == nil {
		peerCount = len(peers)
	}
	stateSnapshot := map[string]any{
		"version":         nisooRuntimeVersion,
		"schemaVersion":   nativeCoreSchemaVersion,
		"brainVaultRoot":  root,
		"brainIndexPath":  filepath.Join(root, "index.md"),
		"brainNoteCount":  count,
		"brainCategories": cats,
		"scheduledSkills": scheduled,
		"mountedWikis":    mounted,
		"syncedPeers":     peerCount,
		"updatedAt":       now,
	}
	if raw, mErr := json.MarshalIndent(stateSnapshot, "", "  "); mErr == nil {
		_ = writeAtomicTextFile(statusPath, string(raw)+"\n")
	}

	st := brainVaultStatus{
		VaultRoot:       root,
		IndexPath:       filepath.Join(root, "index.md"),
		StatusFilePath:  statusPath,
		NoteCount:       count,
		Categories:      cats,
		IndexMarkdown:   indexMD,
		ScheduledSkills: scheduled,
		MountedWikis:    mounted,
		UpdatedAt:       now,
	}
	return st, indexMD, count, nil
}

// buildBrainIndexPromptBlock builds a compact, bare-wikilink index for external CLI harnesses
// (Codex / Claude Code / Gemini / DSH / ACP) so every agent shares the same brain without bloating tokens.
func (a *AgentRuntime) buildBrainIndexPromptBlock(ctx context.Context) string {
	root := a.resolveBrainVaultRoot()
	if root == "" {
		return ""
	}
	indexPath := filepath.Join(root, "index.md")
	rawBytes, err := os.ReadFile(indexPath)
	if err != nil {
		if indexMD, _, _, rErr := rebuildBrainVaultIndex(root); rErr == nil {
			rawBytes = []byte(indexMD)
		} else {
			return ""
		}
	}
	indexText := strings.TrimSpace(string(rawBytes))
	if indexText == "" {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("【共享大脑索引 · 按需读取文件，勿猜正文】\n")
	sb.WriteString("目录: ")
	sb.WriteString(root)
	sb.WriteString("\n")
	sb.WriteString(truncateRunes(indexText, maxBrainIndexPromptRunes))

	// Also point CLI harnesses to any mounted external Obsidian Wiki brain-index.md (e.g. G:\wiki\assistant\brain-index.md).
	if mounts, mErr := a.listPersonalWikiMounts(ctx); mErr == nil {
		for _, m := range mounts {
			if !m.Enabled || !m.AutoInject || strings.TrimSpace(m.RootPath) == "" {
				continue
			}
			wikiIdx := filepath.Join(m.RootPath, "assistant", "brain-index.md")
			if info, sErr := os.Stat(wikiIdx); sErr == nil && !info.IsDir() {
				sb.WriteString("\n挂载个人知识库索引: ")
				sb.WriteString(wikiIdx)
			}
		}
	}
	return sb.String()
}

func detectStructuralEscalationHint(title, content string) (bool, string) {
	joined := strings.ToLower(title + " " + content)
	keywords := []string{
		"lint", "golangci", "eslint", "clippy", "typecheck", "tsc", "ci", "hook",
		"guard", "schema", "test", "单测", "测试", "门禁", "脚本", "校验", "自动检查", "禁止导入", "命名规范",
	}
	for _, kw := range keywords {
		if strings.Contains(joined, kw) {
			return true, "检测到可机械化执行信号（「" + kw + "」）：建议优先升级为 Lint / 类型 / 自动化测试护栏，再精简或删除对应散文笔记（纠偏上移）。"
		}
	}
	return false, ""
}

func (a *AgentRuntime) handleBrainVaultReflect(ctx context.Context, req brainReflectRequest) (brainReflectResult, error) {
	title := strings.TrimSpace(req.Title)
	content := strings.TrimSpace(req.Content)
	if title == "" || content == "" {
		return brainReflectResult{}, coreInvalid("title and content are required")
	}
	root := a.resolveBrainVaultRoot()
	if root == "" {
		return brainReflectResult{}, coreInvalid("brain vault unavailable for in-memory database")
	}
	if err := ensureBrainVaultScaffold(root); err != nil {
		return brainReflectResult{}, err
	}
	category := sanitizeBrainCategory(req.Category)
	slug := slugifyBrainTitle(title)
	relPath := filepath.ToSlash(filepath.Join(category, slug+".md"))
	absPath := filepath.Join(root, filepath.FromSlash(relPath))
	if !isPathWithinRoot(root, absPath) {
		return brainReflectResult{}, coreInvalid("invalid brain note path")
	}

	now := time.Now().UTC().Format("2006-01-02")
	var noteBody strings.Builder
	noteBody.WriteString("# ")
	noteBody.WriteString(title)
	noteBody.WriteString("\n\n")
	noteBody.WriteString("> 更新日期：")
	noteBody.WriteString(now)
	noteBody.WriteString(" · 分类：`")
	noteBody.WriteString(category)
	noteBody.WriteString("`\n\n")
	noteBody.WriteString(content)
	noteBody.WriteString("\n")

	if err := writeAtomicTextFile(absPath, noteBody.String()); err != nil {
		return brainReflectResult{}, err
	}

	_, _, count, err := a.syncBrainVaultAndStatus(ctx)
	if err != nil {
		return brainReflectResult{}, err
	}

	persistedMem := false
	if req.PersistMemory && a.memory != nil {
		personaID := ""
		if cfg, cfgErr := a.configStore.runtimeConfig(); cfgErr == nil && cfg.ActivePersonaID != nil {
			personaID = strings.TrimSpace(*cfg.ActivePersonaID)
		}
		if personaID != "" {
			factText := truncateRunes("["+category+"] "+title+"："+content, 480)
			if _, _, mErr := a.memory.AddMemoryWithMetadata(ctx, "persona:"+personaID+":owner", factText, MemoryMetadata{
				Kind:       "preference",
				Importance: 0.85,
				Confidence: 0.95,
				Source:     "manual",
			}); mErr == nil {
				persistedMem = true
			}
		}
	}

	isStruct, structTip := detectStructuralEscalationHint(title, content)
	return brainReflectResult{
		OK:                   true,
		RelPath:              relPath,
		AbsPath:              absPath,
		Wikilink:             "[[" + strings.TrimSuffix(relPath, ".md") + "]]",
		StructuralCandidate:  isStruct,
		StructuralSuggestion: structTip,
		PersistedMemory:      persistedMem,
		NoteCount:            count,
		UpdatedAt:            time.Now().UTC().Format(time.RFC3339),
	}, nil
}

func (a *AgentRuntime) handleBrainVaultMeditate(ctx context.Context, dryRun bool) (brainMeditateReport, error) {
	root := a.resolveBrainVaultRoot()
	if root == "" {
		return brainMeditateReport{}, coreInvalid("brain vault unavailable for in-memory database")
	}
	if err := ensureBrainVaultScaffold(root); err != nil {
		return brainMeditateReport{}, err
	}
	report := brainMeditateReport{
		DryRun:     dryRun,
		Findings:   []brainMeditateFinding{},
		ExecutedAt: time.Now().UTC().Format(time.RFC3339),
	}

	// 1. Run SQLite memory consolidation dream
	if a.memory != nil {
		if dream, dErr := a.runMemoryDream(ctx, "", dryRun); dErr == nil {
			report.MemoryDream = &dream
		}
	}

	// 2. Collect all notes in brain/
	existingLinks := map[string]bool{}
	type vaultFile struct {
		rel  string
		abs  string
		text string
		size int
	}
	files := []vaultFile{}
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, wErr error) error {
		if wErr != nil {
			return nil
		}
		if d.IsDir() {
			if p != root && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(strings.ToLower(d.Name()), ".md") {
			return nil
		}
		rel, rErr := filepath.Rel(root, p)
		if rErr != nil {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		if strings.EqualFold(relSlash, "index.md") {
			return nil
		}
		raw, readErr := os.ReadFile(p)
		if readErr != nil {
			return nil
		}
		existingLinks[strings.TrimSuffix(relSlash, ".md")] = true
		files = append(files, vaultFile{
			rel:  relSlash,
			abs:  p,
			text: string(raw),
			size: len(raw),
		})
		return nil
	})
	sort.Slice(files, func(i, j int) bool { return files[i].rel < files[j].rel })
	report.VaultNotes = len(files)

	seenHashes := map[string]string{}
	for _, f := range files {
		trimmed := strings.TrimSpace(f.text)
		if len([]rune(trimmed)) < 20 {
			pruned := false
			if !dryRun && !strings.HasPrefix(f.rel, "principles/") {
				if os.Remove(f.abs) == nil {
					pruned = true
					report.PrunedNotes++
				}
			}
			report.Findings = append(report.Findings, brainMeditateFinding{
				Kind:       "stub",
				Severity:   "low",
				Path:       f.rel,
				Detail:     "内容过短（<20 字）的空壳笔记，建议合并或清理",
				AutoPruned: pruned,
			})
			continue
		}

		normKey := normalizeDreamMemoryKey(trimmed)
		sum := sha256.Sum256([]byte(normKey))
		h := hex.EncodeToString(sum[:8])
		if firstPath, dup := seenHashes[h]; dup {
			pruned := false
			if !dryRun {
				if os.Remove(f.abs) == nil {
					pruned = true
					report.PrunedNotes++
				}
			}
			report.Findings = append(report.Findings, brainMeditateFinding{
				Kind:       "duplicate",
				Severity:   "medium",
				Path:       f.rel,
				Detail:     "与 " + firstPath + " 内容重复",
				AutoPruned: pruned,
			})
			continue
		}
		seenHashes[h] = f.rel

		if f.size > maxBrainNoteAuditBytes {
			report.OversizedNotes++
			report.Findings = append(report.Findings, brainMeditateFinding{
				Kind:     "oversized",
				Severity: "medium",
				Path:     f.rel,
				Detail:   fmt.Sprintf("体积 %d 字节超过 %d 字节阈值，建议按主题拆分为短页", f.size, maxBrainNoteAuditBytes),
			})
		}

		proseOnly := brainCodeSpanRe.ReplaceAllString(f.text, "")
		for _, m := range brainWikilinkRe.FindAllStringSubmatch(proseOnly, -1) {
			target := strings.TrimSpace(m[1])
			if target == "" || strings.HasPrefix(target, "wiki:") {
				continue
			}
			if !existingLinks[target] {
				report.BrokenLinks++
				report.Findings = append(report.Findings, brainMeditateFinding{
					Kind:     "broken_link",
					Severity: "low",
					Path:     f.rel,
					Detail:   "悬空引用 [[" + target + "]] 未找到对应笔记",
				})
			}
		}
	}

	// 3. Audit loaded skills for bloated instructions, duplicate triggers, and scheduled entries
	if a.configStore != nil {
		if skills, sErr := a.configStore.mgmtSkills(); sErr == nil {
			report.SkillsAudited = len(skills)
			triggerOwners := map[string]string{}
			for _, sk := range skills {
				if strings.TrimSpace(sk.Schedule) != "" {
					report.ScheduledSkills++
				}
				if len(sk.Instructions) > maxSkillBodyAuditBytes {
					report.Findings = append(report.Findings, brainMeditateFinding{
						Kind:     "skill_bloat",
						Severity: "medium",
						Path:     sk.ID,
						Detail:   fmt.Sprintf("技能「%s」正文 %d 字节过长，建议拆分为按需参考文件以节省上下文", sk.Name, len(sk.Instructions)),
					})
				}
				for _, tr := range sk.Triggers {
					normTr := strings.ToLower(strings.TrimSpace(tr))
					if normTr == "" {
						continue
					}
					if prev, exists := triggerOwners[normTr]; exists && prev != sk.Name {
						report.Findings = append(report.Findings, brainMeditateFinding{
							Kind:     "skill_duplicate_trigger",
							Severity: "low",
							Path:     sk.ID,
							Detail:   fmt.Sprintf("触发词「%s」与技能「%s」冲突", tr, prev),
						})
					} else {
						triggerOwners[normTr] = sk.Name
					}
				}
			}
		}
	}

	if !dryRun {
		_, _, count, _ := a.syncBrainVaultAndStatus(ctx)
		report.VaultNotes = count
	}
	return report, nil
}

func looksLikeDurableCorrection(text string) (bool, string) {
	trimmed := strings.TrimSpace(text)
	runes := []rune(trimmed)
	if len(runes) < 8 || len(runes) > 420 {
		return false, ""
	}
	if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "<") || strings.Contains(trimmed, "```") {
		return false, ""
	}
	low := strings.ToLower(trimmed)
	directiveSignals := []struct {
		needle   string
		category string
	}{
		{"不要再", "preferences"},
		{"别再", "preferences"},
		{"以后都", "preferences"},
		{"记住", "preferences"},
		{"一律", "principles"},
		{"禁止", "principles"},
		{"必须先", "principles"},
		{"统一用", "codebase"},
		{"不要用", "codebase"},
		{"改成", "preferences"},
		{"不对，", "preferences"},
		{"错了", "preferences"},
		{"always ", "principles"},
		{"never ", "principles"},
		{"instead of", "codebase"},
		{"stop doing", "preferences"},
	}
	for _, sig := range directiveSignals {
		if strings.Contains(low, sig.needle) {
			return true, sig.category
		}
	}
	return false, ""
}

func redactRuminateText(s string) string {
	cleaned := brainSecretRe.ReplaceAllString(strings.TrimSpace(s), "[REDACTED]")
	cleaned = strings.ReplaceAll(cleaned, "\r\n", " ")
	cleaned = strings.ReplaceAll(cleaned, "\n", " ")
	return truncateRunes(strings.Join(strings.Fields(cleaned), " "), 180)
}

func collectLocalCLIConversationDirs() []struct {
	label string
	dir   string
} {
	home, _ := os.UserHomeDir()
	candidates := []struct {
		label string
		dir   string
	}{
		{label: "codex", dir: `G:\CodexHome\sessions`},
		{label: "codex", dir: filepath.Join(home, ".codex", "sessions")},
		{label: "claude", dir: filepath.Join(home, ".claude", "projects")},
		{label: "antigravity", dir: filepath.Join(home, ".gemini", "antigravity", "brain")},
	}
	seen := map[string]bool{}
	out := make([]struct {
		label string
		dir   string
	}, 0, len(candidates))
	for _, c := range candidates {
		clean := filepath.Clean(c.dir)
		if seen[clean] {
			continue
		}
		if info, err := os.Stat(clean); err == nil && info.IsDir() {
			seen[clean] = true
			out = append(out, struct {
				label string
				dir   string
			}{label: c.label, dir: clean})
		}
	}
	return out
}

func extractUserTextFromJSONRecord(obj map[string]any) string {
	role, _ := obj["role"].(string)
	typ, _ := obj["type"].(string)
	if role == "user" || typ == "user" || typ == "user_message" {
		if txt, ok := obj["content"].(string); ok && strings.TrimSpace(txt) != "" {
			return txt
		}
		if txt, ok := obj["text"].(string); ok && strings.TrimSpace(txt) != "" {
			return txt
		}
		if msg, ok := obj["message"].(map[string]any); ok {
			if txt, ok := msg["content"].(string); ok && strings.TrimSpace(txt) != "" {
				return txt
			}
		}
	}
	if payload, ok := obj["payload"].(map[string]any); ok {
		pType, _ := payload["type"].(string)
		pRole, _ := payload["role"].(string)
		if pType == "user_message" {
			if txt, ok := payload["message"].(string); ok && strings.TrimSpace(txt) != "" {
				return txt
			}
		}
		if pRole == "user" {
			if txt, ok := payload["content"].(string); ok && strings.TrimSpace(txt) != "" {
				return txt
			}
			if items, ok := payload["content"].([]any); ok {
				for _, item := range items {
					m, _ := item.(map[string]any)
					if m == nil {
						continue
					}
					if txt, ok := m["text"].(string); ok && strings.TrimSpace(txt) != "" {
						return txt
					}
				}
			}
		}
	}
	return ""
}

func extractUserLinesFromJSONL(path string, maxBytes int64) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxBytes))
	if err != nil || len(raw) == 0 {
		return nil
	}
	var out []string
	for _, line := range bytes.Split(raw, []byte{'\n'}) {
		if len(line) == 0 || len(line) > 32*1024 {
			continue
		}
		var obj map[string]any
		if json.Unmarshal(line, &obj) != nil {
			continue
		}
		if txt := extractUserTextFromJSONRecord(obj); txt != "" {
			out = append(out, txt)
		}
	}
	return out
}

func (a *AgentRuntime) handleBrainVaultRuminate(ctx context.Context, days int, includeCLIs, writeReport bool) (brainRuminateReport, error) {
	if days <= 0 {
		days = 30
	}
	if days > 180 {
		days = 180
	}
	root := a.resolveBrainVaultRoot()
	if root == "" {
		return brainRuminateReport{}, coreInvalid("brain vault unavailable for in-memory database")
	}
	if err := ensureBrainVaultScaffold(root); err != nil {
		return brainRuminateReport{}, err
	}

	cutoff := time.Now().UTC().AddDate(0, 0, -days)
	existingCorpus := strings.Builder{}
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, wErr error) error {
		if wErr != nil || d.IsDir() || !strings.HasSuffix(strings.ToLower(d.Name()), ".md") {
			return nil
		}
		if b, rErr := os.ReadFile(p); rErr == nil {
			existingCorpus.WriteString(strings.ToLower(string(b)))
			existingCorpus.WriteByte('\n')
		}
		return nil
	})
	existingLower := existingCorpus.String()

	type cluster struct {
		summary  string
		category string
		sample   string
		count    int
		sources  map[string]bool
	}
	clusters := map[string]*cluster{}
	sourcesUsed := map[string]bool{}
	msgScanned := 0

	ingestMessage := func(source, raw string) {
		msgScanned++
		ok, cat := looksLikeDurableCorrection(raw)
		if !ok {
			return
		}
		redacted := redactRuminateText(raw)
		if redacted == "" {
			return
		}
		// Skip if already captured in brain/
		if strings.Contains(existingLower, strings.ToLower(truncateRunes(redacted, 24))) {
			return
		}
		stem := normalizeDreamMemoryKey(truncateRunes(redacted, 48))
		if stem == "" {
			return
		}
		c := clusters[stem]
		if c == nil {
			c = &cluster{
				summary:  truncateRunes(redacted, 72),
				category: cat,
				sample:   redacted,
				sources:  map[string]bool{},
			}
			clusters[stem] = c
		}
		c.count++
		c.sources[source] = true
	}

	// 1. Scan Nisoo companion_messages
	if a.configStore != nil && a.configStore.db != nil {
		sourcesUsed["nisoo"] = true
		rows, err := a.configStore.readOrPrimaryDB().QueryContext(ctx,
			`SELECT content FROM companion_messages WHERE role = 'user' AND created_at >= ? ORDER BY id DESC LIMIT 600`,
			cutoff.Format(time.RFC3339))
		if err == nil {
			for rows.Next() {
				var content string
				if rows.Scan(&content) == nil {
					ingestMessage("nisoo", content)
				}
			}
			_ = rows.Close()
		}
	}

	// 2. Bounded read-only scan over local CLI logs (Codex / Claude / Antigravity)
	if includeCLIs {
		for _, src := range collectLocalCLIConversationDirs() {
			sourcesUsed[src.label] = true
			type fileWithMod struct {
				path string
				mod  time.Time
			}
			var recent []fileWithMod
			if src.label == "antigravity" {
				// Direct O(1) lookup per conversation folder; avoids walking .user_uploaded/scratch/media
				if entries, dErr := os.ReadDir(src.dir); dErr == nil {
					for _, ent := range entries {
						if !ent.IsDir() {
							continue
						}
						cand := filepath.Join(src.dir, ent.Name(), ".system_generated", "logs", "transcript.jsonl")
						if info, sErr := os.Stat(cand); sErr == nil && !info.IsDir() && info.ModTime().After(cutoff) {
							recent = append(recent, fileWithMod{path: cand, mod: info.ModTime()})
						}
					}
				}
			} else {
				_ = filepath.WalkDir(src.dir, func(p string, d fs.DirEntry, wErr error) error {
					if wErr != nil {
						return nil
					}
					if d.IsDir() {
						name := strings.ToLower(d.Name())
						if name == ".git" || name == "node_modules" || name == ".user_uploaded" || name == "scratch" || name == "browser_sandbox" {
							return fs.SkipDir
						}
						return nil
					}
					lower := strings.ToLower(d.Name())
					if !strings.HasSuffix(lower, ".jsonl") || lower == "transcript_full.jsonl" {
						return nil
					}
					if info, sErr := d.Info(); sErr == nil && info.ModTime().After(cutoff) {
						recent = append(recent, fileWithMod{path: p, mod: info.ModTime()})
					}
					if len(recent) >= 120 {
						return fs.SkipAll
					}
					return nil
				})
			}
			sort.Slice(recent, func(i, j int) bool { return recent[i].mod.After(recent[j].mod) })
			if len(recent) > 16 {
				recent = recent[:16]
			}
			for _, f := range recent {
				for _, line := range extractUserLinesFromJSONL(f.path, 128*1024) {
					ingestMessage(src.label, line)
				}
			}
		}
	}

	candidates := make([]brainRuminateCandidate, 0, len(clusters))
	for stem, c := range clusters {
		srcs := make([]string, 0, len(c.sources))
		for k := range c.sources {
			srcs = append(srcs, k)
		}
		sort.Strings(srcs)
		sum := sha256.Sum256([]byte(stem))
		candidates = append(candidates, brainRuminateCandidate{
			ID:            "rum-" + hex.EncodeToString(sum[:5]),
			Summary:       c.summary,
			Category:      c.category,
			Occurrences:   c.count,
			Sources:       srcs,
			SampleText:    c.sample,
			SuggestedSlug: slugifyBrainTitle(truncateRunes(c.summary, 28)),
		})
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].Occurrences != candidates[j].Occurrences {
			return candidates[i].Occurrences > candidates[j].Occurrences
		}
		return candidates[i].Summary < candidates[j].Summary
	})
	if len(candidates) > 15 {
		candidates = candidates[:15]
	}

	sourceList := make([]string, 0, len(sourcesUsed))
	for k := range sourcesUsed {
		sourceList = append(sourceList, k)
	}
	sort.Strings(sourceList)

	reportRel := ""
	if writeReport && len(candidates) > 0 {
		dayTag := time.Now().UTC().Format("2006-01-02")
		reportRel = "ruminations/" + dayTag + ".md"
		var sb strings.Builder
		sb.WriteString("# 历史反刍候选（")
		sb.WriteString(dayTag)
		sb.WriteString("）\n\n")
		fmt.Fprintf(&sb, "> 扫描最近 %d 天 · 数据源：%s · 共扫描 %d 条用户消息\n\n",
			days, strings.Join(sourceList, ", "), msgScanned)
		for _, cand := range candidates {
			fmt.Fprintf(&sb, "- **[%s · 命中 %d 次 · %s]** %s\n",
				cand.Category, cand.Occurrences, strings.Join(cand.Sources, "+"), cand.SampleText)
		}
		_ = writeAtomicTextFile(filepath.Join(root, filepath.FromSlash(reportRel)), sb.String())
	}

	_, _, noteCount, _ := a.syncBrainVaultAndStatus(ctx)
	return brainRuminateReport{
		DaysScanned:     days,
		SourcesScanned:  sourceList,
		MessagesScanned: msgScanned,
		Candidates:      candidates,
		ReportRelPath:   reportRel,
		VaultNoteCount:  noteCount,
		ExecutedAt:      time.Now().UTC().Format(time.RFC3339),
	}, nil
}

func (a *AgentRuntime) handleBrainVaultRoutes(w http.ResponseWriter, r *http.Request, path string) error {
	ctx := r.Context()
	switch path {
	case brainVaultStatusPath:
		if r.Method != http.MethodGet {
			return mgmtMethodNotAllowed()
		}
		st, _, _, err := a.syncBrainVaultAndStatus(ctx)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, st)
		return nil

	case brainVaultReindexPath:
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		st, _, _, err := a.syncBrainVaultAndStatus(ctx)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, st)
		return nil

	case brainVaultReflectPath:
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		var req brainReflectRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256*1024)).Decode(&req); err != nil {
			return coreInvalid("invalid reflect payload")
		}
		res, err := a.handleBrainVaultReflect(ctx, req)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, res)
		return nil

	case brainVaultMeditatePath:
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		var req struct {
			DryRun bool `json:"dryRun"`
		}
		if r.Body != nil {
			_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req)
		}
		res, err := a.handleBrainVaultMeditate(ctx, req.DryRun)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, res)
		return nil

	case brainVaultRuminatePath:
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		var req struct {
			Days           int  `json:"days"`
			IncludeCLIs    *bool `json:"includeLocalCLIs"`
			WriteReport    bool `json:"writeReport"`
		}
		if r.Body != nil {
			_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req)
		}
		includeCLIs := true
		if req.IncludeCLIs != nil {
			includeCLIs = *req.IncludeCLIs
		}
		res, err := a.handleBrainVaultRuminate(ctx, req.Days, includeCLIs, req.WriteReport)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, res)
		return nil

	default:
		return mgmtNotFound("route")
	}
}
