package main

import (
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"go.yaml.in/yaml/v3"
)

const (
	maxFileSkillCount = 64
	maxFileSkillBytes = 32 * 1024
)

type fileSkillCacheEntry struct {
	size    int64
	modNano int64
	skill   mgmtSkill
	ok      bool
}

var (
	fileSkillCacheMu sync.RWMutex
	fileSkillCache   = make(map[string]fileSkillCacheEntry)
)

func invalidateFileSkillCache() {
	fileSkillCacheMu.Lock()
	clear(fileSkillCache)
	fileSkillCacheMu.Unlock()
}

func resolveSkillsDirs(configDBPath string) []string {
	var dirs []string
	seen := map[string]bool{}
	addDir := func(candidate string) {
		trimmed := strings.TrimSpace(candidate)
		if trimmed == "" {
			return
		}
		cleaned := filepath.Clean(trimmed)
		if cleaned == "." || cleaned == "" {
			return
		}
		if !seen[cleaned] {
			seen[cleaned] = true
			dirs = append(dirs, cleaned)
		}
	}

	if envDirs := nisooEnv("SKILLS_DIR"); envDirs != "" {
		for _, part := range filepath.SplitList(envDirs) {
			addDir(part)
		}
		return dirs
	}

	trimmedDB := strings.TrimSpace(configDBPath)
	if trimmedDB != "" && trimmedDB != ":memory:" && !strings.HasPrefix(trimmedDB, "file:") {
		addDir(filepath.Join(filepath.Dir(trimmedDB), "skills"))
	}
	return dirs
}

func (s *coreConfigStore) skillsDirs() []string {
	if s == nil {
		return resolveSkillsDirs("")
	}
	return resolveSkillsDirs(s.dbPath)
}

func (s *coreConfigStore) fileSkillCatalog() []mgmtSkill {
	dirs := s.skillsDirs()
	if len(dirs) == 0 {
		return nil
	}
	var loaded []mgmtSkill
	seenIDs := map[string]bool{}
	for _, rootDir := range dirs {
		realRoot, err := filepath.EvalSymlinks(rootDir)
		if err != nil {
			continue
		}
		entries, err := os.ReadDir(realRoot)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if len(loaded) >= maxFileSkillCount {
				break
			}
			slug := strings.TrimSpace(entry.Name())
			if slug == "" || strings.HasPrefix(slug, ".") {
				continue
			}
			candidatePath := filepath.Join(realRoot, slug, "SKILL.md")
			skill, ok := loadSingleFileSkill(realRoot, slug, candidatePath)
			if !ok || seenIDs[skill.ID] {
				continue
			}
			seenIDs[skill.ID] = true
			loaded = append(loaded, skill)
		}
		if len(loaded) >= maxFileSkillCount {
			break
		}
	}
	sort.Slice(loaded, func(i, j int) bool {
		if loaded[i].Priority != loaded[j].Priority {
			return loaded[i].Priority > loaded[j].Priority
		}
		return loaded[i].ID < loaded[j].ID
	})
	return loaded
}

