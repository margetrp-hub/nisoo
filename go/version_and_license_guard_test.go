package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestVersionSingleSourceOfTruth guards against version drift between VERSION,
// Go runtime metadata, WebUI, Desktop, Mobile, and release docs.
func TestVersionSingleSourceOfTruth(t *testing.T) {
	t.Parallel()
	repoRoot := filepath.Clean("..")
	rawVersion, err := os.ReadFile(filepath.Join(repoRoot, "VERSION"))
	if err != nil {
		t.Fatalf("read VERSION: %v", err)
	}
	want := strings.TrimSpace(string(rawVersion))
	if want == "" {
		t.Fatal("VERSION file is empty")
	}
	if nisooRuntimeVersion != want {
		t.Fatalf("go/version.go nisooRuntimeVersion=%q != VERSION=%q", nisooRuntimeVersion, want)
	}

	readJSONVersion := func(rel string, extractor func(map[string]any) string) {
		t.Helper()
		b, readErr := os.ReadFile(filepath.Join(repoRoot, rel))
		if readErr != nil {
			t.Fatalf("read %s: %v", rel, readErr)
		}
		var doc map[string]any
		if unmarshalErr := json.Unmarshal(b, &doc); unmarshalErr != nil {
			t.Fatalf("parse %s: %v", rel, unmarshalErr)
		}
		if got := strings.TrimSpace(extractor(doc)); got != want {
			t.Fatalf("%s version=%q != VERSION=%q", rel, got, want)
		}
	}

	readJSONVersion("go/webui/package.json", func(m map[string]any) string {
		v, _ := m["version"].(string)
		return v
	})
	readJSONVersion("mobile/package.json", func(m map[string]any) string {
		v, _ := m["version"].(string)
		return v
	})
	readJSONVersion("desktop-tauri/src-tauri/tauri.conf.json", func(m map[string]any) string {
		v, _ := m["version"].(string)
		return v
	})

	for _, check := range []struct {
		rel      string
		contains string
	}{
		{"CURRENT_RELEASE.md", "runtime_version: " + want},
		{"CURRENT_RELEASE.md", fmt.Sprintf("schema_version: %d", nativeCoreSchemaVersion)},
		{"CURRENT_RELEASE.md", "source_repository: ohlao/nisoo"},
		{"README.md", "release-v" + want},
		{"README.md", fmt.Sprintf("Schema%%20v%d", nativeCoreSchemaVersion)},
		{"README.md", fmt.Sprintf("Schema v%d", nativeCoreSchemaVersion)},
		{"README.en.md", "release-v" + want},
		{"README.en.md", fmt.Sprintf("Schema%%20v%d", nativeCoreSchemaVersion)},
		{"README.en.md", fmt.Sprintf("Schema v%d", nativeCoreSchemaVersion)},
		{"SYSTEM_GUIDE.md", "源码基线：v" + want},
		{"desktop-tauri/src-tauri/Cargo.toml", `version = "` + want + `"`},
		{"compose.lite.yml", "ghcr.io/ohlao/nisoo:v" + want},
		{"compose.companion.yml", "ghcr.io/ohlao/nisoo:v" + want},
	} {
		b, readErr := os.ReadFile(filepath.Join(repoRoot, check.rel))
		if readErr != nil {
			t.Fatalf("read %s: %v", check.rel, readErr)
		}
		if !strings.Contains(string(b), check.contains) {
			t.Fatalf("%s missing canonical version marker %q", check.rel, check.contains)
		}
	}

	// Enforce Craft UI version consistency between go/webui/package.json and README.en.md.
	pkgRaw, err := os.ReadFile(filepath.Join(repoRoot, "go", "webui", "package.json"))
	if err != nil {
		t.Fatalf("read go/webui/package.json: %v", err)
	}
	var pkgDoc struct {
		Dependencies map[string]string `json:"dependencies"`
	}
	if err := json.Unmarshal(pkgRaw, &pkgDoc); err != nil {
		t.Fatalf("parse go/webui/package.json: %v", err)
	}
	if craftSpec := pkgDoc.Dependencies["@ai-design-system/react"]; craftSpec != "" {
		if m := regexp.MustCompile(`(\d+\.\d+\.\d+)`).FindStringSubmatch(craftSpec); len(m) == 2 {
			readmeEn, _ := os.ReadFile(filepath.Join(repoRoot, "README.en.md"))
			wantCraft := "Craft UI v" + m[1]
			if !strings.Contains(string(readmeEn), wantCraft) {
				t.Fatalf("README.en.md missing synced Craft UI version %q (from go/webui/package.json)", wantCraft)
			}
		}
	}

	// Enforce zero legacy margetrp-hub/ defaults in production configs, Go defaults, and docs.
	for _, rel := range []string{
		"compose.lite.yml",
		"compose.companion.yml",
		"go/main.go",
		"go/management_installation.go",
		"go/mcp_ecosystem.go",
		"runtime.env.example",
		"scripts/install-update-agent.sh",
		"CURRENT_RELEASE.md",
		"README.md",
		"README.en.md",
		"models/nisoo-models-v1/README.md",
	} {
		b, readErr := os.ReadFile(filepath.Join(repoRoot, rel))
		if readErr != nil {
			t.Fatalf("read %s: %v", rel, readErr)
		}
		if strings.Contains(string(b), "margetrp-hub/") {
			t.Fatalf("%s still contains legacy repository reference margetrp-hub/ (use ohlao/nisoo)", rel)
		}
	}

	// Enforce every screenshot referenced by README.md / README.en.md exists, and retired E2E/legacy shots stay deleted.
	shotRe := regexp.MustCompile(`\./docs/screenshots/[A-Za-z0-9._-]+\.png`)
	for _, rel := range []string{"README.md", "README.en.md"} {
		b, readErr := os.ReadFile(filepath.Join(repoRoot, rel))
		if readErr != nil {
			t.Fatalf("read %s: %v", rel, readErr)
		}
		for _, match := range shotRe.FindAllString(string(b), -1) {
			diskPath := filepath.Join(repoRoot, filepath.FromSlash(strings.TrimPrefix(match, "./")))
			info, statErr := os.Stat(diskPath)
			if statErr != nil || info.Size() == 0 {
				t.Fatalf("%s references missing or empty screenshot %s", rel, match)
			}
		}
	}
	for _, retiredShot := range []string{
		"docs/screenshots/nisoo-companion-chat.png",
		"docs/screenshots/nisoo-console-overview.png",
	} {
		if _, err := os.Stat(filepath.Join(repoRoot, retiredShot)); err == nil {
			t.Fatalf("retired legacy/E2E screenshot still present: %s", retiredShot)
		}
	}
}

