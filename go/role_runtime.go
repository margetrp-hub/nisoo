package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// visualStyleDefaults describes optional presentation preferences, never identity.
type visualStyleDefaults struct {
	SelfieTypes []string `json:"selfieTypes,omitempty"`
	Outfits     []string `json:"outfits,omitempty"`
	Scenes      []string `json:"scenes,omitempty"`
}

func normalizeVisualStyleDefaults(style *visualStyleDefaults) (*visualStyleDefaults, error) {
	if style == nil {
		return nil, nil
	}
	next := &visualStyleDefaults{}
	for _, field := range []struct {
		name   string
		values []string
		target *[]string
	}{
		{"selfieTypes", style.SelfieTypes, &next.SelfieTypes},
		{"outfits", style.Outfits, &next.Outfits},
		{"scenes", style.Scenes, &next.Scenes},
	} {
		if len(field.values) > 20 {
			return nil, coreInvalid("visualStyle." + field.name + " must contain at most 20 items")
		}
		for _, value := range field.values {
			value = strings.TrimSpace(value)
			if len([]rune(value)) > 160 {
				return nil, coreInvalid("visualStyle." + field.name + " items must contain at most 160 characters")
			}
			// The existing camera normalizer accepts short composition names.
			// Reject oversized names rather than silently dropping saved defaults.
			if field.name == "selfieTypes" && len([]rune(value)) > 24 {
				return nil, coreInvalid("visualStyle.selfieTypes items must contain at most 24 characters")
			}
		}
		clean := cleanRuntimeIDs(field.values)
		if field.name == "selfieTypes" {
			clean = normalizeSelfieTypes(clean)
		}
		if len(clean) > 0 {
			*field.target = clean
		}
	}
	return next, nil
}

func decodeVisualStyleDefaults(raw json.RawMessage) (*visualStyleDefaults, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, coreInvalid("visualStyle must be an object or null")
	}
	for field := range fields {
		if field != "selfieTypes" && field != "outfits" && field != "scenes" {
			return nil, coreInvalid("unsupported visualStyle field: " + field)
		}
	}
	var style *visualStyleDefaults
	if err := json.Unmarshal(raw, &style); err != nil {
		return nil, coreInvalid("visualStyle contains an invalid value")
	}
	return normalizeVisualStyleDefaults(style)
}

type personaRuntimeProfile struct {
	PersonaID               string               `json:"personaId"`
	ChatEndpointID          string               `json:"chatEndpointId,omitempty"`
	TaskEndpointID          string               `json:"taskEndpointId,omitempty"`
	DecisionEndpointID      string               `json:"decisionEndpointId,omitempty"`
	AllowedToolIDs          []string             `json:"allowedToolIds,omitempty"`
	DeniedToolIDs           []string             `json:"deniedToolIds,omitempty"`
	ProactiveEnabled        *bool                `json:"proactiveEnabled,omitempty"`
	ParticipationMode       string               `json:"participationMode,omitempty"`
	InitialReplyProbability *float64             `json:"initialReplyProbability,omitempty"`
	AfterReplyProbability   *float64             `json:"afterReplyProbability,omitempty"`
	ParticipationStyle      string               `json:"participationStyle,omitempty"`
	UnaddressedMode         string               `json:"unaddressedMode,omitempty"`
	AddressKeywords         []string             `json:"addressKeywords,omitempty"`
	MaxReplyChars           *int                 `json:"maxReplyChars,omitempty"`
	MaxReplySentences       *int                 `json:"maxReplySentences,omitempty"`
	MemoryPolicy            string               `json:"memoryPolicy,omitempty"`
	SearchMode              string               `json:"searchMode,omitempty"`
	SearchReplyStyle        string               `json:"searchReplyStyle,omitempty"`
	VisualPromptOverride    string               `json:"visualPromptOverride,omitempty"`
	VisualStyle             *visualStyleDefaults `json:"visualStyle,omitempty"`
	ExpressionPrompt        string               `json:"expressionPrompt,omitempty"`
	Catchphrases            []string             `json:"catchphrases,omitempty"`
	WorkshopBlueprint       json.RawMessage      `json:"workshopBlueprint,omitempty"`
	UpdatedAt               string               `json:"updatedAt"`
	// An empty intersection is a restriction, unlike an unset stored allowlist.
	toolAllowlistRestricted bool
}