func loadSingleFileSkill(realRoot, slug, candidatePath string) (mgmtSkill, bool) {
	realPath, err := filepath.EvalSymlinks(candidatePath)
	if err != nil {
		return mgmtSkill{}, false
	}
	if !isPathWithinRoot(realRoot, realPath) {
		return mgmtSkill{}, false
	}
	statInfo, err := os.Stat(realPath)
	if err != nil || !statInfo.Mode().IsRegular() || statInfo.Size() == 0 || statInfo.Size() > maxFileSkillBytes {
		return mgmtSkill{}, false
	}
	cacheKey := realRoot + "\x00" + slug + "\x00" + realPath
	modNano := statInfo.ModTime().UnixNano()
	fileSkillCacheMu.RLock()
	if cached, hit := fileSkillCache[cacheKey]; hit && cached.size == statInfo.Size() && cached.modNano == modNano {
		fileSkillCacheMu.RUnlock()
		return cached.skill, cached.ok
	}
	fileSkillCacheMu.RUnlock()

	f, err := os.Open(realPath)
	if err != nil {
		return mgmtSkill{}, false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > maxFileSkillBytes {
		return mgmtSkill{}, false
	}
	rawBytes, err := io.ReadAll(io.LimitReader(f, maxFileSkillBytes+1))
	if err != nil || len(rawBytes) == 0 || len(rawBytes) > maxFileSkillBytes {
		return mgmtSkill{}, false
	}
	skill := parseSkillMarkdown(slug, string(rawBytes), info.ModTime().UTC().Format("2006-01-02T15:04:05Z"))
	// Merge optional sibling skill.yaml metadata (e.g. include_in_prompt: false, session_isolated: true).
	yamlPath := filepath.Join(filepath.Dir(realPath), "skill.yaml")
	if yReal, yErr := filepath.EvalSymlinks(yamlPath); yErr == nil && isPathWithinRoot(realRoot, yReal) {
		if yInfo, sErr := os.Stat(yReal); sErr == nil && yInfo.Mode().IsRegular() && yInfo.Size() > 0 && yInfo.Size() <= 16*1024 {
			if yBytes, rErr := os.ReadFile(yReal); rErr == nil {
				applySiblingSkillYAML(&skill, string(yBytes))
			}
		}
	}
	ok := skill.Name != "" && skill.Instructions != ""
	fileSkillCacheMu.Lock()
	if len(fileSkillCache) >= maxFileSkillCount*4 {
		clear(fileSkillCache)
	}
	fileSkillCache[cacheKey] = fileSkillCacheEntry{
		size:    info.Size(),
		modNano: info.ModTime().UnixNano(),
		skill:   skill,
		ok:      ok,
	}
	fileSkillCacheMu.Unlock()
	return skill, ok
}

func isPathWithinRoot(rootDir, targetPath string) bool {
	rel, err := filepath.Rel(rootDir, targetPath)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func parseSkillMarkdown(slug, raw, modTime string) mgmtSkill {
	raw = strings.TrimPrefix(raw, "\uFEFF")
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	meta := map[string][]string{}
	body := strings.TrimSpace(normalized)
	if strings.HasPrefix(normalized, "---\n") {
		rest := normalized[4:]
		if endIdx := strings.Index(rest, "\n---\n"); endIdx >= 0 {
			meta = parseSkillFrontmatter(rest[:endIdx])
			body = strings.TrimSpace(rest[endIdx+5:])
		} else if strings.HasSuffix(strings.TrimSpace(rest), "---") {
			if last := strings.LastIndex(rest, "\n---"); last >= 0 {
				meta = parseSkillFrontmatter(rest[:last])
				body = strings.TrimSpace(rest[last+4:])
			}
		}
	}

	name := firstFrontmatterValue(meta, "name", slug)
	description := firstFrontmatterValue(meta, "description", "")
	if description == "" {
		description = firstNonEmptyLine(body)
	}
	enabled := true
	if rawEnabled := strings.ToLower(firstFrontmatterValue(meta, "enabled", "true")); rawEnabled == "false" || rawEnabled == "0" || rawEnabled == "no" {
		enabled = false
	}
	activationMode := strings.ToLower(firstFrontmatterValue(meta, "activation_mode", firstFrontmatterValue(meta, "activationmode", "any")))
	if activationMode != "always" && activationMode != "any" && activationMode != "all" {
		activationMode = "any"
	}
	priority := 50
	if rawPriority := firstFrontmatterValue(meta, "priority", ""); rawPriority != "" {
		if parsed, err := strconv.Atoi(rawPriority); err == nil {
			if parsed < -1000 {
				parsed = -1000
			} else if parsed > 1000 {
				parsed = 1000
			}
			priority = parsed
		}
	}
	authorities := nonEmptyFrontmatterList(meta, "allowed_authorities", "allowedauthorities", "authority")
	if len(authorities) == 0 {
		authorities = []string{"member", "admin"}
	}
	triggers := nonEmptyFrontmatterList(meta, "triggers", "keywords")
	if len(triggers) == 0 && activationMode != "always" {
		triggers = deriveSkillTriggers(slug, name)
	}
	requiredTools := nonEmptyFrontmatterList(meta, "required_tools", "requiredtools", "tools")
	requiredMCP := nonEmptyFrontmatterList(meta, "required_mcp_servers", "requiredmcpservers", "mcp")
	includeInPrompt := true
	if rawInc := strings.ToLower(firstFrontmatterValue(meta, "include_in_prompt", firstFrontmatterValue(meta, "includeinprompt", ""))); rawInc == "false" || rawInc == "0" || rawInc == "no" {
		includeInPrompt = false
	}
	sessionIsolated := !includeInPrompt
	if rawIso := strings.ToLower(firstFrontmatterValue(meta, "session_isolated", firstFrontmatterValue(meta, "sessionisolated", ""))); rawIso == "true" || rawIso == "1" || rawIso == "yes" {
		sessionIsolated = true
		includeInPrompt = false
	}
	isolateMemory := sessionIsolated
	if rawMem := strings.ToLower(firstFrontmatterValue(meta, "isolate_memory", firstFrontmatterValue(meta, "isolatememory", ""))); rawMem != "" {
		isolateMemory = rawMem == "true" || rawMem == "1" || rawMem == "yes"
	}

	schedule := strings.TrimSpace(firstFrontmatterValue(meta, "schedule", firstFrontmatterValue(meta, "cron", "")))

	return mgmtSkill{
		ID:                 "file:" + slug,
		Source:             "file",
		Name:               name,
		Description:        truncateRunes(description, 240),
		Instructions:       body,
		Enabled:            enabled,
		ActivationMode:     activationMode,
		IncludeInPrompt:    includeInPrompt,
		SessionIsolated:    sessionIsolated,
		IsolateMemory:      isolateMemory,
		Triggers:           triggers,
		AttachmentKinds:    nonEmptyFrontmatterList(meta, "attachment_kinds", "attachmentkinds", "attachments"),
		RequiredTools:      requiredTools,
		RequiredMCPServers: requiredMCP,
		AllowedAuthorities: authorities,
		PersonaIDs:         nonEmptyFrontmatterList(meta, "persona_ids", "personaids"),
		Priority:           priority,
		Schedule:           schedule,
		CreatedAt:          modTime,
		UpdatedAt:          modTime,
	}
}

func applySiblingSkillYAML(skill *mgmtSkill, rawYAML string) {
	if skill == nil || strings.TrimSpace(rawYAML) == "" {
		return
	}
	meta := parseSkillFrontmatter(rawYAML)
	if title := firstFrontmatterValue(meta, "title", firstFrontmatterValue(meta, "name", "")); title != "" && (skill.Name == "" || skill.Name == strings.TrimPrefix(skill.ID, "file:")) {
		skill.Name = title
	}
	if desc := firstFrontmatterValue(meta, "description", ""); desc != "" && skill.Description == "" {
		skill.Description = truncateRunes(desc, 240)
	}
	if rawEnabled := strings.ToLower(firstFrontmatterValue(meta, "enabled", "")); rawEnabled == "false" || rawEnabled == "0" || rawEnabled == "no" {
		skill.Enabled = false
	}
	if rawInc := strings.ToLower(firstFrontmatterValue(meta, "include_in_prompt", firstFrontmatterValue(meta, "includeinprompt", ""))); rawInc == "false" || rawInc == "0" || rawInc == "no" {
		skill.IncludeInPrompt = false
		skill.SessionIsolated = true
		skill.IsolateMemory = true
	}
	if rawIso := strings.ToLower(firstFrontmatterValue(meta, "session_isolated", firstFrontmatterValue(meta, "sessionisolated", ""))); rawIso == "true" || rawIso == "1" || rawIso == "yes" {
		skill.SessionIsolated = true
		skill.IncludeInPrompt = false
		skill.IsolateMemory = true
	}
	if rawMem := strings.ToLower(firstFrontmatterValue(meta, "isolate_memory", firstFrontmatterValue(meta, "isolatememory", ""))); rawMem != "" {
		skill.IsolateMemory = rawMem == "true" || rawMem == "1" || rawMem == "yes"
	}
}

func parseSkillFrontmatter(raw string) map[string][]string {
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(raw), &doc); err == nil && doc != nil {
		result := map[string][]string{}
		for rawKey, rawVal := range doc {
			key := strings.ToLower(strings.TrimSpace(rawKey))
			if key == "" || rawVal == nil {
				continue
			}
			appendYAMLValues(result, key, rawVal)
		}
		return result
	}
	return parseSkillFrontmatterFallback(raw)
}

func appendYAMLValues(target map[string][]string, key string, rawVal any) {
	switch val := rawVal.(type) {
	case string:
		trimmed := strings.TrimSpace(val)
		if trimmed == "" {
			return
		}
		if isCommaSplitSkillKey(key) && strings.Contains(trimmed, ",") {
			for _, part := range strings.Split(trimmed, ",") {
				item := unquoteFrontmatterScalar(part)
				if item != "" {
					target[key] = append(target[key], item)
				}
			}
			return
		}
		target[key] = append(target[key], trimmed)
	case bool:
		if val {
			target[key] = append(target[key], "true")
		} else {
			target[key] = append(target[key], "false")
		}
	case int:
		target[key] = append(target[key], strconv.Itoa(val))
	case int64:
		target[key] = append(target[key], strconv.FormatInt(val, 10))
	case uint64:
		target[key] = append(target[key], strconv.FormatUint(val, 10))
	case float64:
		target[key] = append(target[key], strconv.FormatFloat(val, 'f', -1, 64))
	case []any:
		for _, elem := range val {
			appendYAMLValues(target, key, elem)
		}
	}
}

func isCommaSplitSkillKey(key string) bool {
	switch key {
	case "triggers", "keywords",
		"required_tools", "requiredtools", "tools",
		"allowed_authorities", "allowedauthorities", "authority",
		"attachment_kinds", "attachmentkinds", "attachments",
		"required_mcp_servers", "requiredmcpservers", "mcp",
		"persona_ids", "personaids":
		return true
	}
	return false
}

func parseSkillFrontmatterFallback(raw string) map[string][]string {
	result := map[string][]string{}
	currentListKey := ""
	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(trimmed, "- ") && currentListKey != "" {
			item := unquoteFrontmatterScalar(strings.TrimSpace(trimmed[2:]))
			if item != "" {
				result[currentListKey] = append(result[currentListKey], item)
			}
			continue
		}
		colon := strings.IndexByte(trimmed, ':')
		if colon <= 0 {
			currentListKey = ""
			continue
		}
		key := strings.ToLower(strings.TrimSpace(trimmed[:colon]))
		val := strings.TrimSpace(trimmed[colon+1:])
		if val == "" {
			currentListKey = key
			continue
		}
		currentListKey = ""
		if strings.HasPrefix(val, "[") && strings.HasSuffix(val, "]") {
			inner := strings.TrimSpace(val[1 : len(val)-1])
			for _, part := range strings.Split(inner, ",") {
				item := unquoteFrontmatterScalar(strings.TrimSpace(part))
				if item != "" {
					result[key] = append(result[key], item)
				}
			}
			continue
		}
		scalar := unquoteFrontmatterScalar(val)
		if isCommaSplitSkillKey(key) && strings.Contains(scalar, ",") {
			for _, part := range strings.Split(scalar, ",") {
				item := unquoteFrontmatterScalar(strings.TrimSpace(part))
				if item != "" {
					result[key] = append(result[key], item)
				}
			}
			continue
		}
		if scalar != "" {
			result[key] = append(result[key], scalar)
		}
	}
	return result
}

