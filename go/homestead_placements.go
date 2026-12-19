package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"strings"
	"time"
)

// homesteadPlacement is one movable item in a persona's shared cloud/local room.
// Coordinates use the Three.js scene convention: Y is up; X/Z lie on the floor.
type homesteadPlacement struct {
	ID       string  `json:"id"`
	ItemID   string  `json:"itemId"`
	X        float64 `json:"x"`
	Y        float64 `json:"y"`
	Z        float64 `json:"z"`
	Rotation float64 `json:"rotation"`
	Scale    float64 `json:"scale"`
}

const homesteadPlacementSchema = `
CREATE TABLE IF NOT EXISTS companion_homestead_placements (
  persona_id TEXT NOT NULL,
  id TEXT NOT NULL,
  item_id TEXT NOT NULL,
  x REAL NOT NULL DEFAULT 0,
  y REAL NOT NULL DEFAULT 0,
  z REAL NOT NULL DEFAULT 0,
  rotation REAL NOT NULL DEFAULT 0,
  scale REAL NOT NULL DEFAULT 1,
  updated_at TEXT NOT NULL,
  PRIMARY KEY (persona_id, id)
);
CREATE TABLE IF NOT EXISTS companion_homestead_layout_state (
  persona_id TEXT PRIMARY KEY,
  initialized_at TEXT NOT NULL
);
`

func (s *coreConfigStore) ensureHomesteadPlacementSchema() error {
	if s == nil || s.db == nil {
		return errors.New("家园存储尚未就绪")
	}
	if isSchemaReady(s.db, "homestead_placements") {
		return nil
	}
	if _, err := s.db.Exec(homesteadPlacementSchema); err != nil {
		return err
	}
	markSchemaReady(s.db, "homestead_placements")
	return nil
}

