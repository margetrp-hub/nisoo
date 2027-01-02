package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"
)

const defaultClawHubBaseURL = "https://clawhub.ai"

type managedSkillWriteSpec struct {
	Slug               string
	Name               string
	Description        string
	Instructions       string
	Enabled            bool
	ActivationMode     string
	Triggers           []string
	AttachmentKinds    []string
	RequiredTools      []string
	RequiredMCPServers []string
	AllowedAuthorities []string
	PersonaIDs         []string
	Priority           int
}

func writeManagedSkillMarkdown(skillsRoot string, spec managedSkillWriteSpec) (mgmtSkill, error) {
	slug := strings.TrimSpace(strings.ToLower(spec.Slug))
	if !skillSlugPattern.MatchString(slug) {
		return mgmtSkill{}, errors.New("slug must match ^[a-z0-9][a-z0-9-]{1,47}$")
	}
	name := strings.TrimSpace(spec.Name)
	description := strings.TrimSpace(spec.Description)
	instructions := strings.TrimSpace(spec.Instructions)
	if name == "" || instructions == "" {
		return mgmtSkill{}, errors.New("name and instructions are required")
	}
	if description == "" {
		description = firstNonEmptyLine(instructions)
	}
	if len(instructions) > maxSavedSkillBytes {
		return mgmtSkill{}, fmt.Errorf("skill instructions exceed %d bytes limit", maxSavedSkillBytes)
	}
	activationMode := strings.ToLower(strings.TrimSpace(spec.ActivationMode))
	if activationMode != "always" && activationMode != "any" && activationMode != "all" {
		activationMode = "any"
	}
	triggers := spec.Triggers
	if len(triggers) == 0 && activationMode != "always" {
		triggers = deriveSkillTriggers(slug, name)
	}
	authorities := spec.AllowedAuthorities
	if len(authorities) == 0 {
		authorities = []string{"admin"}
	}
	priority := spec.Priority
	if priority == 0 {
		priority = 75
	}

	frontmatter := map[string]any{
		"name":                name,
		"description":         truncateRunes(description, 220),
		"enabled":             spec.Enabled,
		"activation_mode":     activationMode,
		"allowed_authorities": authorities,
		"priority":            priority,
	}
	if len(triggers) > 0 {
		frontmatter["triggers"] = triggers
	}
	if len(spec.AttachmentKinds) > 0 {
		frontmatter["attachment_kinds"] = spec.AttachmentKinds
	}
	if len(spec.RequiredTools) > 0 {
		frontmatter["required_tools"] = spec.RequiredTools
	}
	if len(spec.RequiredMCPServers) > 0 {
		frontmatter["required_mcp_servers"] = spec.RequiredMCPServers
	}
	if len(spec.PersonaIDs) > 0 {
		frontmatter["persona_ids"] = spec.PersonaIDs
	}

	yamlBytes, err := yaml.Marshal(frontmatter)
	if err != nil {
		return mgmtSkill{}, err
	}

	var md strings.Builder
	md.WriteString("---\n")
	md.Write(yamlBytes)
	md.WriteString("---\n\n")
	md.WriteString(instructions)
	md.WriteByte('\n')

	if md.Len() > maxFileSkillBytes {
		return mgmtSkill{}, fmt.Errorf("rendered SKILL.md exceeds %d bytes limit", maxFileSkillBytes)
	}

	if err = os.MkdirAll(skillsRoot, 0o755); err != nil {
		return mgmtSkill{}, err
	}
	realRoot, err := filepath.EvalSymlinks(skillsRoot)
	if err != nil {
		return mgmtSkill{}, fmt.Errorf("failed to resolve skills root directory: %w", err)
	}
	skillDir := filepath.Join(realRoot, slug)
	if !isPathWithinRoot(realRoot, skillDir) {
		return mgmtSkill{}, errors.New("skill path escapes skills directory")
	}
	if dirInfo, statErr := os.Lstat(skillDir); statErr == nil {
		if dirInfo.Mode()&os.ModeSymlink != 0 || !dirInfo.IsDir() {
			return mgmtSkill{}, errors.New("skill directory must not be a symlink or non-directory")
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return mgmtSkill{}, statErr
	}
	if err = os.MkdirAll(skillDir, 0o755); err != nil {
		return mgmtSkill{}, err
	}
	realSkillDir, err := filepath.EvalSymlinks(skillDir)
	if err != nil || !isPathWithinRoot(realRoot, realSkillDir) {
		return mgmtSkill{}, errors.New("skill directory escapes skills root")
	}
	targetFile := filepath.Join(realSkillDir, "SKILL.md")
	tmpFile, err := os.CreateTemp(realSkillDir, ".SKILL.md-*.tmp")
	if err != nil {
		return mgmtSkill{}, err
	}
	tmpPath := tmpFile.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()
	if err = tmpFile.Chmod(0o600); err != nil {
		_ = tmpFile.Close()
		return mgmtSkill{}, err
	}
	if _, err = tmpFile.WriteString(md.String()); err != nil {
		_ = tmpFile.Close()
		return mgmtSkill{}, err
	}
	if err = tmpFile.Close(); err != nil {
		return mgmtSkill{}, err
	}
	if err = os.Rename(tmpPath, targetFile); err != nil {
		return mgmtSkill{}, err
	}
	cleanupTmp = false
	invalidateFileSkillCache()
	loaded, ok := loadSingleFileSkill(realRoot, slug, targetFile)
	if !ok {
		return mgmtSkill{}, errors.New("failed to reload written SKILL.md")
	}
	return loaded, nil
}

func resolveRemoteSkillURL(rawInput, clawhubBase string) (string, string, error) {
	trimmed := strings.TrimSpace(rawInput)
	if trimmed == "" {
		return "", "", errors.New("skill url is required")
	}
	if lowerTrimmed := strings.ToLower(trimmed); strings.HasPrefix(lowerTrimmed, "clawhub:") {
		slug := strings.TrimSpace(strings.TrimPrefix(lowerTrimmed, "clawhub:"))
		slug = strings.TrimPrefix(slug, "@")
		if idx := strings.LastIndex(slug, "/"); idx >= 0 {
			slug = slug[idx+1:]
		}
		if !skillSlugPattern.MatchString(slug) {
			return "", "", errors.New("invalid clawhub skill slug")
		}
		base := strings.TrimRight(strings.TrimSpace(clawhubBase), "/")
		if base == "" {
			base = defaultClawHubBaseURL
		}
		return base + "/api/v1/skills/" + url.PathEscape(slug), slug, nil
	}

	parsed, err := url.Parse(trimmed)
	if err != nil || parsed == nil {
		return "", "", errors.New("invalid skill URL")
	}
	scheme := strings.ToLower(strings.TrimSpace(parsed.Scheme))
	if scheme != "http" && scheme != "https" {
		return "", "", errors.New("only http, https, or clawhub:<slug> are supported")
	}
	// Convert GitHub web blob URL to raw.githubusercontent.com
	if strings.EqualFold(parsed.Hostname(), "github.com") {
		parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
		if len(parts) >= 5 && parts[2] == "blob" {
			rawPath := "/" + parts[0] + "/" + parts[1] + "/" + strings.Join(parts[3:], "/")
			parsed = &url.URL{
				Scheme: "https",
				Host:   "raw.githubusercontent.com",
				Path:   rawPath,
			}
		}
	}

	suggestedSlug := deriveSlugFromSkillURLPath(parsed.Path)
	return parsed.String(), suggestedSlug, nil
}

func deriveSlugFromSkillURLPath(urlPath string) string {
	cleanPath := path.Clean("/" + strings.TrimSpace(urlPath))
	base := path.Base(cleanPath)
	var candidate string
	if strings.EqualFold(base, "SKILL.md") || strings.EqualFold(base, "skill.md") {
		candidate = path.Base(path.Dir(cleanPath))
	} else {
		candidate = strings.TrimSuffix(base, path.Ext(base))
	}
	candidate = strings.ToLower(strings.TrimSpace(candidate))
	var b strings.Builder
	for _, r := range candidate {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		} else if r == '_' || r == '.' || r == ' ' {
			b.WriteByte('-')
		}
		if b.Len() >= 48 {
			break
		}
	}
	slug := strings.Trim(b.String(), "-")
	if skillSlugPattern.MatchString(slug) {
		return slug
	}
	return "imported-skill"
}