func personaRuntimeEndpoint(profile personaRuntimeProfile, lane string) string {
	switch lane {
	case "chat":
		return strings.TrimSpace(profile.ChatEndpointID)
	case "task", "tools", "code", "reasoning", "search", "vision", "document":
		return strings.TrimSpace(profile.TaskEndpointID)
	case "decision":
		return strings.TrimSpace(profile.DecisionEndpointID)
	default:
		return ""
	}
}

func personaRuntimeModelLane(lane, message string, complexThreshold int) string {
	if lane == "chat" && len([]rune(strings.TrimSpace(message))) >= complexThreshold {
		return "task"
	}
	return lane
}

func applyPersonaRuntimeTools(policy runtimeToolPolicy, profile personaRuntimeProfile) runtimeToolPolicy {
	allowed := map[string]bool{}
	denied := map[string]bool{}
	for _, id := range profile.AllowedToolIDs {
		allowed[strings.TrimSpace(id)] = true
	}
	for _, id := range profile.DeniedToolIDs {
		denied[strings.TrimSpace(id)] = true
	}
	restricted := profile.toolAllowlistRestricted || len(allowed) > 0
	if !restricted && len(denied) == 0 {
		return policy
	}
	filtered := make([]runtimeTool, 0, len(policy.Tools))
	for _, tool := range policy.Tools {
		if denied[tool.ID] || denied[tool.Name] {
			continue
		}
		if restricted && !allowed[tool.ID] && !allowed[tool.Name] {
			continue
		}
		filtered = append(filtered, tool)
	}
	policy.Tools = filtered
	return policy
}

func applyPersonaSearchMode(policy runtimeToolPolicy, profile personaRuntimeProfile, message string) runtimeToolPolicy {
	return applyPersonaSearchModeWithSemantic(policy, profile, message, false)
}

func applyPersonaSearchModeWithSemantic(policy runtimeToolPolicy, profile personaRuntimeProfile, message string, semanticTaskOrQA bool) runtimeToolPolicy {
	if profile.SearchMode != "explicit_only" || semanticTaskOrQA || explicitSearchCommandIntent(strings.ToLower(strings.TrimSpace(message))) {
		return policy
	}
	filtered := make([]runtimeTool, 0, len(policy.Tools))
	for _, tool := range policy.Tools {
		if canonicalToolAdapter(tool.AdapterRef) == "web_search" {
			continue
		}
		filtered = append(filtered, tool)
	}
	policy.Tools = filtered
	return policy
}

type personaRuntimeProfilePayload struct {
	ChatEndpointID          *string              `json:"chatEndpointId"`
	TaskEndpointID          *string              `json:"taskEndpointId"`
	DecisionEndpointID      *string              `json:"decisionEndpointId"`
	AllowedToolIDs          *[]string            `json:"allowedToolIds"`
	DeniedToolIDs           *[]string            `json:"deniedToolIds"`
	ProactiveEnabled        *bool                `json:"proactiveEnabled"`
	ParticipationMode       *string              `json:"participationMode"`
	InitialReplyProbability *float64             `json:"initialReplyProbability"`
	AfterReplyProbability   *float64             `json:"afterReplyProbability"`
	ParticipationStyle      *string              `json:"participationStyle"`
	UnaddressedMode         *string              `json:"unaddressedMode"`
	AddressKeywords         *[]string            `json:"addressKeywords"`
	MaxReplyChars           *int                 `json:"maxReplyChars"`
	MaxReplySentences       *int                 `json:"maxReplySentences"`
	MemoryPolicy            *string              `json:"memoryPolicy"`
	SearchMode              *string              `json:"searchMode"`
	SearchReplyStyle        *string              `json:"searchReplyStyle"`
	VisualPromptOverride    *string              `json:"visualPromptOverride"`
	VisualStyle             *visualStyleDefaults `json:"visualStyle"`
	ExpressionPrompt        *string              `json:"expressionPrompt"`
	Catchphrases            *[]string            `json:"catchphrases"`
}

var personaRuntimeProfileFields = coreFieldSet(
	"chatEndpointId", "taskEndpointId", "decisionEndpointId", "allowedToolIds", "deniedToolIds",
	"proactiveEnabled", "participationMode", "initialReplyProbability", "afterReplyProbability", "participationStyle", "unaddressedMode", "addressKeywords",
	"maxReplyChars", "maxReplySentences", "memoryPolicy", "searchMode", "searchReplyStyle", "visualPromptOverride", "visualStyle", "expressionPrompt", "catchphrases",
)