// TestOpenSourceAndContentLicenseSplit ensures Apache-2.0 code license,
// separate CONTENT_LICENSE.md, NOTICE, and NAMING.md stay present and that
// third-party copyrighted character terms do not leak into public default Go code.
func TestOpenSourceAndContentLicenseSplit(t *testing.T) {
	t.Parallel()
	repoRoot := filepath.Clean("..")
	for _, rel := range []string{"LICENSE", "CONTENT_LICENSE.md", "NOTICE", "docs/NAMING.md", "README.en.md", "CONTRIBUTING.md", "SECURITY.md", "CHANGELOG.md"} {
		info, err := os.Stat(filepath.Join(repoRoot, rel))
		if err != nil || info.Size() == 0 {
			t.Fatalf("required open-source/governance file missing or empty: %s (%v)", rel, err)
		}
	}

	forbiddenThirdPartyIP := []string{"保护伞", "蜂巢", "激光走廊", "红后"}
	err := filepath.WalkDir(filepath.Join(repoRoot, "go"), func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if d.Name() == "webui" || d.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") || d.Name() == "version_and_license_guard_test.go" {
			return nil
		}
		raw, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		text := string(raw)
		for _, term := range forbiddenThirdPartyIP {
			if strings.Contains(text, term) {
				t.Errorf("third-party IP term %q found in public Go source %s", term, path)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk go/: %v", err)
	}
}

// TestSingleSurfaceWorkspaceArchitectureGuard enforces the converged single-surface UI:
// legacy multi-shell /control pages (AppShell, OverviewPage, ModulePage, consoleNav, admin-console.css)
// remain permanently retired, and full-page Settings keeps 4 single-noun groups without compound labels.
func TestSingleSurfaceWorkspaceArchitectureGuard(t *testing.T) {
	t.Parallel()
	repoRoot := filepath.Clean("..")
	retiredLegacyPaths := []string{
		"go/webui/src/components/AppShell.tsx",
		"go/webui/src/pages/OverviewPage.tsx",
		"go/webui/src/pages/ModulePage.tsx",
		"go/webui/src/pages/PointsPage.tsx",
		"go/webui/src/pages/TaskInboxPage.tsx",
		"go/webui/src/lib/consoleNav.ts",
		"go/webui/src/admin-console.css",
		"go/webui/src/styles/console",
		"go/webui/src/pages/modules",
		"go/webui/src/components/MuseSettingsModal.tsx",
		"go/webui/src/components/NisooToolboxPanel.tsx",
		"go/webui/src/theme-muse.css",
		"go/toolbox_theo.go",
	}
	for _, rel := range retiredLegacyPaths {
		if _, err := os.Stat(filepath.Join(repoRoot, rel)); err == nil {
			t.Fatalf("retired legacy /control artifact resurrected: %s", rel)
		}
	}

	raw, err := os.ReadFile(filepath.Join(repoRoot, "go", "webui", "src", "components", "settings", "settingsCatalog.tsx"))
	if err != nil {
		t.Fatalf("read settingsCatalog.tsx: %v", err)
	}
	src := string(raw)
	for _, group := range []string{"group: '应用'", "group: '模型'", "group: '集成'", "group: '数据'"} {
		if !strings.Contains(src, group) {
			t.Fatalf("settingsCatalog.tsx missing required settings group %q", group)
		}
	}
	itemRe := regexp.MustCompile(`label:\s*'([^']+)'`)
	start := strings.Index(src, "const SETTINGS_NAV_GROUPS")
	end := strings.Index(src, "const ALL_NAV_ITEMS")
	if start < 0 || end <= start {
		t.Fatal("could not locate SETTINGS_NAV_GROUPS in settingsCatalog.tsx")
	}
	matches := itemRe.FindAllStringSubmatch(src[start:end], -1)
	if len(matches) < 12 || len(matches) > 20 {
		t.Fatalf("expected 12..20 full-page settings items, got %d", len(matches))
	}
}