func extractRemoteSkillMarkdownPayload(body []byte) string {
	trimmed := strings.TrimSpace(string(body))
	if strings.HasPrefix(trimmed, "{") {
		var envelope map[string]any
		if json.Unmarshal(body, &envelope) == nil && envelope != nil {
			for _, key := range []string{"markdown", "skillMd", "skill_md", "content", "raw"} {
				if val, ok := envelope[key].(string); ok && strings.TrimSpace(val) != "" {
					return val
				}
			}
			if dataObj, ok := envelope["data"].(map[string]any); ok {
				for _, key := range []string{"markdown", "skillMd", "skill_md", "content", "raw"} {
					if val, ok := dataObj[key].(string); ok && strings.TrimSpace(val) != "" {
						return val
					}
				}
			}
		}
	}
	return string(body)
}

func (a *AgentRuntime) importSkillFromURL(
	ctx context.Context,
	rawURL string,
	preferredSlug string,
	adminOnly bool,
) (mgmtSkill, string, error) {
	if a == nil || a.configStore == nil {
		return mgmtSkill{}, "", errors.New("configuration store is unavailable")
	}
	dirs := a.configStore.skillsDirs()
	if len(dirs) == 0 {
		return mgmtSkill{}, "", errors.New("no writable skills directory is configured")
	}
	resolvedURL, suggestedSlug, err := resolveRemoteSkillURL(rawURL, a.clawhubBaseURL)
	if err != nil {
		return mgmtSkill{}, "", err
	}
	slug := strings.TrimSpace(strings.ToLower(preferredSlug))
	if slug == "" {
		slug = suggestedSlug
	}
	if !skillSlugPattern.MatchString(slug) {
		return mgmtSkill{}, "", errors.New("slug must match ^[a-z0-9][a-z0-9-]{1,47}$")
	}

	finalURL, _, body, err := a.safeFetchURL(ctx, resolvedURL)
	if err != nil {
		return mgmtSkill{}, "", err
	}
	if len(body) == 0 || len(body) > maxFileSkillBytes {
		return mgmtSkill{}, "", fmt.Errorf("remote SKILL.md size %d bytes is invalid (limit %d bytes)", len(body), maxFileSkillBytes)
	}
	rawMarkdown := extractRemoteSkillMarkdownPayload(body)
	parsed := parseSkillMarkdown(slug, rawMarkdown, mgmtNow())
	if strings.TrimSpace(parsed.Name) == "" || strings.TrimSpace(parsed.Instructions) == "" {
		return mgmtSkill{}, "", errors.New("remote SKILL.md must contain non-empty name/instructions")
	}

	authorities := parsed.AllowedAuthorities
	if adminOnly {
		// Prevent untrusted remote skills from elevating member permissions automatically.
		authorities = []string{"admin"}
	}
	saved, err := writeManagedSkillMarkdown(dirs[0], managedSkillWriteSpec{
		Slug:               slug,
		Name:               parsed.Name,
		Description:        parsed.Description,
		Instructions:       parsed.Instructions,
		Enabled:            parsed.Enabled,
		ActivationMode:     parsed.ActivationMode,
		Triggers:           parsed.Triggers,
		AttachmentKinds:    parsed.AttachmentKinds,
		RequiredTools:      parsed.RequiredTools,
		RequiredMCPServers: parsed.RequiredMCPServers,
		AllowedAuthorities: authorities,
		PersonaIDs:         parsed.PersonaIDs,
		Priority:           parsed.Priority,
	})
	if err != nil {
		return mgmtSkill{}, "", err
	}
	_ = a.configStore.mgmtAudit("import", "skill", saved.ID, []string{"url", "slug"})
	return saved, finalURL, nil
}

