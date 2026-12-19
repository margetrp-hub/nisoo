package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVisualScenesSeedCRUDAndPersonaFiltering(t *testing.T) {
	rt := newIdleRuntime(t)
	rt.adminToken = testAdminToken

	// 1. 验证默认初始化 16 个高质感独立场景
	listResp := nativeConfigRequest(t, rt, http.MethodGet, "/api/v1/visual-scenes", nil, "admin")
	if listResp.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/visual-scenes status = %d, body = %s", listResp.Code, listResp.Body.String())
	}
	var listEnvelope struct {
		Data struct {
			Items []visualSceneRecord `json:"items"`
			Total int                 `json:"total"`
		} `json:"data"`
	}
	if err := json.Unmarshal(listResp.Body.Bytes(), &listEnvelope); err != nil {
		t.Fatalf("unmarshal visual scenes list: %v", err)
	}
	if listEnvelope.Data.Total != 16 || len(listEnvelope.Data.Items) != 16 {
		t.Fatalf("expected 16 seeded visual scenes, got total=%d len=%d", listEnvelope.Data.Total, len(listEnvelope.Data.Items))
	}

	// 2. 创建限定角色 xiaoman 的自定义独立场景
	createResp := nativeConfigRequest(t, rt, http.MethodPost, "/api/v1/visual-scenes", map[string]any{
		"name":         "限定小助理天台休息区",
		"category":     "solo",
		"scenePrompt":  "只给小助理用的都市天台休息露台与冰美式桌面",
		"lightingHint": "晚风温柔金色夕阳光",
		"actionHint":   "手撑下巴自然侧看",
		"cameraHint":   "中近景抓拍",
		"moodHint":     "温柔松弛",
		"tags":         []string{"天台", "限定"},
		"personaIds":   []string{"xiaoman"},
		"enabled":      true,
		"priority":     99,
	}, "admin")
	if createResp.Code != http.StatusCreated {
		t.Fatalf("POST /api/v1/visual-scenes status = %d, body = %s", createResp.Code, createResp.Body.String())
	}
	var createdEnvelope struct {
		Data visualSceneRecord `json:"data"`
	}
	if err := json.Unmarshal(createResp.Body.Bytes(), &createdEnvelope); err != nil {
		t.Fatalf("unmarshal created scene: %v", err)
	}
	sceneID := createdEnvelope.Data.ID
	if sceneID == "" {
		t.Fatalf("expected generated scene ID")
	}

	// 验证角色范围隔离过滤：xiaoman 可见，doubao 不可见
	xiaomanScenes, err := rt.configStore.listActiveVisualScenes("default", "xiaoman", false)
	if err != nil {
		t.Fatalf("listActiveVisualScenes xiaoman: %v", err)
	}
	doubaoScenes, err := rt.configStore.listActiveVisualScenes("default", "doubao", false)
	if err != nil {
		t.Fatalf("listActiveVisualScenes doubao: %v", err)
	}
	foundForXiaoman, foundForDoubao := false, false
	for _, sc := range xiaomanScenes {
		if sc.ID == sceneID {
			foundForXiaoman = true
		}
	}
	for _, sc := range doubaoScenes {
		if sc.ID == sceneID {
			foundForDoubao = true
		}
	}
	if !foundForXiaoman || foundForDoubao {
		t.Fatalf("personaIds scene filtering mismatch: xiaoman=%v doubao=%v", foundForXiaoman, foundForDoubao)
	}

	// GET / PUT / DELETE CRUD 往返
	getResp := nativeConfigRequest(t, rt, http.MethodGet, "/api/v1/visual-scenes/"+sceneID, nil, "admin")
	if getResp.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/visual-scenes/%s status = %d", sceneID, getResp.Code)
	}
	updateResp := nativeConfigRequest(t, rt, http.MethodPut, "/api/v1/visual-scenes/"+sceneID, map[string]any{
		"moodHint": "明快舒展",
		"priority": 90,
	}, "admin")
	if updateResp.Code != http.StatusOK || !strings.Contains(updateResp.Body.String(), "明快舒展") {
		t.Fatalf("PUT /api/v1/visual-scenes/%s status = %d, body = %s", sceneID, updateResp.Code, updateResp.Body.String())
	}
	delResp := nativeConfigRequest(t, rt, http.MethodDelete, "/api/v1/visual-scenes/"+sceneID, nil, "admin")
	if delResp.Code != http.StatusOK {
		t.Fatalf("DELETE /api/v1/visual-scenes/%s status = %d", sceneID, delResp.Code)
	}
}

