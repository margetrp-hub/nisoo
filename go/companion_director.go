// Nisoo Core — Author: ohlao

package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const companionDirectorSchemaSQL = `
CREATE TABLE IF NOT EXISTS companion_director_states (
  session_key TEXT PRIMARY KEY,
  persona_id TEXT NOT NULL DEFAULT '',
  voice_mode TEXT NOT NULL DEFAULT '',
  image_mode TEXT NOT NULL DEFAULT '',
  image_channel TEXT NOT NULL DEFAULT 'unified_api',
  scene_channel_map_json TEXT NOT NULL DEFAULT '{}',
  location TEXT NOT NULL DEFAULT '',
  time_of_day TEXT NOT NULL DEFAULT '',
  character_mood TEXT NOT NULL DEFAULT '',
  current_outfit TEXT NOT NULL DEFAULT '',
  pending_promise TEXT NOT NULL DEFAULT '',
  recent_beat TEXT NOT NULL DEFAULT '',
  active_isolated_skills_json TEXT NOT NULL DEFAULT '[]',
  last_image_prompt TEXT NOT NULL DEFAULT '',
  last_image_url TEXT NOT NULL DEFAULT '',
  last_proactive_at TEXT NOT NULL DEFAULT '',
  updated_at TEXT NOT NULL
);
`

const (
	imageChannelUnifiedAPI     = "unified_api"
	imageChannelUnifiedComfyUI = "unified_comfyui"
	imageChannelByScene        = "by_scene"
)

type companionDirectorState struct {
	SessionKey           string            `json:"sessionKey"`
	PersonaID            string            `json:"personaId,omitempty"`
	VoiceMode            string            `json:"voiceMode"`    // "" | "voice" | "text"
	ImageMode            string            `json:"imageMode"`    // "" | "auto" | "paused"
	ImageChannel         string            `json:"imageChannel"` // "unified_api" | "unified_comfyui" | "by_scene"
	SceneChannelMap      map[string]string `json:"sceneChannelMap"`
	Location             string            `json:"location"`
	TimeOfDay            string            `json:"timeOfDay"`
	CharacterMood        string            `json:"characterMood"`
	CurrentOutfit        string            `json:"currentOutfit"`
	PendingPromise       string            `json:"pendingPromise"`
	RecentBeat           string            `json:"recentBeat"`
	ActiveIsolatedSkills []string          `json:"activeIsolatedSkills"`
	LastImagePrompt      string            `json:"lastImagePrompt,omitempty"`
	LastImageURL         string            `json:"lastImageUrl,omitempty"`
	LastProactiveAt      string            `json:"lastProactiveAt,omitempty"`
	UpdatedAt            string            `json:"updatedAt,omitempty"`
}

func defaultCompanionDirectorState(sessionKey, personaID string) companionDirectorState {
	return companionDirectorState{
		SessionKey:           strings.TrimSpace(sessionKey),
		PersonaID:            strings.TrimSpace(personaID),
		ImageChannel:         imageChannelUnifiedAPI,
		SceneChannelMap:      map[string]string{},
		ActiveIsolatedSkills: []string{},
	}
}

func normalizeDirectorSessionKey(sessionID, personaID string) string {
	if sid := strings.TrimSpace(sessionID); sid != "" {
		return sid
	}
	if pid := strings.TrimSpace(personaID); pid != "" {
		return "persona:" + pid
	}
	return "owner"
}

func normalizeImageChannelMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case imageChannelUnifiedComfyUI, "comfyui", "unified-comfyui":
		return imageChannelUnifiedComfyUI
	case imageChannelByScene, "scene", "by-scene", "split":
		return imageChannelByScene
	default:
		return imageChannelUnifiedAPI
	}
}

func (s *coreConfigStore) ensureCompanionDirectorTable() error {
	if s == nil || s.db == nil {
		return errors.New("configuration store is unavailable")
	}
	_, err := s.db.Exec(companionDirectorSchemaSQL)
	return err
}

func (s *coreConfigStore) loadCompanionDirectorState(sessionKey, personaID string) (companionDirectorState, error) {
	key := normalizeDirectorSessionKey(sessionKey, personaID)
	def := defaultCompanionDirectorState(key, personaID)
	if s == nil || s.db == nil {
		return def, nil
	}
	if err := s.ensureCompanionDirectorTable(); err != nil {
		return def, err
	}
	var st companionDirectorState
	var sceneMapJSON, skillsJSON string
	err := s.db.QueryRow(`
		SELECT session_key, persona_id, voice_mode, image_mode, image_channel,
		       scene_channel_map_json, location, time_of_day, character_mood,
		       current_outfit, pending_promise, recent_beat,
		       active_isolated_skills_json, last_image_prompt, last_image_url,
		       last_proactive_at, updated_at
		FROM companion_director_states
		WHERE session_key = ?
	`, key).Scan(
		&st.SessionKey, &st.PersonaID, &st.VoiceMode, &st.ImageMode, &st.ImageChannel,
		&sceneMapJSON, &st.Location, &st.TimeOfDay, &st.CharacterMood,
		&st.CurrentOutfit, &st.PendingPromise, &st.RecentBeat,
		&skillsJSON, &st.LastImagePrompt, &st.LastImageURL,
		&st.LastProactiveAt, &st.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return def, nil
	}
	if err != nil {
		return def, err
	}
	st.ImageChannel = normalizeImageChannelMode(st.ImageChannel)
	st.SceneChannelMap = map[string]string{}
	if strings.TrimSpace(sceneMapJSON) != "" {
		_ = json.Unmarshal([]byte(sceneMapJSON), &st.SceneChannelMap)
	}
	st.ActiveIsolatedSkills = decodeJSONStringList(skillsJSON)
	if st.ActiveIsolatedSkills == nil {
		st.ActiveIsolatedSkills = []string{}
	}
	if st.PersonaID == "" && strings.TrimSpace(personaID) != "" {
		st.PersonaID = strings.TrimSpace(personaID)
	}
	return st, nil
}

