package main

import (
	"testing"
)

func TestNormalizePartyPersonaOrderWithMention(t *testing.T) {
	ids := []string{"doubao", "party_rational", "party_spark", "doubao", "extra", "fifth"}
	ordered := normalizePartyPersonaOrder(ids, "这个问题先请 @林墨 说说看法，再听听 @小葵", func(id string) string {
		if p, ok := builtinPartyProfiles[id]; ok {
			return p.Name
		}
		if id == "doubao" {
			return "阿栖"
		}
		return id
	})
	if len(ordered) != 4 {
		t.Fatalf("expected deduplicated cap at 4 personas, got %+v", ordered)
	}
	if ordered[0] != "party_rational" {
		t.Fatalf("expected mentioned @林墨 (party_rational) first, got %+v", ordered)
	}
}

func TestResolvePartyPersonaMetaBuiltins(t *testing.T) {
	rt := newCompleteManagementRuntime(t)
	id, name, prompt, voice, inDB := rt.resolvePartyPersonaMeta("party_spark")
	if id != "party_spark" || name == "" || prompt == "" || voice != "zh-CN-XiaoxiaoNeural" || inDB {
		t.Fatalf("unexpected builtin meta: id=%s name=%s voice=%s inDB=%v", id, name, voice, inDB)
	}
	id2, name2, _, _, inDB2 := rt.resolvePartyPersonaMeta("doubao")
	if id2 != "doubao" || name2 == "" || !inDB2 {
		t.Fatalf("expected doubao persona from seeded DB, got id=%s name=%s inDB=%v", id2, name2, inDB2)
	}
}
