package main

import (
	"context"
	"encoding/json"
	"log"
	"strings"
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
	rows, err := a.readOrPrimaryDB().QueryContext(ctx, `SELECT event,payload FROM memory_capture_queue WHERE payload IS NOT NULL AND scope IN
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
		batch = append(batch, item{
			key:    append([]byte(nil), i.key...),
			sealed: append([]byte(nil), i.sealed...),
		})
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	if len(batch) == 0 {
		return nil
	}

	var p runtimeMemoryPolicy
	var cp runtimeCompanionContextPolicy
	policiesLoaded := false
	ackKeys := make([][]byte, 0, len(batch))
	ackBatch := func(keys [][]byte) error {
		if len(keys) == 0 {
			return nil
		}
		tx, txErr := a.db.BeginTx(ctx, nil)
		if txErr != nil {
			return txErr
		}
		defer tx.Rollback()
		for start := 0; start < len(keys); start += 100 {
			end := min(start+100, len(keys))
			placeholders := make([]string, end-start)
			args := make([]any, end-start)
			for idx := start; idx < end; idx++ {
				placeholders[idx-start] = "?"
				args[idx-start] = keys[idx]
			}
			if _, execErr := tx.ExecContext(ctx, `UPDATE memory_capture_queue SET payload=NULL WHERE event IN (`+strings.Join(placeholders, ",")+`)`, args...); execErr != nil {
				return execErr
			}
		}
		return tx.Commit()
	}

	for _, i := range batch {
		raw, decodeErr := a.decrypt(i.sealed)
		var c memoryCapture
		if decodeErr != nil || json.Unmarshal(raw, &c) != nil {
			// Clear unreadable/corrupted payload so poison rows cannot cause an
			// infinite 1Hz retry loop or starve subsequent healthy captures.
			log.Print("unreadable memory capture skipped")
			ackKeys = append(ackKeys, i.key)
			continue
		}
		if c.Facts {
			if err = a.captureStableMemory(ctx, c.Run, c.Message); err != nil {
				_ = ackBatch(ackKeys)
				return err
			}
		}
		if c.MoodConversation != "" {
			if cue := detectInboundBotMood(c.Message); cue != "" {
				if !policiesLoaded {
					p = a.memoryPolicy(ctx)
					cp = a.companionContextPolicy(ctx)
					policiesLoaded = true
				}
				if p.Enabled && p.AutoCapture && cp.Enabled && cp.CollectTopicState {
					if err = a.memory.ObserveBotMoodCue(ctx, c.MoodConversation, cue); err != nil {
						_ = ackBatch(ackKeys)
						return err
					}
				}
			}
		}
		ackKeys = append(ackKeys, i.key)
	}
	return ackBatch(ackKeys)
}