func (s *coreConfigStore) saveCompanionDirectorState(st companionDirectorState) (companionDirectorState, error) {
	if s == nil || s.db == nil {
		return st, errors.New("configuration store is unavailable")
	}
	if err := s.ensureCompanionDirectorTable(); err != nil {
		return st, err
	}
	st.SessionKey = normalizeDirectorSessionKey(st.SessionKey, st.PersonaID)
	st.PersonaID = strings.TrimSpace(st.PersonaID)
	switch strings.ToLower(strings.TrimSpace(st.VoiceMode)) {
	case "voice", "text":
		st.VoiceMode = strings.ToLower(strings.TrimSpace(st.VoiceMode))
	default:
		st.VoiceMode = ""
	}
	switch strings.ToLower(strings.TrimSpace(st.ImageMode)) {
	case "auto", "paused":
		st.ImageMode = strings.ToLower(strings.TrimSpace(st.ImageMode))
	default:
		st.ImageMode = ""
	}
	st.ImageChannel = normalizeImageChannelMode(st.ImageChannel)
	st.Location = truncateRunes(strings.TrimSpace(st.Location), 120)
	st.TimeOfDay = truncateRunes(strings.TrimSpace(st.TimeOfDay), 80)
	st.CharacterMood = truncateRunes(strings.TrimSpace(st.CharacterMood), 80)
	st.CurrentOutfit = truncateRunes(strings.TrimSpace(st.CurrentOutfit), 220)
	st.PendingPromise = truncateRunes(strings.TrimSpace(st.PendingPromise), 180)
	st.RecentBeat = truncateRunes(strings.TrimSpace(st.RecentBeat), 240)
	st.LastImagePrompt = truncateRunes(strings.TrimSpace(st.LastImagePrompt), 4000)
	st.LastImageURL = strings.TrimSpace(st.LastImageURL)
	if st.SceneChannelMap == nil {
		st.SceneChannelMap = map[string]string{}
	}
	cleanedMap := make(map[string]string, len(st.SceneChannelMap))
	for k, v := range st.SceneChannelMap {
		ck := truncateRunes(strings.TrimSpace(k), 48)
		cv := strings.ToLower(strings.TrimSpace(v))
		if ck == "" {
			continue
		}
		if cv == "comfyui" || cv == "comfy" {
			cleanedMap[ck] = "comfyui"
		} else {
			cleanedMap[ck] = "api"
		}
	}
	st.SceneChannelMap = cleanedMap
	st.ActiveIsolatedSkills = dedupeCleanStrings(st.ActiveIsolatedSkills, 32)
	st.UpdatedAt = companionNowISO()

	mapBytes, _ := json.Marshal(st.SceneChannelMap)
	skillsBytes, _ := json.Marshal(st.ActiveIsolatedSkills)

	_, err := s.db.Exec(`
		INSERT INTO companion_director_states (
			session_key, persona_id, voice_mode, image_mode, image_channel,
			scene_channel_map_json, location, time_of_day, character_mood,
			current_outfit, pending_promise, recent_beat,
			active_isolated_skills_json, last_image_prompt, last_image_url,
			last_proactive_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(session_key) DO UPDATE SET
			persona_id = excluded.persona_id,
			voice_mode = excluded.voice_mode,
			image_mode = excluded.image_mode,
			image_channel = excluded.image_channel,
			scene_channel_map_json = excluded.scene_channel_map_json,
			location = excluded.location,
			time_of_day = excluded.time_of_day,
			character_mood = excluded.character_mood,
			current_outfit = excluded.current_outfit,
			pending_promise = excluded.pending_promise,
			recent_beat = excluded.recent_beat,
			active_isolated_skills_json = excluded.active_isolated_skills_json,
			last_image_prompt = excluded.last_image_prompt,
			last_image_url = excluded.last_image_url,
			last_proactive_at = excluded.last_proactive_at,
			updated_at = excluded.updated_at
	`,
		st.SessionKey, st.PersonaID, st.VoiceMode, st.ImageMode, st.ImageChannel,
		string(mapBytes), st.Location, st.TimeOfDay, st.CharacterMood,
		st.CurrentOutfit, st.PendingPromise, st.RecentBeat,
		string(skillsBytes), st.LastImagePrompt, st.LastImageURL,
		st.LastProactiveAt, st.UpdatedAt,
	)
	return st, err
}

func dedupeCleanStrings(items []string, limit int) []string {
	out := make([]string, 0, len(items))
	seen := map[string]bool{}
	for _, raw := range items {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		key := strings.ToLower(trimmed)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, trimmed)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}

// =========================================================================
// Turn-scoped Director Context
// =========================================================================

