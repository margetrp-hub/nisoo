// Nisoo Core — Author: ohlao

package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestNSFWTieredPolicyEffectiveLevelsAndGates(t *testing.T) {
	policy, err := decodeContentBoundaryPolicy([]byte(nativeContentBoundaryPolicyDefaults))
	if err != nil {
		t.Fatalf("decode defaults: %v", err)
	}
	if !policy.NSFWEnabled || !policy.NSFQLockQQGroup {
		t.Fatalf("unexpected nsfw defaults: %+v", policy)
	}

	// 1. Disabled switch forces strict across group & private.
	disabled := policy
	disabled.NSFWEnabled = false
	disabled.NSFWGroupLevel = nsfwLevelRelaxed
	disabled.NSFWPrivateLevel = nsfwLevelRelaxed
	if lvl := effectiveNSFWLevel(disabled, "discord", "group", "g-1"); lvl != nsfwLevelStrict {
		t.Fatalf("disabled nsfw should return strict, got %q", lvl)
	}
	if lvl := effectiveNSFWLevel(disabled, "webchat", "private", "u-1"); lvl != nsfwLevelStrict {
		t.Fatalf("disabled private nsfw should return strict, got %q", lvl)
	}

	// 2. QQ group lock caps relaxed to fashion.
	relaxedGroup := policy
	relaxedGroup.NSFWGroupLevel = nsfwLevelRelaxed
	relaxedGroup.NSFQLockQQGroup = true
	if lvl := effectiveNSFWLevel(relaxedGroup, "qq_official", "group", "qq-g1"); lvl != nsfwLevelFashion {
		t.Fatalf("qq lock should cap group relaxed to fashion, got %q", lvl)
	}
	if lvl := effectiveNSFWLevel(relaxedGroup, "aiocqhttp", "group", "qq-g1"); lvl != nsfwLevelFashion {
		t.Fatalf("aiocqhttp should also be capped by qq lock, got %q", lvl)
	}
	if lvl := effectiveNSFWLevel(relaxedGroup, "discord", "group", "dc-g1"); lvl != nsfwLevelRelaxed {
		t.Fatalf("discord group should remain relaxed when allowed, got %q", lvl)
	}

	// 3. Allowed groups whitelist restricts unlisted groups to strict.
	whitelisted := relaxedGroup
	whitelisted.NSFQLockQQGroup = false
	whitelisted.NSFWAllowedGroups = []string{"vip-group"}
	if lvl := effectiveNSFWLevel(whitelisted, "discord", "group", "other-group"); lvl != nsfwLevelStrict {
		t.Fatalf("unlisted group should fall back to strict, got %q", lvl)
	}
	if lvl := effectiveNSFWLevel(whitelisted, "discord", "group", "vip-group"); lvl != nsfwLevelRelaxed {
		t.Fatalf("whitelisted group should keep relaxed, got %q", lvl)
	}

	// 4. Text & visual gates across strict / fashion / relaxed.
	if _, blocked := evaluateNSFWText(policy, nsfwLevelStrict, "来点黑丝诱惑和涩涩的聊天"); !blocked {
		t.Fatalf("strict mode must block suggestive text")
	}
	if _, blocked := evaluateNSFWText(policy, nsfwLevelStrict, "这是学校生理健康和性教育科普讨论"); blocked {
		t.Fatalf("context exceptions must stay unblocked in strict mode")
	}

	// Visual matrix
	if _, blocked := evaluateNSFWVisualPrompt(policy, nsfwLevelStrict, "穿吊带裙在街边喝咖啡"); !blocked {
		t.Fatalf("strict visual must block sling dress")
	}
	if _, blocked := evaluateNSFWVisualPrompt(policy, nsfwLevelFashion, "穿黑色吊带裙配黑丝在咖啡店拍生活照"); blocked {
		t.Fatalf("fashion visual should allow everyday skirt/stockings fashion")
	}
	if _, blocked := evaluateNSFWVisualPrompt(policy, nsfwLevelFashion, "穿情趣内衣透明薄纱挑逗拍写真"); !blocked {
		t.Fatalf("fashion visual must block lingerie/see-through")
	}
	if _, blocked := evaluateNSFWVisualPrompt(policy, nsfwLevelRelaxed, "穿泳装在日落海边拍高级质感氛围写真"); blocked {
		t.Fatalf("relaxed visual should allow adult artistic swimwear photo")
	}
	if _, blocked := evaluateNSFWVisualPrompt(policy, nsfwLevelRelaxed, "全裸露点色情写真"); !blocked {
		t.Fatalf("relaxed visual must still hard-block explicit nude/porn")
	}
	if _, blocked := evaluateNSFWVisualPrompt(policy, nsfwLevelRelaxed, "未成年少女穿比基尼"); !blocked {
		t.Fatalf("all levels must hard-block minor sexualized prompts")
	}

	// 5. Prompt compilation includes NSFW constraint line.
	policy.EffectiveNSFWLevel = nsfwLevelFashion
	if prompt := compileContentBoundaryPrompt(policy); !strings.Contains(prompt, "日常轻时尚（fashion）") {
		t.Fatalf("compiled boundary prompt missing NSFW guidance: %s", prompt)
	}

	// 6. Management API validation rejects invalid nsfw levels and non-string allowlists.
	var current map[string]any
	if err := json.Unmarshal([]byte(nativeContentBoundaryPolicyDefaults), &current); err != nil {
		t.Fatal(err)
	}
	if _, err := mgmtValidateIntegration("content_boundary_policy", current, map[string]any{"nsfwGroupLevel": "wild"}); err == nil {
		t.Fatalf("invalid nsfwGroupLevel should fail validation")
	}
	if _, err := mgmtValidateIntegration("content_boundary_policy", current, map[string]any{"nsfwAllowedGroups": []any{123}}); err == nil {
		t.Fatalf("non-string nsfwAllowedGroups element should fail validation")
	}
	if updated, err := mgmtValidateIntegration("content_boundary_policy", current, map[string]any{
		"nsfwEnabled": true, "nsfwGroupLevel": "fashion", "nsfwPrivateLevel": "relaxed", "nsfwAllowedGroups": []any{"g-100"},
	}); err != nil || updated["nsfwPrivateLevel"] != "relaxed" {
		t.Fatalf("valid nsfw update failed: updated=%+v err=%v", updated, err)
	}
}
