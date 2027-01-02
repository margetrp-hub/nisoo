package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"strings"
	"time"
)

type partyTurnReply struct {
	PersonaID    string `json:"personaId"`
	PersonaName  string `json:"personaName"`
	Text         string `json:"text"`
	MoodLabel    string `json:"moodLabel,omitempty"`
	InnerThought string `json:"innerThought,omitempty"`
	VoiceID      string `json:"voiceId,omitempty"`
}

type builtinPartyProfile struct {
	ID      string
	Name    string
	Prompt  string
	VoiceID string
}

var builtinPartyProfiles = map[string]builtinPartyProfile{
	"party_rational": {
		ID:      "party_rational",
		Name:    "林墨 · 理性拆解官",
		Prompt:  "你是圆桌同伴「林墨」，性格冷静克制、条理分明，擅长迅速抓住问题本质、拆解利弊与可行步骤。",
		VoiceID: "zh-CN-YunxiNeural",
	},
	"party_spark": {
		ID:      "party_spark",
		Name:    "小葵 · 灵感气氛组",
		Prompt:  "你是圆桌同伴「小葵」，性格元气温暖、富有共情力和脑洞，善于发散创意、鼓励人心与活跃气氛。",
		VoiceID: "zh-CN-XiaoxiaoNeural",
	},
}

func (a *AgentRuntime) resolvePartyPersonaMeta(personaID string) (id string, name string, customPrompt string, voiceID string, existsInDB bool) {
	id = strings.TrimSpace(personaID)
	if id == "" {
		id = "doubao"
	}
	voiceID = "zh-CN-XiaoyiNeural"
	if a != nil && a.configStore != nil && a.configStore.db != nil {
		var dbName, dbDesc, dbPersonality string
		if err := a.configStore.db.QueryRow(
			`SELECT name, description, personality FROM personas WHERE id = ? LIMIT 1`,
			id,
		).Scan(&dbName, &dbDesc, &dbPersonality); err == nil {
			existsInDB = true
			name = strings.TrimSpace(dbName)
			if name == "" {
				name = id
			}
			var parts []string
			if strings.TrimSpace(dbPersonality) != "" {
				parts = append(parts, strings.TrimSpace(dbPersonality))
			}
			if strings.TrimSpace(dbDesc) != "" {
				parts = append(parts, strings.TrimSpace(dbDesc))
			}
			customPrompt = truncateRunes(strings.Join(parts, "；"), 180)
		}
		if vCfg, ok, err := a.configStore.getPersonaVoiceSetting(id); err == nil && ok && strings.TrimSpace(vCfg.VoiceID) != "" {
			voiceID = strings.TrimSpace(vCfg.VoiceID)
		}
	}
	if !existsInDB {
		if b, ok := builtinPartyProfiles[id]; ok {
			name = b.Name
			customPrompt = b.Prompt
			voiceID = b.VoiceID
			return id, name, customPrompt, voiceID, false
		}
		if id == "nisoo" || id == "erdai" {
			name = "Nisoo"
		} else {
			name = id
		}
	}
	return id, name, customPrompt, voiceID, existsInDB
}

func normalizePartyPersonaOrder(ids []string, userText string, lookupName func(id string) string) []string {
	var unique []string
	seen := map[string]struct{}{}
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		unique = append(unique, id)
		if len(unique) >= 4 {
			break
		}
	}
	if len(unique) <= 1 || strings.TrimSpace(userText) == "" {
		return unique
	}
	lowerUser := strings.ToLower(userText)
	mentionedIdx := -1
	for i, id := range unique {
		name := strings.TrimSpace(lookupName(id))
		shortName := strings.TrimSpace(strings.Split(name, "·")[0])
		if strings.Contains(lowerUser, "@"+strings.ToLower(id)) ||
			(name != "" && strings.Contains(lowerUser, "@"+strings.ToLower(name))) ||
			(shortName != "" && strings.Contains(lowerUser, "@"+strings.ToLower(shortName))) {
			mentionedIdx = i
			break
		}
	}
	if mentionedIdx > 0 {
		target := unique[mentionedIdx]
		reordered := make([]string, 0, len(unique))
		reordered = append(reordered, target)
		for i, id := range unique {
			if i != mentionedIdx {
				reordered = append(reordered, id)
			}
		}
		return reordered
	}
	return unique
}