type directorTurnContextKey struct{}

type directorTurnContext struct {
	State         companionDirectorState
	SuppressImage bool
	SuppressVoice bool
	IsolateMemory bool
	Notices       []string
}

func withDirectorTurnContext(ctx context.Context, tc directorTurnContext) context.Context {
	return context.WithValue(ctx, directorTurnContextKey{}, tc)
}

func directorTurnFromContext(ctx context.Context) (directorTurnContext, bool) {
	if ctx == nil {
		return directorTurnContext{}, false
	}
	tc, ok := ctx.Value(directorTurnContextKey{}).(directorTurnContext)
	return tc, ok
}

// =========================================================================
// OOC Director Command Parser ([...])
// =========================================================================

var oocBracketTokenRe = regexp.MustCompile(`(\[[^\[\]\r\n]{1,220}\]|【[^【】\r\n]{1,220}】)`)

type oocParseResult struct {
	Directives    []string
	RemainingText string
	HasDirectives bool
}

func isReservedNonOOCBracket(inner string) bool {
	lower := strings.ToLower(strings.TrimSpace(inner))
	if lower == "" {
		return true
	}
	for _, prefix := range []string{"muse:", "thought:", "mood:", "style:", "img:", "image:", "cite:", "ref:"} {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	switch lower {
	case "laugh", "sigh", "breath", "giggle", "chuckle", "whisper", "soft", "slow", "fast", "x", " ":
		return true
	}
	return false
}

// parseOOCDirectorDirectives extracts standalone out-of-character [...] directives
// while leaving markdown links [label](url), [muse:slug], and normal prose intact.
func parseOOCDirectorDirectives(raw string) oocParseResult {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || (!strings.ContainsAny(trimmed, "[]【】")) {
		return oocParseResult{RemainingText: trimmed}
	}
	matches := oocBracketTokenRe.FindAllStringIndex(trimmed, -1)
	if len(matches) == 0 {
		return oocParseResult{RemainingText: trimmed}
	}
	var directives []string
	var remain strings.Builder
	cursor := 0
	for _, m := range matches {
		start, end := m[0], m[1]
		// Skip markdown links like [title](https://...)
		if end < len(trimmed) && trimmed[end] == '(' {
			continue
		}
		// Skip code fences containing brackets
		if strings.Count(trimmed[:start], "```")%2 == 1 {
			continue
		}
		token := trimmed[start:end]
		var inner string
		if strings.HasPrefix(token, "[") && strings.HasSuffix(token, "]") {
			inner = strings.TrimSpace(token[1 : len(token)-1])
		} else if strings.HasPrefix(token, "【") && strings.HasSuffix(token, "】") {
			inner = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(token, "【"), "】"))
		}
		if isReservedNonOOCBracket(inner) || !looksLikeOOCDirectorCommand(inner) {
			continue
		}
		remain.WriteString(trimmed[cursor:start])
		cursor = end
		directives = append(directives, inner)
	}
	remain.WriteString(trimmed[cursor:])
	if len(directives) == 0 {
		return oocParseResult{RemainingText: trimmed}
	}
	cleaned := strings.TrimSpace(remain.String())
	cleaned = strings.TrimSpace(regexp.MustCompile(`\n{3,}`).ReplaceAllString(cleaned, "\n\n"))
	return oocParseResult{
		Directives:    directives,
		RemainingText: cleaned,
		HasDirectives: true,
	}
}

