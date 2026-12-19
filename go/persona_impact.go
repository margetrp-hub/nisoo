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
	ns, err := normalizeCoreNamespace(r.URL.Query().Get("namespace"))
	if err != nil {
		return err
	}
	impact := personaRemovalImpact{
		PersonaID:             personaID,
		DefaultStewardProjIDs: []string{},
		ActiveStewardWorkIDs:  []string{},
	}

	db := s.readOrPrimaryDB()
	var exists bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM personas WHERE id = ? AND namespace = ?)`, personaID, ns).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return mgmtNotFound("persona")
	}

	rows, err := db.QueryContext(ctx, `SELECT id FROM workspace_projects WHERE default_steward_persona_id = ?`, personaID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var pid string
		if scanErr := rows.Scan(&pid); scanErr != nil {
			_ = rows.Close()
			return scanErr
		}
		impact.DefaultStewardProjIDs = append(impact.DefaultStewardProjIDs, pid)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()

	if s.tableExists("companion_reminders") {
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM companion_reminders WHERE persona_id = ? AND status = 'pending'`, personaID).Scan(&impact.PendingRemindersCount); err != nil {
			return err
		}
	}
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM persona_bindings WHERE persona_id = ? AND enabled = 1`, personaID).Scan(&impact.ChannelBindingsCount); err != nil {
		return err
	}
	if s.tableExists("companion_homestead_state") {
		var homeCount int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM companion_homestead_state WHERE persona_id = ?`, personaID).Scan(&homeCount); err != nil {
			return err
		}
		impact.HomesteadResident = homeCount > 0
	}
	impact.RequiresMigration = len(impact.DefaultStewardProjIDs) > 0 || len(impact.ActiveStewardWorkIDs) > 0 || impact.PendingRemindersCount > 0 || impact.ChannelBindingsCount > 0

	mgmtWriteData(w, http.StatusOK, impact)
	return nil
}
