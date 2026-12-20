package main

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"erdai-agent-core/internal/voice"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
)

// The operator provisions immutable directories out of band. Clients can only
// select a revision from this instance's catalog, never upload a release here.
var studioNames = map[string]string{
	"kmei":    "K妹",
	"cmei":    "C妹",
	"gmei":    "G妹",
	"hajimi":  "哈吉米",
	"dafeiyu": "大肥鱼",
	"doubao":  "SEED豆包",
	"glm":     "G小谱",
	"qwen":    "千问大小姐",
	"grok":    "X妹",
}
var studioAllowedMediaExts = []string{".mp4", ".webp", ".png", ".jpg"}
var studioDigest = regexp.MustCompile(`^[a-f0-9]{64}$`)

func studioMediaSlotFromFilename(filename string) (string, bool) {
	lower := strings.ToLower(strings.TrimSpace(filename))
	for _, ext := range studioAllowedMediaExts {
		if strings.HasSuffix(lower, ext) {
			slot := strings.TrimSuffix(lower, ext)
			if validAvatarSlots[slot] {
				return slot, true
			}
			return "", false
		}
	}
	return "", false
}

func resolveStudioSlotFilename(dir *os.Root, slot string) (string, bool) {
	for _, ext := range studioAllowedMediaExts {
		name := slot + ext
		f, err := dir.Open(name)
		if err != nil {
			continue
		}
		st, statErr := f.Stat()
		_ = f.Close()
		if statErr == nil && st.Mode().IsRegular() && st.Size() > 0 {
			return name, true
		}
	}
	return "", false
}

type studioRelease struct {
	Schema int               `json:"schema"`
	Pack   nisooPackDocument `json:"pack"`
	States map[string]string `json:"states"`
}

type studioItem struct {
	Revision    string `json:"revision"`
	Active      string `json:"active,omitempty"`
	Previous    string `json:"previous,omitempty"`
	SampleCount int    `json:"sampleCount"`
	StateCount  int    `json:"stateCount"`
	Preview     string `json:"preview"`
}

type studioCatalogCacheEntry struct {
	modTime int64
	size    int64
	catalog map[string]string
}

type studioReleaseCacheKey struct {
	dir     string
	pid     string
	rev     string
	modTime int64
	size    int64
}

type studioReleaseCacheEntry struct {
	rel           studioRelease
	mediaVerified bool
	lastUsed      int64
}

const maxStudioReleaseCache = 64

var (
	studioCacheMu       sync.Mutex
	studioCatalogCache  = map[string]studioCatalogCacheEntry{}
	studioReleaseCache  = map[studioReleaseCacheKey]studioReleaseCacheEntry{}
	studioReleaseSeqGen int64
)

func (a *AgentRuntime) studioDir() string {
	return filepath.Join(filepath.Dir(a.nisooPackRollbackDir()), "workshop")
}

func (a *AgentRuntime) studioCatalog() (map[string]string, error) {
	catPath := filepath.Join(a.studioDir(), "catalog.json")
	info, err := os.Stat(catPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, coreInvalid("内测目录无法读取，请检查内容包")
	}
	modNano := info.ModTime().UnixNano()
	sz := info.Size()
	studioCacheMu.Lock()
	if cached, ok := studioCatalogCache[catPath]; ok && cached.modTime == modNano && cached.size == sz {
		out := make(map[string]string, len(cached.catalog))
		for k, v := range cached.catalog {
			out[k] = v
		}
		studioCacheMu.Unlock()
		return out, nil
	}
	studioCacheMu.Unlock()

	var catalog map[string]string
	f, err := os.Open(catPath)
	if err != nil {
		return nil, coreInvalid("内测目录无法读取，请检查内容包")
	}
	data, readErr := io.ReadAll(io.LimitReader(f, 1<<20+1))
	_ = f.Close()
	if readErr != nil || len(data) > 1<<20 || json.Unmarshal(data, &catalog) != nil {
		return nil, coreInvalid("内测目录无法读取，请检查内容包")
	}
	studioCacheMu.Lock()
	if len(studioCatalogCache) >= 32 {
		clear(studioCatalogCache)
	}
	copyCat := make(map[string]string, len(catalog))
	for k, v := range catalog {
		copyCat[k] = v
	}
	studioCatalogCache[catPath] = studioCatalogCacheEntry{modTime: modNano, size: sz, catalog: copyCat}
	studioCacheMu.Unlock()
	return catalog, nil
}