func looksLikeOOCDirectorCommand(inner string) bool {
	s := strings.TrimSpace(inner)
	if s == "" || utf8.RuneCountInString(s) > 160 {
		return false
	}
	lower := strings.ToLower(s)
	keywords := []string{
		"切换语音", "恢复语音", "开启语音", "开语音", "用语音",
		"切换文字", "暂停语音", "关闭语音", "关掉语音", "关语音", "先用文字", "不发语音", "别发语音",
		"暂停出图", "关闭出图", "关掉出图", "停止出图", "恢复出图", "开启出图", "这轮不出图", "本轮不出图",
		"重出这张图", "重画这张图", "重新出图", "重绘", "换一张图",
		"切统一api", "切生图api", "统一生图api", "统一api", "切comfyui", "切统一comfyui", "用comfyui", "走comfyui", "分场景",
		"跳到新场景", "切换场景", "换场景", "新场景", "场景：", "场景:", "重置场景", "清空场景",
		"换装", "穿搭：", "穿搭:", "衣着：", "衣着:", "换套衣服",
		"时间快进", "快进到", "时间：", "时间:",
		"约定：", "约定:", "状态：", "状态:",
		"启用技能", "开启技能", "停用技能", "关闭技能",
		"查看当前设定", "查看设定", "查看当前场景", "查看场景", "当前设定",
		"暂停剧情",
	}
	for _, kw := range keywords {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

type oocApplyResult struct {
	State             companionDirectorState
	TurnSuppressImage bool
	TurnSuppressVoice bool
	RedrawRequested   bool
	RedrawTweak       string
	PauseStory        bool
	ReadOnlyReport    string
	Confirmations     []string
	StateChanged      bool
}

func extractDirectivePayload(raw string, prefixes ...string) string {
	trimmed := strings.TrimSpace(raw)
	lower := strings.ToLower(trimmed)
	for _, p := range prefixes {
		pl := strings.ToLower(p)
		if idx := strings.Index(lower, pl); idx >= 0 {
			after := strings.TrimSpace(trimmed[idx+len(p):])
			after = strings.TrimLeft(after, "：:，, -—>")
			return strings.TrimSpace(after)
		}
	}
	return ""
}

func parseSceneChannelRules(raw string) map[string]string {
	out := map[string]string{}
	if strings.TrimSpace(raw) == "" {
		return out
	}
	splitter := regexp.MustCompile(`[，,；;、\n]+`)
	for _, seg := range splitter.Split(raw, -1) {
		item := strings.TrimSpace(seg)
		if item == "" {
			continue
		}
		lower := strings.ToLower(item)
		target := ""
		if strings.Contains(lower, "comfyui") || strings.Contains(lower, "comfy") {
			target = "comfyui"
		} else if strings.Contains(lower, "api") || strings.Contains(lower, "在线") {
			target = "api"
		}
		if target == "" {
			continue
		}
		// Extract the scene keyword before arrow/colon/target word.
		key := item
		for _, sep := range []string{"->", "→", "走", "用", "：", ":"} {
			if idx := strings.Index(key, sep); idx > 0 {
				key = strings.TrimSpace(key[:idx])
				break
			}
		}
		key = regexp.MustCompile(`(?i)(comfyui|comfy|生图api|统一api|api|在线)`).ReplaceAllString(key, "")
		key = strings.TrimSpace(strings.Trim(key, "的走用为是:：->→ "))
		if key != "" {
			out[key] = target
		}
	}
	return out
}

func (a *AgentRuntime) applyOOCDirectorDirectives(
	sessionKey, personaID string,
	directives []string,
) (oocApplyResult, error) {
	st, err := a.configStore.loadCompanionDirectorState(sessionKey, personaID)
	if err != nil {
		return oocApplyResult{}, err
	}
	res := oocApplyResult{State: st}
	var reports []string

	for _, rawDir := range directives {
		d := strings.TrimSpace(rawDir)
		lower := strings.ToLower(d)

		switch {
		// ---- Turn-scoped voice/image suppression ----
		case strings.Contains(d, "这轮不发语音") || strings.Contains(d, "本轮不发语音") || strings.Contains(d, "这轮别发语音") || strings.Contains(d, "这轮文字"):
			res.TurnSuppressVoice = true
			res.Confirmations = append(res.Confirmations, "本轮仅发文字，不合成语音")

		case strings.Contains(d, "这轮不出图") || strings.Contains(d, "本轮不出图") || strings.Contains(d, "这轮别出图"):
			res.TurnSuppressImage = true
			res.Confirmations = append(res.Confirmations, "本轮不出图")

		// ---- Persistent voice mode ----
		case strings.Contains(d, "切换语音") || strings.Contains(d, "恢复语音") || strings.Contains(d, "开启语音") || strings.Contains(d, "开语音"):
			res.State.VoiceMode = "voice"
			res.StateChanged = true
			res.Confirmations = append(res.Confirmations, "已切换为语音回复模式")

		case strings.Contains(d, "切换文字") || strings.Contains(d, "暂停语音") || strings.Contains(d, "关闭语音") || strings.Contains(d, "关掉语音") || strings.Contains(d, "关语音") || strings.Contains(d, "先用文字"):
			res.State.VoiceMode = "text"
			res.StateChanged = true
			res.Confirmations = append(res.Confirmations, "已切换为纯文字对话模式")

		// ---- Persistent image mode ----
		case strings.Contains(d, "暂停出图") || strings.Contains(d, "关闭出图") || strings.Contains(d, "关掉出图") || strings.Contains(d, "停止出图"):
			res.State.ImageMode = "paused"
			res.StateChanged = true
			res.Confirmations = append(res.Confirmations, "已暂停本会话自动出图")

		case strings.Contains(d, "恢复出图") || strings.Contains(d, "开启出图"):
			res.State.ImageMode = "auto"
			res.StateChanged = true
			res.Confirmations = append(res.Confirmations, "已恢复本会话出图")

		// ---- Redraw last image ----
		case strings.Contains(d, "重出这张图") || strings.Contains(d, "重画这张图") || strings.Contains(d, "重新出图") || strings.Contains(d, "重绘") || strings.Contains(d, "换一张图"):
			res.RedrawRequested = true
			res.RedrawTweak = extractDirectivePayload(d, "重出这张图", "重画这张图", "重新出图", "重绘", "换一张图")
			if res.RedrawTweak != "" {
				res.Confirmations = append(res.Confirmations, "正在按「"+truncateRunes(res.RedrawTweak, 36)+"」微调重绘上一张图")
			} else {
				res.Confirmations = append(res.Confirmations, "正在重绘上一张图")
			}

		// ---- Image channel mode ----
		case strings.Contains(lower, "分场景"):
			rules := parseSceneChannelRules(extractDirectivePayload(d, "分场景"))
			res.State.ImageChannel = imageChannelByScene
			if len(rules) > 0 {
				res.State.SceneChannelMap = rules
			}
			res.StateChanged = true
			res.Confirmations = append(res.Confirmations, "已切换为分场景生图路由")

		case strings.Contains(lower, "comfyui") || strings.Contains(lower, "切统一comfy"):
			res.State.ImageChannel = imageChannelUnifiedComfyUI
			res.StateChanged = true
			res.Confirmations = append(res.Confirmations, "已切换为 ComfyUI 工作流生图通道")

		case strings.Contains(lower, "统一api") || strings.Contains(lower, "生图api"):
			res.State.ImageChannel = imageChannelUnifiedAPI
			res.StateChanged = true
			res.Confirmations = append(res.Confirmations, "已切换为统一在线生图 API 通道")

		// ---- Scene continuity card updates ----
		case strings.Contains(d, "重置场景") || strings.Contains(d, "清空场景"):
			res.State.Location = ""
			res.State.TimeOfDay = ""
			res.State.CharacterMood = ""
			res.State.CurrentOutfit = ""
			res.State.PendingPromise = ""
			res.State.RecentBeat = ""
			res.StateChanged = true
			res.Confirmations = append(res.Confirmations, "已重置当前会话场景状态卡")

		case strings.Contains(d, "跳到新场景") || strings.Contains(d, "切换场景") || strings.Contains(d, "换场景") || strings.Contains(d, "新场景") || strings.HasPrefix(d, "场景：") || strings.HasPrefix(d, "场景:"):
			body := extractDirectivePayload(d, "跳到新场景", "切换场景", "换场景", "新场景", "场景")
			if body != "" {
				parts := strings.Split(body, "/")
				res.State.Location = strings.TrimSpace(parts[0])
				if len(parts) >= 2 && strings.TrimSpace(parts[1]) != "" {
					res.State.TimeOfDay = strings.TrimSpace(parts[1])
				}
				if len(parts) >= 3 && strings.TrimSpace(parts[2]) != "" {
					res.State.RecentBeat = strings.TrimSpace(parts[2])
				}
				res.StateChanged = true
				res.Confirmations = append(res.Confirmations, "场景已切换至「"+truncateRunes(res.State.Location, 36)+"」")
			}

		case strings.Contains(d, "换装") || strings.HasPrefix(d, "穿搭：") || strings.HasPrefix(d, "穿搭:") || strings.HasPrefix(d, "衣着：") || strings.HasPrefix(d, "衣着:") || strings.Contains(d, "换套衣服"):
			outfit := extractDirectivePayload(d, "换装", "穿搭", "衣着", "换套衣服")
			if outfit != "" {
				res.State.CurrentOutfit = outfit
				res.StateChanged = true
				res.Confirmations = append(res.Confirmations, "当前衣着已更新为「"+truncateRunes(outfit, 36)+"」")
			}

		case strings.Contains(d, "时间快进") || strings.Contains(d, "快进到") || strings.HasPrefix(d, "时间：") || strings.HasPrefix(d, "时间:"):
			tm := extractDirectivePayload(d, "时间快进", "快进到", "时间")
			if tm != "" {
				res.State.TimeOfDay = tm
				res.StateChanged = true
				res.Confirmations = append(res.Confirmations, "场景时间已推进至「"+truncateRunes(tm, 28)+"」")
			}

		case strings.HasPrefix(d, "约定：") || strings.HasPrefix(d, "约定:"):
			promise := extractDirectivePayload(d, "约定")
			if promise != "" {
				res.State.PendingPromise = promise
				res.StateChanged = true
				res.Confirmations = append(res.Confirmations, "已记下待续约定「"+truncateRunes(promise, 36)+"」")
			}

		case strings.HasPrefix(d, "状态：") || strings.HasPrefix(d, "状态:"):
			mood := extractDirectivePayload(d, "状态")
			if mood != "" {
				res.State.CharacterMood = mood
				res.StateChanged = true
				res.Confirmations = append(res.Confirmations, "当前人物状态已设为「"+truncateRunes(mood, 28)+"」")
			}

		// ---- Session-isolated skill toggling ----
		case strings.Contains(d, "启用技能") || strings.Contains(d, "开启技能"):
			slug := extractDirectivePayload(d, "启用技能", "开启技能")
			if slug != "" {
				res.State.ActiveIsolatedSkills = dedupeCleanStrings(append(res.State.ActiveIsolatedSkills, slug), 32)
				res.StateChanged = true
				res.Confirmations = append(res.Confirmations, "已在本会话启用隔离技能「"+slug+"」（不影响主对话与全局长期记忆）")
			}

		case strings.Contains(d, "停用技能") || strings.Contains(d, "关闭技能"):
			slug := strings.ToLower(extractDirectivePayload(d, "停用技能", "关闭技能"))
			if slug != "" {
				filtered := make([]string, 0, len(res.State.ActiveIsolatedSkills))
				for _, item := range res.State.ActiveIsolatedSkills {
					lowItem := strings.ToLower(strings.TrimSpace(item))
					if lowItem == slug || lowItem == "file:"+slug || strings.TrimPrefix(lowItem, "file:") == slug {
						continue
					}
					filtered = append(filtered, item)
				}
				res.State.ActiveIsolatedSkills = filtered
				res.StateChanged = true
				res.Confirmations = append(res.Confirmations, "已在本会话停用隔离技能「"+slug+"」")
			}

		// ---- Read-only status queries ----
		case strings.Contains(d, "查看当前设定") || strings.Contains(d, "查看设定") || d == "当前设定":
			reports = append(reports, formatDirectorSettingsReport(res.State))

		case strings.Contains(d, "查看当前场景") || strings.Contains(d, "查看场景"):
			reports = append(reports, formatDirectorSceneReport(res.State))

		// ---- Pause story ----
		case strings.Contains(d, "暂停剧情"):
			res.PauseStory = true
			res.Confirmations = append(res.Confirmations, "已暂停剧情推进，随时发消息恢复")
		}
	}

	if res.StateChanged && a != nil && a.configStore != nil {
		saved, saveErr := a.configStore.saveCompanionDirectorState(res.State)
		if saveErr != nil {
			return res, saveErr
		}
		res.State = saved
	}
	if len(reports) > 0 {
		res.ReadOnlyReport = strings.Join(reports, "\n\n")
	}
	return res, nil
}

func formatDirectorSettingsReport(st companionDirectorState) string {
	voiceLabel := "跟随默认"
	switch st.VoiceMode {
	case "voice":
		voiceLabel = "语音优先"
	case "text":
		voiceLabel = "纯文字"
	}
	imgLabel := "默认自动"
	if st.ImageMode == "paused" {
		imgLabel = "已暂停出图"
	}
	chLabel := "统一生图 API"
	switch st.ImageChannel {
	case imageChannelUnifiedComfyUI:
		chLabel = "统一 ComfyUI 工作流"
	case imageChannelByScene:
		chLabel = "分场景路由"
	}
	skills := "无"
	if len(st.ActiveIsolatedSkills) > 0 {
		skills = strings.Join(st.ActiveIsolatedSkills, "、")
	}
	return fmt.Sprintf(
		"【当前会话导演设定】\n- 说话形式：%s\n- 配图状态：%s\n- 生图通道：%s\n- 会话隔离技能：%s",
		voiceLabel, imgLabel, chLabel, skills,
	)
}

func formatDirectorSceneReport(st companionDirectorState) string {
	if !st.hasSceneCard() {
		return "【当前场景状态卡】\n暂未设置固定场景或穿搭，可用 `[跳到新场景：地点/时间]` 或 `[换装：服装描述]` 随时设定。"
	}
	var lines []string
	lines = append(lines, "【当前场景状态卡】")
	if st.Location != "" {
		lines = append(lines, "- 地点："+st.Location)
	}
	if st.TimeOfDay != "" {
		lines = append(lines, "- 时间："+st.TimeOfDay)
	}
	if st.CharacterMood != "" {
		lines = append(lines, "- 人物状态："+st.CharacterMood)
	}
	if st.CurrentOutfit != "" {
		lines = append(lines, "- 当前衣着："+st.CurrentOutfit)
	}
	if st.PendingPromise != "" {
		lines = append(lines, "- 未完约定："+st.PendingPromise)
	}
	if st.RecentBeat != "" {
		lines = append(lines, "- 最近节拍："+st.RecentBeat)
	}
	return strings.Join(lines, "\n")
}

func (st companionDirectorState) hasSceneCard() bool {
	return strings.TrimSpace(st.Location) != "" ||
		strings.TrimSpace(st.TimeOfDay) != "" ||
		strings.TrimSpace(st.CharacterMood) != "" ||
		strings.TrimSpace(st.CurrentOutfit) != "" ||
		strings.TrimSpace(st.PendingPromise) != "" ||
		strings.TrimSpace(st.RecentBeat) != ""
}

// formatSceneContinuityPrompt compiles a concise system prompt anchor for scene continuity.
func formatSceneContinuityPrompt(st companionDirectorState) string {
	if !st.hasSceneCard() {
		return ""
	}
	var parts []string
	if st.Location != "" {
		parts = append(parts, "地点="+st.Location)
	}
	if st.TimeOfDay != "" {
		parts = append(parts, "时间="+st.TimeOfDay)
	}
	if st.CharacterMood != "" {
		parts = append(parts, "状态="+st.CharacterMood)
	}
	if st.CurrentOutfit != "" {
		parts = append(parts, "当前衣着="+st.CurrentOutfit)
	}
	if st.PendingPromise != "" {
		parts = append(parts, "未完成约定="+st.PendingPromise)
	}
	if st.RecentBeat != "" {
		parts = append(parts, "上轮节拍="+st.RecentBeat)
	}
	return "【当前场景连续性状态卡】" + strings.Join(parts, "；") + "。请自然延续此场景与衣着状态（日常对话不必反复复述衣着细节，除非剧情提到换装或切场景；出图时严格保持与当前地点/衣着一致）。"
}

// formatSceneVisualContinuityPrompt injects active scene location & outfit into image prompts
// unless the user's request explicitly specifies a new outfit/location.
func formatSceneVisualContinuityPrompt(st companionDirectorState, userPrompt string) string {
	if !st.hasSceneCard() {
		return ""
	}
	var hints []string
	if st.Location != "" {
		hints = append(hints, "延续当前场景地点："+st.Location)
	}
	if st.TimeOfDay != "" {
		hints = append(hints, "延续当前时段光线："+st.TimeOfDay)
	}
	if st.CurrentOutfit != "" {
		lower := strings.ToLower(userPrompt)
		if !strings.Contains(lower, "换装") && !strings.Contains(lower, "换一套") && !strings.Contains(lower, "换穿") {
			hints = append(hints, "延续当前衣着与配饰："+st.CurrentOutfit)
		}
	}
	if len(hints) == 0 {
		return ""
	}
	return "【会话场景连续性锚点】" + strings.Join(hints, "；")
}

func (a *AgentRuntime) recordLastSessionImage(sessionKey, personaID, prompt, imageURL string) {
	if a == nil || a.configStore == nil || strings.TrimSpace(imageURL) == "" {
		return
	}
	st, err := a.configStore.loadCompanionDirectorState(sessionKey, personaID)
	if err != nil {
		return
	}
	st.LastImageURL = strings.TrimSpace(imageURL)
	if strings.TrimSpace(prompt) != "" {
		st.LastImagePrompt = strings.TrimSpace(prompt)
	}
	_, _ = a.configStore.saveCompanionDirectorState(st)
}

// =========================================================================
// Proactive Outreach Cadence Guard (Quiet Hours + Recent Chat + Cooldown + Probability)
// =========================================================================

type proactiveCadenceConfig struct {
	QuietStart                string  // e.g. "21:30" (active 06:30..21:30)
	QuietEnd                  string  // e.g. "06:30"
	RecentChatCooldownMinutes int     // skip if user chatted within N minutes (default 30)
	MinIntervalMinutes        int     // skip if last proactive sent within N minutes (default 120)
	SendProbability           float64 // 0..1 anti-spam send probability (default 0.25)
}

func defaultProactiveCadenceConfig() proactiveCadenceConfig {
	return proactiveCadenceConfig{
		QuietStart:                "21:30",
		QuietEnd:                  "06:30",
		RecentChatCooldownMinutes: 30,
		MinIntervalMinutes:        120,
		SendProbability:           0.25,
	}
}

type proactiveGuardVerdict struct {
	Allowed bool
	Reason  string
}

func evaluateProactiveOutreachGuard(
	now time.Time,
	cfg proactiveCadenceConfig,
	lastUserMessageAt time.Time,
	lastProactiveAt time.Time,
	randomRoll float64,
) proactiveGuardVerdict {
	if cfg.QuietStart != "" && cfg.QuietEnd != "" && isWithinTheaterQuietWindow(now, cfg.QuietStart, cfg.QuietEnd) {
		return proactiveGuardVerdict{Allowed: false, Reason: "quiet_hours"}
	}
	if cfg.RecentChatCooldownMinutes > 0 && !lastUserMessageAt.IsZero() {
		if now.Sub(lastUserMessageAt) < time.Duration(cfg.RecentChatCooldownMinutes)*time.Minute {
			return proactiveGuardVerdict{Allowed: false, Reason: "recent_active_chat"}
		}
	}
	if cfg.MinIntervalMinutes > 0 && !lastProactiveAt.IsZero() {
		if now.Sub(lastProactiveAt) < time.Duration(cfg.MinIntervalMinutes)*time.Minute {
			return proactiveGuardVerdict{Allowed: false, Reason: "proactive_cooldown"}
		}
	}
	if cfg.SendProbability > 0 && cfg.SendProbability < 1.0 && randomRoll > cfg.SendProbability {
		return proactiveGuardVerdict{Allowed: false, Reason: "probabilistic_skip"}
	}
	return proactiveGuardVerdict{Allowed: true, Reason: "ok"}
}

// =========================================================================
// HTTP Handlers: /api/v1/companion/director-state & /api/v1/companion/visual/redraw
// =========================================================================

func (a *AgentRuntime) handleCompanionDirectorState(w http.ResponseWriter, r *http.Request) error {
	if a == nil || a.configStore == nil {
		return coreInvalid("runtime store is unavailable")
	}
	switch r.Method {
	case http.MethodGet:
		sessionID := strings.TrimSpace(r.URL.Query().Get("sessionId"))
		personaID := strings.TrimSpace(r.URL.Query().Get("personaId"))
		st, err := a.configStore.loadCompanionDirectorState(sessionID, personaID)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, st)
		return nil

	case http.MethodPut, http.MethodPost:
		var patch struct {
			SessionID            string             `json:"sessionId"`
			SessionKey           string             `json:"sessionKey"`
			PersonaID            string             `json:"personaId"`
			VoiceMode            *string            `json:"voiceMode"`
			ImageMode            *string            `json:"imageMode"`
			ImageChannel         *string            `json:"imageChannel"`
			SceneChannelMap      *map[string]string `json:"sceneChannelMap"`
			Location             *string            `json:"location"`
			TimeOfDay            *string            `json:"timeOfDay"`
			CharacterMood        *string            `json:"characterMood"`
			CurrentOutfit        *string            `json:"currentOutfit"`
			PendingPromise       *string            `json:"pendingPromise"`
			RecentBeat           *string            `json:"recentBeat"`
			ActiveIsolatedSkills *[]string          `json:"activeIsolatedSkills"`
			ResetScene           bool               `json:"resetScene"`
		}
		if err := decodeJSONBody(r, &patch); err != nil {
			return coreInvalid("invalid director state JSON")
		}
		key := firstNonEmpty(strings.TrimSpace(patch.SessionID), strings.TrimSpace(patch.SessionKey))
		st, err := a.configStore.loadCompanionDirectorState(key, patch.PersonaID)
		if err != nil {
			return err
		}
		if strings.TrimSpace(patch.PersonaID) != "" {
			st.PersonaID = strings.TrimSpace(patch.PersonaID)
		}
		if patch.ResetScene {
			st.Location = ""
			st.TimeOfDay = ""
			st.CharacterMood = ""
			st.CurrentOutfit = ""
			st.PendingPromise = ""
			st.RecentBeat = ""
		}
		if patch.VoiceMode != nil {
			st.VoiceMode = *patch.VoiceMode
		}
		if patch.ImageMode != nil {
			st.ImageMode = *patch.ImageMode
		}
		if patch.ImageChannel != nil {
			st.ImageChannel = *patch.ImageChannel
		}
		if patch.SceneChannelMap != nil {
			st.SceneChannelMap = *patch.SceneChannelMap
		}
		if patch.Location != nil {
			st.Location = *patch.Location
		}
		if patch.TimeOfDay != nil {
			st.TimeOfDay = *patch.TimeOfDay
		}
		if patch.CharacterMood != nil {
			st.CharacterMood = *patch.CharacterMood
		}
		if patch.CurrentOutfit != nil {
			st.CurrentOutfit = *patch.CurrentOutfit
		}
		if patch.PendingPromise != nil {
			st.PendingPromise = *patch.PendingPromise
		}
		if patch.RecentBeat != nil {
			st.RecentBeat = *patch.RecentBeat
		}
		if patch.ActiveIsolatedSkills != nil {
			st.ActiveIsolatedSkills = *patch.ActiveIsolatedSkills
		}
		saved, err := a.configStore.saveCompanionDirectorState(st)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, saved)
		return nil

	default:
		return mgmtMethodNotAllowed()
	}
}

