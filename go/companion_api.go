package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"nisoo-core/internal/voice"
)

type styleOverrideCtxKey struct{}

func withStyleOverrideContext(ctx context.Context, prompt string) context.Context {
	trimmed := strings.TrimSpace(prompt)
	if trimmed == "" {
		return ctx
	}
	return context.WithValue(ctx, styleOverrideCtxKey{}, trimmed)
}

func styleOverrideFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if val, ok := ctx.Value(styleOverrideCtxKey{}).(string); ok {
		return strings.TrimSpace(val)
	}
	return ""
}

func moodFriendlyLabel(mood string) string {
	switch strings.TrimSpace(mood) {
	case botMoodCheerful:
		return "心情很好"
	case botMoodTeased:
		return "带点小傲娇"
	case botMoodDeflated:
		return "有一点蔫"
	default:
		return "平静在线"
	}
}

func (a *AgentRuntime) currentCompanionMood(ctx context.Context, personaID, sessionID string) (string, string) {
	if a == nil || a.memory == nil || !a.moodContinuityEnabled(ctx) {
		return botMoodNeutral, moodFriendlyLabel(botMoodNeutral)
	}
	sessionKey := strings.TrimSpace(sessionID)
	if sessionKey == "" {
		sessionKey = "owner"
	}
	conv := "mobile:" + sessionKey
	if strings.TrimSpace(personaID) != "" {
		conv = personaConversationRef(personaID, conv)
	}
	mood := strings.TrimSpace(a.memory.BotMood(ctx, conv))
	return mood, moodFriendlyLabel(mood)
}

func (a *AgentRuntime) handleCompanionManagement(w http.ResponseWriter, r *http.Request, path string) error {
	switch {
	case path == "/api/v1/companion/homestead":
		return a.handleCompanionHomesteadGet(w, r)

	case path == "/api/v1/companion/homestead/checkin":
		return a.handleCompanionHomesteadCheckin(w, r)

	case path == "/api/v1/companion/homestead/interact":
		return a.handleCompanionHomesteadInteract(w, r)

	case path == "/api/v1/companion/homestead/room":
		return a.handleCompanionHomesteadRoomPut(w, r)

	case path == "/api/v1/companion/homestead/placements":
		return a.handleCompanionHomesteadPlacements(w, r)

	case path == "/api/v1/companion/workshop/character":
		return a.handleStudio(w, r)

	case path == "/api/v1/companion/workshop/items":
		return a.handleCompanionWorkshopItemsGet(w, r)

	case path == "/api/v1/companion/workshop/claim":
		return a.handleCompanionWorkshopClaim(w, r)

	case path == "/api/v1/companion/workshop/publish":
		return a.handleCompanionWorkshopPublish(w, r)

	case path == "/api/v1/companion/vault" || strings.HasPrefix(path, "/api/v1/companion/vault/"):
		return a.handleCompanionVaultAPI(w, r, path)

	case path == "/api/v1/companion/director-state":
		return a.handleCompanionDirectorState(w, r)

	case path == "/api/v1/companion/visual/redraw":
		return a.handleCompanionVisualRedraw(w, r)

	case path == "/api/v1/companion/comfyui-workflows":
		return a.handleComfyUIWorkflowsAPI(w, r)

	case path == "/api/v1/companion/lookbook" || strings.HasPrefix(path, "/api/v1/companion/lookbook/"):
		return a.handleCompanionLookbookAPI(w, r, path)

	case path == "/api/v1/companion/weather":
		return a.handleCompanionWeatherAPI(w, r)

	case path == "/api/v1/companion/state":
		if r.Method != http.MethodGet {
			return mgmtMethodNotAllowed()
		}
		return a.handleCompanionState(w, r)

	case path == "/api/v1/companion/voice-mode":
		return a.handleCompanionVoiceMode(w, r)

	case path == "/api/v1/companion/activity":
		if r.Method != http.MethodGet {
			return mgmtMethodNotAllowed()
		}
		return a.handleCompanionActivityGet(w, r)

	case path == "/api/v1/companion/partners" || strings.HasPrefix(path, "/api/v1/companion/partners/"):
		return a.handleCompanionPartners(w, r, path)

	case path == "/api/v1/companion/persona-archetypes":
		return a.handleCompanionPersonaArchetypes(w, r)

	case path == "/api/v1/companion/persona-archetypes/install":
		return a.handleCompanionPersonaArchetypesInstall(w, r)

	case path == "/api/v1/companion/persona-workshop/catalog":
		return a.handlePersonaWorkshopCatalog(w, r)

	case path == "/api/v1/companion/persona-workshop/preview":
		return a.handlePersonaWorkshopPreview(w, r)

	case path == "/api/v1/companion/persona-workshop/create":
		return a.handlePersonaWorkshopCreate(w, r)

	case strings.HasPrefix(path, "/api/v1/companion/persona-workshop/blueprint/"):
		return a.handlePersonaWorkshopBlueprintItem(w, r, path)

	case strings.HasPrefix(path, "/api/v1/companion/persona-workshop/export/"):
		return a.handlePersonaWorkshopExport(w, r, path)

	case path == "/api/v1/companion/avatar-pack/apply-media":
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		return a.handleCompanionAvatarApplyMedia(w, r)

	case path == "/api/v1/companion/reminders":
		return a.handleCompanionRemindersCollection(w, r)

	case strings.HasPrefix(path, "/api/v1/companion/reminders/"):
		return a.handleCompanionReminderItem(w, r, path)

	case path == "/api/v1/chat/sessions/search":
		if r.Method != http.MethodGet {
			return mgmtMethodNotAllowed()
		}
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		pid := strings.TrimSpace(r.URL.Query().Get("personaId"))
		hits, err := a.configStore.searchCompanionMessages(q, pid, 30)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, map[string]any{"items": hits, "total": len(hits)})
		return nil

	case path == "/api/v1/chat/sessions":
		return a.handleChatSessionsCollection(w, r)

	case strings.HasPrefix(path, "/api/v1/chat/sessions/"):
		return a.handleChatSessionItem(w, r, path)

	case path == "/api/v1/reply-styles/extract":
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		return a.handleReplyStyleExtract(w, r)

	case path == "/api/v1/reply-styles/custom":
		return a.handleCustomReplyStylesCollection(w, r)

	case strings.HasPrefix(path, "/api/v1/reply-styles/custom/"):
		return a.handleCustomReplyStyleItem(w, r, path)

	case path == "/api/v1/relationship/memories":
		return a.handleRelationshipMemoriesCollection(w, r)

	case path == "/api/v1/relationship/memories/graph":
		if r.Method != http.MethodGet {
			return mgmtMethodNotAllowed()
		}
		pid := strings.TrimSpace(r.URL.Query().Get("personaId"))
		graph, err := a.configStore.buildRelationshipMemoryGraph(pid)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, graph)
		return nil

	case strings.HasPrefix(path, "/api/v1/relationship/memories/"):
		return a.handleRelationshipMemoryItem(w, r, path)

	case path == "/api/v1/relationship/core-blocks" || strings.HasPrefix(path, "/api/v1/relationship/core-blocks/"):
		return a.handleRelationshipCoreBlocksAPI(w, r, path)

	case path == "/api/v1/relationship/reflections" || strings.HasPrefix(path, "/api/v1/relationship/reflections/"):
		return a.handleRelationshipReflectionsAPI(w, r, path)

	case path == "/api/v1/voice/tts":
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		return a.handleCompanionTTS(w, r)

	case path == "/api/v1/voice/voices":
		return a.handleCompanionVoices(w, r)

	case path == "/api/v1/voice/stt":
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		return a.handleCompanionSTT(w, r)

	case strings.HasPrefix(path, "/api/v1/companion/media/"):
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			return mgmtMethodNotAllowed()
		}
		return a.handleCompanionAudioMedia(w, r, path)

	case path == "/api/v1/companion/avatar-pack":
		if r.Method != http.MethodGet {
			return mgmtMethodNotAllowed()
		}
		return a.handleCompanionAvatarPackGet(w, r)

	case path == "/api/v1/companion/avatar-pack/mode":
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		return a.handleCompanionAvatarModePost(w, r)

	case path == "/api/v1/companion/avatar-pack/state":
		switch r.Method {
		case http.MethodPost:
			return a.handleCompanionAvatarStateUpload(w, r)
		case http.MethodDelete:
			return a.handleCompanionAvatarStateDelete(w, r)
		default:
			return mgmtMethodNotAllowed()
		}

	case path == "/api/v1/companion/avatar-pack/skin":
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		return a.handleCompanionAvatarSkinPost(w, r)

	case path == "/api/v1/companion/avatar-pack/live2d":
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		return a.handleCompanionAvatarLive2DUpload(w, r)

	case path == "/api/v1/companion/avatar-pack/puppet":
		switch r.Method {
		case http.MethodPost:
			return a.handleCompanionAvatarPuppetUpload(w, r)
		case http.MethodDelete:
			return a.handleCompanionAvatarPuppetDelete(w, r)
		default:
			return mgmtMethodNotAllowed()
		}

	case path == "/api/v1/companion/avatar-pack/3d":
		switch r.Method {
		case http.MethodPost:
			return a.handleCompanionAvatar3DUpload(w, r)
		case http.MethodDelete:
			return a.handleCompanionAvatar3DDelete(w, r)
		default:
			return mgmtMethodNotAllowed()
		}

	case path == "/api/v1/companion/avatar-pack/puppet/decompose":
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		return a.handleCompanionPuppetDecompose(w, r)

	case path == "/api/v1/companion/puppet-prompts":
		if r.Method != http.MethodGet {
			return mgmtMethodNotAllowed()
		}
		return a.handleCompanionPuppetPrompts(w, r)

	case strings.HasPrefix(path, "/api/v1/companion/avatar-files/"):
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			return mgmtMethodNotAllowed()
		}
		return a.handleCompanionAvatarFileServe(w, r, path)

	case path == "/api/v1/companion/export":
		if r.Method != http.MethodGet {
			return mgmtMethodNotAllowed()
		}
		bundle, err := a.configStore.exportCompanionBackup()
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, bundle)
		return nil

	case path == "/api/v1/companion/import":
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		rawBody, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
		if err != nil {
			return coreInvalid("failed to read backup bundle")
		}
		var bundle companionBackupBundle
		if err = json.Unmarshal(rawBody, &bundle); err != nil {
			return coreInvalid("invalid backup JSON: " + err.Error())
		}
		counts, err := a.configStore.importCompanionBackup(bundle)
		if err != nil {
			return coreInvalid(err.Error())
		}
		_ = a.configStore.mgmtAudit("companion_backup_import", "companion", "backup", []string{"styles", "memories", "voices", "sessions"})
		mgmtWriteData(w, http.StatusOK, map[string]any{"ok": true, "imported": counts})
		return nil

	case path == "/api/v1/companion/persona-card-v4":
		if r.Method != http.MethodGet {
			return mgmtMethodNotAllowed()
		}
		pid := strings.TrimSpace(r.URL.Query().Get("personaId"))
		sessionID := strings.TrimSpace(r.URL.Query().Get("sessionId"))
		if pid == "" {
			if cfg, err := a.configStore.runtimeConfig(); err == nil && cfg.ActivePersonaID != nil {
				pid = strings.TrimSpace(*cfg.ActivePersonaID)
			}
		}
		convRef := ""
		if sessionID != "" {
			convRef = "mobile:" + sessionID
		}
		mgmtWriteData(w, http.StatusOK, a.resolvePersonaCardV4(pid, convRef, time.Now()))
		return nil

	case path == "/api/v1/companion/persona-feedback":
		return a.handleCompanionPersonaFeedback(w, r)

	case path == "/api/v1/companion/persona-feedback/export":
		return a.handleCompanionPersonaFeedbackExport(w, r)

	default:
		return mgmtNotFound("route")
	}
}