func (a *AgentRuntime) readStudioRelease(pid, rev string, verifyMedia bool) (studioRelease, error) {
	var rel studioRelease
	invalid := coreInvalid("角色内容校验失败，请刷新目录或重新分发")
	if studioNames[pid] == "" || !studioDigest.MatchString(rev) {
		return rel, invalid
	}
	baseDir := a.studioDir()
	dir, err := os.OpenRoot(filepath.Join(baseDir, rev))
	if err != nil {
		return rel, invalid
	}
	defer dir.Close()
	relFile, err := dir.Open("release.json")
	if err != nil {
		return rel, invalid
	}
	relStat, statErr := relFile.Stat()
	if statErr != nil || !relStat.Mode().IsRegular() || relStat.Size() > nisooPackMaxBytes {
		_ = relFile.Close()
		return rel, invalid
	}
	cacheKey := studioReleaseCacheKey{
		dir:     baseDir,
		pid:     pid,
		rev:     rev,
		modTime: relStat.ModTime().UnixNano(),
		size:    relStat.Size(),
	}
	if !verifyMedia {
		studioCacheMu.Lock()
		if cached, ok := studioReleaseCache[cacheKey]; ok {
			studioReleaseSeqGen++
			cached.lastUsed = studioReleaseSeqGen
			studioReleaseCache[cacheKey] = cached
			studioCacheMu.Unlock()
			_ = relFile.Close()
			return cached.rel, nil
		}
		studioCacheMu.Unlock()
	}
	raw, err := io.ReadAll(io.LimitReader(relFile, nisooPackMaxBytes+1))
	_ = relFile.Close()
	if err != nil || len(raw) > nisooPackMaxBytes || fmt.Sprintf("%x", sha256.Sum256(raw)) != rev || json.Unmarshal(raw, &rel) != nil || rel.Schema != 1 {
		return rel, invalid
	}
	p := &rel.Pack
	if len(p.Personas) != 1 || p.Personas[0].ID != pid || p.Personas[0].Name != studioNames[pid] || p.Personas[0].Namespace != "default" || p.Personas[0].SourceFormat != "nisoo-studio" || p.ContentLicense != "internal-preview" || len(p.Skills)+len(p.Worldbook)+len(p.SharedWorldbooks)+len(p.AppearanceLibraries) != 0 || len(p.Samples) == 0 || len(rel.States) == 0 || rel.States["idle"] == "" {
		return rel, invalid
	}
	if len(p.Voices) > 1 || len(p.RuntimeProfiles) > 1 || (len(p.Voices) == 1 && (p.Voices[0].PersonaID != pid || p.Voices[0].Engine != "edge")) {
		return rel, invalid
	}
	if len(p.RuntimeProfiles) == 1 {
		prof := p.RuntimeProfiles[0]
		if prof.PersonaID != pid {
			return rel, invalid
		}
		p.RuntimeProfiles[0] = personaRuntimeProfile{PersonaID: pid, ExpressionPrompt: prof.ExpressionPrompt, VisualPromptOverride: prof.VisualPromptOverride, Catchphrases: prof.Catchphrases, MaxReplyChars: prof.MaxReplyChars, MaxReplySentences: prof.MaxReplySentences}
	}
	for i, s := range p.Samples {
		if s.PersonaID != pid || s.ID != fmt.Sprintf("studio-%s-samples-%d", pid, i) || len(s.CandidateReplies) == 0 {
			return rel, invalid
		}
	}
	for i, t := range p.Traits {
		if t.PersonaID != pid || t.ID != fmt.Sprintf("studio-%s-traits-%d", pid, i) || t.Name == "" {
			return rel, invalid
		}
	}
	if !a.validateNisooPack(*p, "nisoo-pack", nil).Valid {
		return rel, invalid
	}
	for slot, digest := range rel.States {
		if !validAvatarSlots[slot] || !studioDigest.MatchString(digest) {
			return rel, invalid
		}
		if !verifyMedia {
			continue
		}
		fileName, ok := resolveStudioSlotFilename(dir, slot)
		if !ok {
			return rel, invalid
		}
		file, err := dir.Open(fileName)
		if err != nil {
			return rel, invalid
		}
		hash := sha256.New()
		n, err := io.Copy(hash, io.LimitReader(file, 64<<20+1))
		file.Close()
		if err != nil || n == 0 || n > 64<<20 || fmt.Sprintf("%x", hash.Sum(nil)) != digest {
			return rel, invalid
		}
	}
	studioCacheMu.Lock()
	if len(studioReleaseCache) >= maxStudioReleaseCache {
		var oldestKey studioReleaseCacheKey
		var oldestSeq int64
		first := true
		for k, v := range studioReleaseCache {
			if first || v.lastUsed < oldestSeq {
				oldestKey = k
				oldestSeq = v.lastUsed
				first = false
			}
		}
		delete(studioReleaseCache, oldestKey)
	}
	studioReleaseSeqGen++
	studioReleaseCache[cacheKey] = studioReleaseCacheEntry{
		rel:           rel,
		mediaVerified: verifyMedia,
		lastUsed:      studioReleaseSeqGen,
	}
	studioCacheMu.Unlock()
	return rel, nil
}

