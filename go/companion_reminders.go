package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var shanghaiLocation = time.FixedZone("Asia/Shanghai", 8*3600)

var (
	reAfterMinutes = regexp.MustCompile(`(\d+)\s*(?:分钟|分|mins?|minutes?)\s*后?`)
	reAfterHours   = regexp.MustCompile(`(\d+)\s*(?:小时|钟头|hrs?|hours?)\s*后?`)
	reDailyTime    = regexp.MustCompile(`每天\s*(\d{1,2})\s*[:：点时]\s*(\d{1,2})?`)
	reClockTime    = regexp.MustCompile(`(今天|明天|今晚)?\s*(\d{1,2})\s*[:：点时]\s*(\d{1,2})?`)
)

type companionReminderRecord struct {
	ID           string `json:"id"`
	PersonaID    string `json:"personaId"`
	SessionID    string `json:"sessionId"`
	Title        string `json:"title"`
	Message      string `json:"message"`
	TriggerAt    string `json:"triggerAt"`
	RepeatRule   string `json:"repeatRule"`
	QuietRespect bool   `json:"quietRespect"`
	Status       string `json:"status"`
	LastFiredAt  string `json:"lastFiredAt,omitempty"`
	CreatedAt    string `json:"createdAt"`
	UpdatedAt    string `json:"updatedAt"`
}

func isQuietReminderWindow(t time.Time) bool {
	local := t.In(shanghaiLocation)
	mins := local.Hour()*60 + local.Minute()
	return mins >= 23*60+30 || mins < 7*60+30
}

func nextMorningAfterQuiet(t time.Time) time.Time {
	local := t.In(shanghaiLocation)
	mins := local.Hour()*60 + local.Minute()
	morning := time.Date(local.Year(), local.Month(), local.Day(), 7, 30, 0, 0, shanghaiLocation)
	if mins >= 23*60+30 {
		morning = morning.Add(24 * time.Hour)
	}
	return morning.UTC()
}

func parseNaturalReminder(expression string, now time.Time) (triggerAt time.Time, repeatRule string, ok bool) {
	expr := strings.TrimSpace(expression)
	if expr == "" {
		return time.Time{}, "", false
	}
	base := now.In(shanghaiLocation)
	if strings.Contains(expr, "半小时") {
		return now.Add(30 * time.Minute).UTC(), "", true
	}
	if m := reAfterMinutes.FindStringSubmatch(expr); len(m) == 2 {
		if mins, err := strconv.Atoi(m[1]); err == nil && mins > 0 && mins <= 7*24*60 {
			return now.Add(time.Duration(mins) * time.Minute).UTC(), "", true
		}
	}
	if m := reAfterHours.FindStringSubmatch(expr); len(m) == 2 {
		if hrs, err := strconv.Atoi(m[1]); err == nil && hrs > 0 && hrs <= 24*30 {
			return now.Add(time.Duration(hrs) * time.Hour).UTC(), "", true
		}
	}
	if m := reDailyTime.FindStringSubmatch(expr); len(m) >= 2 {
		hh, errH := strconv.Atoi(m[1])
		mm := 0
		if len(m) >= 3 && m[2] != "" {
			if parsedM, errM := strconv.Atoi(m[2]); errM == nil {
				mm = parsedM
			}
		}
		if errH == nil && hh >= 0 && hh <= 23 && mm >= 0 && mm <= 59 {
			target := time.Date(base.Year(), base.Month(), base.Day(), hh, mm, 0, 0, shanghaiLocation)
			if !target.After(base) {
				target = target.Add(24 * time.Hour)
			}
			return target.UTC(), "daily", true
		}
	}
	if m := reClockTime.FindStringSubmatch(expr); len(m) >= 3 {
		dayWord := m[1]
		hh, errH := strconv.Atoi(m[2])
		mm := 0
		if len(m) >= 4 && m[3] != "" {
			if parsedM, errM := strconv.Atoi(m[3]); errM == nil {
				mm = parsedM
			}
		}
		if errH == nil && hh >= 0 && hh <= 23 && mm >= 0 && mm <= 59 {
			if dayWord == "今晚" && hh < 12 {
				hh += 12
			}
			target := time.Date(base.Year(), base.Month(), base.Day(), hh, mm, 0, 0, shanghaiLocation)
			if dayWord == "明天" || (!target.After(base) && dayWord == "") {
				target = target.Add(24 * time.Hour)
			}
			return target.UTC(), "", true
		}
	}
	return time.Time{}, "", false
}

