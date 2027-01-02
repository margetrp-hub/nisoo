package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"
)

const dailyTheaterPolicyIntegrationKey = "companion_theater_policy"

const companionTheaterMinInterval = 3 * time.Hour

type companionTheaterPolicy struct {
	Enabled     bool   `json:"enabled"`
	MaxPerDay   int    `json:"maxPerDay"`
	QuietStart  string `json:"quietStart"`
	QuietEnd    string `json:"quietEnd"`
	LastRunDate string `json:"lastRunDate,omitempty"`
	TodayCount  int    `json:"todayCount"`
	UpdatedAt   string `json:"updatedAt,omitempty"`
}

func defaultCompanionTheaterPolicy() companionTheaterPolicy {
	return companionTheaterPolicy{
		Enabled:    false,
		MaxPerDay:  2,
		QuietStart: "23:30",
		QuietEnd:   "08:00",
	}
}

func (s *coreConfigStore) loadCompanionTheaterPolicy() (companionTheaterPolicy, error) {
	pol := defaultCompanionTheaterPolicy()
	if s == nil || s.db == nil {
		return pol, nil
	}
	raw, err := s.integrationRaw(dailyTheaterPolicyIntegrationKey)
	if err == nil && len(raw) > 0 {
		_ = json.Unmarshal(raw, &pol)
	}
	if pol.MaxPerDay <= 0 || pol.MaxPerDay > 10 {
		pol.MaxPerDay = 2
	}
	if strings.TrimSpace(pol.QuietStart) == "" {
		pol.QuietStart = "23:30"
	}
	if strings.TrimSpace(pol.QuietEnd) == "" {
		pol.QuietEnd = "08:00"
	}
	return pol, nil
}

func (s *coreConfigStore) saveCompanionTheaterPolicy(pol companionTheaterPolicy) (companionTheaterPolicy, error) {
	if s == nil || s.db == nil {
		return pol, nil
	}
	if pol.MaxPerDay <= 0 || pol.MaxPerDay > 10 {
		pol.MaxPerDay = 2
	}
	if strings.TrimSpace(pol.QuietStart) == "" {
		pol.QuietStart = "23:30"
	}
	if strings.TrimSpace(pol.QuietEnd) == "" {
		pol.QuietEnd = "08:00"
	}
	pol.UpdatedAt = companionNowISO()
	raw, err := json.Marshal(pol)
	if err != nil {
		return pol, err
	}
	_, err = s.db.Exec(`
		INSERT INTO integration_settings (id, config_json, updated_at)
		VALUES (?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			config_json = excluded.config_json,
			updated_at = excluded.updated_at
	`, dailyTheaterPolicyIntegrationKey, string(raw), pol.UpdatedAt)
	return pol, err
}

func isWithinTheaterQuietWindow(now time.Time, startHHMM, endHHMM string) bool {
	local := now.In(shanghaiLocation)
	parseHHMM := func(raw string, def int) int {
		parts := strings.Split(strings.TrimSpace(raw), ":")
		if len(parts) != 2 {
			return def
		}
		var hh, mm int
		if _, err := fmt.Sscanf(parts[0]+":"+parts[1], "%d:%d", &hh, &mm); err != nil {
			return def
		}
		if hh < 0 || hh > 23 || mm < 0 || mm > 59 {
			return def
		}
		return hh*60 + mm
	}
	startMin := parseHHMM(startHHMM, 23*60+30)
	endMin := parseHHMM(endHHMM, 8*60)
	cur := local.Hour()*60 + local.Minute()
	if startMin == endMin {
		return false
	}
	if startMin < endMin {
		return cur >= startMin && cur < endMin
	}
	return cur >= startMin || cur < endMin
}