func (a *AgentRuntime) handleCompanionState(w http.ResponseWriter, r *http.Request) error {
	personaID := strings.TrimSpace(r.URL.Query().Get("personaId"))
	sessionID := strings.TrimSpace(r.URL.Query().Get("sessionId"))
	activeStyleID, _, _, _ := a.replyStylePresetsSnapshot()
	if personaID == "" {
		if cfg, err := a.configStore.runtimeConfig(); err == nil && cfg.ActivePersonaID != nil {
			personaID = strings.TrimSpace(*cfg.ActivePersonaID)
		}
	}
	mood, moodLabel := a.currentCompanionMood(r.Context(), personaID, sessionID)
	var sessionCount, memoryCount int
	if a.configStore != nil && a.configStore.db != nil {
		rdb := a.configStore.readOrPrimaryDB()
		_ = rdb.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM companion_sessions`).Scan(&sessionCount)
		_ = rdb.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM relationship_memories WHERE COALESCE(valid_until, '') = ''`).Scan(&memoryCount)
	}
	convRef := ""
	if sessionID != "" {
		convRef = "mobile:" + sessionID
	}
	card := a.resolvePersonaCardV4(personaID, convRef, time.Now())
	mgmtWriteData(w, http.StatusOK, map[string]any{
		"mood":            mood,
		"moodLabel":       moodLabel,
		"timeOfDay":       timeOfDayLabel(time.Now()),
		"activePersonaId": personaID,
		"activeStyleId":   activeStyleID,
		"sessionCount":    sessionCount,
		"memoryCount":     memoryCount,
		"liveState":       card.LiveState,
		"voiceMode":       a.isConversationVoiceModeActive("mobile:" + firstNonEmpty(sessionID, "owner")),
		"desktopMode":     isTruthyEnvFlag("NISOO_DESKTOP_MODE") || isTruthyEnvFlag("NISOO_LITE_MODE"),
		"deploymentMode":  resolveDeploymentMode(),
		"edition":         resolveRuntimeEdition(),
		"proSyncContract": proSyncContractVersion,
		"schemaVersion":   nativeCoreSchemaVersion,
		"version":         nisooRuntimeVersion,
	})
	return nil
}