func (a *AgentRuntime) handleCompanionVisualRedraw(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodPost {
		return mgmtMethodNotAllowed()
	}
	if a == nil || a.configStore == nil {
		return coreInvalid("runtime store is unavailable")
	}
	var input struct {
		SessionID string `json:"sessionId"`
		PersonaID string `json:"personaId"`
		Prompt    string `json:"prompt"`
		Tweak     string `json:"tweak"`
	}
	if err := decodeJSONBody(r, &input); err != nil {
		return coreInvalid("invalid visual redraw JSON")
	}
	st, _ := a.configStore.loadCompanionDirectorState(input.SessionID, input.PersonaID)
	pid := firstNonEmpty(strings.TrimSpace(input.PersonaID), st.PersonaID)
	basePrompt := firstNonEmpty(strings.TrimSpace(input.Prompt), strings.TrimSpace(st.LastImagePrompt))
	tweak := strings.TrimSpace(input.Tweak)
	if basePrompt == "" && tweak == "" {
		return coreInvalid("没有找到可供重绘的上一次生图提示词，请填写调整内容")
	}
	finalPrompt := basePrompt
	if tweak != "" {
		if finalPrompt != "" {
			finalPrompt = finalPrompt + "\n【本次重绘微调要求】" + tweak
		} else {
			finalPrompt = tweak
		}
	}
	if sceneHint := formatSceneVisualContinuityPrompt(st, finalPrompt); sceneHint != "" && !strings.Contains(finalPrompt, "【会话场景连续性锚点】") {
		finalPrompt = finalPrompt + "\n" + sceneHint
	}

	ctx := withDirectorTurnContext(r.Context(), directorTurnContext{State: st})
	reference := ""
	useGrok := true
	if pid != "" {
		if snap, err := a.resolveVisualAppearance(ctx, runRecord{PersonaID: pid}, finalPrompt, "image"); err == nil && snap.Reference != "" {
			reference = snap.Reference
		}
	}
	result, err := a.generateImageOnce(ctx, finalPrompt, useGrok, reference)
	if err != nil {
		return err
	}
	if len(result.Attachments) == 0 {
		return coreInvalid("重绘未返回有效图片")
	}
	att := result.Attachments[0]
	if att.URL == "" {
		base := filepath.Base(firstNonEmpty(strings.TrimSpace(att.LocalPath), strings.TrimSpace(att.Name)))
		if base != "" && base != "." && base != ".." {
			att.URL = "/api/v1/companion/media/" + base
		}
	}
	if att.Prompt == "" {
		att.Prompt = finalPrompt
	}
	a.recordLastSessionImage(input.SessionID, pid, att.Prompt, att.URL)

	// Persist as an assistant message in the session if session exists so history stays consistent.
	sid := strings.TrimSpace(input.SessionID)
	var savedMsg *companionMessageRecord
	if sid != "" && a.configStore.companionSessionExists(sid) {
		caption := "按你的要求重新绘制了一张～"
		if tweak != "" {
			caption = fmt.Sprintf("已按「%s」重新微调绘制好啦～", truncateRunes(tweak, 32))
		}
		compAtt := companionAttachment{
			Kind:     firstNonEmpty(att.Kind, "image"),
			Name:     att.Name,
			URL:      att.URL,
			Path:     att.LocalPath,
			MimeType: att.MimeType,
			Prompt:   att.Prompt,
		}
		if msg, mErr := a.configStore.appendCompanionMessage(sid, "assistant", caption, "微调重绘", []string{caption}, []string{att.URL}, []companionAttachment{compAtt}, ""); mErr == nil {
			savedMsg = &msg
		}
	}

	mgmtWriteData(w, http.StatusOK, map[string]any{
		"url":        att.URL,
		"name":       att.Name,
		"mimeType":   att.MimeType,
		"prompt":     att.Prompt,
		"attachment": att,
		"message":    savedMsg,
	})
	return nil
}