func unquoteFrontmatterScalar(value string) string {
	value = strings.TrimSpace(value)
	if len(value) >= 2 {
		if (value[0] == '"' && value[len(value)-1] == '"') || (value[0] == '\'' && value[len(value)-1] == '\'') {
			return strings.TrimSpace(value[1 : len(value)-1])
		}
	}
	return value
}

func firstFrontmatterValue(meta map[string][]string, key, fallback string) string {
	if vals := meta[key]; len(vals) > 0 && strings.TrimSpace(vals[0]) != "" {
		return strings.TrimSpace(vals[0])
	}
	return fallback
}

func nonEmptyFrontmatterList(meta map[string][]string, keys ...string) []string {
	for _, key := range keys {
		if vals := meta[key]; len(vals) > 0 {
			out := make([]string, 0, len(vals))
			for _, item := range vals {
				if trimmed := strings.TrimSpace(item); trimmed != "" {
					out = append(out, trimmed)
				}
			}
			if len(out) > 0 {
				return out
			}
		}
	}
	return []string{}
}

func firstNonEmptyLine(body string) string {
	for _, line := range strings.Split(body, "\n") {
		trimmed := strings.TrimSpace(strings.TrimLeft(line, "#*- "))
		if trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func deriveSkillTriggers(slug, name string) []string {
	triggers := []string{"/skill " + slug}
	if name != "" && !strings.EqualFold(name, slug) {
		triggers = append(triggers, "/skill "+name, name)
	}
	if len([]rune(slug)) >= 3 {
		triggers = append(triggers, slug)
	}
	return triggers
}