func (a *AgentRuntime) handleCompanionVoiceMode(w http.ResponseWriter, r *http.Request) error {
	switch r.Method {
	case http.MethodGet:
		sessionID := firstNonEmpty(strings.TrimSpace(r.URL.Query().Get("sessionId")), "owner")
		convRef := strings.TrimSpace(r.URL.Query().Get("conversationRef"))
		if convRef == "" {
			convRef = "mobile:" + sessionID
		}
		mgmtWriteData(w, http.StatusOK, map[string]any{
			"enabled":         a.isConversationVoiceModeActive(convRef),
			"conversationRef": convRef,
		})
		return nil
	case http.MethodPost:
		var body struct {
			PersonaID       string `json:"personaId"`
			SessionID       string `json:"sessionId"`
			ConversationRef string `json:"conversationRef"`
			Enabled         bool   `json:"enabled"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&body); err != nil {
			return coreInvalid("invalid request body")
		}
		sessionID := firstNonEmpty(strings.TrimSpace(body.SessionID), "owner")
		convRef := strings.TrimSpace(body.ConversationRef)
		if convRef == "" {
			convRef = "mobile:" + sessionID
		}
		pid := firstNonEmpty(strings.TrimSpace(body.PersonaID), "doubao")
		expiresAt := a.setConversationVoiceMode(convRef, body.Enabled)
		if strings.HasPrefix(convRef, "mobile:") && a.configStore != nil && a.configStore.companionSessionExists(sessionID) {
			enabledCopy := body.Enabled
			_, _ = a.configStore.updateCompanionSession(sessionID, companionSessionPatch{AutoTTS: &enabledCopy})
		}
		evtData := map[string]any{
			"enabled":         body.Enabled,
			"conversationRef": convRef,
			"persist":         false,
		}
		if !expiresAt.IsZero() {
			evtData["expiresAt"] = expiresAt.Format(time.RFC3339)
		}
		a.publishCompanionEvent(companionEvent{
			Type:      "voice_mode_changed",
			PersonaID: pid,
			SessionID: sessionID,
			Data:      evtData,
		})
		mgmtWriteData(w, http.StatusOK, map[string]any{
			"enabled":         body.Enabled,
			"conversationRef": convRef,
		})
		return nil
	default:
		return mgmtMethodNotAllowed()
	}
}

func (a *AgentRuntime) handleChatSessionsCollection(w http.ResponseWriter, r *http.Request) error {
	switch r.Method {
	case http.MethodGet:
		pid := strings.TrimSpace(r.URL.Query().Get("personaId"))
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		excludeEmpty := strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("excludeEmpty")), "1") ||
			strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("excludeEmpty")), "true")
		if excludeEmpty {
			_, _ = a.configStore.pruneEmptyCompanionSessions(3 * time.Minute)
		}
		items, err := a.configStore.listCompanionSessions(pid, q, 100)
		if err != nil {
			return err
		}
		if excludeEmpty {
			filtered := make([]companionSessionRecord, 0, len(items))
			for _, it := range items {
				if it.MessageCount == 0 && !it.Pinned && !it.IsEphemeral && strings.TrimSpace(it.EngineID) == "" && (it.Title == "" || it.Title == "新对话") {
					continue
				}
				filtered = append(filtered, it)
			}
			items = filtered
		}
		mgmtWriteData(w, http.StatusOK, map[string]any{"items": items, "total": len(items)})
		return nil

	case http.MethodPost:
		var payload struct {
			PersonaID      string `json:"personaId"`
			ProjectID      string `json:"projectId"`
			EngineID       string `json:"engineId"`
			NativeThreadID string `json:"nativeThreadId"`
			IsEphemeral    *bool  `json:"isEphemeral"`
			Title          string `json:"title"`
			StyleID        string `json:"styleId"`
			BubbleMode     *bool  `json:"bubbleMode"`
			AutoTTS        *bool  `json:"autoTts"`
		}
		if _, err := decodeCoreObject(r, coreFieldSet("personaId", "projectId", "engineId", "nativeThreadId", "isEphemeral", "title", "styleId", "bubbleMode", "autoTts"), "chat session", &payload); err != nil {
			return err
		}
		bubble := true
		if payload.BubbleMode != nil {
			bubble = *payload.BubbleMode
		}
		autoTTS := false
		if payload.AutoTTS != nil {
			autoTTS = *payload.AutoTTS
		}
		isEphemeral := false
		if payload.IsEphemeral != nil {
			isEphemeral = *payload.IsEphemeral
		}
		rec, err := a.configStore.createCompanionSessionWithOptions(companionSessionCreateOptions{
			PersonaID:      payload.PersonaID,
			ProjectID:      payload.ProjectID,
			EngineID:       payload.EngineID,
			NativeThreadID: payload.NativeThreadID,
			IsEphemeral:    isEphemeral,
			Title:          payload.Title,
			StyleID:        payload.StyleID,
			BubbleMode:     bubble,
			AutoTTS:        autoTTS,
		})
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusCreated, rec)
		return nil

	default:
		return mgmtMethodNotAllowed()
	}
}

func (a *AgentRuntime) handleChatSessionItem(w http.ResponseWriter, r *http.Request, path string) error {
	rest := strings.TrimPrefix(path, "/api/v1/chat/sessions/")
	if strings.HasSuffix(rest, "/checkpoints") {
		sid := strings.TrimPrefix(strings.TrimSuffix(rest, "/checkpoints"), "mobile:")
		if sid == "" || strings.Contains(sid, "/") {
			return mgmtNotFound("chat session")
		}
		return a.handleChatSessionCheckpoints(w, r, sid)
	}
	if strings.HasSuffix(rest, "/rewind") {
		sid := strings.TrimPrefix(strings.TrimSuffix(rest, "/rewind"), "mobile:")
		if sid == "" || strings.Contains(sid, "/") {
			return mgmtNotFound("chat session")
		}
		return a.handleChatSessionRewind(w, r, sid)
	}
	if strings.HasSuffix(rest, "/handoff") {
		sid := strings.TrimPrefix(strings.TrimSuffix(rest, "/handoff"), "mobile:")
		if sid == "" || strings.Contains(sid, "/") {
			return mgmtNotFound("chat session")
		}
		return a.handleChatSessionHandoff(w, r, sid)
	}
	if strings.HasSuffix(rest, "/promote-project") {
		sid := strings.TrimPrefix(strings.TrimSuffix(rest, "/promote-project"), "mobile:")
		if sid == "" || strings.Contains(sid, "/") {
			return mgmtNotFound("chat session")
		}
		return a.handleChatSessionPromoteProject(w, r, sid)
	}
	id, err := mgmtPathID(path, "/api/v1/chat/sessions/")
	if err != nil {
		return err
	}
	id = strings.TrimPrefix(id, "mobile:")
	switch r.Method {
	case http.MethodGet:
		if members, ok := r.URL.Query()["party"]; ok {
			room, err := partyRoomID(id, r.URL.Query().Get("personaId"), members)
			if err != nil {
				return err
			}
			if !a.configStore.companionSessionExists(id) {
				return mgmtNotFound("chat session")
			}
			messages, err := a.configStore.partyMessages(id, room, 100)
			if err != nil {
				return err
			}
			mgmtWriteData(w, http.StatusOK, map[string]any{"messages": messages})
			return nil
		}
		session, messages, err := a.configStore.getCompanionSession(id)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, map[string]any{
			"session":  session,
			"messages": messages,
		})
		return nil

	case http.MethodPut:
		var patch companionSessionPatch
		fields, err := decodeCoreObject(r, coreFieldSet("title", "personaId", "projectId", "engineId", "nativeThreadId", "isEphemeral", "mode", "styleId", "pinned", "bubbleMode", "autoTts"), "chat session patch", &patch)
		if err != nil {
			return err
		}
		if len(fields) == 0 {
			return coreInvalid("at least one field is required")
		}
		updated, err := a.configStore.updateCompanionSession(id, patch)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, updated)
		return nil

	case http.MethodDelete:
		if err := a.configStore.deleteCompanionSession(id); err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, map[string]any{"id": id, "deleted": true})
		return nil

	default:
		return mgmtMethodNotAllowed()
	}
}

func (a *AgentRuntime) handleChatSessionHandoff(w http.ResponseWriter, r *http.Request, sourceSessionID string) error {
	if r.Method != http.MethodPost {
		return mgmtMethodNotAllowed()
	}
	var req struct {
		TargetSessionID string `json:"targetSessionId"`
		TargetPersonaID string `json:"targetPersonaId"`
		TargetEngineID  string `json:"targetEngineId"`
		TargetProjectID string `json:"targetProjectId"`
		Summary         string `json:"summary"`
		MessageText     string `json:"messageText"`
		OpenNewSession  bool   `json:"openNewSession"`
		Title           string `json:"title"`
	}
	if _, err := decodeCoreObject(r, coreFieldSet(
		"targetSessionId", "targetPersonaId", "targetEngineId", "targetProjectId",
		"summary", "messageText", "openNewSession", "title",
	), "session handoff", &req); err != nil {
		return err
	}

	sourceSession, sourceMessages, err := a.configStore.getCompanionSession(sourceSessionID)
	if err != nil {
		return err
	}
	deliverable := strings.TrimSpace(req.Summary)
	if deliverable == "" {
		deliverable = strings.TrimSpace(req.MessageText)
	}
	if deliverable == "" {
		for i := len(sourceMessages) - 1; i >= 0; i-- {
			if strings.EqualFold(sourceMessages[i].Role, "assistant") && strings.TrimSpace(sourceMessages[i].Content) != "" {
				deliverable = strings.TrimSpace(sourceMessages[i].Content)
				break
			}
		}
	}
	if deliverable == "" && len(sourceMessages) > 0 {
		deliverable = strings.TrimSpace(sourceMessages[len(sourceMessages)-1].Content)
	}
	for strings.HasPrefix(deliverable, "【成果交接") {
		idx := strings.Index(deliverable, "】")
		if idx < 0 {
			break
		}
		deliverable = strings.TrimSpace(deliverable[idx+len("】"):])
	}
	deliverable = truncateRunes(deliverable, 1800)
	if deliverable == "" {
		return coreInvalid("源会话暂无可交接的内容")
	}

	var targetSession companionSessionRecord
	if targetID := strings.TrimSpace(req.TargetSessionID); targetID != "" {
		if targetID == sourceSession.ID {
			return coreInvalid("目标会话不能与当前会话相同")
		}
		targetSession, err = a.configStore.getCompanionSessionMeta(targetID)
		if err != nil {
			return err
		}
	} else if req.OpenNewSession || strings.TrimSpace(req.TargetPersonaID) != "" || strings.TrimSpace(req.TargetEngineID) != "" {
		projID := strings.TrimSpace(req.TargetProjectID)
		if projID == "" && !sourceSession.IsEphemeral {
			projID = sourceSession.ProjectID
		}
		personaID := firstNonEmpty(strings.TrimSpace(req.TargetPersonaID), sourceSession.PersonaID)
		title := truncateRunes(strings.TrimSpace(req.Title), 60)
		if title == "" {
			title = truncateRunes("交接 · "+firstNonEmpty(sourceSession.Title, "会话"), 60)
		}
		targetSession, err = a.configStore.createCompanionSessionWithOptions(companionSessionCreateOptions{
			PersonaID:  personaID,
			ProjectID:  projID,
			EngineID:   strings.TrimSpace(req.TargetEngineID),
			Title:      title,
			BubbleMode: true,
		})
		if err != nil {
			return err
		}
	} else {
		return coreInvalid("请选择交接目标会话或开启新会话")
	}

	sourceLabel := firstNonEmpty(strings.TrimSpace(sourceSession.Title), sourceSession.ID)
	if sourceSession.EngineID != "" {
		sourceLabel = fmt.Sprintf("%s · %s", sourceLabel, strings.ToUpper(sourceSession.EngineID))
	}
	handoffContent := fmt.Sprintf("【成果交接 · 来自「%s」】\n\n%s", sourceLabel, deliverable)
	msg, err := a.configStore.appendCompanionMessage(targetSession.ID, "assistant", handoffContent, "handoff", nil, nil, nil, "")
	if err != nil {
		return err
	}
	evID, _ := randomID("hndf")
	receipt, _ := a.upsertExecutionReceipt(r.Context(), executionReceiptRecord{
		SessionID: targetSession.ID,
		Source:    firstNonEmpty(sourceSession.EngineID, sourceSession.PersonaID, "partner"),
		EventID:   evID,
		Seq:       1,
		Kind:      "handoff_receipt",
		State:     "completed",
		Payload: map[string]any{
			"sourceSessionId": sourceSession.ID,
			"sourceTitle":     sourceSession.Title,
			"sourceEngineId":  sourceSession.EngineID,
			"targetSessionId": targetSession.ID,
			"targetTitle":     targetSession.Title,
			"targetEngineId":  targetSession.EngineID,
			"preview":         truncateRunes(deliverable, 160),
		},
	})
	refreshedTarget, _ := a.configStore.getCompanionSessionMeta(targetSession.ID)
	if refreshedTarget.ID != "" {
		targetSession = refreshedTarget
	}
	mgmtWriteData(w, http.StatusOK, map[string]any{
		"sourceSessionId": sourceSession.ID,
		"targetSession":   targetSession,
		"message":         msg,
		"receipt":         receipt,
	})
	return nil
}

func (a *AgentRuntime) handleChatSessionPromoteProject(w http.ResponseWriter, r *http.Request, sessionID string) error {
	if r.Method != http.MethodPost {
		return mgmtMethodNotAllowed()
	}
	var req struct {
		ProjectID string `json:"projectId"`
		Title     string `json:"title"`
	}
	if _, err := decodeCoreObject(r, coreFieldSet("projectId", "title"), "promote ephemeral session", &req); err != nil {
		return err
	}
	projectID := strings.TrimSpace(req.ProjectID)
	if projectID == "" {
		projectID = "default"
	}
	ephemeralFalse := false
	patch := companionSessionPatch{
		ProjectID:   &projectID,
		IsEphemeral: &ephemeralFalse,
	}
	if t := strings.TrimSpace(req.Title); t != "" {
		patch.Title = &t
	}
	updated, err := a.configStore.updateCompanionSession(sessionID, patch)
	if err != nil {
		return err
	}
	mgmtWriteData(w, http.StatusOK, map[string]any{
		"session": updated,
	})
	return nil
}

func (a *AgentRuntime) handleCustomReplyStylesCollection(w http.ResponseWriter, r *http.Request) error {
	switch r.Method {
	case http.MethodGet:
		items, err := a.configStore.listCustomReplyStyles()
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, map[string]any{"items": items, "total": len(items)})
		return nil

	case http.MethodPost:
		var input customReplyStyleRecord
		if _, err := decodeCoreObject(r, coreFieldSet("id", "name", "tagline", "bestFor", "prompt", "exampleReply", "warmth", "brevity", "catchphrases"), "custom reply style", &input); err != nil {
			return err
		}
		saved, err := a.configStore.upsertCustomReplyStyle(input)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusCreated, saved)
		return nil

	default:
		return mgmtMethodNotAllowed()
	}
}

func (a *AgentRuntime) handleCustomReplyStyleItem(w http.ResponseWriter, r *http.Request, path string) error {
	id, err := mgmtPathID(path, "/api/v1/reply-styles/custom/")
	if err != nil {
		return err
	}
	switch r.Method {
	case http.MethodPut:
		var input customReplyStyleRecord
		if _, err := decodeCoreObject(r, coreFieldSet("name", "tagline", "bestFor", "prompt", "exampleReply", "warmth", "brevity", "catchphrases"), "custom reply style", &input); err != nil {
			return err
		}
		input.ID = id
		saved, err := a.configStore.upsertCustomReplyStyle(input)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, saved)
		return nil

	case http.MethodDelete:
		if err := a.configStore.deleteCustomReplyStyle(id); err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, map[string]any{"id": id, "deleted": true})
		return nil

	default:
		return mgmtMethodNotAllowed()
	}
}

func (a *AgentRuntime) handleReplyStyleExtract(w http.ResponseWriter, r *http.Request) error {
	var payload struct {
		Name    string   `json:"name"`
		Samples []string `json:"samples"`
		Save    bool     `json:"save"`
		Apply   bool     `json:"apply"`
	}
	if _, err := decodeCoreObject(r, coreFieldSet("name", "samples", "save", "apply"), "reply style extract", &payload); err != nil {
		return err
	}
	if len(payload.Samples) == 0 {
		return coreInvalid("at least one sample utterance is required")
	}
	extracted, err := a.extractStyleFromSamples(r.Context(), payload.Name, payload.Samples)
	if err != nil {
		return err
	}
	if payload.Save {
		saved, err := a.configStore.upsertCustomReplyStyle(extracted)
		if err != nil {
			return err
		}
		extracted = saved
		if payload.Apply {
			_, _, _ = a.applyReplyStylePreset(saved.ID, "", false)
		}
	}
	mgmtWriteData(w, http.StatusOK, extracted)
	return nil
}

func (a *AgentRuntime) handleRelationshipMemoriesCollection(w http.ResponseWriter, r *http.Request) error {
	switch r.Method {
	case http.MethodGet:
		pid := strings.TrimSpace(r.URL.Query().Get("personaId"))
		cat := strings.TrimSpace(r.URL.Query().Get("category"))
		incRaw := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("includeHistory")))
		includeHistory := incRaw == "1" || incRaw == "true" || incRaw == "yes"
		items, err := a.configStore.listRelationshipMemoriesWithOptions(pid, cat, includeHistory, 100)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, map[string]any{"items": items, "total": len(items), "includeHistory": includeHistory})
		return nil

	case http.MethodPost:
		var input relationshipMemoryRecord
		if _, err := decodeCoreObject(r, coreFieldSet("id", "personaId", "category", "title", "content", "importance", "pinned"), "relationship memory", &input); err != nil {
			return err
		}
		saved, err := a.configStore.upsertRelationshipMemory(input)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusCreated, saved)
		return nil

	default:
		return mgmtMethodNotAllowed()
	}
}

func (a *AgentRuntime) handleRelationshipMemoryItem(w http.ResponseWriter, r *http.Request, path string) error {
	id, err := mgmtPathID(path, "/api/v1/relationship/memories/")
	if err != nil {
		return err
	}
	switch r.Method {
	case http.MethodPut:
		var input relationshipMemoryRecord
		if _, err := decodeCoreObject(r, coreFieldSet("personaId", "category", "title", "content", "importance", "pinned"), "relationship memory", &input); err != nil {
			return err
		}
		input.ID = id
		saved, err := a.configStore.upsertRelationshipMemory(input)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, saved)
		return nil

	case http.MethodDelete:
		if err := a.configStore.deleteRelationshipMemory(id); err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, map[string]any{"id": id, "deleted": true})
		return nil

	default:
		return mgmtMethodNotAllowed()
	}
}

func (a *AgentRuntime) resolveCompanionVoiceTarget(ctx context.Context, requestedEngine string) (engine, apiBase, apiKey, defaultVoice, defaultLang string, timeoutSec int) {
	policy, _ := a.loadVoicePolicy(ctx)
	timeoutSec = policy.TimeoutSeconds
	defaultVoice = strings.TrimSpace(policy.VoiceID)
	defaultLang = strings.TrimSpace(policy.Language)
	if defaultLang == "" {
		defaultLang = "zh"
	}

	reqEngine := strings.ToLower(strings.TrimSpace(requestedEngine))
	if reqEngine == "grok" || (reqEngine == "" && policy.Enabled) {
		key := a.grokCredential(policy.CredentialRef)
		if key != "" {
			base := strings.TrimSpace(policy.APIBase)
			if base == "" {
				base = "https://api.x.ai/v1"
			}
			return "grok", base, key, defaultVoice, defaultLang, timeoutSec
		}
	}

	// Look up an enabled OpenAI / OpenAI-compatible provider connection with a valid key.
	if a.configStore != nil && a.configStore.db != nil {
		rows, err := a.configStore.db.QueryContext(ctx, `
			SELECT provider, protocol, api_base, credential_ref, timeout_seconds
			FROM provider_connections
			WHERE enabled = 1
			ORDER BY CASE WHEN provider = 'openai' THEN 0 WHEN protocol = 'openai_chat_completion' THEN 1 ELSE 2 END
		`)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var prov, proto, base, ref string
				var toSec int
				if rows.Scan(&prov, &proto, &base, &ref, &toSec) != nil {
					continue
				}
				if strings.EqualFold(proto, "google_gemini") || strings.EqualFold(prov, "google") || strings.EqualFold(prov, "deepseek") {
					continue
				}
				key := a.providerCredential(ref)
				if key != "" && strings.TrimSpace(base) != "" {
					if timeoutSec <= 0 {
						timeoutSec = toSec
					}
					return "openai", strings.TrimSpace(base), key, defaultVoice, defaultLang, timeoutSec
				}
			}
		}
	}

	if envBase := strings.TrimSpace(a.effectiveVoiceAPIBase()); envBase != "" {
		if envKey := nisooEnv("VOICE_API_KEY"); envKey != "" {
			return "openai", envBase, envKey, defaultVoice, defaultLang, timeoutSec
		}
	}
	return "", "", "", defaultVoice, defaultLang, timeoutSec
}

func (a *AgentRuntime) handleCompanionVoices(w http.ResponseWriter, r *http.Request) error {
	switch r.Method {
	case http.MethodGet:
		personaID := strings.TrimSpace(r.URL.Query().Get("personaId"))
		if personaID == "" && a.configStore != nil {
			if cfg, err := a.configStore.runtimeConfig(); err == nil && cfg.ActivePersonaID != nil {
				personaID = strings.TrimSpace(*cfg.ActivePersonaID)
			}
		}
		if personaID == "" {
			personaID = "erdai"
		}
		savedMap, err := a.configStore.listPersonaVoiceSettings()
		if err != nil {
			return err
		}
		var policy grokTTSPolicy
		policy, _ = a.loadVoicePolicy(r.Context())
		_, fishKey := a.resolveFishTTSCredential(policy)
		_, geminiKey := a.resolveGeminiTTSCredential(policy)
		grokConfigured := strings.TrimSpace(policy.APIBase) != "" && a.grokCredential(policy.CredentialRef) != ""

		prof := voice.DefaultPersonaVoiceProfile(personaID)
		globalEngine := strings.ToLower(strings.TrimSpace(policy.Engine))
		active := personaVoiceRecord{
			PersonaID:   personaID,
			Engine:      "edge",
			VoiceID:     prof.EdgeVoice,
			Rate:        prof.EdgeRate,
			Pitch:       prof.EdgePitch,
			StylePrompt: prof.GeminiStyleHint,
		}
		if fishKey != "" && (globalEngine == "" || globalEngine == "auto" || globalEngine == "fish") {
			active.Engine = "fish"
			active.VoiceID = prof.FishVoice
		} else if globalEngine == "gemini" && geminiKey != "" {
			active.Engine = "gemini"
			active.VoiceID = prof.GeminiVoice
		} else if geminiKey != "" {
			active.Engine = "gemini"
			active.VoiceID = prof.GeminiVoice
		} else if grokConfigured {
			active.Engine = "auto"
			active.VoiceID = prof.GrokVoice
		}
		if saved, ok := savedMap[personaID]; ok {
			active = saved
			savedEngine := strings.ToLower(strings.TrimSpace(saved.Engine))
			isLegacyEdge := savedEngine == "edge" && (saved.VoiceID == "" || strings.EqualFold(saved.VoiceID, prof.EdgeVoice) || strings.HasPrefix(saved.VoiceID, "en-US-"))
			isDefaultGemini := savedEngine == "gemini" && (saved.VoiceID == "" || strings.EqualFold(saved.VoiceID, prof.GeminiVoice))
			if (globalEngine == "" || globalEngine == "auto" || globalEngine == "fish") && fishKey != "" && (savedEngine == "" || isLegacyEdge || isDefaultGemini) {
				active.Engine = "fish"
				active.VoiceID = firstNonEmpty(strings.TrimSpace(saved.FishVoice), prof.FishVoice)
			} else if globalEngine == "gemini" && geminiKey != "" && (savedEngine == "" || isLegacyEdge) {
				active.Engine = "gemini"
				active.VoiceID = firstNonEmpty(strings.TrimSpace(saved.GeminiVoice), prof.GeminiVoice)
			}
			if active.VoiceID == "" {
				if strings.EqualFold(active.Engine, "fish") {
					active.VoiceID = firstNonEmpty(strings.TrimSpace(saved.FishVoice), prof.FishVoice)
				} else if strings.EqualFold(active.Engine, "grok") || strings.EqualFold(active.Engine, "auto") {
					active.VoiceID = firstNonEmpty(strings.TrimSpace(saved.GrokVoice), prof.GrokVoice)
				} else if strings.EqualFold(active.Engine, "gemini") {
					active.VoiceID = firstNonEmpty(strings.TrimSpace(saved.GeminiVoice), prof.GeminiVoice)
				} else {
					active.VoiceID = prof.EdgeVoice
				}
			}
			if strings.TrimSpace(active.StylePrompt) == "" {
				active.StylePrompt = prof.GeminiStyleHint
			}
		}
		mgmtWriteData(w, http.StatusOK, map[string]any{
			"voices":           voice.EdgeChineseVoices(),
			"fishVoices":       voice.FishChineseVoices(),
			"fishConfigured":   fishKey != "",
			"grokVoices":       voice.GrokVoices(),
			"grokConfigured":   grokConfigured,
			"geminiVoices":     voice.GeminiChineseVoices(),
			"geminiConfigured": geminiKey != "",
			"active":           active,
			"personaVoices":    savedMap,
		})
		return nil

	case http.MethodPut:
		var payload struct {
			PersonaID   string `json:"personaId"`
			Engine      string `json:"engine"`
			VoiceID     string `json:"voiceId"`
			GeminiVoice string `json:"geminiVoice"`
			FishVoice   string `json:"fishVoice"`
			GrokVoice   string `json:"grokVoice"`
			Rate        string `json:"rate"`
			Pitch       string `json:"pitch"`
			StylePrompt string `json:"stylePrompt"`
		}
		fields, err := decodeCoreObject(r, coreFieldSet("personaId", "engine", "voiceId", "geminiVoice", "fishVoice", "grokVoice", "rate", "pitch", "stylePrompt"), "persona voice", &payload)
		if err != nil {
			return err
		}
		pid := strings.TrimSpace(payload.PersonaID)
		if pid == "" {
			return coreInvalid("personaId is required")
		}
		existing, existingFound, _ := a.configStore.getPersonaVoiceSetting(pid)
		engine := strings.ToLower(strings.TrimSpace(payload.Engine))
		if engine == "" {
			if existingFound && strings.TrimSpace(existing.Engine) != "" {
				engine = strings.ToLower(strings.TrimSpace(existing.Engine))
			} else {
				engine = "edge"
			}
		}
		switch engine {
		case "fish", "edge", "gemini", "auto", "openai", "grok", "browser":
		default:
			return coreInvalid("engine must be one of: fish, edge, gemini, auto, openai, grok, browser")
		}
		prof := voice.DefaultPersonaVoiceProfile(pid)
		geminiVoice := strings.TrimSpace(payload.GeminiVoice)
		if _, hasGem := fields["geminiVoice"]; !hasGem && existingFound {
			geminiVoice = existing.GeminiVoice
		}
		fishVoice := strings.TrimSpace(payload.FishVoice)
		if _, hasFish := fields["fishVoice"]; !hasFish && existingFound {
			fishVoice = existing.FishVoice
		}
		grokVoice := strings.TrimSpace(payload.GrokVoice)
		if _, hasGrok := fields["grokVoice"]; !hasGrok && existingFound {
			grokVoice = existing.GrokVoice
		}
		voiceID := strings.TrimSpace(payload.VoiceID)
		if voiceID != "" {
			if _, hasFish := fields["fishVoice"]; !hasFish && engine == "fish" && voice.IsValidFishVoice(voiceID) {
				fishVoice = voiceID
			}
			if _, hasGem := fields["geminiVoice"]; !hasGem && engine == "gemini" && voice.IsValidGeminiVoice(voiceID) {
				geminiVoice = voiceID
			}
			if _, hasGrok := fields["grokVoice"]; !hasGrok && (engine == "grok" || engine == "auto") && voice.IsValidGrokVoice(voiceID) {
				grokVoice = voiceID
			}
		}
		if voiceID == "" {
			switch engine {
			case "gemini":
				voiceID = firstNonEmpty(geminiVoice, prof.GeminiVoice)
			case "fish":
				voiceID = firstNonEmpty(fishVoice, prof.FishVoice)
			case "grok", "auto":
				voiceID = firstNonEmpty(grokVoice, prof.GrokVoice)
			case "edge":
				if existingFound && strings.EqualFold(existing.Engine, "edge") && voice.IsValidEdgeVoice(existing.VoiceID) {
					voiceID = existing.VoiceID
				} else {
					voiceID = prof.EdgeVoice
				}
			}
		}
		rate := strings.TrimSpace(payload.Rate)
		if _, hasRate := fields["rate"]; !hasRate {
			if existingFound && strings.TrimSpace(existing.Rate) != "" {
				rate = existing.Rate
			} else {
				rate = prof.EdgeRate
			}
		}
		pitch := strings.TrimSpace(payload.Pitch)
		if _, hasPitch := fields["pitch"]; !hasPitch {
			if existingFound && strings.TrimSpace(existing.Pitch) != "" {
				pitch = existing.Pitch
			} else {
				pitch = prof.EdgePitch
			}
		}
		stylePrompt := strings.TrimSpace(payload.StylePrompt)
		if _, hasStyle := fields["stylePrompt"]; !hasStyle && existingFound {
			stylePrompt = existing.StylePrompt
		}
		saved, err := a.configStore.upsertPersonaVoiceSetting(personaVoiceRecord{
			PersonaID:   pid,
			Engine:      engine,
			VoiceID:     voiceID,
			GeminiVoice: geminiVoice,
			FishVoice:   fishVoice,
			GrokVoice:   grokVoice,
			Rate:        rate,
			Pitch:       pitch,
			StylePrompt: stylePrompt,
		})
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, saved)
		return nil

	default:
		return mgmtMethodNotAllowed()
	}
}

var (
	voiceRouteClientMu    sync.RWMutex
	voiceRouteClientCache = map[*http.Client]*http.Client{}
	defaultVoiceRouteHTTP = &http.Client{
		Timeout:       voice.DefaultTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
)

func (a *AgentRuntime) voiceRouteClient() *http.Client {
	if a == nil || a.client == nil {
		return defaultVoiceRouteHTTP
	}
	base := a.client
	voiceRouteClientMu.RLock()
	cached := voiceRouteClientCache[base]
	voiceRouteClientMu.RUnlock()
	if cached != nil && cached.Transport == base.Transport {
		return cached
	}
	timeout := base.Timeout
	if timeout <= 0 {
		timeout = voice.DefaultTimeout
	}
	wrapped := &http.Client{
		Transport:     base.Transport,
		Timeout:       timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	voiceRouteClientMu.Lock()
	if len(voiceRouteClientCache) >= 32 {
		clear(voiceRouteClientCache)
	}
	voiceRouteClientCache[base] = wrapped
	voiceRouteClientMu.Unlock()
	return wrapped
}

func (a *AgentRuntime) handleCompanionTTS(w http.ResponseWriter, r *http.Request) error {
	var payload struct {
		Text          string `json:"text"`
		Engine        string `json:"engine"`
		Voice         string `json:"voice"`
		Model         string `json:"model"`
		Language      string `json:"language"`
		Rate          string `json:"rate"`
		Pitch         string `json:"pitch"`
		StylePrompt   string `json:"stylePrompt"`
		PersonaID     string `json:"personaId"`
		VoicePresetID string `json:"voicePresetId"`
		ChatPlayback  bool   `json:"chatPlayback"`
	}
	if _, err := decodeCoreObject(r, coreFieldSet("text", "engine", "voice", "model", "language", "rate", "pitch", "stylePrompt", "personaId", "voicePresetId", "chatPlayback"), "tts request", &payload); err != nil {
		return err
	}
	rawText := truncateTTSText(strings.TrimSpace(payload.Text), 1500)
	if rawText == "" {
		return coreInvalid("text is required")
	}
	text := voice.StripParalinguisticTags(rawText)
	if text == "" {
		text = rawText
	}
	voicePresetID := strings.TrimSpace(payload.VoicePresetID)
	var presetProf *voice.WorkshopVoicePreset
	if voicePresetID != "" {
		vp, ok := findVoicePreset(voicePresetID)
		if !ok {
			return coreInvalid("未知的音色预设 ID：" + voicePresetID)
		}
		presetProf = &vp
	}
	var route voiceRouteView
	writeTTSFileResponse := func(engineName, mimeType, usedVoice, fileName string) error {
		result := map[string]any{
			"ok":       true,
			"engine":   engineName,
			"voice":    usedVoice,
			"mimeType": mimeType,
			"audioUrl": "/api/v1/companion/media/" + fileName,
		}
		if route.Effective.Connection != "" {
			result["model"] = route.Effective.Model
			result["connection"] = route.Effective.Connection
			result["source"] = route.Source
		}
		mgmtWriteData(w, http.StatusOK, result)
		return nil
	}
	withSubBudget := func(budget time.Duration) (context.Context, context.CancelFunc) {
		return context.WithTimeout(r.Context(), budget)
	}

	// Chat playback obeys its private slot. Explicit engine auditions still preview their own presets.
	if payload.ChatPlayback {
		pid := strings.TrimSpace(payload.PersonaID)
		if pid == "" {
			return coreInvalid("请选择朗读角色。")
		}
		var cfg voiceRouteTarget
		var err error
		route, cfg, err = a.voiceRoute(r.Context(), "tts", pid)
		if err != nil {
			return err
		}
		if route.Effective.Connection != "" {
			unavailable := func(reason string) error {
				mgmtWriteData(w, http.StatusOK, map[string]any{"ok": false, "fallback": "text", "message": reason})
				return nil
			}
			if route.Effective.Connection == "off" {
				return unavailable("该角色已关闭朗读。")
			}
			if !route.Ready || strings.TrimSpace(a.mediaDir) == "" {
				return unavailable("朗读连接不可用，请检查凭据、模型和音色。")
			}
			subCtx, cancel := withSubBudget(12 * time.Second)
			audioBytes, mime, err := voice.Synthesize(subCtx, a.voiceRouteClient(), voice.TTSConfig{
				Engine: "openai", APIBase: cfg.APIBase, APIKey: cfg.APIKey, Model: cfg.Model, Voice: route.Effective.Voice, Format: "mp3", TimeoutSeconds: cfg.TimeoutSeconds,
			}, text)
			cancel()
			if err != nil {
				return unavailable("朗读失败，请确认所选连接支持该模型和音色。")
			}
			ext := ttsExtForMime(mime)
			fileName := fmt.Sprintf("cvoice_%s%s", nextCompanionEventID(), ext)
			if err := os.MkdirAll(a.mediaDir, 0o750); err != nil {
				return unavailable("媒体目录不可用。")
			}
			if err := os.WriteFile(filepath.Join(a.mediaDir, fileName), audioBytes, 0o600); err != nil {
				return unavailable("语音缓存写入失败。")
			}
			return writeTTSFileResponse("openai", mime, route.Effective.Voice, fileName)
		}
	}
	if strings.TrimSpace(a.mediaDir) == "" {
		respData := map[string]any{
			"ok":       false,
			"fallback": "browser_speech",
			"message":  "媒体存储未就绪，已切换为系统本地语音朗读",
		}
		if presetProf != nil {
			respData["voicePresetId"] = presetProf.ID
			respData["voice"] = presetProf.Profile.EdgeVoice
			respData["styleHint"] = presetProf.Profile.GeminiStyleHint
		}
		mgmtWriteData(w, http.StatusOK, respData)
		return nil
	}

	reqEngine := strings.ToLower(strings.TrimSpace(payload.Engine))
	chosenVoice := strings.TrimSpace(payload.Voice)
	chosenRate := strings.TrimSpace(payload.Rate)
	chosenPitch := strings.TrimSpace(payload.Pitch)
	pid := strings.TrimSpace(payload.PersonaID)
	prof := voice.DefaultPersonaVoiceProfile(pid)
	savedStylePrompt := ""
	var savedRecord *personaVoiceRecord
	if presetProf != nil {
		prof = presetProf.Profile
		savedStylePrompt = strings.TrimSpace(prof.GeminiStyleHint)
		if chosenRate == "" {
			chosenRate = prof.EdgeRate
		}
		if chosenPitch == "" {
			chosenPitch = prof.EdgePitch
		}
	} else if pid != "" && a.configStore != nil {
		if saved, found, err := a.configStore.getPersonaVoiceSetting(pid); err == nil && found {
			savedCopy := saved
			savedRecord = &savedCopy
			if reqEngine == "" && saved.Engine != "" {
				reqEngine = saved.Engine
			}
			if chosenVoice == "" {
				switch reqEngine {
				case "gemini":
					chosenVoice = firstNonEmpty(strings.TrimSpace(saved.GeminiVoice), strings.TrimSpace(saved.VoiceID))
				case "fish":
					chosenVoice = firstNonEmpty(strings.TrimSpace(saved.FishVoice), strings.TrimSpace(saved.VoiceID))
				case "grok", "auto":
					chosenVoice = firstNonEmpty(strings.TrimSpace(saved.GrokVoice), strings.TrimSpace(saved.VoiceID))
				default:
					chosenVoice = saved.VoiceID
				}
			}
			if chosenRate == "" {
				chosenRate = saved.Rate
			}
			if chosenPitch == "" {
				chosenPitch = saved.Pitch
			}
			savedStylePrompt = strings.TrimSpace(saved.StylePrompt)
		}
	}
	if sp := strings.TrimSpace(payload.StylePrompt); sp != "" {
		savedStylePrompt = sp
	}

	if reqEngine == "browser" {
		mgmtWriteData(w, http.StatusOK, map[string]any{
			"ok":       false,
			"fallback": "browser_speech",
			"message":  "已使用系统本地语音朗读",
		})
		return nil
	}

	var policy grokTTSPolicy
	policy, _ = a.loadVoicePolicy(r.Context())
	globalEngine := strings.ToLower(strings.TrimSpace(policy.Engine))
	geminiCandidates := a.resolveGeminiTTSCandidates(policy)
	hasGemini := len(geminiCandidates) > 0
	fishBaseProbe, fishKeyProbe := a.resolveFishTTSCredential(policy)
	hasFish := fishKeyProbe != ""
	if strings.TrimSpace(payload.Engine) == "" {
		switch reqEngine {
		case "edge":
			if chosenVoice == "" || strings.EqualFold(chosenVoice, prof.EdgeVoice) || strings.HasPrefix(chosenVoice, "en-US-") {
				if (globalEngine == "" || globalEngine == "auto" || globalEngine == "fish") && hasFish {
					reqEngine = "fish"
					chosenVoice = prof.FishVoice
				} else if globalEngine == "gemini" && hasGemini {
					reqEngine = "gemini"
					chosenVoice = prof.GeminiVoice
				}
			}
		case "gemini":
			if (chosenVoice == "" || strings.EqualFold(chosenVoice, prof.GeminiVoice)) && (globalEngine == "" || globalEngine == "auto" || globalEngine == "fish") && hasFish {
				reqEngine = "fish"
				chosenVoice = prof.FishVoice
			}
		case "", "auto":
			if globalEngine != "" && globalEngine != "auto" {
				reqEngine = globalEngine
			}
		}
	}

	tryEdgeTTS := func() (bool, error) {
		edgeVoice := chosenVoice
		if !voice.IsValidEdgeVoice(edgeVoice) {
			edgeVoice = prof.EdgeVoice
		}
		rate := chosenRate
		if rate == "" || rate == "+0%" {
			rate = prof.EdgeRate
		}
		pitch := chosenPitch
		if pitch == "" || pitch == "+0Hz" {
			pitch = prof.EdgePitch
		}
		hashHex := ttsContentHashHex("edge", edgeVoice, rate, pitch, text)
		fileName, mimeType, edgeErr := a.lookupOrSynthesizeCachedTTS("cvoice", hashHex, []string{".mp3", ".wav", ".ogg"}, func() ([]byte, string, error) {
			subCtx, cancel := withSubBudget(8 * time.Second)
			defer cancel()
			sum := sha256.Sum256([]byte("edge:" + edgeVoice + ":" + text))
			edgeCfg := voice.EdgeTTSConfig{
				EndpointURL: nisooEnv("EDGE_TTS_WSS_URL"),
				HTTPProxy:   strings.TrimSpace(a.effectiveEdgeTTSProxy()),
				GECVersion:  nisooEnv("EDGE_TTS_GEC_VERSION"),
				Voice:       edgeVoice,
				Rate:        rate,
				Pitch:       pitch,
				RequestID:   hex.EncodeToString(sum[:16]),
			}
			audioData, mt, err := voice.SynthesizeEdge(subCtx, edgeCfg, text)
			if err != nil && voice.IsEdgeUnsupportedVoiceError(err) && !strings.EqualFold(edgeVoice, voice.FallbackEdgeVoice) {
				fallbackSum := sha256.Sum256([]byte("edge:" + voice.FallbackEdgeVoice + ":" + text))
				edgeVoice = voice.FallbackEdgeVoice
				edgeCfg.Voice = edgeVoice
				edgeCfg.RequestID = hex.EncodeToString(fallbackSum[:16])
				audioData, mt, err = voice.SynthesizeEdge(subCtx, edgeCfg, text)
			}
			return audioData, mt, err
		})
		if edgeErr != nil {
			return false, edgeErr
		}
		return true, writeTTSFileResponse("edge", mimeType, edgeVoice, fileName)
	}

	tryFishTTS := func() (bool, error) {
		if fishKeyProbe == "" {
			return false, errors.New("未配置 ERDAI_FISH_API_KEY")
		}
		fishVoice := chosenVoice
		if !voice.IsValidFishVoice(fishVoice) && savedRecord != nil && voice.IsValidFishVoice(savedRecord.FishVoice) {
			fishVoice = strings.TrimSpace(savedRecord.FishVoice)
		}
		if !voice.IsValidFishVoice(fishVoice) {
			fishVoice = prof.FishVoice
		}
		fishModel := strings.TrimSpace(payload.Model)
		if fishModel == "" {
			fishModel = strings.TrimSpace(policy.Model)
		}
		if !isValidExplicitFishModel(fishModel) {
			fishModel = voice.PreferredFishTTSProModel
		}
		fishLang := strings.TrimSpace(payload.Language)
		if fishLang == "" {
			fishLang = strings.TrimSpace(policy.Language)
		}
		if fishLang == "" {
			fishLang = defaultTTSLanguage
		}
		spokenFish := truncateTTSText(convertVocalCuesForFishModel(rawText, fishModel), 1500)
		if spokenFish == "" {
			spokenFish = text
		}
		chunkLen, temp, topP, repPenalty, speed, vol := resolveFishAcousticParams(pid, prof, rawText)
		hashHex := ttsContentHashHex("fish", fishBaseProbe, fishModel, fishVoice, fishLang, spokenFish)
		fileName, mimeType, fishErr := a.lookupOrSynthesizeCachedTTS("cvoice", hashHex, []string{".mp3", ".wav", ".ogg"}, func() ([]byte, string, error) {
			subCtx, cancel := withSubBudget(12 * time.Second)
			defer cancel()
			return voice.SynthesizeFish(subCtx, a.client, voice.FishTTSConfig{
				APIBase:                   fishBaseProbe,
				APIKey:                    fishKeyProbe,
				Model:                     fishModel,
				ReferenceID:               fishVoice,
				Language:                  fishLang,
				Format:                    "mp3",
				Latency:                   "normal",
				ChunkLength:               chunkLen,
				Temperature:               temp,
				TopP:                      topP,
				RepetitionPenalty:         repPenalty,
				MaxNewTokens:              1024,
				ProsodySpeed:              speed,
				ProsodyVolume:             vol,
				SampleRate:                44100,
				PreferProWithFreeFallback: strings.EqualFold(fishModel, voice.PreferredFishTTSProModel),
				TimeoutSeconds:            policy.TimeoutSeconds,
			}, spokenFish)
		})
		if fishErr != nil {
			return false, fishErr
		}
		return true, writeTTSFileResponse("fish", mimeType, fishVoice, fileName)
	}

	tryGeminiTTS := func() (bool, error) {
		if len(geminiCandidates) == 0 {
			return false, errors.New("未配置 ERDAI_GEMINI_API_KEY")
		}
		gemVoice := chosenVoice
		if !voice.IsValidGeminiVoice(gemVoice) && savedRecord != nil && voice.IsValidGeminiVoice(savedRecord.GeminiVoice) {
			gemVoice = strings.TrimSpace(savedRecord.GeminiVoice)
		}
		if !voice.IsValidGeminiVoice(gemVoice) {
			gemVoice = prof.GeminiVoice
		}
		gemModel := strings.TrimSpace(payload.Model)
		if gemModel == "" {
			gemModel = strings.TrimSpace(policy.Model)
		}
		styleHint := savedStylePrompt
		if styleHint == "" {
			styleHint = prof.GeminiStyleHint
		}
		spokenText := truncateTTSText(convertVocalCuesForGeminiTTS(humanizeTextWithVocalCuesForTTS(rawText, 1500)), 1500)
		if spokenText == "" {
			spokenText = text
		}
		tunedStyle := buildGeminiDynamicStyleHint(styleHint, rawText, spokenText)
		hashHex := ttsContentHashHex("gemini", gemModel, gemVoice, tunedStyle, spokenText)
		fileName, mimeType, gemErr := a.lookupOrSynthesizeCachedTTS("cvoice", hashHex, []string{".wav", ".mp3", ".ogg"}, func() ([]byte, string, error) {
			subCtx, cancel := withSubBudget(12 * time.Second)
			defer cancel()
			seed := pid + ":" + gemVoice + ":" + spokenText
			return a.synthesizeGeminiWithCandidates(subCtx, policy, geminiCandidates, seed, gemModel, gemVoice, tunedStyle, spokenText)
		})
		if gemErr != nil {
			return false, gemErr
		}
		return true, writeTTSFileResponse("gemini", mimeType, gemVoice, fileName)
	}

	tryGrokTTS := func() (bool, error) {
		grokKey := a.grokCredential(policy.CredentialRef)
		grokBase := strings.TrimSpace(policy.APIBase)
		if grokBase == "" || grokKey == "" {
			return false, errors.New("未配置 Grok TTS 凭证")
		}
		grokVoice := chosenVoice
		if !voice.IsValidGrokVoice(grokVoice) && savedRecord != nil && voice.IsValidGrokVoice(savedRecord.GrokVoice) {
			grokVoice = strings.TrimSpace(savedRecord.GrokVoice)
		}
		if !voice.IsValidGrokVoice(grokVoice) {
			grokVoice = prof.GrokVoice
		}
		if grokVoice == "" {
			grokVoice = strings.TrimSpace(policy.VoiceID)
		}
		if grokVoice == "" {
			grokVoice = defaultTTSVoiceID
		}
		lang := strings.TrimSpace(payload.Language)
		if lang == "" {
			lang = strings.TrimSpace(policy.Language)
		}
		if lang == "" {
			lang = defaultTTSLanguage
		}
		spokenText := voice.FormatGrokExpressiveText(pid, text)
		hashHex := ttsContentHashHex("grok", grokBase, grokVoice, lang, spokenText)
		fileName, mimeType, grokErr := a.lookupOrSynthesizeCachedTTS("cvoice", hashHex, []string{".mp3", ".wav", ".ogg"}, func() ([]byte, string, error) {
			subCtx, cancel := withSubBudget(10 * time.Second)
			defer cancel()
			sum := sha256.Sum256([]byte("grok:" + grokVoice + ":" + spokenText))
			return voice.Synthesize(subCtx, a.client, voice.TTSConfig{
				Engine:         "grok",
				APIBase:        grokBase,
				APIKey:         grokKey,
				Voice:          grokVoice,
				Language:       lang,
				TimeoutSeconds: policy.TimeoutSeconds,
				RequestID:      "erdai-cvoice-" + hex.EncodeToString(sum[:8]),
			}, spokenText)
		})
		if grokErr != nil {
			return false, grokErr
		}
		return true, writeTTSFileResponse("grok", mimeType, grokVoice, fileName)
	}

	if reqEngine == "fish" {
		if ok, err := tryFishTTS(); ok {
			return err
		}
		if ok, err := tryGeminiTTS(); ok {
			return err
		}
		if ok, err := tryGrokTTS(); ok {
			return err
		}
		if ok, err := tryEdgeTTS(); ok {
			return err
		} else {
			mgmtWriteData(w, http.StatusOK, map[string]any{
				"ok":       false,
				"fallback": "browser_speech",
				"message":  "Fish Audio 与备选声线均暂不可用，已切换为系统本地语音朗读：" + err.Error(),
			})
			return nil
		}
	}

	if reqEngine == "gemini" {
		if ok, err := tryGeminiTTS(); ok {
			return err
		}
		if ok, err := tryFishTTS(); ok {
			return err
		}
		if ok, err := tryGrokTTS(); ok {
			return err
		}
		if ok, err := tryEdgeTTS(); ok {
			return err
		} else {
			mgmtWriteData(w, http.StatusOK, map[string]any{
				"ok":       false,
				"fallback": "browser_speech",
				"message":  "Google Gemini 与备选声线均暂不可用，已切换为系统本地语音朗读：" + err.Error(),
			})
			return nil
		}
	}

	if reqEngine == "grok" {
		if ok, err := tryGrokTTS(); ok {
			return err
		}
		if !isTestRun && !a.effectiveEdgeTTSDisabled() {
			if ok, err := tryEdgeTTS(); ok {
				return err
			}
		}
		mgmtWriteData(w, http.StatusOK, map[string]any{
			"ok":       false,
			"fallback": "browser_speech",
			"message":  "Grok 真人语音暂不可用，已切换为系统本地语音朗读",
		})
		return nil
	}

	if reqEngine == "edge" {
		if ok, err := tryEdgeTTS(); ok {
			return err
		} else {
			mgmtWriteData(w, http.StatusOK, map[string]any{
				"ok":       false,
				"fallback": "browser_speech",
				"message":  "免费 Edge-TTS 暂不可用，已切换为系统本地语音朗读：" + err.Error(),
			})
			return nil
		}
	}

	sidecarURL := nisooEnv("EMOTION_TTS_URL")
	trySidecarTTS := func() (bool, error) {
		if sidecarURL == "" {
			return false, errors.New("未配置 NISOO_EMOTION_TTS_URL")
		}
		hashHex := ttsContentHashHex("sidecar", sidecarURL, pid, chosenVoice, rawText)
		fileName, mimeType, sidecarErr := a.lookupOrSynthesizeCachedTTS("cvoice", hashHex, []string{".wav", ".mp3", ".ogg"}, func() ([]byte, string, error) {
			subCtx, cancel := withSubBudget(12 * time.Second)
			defer cancel()
			return voice.SynthesizeEmotionSidecar(
				subCtx,
				a.client,
				sidecarURL,
				nisooEnv("EMOTION_TTS_TOKEN"),
				chosenVoice,
				pid,
				rawText,
			)
		})
		if sidecarErr != nil {
			return false, sidecarErr
		}
		return true, writeTTSFileResponse("sidecar", mimeType, chosenVoice, fileName)
	}
	if reqEngine == "sidecar" || (sidecarURL != "" && (reqEngine == "" || reqEngine == "auto")) {
		if ok, err := trySidecarTTS(); ok {
			return err
		}
		if reqEngine == "sidecar" {
			if ok, err := tryEdgeTTS(); ok {
				return err
			}
			mgmtWriteData(w, http.StatusOK, map[string]any{
				"ok":       false,
				"fallback": "browser_speech",
				"message":  "情感语音边车不可用，已剥离情感标签并切换为系统本地语音",
			})
			return nil
		}
	}

	if reqEngine == "auto" {
		if ok, err := tryFishTTS(); ok {
			return err
		}
		if ok, err := tryGeminiTTS(); ok {
			return err
		}
		if ok, err := tryGrokTTS(); ok {
			return err
		}
	}

	engine, apiBase, apiKey, defVoice, defLang, timeoutSec := a.resolveCompanionVoiceTarget(r.Context(), reqEngine)
	if apiBase == "" || apiKey == "" {
		if reqEngine == "" {
			if ok, err := tryFishTTS(); ok {
				return err
			}
			if ok, err := tryGeminiTTS(); ok {
				return err
			}
			if ok, err := tryGrokTTS(); ok {
				return err
			}
		}
		// In live desktop/server runs without paid cloud voice keys, use free Edge-TTS
		// automatically unless explicitly disabled or running inside offline unit tests without mock WSS URL.
		edgeMockURL := nisooEnv("EDGE_TTS_WSS_URL")
		edgeAllowed := edgeMockURL != "" || (!isTestRun && !a.effectiveEdgeTTSDisabled())
		if edgeAllowed {
			if ok, err := tryEdgeTTS(); ok {
				return err
			}
		}
		mgmtWriteData(w, http.StatusOK, map[string]any{
			"ok":       false,
			"fallback": "browser_speech",
			"message":  "未配置云端语音接口，已切换为系统本地语音朗读",
		})
		return nil
	}

	if chosenVoice == "" {
		chosenVoice = defVoice
	}
	chosenLang := strings.TrimSpace(payload.Language)
	if chosenLang == "" {
		chosenLang = defLang
	}
	chosenModel := strings.TrimSpace(payload.Model)
	hashHex := ttsContentHashHex(engine, apiBase, chosenModel, chosenVoice, chosenLang, text)
	fileName, mimeType, err := a.lookupOrSynthesizeCachedTTS("cvoice", hashHex, []string{".mp3", ".wav", ".ogg"}, func() ([]byte, string, error) {
		subCtx, cancel := withSubBudget(12 * time.Second)
		defer cancel()
		sum := sha256.Sum256([]byte(engine + ":" + chosenVoice + ":" + text))
		return voice.Synthesize(subCtx, a.client, voice.TTSConfig{
			Engine:         engine,
			APIBase:        apiBase,
			APIKey:         apiKey,
			Model:          chosenModel,
			Voice:          chosenVoice,
			Format:         "mp3",
			Language:       chosenLang,
			TimeoutSeconds: timeoutSec,
			RequestID:      "erdai-tts-" + hex.EncodeToString(sum[:8]),
		}, text)
	})
	if err != nil {
		if !isTestRun && !a.effectiveEdgeTTSDisabled() {
			if ok, edgeWriteErr := tryEdgeTTS(); ok {
				return edgeWriteErr
			}
		}
		mgmtWriteData(w, http.StatusOK, map[string]any{
			"ok":       false,
			"fallback": "browser_speech",
			"message":  "云端语音合成不可用，已切换为系统本地语音朗读：" + err.Error(),
		})
		return nil
	}
	return writeTTSFileResponse(engine, mimeType, chosenVoice, fileName)
}

func (a *AgentRuntime) handleCompanionSTT(w http.ResponseWriter, r *http.Request) error {
	var audioBytes []byte
	var fileName, modelName, lang, persona, version string

	ctype := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	if strings.HasPrefix(ctype, "multipart/form-data") {
		r.Body = http.MaxBytesReader(w, r.Body, voice.MaxSTTBytes+2<<20)
		if err := r.ParseMultipartForm(8 << 20); err != nil {
			return coreInvalid("invalid audio upload: " + err.Error())
		}
		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
		}
		file, header, err := r.FormFile("file")
		if err != nil {
			return coreInvalid("audio file field is required")
		}
		defer file.Close()
		data, err := io.ReadAll(io.LimitReader(file, voice.MaxSTTBytes+1))
		if err != nil {
			return err
		}
		if len(data) > voice.MaxSTTBytes {
			return coreInvalid("audio file is too large")
		}
		audioBytes = data
		if header != nil {
			fileName = header.Filename
		}
		modelName = strings.TrimSpace(r.FormValue("model"))
		lang = strings.TrimSpace(r.FormValue("language"))
		persona = r.FormValue("personaId")
		version = r.FormValue("routeVersion")
	} else {
		var payload struct {
			PersonaID    string `json:"personaId"`
			RouteVersion string `json:"routeVersion"`
			AudioBase64  string `json:"audioBase64"`
			Filename     string `json:"filename"`
			Model        string `json:"model"`
			Language     string `json:"language"`
		}
		if _, err := decodeCoreObject(r, coreFieldSet("audioBase64", "filename", "model", "language", "personaId", "routeVersion"), "stt request", &payload); err != nil {
			return err
		}
		rawB64 := strings.TrimSpace(payload.AudioBase64)
		if idx := strings.Index(rawB64, "base64,"); idx >= 0 {
			rawB64 = rawB64[idx+len("base64,"):]
		}
		if base64.StdEncoding.DecodedLen(len(rawB64)) > voice.MaxSTTBytes {
			return coreInvalid("audio file is too large")
		}
		decoded, err := base64.StdEncoding.DecodeString(rawB64)
		if err != nil || len(decoded) == 0 || len(decoded) > voice.MaxSTTBytes {
			return coreInvalid("valid audioBase64 is required")
		}
		audioBytes = decoded
		fileName = payload.Filename
		modelName = payload.Model
		lang = payload.Language
		persona = payload.PersonaID
		version = payload.RouteVersion
	}

	persona = strings.TrimSpace(persona)
	if persona == "" && a.configStore != nil {
		runtime, err := a.configStore.runtimeConfig()
		if err != nil {
			return err
		}
		if runtime.ActivePersonaID != nil {
			persona = strings.TrimSpace(*runtime.ActivePersonaID)
		}
	}
	v, cfg, err := a.voiceRoute(r.Context(), "stt", persona)
	if err != nil {
		return err
	}
	if version != "" && version != v.Version {
		return routingConflict("转写设置已变化，录音未转发。")
	}
	if !v.Ready {
		return coreInvalid("转写已关闭或连接不可用，录音未转发。")
	}
	if v.Source == "legacy" {
		if modelName != "" {
			cfg.Model = modelName
		}
		if lang != "" {
			cfg.Language = lang
		}
	}
	text, err := voice.Transcribe(r.Context(), a.voiceRouteClient(), voice.STTConfig{APIBase: cfg.APIBase, APIKey: cfg.APIKey, Model: cfg.Model, Language: cfg.Language, TimeoutSeconds: cfg.TimeoutSeconds}, audioBytes, fileName)
	if err != nil {
		return coreInvalid("语音识别失败，请检查所选连接或使用文字输入。")
	}
	mgmtWriteData(w, 200, map[string]any{"text": text, "source": v.Source, "model": cfg.Model, "language": cfg.Language, "connection": v.Effective.Connection})
	return nil
}

func (a *AgentRuntime) handleCompanionAudioMedia(w http.ResponseWriter, r *http.Request, path string) error {
	name := strings.TrimPrefix(path, "/api/v1/companion/media/")
	if name == "" || !filepath.IsLocal(name) || strings.ContainsAny(name, `/\`) {
		return mgmtNotFound("media")
	}
	if strings.TrimSpace(a.mediaDir) == "" {
		return mgmtNotFound("media")
	}
	var mimeType string
	switch strings.ToLower(filepath.Ext(name)) {
	case ".mp3":
		mimeType = "audio/mpeg"
	case ".wav":
		mimeType = "audio/wav"
	case ".m4a":
		mimeType = "audio/mp4"
	case ".ogg":
		mimeType = "audio/ogg"
	case ".flac":
		mimeType = "audio/flac"
	case ".webm":
		if strings.HasPrefix(strings.ToLower(name), "voice") {
			mimeType = "audio/webm"
		} else {
			mimeType = "video/webm"
		}
	case ".mp4":
		mimeType = "video/mp4"
	case ".mov":
		mimeType = "video/quicktime"
	case ".png":
		mimeType = "image/png"
	case ".jpg", ".jpeg":
		mimeType = "image/jpeg"
	case ".webp":
		mimeType = "image/webp"
	case ".gif":
		mimeType = "image/gif"
	default:
		return mgmtNotFound("media")
	}
	openLocalMedia := func() (*os.Root, *os.File, error) {
		root, rErr := os.OpenRoot(a.mediaDir)
		if rErr != nil {
			return nil, nil, rErr
		}
		f, fErr := root.Open(name)
		if fErr != nil {
			_ = root.Close()
			return nil, nil, fErr
		}
		return root, f, nil
	}
	root, file, err := openLocalMedia()
	if err != nil && errors.Is(err, os.ErrNotExist) {
		if a.fetchMissingMediaFromPeers(r.Context(), r.URL.RequestURI(), filepath.Join(a.mediaDir, name), r.Header.Get(brainSyncPeerFetchHeader) == "1") {
			root, file, err = openLocalMedia()
		}
	}
	if err != nil {
		return mgmtNotFound("media")
	}
	defer root.Close()
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return mgmtNotFound("media")
	}
	w.Header().Set("Content-Type", mimeType)
	w.Header().Set("ETag", fmt.Sprintf("\"%x-%x\"", info.Size(), info.ModTime().UnixNano()))
	if strings.HasPrefix(name, "cvoice_") || strings.HasPrefix(name, "psong_silk_") {
		w.Header().Set("Cache-Control", "private, max-age=86400, immutable")
	} else {
		w.Header().Set("Cache-Control", "private, max-age=3600")
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, name, info.ModTime(), file)
	return nil
}