func (a *AgentRuntime) executePartyChatRound(
	ctx context.Context,
	partyIDs []string,
	primaryPersonaID string,
	sessionID string,
	messages []openAIChatMsgInput,
	latestUserText string,
	sink *streamEventSink,
	onTurnDone func(turn partyTurnReply),
) ([]partyTurnReply, string, error) {
	if a == nil || a.configStore == nil {
		return nil, "", errors.New("runtime configuration is unavailable")
	}
	ordered := normalizePartyPersonaOrder(partyIDs, latestUserText, func(id string) string {
		_, name, _, _, _ := a.resolvePartyPersonaMeta(id)
		return name
	})
	if len(ordered) == 0 {
		return nil, "", errors.New("party personas are required")
	}

	var turns []partyTurnReply
	var priorLines []string
	var combinedSections []string

	for idx, pid := range ordered {
		resolvedID, displayName, profileHint, voiceID, existsInDB := a.resolvePartyPersonaMeta(pid)
		if sink != nil && sink.OnStatus != nil {
			sink.OnStatus("正在邀请「" + displayName + "」接力发言…")
		}

		// Clone messages and append round-table stage instruction for this speaker.
		turnMsgs := make([]openAIChatMsgInput, len(messages))
		copy(turnMsgs, messages)
		var stageNote strings.Builder
		stageNote.WriteString("\n\n[多角色圆桌群聊指令：你当前扮演「")
		stageNote.WriteString(displayName)
		stageNote.WriteString("」。")
		if profileHint != "" {
			stageNote.WriteString("角色特点：")
			stageNote.WriteString(profileHint)
			stageNote.WriteString("。")
		}
		if len(priorLines) > 0 {
			stageNote.WriteString("前面同桌伙伴刚说过：\n")
			stageNote.WriteString(strings.Join(priorLines, "\n"))
			stageNote.WriteString("\n请结合用户问题并顺手回应或补充伙伴的观点，")
		} else {
			stageNote.WriteString("请作为第 1 位发言者切入话题，")
		}
		stageNote.WriteString("控制在 2～4 句自然口语，直接输出你的发言正文，不要带「")
		stageNote.WriteString(displayName)
		stageNote.WriteString("：」前缀，也不要代替其他角色说话。]")

		for i := len(turnMsgs) - 1; i >= 0; i-- {
			if !strings.EqualFold(strings.TrimSpace(turnMsgs[i].Role), "user") {
				continue
			}
			txt, imgs := extractOpenAIMessageContent(turnMsgs[i].Content)
			if len(imgs) == 0 {
				rawStr, _ := json.Marshal(strings.TrimSpace(txt) + stageNote.String())
				turnMsgs[i].Content = rawStr
			} else {
				parts := make([]any, 0, len(imgs)+1)
				parts = append(parts, map[string]any{"type": "text", "text": strings.TrimSpace(txt) + stageNote.String()})
				for _, img := range imgs {
					parts = append(parts, map[string]any{"type": "image_url", "image_url": map[string]any{"url": img}})
				}
				rawParts, _ := json.Marshal(parts)
				turnMsgs[i].Content = rawParts
			}
			break
		}

		execModel := "nisoo"
		if existsInDB {
			execModel = "nisoo/" + resolvedID
		} else if strings.TrimSpace(primaryPersonaID) != "" {
			execModel = "nisoo/" + strings.TrimSpace(primaryPersonaID)
		}

		// Suppress inner token delta streaming so we emit clean turn-separated Markdown sections.
		innerCtx := withStreamEventSink(ctx, nil)
		reply, _, err := a.executeMobileAssistantMessages(innerCtx, execModel, sessionID+":party:"+resolvedID, turnMsgs)
		if err != nil {
			if idx == 0 {
				return nil, "", err
			}
			// Non-first turn failure falls back gracefully so user still receives earlier turns,
			// while recording an explicit log and SSE notice (TECH-DEBT M8).
			log.Printf("[nisoo:party] session=%s member=%s (%s) failed: %v", sessionID, resolvedID, displayName, err)
			if sink := streamEventSinkFromContext(ctx); sink != nil && sink.OnStatus != nil {
				sink.OnStatus(displayName + " 暂时离线未回应，已继续下一位")
			}
			continue
		}
		cleanText, extractedThought := extractCompanionInnerThought(strings.TrimSpace(reply.Text))
		cleanText, _, tagLabel := extractCompanionMoodTag(cleanText)
		if cleanText == "" {
			continue
		}
		_, moodLabel := a.currentCompanionMood(ctx, resolvedID, sessionID)
		if tagLabel != "" {
			moodLabel = tagLabel
		}
		turn := partyTurnReply{
			PersonaID:    resolvedID,
			PersonaName:  displayName,
			Text:         cleanText,
			MoodLabel:    moodLabel,
			InnerThought: extractedThought,
			VoiceID:      voiceID,
		}
		turns = append(turns, turn)
		priorLines = append(priorLines, "- "+displayName+"："+truncateRunes(collapseInlineSpace(cleanText), 180))
		section := "**" + displayName + "**：" + cleanText
		combinedSections = append(combinedSections, section)

		if onTurnDone != nil {
			onTurnDone(turn)
		}
		if sink != nil && sink.OnDelta != nil {
			prefix := ""
			if len(combinedSections) > 1 {
				prefix = "\n\n"
			}
			sink.OnDelta(prefix + section)
		}
		select {
		case <-ctx.Done():
			return turns, strings.Join(combinedSections, "\n\n"), ctx.Err()
		case <-time.After(15 * time.Millisecond):
		}
	}

	if len(turns) == 0 {
		return nil, "", errors.New("all party persona turns failed")
	}
	return turns, strings.Join(combinedSections, "\n\n"), nil
}
