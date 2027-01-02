package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestMusePromptCatalogLoadsAndMatchesMITCounts(t *testing.T) {
	t.Parallel()
	cat, err := loadMusePromptCatalog()
	if err != nil {
		t.Fatalf("loadMusePromptCatalog: %v", err)
	}
	if cat.License != "MIT" {
		t.Fatalf("license = %q, want MIT", cat.License)
	}
	if len(cat.Prompts) != 126 || cat.Counts.Prompts != 126 {
		t.Fatalf("prompts len=%d counts=%+v, want 126", len(cat.Prompts), cat.Counts)
	}
	if cat.Counts.Videos != 115 || cat.Counts.Images != 11 || len(cat.Topics) != 9 {
		t.Fatalf("unexpected catalog counts=%+v topics=%d", cat.Counts, len(cat.Topics))
	}
	item, ok := lookupMusePromptBySlug("boyfriend-pov")
	if !ok {
		t.Fatal("expected boyfriend-pov prompt in catalog")
	}
	if item.Kind != "video" || strings.TrimSpace(item.PromptZh) == "" || strings.TrimSpace(item.PromptEn) == "" {
		t.Fatalf("unexpected boyfriend-pov item: %+v", item)
	}
}

func TestMusePromptsHTTPListDetailCompileAndImportScene(t *testing.T) {
	rt := newIdleRuntime(t)
	rt.adminToken = testAdminToken

	// 1. List with topic & kind filters
	resp := nativeConfigRequest(t, rt, http.MethodGet, "/api/v1/muse-prompts?topic=boyfriend-pov-video&limit=50", nil, "admin")
	if resp.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/muse-prompts status=%d body=%s", resp.Code, resp.Body.String())
	}
	var listEnv struct {
		Data struct {
			Items   []musePromptSummary `json:"items"`
			Total   int                 `json:"total"`
			Topics  []musePromptTopic   `json:"topics"`
			License string              `json:"license"`
		} `json:"data"`
	}
	if err := json.Unmarshal(resp.Body.Bytes(), &listEnv); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if listEnv.Data.Total != 18 || len(listEnv.Data.Items) != 18 || listEnv.Data.License != "MIT" {
		t.Fatalf("boyfriend-pov-video total=%d len=%d license=%q", listEnv.Data.Total, len(listEnv.Data.Items), listEnv.Data.License)
	}

	imgResp := nativeConfigRequest(t, rt, http.MethodGet, "/api/v1/muse-prompts?kind=image", nil, "admin")
	if imgResp.Code != http.StatusOK || !strings.Contains(imgResp.Body.String(), `"total":11`) {
		t.Fatalf("image filter failed: code=%d body=%s", imgResp.Code, imgResp.Body.String())
	}

	// 2. Detail endpoint
	detailResp := nativeConfigRequest(t, rt, http.MethodGet, "/api/v1/muse-prompts/boyfriend-pov", nil, "admin")
	if detailResp.Code != http.StatusOK || !strings.Contains(detailResp.Body.String(), `"slug":"boyfriend-pov"`) {
		t.Fatalf("detail failed: code=%d body=%s", detailResp.Code, detailResp.Body.String())
	}

	// 3. Compile endpoint requires admin auth on POST
	unauthResp := nativeConfigRequest(t, rt, http.MethodPost, "/api/v1/muse-prompts/boyfriend-pov/compile", map[string]any{}, "")
	if unauthResp.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without admin token, got %d", unauthResp.Code)
	}

	// Seed a persona & compile for Muse 2.0 vs Grok 4KB budget
	compileResp := nativeConfigRequest(t, rt, http.MethodPost, "/api/v1/muse-prompts/window-light-extreme-closeup-gaze-and-blinks/compile", map[string]any{
		"personaId":   "none",
		"lang":        "zh",
		"targetModel": "muse-video-2.0",
		"userPrompt":  "傍晚室内窗边",
	}, "admin")
	if compileResp.Code != http.StatusOK {
		t.Fatalf("compile muse-video-2.0 failed: code=%d body=%s", compileResp.Code, compileResp.Body.String())
	}
	var museCompiled struct {
		Data musePromptCompileResult `json:"data"`
	}
	if err := json.Unmarshal(compileResp.Body.Bytes(), &museCompiled); err != nil {
		t.Fatalf("decode compile: %v", err)
	}
	if museCompiled.Data.PromptBudgetBytes != maxMuseVideoPromptBytes || museCompiled.Data.PromptBytes <= maxVideoPromptBytes {
		t.Fatalf("expected long Muse prompt preserved under 16KB budget, got bytes=%d budget=%d", museCompiled.Data.PromptBytes, museCompiled.Data.PromptBudgetBytes)
	}

	grokCompileResp := nativeConfigRequest(t, rt, http.MethodPost, "/api/v1/muse-prompts/window-light-extreme-closeup-gaze-and-blinks/compile", map[string]any{
		"personaId":   "none",
		"lang":        "zh",
		"targetModel": "grok-imagine-video",
	}, "admin")
	if grokCompileResp.Code != http.StatusOK {
		t.Fatalf("compile grok failed: code=%d body=%s", grokCompileResp.Code, grokCompileResp.Body.String())
	}
	var grokCompiled struct {
		Data musePromptCompileResult `json:"data"`
	}
	if err := json.Unmarshal(grokCompileResp.Body.Bytes(), &grokCompiled); err != nil {
		t.Fatalf("decode grok compile: %v", err)
	}
	if !grokCompiled.Data.Truncated || grokCompiled.Data.PromptBytes > maxVideoPromptBytes {
		t.Fatalf("expected Grok 4KB fit truncation, got bytes=%d truncated=%v", grokCompiled.Data.PromptBytes, grokCompiled.Data.Truncated)
	}

	// 4. Import into visual_scenes idempotently
	importResp := nativeConfigRequest(t, rt, http.MethodPost, "/api/v1/muse-prompts/boyfriend-pov/import-scene", map[string]any{
		"category":   "solo",
		"personaIds": []string{"doubao"},
		"priority":   91,
	}, "admin")
	if importResp.Code != http.StatusCreated {
		t.Fatalf("import-scene status=%d body=%s", importResp.Code, importResp.Body.String())
	}
	if !strings.Contains(importResp.Body.String(), `"id":"scene-muse-boyfriend-pov"`) {
		t.Fatalf("unexpected imported scene body=%s", importResp.Body.String())
	}
	repeatResp := nativeConfigRequest(t, rt, http.MethodPost, "/api/v1/muse-prompts/boyfriend-pov/import-scene", map[string]any{}, "admin")
	if repeatResp.Code != http.StatusOK || !strings.Contains(repeatResp.Body.String(), `"alreadyImported":true`) {
		t.Fatalf("expected idempotent alreadyImported=true, got code=%d body=%s", repeatResp.Code, repeatResp.Body.String())
	}
}

