package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

var (
	flywheelSecretRe     = regexp.MustCompile(`(?i)\b(?:sk-[A-Za-z0-9_-]{12,}|ghp_[A-Za-z0-9]{16,}|AIza[0-9A-Za-z_-]{20,}|Bearer\s+[A-Za-z0-9._-]{16,})\b`)
	flywheelEmailRe      = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
	flywheelIPv4Re       = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`)
	flywheelURLQueryRe   = regexp.MustCompile(`(https?://[^\s?]+)\?[^\s]+`)
	flywheelLongDigitsRe = regexp.MustCompile(`\b\d{8,18}\b`)
	flywheelMobileRe     = regexp.MustCompile(`\b1[3-9]\d{9}\b`)
)

// scrubPIIForTraining removes personal identifiers, credentials, query tokens,
// and long numeric IDs before exporting anonymized records for offline model
// distillation and evaluation.
func scrubPIIForTraining(raw string) (string, bool) {
	cleaned := strings.TrimSpace(stripMobileHistoryPrefix(raw))
	if cleaned == "" || containsSensitiveMemory(cleaned) {
		return "", false
	}
	if flywheelSecretRe.MatchString(cleaned) {
		return "", false
	}
	cleaned = flywheelURLQueryRe.ReplaceAllString(cleaned, "$1")
	cleaned = flywheelEmailRe.ReplaceAllString(cleaned, "[EMAIL]")
	cleaned = flywheelIPv4Re.ReplaceAllString(cleaned, "[IP]")
	cleaned = flywheelMobileRe.ReplaceAllString(cleaned, "[PHONE]")
	cleaned = flywheelLongDigitsRe.ReplaceAllString(cleaned, "[ID]")
	cleaned = strings.TrimSpace(cleaned)
	if utf8.RuneCountInString(cleaned) < 2 {
		return "", false
	}
	return truncateRunes(cleaned, 360), true
}

type flywheelTurnSample struct {
	PrevContext    string `json:"prevContext,omitempty"`
	UserText       string `json:"userText"`
	AssistantReply string `json:"assistantReply,omitempty"`
	PersonaID      string `json:"personaId,omitempty"`
	MultiTurn      bool   `json:"multiTurn"`
}

type flywheelDeliverySample struct {
	PersonaID              string  `json:"personaId,omitempty"`
	ReplyText              string  `json:"replyText"`
	HasImage               bool    `json:"hasImage"`
	HasAudio               bool    `json:"hasAudio"`
	HasSticker             bool    `json:"hasSticker"`
	RouteLabel             string  `json:"routeLabel,omitempty"`
	RouteConfidence        float64 `json:"routeConfidence,omitempty"`
	RouteEmotion           string  `json:"routeEmotion,omitempty"`
	RouteEmotionConfidence float64 `json:"routeEmotionConfidence,omitempty"`
	RouteSocial            string  `json:"routeSocial,omitempty"`
	RouteSocialConfidence  float64 `json:"routeSocialConfidence,omitempty"`
	GuardLabel             string  `json:"guardLabel,omitempty"`
	GuardConfidence        float64 `json:"guardConfidence,omitempty"`
	GuardTriggered         bool    `json:"guardTriggered,omitempty"`
}

type flywheelCatalogItem struct {
	Kind      string   `json:"kind"`
	ID        string   `json:"id"`
	PersonaID string   `json:"personaId,omitempty"`
	Title     string   `json:"title"`
	Scene     string   `json:"scene,omitempty"`
	Tags      []string `json:"tags,omitempty"`
	Triggers  []string `json:"triggers,omitempty"`
}

func (a *AgentRuntime) handleFlywheelTrainingExport(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodGet {
		return mgmtMethodNotAllowed()
	}
	if a == nil || a.db == nil || a.configStore == nil {
		return errors.New("runtime store is unavailable")
	}
	limit := 2000
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
		if parsed, err := strconv.Atoi(rawLimit); err == nil && parsed > 0 {
			limit = parsed
		}
	}
	if limit > 4000 {
		limit = 4000
	}

	// 1. Export anonymized multi-turn conversation pairs from encrypted conversation_events.
	type rawConvRow struct {
		convHash      string
		role          string
		textCipher    []byte
		personaCipher []byte
	}
	rdb := a.readOrPrimaryDB()
	var rawConvRows []rawConvRow
	if rows, err := rdb.QueryContext(r.Context(), `
		SELECT conversation_digest, role, text_cipher, persona_id_cipher
		FROM conversation_events
		ORDER BY occurred_at DESC
		LIMIT ?`, limit*2); err == nil {
		for rows.Next() {
			var convDigest, textCipher, personaCipher []byte
			var role string
			if rows.Scan(&convDigest, &role, &textCipher, &personaCipher) == nil {
				h := sha256.Sum256(convDigest)
				rawConvRows = append(rawConvRows, rawConvRow{
					convHash:      hex.EncodeToString(h[:8]),
					role:          strings.TrimSpace(role),
					textCipher:    append([]byte(nil), textCipher...),
					personaCipher: append([]byte(nil), personaCipher...),
				})
			}
		}
		_ = rows.Close()
	}

	// Reverse to chronological order per conversation and build anonymized (prev, user, reply) turns.
	type decEvent struct {
		role      string
		text      string
		personaID string
	}
	byConv := map[string][]decEvent{}
	convOrder := make([]string, 0, 64)
	for i := len(rawConvRows) - 1; i >= 0; i-- {
		row := rawConvRows[i]
		plain, err := a.decrypt(row.textCipher)
		if err != nil {
			continue
		}
		scrubbed, ok := scrubPIIForTraining(string(plain))
		if !ok {
			continue
		}
		pid := ""
		if len(row.personaCipher) > 0 {
			if pPlain, pErr := a.decrypt(row.personaCipher); pErr == nil {
				pid = strings.TrimSpace(string(pPlain))
			}
		}
		if _, exists := byConv[row.convHash]; !exists {
			convOrder = append(convOrder, row.convHash)
		}
		byConv[row.convHash] = append(byConv[row.convHash], decEvent{
			role:      row.role,
			text:      scrubbed,
			personaID: pid,
		})
	}

	turns := make([]flywheelTurnSample, 0, min(limit, len(rawConvRows)))
	seenTurns := map[string]struct{}{}
	for _, cid := range convOrder {
		events := byConv[cid]
		for idx, ev := range events {
			if len(turns) >= limit {
				break
			}
			if ev.role != "user" {
				continue
			}
			var prevParts []string
			if idx >= 2 {
				prevParts = append(prevParts, truncateRunes(events[idx-2].text, 64))
			}
			if idx >= 1 {
				prevParts = append(prevParts, truncateRunes(events[idx-1].text, 80))
			}
			prevCtx := strings.Join(prevParts, " / ")
			reply := ""
			pid := ev.personaID
			if idx+1 < len(events) && events[idx+1].role == "assistant" {
				reply = events[idx+1].text
				if pid == "" {
					pid = events[idx+1].personaID
				}
			}
			dedupKey := prevCtx + "\x00" + ev.text
			if _, dup := seenTurns[dedupKey]; dup {
				continue
			}
			seenTurns[dedupKey] = struct{}{}
			turns = append(turns, flywheelTurnSample{
				PrevContext:    prevCtx,
				UserText:       ev.text,
				AssistantReply: reply,
				PersonaID:      pid,
				MultiTurn:      prevCtx != "",
			})
		}
	}

	// 2. Export anonymized delivery & stage telemetry for human-guard-v2 and self-supervised route checks.
	type stageMeta struct {
		routeLabel             string
		routeConfidence        float64
		routeEmotion           string
		routeEmotionConfidence float64
		routeSocial            string
		routeSocialConfidence  float64
		guardLabel             string
		guardConfidence        float64
		guardTriggered         bool
	}
	stageByRun := map[string]*stageMeta{}
	if rows, err := rdb.QueryContext(r.Context(), `
		SELECT run_id, stage, details_json
		FROM run_stage_events
		WHERE stage IN ('patch_route', 'patch_guard')
		ORDER BY rowid DESC
		LIMIT ?`, limit*2); err == nil {
		for rows.Next() {
			var runID, stage, details string
			if rows.Scan(&runID, &stage, &details) != nil {
				continue
			}
			meta := stageByRun[runID]
			if meta == nil {
				meta = &stageMeta{}
				stageByRun[runID] = meta
			}
			var parsed map[string]any
			if json.Unmarshal([]byte(details), &parsed) != nil {
				continue
			}
			if stage == "patch_route" {
				if lbl, ok := parsed["label"].(string); ok {
					meta.routeLabel = lbl
				}
				if conf, ok := parsed["confidence"].(float64); ok {
					meta.routeConfidence = conf
				}
				if em, ok := parsed["emotion"].(string); ok {
					meta.routeEmotion = em
				}
				if ec, ok := parsed["emotionConfidence"].(float64); ok {
					meta.routeEmotionConfidence = ec
				}
				if soc, ok := parsed["social"].(string); ok {
					meta.routeSocial = soc
				}
				if sc, ok := parsed["socialConfidence"].(float64); ok {
					meta.routeSocialConfidence = sc
				}
			} else if stage == "patch_guard" {
				if lbl, ok := parsed["label"].(string); ok {
					meta.guardLabel = lbl
				}
				if conf, ok := parsed["confidence"].(float64); ok {
					meta.guardConfidence = conf
				}
				if trig, ok := parsed["triggered"].(bool); ok {
					meta.guardTriggered = trig
				}
			}
		}
		_ = rows.Close()
	}

	deliveries := make([]flywheelDeliverySample, 0, 256)
	if rows, err := rdb.QueryContext(r.Context(), `
		SELECT d.run_id, d.payload_json, COALESCE(r.persona_id, '')
		FROM agent_deliveries d
		LEFT JOIN agent_runs r ON r.id = d.run_id
		WHERE d.phase = 'terminal'
		ORDER BY d.rowid DESC
		LIMIT ?`, min(limit, 800)); err == nil {
		for rows.Next() {
			var runID, payloadJSON, pid string
			if rows.Scan(&runID, &payloadJSON, &pid) != nil {
				continue
			}
			var payload struct {
				Text        string            `json:"text"`
				Attachments []agentAttachment `json:"attachments"`
			}
			if json.Unmarshal([]byte(payloadJSON), &payload) != nil {
				continue
			}
			scrubbed, ok := scrubPIIForTraining(payload.Text)
			if !ok {
				continue
			}
			item := flywheelDeliverySample{
				PersonaID: strings.TrimSpace(pid),
				ReplyText: scrubbed,
			}
			for _, att := range payload.Attachments {
				k := strings.ToLower(strings.TrimSpace(att.Kind))
				if k == "image" {
					if att.IsSticker {
						item.HasSticker = true
					} else {
						item.HasImage = true
					}
				} else if k == "audio" {
					item.HasAudio = true
				}
			}
			if meta := stageByRun[runID]; meta != nil {
				item.RouteLabel = meta.routeLabel
				item.RouteConfidence = meta.routeConfidence
				item.RouteEmotion = meta.routeEmotion
				item.RouteEmotionConfidence = meta.routeEmotionConfidence
				item.RouteSocial = meta.routeSocial
				item.RouteSocialConfidence = meta.routeSocialConfidence
				item.GuardLabel = meta.guardLabel
				item.GuardConfidence = meta.guardConfidence
				item.GuardTriggered = meta.guardTriggered
			}
			deliveries = append(deliveries, item)
		}
		_ = rows.Close()
	}

	// 3. Export enabled catalog entries (skills, stickers, preset photos, preset videos) for bge-v4 retrieval distillation.
	catalog := make([]flywheelCatalogItem, 0, 128)
	if skills, err := a.configStore.allEnabledSkillSummaries("admin", ""); err == nil {
		for _, s := range skills {
			catalog = append(catalog, flywheelCatalogItem{
				Kind:     "skill",
				ID:       s.ID,
				Title:    strings.TrimSpace(s.Name + "：" + s.Description),
				Triggers: s.Triggers,
			})
		}
	}
	if rows, err := a.configStore.readOrPrimaryDB().QueryContext(r.Context(), `
		SELECT id, persona_id, label, emotion, tags_json FROM persona_stickers WHERE enabled = 1 ORDER BY id`); err == nil {
		for rows.Next() {
			var id, pid, label, emotion, tagsRaw string
			if rows.Scan(&id, &pid, &label, &emotion, &tagsRaw) == nil {
				catalog = append(catalog, flywheelCatalogItem{
					Kind:      "sticker",
					ID:        id,
					PersonaID: pid,
					Title:     label,
					Scene:     emotion,
					Tags:      decodeJSONStringList(tagsRaw),
				})
			}
		}
		_ = rows.Close()
	}
	if rows, err := a.configStore.readOrPrimaryDB().QueryContext(r.Context(), `
		SELECT id, persona_id, title, scene, tags_json, triggers_json FROM persona_preset_photos WHERE enabled = 1 ORDER BY id`); err == nil {
		for rows.Next() {
			var id, pid, title, scene, tagsRaw, trigRaw string
			if rows.Scan(&id, &pid, &title, &scene, &tagsRaw, &trigRaw) == nil {
				catalog = append(catalog, flywheelCatalogItem{
					Kind:      "preset_photo",
					ID:        id,
					PersonaID: pid,
					Title:     title,
					Scene:     scene,
					Tags:      decodeJSONStringList(tagsRaw),
					Triggers:  decodeJSONStringList(trigRaw),
				})
			}
		}
		_ = rows.Close()
	}
	if rows, err := a.configStore.readOrPrimaryDB().QueryContext(r.Context(), `
		SELECT id, persona_id, title, scene, tags_json, triggers_json FROM persona_preset_videos WHERE enabled = 1 ORDER BY id`); err == nil {
		for rows.Next() {
			var id, pid, title, scene, tagsRaw, trigRaw string
			if rows.Scan(&id, &pid, &title, &scene, &tagsRaw, &trigRaw) == nil {
				catalog = append(catalog, flywheelCatalogItem{
					Kind:      "preset_video",
					ID:        id,
					PersonaID: pid,
					Title:     title,
					Scene:     scene,
					Tags:      decodeJSONStringList(tagsRaw),
					Triggers:  decodeJSONStringList(trigRaw),
				})
			}
		}
		_ = rows.Close()
	}

	mgmtWriteData(w, http.StatusOK, map[string]any{
		"turnsCount":      len(turns),
		"deliveriesCount": len(deliveries),
		"catalogCount":    len(catalog),
		"turns":           turns,
		"deliveries":      deliveries,
		"catalog":         catalog,
	})
	return nil
}