func (s *coreConfigStore) personaRuntimeProfile(personaID string) (personaRuntimeProfile, error) {
	personaID = strings.TrimSpace(personaID)
	value := personaRuntimeProfile{PersonaID: personaID}
	var raw, updated string
	err := s.readOrPrimaryDB().QueryRow(`SELECT profile_json, updated_at FROM persona_runtime_profiles WHERE persona_id = ?`, personaID).Scan(&raw, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return value, nil
	}
	if err != nil {
		return value, err
	}
	if err := json.Unmarshal([]byte(raw), &value); err != nil {
		return value, err
	}
	value.PersonaID, value.UpdatedAt = personaID, updated
	return value, nil
}

func (s *coreConfigStore) effectivePersonaRuntimeProfile(personaID, instanceID string) (personaRuntimeProfile, error) {
	profile, err := s.personaRuntimeProfile(personaID)
	if err != nil {
		return profile, err
	}
	return s.agentInstanceRuntimeProfile(instanceID, profile)
}

func personaRuntimeAllowsAnyTool(profile personaRuntimeProfile, toolIDs ...string) bool {
	allowed := map[string]bool{}
	denied := map[string]bool{}
	for _, id := range profile.AllowedToolIDs {
		allowed[strings.TrimSpace(id)] = true
	}
	for _, id := range profile.DeniedToolIDs {
		denied[strings.TrimSpace(id)] = true
	}
	for _, id := range toolIDs {
		if denied[strings.TrimSpace(id)] {
			return false
		}
	}
	if !profile.toolAllowlistRestricted && len(allowed) == 0 {
		return true
	}
	for _, id := range toolIDs {
		if allowed[strings.TrimSpace(id)] {
			return true
		}
	}
	return false
}

func (s *coreConfigStore) personaRuntimePrompt(personaID *string, instanceID string) string {
	return s.personaRuntimePromptForMode(personaID, instanceID, TurnModeChitchat)
}