const studioSchema = `CREATE TABLE IF NOT EXISTS companion_studio_installs(persona_id TEXT PRIMARY KEY,revision TEXT NOT NULL,previous TEXT NOT NULL)`

func (a *AgentRuntime) studioInstalled(pid string) (string, string, error) {
	var rev, prev string
	db := a.configStore.db
	if !isSchemaReady(db, "studio_schema") {
		if _, err := db.Exec(studioSchema); err != nil {
			return "", "", err
		}
		markSchemaReady(db, "studio_schema")
	}
	err := a.configStore.readOrPrimaryDB().QueryRow(`SELECT revision,previous FROM companion_studio_installs WHERE persona_id=?`, pid).Scan(&rev, &prev)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return rev, prev, err
}

func (a *AgentRuntime) addStudioItems(items []personaArchetypeView) ([]personaArchetypeView, int) {
	catalog, err := a.studioCatalog()
	if err != nil {
		return items, 1
	}
	var entries []personaArchetypeView
	skipped := 0
	var ids []string
	for id := range catalog {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		rev := catalog[id]
		rel, err := a.readStudioRelease(id, rev, false)
		if err != nil {
			skipped++
			continue
		}
		active, previous, err := a.studioInstalled(id)
		if err != nil {
			skipped++
			continue
		}
		existing, found, err := a.configStore.persona("default", id)
		if err != nil || found && !studioCompatible(existing) {
			skipped++
			continue
		}
		p := rel.Pack.Personas[0]
		idleFile := "idle.mp4"
		if revRoot, rootErr := os.OpenRoot(filepath.Join(a.studioDir(), rev)); rootErr == nil {
			if resolved, ok := resolveStudioSlotFilename(revRoot, "idle"); ok {
				idleFile = resolved
			}
			_ = revRoot.Close()
		}
		tagline := "动态形象与专属对白"
		if !strings.HasSuffix(idleFile, ".mp4") {
			tagline = "立绘形象与专属对白"
		}
		item := personaArchetypeView{ID: id, Name: p.Name, Tags: p.Tags, Description: p.Description, Personality: p.Personality, Scenario: p.Scenario, FirstMessage: p.FirstMessage, VisualDescription: p.VisualDescription, Installed: found, Category: "内测", Tagline: tagline}
		if spec, ok := curatedPersonaArchetypeByID(id); ok {
			item.AvatarURL = spec.AvatarURL
			item.AvatarVariants = cloneStringMap(spec.AvatarVariants)
			item.Emblem = spec.Emblem
			item.Specialty = spec.Specialty
			item.AccentColor = spec.AccentColor
			if item.VoiceHint == "" {
				item.VoiceHint = spec.VoiceHint
			}
			if item.VisualDescription == "" {
				item.VisualDescription = spec.VisualDescription
			}
		}
		item.Studio = &studioItem{rev, active, previous, len(rel.Pack.Samples), len(rel.States), encodeAvatarFileURL("_studio/"+id+"/"+rev+"/"+idleFile, 1)}
		entries = append(entries, item)
		items = slices.DeleteFunc(items, func(v personaArchetypeView) bool { return v.ID == id })
	}
	return append(entries, items...), skipped
}
func studioCompatible(p nativePersona) bool {
	return p.Name == studioNames[p.ID] && (p.SourceFormat == "nisoo-studio" || p.SourceFormat == "archetype")
}

