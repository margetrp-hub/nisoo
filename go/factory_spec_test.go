package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestInspectProjectFactoryParsesRolesWorkflowsAndNineRows(t *testing.T) {
	root := t.TempDir()
	mustWrite := func(rel, content string) {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	mustWrite("AGENTS.md", "# Rules\n## Principles\nAsk first before deleting production data. Run go test to verify.\n")
	mustWrite(".mcp.json", `{"mcpServers":{}}`)
	mustWrite("factory/factory.json", `{"name":"demo-factory","standard":"openfactory/v1"}`)
	mustWrite("factory/roles/builder.md", "# Builder\nImplements scoped changes inside a worktree.\n")
	mustWrite("factory/roles/reviewer.md", "# Reviewer\nReviews diffs read-only before merge.\n")
	mustWrite("factory/workflows/feature.md", `# Feature Delivery

## Build
- By: builder
- Next: review

## Review
- By: reviewer
- Next: build, when findings remain
- Next: merge, when clean

## Merge
- By: lead
- Asks: the person, before it goes live
`)
	mustWrite(".github/workflows/ci.yml", "on:\n  schedule:\n    - cron: '0 4 * * 1'\njobs:\n  test:\n    runs-on: ubuntu-latest\n")

	rep := InspectProjectFactory(root)
	if !rep.Detected {
		t.Fatal("expected factory detected=true")
	}
	if rep.Name != "demo-factory" || len(rep.Roles) != 2 || len(rep.Workflows) != 1 {
		t.Fatalf("unexpected parsed metadata: %+v", rep)
	}
	if !rep.RequiresSecondReview || rep.DefaultReviewerRole != "reviewer" {
		t.Fatalf("expected RequiresSecondReview=true reviewer, got %+v", rep)
	}
	if rep.TotalCount != 9 || rep.PassedCount < 7 {
		t.Fatalf("expected 9 audit rows with >=7 passing, got %d/%d (%+v)", rep.PassedCount, rep.TotalCount, rep.Rows)
	}
}

func TestReadOpenFactoryUsageSnapshotsLoadsValidJSONAndIgnoresBadFiles(t *testing.T) {
	home := t.TempDir()
	t.Setenv("OPENFACTORY_HOME", home)
	usageDir := filepath.Join(home, "usage")
	if err := os.MkdirAll(usageDir, 0o755); err != nil {
		t.Fatal(err)
	}
	good := `{"version":1,"incomplete":false,"days":[{"day":"2099-01-01","model":"claude-opus","project":"nisoo","input":1200,"cached":300,"output":500}]}`
	if err := os.WriteFile(filepath.Join(usageDir, "claude-work.json"), []byte(good), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(usageDir, "broken.json"), []byte(`{bad`), 0o644); err != nil {
		t.Fatal(err)
	}

	got := readOpenFactoryUsageSnapshots()
	if len(got) != 1 {
		t.Fatalf("expected 1 valid snapshot, got %+v", got)
	}
	if got[0].Name != "claude-work" || got[0].Tokens7d != 2000 || got[0].LastModel != "claude-opus" {
		t.Fatalf("unexpected snapshot: %+v", got[0])
	}
}
