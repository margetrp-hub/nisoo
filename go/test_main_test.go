package main

import (
	"os"
	"testing"
)

// TestMain opts historical Go unit-test fixtures into legacy persona fixtures when
// NISOO_SEED_LEGACY_IDOLS is not explicitly set. Production binaries NEVER set this
// variable, and TestCleanFreshDatabaseSeedsZeroLegacyIdols explicitly verifies the
// unset production default seeds zero legacy idols.
func TestMain(m *testing.M) {
	if _, ok := os.LookupEnv("NISOO_SEED_LEGACY_IDOLS"); !ok {
		_ = os.Setenv("NISOO_SEED_LEGACY_IDOLS", "1")
	}
	os.Exit(m.Run())
}
