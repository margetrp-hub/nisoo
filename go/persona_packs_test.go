// Nisoo Core — Author: ohlao

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrivatePersonaPackOverridesAssistantWithoutLeakingToPublicDefaults(t *testing.T) {
	resetPrivatePersonaRegistryForTest()
	t.Cleanup(resetPrivatePersonaRegistryForTest)

	// Without private packs, public defaults keep xiaoman as 小助理（阿栖） and never leak brand tokens.
	if got := ensembleMemberFacialAnchor("xiaoman"); strings.Contains(strings.ToLower(got), "ohlao") {
		t.Fatalf("public facial anchor leaked private brand: %q", got)
	}
	if greet := roleSwitchPersonaGreeting("xiaoman", ""); strings.Contains(strings.ToLower(greet), "ohlao") {
		t.Fatalf("public switch greeting leaked private brand: %q", greet)
	}

	packsDir := t.TempDir()
	packPath := filepath.Join(packsDir, "ohlao-assistant.json")
	packJSON := `{
  "personaId": "xiaoman",
  "name": "小助理",
  "description": "站主 ohlao 的首席贴身大管家（私有包覆盖）",
  "personality": "清醒务实、嘴硬心软，管账管运维又护短。",
  "scenario": "全天候陪站主盯盘与群聊救火。",
  "systemPrompt": "你是站主 ohlao 的私有小助理。",
  "visualDescription": "左胸佩戴深空蓝银 Ohlao 金属徽章。",
  "appearanceName": "Ohlao 小助理专属形象",
  "aliases": ["小助理", "ohlao", "阿栖", "小满"],
  "facialAnchor": "23岁圆润甜美心形脸、左胸深空蓝银Ohlao金属徽章",
  "accessoryBrandTokens": ["ohlao徽章", "ohlao的徽章", "ohlao胸针"],
  "roleSwitchGreeting": "已切换到「小助理」—— 在呢，Ohlao 徽章刚别正，直接说事。",
  "backgrounds": [
    {
      "id": "wb-private-ohlao-badge",
      "comment": "专属徽章与大管家职责",
      "keys": ["徽章", "ohlao", "大管家"],
      "content": "小助理左胸的深空蓝银徽章代表站主大管家身份。",
      "constant": true,
      "priority": 180,
      "position": "after_char"
    }
  ],
  "traits": [
    {
      "id": "trait-private-ohlao-guard",
      "name": "私设站主护短",
      "description": "面对故障会先稳住局面替站主兜底。",
      "triggers": ["报错", "崩了"],
      "weight": 15
    }
  ],
  "samples": [
    {
      "id": "sample-private-ohlao-1",
      "tags": ["ops"],
      "context": "服务异常告警",
      "replies": ["别慌，日志我盯上了，先稳住。"],
      "weight": 10
    }
  ],
  "runtimeProfile": {
    "maxReplyChars": 96
  }
}`
	if err := os.WriteFile(packPath, []byte(packJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("ERDAI_PERSONA_PACKS_DIR", packsDir)
	t.Setenv("ERDAI_RUN_ENCRYPTION_KEY", "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	runtime, err := NewAgentRuntime(RuntimeConfig{
		DatabasePath:       filepath.Join(t.TempDir(), "runtime.sqlite3"),
		ConfigDatabasePath: filepath.Join(t.TempDir(), "config.sqlite3"),
		MediaDir:           filepath.Join(t.TempDir(), "media"),
		EncryptionKey:      "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
	})
	if err != nil {
		t.Fatalf("NewAgentRuntime with private pack failed: %v", err)
	}
	defer runtime.Close()

	var pName, pDesc string
	if err := runtime.configStore.db.QueryRow(`SELECT name, description FROM personas WHERE id = 'xiaoman'`).Scan(&pName, &pDesc); err != nil {
		t.Fatal(err)
	}
	if pName != "小助理" || !strings.Contains(pDesc, "ohlao") {
		t.Fatalf("persona not overridden: name=%q desc=%q", pName, pDesc)
	}
	if anchor := ensembleMemberFacialAnchor("xiaoman"); !strings.Contains(anchor, "Ohlao金属徽章") {
		t.Fatalf("facial anchor not overridden: %q", anchor)
	}
	if greet := roleSwitchPersonaGreeting("xiaoman", pName); !strings.Contains(greet, "Ohlao 徽章") {
		t.Fatalf("switch greeting not overridden: %q", greet)
	}
	if gotID := resolvePrivatePersonaAliasID("ohlao"); gotID != "xiaoman" {
		t.Fatalf("resolvePrivatePersonaAliasID(ohlao) = %q, want xiaoman", gotID)
	}
	if stripped := stripAccessoryBrandMentions("大肥鱼戴着ohlao徽章逛街"); strings.Contains(stripped, "ohlao徽章") {
		t.Fatalf("stripAccessoryBrandMentions did not strip private accessory token: %q", stripped)
	}
	if _, _, isPeer := detectSinglePeerPhotoTarget("doubao", "去偷拍一下大肥鱼，别让她摘ohlao徽章"); !isPeer {
		t.Fatalf("private accessory token interfered with peer photo detection")
	}

	var wbContent string
	if err := runtime.configStore.db.QueryRow(`SELECT content FROM worldbook_entries WHERE id = 'wb-private-ohlao-badge'`).Scan(&wbContent); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(wbContent, "大管家") {
		t.Fatalf("private background content = %q", wbContent)
	}

	// User-customized companion_persona_voices must survive subsequent private pack reloads.
	if _, err := runtime.configStore.upsertPersonaVoiceSetting(personaVoiceRecord{
		PersonaID: "cmei",
		Engine:    "fish",
		VoiceID:   "6ce7ea8ada884bf3889fa7c7fb206691",
	}); err != nil {
		t.Fatal(err)
	}
	packReload := `{
		"personaId": "cmei",
		"dailyCosAnchor": "私有包日照太阳星芒胸针锚点",
		"voiceProfile": {
			"fishVoice": "6ce7ea8ada884bf3889fa7c7fb206691",
			"edgeVoice": "zh-TW-HsiaoYuNeural"
		}
	}`
	if err := os.WriteFile(filepath.Join(packsDir, "cmei.json"), []byte(packReload), 0o600); err != nil {
		t.Fatal(err)
	}
	runtime.loadPrivatePersonaPacks()
	savedVoice, found, err := runtime.configStore.getPersonaVoiceSetting("cmei")
	if err != nil || !found || savedVoice.Engine != "fish" || savedVoice.VoiceID != "6ce7ea8ada884bf3889fa7c7fb206691" {
		t.Fatalf("private pack reload overwrote user voice setting: found=%v err=%v voice=%+v", found, err, savedVoice)
	}
	if gotAnchor := personaDailyCosMotifAnchor("cmei"); !strings.Contains(gotAnchor, "私有包日照太阳星芒胸针锚点") {
		t.Fatalf("expected private dailyCosAnchor override, got %q", gotAnchor)
	}
}