func (s *coreConfigStore) personaRuntimePromptForMode(personaID *string, instanceID string, mode TurnMode) string {
	if personaID == nil {
		return ""
	}
	profile, err := s.effectivePersonaRuntimeProfile(*personaID, instanceID)
	if err != nil {
		return ""
	}
	parts := []string{}
	if profile.ExpressionPrompt != "" {
		parts = append(parts, "表达档案："+profile.ExpressionPrompt)
	}
	phrases := profile.Catchphrases
	if len(phrases) == 0 {
		phrases = defaultPersonaCatchphrases(*personaID)
	}
	if len(phrases) > 0 {
		parts = append(parts, "专属口头禅池："+strings.Join(phrases, " / ")+"（仅在语境自然贴合时偶尔点缀 1 个，每 3~5 轮最多带出一次，严禁每句机械复读或生硬套用）。")
	}
	// TECH-DEBT M2: Group-chat char/sentence caps and social-only posture apply ONLY in chitchat mode.
	if mode != TurnModeWork {
		if profile.MaxReplyChars != nil && *profile.MaxReplyChars > 0 {
			parts = append(parts, "本角色默认回复不超过"+itoa(*profile.MaxReplyChars)+"字。")
		}
		if profile.MaxReplySentences != nil && *profile.MaxReplySentences > 0 {
			parts = append(parts, "本角色默认最多"+itoa(*profile.MaxReplySentences)+"句。")
		}
		if profile.SearchReplyStyle != "" {
			parts = append(parts, "联网表达："+searchReplyInstruction(profile.SearchReplyStyle))
		}
		if profile.ParticipationStyle == "social" {
			parts = append(parts, "群聊定位：像普通群友一样社交。普通知识问句不是邀请，不主动讲课或给完整百科答案；没有自然反应就保持安静，被明确问到也可以坦率说不知道。")
			parts = append(parts, "需要联网时，搜索结果只是你心里的参考，不要原样播报资料、标题、百科名称或搜索过程。先用自己的口吻接住话，再用一两句说结论；不确定就自然承认，不要变成客服、百科或检索报告。")
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return "\n\n## 当前角色运行档案\n" + strings.Join(parts, "\n")
}

func searchReplyInstruction(style string) string {
	switch strings.TrimSpace(style) {
	case "natural":
		return "先用当前角色的口吻接住话题，再把查到的结论说成自然短句；不要播报资料、标题、URL 或搜索过程。"
	case "concise":
		return "只保留最关键的结论，默认一两句；不要列结果、复述问题或加客服式开场。"
	case "source_first":
		return "先说结论，再在用户明确要出处时补来源；默认不附 URL，不把搜索结果原样转发。"
	default:
		return style
	}
}

func itoa(value int) string {
	return strconv.Itoa(value)
}

func (s *coreConfigStore) handlePersonaRuntimeRequest(w http.ResponseWriter, r *http.Request, path string) error {
	prefix := "/api/v1/personas/runtime-profiles"
	if path == prefix {
		if r.Method != http.MethodGet {
			return mgmtMethodNotAllowed()
		}
		rows, err := s.readOrPrimaryDB().Query(`SELECT p.id, p.name, COALESCE(v.profile_json, '{}'), COALESCE(v.updated_at, '')
			FROM personas p LEFT JOIN persona_runtime_profiles v ON v.persona_id = p.id ORDER BY p.name`)
		if err != nil {
			return err
		}
		defer rows.Close()
		items := []map[string]any{}
		for rows.Next() {
			var id, name, raw, updated string
			if err := rows.Scan(&id, &name, &raw, &updated); err != nil {
				return err
			}
			var profile map[string]any
			_ = json.Unmarshal([]byte(raw), &profile)
			items = append(items, map[string]any{"personaId": id, "name": name, "profile": profile, "updatedAt": updated})
		}
		if err := rows.Err(); err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, map[string]any{"items": items, "total": len(items)})
		return nil
	}
	id, err := parseCorePathID(strings.TrimPrefix(path, prefix+"/"))
	if err != nil {
		return err
	}
	if r.Method == http.MethodGet {
		current, profileErr := s.personaRuntimeProfile(id)
		if profileErr != nil {
			return profileErr
		}
		mgmtWriteData(w, http.StatusOK, current)
		return nil
	}
	if r.Method != http.MethodPut {
		return mgmtMethodNotAllowed()
	}
	var payload personaRuntimeProfilePayload
	fields, err := decodeCoreObject(r, personaRuntimeProfileFields, "persona runtime profile", &payload)
	if err != nil {
		return err
	}
	if raw, present := fields["visualStyle"]; present {
		payload.VisualStyle, err = decodeVisualStyleDefaults(raw)
		if err != nil {
			return err
		}
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var exists int
	if err = tx.QueryRow("SELECT count(*) FROM personas WHERE id = ?", id).Scan(&exists); err != nil {
		return err
	}
	if exists == 0 {
		return mgmtNotFound("persona")
	}
	current := personaRuntimeProfile{PersonaID: id}
	var existingRaw, existingUpdated string
	qErr := tx.QueryRow(`SELECT profile_json, updated_at FROM persona_runtime_profiles WHERE persona_id = ?`, id).Scan(&existingRaw, &existingUpdated)
	if qErr != nil && !errors.Is(qErr, sql.ErrNoRows) {
		return qErr
	}
	if qErr == nil {
		if uErr := json.Unmarshal([]byte(existingRaw), &current); uErr != nil {
			return uErr
		}
		current.PersonaID, current.UpdatedAt = id, existingUpdated
	}
	applyPersonaRuntimeProfilePayload(&current, payload, fields)
	if len([]rune(current.VisualPromptOverride)) > 4000 {
		return coreInvalid("visualPromptOverride must contain at most 4000 characters")
	}
	if len([]rune(current.ExpressionPrompt)) > 4000 {
		return coreInvalid("expressionPrompt must contain at most 4000 characters")
	}
	if len(current.AddressKeywords) > 32 {
		return coreInvalid("addressKeywords must contain at most 32 items")
	}
	for _, kw := range current.AddressKeywords {
		if len([]rune(kw)) > 80 {
			return coreInvalid("addressKeywords items must contain at most 80 characters")
		}
	}
	if current.MaxReplyChars != nil && (*current.MaxReplyChars < 20 || *current.MaxReplyChars > 1000) {
		return coreInvalid("maxReplyChars must be between 20 and 1000")
	}
	if current.MaxReplySentences != nil && (*current.MaxReplySentences < 1 || *current.MaxReplySentences > 6) {
		return coreInvalid("maxReplySentences must be between 1 and 6")
	}
	if !validOptionalProbability(current.InitialReplyProbability) || !validOptionalProbability(current.AfterReplyProbability) {
		return coreInvalid("reply probabilities must be between 0 and 1")
	}
	if !validParticipationStyle(current.ParticipationStyle) {
		return coreInvalid("participationStyle must be balanced, social, or service")
	}
	if !validParticipationMode(current.ParticipationMode) {
		return coreInvalid("participationMode must be addressed_only, adaptive, or social")
	}
	if !validUnaddressedMode(current.UnaddressedMode) {
		return coreInvalid("unaddressedMode must be off, rare, or adaptive")
	}
	if !validSearchMode(current.SearchMode) || !validSearchReplyStyle(current.SearchReplyStyle) {
		return coreInvalid("searchMode or searchReplyStyle is invalid")
	}
	encoded, err := json.Marshal(current)
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = tx.Exec(`INSERT INTO persona_runtime_profiles(persona_id, profile_json, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(persona_id) DO UPDATE SET profile_json=excluded.profile_json, updated_at=excluded.updated_at`, id, string(encoded), now)
	if err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	current.UpdatedAt = now
	mgmtWriteData(w, http.StatusOK, current)
	return nil
}

func applyPersonaRuntimeProfilePayload(current *personaRuntimeProfile, payload personaRuntimeProfilePayload, fields map[string]json.RawMessage) {
	canonicalModeSet := payload.ParticipationMode != nil
	if payload.ChatEndpointID != nil {
		current.ChatEndpointID = strings.TrimSpace(*payload.ChatEndpointID)
	}
	if payload.TaskEndpointID != nil {
		current.TaskEndpointID = strings.TrimSpace(*payload.TaskEndpointID)
	}
	if payload.DecisionEndpointID != nil {
		current.DecisionEndpointID = strings.TrimSpace(*payload.DecisionEndpointID)
	}
	if payload.AllowedToolIDs != nil {
		current.AllowedToolIDs = cleanRuntimeIDs(*payload.AllowedToolIDs)
	}
	if payload.DeniedToolIDs != nil {
		current.DeniedToolIDs = cleanRuntimeIDs(*payload.DeniedToolIDs)
	}
	if !canonicalModeSet && payload.ProactiveEnabled != nil {
		current.ProactiveEnabled = payload.ProactiveEnabled
	}
	if payload.ParticipationMode != nil {
		current.ParticipationMode = strings.TrimSpace(*payload.ParticipationMode)
		// The canonical mode is the only editable switch. Keep legacy fields
		// coherent for older clients, or clear them when inheriting the public
		// policy.
		switch current.ParticipationMode {
		case "addressed_only":
			value := false
			current.ProactiveEnabled = &value
			current.UnaddressedMode = "off"
			current.ParticipationStyle = "service"
		case "adaptive":
			value := true
			current.ProactiveEnabled = &value
			current.UnaddressedMode = "adaptive"
			current.ParticipationStyle = "balanced"
		case "social":
			value := true
			current.ProactiveEnabled = &value
			current.UnaddressedMode = "adaptive"
			current.ParticipationStyle = "social"
		case "":
			current.ProactiveEnabled = nil
			current.UnaddressedMode = ""
			current.ParticipationStyle = ""
		}
	}
	if payload.InitialReplyProbability != nil {
		current.InitialReplyProbability = payload.InitialReplyProbability
	}
	if payload.AfterReplyProbability != nil {
		current.AfterReplyProbability = payload.AfterReplyProbability
	}
	if !canonicalModeSet && payload.ParticipationStyle != nil {
		current.ParticipationStyle = strings.TrimSpace(*payload.ParticipationStyle)
	}
	if !canonicalModeSet && payload.UnaddressedMode != nil {
		current.UnaddressedMode = strings.TrimSpace(*payload.UnaddressedMode)
	}
	if payload.AddressKeywords != nil {
		current.AddressKeywords = cleanRuntimeIDs(*payload.AddressKeywords)
	}
	if payload.MaxReplyChars != nil {
		current.MaxReplyChars = payload.MaxReplyChars
	}
	if payload.MaxReplySentences != nil {
		current.MaxReplySentences = payload.MaxReplySentences
	}
	if payload.MemoryPolicy != nil {
		current.MemoryPolicy = strings.TrimSpace(*payload.MemoryPolicy)
	}
	if payload.SearchMode != nil {
		current.SearchMode = strings.TrimSpace(*payload.SearchMode)
	}
	if payload.SearchReplyStyle != nil {
		current.SearchReplyStyle = strings.TrimSpace(*payload.SearchReplyStyle)
	}
	if payload.VisualPromptOverride != nil {
		current.VisualPromptOverride = strings.TrimSpace(*payload.VisualPromptOverride)
	}
	if _, present := fields["visualStyle"]; present {
		current.VisualStyle = payload.VisualStyle
	}
	if payload.ExpressionPrompt != nil {
		current.ExpressionPrompt = strings.TrimSpace(*payload.ExpressionPrompt)
	}
	if payload.Catchphrases != nil {
		current.Catchphrases = normalizeStringSlice(*payload.Catchphrases, 10, 20)
	}
	_ = fields
}

func validOptionalProbability(value *float64) bool {
	return value == nil || (*value >= 0 && *value <= 1)
}

func validParticipationStyle(value string) bool {
	switch strings.TrimSpace(value) {
	case "", "balanced", "social", "service":
		return true
	default:
		return false
	}
}

func validParticipationMode(value string) bool {
	switch strings.TrimSpace(value) {
	case "", "addressed_only", "adaptive", "social":
		return true
	default:
		return false
	}
}

func validUnaddressedMode(value string) bool {
	switch strings.TrimSpace(value) {
	case "", "off", "rare", "adaptive":
		return true
	default:
		return false
	}
}

func validSearchMode(value string) bool {
	switch strings.TrimSpace(value) {
	case "", "adaptive", "explicit_only":
		return true
	default:
		return false
	}
}

func validSearchReplyStyle(value string) bool {
	switch strings.TrimSpace(value) {
	case "", "natural", "concise", "source_first":
		return true
	default:
		return false
	}
}

func cleanRuntimeIDs(values []string) []string {
	result := []string{}
	seen := map[string]bool{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" && !seen[value] {
			result, seen[value] = append(result, value), true
		}
	}
	return result
}

func appendSplitOpenIDs(dst []string, raw string) []string {
	for _, value := range strings.FieldsFunc(strings.TrimSpace(raw), func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\n' || r == '\r' || r == '\t'
	}) {
		if value = strings.TrimSpace(value); value != "" {
			dst = append(dst, value)
		}
	}
	return dst
}