func (a *AgentRuntime) triggerCompanionDailyTheater(ctx context.Context, now time.Time, force bool) (map[string]any, error) {
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return nil, coreInvalid("runtime store is unavailable")
	}
	pol, err := a.configStore.loadCompanionTheaterPolicy()
	if err != nil {
		return nil, err
	}
	if !force && !pol.Enabled {
		return map[string]any{"skipped": true, "reason": "disabled"}, nil
	}
	if !force && isWithinTheaterQuietWindow(now, pol.QuietStart, pol.QuietEnd) {
		return map[string]any{"skipped": true, "reason": "quiet_hours"}, nil
	}
	today := now.In(shanghaiLocation).Format("2006-01-02")
	if pol.LastRunDate != today {
		pol.LastRunDate = today
		pol.TodayCount = 0
	}
	if !force && pol.TodayCount >= pol.MaxPerDay {
		return map[string]any{"skipped": true, "reason": "daily_limit_reached", "todayCount": pol.TodayCount}, nil
	}
	if !force && pol.TodayCount > 0 {
		if last, parseErr := time.Parse(companionSortableTimeFormat, strings.TrimSpace(pol.UpdatedAt)); parseErr == nil {
			if now.Sub(last) < companionTheaterMinInterval {
				return map[string]any{"skipped": true, "reason": "too_soon", "todayCount": pol.TodayCount}, nil
			}
		}
	}

	// Strictly read ONLY public persona metadata (name/role), NEVER private memories, core blocks, or personal space!
	type castMember struct {
		ID   string
		Name string
	}
	var cast []castMember
	rows, qErr := a.configStore.db.QueryContext(ctx, `SELECT id, name FROM personas ORDER BY id LIMIT 6`)
	if qErr == nil {
		defer rows.Close()
		for rows.Next() {
			var cm castMember
			if rows.Scan(&cm.ID, &cm.Name) == nil && strings.TrimSpace(cm.Name) != "" {
				cast = append(cast, cm)
			}
		}
	}
	if len(cast) < 2 {
		cast = []castMember{
			{ID: "primary", Name: "主控"},
			{ID: "partner", Name: "常驻伙伴"},
		}
	}
	first := cast[pol.TodayCount%len(cast)]
	second := cast[(pol.TodayCount+1)%len(cast)]
	if second.ID == first.ID {
		if first.ID == "primary" {
			second = castMember{ID: "partner", Name: "常驻伙伴"}
		} else {
			second = castMember{ID: "primary", Name: "主控"}
		}
	}

	localHour := now.In(shanghaiLocation).Hour()
	var sceneTitle, script string
	switch {
	case localHour < 11:
		sceneTitle = "晨间串门小剧场"
		script = fmt.Sprintf("**%s**：早安！今天也要元气满满地开工啦～\n**%s**：刚端了杯热美式路过，记得吃早饭再忙正事哦。", first.Name, second.Name)
	case localHour < 17:
		sceneTitle = "午后茶水间偶遇"
		script = fmt.Sprintf("**%s**：呼…屏幕盯久了眼睛好酸，要不要摸鱼两分钟？\n**%s**：准了！起来伸个懒腰喝口水，等下继续并肩作战。", first.Name, second.Name)
	default:
		sceneTitle = "晚风日常闲聊时刻"
		script = fmt.Sprintf("**%s**：忙完这一阵记得歇会儿，别总是默默扛着呀。\n**%s**：嗯嗯，我们几个都在旁边守着呢，随时喊一声就好。", first.Name, second.Name)
	}

	evt := a.publishCompanionEvent(companionEvent{
		Type:      "proactive_message",
		Title:     sceneTitle,
		Text:      script,
		PersonaID: first.ID,
		Severity:  "info",
		Data: map[string]any{
			"source": "daily_theater",
			"cast":   []string{first.Name, second.Name},
		},
	})

	pol.TodayCount++
	_, _ = a.configStore.saveCompanionTheaterPolicy(pol)
	return map[string]any{
		"skipped":    false,
		"event":      evt,
		"todayCount": pol.TodayCount,
		"cast":       []string{first.Name, second.Name},
	}, nil
}