func TestParseExplicitMusePromptSlugAndCompileBudget(t *testing.T) {
	t.Parallel()
	slug, rest := parseExplicitMusePromptSlug("[muse:boyfriend-pov] 傍晚江边拍一段10秒竖屏")
	if slug != "boyfriend-pov" || rest != "傍晚江边拍一段10秒竖屏" {
		t.Fatalf("parseExplicitMusePromptSlug = (%q, %q)", slug, rest)
	}
	if s2, r2 := parseExplicitMusePromptSlug("普通自拍照片"); s2 != "" || r2 != "普通自拍照片" {
		t.Fatalf("ordinary prompt should not match muse slug: (%q, %q)", s2, r2)
	}
	if s3, _ := parseExplicitMusePromptSlug("[muse:unknown-nonexistent-slug] 拍一段"); s3 != "" {
		t.Fatalf("unknown slug should not match, got %q", s3)
	}

	plan := visualGenerationPlan{
		MediaType:      "video",
		AppearanceID:   "lib-1",
		Identity:       "成年东亚少女，柔和鹅蛋脸，深棕短发",
		UserPrompt:     "傍晚江边走一走",
		MusePromptSlug: "window-light-extreme-closeup-gaze-and-blinks",
	}
	compiled, err := compileVisualGenerationPromptForBudget(plan, "", maxMuseVideoPromptBytes)
	if err != nil {
		t.Fatalf("compileVisualGenerationPromptForBudget: %v", err)
	}
	if !strings.Contains(compiled, "套用 Muse 导演模板") || !strings.Contains(compiled, "身份锚点") {
		t.Fatalf("compiled prompt missing Muse block or identity anchor")
	}
	if len([]byte(compiled)) <= maxVideoPromptBytes || len([]byte(compiled)) > maxMuseVideoPromptBytes {
		t.Fatalf("expected Muse compiled prompt between 4KB and 16KB, got %d bytes", len([]byte(compiled)))
	}
}