func (s *coreConfigStore) createCompanionReminder(rec companionReminderRecord) (companionReminderRecord, error) {
	if s == nil || s.db == nil {
		return companionReminderRecord{}, errors.New("configuration store is unavailable")
	}
	if err := ensureCompanionSchema(s.db); err != nil {
		return companionReminderRecord{}, err
	}
	rec.Message = strings.TrimSpace(rec.Message)
	if rec.Message == "" {
		return companionReminderRecord{}, coreInvalid("message is required")
	}
	rec.Title = strings.TrimSpace(rec.Title)
	if rec.Title == "" {
		rec.Title = "Nisoo 定时提醒"
	}
	rec.PersonaID = strings.TrimSpace(rec.PersonaID)
	rec.SessionID = strings.TrimSpace(rec.SessionID)
	rec.RepeatRule = strings.ToLower(strings.TrimSpace(rec.RepeatRule))
	switch rec.RepeatRule {
	case "", "daily", "weekly":
	default:
		return companionReminderRecord{}, coreInvalid("repeatRule must be empty, daily, or weekly")
	}
	parsedTrigger, err := time.Parse(time.RFC3339, strings.TrimSpace(rec.TriggerAt))
	if err != nil {
		parsedTrigger, err = time.Parse(time.RFC3339Nano, strings.TrimSpace(rec.TriggerAt))
	}
	if err != nil {
		return companionReminderRecord{}, coreInvalid("triggerAt must be valid RFC3339 time")
	}
	rec.TriggerAt = companionFormatSortableUTC(parsedTrigger)
	id, err := randomID("crem")
	if err != nil {
		return companionReminderRecord{}, err
	}
	rec.ID = id
	rec.Status = "pending"
	now := companionNowISO()
	rec.CreatedAt = now
	rec.UpdatedAt = now
	quietVal := 0
	if rec.QuietRespect {
		quietVal = 1
	}
	_, err = s.db.Exec(`
		INSERT INTO companion_reminders (
			id, persona_id, session_id, title, message, trigger_at, repeat_rule, quiet_respect, status, last_fired_at, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, '', ?, ?)
	`, rec.ID, rec.PersonaID, rec.SessionID, rec.Title, rec.Message, rec.TriggerAt, rec.RepeatRule, quietVal, rec.Status, rec.CreatedAt, rec.UpdatedAt)
	if err != nil {
		return companionReminderRecord{}, err
	}
	return rec, nil
}