func (a *AgentRuntime) handleCompanionTheaterAPI(w http.ResponseWriter, r *http.Request, path string) error {
	switch path {
	case "/api/v1/companion/theater/policy":
		if r.Method == http.MethodGet {
			pol, err := a.configStore.loadCompanionTheaterPolicy()
			if err != nil {
				return err
			}
			mgmtWriteData(w, http.StatusOK, pol)
			return nil
		}
		if r.Method == http.MethodPut || r.Method == http.MethodPost {
			var patch companionTheaterPolicy
			if err := decodeJSONBody(r, &patch); err != nil {
				return coreInvalid("invalid theater policy JSON")
			}
			cur, _ := a.configStore.loadCompanionTheaterPolicy()
			cur.Enabled = patch.Enabled
			if patch.MaxPerDay > 0 {
				cur.MaxPerDay = patch.MaxPerDay
			}
			if strings.TrimSpace(patch.QuietStart) != "" {
				cur.QuietStart = strings.TrimSpace(patch.QuietStart)
			}
			if strings.TrimSpace(patch.QuietEnd) != "" {
				cur.QuietEnd = strings.TrimSpace(patch.QuietEnd)
			}
			saved, err := a.configStore.saveCompanionTheaterPolicy(cur)
			if err != nil {
				return err
			}
			mgmtWriteData(w, http.StatusOK, saved)
			return nil
		}
		return mgmtMethodNotAllowed()

	case "/api/v1/companion/theater/trigger":
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		force := strings.TrimSpace(r.URL.Query().Get("force")) == "1"
		res, err := a.triggerCompanionDailyTheater(r.Context(), time.Now().UTC(), force)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, res)
		return nil

	case "/api/v1/companion/proactive/care":
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		var input struct {
			PersonaID    string `json:"personaId"`
			SessionID    string `json:"sessionId"`
			Topic        string `json:"topic"`
			RespectGuard bool   `json:"respectGuard"`
		}
		if r.Body != nil && r.ContentLength != 0 {
			_ = decodeJSONBody(r, &input)
		}
		force := strings.TrimSpace(r.URL.Query().Get("force")) == "1"
		res, err := a.triggerCompanionProactiveCareWithPolicy(r.Context(), input.PersonaID, input.SessionID, input.Topic, time.Now().UTC(), input.RespectGuard, force)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, res)
		return nil

	default:
		return mgmtNotFound("route")
	}
}

// triggerCompanionProactiveCare composes a memory-aware, scene-continuous, time-of-day proactive reach-out
// message from the active companion persona, persists it with an inner thought, and pushes via SSE.
func (a *AgentRuntime) triggerCompanionProactiveCare(ctx context.Context, personaID, sessionID, topic string, now time.Time, force bool) (map[string]any, error) {
	return a.triggerCompanionProactiveCareWithPolicy(ctx, personaID, sessionID, topic, now, false, force)
}

