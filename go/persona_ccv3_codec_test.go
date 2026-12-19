package main

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWorldbookSelectiveLogicAndScanDepth(t *testing.T) {
	t.Parallel()

	andAll := nativeWorldbookEntry{
		Enabled: true, Keys: []string{"奶茶"}, Selective: true,
		SecondaryKeys: []string{"三分糖", "去冰"}, SelectiveLogic: "and_all",
	}
	if nativeWorldbookMatches(andAll, "我要喝奶茶三分糖") {
		t.Fatal("and_all matched when one secondary key was missing")
	}
	if !nativeWorldbookMatches(andAll, "我要喝奶茶三分糖去冰") {
		t.Fatal("and_all failed when all secondary keys were present")
	}

	notAny := nativeWorldbookEntry{
		Enabled: true, Keys: []string{"咖啡"}, Selective: true,
		SecondaryKeys: []string{"加糖", "奶精"}, SelectiveLogic: "not_any",
	}
	if nativeWorldbookMatches(notAny, "点一杯咖啡加糖") {
		t.Fatal("not_any matched despite forbidden secondary key")
	}
	if !nativeWorldbookMatches(notAny, "点一杯冰美式咖啡") {
		t.Fatal("not_any failed on clean match")
	}

	withDepth := nativeWorldbookEntry{
		Enabled: true, Keys: []string{"红围巾"}, ScanDepth: 2,
	}
	if nativeWorldbookMatchesWithHistory(withDepth, "帮我拍一张", []string{"昨天聊天气", "今天早上", "我刚买咖啡"}) {
		t.Fatal("matched outside scan_depth window")
	}
	if !nativeWorldbookMatchesWithHistory(withDepth, "帮我拍一张", []string{"昨天聊天气", "我戴上了红围巾", "准备出门"}) {
		t.Fatal("expected match inside scan_depth=2 history")
	}
}

func TestCCv3PersonaCardPNGRoundTripAndAPI(t *testing.T) {
	rt := newIdleRuntime(t)
	defer rt.Close()
	rt.adminToken = managementAdminToken

	// Build a sample CCv3 JSON payload and embed it inside a real PNG.
	sampleCard := ccv3CharacterCard{
		Spec:        "chara_card_v3",
		SpecVersion: "3.0",
		Data: ccv3CardData{
			Name:                    "测试云朵",
			Description:             "爱写代码也爱喝乌龙茶的元气少女",
			Personality:             "直爽、护短",
			Scenario:                "深夜写代码的桌边陪伴",
			FirstMes:                "嘿，刚泡好乌龙茶，一起收尾吧！",
			SystemPrompt:            "保持自然口语，不用客服腔。",
			PostHistoryInstructions: "每轮不超过两段气泡。",
			Creator:                 "ohlao",
			CharacterVersion:        "3.1",
			Tags:                    []string{"元气", "陪伴"},
			CharacterBook: &ccv3CharacterBook{
				Name:      "云朵设定集",
				ScanDepth: 3,
				Entries: []ccv3LoreEntry{
					{
						Keys:           []string{"乌龙茶"},
						SecondaryKeys:  []string{"半糖"},
						Selective:      true,
						SelectiveLogic: "and_all",
						Comment:        "乌龙茶偏好",
						Content:        "云朵最喜欢喝三分糖乌龙茶，半糖会嫌腻。",
						Position:       "after_char",
					},
				},
			},
		},
	}
	v3Bytes, _ := json.Marshal(sampleCard)
	pngCard, err := embedCardJSONIntoPNG(tinyValidPNG, v3Bytes, v3Bytes)
	if err != nil {
		t.Fatalf("embedCardJSONIntoPNG: %v", err)
	}

	// 1. Preview upload via multipart /api/v1/personas/import-card?preview=1
	var bodyBuf bytes.Buffer
	mw := multipart.NewWriter(&bodyBuf)
	fw, err := mw.CreateFormFile("file", "yunduo.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(fw, bytes.NewReader(pngCard)); err != nil {
		t.Fatal(err)
	}
	_ = mw.Close()

	reqPrev := httptest.NewRequest(http.MethodPost, "/api/v1/personas/import-card?preview=1&namespace=default", bytes.NewReader(bodyBuf.Bytes()))
	reqPrev.Header.Set("Content-Type", mw.FormDataContentType())
	reqPrev.Header.Set(adminTokenHeader, managementAdminToken)
	recPrev := httptest.NewRecorder()
	if !rt.handleCoreConfig(recPrev, reqPrev, "/api/v1/personas/import-card") || recPrev.Code != http.StatusOK {
		t.Fatalf("preview import failed: %d %s", recPrev.Code, recPrev.Body.String())
	}
	if !strings.Contains(recPrev.Body.String(), "测试云朵") || !strings.Contains(recPrev.Body.String(), `"worldbookCount":1`) {
		t.Fatalf("unexpected preview payload: %s", recPrev.Body.String())
	}

	// 2. Actual import creates persona + worldbook entry
	var bodyBuf2 bytes.Buffer
	mw2 := multipart.NewWriter(&bodyBuf2)
	fw2, _ := mw2.CreateFormFile("file", "yunduo.png")
	_, _ = io.Copy(fw2, bytes.NewReader(pngCard))
	_ = mw2.Close()

	reqImp := httptest.NewRequest(http.MethodPost, "/api/v1/personas/import-card?namespace=default", bytes.NewReader(bodyBuf2.Bytes()))
	reqImp.Header.Set("Content-Type", mw2.FormDataContentType())
	reqImp.Header.Set(adminTokenHeader, managementAdminToken)
	recImp := httptest.NewRecorder()
	if !rt.handleCoreConfig(recImp, reqImp, "/api/v1/personas/import-card") || recImp.Code != http.StatusCreated {
		t.Fatalf("actual import failed: %d %s", recImp.Code, recImp.Body.String())
	}
	var impResp struct {
		Data struct {
			Persona        nativePersona `json:"persona"`
			WorldbookCount int           `json:"worldbookCount"`
		} `json:"data"`
	}
	if err := json.Unmarshal(recImp.Body.Bytes(), &impResp); err != nil || impResp.Data.Persona.ID == "" || impResp.Data.WorldbookCount != 1 {
		t.Fatalf("decode imported card failed: %v %s", err, recImp.Body.String())
	}

	// 3. Export back as PNG and verify round-trip decode preserves fields and worldbook logic.
	reqExp := httptest.NewRequest(http.MethodGet, "/api/v1/personas/"+impResp.Data.Persona.ID+"/export-card?format=png&namespace=default", nil)
	recExp := httptest.NewRecorder()
	if !rt.handleCoreConfig(recExp, reqExp, "/api/v1/personas/"+impResp.Data.Persona.ID+"/export-card") || recExp.Code != http.StatusOK {
		t.Fatalf("export PNG failed: %d %s", recExp.Code, recExp.Body.String())
	}
	decoded, err := decodePersonaCardBytes(recExp.Body.Bytes(), "export.png")
	if err != nil {
		t.Fatalf("re-decode exported PNG failed: %v", err)
	}
	if decoded.Persona.Name != "测试云朵" || decoded.WorldbookCount != 1 || decoded.Worldbook[0].SelectiveLogic != "and_all" || decoded.Worldbook[0].ScanDepth != 3 {
		t.Fatalf("round-trip mismatch: %+v", decoded)
	}

	// 4. Reject invalid signature / oversized mock
	if _, err := decodePersonaCardBytes([]byte("not a valid json or png"), "bad.png"); err == nil {
		t.Fatal("expected error for malformed card payload")
	}
}