// A release owns only its added samples, traits and motion layer. Personal
// settings, the base identity and all user progress survive detach/rollback.
func (a *AgentRuntime) handleStudio(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodPost {
		return mgmtMethodNotAllowed()
	}
	var req struct{ ID, Revision, Active, Action string }
	if json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req) != nil || studioNames[req.ID] == "" {
		return coreInvalid("请选择有效角色")
	}
	pid := req.ID
	var rel studioRelease
	if req.Revision != "" && (req.Action == "install" || req.Action == "rollback") {
		var err error
		rel, err = a.readStudioRelease(pid, req.Revision, true)
		if err != nil {
			return err
		}
	}
	mu := avatarPackLock(pid)
	mu.Lock()
	defer mu.Unlock()
	current, previous, err := a.studioInstalled(pid)
	if err != nil {
		return err
	}
	if current != req.Active {
		return coreInvalid("已安装的版本发生变化，请刷新")
	}
	next := req.Revision
	switch req.Action {
	case "install":
		catalog, err := a.studioCatalog()
		if err != nil {
			return err
		}
		if next == "" || catalog[pid] != next || next == current {
			return coreInvalid("工坊目录已更新，请刷新")
		}
	case "rollback":
		if current == "" || previous == "" || next != previous {
			return coreInvalid("没有可还原的版本")
		}
	case "detach":
		if current == "" || next != "" {
			return coreInvalid("没有可移除的扩展")
		}
	default:
		return coreInvalid("不支持的操作")
	}
	db := a.configStore.db
	if err := ensureCompanionSchema(db); err != nil {
		return err
	}
	if next != "" && len(rel.Pack.Voices) == 0 {
		base := rel.Pack.Personas[0]
		inferred := voice.InferPersonaVoiceProfile(pid, base.Description, base.Personality)
		rel.Pack.Voices = []personaVoiceRecord{a.configStore.preferredDefaultVoiceRecord(pid, inferred)}
	}
	if next != "" && len(rel.Pack.RuntimeProfiles) == 0 {
		base := rel.Pack.Personas[0]
		prof := personaRuntimeProfile{PersonaID: pid, ExpressionPrompt: buildDefaultExpressionPrompt(base)}
		if spec, ok := curatedPersonaArchetypeByID(pid); ok {
			prof.ExpressionPrompt = spec.ExpressionPrompt
			prof.MaxReplyChars = &spec.MaxReplyChars
			prof.MaxReplySentences = &spec.MaxReplySentences
			prof.Catchphrases = spec.Catchphrases
			prof.VisualPromptOverride = spec.VisualOverride
		}
		rel.Pack.RuntimeProfiles = []personaRuntimeProfile{prof}
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var p nativePersona
	p.ID = pid
	err = tx.QueryRow(`SELECT name,source_format FROM personas WHERE id=? AND namespace='default'`, pid).Scan(&p.Name, &p.SourceFormat)
	found := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if found && !studioCompatible(p) {
		return coreInvalid("角色身份已被占用，未改动原角色")
	}
	if current != "" {
		for _, table := range []string{"persona_samples", "persona_traits"} {
			if _, err = tx.Exec(`DELETE FROM `+table+` WHERE persona_id=? AND source=?`, pid, "studio:"+current); err != nil {
				return err
			}
		}
	}
	if next != "" {
		pack := rel.Pack
		existing := map[string]string{}
		if found {
			existing[pid] = p.Name
		}
		var samples []nativePersonaSample
		for _, s := range pack.Samples {
			candidates, _ := json.Marshal(s.CandidateReplies)
			var duplicate bool
			if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM persona_samples WHERE persona_id=? AND context=? AND candidate_replies_json=?)`, pid, s.Context, string(candidates)).Scan(&duplicate); err != nil {
				return err
			}
			if !duplicate {
				s.Source = "studio:" + next
				samples = append(samples, s)
			}
		}
		pack.Samples = samples
		for i := range pack.Traits {
			pack.Traits[i].Source = "studio:" + next
		}
		counts, err := applyNisooPackTx(tx, pack, "merge", existing)
		if err != nil {
			return err
		}
		if counts["samples"] != len(samples) || counts["traits"] != len(pack.Traits) {
			return coreInvalid("内容编号冲突，已取消安装")
		}
	}
	if req.Action != "install" {
		current = ""
	}
	if _, err = tx.Exec(`INSERT OR REPLACE INTO companion_studio_installs(persona_id,revision,previous) VALUES(?,?,?)`, pid, next, current); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	a.configStore.hydrateDynamicPersonaVoices()
	persona, _, err := a.configStore.persona("default", pid)
	if err != nil {
		return err
	}
	mgmtWriteData(w, http.StatusOK, map[string]any{"persona": persona, "personaId": pid, "active": next})
	return nil
}

func (a *AgentRuntime) studioMediaPath(cleaned string) (string, bool) {
	parts := strings.Split(cleaned, "/")
	if len(parts) != 4 {
		return "", false
	}
	slot, ok := studioMediaSlotFromFilename(parts[3])
	if !ok {
		return "", false
	}
	pid, rev := parts[1], parts[2]
	catalog, _ := a.studioCatalog()
	if catalog[pid] != rev {
		active, _, err := a.studioInstalled(pid)
		if err != nil || active != rev {
			return "", false
		}
	}
	rel, err := a.readStudioRelease(pid, rev, false)
	if err != nil || rel.States[slot] == "" {
		return "", false
	}
	return rev + "/" + parts[3], true
}