func (s *coreConfigStore) listCompanionReminders(personaID, status string, limit int) ([]companionReminderRecord, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("configuration store is unavailable")
	}
	if err := ensureCompanionSchema(s.db); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	clauses := []string{"1=1"}
	args := []any{}
	if pid := strings.TrimSpace(personaID); pid != "" {
		clauses = append(clauses, "(persona_id = ? OR persona_id = '')")
		args = append(args, pid)
	}
	if st := strings.TrimSpace(status); st != "" {
		clauses = append(clauses, "status = ?")
		args = append(args, st)
	}
	args = append(args, limit)
	rows, err := s.db.Query(`
		SELECT id, persona_id, session_id, title, message, trigger_at, repeat_rule, quiet_respect, status, last_fired_at, created_at, updated_at
		FROM companion_reminders
		WHERE `+strings.Join(clauses, " AND ")+`
		ORDER BY CASE status WHEN 'pending' THEN 0 ELSE 1 END, trigger_at ASC
		LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]companionReminderRecord, 0)
	for rows.Next() {
		var r companionReminderRecord
		var quiet int
		if scanErr := rows.Scan(&r.ID, &r.PersonaID, &r.SessionID, &r.Title, &r.Message, &r.TriggerAt, &r.RepeatRule, &quiet, &r.Status, &r.LastFiredAt, &r.CreatedAt, &r.UpdatedAt); scanErr != nil {
			return nil, scanErr
		}
		r.QuietRespect = quiet == 1
		items = append(items, r)
	}
	return items, rows.Err()
}

func (s *coreConfigStore) getCompanionReminder(id string) (companionReminderRecord, error) {
	var r companionReminderRecord
	if s == nil || s.db == nil {
		return r, errors.New("configuration store is unavailable")
	}
	var quiet int
	err := s.db.QueryRow(`
		SELECT id, persona_id, session_id, title, message, trigger_at, repeat_rule, quiet_respect, status, last_fired_at, created_at, updated_at
		FROM companion_reminders WHERE id = ?`, strings.TrimSpace(id),
	).Scan(&r.ID, &r.PersonaID, &r.SessionID, &r.Title, &r.Message, &r.TriggerAt, &r.RepeatRule, &quiet, &r.Status, &r.LastFiredAt, &r.CreatedAt, &r.UpdatedAt)
	if err == sql.ErrNoRows {
		return r, coreNotFound("reminder not found")
	}
	r.QuietRespect = quiet == 1
	return r, err
}

func (s *coreConfigStore) deleteCompanionReminder(id string) error {
	if s == nil || s.db == nil {
		return errors.New("configuration store is unavailable")
	}
	res, err := s.db.Exec(`DELETE FROM companion_reminders WHERE id = ?`, strings.TrimSpace(id))
	if err != nil {
		return err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return coreNotFound("reminder not found")
	}
	return nil
}

func advanceRepeatTrigger(base, now time.Time, step time.Duration) time.Time {
	if step <= 0 {
		return now
	}
	if !base.After(now) {
		steps := int64(now.Sub(base)/step) + 1
		base = base.Add(time.Duration(steps) * step)
	}
	return base
}
func (s *coreConfigStore) updateCompanionReminderStatus(id, status string) (companionReminderRecord, error) {
	if s == nil || s.db == nil {
		return companionReminderRecord{}, errors.New("configuration store is unavailable")
	}
	if err := ensureCompanionSchema(s.db); err != nil {
		return companionReminderRecord{}, err
	}
	cleanStatus := strings.ToLower(strings.TrimSpace(status))
	switch cleanStatus {
	case "pending", "done", "paused":
	default:
		return companionReminderRecord{}, coreInvalid("status must be pending, done, or paused")
	}
	rec, err := s.getCompanionReminder(id)
	if err != nil {
		return companionReminderRecord{}, err
	}
	now := time.Now().UTC()
	nextTrigger := rec.TriggerAt
	if cleanStatus == "pending" && (rec.RepeatRule == "daily" || rec.RepeatRule == "weekly") {
		if parsed, parseErr := time.Parse(time.RFC3339Nano, rec.TriggerAt); parseErr == nil && !parsed.After(now) {
			step := 24 * time.Hour
			if rec.RepeatRule == "weekly" {
				step = 7 * 24 * time.Hour
			}
			parsed = advanceRepeatTrigger(parsed, now, step)
			nextTrigger = companionFormatSortableUTC(parsed)
		}
	}
	nowISO := companionFormatSortableUTC(now)
	_, err = s.db.Exec(`
		UPDATE companion_reminders
		SET status = ?, trigger_at = ?, updated_at = ?
		WHERE id = ?
	`, cleanStatus, nextTrigger, nowISO, rec.ID)
	if err != nil {
		return companionReminderRecord{}, err
	}
	return s.getCompanionReminder(rec.ID)
}

func (a *AgentRuntime) deliverReminder(rec companionReminderRecord, now time.Time) companionEvent {
	evt, _ := a.deliverReminderInternal(rec, now, false)
	return evt
}

func (a *AgentRuntime) deliverReminderInternal(rec companionReminderRecord, now time.Time, claimPending bool) (companionEvent, bool) {
	nowISO := companionFormatSortableUTC(now)
	nextStatus := "fired"
	nextTrigger := rec.TriggerAt
	switch rec.RepeatRule {
	case "daily":
		nextStatus = "pending"
		base, err := time.Parse(time.RFC3339Nano, rec.TriggerAt)
		if err != nil {
			base = now
		}
		base = advanceRepeatTrigger(base, now, 24*time.Hour)
		nextTrigger = companionFormatSortableUTC(base)
	case "weekly":
		nextStatus = "pending"
		base, err := time.Parse(time.RFC3339Nano, rec.TriggerAt)
		if err != nil {
			base = now
		}
		base = advanceRepeatTrigger(base, now, 7*24*time.Hour)
		nextTrigger = companionFormatSortableUTC(base)
	}
	if a.configStore != nil && a.configStore.db != nil {
		if claimPending {
			res, err := a.configStore.db.Exec(`
				UPDATE companion_reminders
				SET status = ?, trigger_at = ?, last_fired_at = ?, updated_at = ?
				WHERE id = ? AND status = 'pending' AND trigger_at = ?`, nextStatus, nextTrigger, nowISO, nowISO, rec.ID, rec.TriggerAt)
			if err != nil {
				return companionEvent{}, false
			}
			if affected, _ := res.RowsAffected(); affected == 0 {
				return companionEvent{}, false
			}
		} else {
			_, _ = a.configStore.db.Exec(`
				UPDATE companion_reminders
				SET status = ?, trigger_at = ?, last_fired_at = ?, updated_at = ?
				WHERE id = ?`, nextStatus, nextTrigger, nowISO, nowISO, rec.ID)
		}
	}
	evt := a.publishCompanionEvent(companionEvent{
		Type:      "reminder",
		Title:     rec.Title,
		Text:      rec.Message,
		PersonaID: rec.PersonaID,
		SessionID: rec.SessionID,
		Severity:  "info",
		Data: map[string]any{
			"reminderId": rec.ID,
			"repeatRule": rec.RepeatRule,
		},
	})
	if a.eventHub().SubscriberCount() == 0 {
		text := "🔔 " + rec.Title + "\n" + rec.Message
		go func(title, body, fullText, pid, sid string) {
			defer func() { _ = recover() }()
			sendCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = a.dispatchNotification(sendCtx, notifyMessage{
				Category:  "reminder",
				Severity:  "info",
				Title:     title,
				Body:      body,
				Text:      fullText,
				PersonaID: pid,
				SessionID: sid,
			})
		}(rec.Title, rec.Message, text, rec.PersonaID, rec.SessionID)
	}
	return evt, true
}

func (a *AgentRuntime) processDueCompanionReminders(ctx context.Context, now time.Time) int {
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return 0
	}
	if err := ensureCompanionSchema(a.configStore.db); err != nil {
		return 0
	}
	nowISO := companionFormatSortableUTC(now)
	rows, err := a.configStore.readOrPrimaryDB().QueryContext(ctx, `
		SELECT id, persona_id, session_id, title, message, trigger_at, repeat_rule, quiet_respect, status, last_fired_at, created_at, updated_at
		FROM companion_reminders
		WHERE status = 'pending' AND trigger_at <= ?
		ORDER BY trigger_at ASC
		LIMIT 20`, nowISO)
	if err != nil {
		return 0
	}
	var due []companionReminderRecord
	for rows.Next() {
		var r companionReminderRecord
		var quiet int
		if scanErr := rows.Scan(&r.ID, &r.PersonaID, &r.SessionID, &r.Title, &r.Message, &r.TriggerAt, &r.RepeatRule, &quiet, &r.Status, &r.LastFiredAt, &r.CreatedAt, &r.UpdatedAt); scanErr == nil {
			r.QuietRespect = quiet == 1
			due = append(due, r)
		}
	}
	_ = rows.Close()

	fired := 0
	for _, r := range due {
		if r.QuietRespect && isQuietReminderWindow(now) {
			deferred := companionFormatSortableUTC(nextMorningAfterQuiet(now))
			_, _ = a.configStore.db.ExecContext(ctx,
				`UPDATE companion_reminders SET trigger_at = ?, updated_at = ? WHERE id = ? AND status = 'pending' AND trigger_at = ?`,
				deferred, nowISO, r.ID, r.TriggerAt)
			continue
		}
		if _, ok := a.deliverReminderInternal(r, now, true); ok {
			fired++
		}
	}
	return fired
}

func (a *AgentRuntime) startCompanionReminderWorker(ctx context.Context) {
	if a == nil {
		return
	}
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				a.processDueCompanionReminders(ctx, now.UTC())
			}
		}
	}()
}

func (a *AgentRuntime) handleCompanionRemindersCollection(w http.ResponseWriter, r *http.Request) error {
	switch r.Method {
	case http.MethodGet:
		pid := strings.TrimSpace(r.URL.Query().Get("personaId"))
		status := strings.TrimSpace(r.URL.Query().Get("status"))
		items, err := a.configStore.listCompanionReminders(pid, status, 50)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, map[string]any{"items": items, "total": len(items)})
		return nil

	case http.MethodPost:
		var input struct {
			Title        string `json:"title"`
			Message      string `json:"message"`
			PersonaID    string `json:"personaId"`
			SessionID    string `json:"sessionId"`
			TriggerAt    string `json:"triggerAt"`
			DelayMinutes int    `json:"delayMinutes"`
			DailyTime    string `json:"dailyTime"`
			Expression   string `json:"expression"`
			RepeatRule   string `json:"repeatRule"`
			QuietRespect *bool  `json:"quietRespect"`
		}
		if err := decodeJSONBody(r, &input); err != nil {
			return coreInvalid("invalid reminder payload")
		}
		now := time.Now().UTC()
		triggerAt := strings.TrimSpace(input.TriggerAt)
		repeatRule := strings.TrimSpace(input.RepeatRule)
		if triggerAt == "" {
			switch {
			case input.DelayMinutes > 0:
				if input.DelayMinutes > 525600 {
					return coreInvalid("delayMinutes must be <= 525600")
				}
				triggerAt = companionFormatSortableUTC(now.Add(time.Duration(input.DelayMinutes) * time.Minute))
			case strings.TrimSpace(input.DailyTime) != "":
				parsed, rep, ok := parseNaturalReminder("每天 "+strings.TrimSpace(input.DailyTime), now)
				if !ok {
					return coreInvalid("dailyTime must look like HH:MM")
				}
				triggerAt = parsed.Format(time.RFC3339Nano)
				if repeatRule == "" {
					repeatRule = rep
				}
			case strings.TrimSpace(input.Expression) != "":
				parsed, rep, ok := parseNaturalReminder(input.Expression, now)
				if !ok {
					return coreInvalid("could not parse reminder expression")
				}
				triggerAt = parsed.Format(time.RFC3339Nano)
				if repeatRule == "" {
					repeatRule = rep
				}
			default:
				return coreInvalid("triggerAt, delayMinutes, dailyTime, or expression is required")
			}
		}
		quiet := true
		if input.QuietRespect != nil {
			quiet = *input.QuietRespect
		}
		rec, err := a.configStore.createCompanionReminder(companionReminderRecord{
			PersonaID:    input.PersonaID,
			SessionID:    input.SessionID,
			Title:        input.Title,
			Message:      input.Message,
			TriggerAt:    triggerAt,
			RepeatRule:   repeatRule,
			QuietRespect: quiet,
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

func (a *AgentRuntime) handleCompanionReminderItem(w http.ResponseWriter, r *http.Request, path string) error {
	rest := strings.TrimPrefix(path, "/api/v1/companion/reminders/")
	rest = strings.Trim(rest, "/")
	if rest == "" {
		return coreNotFound("reminder not found")
	}
	if strings.HasSuffix(rest, "/trigger") {
		if r.Method != http.MethodPost {
			return mgmtMethodNotAllowed()
		}
		id := strings.TrimSuffix(rest, "/trigger")
		rec, err := a.configStore.getCompanionReminder(id)
		if err != nil {
			return err
		}
		evt := a.deliverReminder(rec, time.Now().UTC())
		updated, _ := a.configStore.getCompanionReminder(id)
		mgmtWriteData(w, http.StatusOK, map[string]any{
			"reminder": updated,
			"event":    evt,
		})
		return nil
	}
	if strings.Contains(rest, "/") {
		return coreNotFound("reminder not found")
	}
	if r.Method == http.MethodPut {
		var body struct {
			Status string `json:"status"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 8*1024)).Decode(&body); err != nil {
			return coreInvalid("invalid request body")
		}
		updated, err := a.configStore.updateCompanionReminderStatus(rest, body.Status)
		if err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, map[string]any{"reminder": updated})
		return nil
	}
	if r.Method == http.MethodDelete {
		if err := a.configStore.deleteCompanionReminder(rest); err != nil {
			return err
		}
		mgmtWriteData(w, http.StatusOK, map[string]any{"deleted": true, "id": rest})
		return nil
	}
	return mgmtMethodNotAllowed()
}
