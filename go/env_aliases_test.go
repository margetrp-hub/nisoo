package main

import (
	"testing"
)

func TestNisooEnvAliasPrecedenceAndEmptyOverride(t *testing.T) {
	t.Setenv("ERDAI_MODEL_API_KEY", "legacy-secret-1")
	val, src, deprecated, conflict := nisooEnvDetail("MODEL_API_KEY")
	if val != "legacy-secret-1" || src != "ERDAI_MODEL_API_KEY" || !deprecated || conflict {
		t.Fatalf("expected legacy fallback, got val=%q src=%q dep=%v conflict=%v", val, src, deprecated, conflict)
	}

	// Explicit empty NISOO_ must NOT fall back to legacy ERDAI_.
	t.Setenv("NISOO_MODEL_API_KEY", "")
	val, src, deprecated, conflict = nisooEnvDetail("MODEL_API_KEY")
	if val != "" || src != "NISOO_MODEL_API_KEY" || deprecated || conflict {
		t.Fatalf("explicit empty NISOO_ leaked legacy secret: val=%q src=%q dep=%v conflict=%v", val, src, deprecated, conflict)
	}

	// Matching values do not conflict.
	t.Setenv("NISOO_MODEL_API_KEY", "legacy-secret-1")
	val, src, deprecated, conflict = nisooEnvDetail("MODEL_API_KEY")
	if val != "legacy-secret-1" || src != "NISOO_MODEL_API_KEY" || deprecated || conflict {
		t.Fatalf("matching values should not conflict: val=%q src=%q dep=%v conflict=%v", val, src, deprecated, conflict)
	}

	// Divergent values on sensitive key trigger conflict & block credential lookup.
	t.Setenv("NISOO_MODEL_API_KEY", "new-secret-2")
	val, src, deprecated, conflict = nisooEnvDetail("MODEL_API_KEY")
	if val != "new-secret-2" || src != "NISOO_MODEL_API_KEY" || deprecated || !conflict {
		t.Fatalf("expected conflict on divergent values, got val=%q src=%q dep=%v conflict=%v", val, src, deprecated, conflict)
	}
	if !nisooSensitiveEnvBlocked("MODEL_API_KEY") {
		t.Fatalf("expected sensitive env conflict to be flagged as blocked")
	}
	if got := lookupCredentialEnv("ERDAI_MODEL_API_KEY"); got != "" {
		t.Fatalf("expected blocked sensitive credential lookup to return empty, got %q", got)
	}
}

func TestCollectNisooEnvDiagnosticsHidesValues(t *testing.T) {
	t.Setenv("ERDAI_VOICE_API_KEY", "super-secret-voice-999")
	t.Setenv("NISOO_EDITION", "lite")
	t.Setenv("ERDAI_EDITION", "pro")
	t.Setenv("ERDAI_CENTRAL_POINTS_TOKEN", "retired-points-tok")

	diag := collectNisooEnvDiagnostics()
	if len(diag.DeprecatedKeys) == 0 {
		t.Fatalf("expected deprecated keys to be reported")
	}
	foundRetired := false
	for _, k := range diag.RetiredIgnored {
		if k == "ERDAI_CENTRAL_POINTS_TOKEN" {
			foundRetired = true
		}
	}
	if !foundRetired {
		t.Fatalf("expected ERDAI_CENTRAL_POINTS_TOKEN in retiredIgnored, got %v", diag.RetiredIgnored)
	}
}