func TestVisualPlanUsesIndependentScenesAndAntiLeftTiltRules(t *testing.T) {
	rt := newIdleRuntime(t)
	rt.adminToken = testAdminToken
	mediaDir := filepath.Join(t.TempDir(), "media")
	if err := os.MkdirAll(mediaDir, 0o750); err != nil {
		t.Fatal(err)
	}
	rt.mediaDir = mediaDir
	rt.configStore.mediaDir = mediaDir
	seedEnsembleTestRoster(t, rt, mediaDir)
	_, _ = rt.configStore.db.Exec(`DELETE FROM appearance_library_references WHERE id NOT IN ('ref-doubao','ref-dafeiyu','ref-hajimi','ref-cmei','ref-gmei')`)

	// 1. 单人照校验：自带正向 headPose、取自独立场景库且不再注入反向“严禁左歪头”激活词
	soloPlan, err := rt.prepareVisualGeneration(
		context.Background(),
		runRecord{PersonaID: "doubao", ConversationKind: "group", IsMentionBot: true},
		"给我拍一张你的自拍看看",
		"image",
		0,
	)
	if err != nil {
		t.Fatalf("prepareVisualGeneration solo failed: %v", err)
	}
	if strings.TrimSpace(soloPlan.Variables["headPose"]) == "" {
		t.Fatalf("expected non-empty solo headPose variable, got %+v", soloPlan.Variables)
	}
	if strings.TrimSpace(soloPlan.Variables["scene"]) == "" {
		t.Fatalf("expected non-empty solo scene variable from visual_scenes")
	}
	if strings.Contains(soloPlan.Prompt, "严禁照搬参考图中固定向左倾斜的头部角度") {
		t.Fatalf("solo prompt should not inject reverse-activation anti-tilt clause, got prompt:\n%s", soloPlan.Prompt)
	}

	// 2. 合影校验：自带分镜原型(shotType/aspectRatio/headSpread/outfitVariation)，不含反向激活与2x3坐标词
	ensemblePlan, err := rt.prepareVisualGeneration(
		context.Background(),
		runRecord{PersonaID: "doubao", ConversationKind: "group", IsMentionBot: true},
		"给个你们ai女团团照",
		"image",
		0,
	)
	if err != nil {
		t.Fatalf("prepareVisualGeneration ensemble failed: %v", err)
	}
	if strings.TrimSpace(ensemblePlan.Variables["headSpread"]) == "" {
		t.Fatalf("expected non-empty ensemble headSpread variable, got %+v", ensemblePlan.Variables)
	}
	if strings.TrimSpace(ensemblePlan.Variables["outfitVariation"]) == "" {
		t.Fatalf("expected non-empty ensemble outfitVariation variable, got %+v", ensemblePlan.Variables)
	}
	if strings.TrimSpace(ensemblePlan.Variables["shotType"]) == "" || strings.TrimSpace(ensemblePlan.Variables["aspectRatio"]) == "" {
		t.Fatalf("expected non-empty ensemble shotType/aspectRatio, got %+v", ensemblePlan.Variables)
	}
	for _, needle := range []string{
		"本次合影构图与实拍分镜",
		"拍摄形式：",
		"画面互动与布局：",
	} {
		if !strings.Contains(ensemblePlan.Prompt, needle) {
			t.Fatalf("expected ensemble prompt to contain %q, got prompt:\n%s", needle, ensemblePlan.Prompt)
		}
	}
	for _, banned := range []string{
		"严禁集体朝左侧固定歪头",
		"严禁上下排大头贴对齐",
		"严禁全员重复比剪刀手 V",
		"上排从左到右",
	} {
		if strings.Contains(ensemblePlan.Prompt, banned) {
			t.Fatalf("expected ensemble prompt NOT to contain %q, got prompt:\n%s", banned, ensemblePlan.Prompt)
		}
	}

	// 3. 验证禁用其他场景后仅保留 1 条自定义独立场景时，单人与合影优先命中该独立场景
	if _, err := rt.configStore.db.Exec(`UPDATE visual_scenes SET enabled = 0`); err != nil {
		t.Fatalf("disable default visual scenes: %v", err)
	}
	customResp := nativeConfigRequest(t, rt, http.MethodPost, "/api/v1/visual-scenes", map[string]any{
		"name":        "测试专属玻璃廊桥",
		"category":    "both",
		"scenePrompt": "专属测试独立玻璃廊桥夜景，都市蓝调霓虹倒影清晰",
		"enabled":     true,
		"priority":    100,
	}, "admin")
	if customResp.Code != http.StatusCreated {
		t.Fatalf("create custom test scene status = %d, body = %s", customResp.Code, customResp.Body.String())
	}

	customSoloPlan, err := rt.prepareVisualGeneration(
		context.Background(),
		runRecord{PersonaID: "doubao", ConversationKind: "group", IsMentionBot: true},
		"来一张你的生活自拍",
		"image",
		0,
	)
	if err != nil {
		t.Fatalf("prepareVisualGeneration with custom scene failed: %v", err)
	}
	if !strings.Contains(customSoloPlan.Variables["scene"], "专属测试独立玻璃廊桥夜景") ||
		!strings.Contains(customSoloPlan.Prompt, "专属测试独立玻璃廊桥夜景") {
		t.Fatalf("expected solo plan to pick custom visual scene, got scene=%q\nprompt=%s",
			customSoloPlan.Variables["scene"], customSoloPlan.Prompt)
	}
}