func (s *coreConfigStore) listHomesteadPlacements(personaID string) ([]homesteadPlacement, error) {
	if err := s.ensureHomesteadPlacementSchema(); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT id, item_id, x, y, z, rotation, scale
		FROM companion_homestead_placements WHERE persona_id = ? ORDER BY updated_at, id`, strings.TrimSpace(personaID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]homesteadPlacement, 0)
	for rows.Next() {
		var item homesteadPlacement
		if err := rows.Scan(&item.ID, &item.ItemID, &item.X, &item.Y, &item.Z, &item.Rotation, &item.Scale); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *coreConfigStore) getOrCreateHomesteadPlacements(personaID string, now time.Time) ([]homesteadPlacement, error) {
	pid := strings.TrimSpace(personaID)
	if pid == "" {
		pid = "aqi"
	}
	if err := s.ensureHomesteadPlacementSchema(); err != nil {
		return nil, err
	}
	var initialized string
	err := s.db.QueryRow(`SELECT initialized_at FROM companion_homestead_layout_state WHERE persona_id = ?`, pid).Scan(&initialized)
	if err == nil {
		return s.listHomesteadPlacements(pid)
	}
	if err != nil && err != sql.ErrNoRows {
		return nil, err
	}
	bond, err := s.getOrCreateHomesteadBond(pid, now)
	if err != nil {
		return nil, err
	}
	catalog, err := s.buildHomesteadCatalogForPersona(pid, bond.Level)
	if err != nil {
		return nil, err
	}
	owned := make(map[string]bool, len(catalog))
	for _, item := range catalog {
		owned[item.ID] = item.Unlocked
	}
	defaults := []homesteadPlacement{}
	for _, item := range []homesteadPlacement{
		{ID: "starter-bed", ItemID: "furn_bed", X: 2.0, Y: 0, Z: -1.38, Rotation: 0, Scale: 1},
		{ID: "starter-desk", ItemID: "furn_wood_desk", X: -1.65, Y: 0, Z: -1.82, Rotation: 0, Scale: 1},
		{ID: "starter-rug", ItemID: "furn_loom_rug", X: -.32, Y: 0, Z: .82, Rotation: 0, Scale: 1},
		{ID: "starter-olive", ItemID: "decor_potted_olive", X: -2.76, Y: 0, Z: .48, Rotation: 0, Scale: 1},
		{ID: "starter-lights", ItemID: "decor_fairy_lights", X: -.2, Y: 0, Z: -2.48, Rotation: 0, Scale: 1},
	} {
		if owned[item.ItemID] {
			defaults = append(defaults, item)
		}
	}
	return s.replaceHomesteadPlacements(pid, defaults, now)
}

func (s *coreConfigStore) replaceHomesteadPlacements(personaID string, items []homesteadPlacement, now time.Time) ([]homesteadPlacement, error) {
	pid := strings.TrimSpace(personaID)
	if pid == "" {
		pid = "aqi"
	}
	if len(items) > 64 {
		return nil, errors.New("一个房间最多摆放 64 件物品")
	}
	if err := s.ensureHomesteadPlacementSchema(); err != nil {
		return nil, err
	}
	bond, err := s.getOrCreateHomesteadBond(pid, now)
	if err != nil {
		return nil, err
	}
	catalog, err := s.buildHomesteadCatalogForPersona(pid, bond.Level)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]homesteadMaterialItem, len(catalog))
	for _, item := range catalog {
		byID[item.ID] = item
	}
	seen := make(map[string]struct{}, len(items))
	for i := range items {
		item := &items[i]
		item.ID = strings.TrimSpace(item.ID)
		item.ItemID = strings.TrimSpace(item.ItemID)
		if item.ID == "" || len(item.ID) > 96 || strings.ContainsAny(item.ID, "\r\n") {
			return nil, errors.New("摆放物品缺少有效实例 ID")
		}
		if _, ok := seen[item.ID]; ok {
			return nil, errors.New("房间内存在重复的物品实例 ID")
		}
		seen[item.ID] = struct{}{}
		catalogItem, ok := byID[item.ItemID]
		if !ok || (catalogItem.Slot != "furniture" && catalogItem.Slot != "decor") {
			return nil, errors.New("只能摆放创意工坊中支持 3D 摆放的家具或装饰")
		}
		if !catalogItem.Unlocked {
			return nil, errors.New("该物品尚未拥有，先从工坊领取")
		}
		if !finitePlacement(item.X, item.Y, item.Z, item.Rotation, item.Scale) {
			return nil, errors.New("摆放坐标或缩放值无效")
		}
		if math.Abs(item.X) > 3.1 || math.Abs(item.Z) > 2.8 || item.Y < 0 || item.Y > 2.5 || item.Scale < 0.65 || item.Scale > 1.5 {
			return nil, errors.New("家具超出房间可摆放范围")
		}
		item.Rotation = math.Mod(item.Rotation, 2*math.Pi)
	}
	tx, err := s.db.BeginTx(context.Background(), nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DELETE FROM companion_homestead_placements WHERE persona_id = ?`, pid); err != nil {
		return nil, err
	}
	updatedAt := now.UTC().Format(time.RFC3339Nano)
	stmt, err := tx.Prepare(`INSERT INTO companion_homestead_placements
		(persona_id, id, item_id, x, y, z, rotation, scale, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return nil, err
	}
	defer stmt.Close()
	for _, item := range items {
		if _, err := stmt.Exec(pid, item.ID, item.ItemID, item.X, item.Y, item.Z, item.Rotation, item.Scale, updatedAt); err != nil {
			return nil, err
		}
	}
	if _, err := tx.Exec(`INSERT INTO companion_homestead_layout_state(persona_id, initialized_at) VALUES (?, ?)
		ON CONFLICT(persona_id) DO UPDATE SET initialized_at = excluded.initialized_at`, pid, updatedAt); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.listHomesteadPlacements(pid)
}

func finitePlacement(values ...float64) bool {
	for _, value := range values {
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return false
		}
	}
	return true
}

func (a *AgentRuntime) handleCompanionHomesteadPlacements(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodPut && r.Method != http.MethodPost {
		return mgmtMethodNotAllowed()
	}
	var body struct {
		PersonaID  string               `json:"personaId"`
		Placements []homesteadPlacement `json:"placements"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&body); err != nil {
		return mgmtBadRequest("invalid room placements payload")
	}
	placements, err := a.configStore.replaceHomesteadPlacements(body.PersonaID, body.Placements, time.Now())
	if err != nil {
		return mgmtBadRequest(err.Error())
	}
	mgmtWriteData(w, http.StatusOK, map[string]any{"placements": placements})
	return nil
}
