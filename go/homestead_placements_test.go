package main

import (
	"bytes"
	"encoding/json"
	"math"
	"net/http/httptest"
	"testing"
	"time"
)

func TestHomesteadPlacementsArePersonaScopedAndRequireOwnedFurniture(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()
	now := time.Date(2026, 12, 13, 15, 0, 0, 0, time.UTC)
	if _, err := rt.configStore.claimWorkshopMaterial("aqi", "furn_cozy_sofa", false, now); err != nil {
		t.Fatal(err)
	}
	placements := []homesteadPlacement{{ID: "sofa-main", ItemID: "furn_cozy_sofa", X: -1.1, Y: 0, Z: 0.8, Rotation: math.Pi / 2, Scale: 1}}
	got, err := rt.configStore.replaceHomesteadPlacements("aqi", placements, now)
	if err != nil || len(got) != 1 || got[0].ID != "sofa-main" {
		t.Fatalf("save placement: got=%+v err=%v", got, err)
	}
	other, err := rt.configStore.listHomesteadPlacements("dafeiyu")
	if err != nil || len(other) != 0 {
		t.Fatalf("other persona must have separate room placements: %+v %v", other, err)
	}
	if _, err := rt.configStore.replaceHomesteadPlacements("aqi", []homesteadPlacement{{ID: "bad", ItemID: "furn_cozy_sofa", X: math.NaN()}}, now); err == nil {
		t.Fatal("expected non-finite placement rejection")
	}
	still, err := rt.configStore.listHomesteadPlacements("aqi")
	if err != nil || len(still) != 1 || still[0].ID != "sofa-main" {
		t.Fatalf("failed save must not damage prior room: %+v %v", still, err)
	}
}

func TestHomesteadPlacementAPIUsesSharedRuntimeRoute(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()
	now := time.Now()
	if _, err := rt.configStore.claimWorkshopMaterial("aqi", "furn_cozy_sofa", false, now); err != nil {
		t.Fatal(err)
	}
	body := []byte(`{"personaId":"aqi","placements":[{"id":"sofa","itemId":"furn_cozy_sofa","x":0,"y":0,"z":0,"rotation":0,"scale":1}]}`)
	req := httptest.NewRequest("PUT", "/api/v1/companion/homestead/placements", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	rt.adminToken = "test-local-admin"
	req.Header.Set(adminTokenHeader, rt.adminToken)
	if handled := rt.handleNativeManagement(rec, req, req.URL.Path); !handled || rec.Code != 200 {
		t.Fatalf("PUT placements: code=%d handled=%v body=%s", rec.Code, handled, rec.Body.String())
	}
	get := httptest.NewRequest("GET", "/api/v1/companion/homestead?personaId=aqi", nil)
	out := httptest.NewRecorder()
	if handled := rt.handleNativeManagement(out, get, get.URL.Path); !handled || out.Code != 200 {
		t.Fatalf("GET homestead: code=%d handled=%v", out.Code, handled)
	}
	var payload struct {
		Data struct {
			Placements []homesteadPlacement `json:"placements"`
		} `json:"data"`
	}
	if err := json.Unmarshal(out.Body.Bytes(), &payload); err != nil || len(payload.Data.Placements) != 1 || payload.Data.Placements[0].ID != "sofa" {
		t.Fatalf("placements missing in existing homestead response: %+v err=%v", payload, err)
	}
}
