package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestHomesteadPerPersonaBondsRoomsAndWorkshop(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()

	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.FixedZone("CST", 8*3600))

	// 1. 不同角色独立亲密度：给阿栖签到+互动+聊天，大肥鱼保持 0 分 Lv.1
	bondA, gainedA, alreadyA, err := rt.configStore.homesteadCheckin("aqi", now)
	if err != nil || alreadyA || gainedA != 30 || bondA.AffinityPoints != 30 {
		t.Fatalf("unexpected aqi checkin: bond=%+v gained=%d already=%v err=%v", bondA, gainedA, alreadyA, err)
	}
	// 同日重复签到应防重
	_, gainedDup, alreadyDup, err := rt.configStore.homesteadCheckin("aqi", now)
	if err != nil || !alreadyDup || gainedDup != 0 {
		t.Fatalf("expected duplicate checkin blocked, got gained=%d already=%v err=%v", gainedDup, alreadyDup, err)
	}
	// 摸头互动 2 次 (+20 -> 总计 50 分，升至 Lv.2 熟络聊友！)
	_, g1, _, err := rt.configStore.homesteadInteract("aqi", "pet", now)
	if err != nil || g1 != 10 {
		t.Fatalf("expected interact +10, got %d err=%v", g1, err)
	}
	bondA2, g2, _, err := rt.configStore.homesteadInteract("aqi", "gift", now)
	if err != nil || g2 != 10 || bondA2.Level != 2 || bondA2.AffinityPoints != 50 {
		t.Fatalf("expected aqi to reach Lv.2 (50 pts), got %+v", bondA2)
	}

	// 大肥鱼独立亲密度完全不受阿栖影响，仍为 0 分 Lv.1
	bondB, err := rt.configStore.getOrCreateHomesteadBond("dafeiyu", now)
	if err != nil || bondB.AffinityPoints != 0 || bondB.Level != 1 || bondB.CheckedInToday {
		t.Fatalf("expected dafeiyu independent Lv.1/0 pts, got %+v", bondB)
	}

	// 2. Lv.2 材料对阿栖已自动解锁，可装入阿栖房间；但对 Lv.1 大肥鱼未解锁应拦截
	roomA, err := rt.configStore.updateHomesteadRoom("aqi", homesteadRoomRecord{
		BackdropID: "bg_rain_conservatory",
		LightingID: "light_sunset_halo",
		RoomName:   "阿栖的雨夜花房",
	}, now)
	if err != nil || roomA.BackdropID != "bg_rain_conservatory" || roomA.RoomName != "阿栖的雨夜花房" {
		t.Fatalf("expected aqi to equip Lv.2 material, got room=%+v err=%v", roomA, err)
	}
	if _, err := rt.configStore.updateHomesteadRoom("dafeiyu", homesteadRoomRecord{
		BackdropID: "bg_rain_conservatory",
	}, now); err == nil {
		t.Fatalf("expected Lv.1 dafeiyu to be blocked from locked Lv.2 material before workshop claim")
	}

	// 3. 创意工坊直接获取高阶材料（Lv.5 极光雪松天窗）并立刻装进 Lv.1 大肥鱼房间！
	claimed, err := rt.configStore.claimWorkshopMaterial("dafeiyu", "win_aurora_pine", false, now)
	if err != nil || !claimed.Unlocked || claimed.UnlockSource != "workshop" {
		t.Fatalf("expected workshop claim success, got %+v err=%v", claimed, err)
	}
	roomB, err := rt.configStore.updateHomesteadRoom("dafeiyu", homesteadRoomRecord{
		WindowID: "win_aurora_pine",
	}, now)
	if err != nil || roomB.WindowID != "win_aurora_pine" {
		t.Fatalf("expected dafeiyu to equip workshop-claimed window, got %+v err=%v", roomB, err)
	}

	// 4. 玩家在创意工坊自创并发布新材料，立即可装扮
	created, err := rt.configStore.publishWorkshopMaterial("aqi", homesteadMaterialItem{
		Slot:    "backdrop",
		Name:    "山间温泉木阁",
		Tagline: "蒸汽氤氲的冬夜林间木阁",
		Author:  "测试房东",
		Preview: map[string]any{"bg": "linear-gradient(180deg, #1b2428 0%, #2d3e44 100%)", "accent": "#f6ad55"},
	}, now)
	if err != nil || !created.IsCustom || !created.Unlocked {
		t.Fatalf("expected custom workshop publish ok, got %+v err=%v", created, err)
	}

	// 5. 对话自动涨亲密度测试（独立计入指定角色并遵守每日上限）
	rt.configStore.recordHomesteadChatAffinity("dafeiyu", now)
	bondBChat, err := rt.configStore.getOrCreateHomesteadBond("dafeiyu", now)
	if err != nil || bondBChat.AffinityPoints != 8 || bondBChat.TotalChats != 1 {
		t.Fatalf("expected dafeiyu chat affinity +8, got %+v", bondBChat)
	}

	// 6. HTTP API 端到端冒烟（GET homestead + POST checkin + POST workshop/claim）
	req := httptest.NewRequest(http.MethodGet, "/api/v1/companion/homestead?personaId=aqi", nil)
	rec := httptest.NewRecorder()
	if err := rt.handleCompanionHomesteadGet(rec, req); err != nil {
		t.Fatalf("GET homestead failed: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Data struct {
			Bond    homesteadBondRecord     `json:"bond"`
			Room    homesteadRoomRecord     `json:"room"`
			Catalog []homesteadMaterialItem `json:"catalog"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode homestead response: %v", err)
	}
	if resp.Data.Bond.Level != 2 || resp.Data.Room.BackdropID != "bg_rain_conservatory" || len(resp.Data.Catalog) < 28 {
		t.Fatalf("unexpected homestead payload: bond=%+v room=%+v catalog_len=%d", resp.Data.Bond, resp.Data.Room, len(resp.Data.Catalog))
	}

	claimBody, _ := json.Marshal(map[string]any{"personaId": "dafeiyu", "itemId": "bg_sakura_tatami", "equipNow": true})
	cReq := httptest.NewRequest(http.MethodPost, "/api/v1/companion/workshop/claim", bytes.NewReader(claimBody))
	cRec := httptest.NewRecorder()
	if err := rt.handleCompanionWorkshopClaim(cRec, cReq); err != nil || cRec.Code != http.StatusOK {
		t.Fatalf("POST workshop/claim failed: code=%d err=%v body=%s", cRec.Code, err, cRec.Body.String())
	}
}

func TestHomesteadAllTwentyTwoPersonasHaveDistinctValidStarterRooms(t *testing.T) {
	catalog := builtinHomesteadCatalog()
	byID := make(map[string]homesteadMaterialItem, len(catalog))
	for _, it := range catalog {
		byID[it.ID] = it
	}
	personas := []struct{ id, name string }{
		{"aqi", "阿栖"},
		{"doubao", "SEED豆包"},
		{"glm", "G小谱"},
		{"qwen", "千问大小姐"},
		{"grok", "X妹"},
		{"cmei", "C妹"},
		{"gmei", "G妹"},
		{"hajimi", "哈吉米"},
		{"kmei", "K妹"},
		{"dafeiyu", "大肥鱼"},
		{"su-wan", "苏晚"},
		{"xia-xingye", "夏星野"},
		{"lin-zhixia", "林知夏"},
		{"shen-qinghan", "沈清寒"},
		{"chen-jianan", "陈迦南"},
		{"bai-luowei", "白洛薇"},
		{"taotaonai", "桃桃奈"},
		{"zero-cyber", "零"},
		{"gu-yan", "顾言"},
		{"lu-yao", "陆遥"},
		{"xiaoman", "小助理"},
		{"luna-lab", "露娜"},
	}
	defaultFallback := defaultHomesteadRoomForPersona("__unknown__", "路人")
	seenRoomNames := map[string]string{}
	seenNotes := map[string]string{}
	for _, p := range personas {
		room := defaultHomesteadRoomForPersona(p.id, p.name)
		if room.RoomName == p.name+"的小屋" || room.CustomNote == defaultFallback.CustomNote {
			t.Fatalf("persona %s fell back to generic homestead room: %+v", p.id, room)
		}
		if prev, dup := seenRoomNames[room.RoomName]; dup {
			t.Fatalf("duplicate homestead room name %q between %s and %s", room.RoomName, prev, p.id)
		}
		seenRoomNames[room.RoomName] = p.id
		if prev, dup := seenNotes[room.CustomNote]; dup {
			t.Fatalf("duplicate homestead custom note %q between %s and %s", room.CustomNote, prev, p.id)
		}
		seenNotes[room.CustomNote] = p.id

		slots := map[string]string{
			"backdrop":  room.BackdropID,
			"window":    room.WindowID,
			"lighting":  room.LightingID,
			"furniture": room.FurnitureID,
			"decor":     room.DecorID,
			"ambience":  room.AmbienceID,
		}
		for slot, id := range slots {
			item, ok := byID[id]
			if !ok || item.Slot != slot {
				t.Fatalf("persona %s invalid %s catalog id %q", p.id, slot, id)
			}
			if item.RequiredLevel > 1 {
				t.Fatalf("persona %s default %s item %q requires Lv.%d (>1)", p.id, slot, id, item.RequiredLevel)
			}
		}
	}
}
