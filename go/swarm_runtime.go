package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"nisoo-core/internal/swarmguard"
)

const (
	swarmDelegationsPath  = "/api/v1/swarm/delegations"
	swarmBudgetExtendPath = "/api/v1/swarm/budget/extend"
)

type swarmDelegationRecord struct {
	DelegationID  string `json:"delegationId"`
	ParentRunID   string `json:"parentRunId,omitempty"`
	SessionID     string `json:"sessionId,omitempty"`
	WorkID        string `json:"workId,omitempty"`
	FromAgent     string `json:"fromAgent"`
	ToAgent       string `json:"toAgent"`
	HopDepth      int    `json:"hopDepth"`
	Goal          string `json:"goal"`
	State         string `json:"state"`
	ProgressCount int    `json:"progressCount"`
	ResultSummary string `json:"resultSummary,omitempty"`
	ErrorMessage  string `json:"errorMessage,omitempty"`
	CreatedAt     string `json:"createdAt"`
	UpdatedAt     string `json:"updatedAt"`
}

func (a *AgentRuntime) swarmGuardInstance() *swarmguard.Guard {
	a.swarmGuardOnce.Do(func() {
		g := swarmguard.New(swarmguard.DefaultBudgetConfig())
		if raw, ok := a.loadRuntimeSecurityKV(context.Background(), securityNSStationSwarmGuard, securityKeySwarmGuardState); ok {
			if err := g.ImportState(raw); err != nil {
				log.Printf("[nisoo:swarmguard] restore persisted state failed: %v", err)
			}
		}
		g.SetOnChange(func() {
			raw, err := g.ExportState()
			if err != nil {
				return
			}
			if saveErr := a.saveRuntimeSecurityKV(context.Background(), securityNSStationSwarmGuard, securityKeySwarmGuardState, raw); saveErr != nil {
				log.Printf("[nisoo:swarmguard] persist state failed: %v", saveErr)
			}
		})
		a.swarmGuard = g
	})
	return a.swarmGuard
}

func (a *AgentRuntime) upsertSwarmDelegation(ctx context.Context, rec swarmDelegationRecord) (swarmDelegationRecord, error) {
	if a == nil || a.configStore == nil || a.configStore.db == nil {
		return rec, errors.New("config store unavailable")
	}
	now := mgmtNow()
	if strings.TrimSpace(rec.DelegationID) == "" {
		id, err := randomID("swm")
		if err != nil {
			return rec, err
		}
		rec.DelegationID = id
	}
	if rec.HopDepth <= 0 {
		rec.HopDepth = 1
	}
	if rec.CreatedAt == "" {
		rec.CreatedAt = now
	}
	rec.UpdatedAt = now

	_, err := a.configStore.db.ExecContext(ctx, `
		INSERT INTO swarm_delegations (
			delegation_id, parent_run_id, session_id, work_id, from_agent, to_agent, hop_depth,
			goal, state, progress_count, result_summary, error_message, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(delegation_id) DO UPDATE SET
			state = excluded.state,
			progress_count = excluded.progress_count,
			result_summary = excluded.result_summary,
			error_message = excluded.error_message,
			updated_at = excluded.updated_at`,
		rec.DelegationID, rec.ParentRunID, rec.SessionID, rec.WorkID, rec.FromAgent, rec.ToAgent,
		rec.HopDepth, rec.Goal, rec.State, rec.ProgressCount, rec.ResultSummary, rec.ErrorMessage,
		rec.CreatedAt, rec.UpdatedAt)
	return rec, err
}

func (a *AgentRuntime) listSwarmDelegations(ctx context.Context, sessionID, workID string, limit int) ([]swarmDelegationRecord, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	query := `SELECT delegation_id, parent_run_id, session_id, work_id, from_agent, to_agent, hop_depth,
	                 goal, state, progress_count, result_summary, error_message, created_at, updated_at
	          FROM swarm_delegations WHERE 1=1`
	var args []any
	if s := strings.TrimSpace(sessionID); s != "" {
		query += ` AND (session_id = ? OR session_id = ?)`
		args = append(args, s, "mobile:"+strings.TrimPrefix(s, "mobile:"))
	}
	if w := strings.TrimSpace(workID); w != "" {
		query += ` AND work_id = ?`
		args = append(args, w)
	}
	query += ` ORDER BY updated_at DESC LIMIT ?`
	args = append(args, limit)

	rows, err := a.configStore.readOrPrimaryDB().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []swarmDelegationRecord{}
	for rows.Next() {
		var rec swarmDelegationRecord
		if scanErr := rows.Scan(
			&rec.DelegationID, &rec.ParentRunID, &rec.SessionID, &rec.WorkID, &rec.FromAgent,
			&rec.ToAgent, &rec.HopDepth, &rec.Goal, &rec.State, &rec.ProgressCount,
			&rec.ResultSummary, &rec.ErrorMessage, &rec.CreatedAt, &rec.UpdatedAt,
		); scanErr != nil {
			return nil, scanErr
		}
		items = append(items, rec)
	}
	return items, rows.Err()
}

func (a *AgentRuntime) handleSwarmDelegations(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		return mgmtMethodNotAllowed()
	}
	items, err := a.listSwarmDelegations(
		r.Context(),
		r.URL.Query().Get("sessionId"),
		r.URL.Query().Get("workId"),
		40,
	)
	if err != nil {
		return err
	}
	mgmtWriteData(w, http.StatusOK, map[string]any{
		"items":     items,
		"snapshots": a.swarmGuardInstance().Snapshots(),
	})
	return nil
}

func (a *AgentRuntime) handleSwarmBudgetExtend(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		return mgmtMethodNotAllowed()
	}
	var body struct {
		ScopeKey        string `json:"scopeKey"`
		ExtraTurns      int    `json:"extraTurns"`
		ExtraDailyQuota int    `json:"extraDailyQuota"`
		Reason          string `json:"reason"`
	}
	if _, err := decodeCoreObject(r, coreFieldSet("scopeKey", "extraTurns", "extraDailyQuota", "reason"), "swarm budget extend", &body); err != nil {
		return err
	}
	scopeKey := strings.TrimSpace(body.ScopeKey)
	if scopeKey == "" {
		return coreInvalid("缺少 scopeKey")
	}
	if body.ExtraTurns < 0 || body.ExtraTurns > 50 || body.ExtraDailyQuota < 0 || body.ExtraDailyQuota > 200 {
		return coreInvalid("延展额度超出单次人工放行安全上限（extraTurns<=50, extraDailyQuota<=200）")
	}
	snap := a.swarmGuardInstance().ExtendBudget(scopeKey, body.ExtraTurns, body.ExtraDailyQuota, time.Now().UTC())
	mgmtWriteData(w, http.StatusOK, map[string]any{
		"snapshot": snap,
		"reason":   truncateRunes(strings.TrimSpace(body.Reason), 200),
	})
	return nil
}