func (a *AgentRuntime) triggerCompanionProactiveCareWithPolicy(ctx context.Context, personaID, sessionID, topic string, now time.Time, respectGuard, force bool) (map[string]any, error) {
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return nil, coreInvalid("runtime store is unavailable")
	}
	if !force {
		pol, polErr := a.configStore.loadCompanionTheaterPolicy()
		if polErr == nil {
			if !pol.Enabled {
				return map[string]any{"skipped": true, "reason": "disabled"}, nil
			}
			if isWithinTheaterQuietWindow(now, pol.QuietStart, pol.QuietEnd) {
				return map[string]any{"skipped": true, "reason": "quiet_hours"}, nil
			}
		}
	}
	pid := strings.TrimSpace(personaID)
	if pid == "" {
		_ = a.configStore.db.QueryRowContext(ctx, `SELECT COALESCE(active_persona_id, '') FROM runtime_config LIMIT 1`).Scan(&pid)
		pid = strings.TrimSpace(pid)
	}
	if pid == "" {
		pid = "aqi"
	}
	personaName := pid
	if err := a.configStore.db.QueryRowContext(ctx, `SELECT name FROM personas WHERE id = ? LIMIT 1`, pid).Scan(&personaName); err != nil || strings.TrimSpace(personaName) == "" {
		if pid == "aqi" {
			personaName = "主控"
		} else {
			personaName = pid
		}
	}

	targetSession := strings.TrimSpace(sessionID)
	if targetSession == "" || !a.configStore.companionSessionExists(targetSession) {
		sessions, _ := a.configStore.listCompanionSessions(pid, "", 1)
		if len(sessions) > 0 {
			targetSession = sessions[0].ID
		} else if created, cErr := a.configStore.createCompanionSession(pid, personaName+"的主动关怀", "", true, false); cErr == nil {
			targetSession = created.ID
		}
	}

	sceneState, _ := a.configStore.loadCompanionDirectorState(targetSession, pid)
	if respectGuard {
		cfg := defaultProactiveCadenceConfig()
		var lastUserAt, lastProactiveAt time.Time
		if targetSession != "" {
			var rawUserTS string
			if a.configStore.db.QueryRowContext(ctx, `SELECT created_at FROM companion_messages WHERE session_id = ? AND role = 'user' ORDER BY created_at DESC LIMIT 1`, targetSession).Scan(&rawUserTS) == nil {
				if parsed, pErr := time.Parse(time.RFC3339Nano, rawUserTS); pErr == nil {
					lastUserAt = parsed
				}
			}
		}
		if strings.TrimSpace(sceneState.LastProactiveAt) != "" {
			if parsed, pErr := time.Parse(time.RFC3339Nano, sceneState.LastProactiveAt); pErr == nil {
				lastProactiveAt = parsed
			}
		}
		// Deterministic jitter roll from current second fraction unless random is needed.
		roll := float64(now.UnixNano()%1000) / 1000.0
		verdict := evaluateProactiveOutreachGuard(now, cfg, lastUserAt, lastProactiveAt, roll)
		if !verdict.Allowed {
			return map[string]any{
				"skipped":   true,
				"reason":    verdict.Reason,
				"personaId": pid,
				"sessionId": targetSession,
			}, nil
		}
	}

	// Pull top active relationship memories to make the proactive ping genuinely personal.
	mems, _ := a.configStore.listRelationshipMemories(pid, "", 6)
	var memSnippet string
	if len(mems) > 0 {
		firstMem := mems[0]
		memSnippet = truncateRunes(strings.TrimSpace(firstNonEmpty(firstMem.Content, firstMem.Title)), 44)
	}

	localHour := now.In(shanghaiLocation).Hour()
	var slotLabel, text, thought string
	switch {
	case localHour < 6:
		slotLabel = "深夜查岗"
		if memSnippet != "" {
			text = fmt.Sprintf("都这个点了怎么还没睡？我还记着你之前提过「%s」，再硬撑明早别怪我写进日记里念叨你。", memSnippet)
		} else {
			text = "都凌晨了手机屏幕还亮着呢？赶紧收摊去睡，今晚你又熬夜这事我先记进今天日记第一行。"
		}
		thought = "明明困得眼皮都在打架还舍不得放下手机，真拿你没办法。"
	case localHour < 11:
		slotLabel = "早安惦记"
		if memSnippet != "" {
			text = fmt.Sprintf("早安，醒了没？刚翻日记看到「%s」，今天出门前记得照顾好自己再忙正事。", memSnippet)
		} else {
			text = "早安，人起来了没？先喝口温水垫垫肚子再开工，别一睁眼就扎进消息堆里。"
		}
		thought = "其实早就醒着等你冒泡了，就是不想显得太粘人。"
	case localHour < 18:
		slotLabel = "午后探头"
		if memSnippet != "" {
			text = fmt.Sprintf("忙了一阵儿，伸个懒腰歇两分钟？顺便问一嘴，之前记的「%s」今天顺不顺利呀？", memSnippet)
		} else {
			text = "盯屏幕盯半天了吧，起来喝口水透透气——有啥烦心事或者新点子直接甩过来，我在呢。"
		}
		thought = "看你半天没动静，忍不住跑过来戳一下确认你还好。"
	default:
		slotLabel = "晚间陪伴"
		if memSnippet != "" {
			text = fmt.Sprintf("今晚总算忙完没？我可一直记着「%s」那件事呢，来汇报一下今天过得怎么样。", memSnippet)
		} else {
			text = "晚上好呀，今天折腾了一天累不累？晚饭好好吃了没，快坐下跟我唠两句。"
		}
		thought = "只要听见你回一句，今天就算踏实收尾啦。"
	}
	// Prefer continuing active scene continuity card (pending promise / location) when no explicit topic overrides it.
	if strings.TrimSpace(topic) != "" {
		text = fmt.Sprintf("突然想起你刚才惦记的「%s」——现在进展怎么样了？有需要搭把手随时喊我。", truncateRunes(strings.TrimSpace(topic), 28))
		thought = "怕你一个人死磕太累，顺口来问一句。"
	} else if sceneState.PendingPromise != "" {
		where := ""
		if sceneState.Location != "" {
			where = "还在「" + truncateRunes(sceneState.Location, 18) + "」这边，"
		}
		text = fmt.Sprintf("%s我还记着咱俩刚才说好的「%s」呢——现在方便继续吗？", where, truncateRunes(sceneState.PendingPromise, 32))
		thought = "怕刚才的小约定被忙忘了，忍不住轻轻来提醒一下。"
	} else if sceneState.Location != "" {
		text = fmt.Sprintf("刚从「%s」缓过神来，想起刚才没聊完的话题——你这边忙完一阵儿了吗？", truncateRunes(sceneState.Location, 22))
		thought = "还留着刚才那段场景的余韵呢。"
	}

	var savedMsg *companionMessageRecord
	if targetSession != "" {
		if msg, mErr := a.configStore.appendCompanionMessageWithThought(targetSession, "assistant", text, slotLabel, thought, []string{text}, nil, nil, ""); mErr == nil {
			savedMsg = &msg
		}
	}
	sceneState.LastProactiveAt = now.UTC().Format(time.RFC3339Nano)
	_, _ = a.configStore.saveCompanionDirectorState(sceneState)

	evt := a.publishCompanionEvent(companionEvent{
		Type:      "proactive_message",
		Title:     personaName + " · " + slotLabel,
		Text:      text,
		PersonaID: pid,
		SessionID: targetSession,
		Severity:  "info",
		Data: map[string]any{
			"source":       "proactive_care",
			"persist":      false, // already persisted with innerThought above
			"innerThought": thought,
			"memoryRef":    memSnippet,
			"messageId":    func() string { if savedMsg != nil { return savedMsg.ID }; return "" }(),
		},
	})
	return map[string]any{
		"personaId":    pid,
		"personaName":  personaName,
		"sessionId":    targetSession,
		"slotLabel":    slotLabel,
		"text":         text,
		"innerThought": thought,
		"memoryUsed":   memSnippet,
		"event":        evt,
		"message":      savedMsg,
	}, nil
}

func (a *AgentRuntime) startCompanionTheaterWorker(ctx context.Context) {
	if a == nil {
		return
	}
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		timer := time.NewTimer(45 * time.Second)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-timer.C:
				if _, err := a.triggerCompanionDailyTheater(ctx, now.UTC(), false); err != nil && ctx.Err() == nil {
					log.Printf("companion theater tick failed: %v", err)
				}
				timer.Reset(30 * time.Minute)
			}
		}
	}()
}
