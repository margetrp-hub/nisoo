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
	if erdaiRuntimeVersion != want {
		t.Fatalf("go/version.go erdaiRuntimeVersion=%q != VERSION=%q", erdaiRuntimeVersion, want)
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
	readJSONVersion("desktop/wails.json", func(m map[string]any) string {
		info, _ := m["info"].(map[string]any)
		v, _ := info["productVersion"].(string)
		return v
	})

	for _, check := range []struct {
		rel      string
		contains string
	}{
		{"CURRENT_RELEASE.md", "runtime_version: " + want},
		{"CURRENT_RELEASE.md", fmt.Sprintf("schema_version: %d", nativeCoreSchemaVersion)},
		{"README.md", "release-v" + want},
		{"SYSTEM_GUIDE.md", "源码基线：v" + want},
		{"desktop/kernel.go", `var desktopClientVersion = "` + want + `"`},
	} {
		b, readErr := os.ReadFile(filepath.Join(repoRoot, check.rel))
		if readErr != nil {
			t.Fatalf("read %s: %v", check.rel, readErr)
		}
		if !strings.Contains(string(b), check.contains) {
			t.Fatalf("%s missing canonical version marker %q", check.rel, check.contains)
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

// TestConsoleNavigationArchitectureGuard enforces the converged Nisoo Console IA:
// 5 groups, 10 pages (6 core simple-tier + 4 pro-tier), <= 36 tabs total and <= 4 tabs per page.
func TestConsoleNavigationArchitectureGuard(t *testing.T) {
	t.Parallel()
	repoRoot := filepath.Clean("..")
	raw, err := os.ReadFile(filepath.Join(repoRoot, "go", "webui", "src", "lib", "consoleNav.ts"))
	if err != nil {
		t.Fatalf("read consoleNav.ts: %v", err)
	}
	src := string(raw)
	start := strings.Index(src, "export const CONSOLE_NAV_GROUPS")
	end := strings.Index(src, "] as const;")
	if start < 0 || end <= start {
		t.Fatalf("could not locate CONSOLE_NAV_GROUPS array in consoleNav.ts")
	}
	block := src[start:end]

	groupRe := regexp.MustCompile(`accent:\s*'(?:cyan|rose|amber|violet|green)'`)
	groupCount := len(groupRe.FindAllString(block, -1))
	if groupCount != 5 {
		t.Fatalf("expected exactly 5 console nav groups, got %d", groupCount)
	}

	// Each page item declares tier: 'core' | 'pro' followed by tabs: [ ... ]
	itemRe := regexp.MustCompile(`id:\s*'([a-z]+)'[\s\S]*?tier:\s*'(core|pro)'[\s\S]*?tabs:\s*\[([\s\S]*?)\]`)
	tabRe := regexp.MustCompile(`\{\s*id:\s*'([a-z_]+)'`)
	matches := itemRe.FindAllStringSubmatch(block, -1)
	if len(matches) != 10 {
		t.Fatalf("expected exactly 10 console pages, got %d", len(matches))
	}

	coreCount := 0
	proCount := 0
	totalTabs := 0
	seenPages := map[string]bool{}
	for _, m := range matches {
		pageID := m[1]
		tier := m[2]
		tabsBody := m[3]
		if seenPages[pageID] {
			t.Fatalf("duplicate console page id %q", pageID)
		}
		seenPages[pageID] = true
		if tier == "core" {
			coreCount++
		} else {
			proCount++
		}
		tabMatches := tabRe.FindAllStringSubmatch(tabsBody, -1)
		if len(tabMatches) == 0 || len(tabMatches) > 4 {
			t.Fatalf("page %q has %d tabs; expected 1..4", pageID, len(tabMatches))
		}
		seenTabs := map[string]bool{}
		for _, tm := range tabMatches {
			tid := tm[1]
			if seenTabs[tid] {
				t.Fatalf("page %q has duplicate tab id %q", pageID, tid)
			}
			seenTabs[tid] = true
		}
		totalTabs += len(tabMatches)
	}
	if coreCount != 6 || proCount != 4 {
		t.Fatalf("expected 6 core pages and 4 pro pages, got core=%d pro=%d", coreCount, proCount)
	}
	if totalTabs > 36 {
		t.Fatalf("expected <= 36 total console tabs, got %d", totalTabs)
	}
}