type mgmtSkillImportPayload struct {
	URL       *string `json:"url"`
	Slug      *string `json:"slug"`
	AdminOnly *bool   `json:"adminOnly"`
}

func (a *AgentRuntime) handleImportSkillFromURL(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodPost {
		return mgmtMethodNotAllowed()
	}
	var input mgmtSkillImportPayload
	fields, err := decodeCoreObject(r, coreFieldSet("url", "slug", "adminOnly"), "skill import", &input)
	if err != nil {
		return err
	}
	if err = mgmtRejectNullFields(fields); err != nil {
		return err
	}
	if input.URL == nil || strings.TrimSpace(*input.URL) == "" {
		return coreInvalid("url is required")
	}
	slug := ""
	if input.Slug != nil {
		slug = *input.Slug
	}
	adminOnly := true
	if input.AdminOnly != nil {
		adminOnly = *input.AdminOnly
	}
	saved, finalURL, err := a.importSkillFromURL(r.Context(), *input.URL, slug, adminOnly)
	if err != nil {
		return coreInvalid(err.Error())
	}
	mgmtWriteData(w, http.StatusCreated, map[string]any{
		"skill":     saved,
		"sourceUrl": finalURL,
	})
	return nil
}

func installSkillFromURLRuntimeTool() runtimeTool {
	return runtimeTool{
		ID:             "core-install-skill-from-url",
		Name:           "install_skill_from_url",
		Description:    "从公开 SKILL.md 链接、GitHub 文件链接或 clawhub:<slug> 一键下载并热加载安装为本地技能（默认仅管理员可触发，自带 SSRF 与大小校验，仅管理员可用）。",
		AdapterRef:     "core:install_skill_from_url",
		ApprovalMode:   "admin_only",
		RiskLevel:      1,
		TimeoutSeconds: 25,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"url": map[string]any{
					"type":        "string",
					"description": "SKILL.md 原文链接、GitHub blob 链接或 clawhub:<slug>",
				},
				"slug": map[string]any{
					"type":        "string",
					"description": "可选自定义本地技能目录标识（2-48位小写字母/数字/连字符）",
				},
				"adminOnly": map[string]any{
					"type":        "boolean",
					"description": "安全默认 true（仅管理员可触发）；需管理员确认才放开给群员",
				},
			},
			"required": []string{"url"},
		},
	}
}

func (a *AgentRuntime) executeInstallSkillFromURLTool(ctx context.Context, run runRecord, args map[string]any) (toolResult, error) {
	if !run.IsAdmin {
		return toolResult{}, errors.New("install_skill_from_url is restricted to administrators")
	}
	if isSubagentContext(ctx) {
		return toolResult{}, errors.New("subagent may not install skills")
	}
	rawURL := stringArgument(args, "url")
	slug := stringArgument(args, "slug")
	adminOnly := true
	if rawAdminOnly, exists := args["adminOnly"]; exists {
		if b, ok := rawAdminOnly.(bool); ok {
			adminOnly = b
		}
	}
	saved, finalURL, err := a.importSkillFromURL(ctx, rawURL, slug, adminOnly)
	if err != nil {
		return toolResult{}, err
	}
	encoded, _ := json.Marshal(map[string]any{
		"ok":        true,
		"sourceUrl": finalURL,
		"skill":     saved,
	})
	return toolResult{Content: string(encoded)}, nil
}