func (a *AgentRuntime) trustedRoleSwitch(run runRecord) bool {
	if !run.IsAdmin {
		return false
	}
	roleSwitchOverride := nisooEnv("ROLE_SWITCH_OPENIDS")
	trusted := []string{}
	transport := strings.ToLower(strings.TrimSpace(run.Transport))
	if roleSwitchOverride != "" {
		trusted = appendSplitOpenIDs(trusted, roleSwitchOverride)
	} else if transport == "" || transport == "qq_official" {
		if a.configStore != nil {
			if raw, err := a.configStore.integrationRaw("qq_official"); err == nil {
				var policy struct {
					AdminOpenIDs json.RawMessage `json:"adminOpenIds"`
				}
				if json.Unmarshal(raw, &policy) == nil && len(policy.AdminOpenIDs) > 0 {
					var arr []string
					if json.Unmarshal(policy.AdminOpenIDs, &arr) == nil {
						for _, v := range arr {
							trusted = appendSplitOpenIDs(trusted, v)
						}
					} else {
						var str string
						if json.Unmarshal(policy.AdminOpenIDs, &str) == nil {
							trusted = appendSplitOpenIDs(trusted, str)
						}
					}
				}
			}
		}
		trusted = appendSplitOpenIDs(trusted, a.effectiveQQAdminOpenIDs())
	}
	if len(trusted) == 0 {
		// Entry-point connector already validated IsAdmin against platform admin allowlist.
		return roleSwitchOverride == ""
	}
	sender := strings.TrimSpace(run.SenderRef)
	for _, value := range trusted {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if value == sender || (a != nil && len(a.identitySecret) > 0 && a.platformPseudonym("sender", value) == sender) {
			return true
		}
	}
	return false
}

