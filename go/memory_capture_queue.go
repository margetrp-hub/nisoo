package main

import (
	"context"
	"encoding/json"
	"log"
	"time"
)

// One writer per Core. Completed rows retain only keyed digests for replay
// suppression. A crash before acknowledgement replays the same source event.
type memoryCapture struct {
	Run              runRecord
	Message          string
	MoodConversation string
	Facts            bool
}

func (a *AgentRuntime) queueCapture(ctx context.Context, c memoryCapture) error {
	if a.memory == nil || c.Message == "" || containsSensitiveMemory(c.Message) || c.Run.EventID == "" {
		return nil
	}
	p := a.memoryPolicy(ctx)
	cp := a.companionContextPolicy(ctx)
	if !p.Enabled || !cp.Enabled || !cp.CollectTopicState || !p.AutoCapture || (p.DreamMemoryIsolation && imaginaryMemoryContext(c.Message)) {
		return nil
	}
	if !c.Facts && c.MoodConversation == "" {
		return nil
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	sealed, err := a.encrypt(raw)
	if err != nil {
		return err
	}
	scope := a.memory.digest("capture-scope", personaMemoryScope(c.Run.PersonaID, "user", runtimeScopeFromRun(c.Run).userMemoryRef()))
	id := a.memory.digestBytes("capture-event", scope, []byte(c.Run.EventID))
	_, err = a.db.ExecContext(ctx, `INSERT INTO memory_capture_queue(event,scope,payload,queued) VALUES(?,?,?,?) ON CONFLICT(event) DO NOTHING`, id, scope, sealed, a.memory.now().UnixMilli())
	return err
}
func (a *AgentRuntime) startCaptureWorker(ctx context.Context) {
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := a.flushCaptures(ctx); err != nil && ctx.Err() == nil {
					log.Print("memory capture deferred")
				}
			}
		}
	}()
}
func (a *AgentRuntime) flushCaptures(ctx context.Context) error {
	now := a.memory.now().UnixMilli()
	rows, err := a.db.QueryContext(ctx, `SELECT event,payload FROM memory_capture_queue WHERE payload IS NOT NULL AND scope IN
 (SELECT scope FROM memory_capture_queue WHERE payload IS NOT NULL GROUP BY scope HAVING count(*)>=5 OR max(queued)<=?) ORDER BY rowid LIMIT 100`, now-30000)
	if err != nil {
		return err
	}
	type item struct{ key, sealed []byte }
	var batch []item
	for rows.Next() {
		var i item
		if err = rows.Scan(&i.key, &i.sealed); err != nil {
			rows.Close()
			return err
		}
		batch = append(batch, i)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, i := range batch {
		raw, decodeErr := a.decrypt(i.sealed)
		var c memoryCapture
		if decodeErr != nil || json.Unmarshal(raw, &c) != nil {
			log.Print("unreadable memory capture skipped")
			continue
		}
		if c.Facts {
			if err = a.captureStableMemory(ctx, c.Run, c.Message); err != nil {
				return err
			}
		}
		if c.MoodConversation != "" {
			if cue := detectInboundBotMood(c.Message); cue != "" {
				p := a.memoryPolicy(ctx)
				cp := a.companionContextPolicy(ctx)
				if p.Enabled && p.AutoCapture && cp.Enabled && cp.CollectTopicState {
					if err = a.memory.ObserveBotMoodCue(ctx, c.MoodConversation, cue); err != nil {
						return err
					}
				}
			}
		}
		if _, err = a.db.ExecContext(ctx, `UPDATE memory_capture_queue SET payload=NULL WHERE event=?`, i.key); err != nil {
			return err
		}
	}
	return nil
}
