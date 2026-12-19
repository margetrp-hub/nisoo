package main

import (
	"net/http"
)

type personaRemovalImpact struct {
	PersonaID             string   `json:"personaId"`
	DefaultStewardProjIDs []string `json:"defaultStewardProjectIds"`
	ActiveStewardWorkIDs  []string `json:"activeStewardWorkIds"`
	PendingRemindersCount int      `json:"pendingRemindersCount"`
	ChannelBindingsCount  int      `json:"channelBindingsCount"`
	HomesteadResident     bool     `json:"homesteadResident"`
	RequiresMigration     bool     `json:"requiresMigration"`
}

func (s *coreConfigStore) handlePersonaImpact(w http.ResponseWriter, r *http.Request, personaID string) error {
	if r.Method != http.MethodGet {
		return mgmtMethodNotAllowed()
	}
	w.Header().Set("Cache-Control", "no-store")
	ctx := r.Context()
	impact := personaRemovalImpact{
		PersonaID:             personaID,
		DefaultStewardProjIDs: []string{},
		ActiveStewardWorkIDs:  []string{},
	}

	var exists bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM personas WHERE id=?)`, personaID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return mgmtNotFound("persona")
	}

	if rows, err := s.db.QueryContext(ctx, `SELECT id FROM workspace_projects WHERE default_steward_persona_id=?`, personaID); err == nil {
		for rows.Next() {
			var pid string
			if rows.Scan(&pid) == nil {
				impact.DefaultStewardProjIDs = append(impact.DefaultStewardProjIDs, pid)
			}
		}
		rows.Close()
	}

	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM companion_reminders WHERE persona_id=? AND status='pending'`, personaID).Scan(&impact.PendingRemindersCount)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM persona_bindings WHERE persona_id=? AND enabled=1`, personaID).Scan(&impact.ChannelBindingsCount)
	var homeCount int
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM companion_homestead_state WHERE persona_id=?`, personaID).Scan(&homeCount)
	impact.HomesteadResident = homeCount > 0
	impact.RequiresMigration = len(impact.DefaultStewardProjIDs) > 0 || len(impact.ActiveStewardWorkIDs) > 0 || impact.PendingRemindersCount > 0 || impact.ChannelBindingsCount > 0

	mgmtWriteData(w, http.StatusOK, impact)
	return nil
}