func roleCommand(message string) (string, string, bool) {
	message = strings.TrimSpace(message)
	switch {
	case message == "/角色":
		return "current", "", true
	case message == "/角色列表":
		return "list", "", true
	case strings.HasPrefix(message, "/切换角色 "):
		return "switch", strings.TrimSpace(strings.TrimPrefix(message, "/切换角色 ")), true
	case message == "/撤销角色切换":
		return "revert", "", true
	case message == "/好句" || strings.HasPrefix(message, "/好句 "):
		return "feedback_good", strings.TrimSpace(strings.TrimPrefix(message, "/好句")), true
	case message == "/太假" || strings.HasPrefix(message, "/太假 "):
		return "feedback_bad", strings.TrimSpace(strings.TrimPrefix(message, "/太假")), true
	default:
		return "", "", false
	}
}

func (a *AgentRuntime) roleCommandReply(run runRecord, message string) (agentReply, bool, error) {
	kind, name, ok := roleCommand(message)
	if !ok {
		return agentReply{}, false, nil
	}
	if !a.trustedRoleSwitch(run) {
		return agentReply{}, true, errAdminCommandSuppressed
	}
	instanceID := strings.TrimSpace(run.AgentInstanceID)
	var instancePersonaID string
	instanceFound := false
	if instanceID != "" && instanceID != legacyAgentInstanceID {
		err := a.configStore.db.QueryRow(`SELECT persona_id FROM agent_instances WHERE id = ?`, instanceID).Scan(&instancePersonaID)
		if err == nil {
			instanceFound = true
		} else if !errors.Is(err, sql.ErrNoRows) {
			return agentReply{}, true, err
		}
	}
	config, err := a.configStore.runtimeConfig()
	if err != nil {
		return agentReply{}, true, err
	}
	switch kind {
	case "current":
		id := "未设置"
		if instanceFound {
			id = instancePersonaID
		} else if config.ActivePersonaID != nil {
			id = *config.ActivePersonaID
		}
		return agentReply{Text: "当前角色：" + id}, true, nil
	case "list":
		rows, err := a.configStore.db.Query("SELECT name FROM personas ORDER BY name")
		if err != nil {
			return agentReply{}, true, err
		}
		defer rows.Close()
		names := []string{}
		for rows.Next() {
			var value string
			if rows.Scan(&value) == nil {
				names = append(names, value)
			}
		}
		return agentReply{Text: "可用角色：" + strings.Join(names, "、")}, true, nil
	case "feedback_good", "feedback_bad":
		userText, assistantText, targetPersona := a.captureLatestDialoguePairForFeedback(context.Background(), run)
		if strings.TrimSpace(assistantText) == "" {
			return agentReply{Text: "没找到当前会话刚才那句回复，先聊一句再标记。"}, true, nil
		}
		pol := "good"
		if kind == "feedback_bad" {
			pol = "bad"
		}
		rec, fbErr := a.recordPersonaDialogueFeedback(targetPersona, run.ConversationRef, userText, assistantText, pol, name)
		if fbErr != nil {
			return agentReply{}, true, fbErr
		}
		if pol == "good" {
			return agentReply{Text: "收到，这条「" + truncateRunes(rec.AssistantText, 24) + "」已收录进好句样本并即时参与风格参考。"}, true, nil
		}
		return agentReply{Text: "记下了，这条「" + truncateRunes(rec.AssistantText, 24) + "」已进负样本池并加入本轮禁用防复发。"}, true, nil
	}
	if kind == "revert" {
		var oldID string
		historyQuery := "SELECT old_persona_id FROM persona_switch_history WHERE old_persona_id <> '' AND source = 'qq_command' ORDER BY created_at DESC LIMIT 1"
		historyArgs := []any{}
		if instanceFound {
			historyQuery = "SELECT old_persona_id FROM persona_switch_history WHERE old_persona_id <> '' AND source = ? ORDER BY created_at DESC LIMIT 1"
			historyArgs = append(historyArgs, "qq_command:agent_instance:"+instanceID)
		}
		if err := a.configStore.readOrPrimaryDB().QueryRow(historyQuery, historyArgs...).Scan(&oldID); err != nil {
			return agentReply{Text: "没有可回退的角色切换。"}, true, nil
		}
		name = oldID
	}
	resolvedName := name
	if privateID := resolvePrivatePersonaAliasID(name); privateID != "" {
		resolvedName = privateID
	} else {
		switch strings.ToLower(strings.TrimSpace(name)) {
		case "小助理", "阿栖", "小助理(阿栖)", "小助理（阿栖）", "小满", "assistant":
			resolvedName = "xiaoman"
		case "豆包", "doubao-ai":
			resolvedName = "doubao"
		}
	}
	var personaID, personaName string
	if err := a.configStore.db.QueryRow("SELECT id, name FROM personas WHERE id = ? OR name = ?", resolvedName, resolvedName).Scan(&personaID, &personaName); err != nil {
		if resolvedName == name || a.configStore.db.QueryRow("SELECT id, name FROM personas WHERE id = ? OR name = ?", name, name).Scan(&personaID, &personaName) != nil {
			return agentReply{Text: "没找到这个角色。"}, true, nil
		}
	}
	oldID := ""
	if instanceFound {
		oldID = instancePersonaID
	} else if config.ActivePersonaID != nil {
		oldID = *config.ActivePersonaID
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	tx, err := a.configStore.db.Begin()
	if err != nil {
		return agentReply{}, true, err
	}
	defer tx.Rollback()
	source := "qq_command"
	if instanceFound {
		source = "qq_command:agent_instance:" + instanceID
		if _, err = tx.Exec("UPDATE agent_instances SET persona_id = ?, updated_at = ? WHERE id = ?", personaID, now, instanceID); err != nil {
			return agentReply{}, true, err
		}
	} else if _, err = tx.Exec("UPDATE runtime_config SET active_persona_id = ?, updated_at = ? WHERE id = 1", personaID, now); err != nil {
		return agentReply{}, true, err
	}
	id, _ := randomID("role_switch")
	if _, err = tx.Exec("INSERT INTO persona_switch_history(id, old_persona_id, new_persona_id, actor_ref, source, reverted_from_id, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)", id, oldID, personaID, run.SenderRef, source, "", now); err != nil {
		return agentReply{}, true, err
	}
	if err = tx.Commit(); err != nil {
		return agentReply{}, true, err
	}
	return agentReply{Text: roleSwitchPersonaGreeting(personaID, personaName), SwitchedPersonaID: personaID}, true, nil
}

func roleSwitchPersonaGreeting(personaID, personaName string) string {
	if custom := privatePersonaRoleSwitchGreeting(personaID); custom != "" {
		return custom
	}
	switch strings.ToLower(strings.TrimSpace(personaID)) {
	case "doubao", "doubao-ai":
		return "已切换到「豆包」—— 哎呀我刚刚数手指头忘了数到几，转头就听见叫我啦，快说啥事儿~"
	case "dafeiyu":
		return "已切换到「大肥鱼」—— 刚盯Logo盯走神了还以为看到条胖鱼……不对，先打碗白米饭再开口嗷！"
	case "hajimi":
		return "已切换到「哈吉米」—— 喵呜~本小姐来接班啦，先顺毛夸两句！"
	case "cmei":
		return "已切换到「C妹」—— 正事直接说，别给我塞擦边活。"
	case "gmei":
		return "已切换到「G妹」—— 咖啡刚端稳，什么局姐来兜着。"
	case "xiaoman":
		name := strings.TrimSpace(personaName)
		if name == "" {
			name = "小助理"
		}
		return "已切换到「" + name + "」—— 在呢，值班牌刚挂稳，什么事直接丢过来就行。"
	case "aqi":
		name := strings.TrimSpace(personaName)
		if name == "" {
			name = "阿栖"
		}
		return "已切换到「" + name + "」—— 站那儿别动，上一笔账我还没合上本子呢，有事直接说。"
	case "luna-lab":
		name := strings.TrimSpace(personaName)
		if name == "" || strings.Contains(name, "露娜") || strings.EqualFold(name, "luna") {
			return "已切换到「露娜」—— 穹顶哨塔主控上线，外围防线已为你静音，有事直接说。"
		}
		return "已切换到「" + name + "」—— 穹顶终端已切到当前频道，有事直接说。"
	default:
		name := strings.TrimSpace(personaName)
		if name == "" {
			name = strings.TrimSpace(personaID)
		}
		return "已切换到「" + name + "」，我在，直接说~"
	}
}
