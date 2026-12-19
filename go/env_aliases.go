package main

import (
	"log"
	"os"
	"sort"
	"strings"
	"sync"
)

// envAliasDiagnostics reports read-only NISOO_ / ERDAI_ alias resolution status
// without ever leaking secret values.
type envAliasDiagnostic struct {
	Suffix     string `json:"suffix"`
	PrimaryKey string `json:"primaryKey"`
	LegacyKey  string `json:"legacyKey"`
	SourceKey  string `json:"sourceKey,omitempty"`
	Deprecated bool   `json:"deprecated,omitempty"`
	Conflict   bool   `json:"conflict,omitempty"`
	Sensitive  bool   `json:"sensitive,omitempty"`
	Retired    bool   `json:"retired,omitempty"`
}

type envDiagnosticsSummary struct {
	PrimaryPrefix      string               `json:"primaryPrefix"`
	LegacyPrefix       string               `json:"legacyPrefix"`
	DeprecatedKeys     []string             `json:"deprecatedKeys"`
	SensitiveConflicts []string             `json:"sensitiveConflicts"`
	RetiredIgnored     []string             `json:"retiredIgnored"`
	Items              []envAliasDiagnostic `json:"items"`
}

var (
	envAliasWarnMu   sync.Mutex
	envAliasWarnSeen = map[string]bool{}
)

var retiredPointsEnvSuffixes = map[string]bool{
	"CENTRAL_POINTS_URL":   true,
	"CENTRAL_POINTS_TOKEN": true,
	"POINTS_READ_TOKEN":    true,
	"POINTS_SITE_CLIENTS":  true,
}

var knownTrackedEnvSuffixes = []string{
	"EDITION",
	"DEPLOYMENT_MODE",
	"LITE_MODE",
	"DESKTOP_MODE",
	"HEADLESS_CLOUD",
	"SAFE_MODE",
	"DATA_DIR",
	"CONFIG_DATABASE",
	"RUNTIME_DATABASE",
	"DATABASE_PATH",
	"MEDIA_DIR",
	"MANAGED_CREDENTIALS_FILE",
	"CORE_LISTEN",
	"ADMIN_LISTEN",
	"ADMIN_TOKEN",
	"RUN_ENCRYPTION_KEY",
	"RUNTIME_IDENTITY_SECRET",
	"RUNTIME_TOKEN",
	"MOBILE_API_TOKEN",
	"VAULT_KEY",
	"MODEL_API_KEY",
	"GEMINI_API_KEY",
	"DEEPSEEK_API_KEY",
	"GROK_API_KEY",
	"GROK_PAID_API_KEY",
	"IMAGE_API_KEY",
	"VOICE_API_KEY",
	"FISH_API_KEY",
	"OPS_TOKEN",
	"LOCAL_SEMANTIC_KEY",
	"MEDIA_CHECK_URL",
	"MEDIA_CHECK_TOKEN",
	"QUICK_PROVIDER",
	"QUICK_API_KEY",
	"QUICK_API_BASE",
	"QUICK_MODEL",
	"MCP_SERVER_TOKEN",
	"PROMPT_PROFILE",
	"CENTRAL_POINTS_URL",
	"CENTRAL_POINTS_TOKEN",
	"POINTS_READ_TOKEN",
	"POINTS_SITE_CLIENTS",
}

func isSensitiveEnvSuffix(suffix string) bool {
	s := strings.ToUpper(strings.TrimSpace(suffix))
	if s == "" {
		return false
	}
	switch s {
	case "ADMIN_TOKEN", "ADMIN_PASSWORD", "ADMIN_PASSWORD_SHA256",
		"RUN_ENCRYPTION_KEY", "RUNTIME_IDENTITY_SECRET", "RUNTIME_TOKEN",
		"MOBILE_API_TOKEN", "VAULT_KEY", "DATA_DIR", "CONFIG_DATABASE",
		"RUNTIME_DATABASE", "DATABASE_PATH", "MANAGED_CREDENTIALS_FILE":
		return true
	}
	return strings.HasSuffix(s, "_KEY") ||
		strings.HasSuffix(s, "_TOKEN") ||
		strings.HasSuffix(s, "_SECRET") ||
		strings.HasSuffix(s, "_PASSWORD") ||
		strings.Contains(s, "DATABASE")
}

func normalizeEnvSuffix(raw string) string {
	s := strings.ToUpper(strings.TrimSpace(raw))
	s = strings.TrimPrefix(s, "NISOO_")
	s = strings.TrimPrefix(s, "ERDAI_")
	return s
}

func warnDeprecatedEnvOnce(legacyKey, primaryKey string) {
	envAliasWarnMu.Lock()
	defer envAliasWarnMu.Unlock()
	if envAliasWarnSeen[legacyKey] {
		return
	}
	envAliasWarnSeen[legacyKey] = true
	log.Printf("env alias notice: %s is deprecated; prefer %s (read-only compatibility active)", legacyKey, primaryKey)
}

func warnEnvConflictOnce(primaryKey, legacyKey string, sensitive bool) {
	tag := "conflict:" + primaryKey
	envAliasWarnMu.Lock()
	defer envAliasWarnMu.Unlock()
	if envAliasWarnSeen[tag] {
		return
	}
	envAliasWarnSeen[tag] = true
	if sensitive {
		log.Printf("env conflict blocked: both %s and %s are set to different values; remove legacy %s", primaryKey, legacyKey, legacyKey)
	} else {
		log.Printf("env conflict notice: both %s and %s are set; using %s", primaryKey, legacyKey, primaryKey)
	}
}

// nisooEnvDetail resolves NISOO_<SUFFIX> with read-only fallback to ERDAI_<SUFFIX>.
// Rules:
//   - If NISOO_<SUFFIX> is explicitly present with an empty value, it does NOT fall back to ERDAI_<SUFFIX>.
//   - If both NISOO_<SUFFIX> and ERDAI_<SUFFIX> are set to different non-empty values:
//     conflict is marked true (and sensitive items should block affected sensitive ops).
func nisooEnvDetail(suffix string) (value string, sourceKey string, deprecated bool, conflict bool) {
	clean := normalizeEnvSuffix(suffix)
	if clean == "" {
		return "", "", false, false
	}
	primaryKey := "NISOO_" + clean
	legacyKey := "ERDAI_" + clean
	pVal, pSet := os.LookupEnv(primaryKey)
	lVal, lSet := os.LookupEnv(legacyKey)
	pTrim := strings.TrimSpace(pVal)
	lTrim := strings.TrimSpace(lVal)

	if pSet {
		if pTrim == "" {
			// Explicitly cleared primary key must never silently resurrect legacy secret.
			return "", primaryKey, false, false
		}
		if lSet && lTrim != "" && lTrim != pTrim {
			warnEnvConflictOnce(primaryKey, legacyKey, isSensitiveEnvSuffix(clean))
			return pTrim, primaryKey, false, true
		}
		return pTrim, primaryKey, false, false
	}
	if lSet && lTrim != "" {
		warnDeprecatedEnvOnce(legacyKey, primaryKey)
		return lTrim, legacyKey, true, false
	}
	return "", "", false, false
}

// nisooEnv returns the effective value for NISOO_<SUFFIX> (or ERDAI_<SUFFIX> fallback).
// For sensitive suffixes with conflicting non-empty NISOO_ and ERDAI_ values, callers
// needing strict blocking should check nisooSensitiveEnvBlocked(suffix).
func nisooEnv(suffix string) string {
	val, _, _, _ := nisooEnvDetail(suffix)
	return val
}

func nisooSensitiveEnvBlocked(suffix string) bool {
	clean := normalizeEnvSuffix(suffix)
	if !isSensitiveEnvSuffix(clean) {
		return false
	}
	_, _, _, conflict := nisooEnvDetail(clean)
	return conflict
}

func nisooEnvFlag(suffix string) bool {
	v := strings.ToLower(strings.TrimSpace(nisooEnv(suffix)))
	return v == "1" || v == "true" || v == "yes" || v == "on"
}

// lookupCredentialEnv resolves a credential reference supporting NISOO_/ERDAI_ read-only aliasing
// while honoring explicit empty overrides on NISOO_*.
func lookupCredentialEnv(ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return ""
	}
	if strings.HasPrefix(ref, "NISOO_") || strings.HasPrefix(ref, "ERDAI_") {
		val, _, _, conflict := nisooEnvDetail(ref)
		if conflict && isSensitiveEnvSuffix(normalizeEnvSuffix(ref)) {
			return ""
		}
		return val
	}
	return strings.TrimSpace(os.Getenv(ref))
}

func collectNisooEnvDiagnostics() envDiagnosticsSummary {
	summary := envDiagnosticsSummary{
		PrimaryPrefix:      "NISOO_",
		LegacyPrefix:       "ERDAI_",
		DeprecatedKeys:     []string{},
		SensitiveConflicts: []string{},
		RetiredIgnored:     []string{},
		Items:              []envAliasDiagnostic{},
	}
	suffixSet := map[string]bool{}
	for _, s := range knownTrackedEnvSuffixes {
		suffixSet[s] = true
	}
	for _, kv := range os.Environ() {
		key, _, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if strings.HasPrefix(key, "NISOO_") || strings.HasPrefix(key, "ERDAI_") {
			if suffix := normalizeEnvSuffix(key); suffix != "" {
				suffixSet[suffix] = true
			}
		}
	}
	suffixes := make([]string, 0, len(suffixSet))
	for s := range suffixSet {
		suffixes = append(suffixes, s)
	}
	sort.Strings(suffixes)

	for _, suffix := range suffixes {
		primaryKey := "NISOO_" + suffix
		legacyKey := "ERDAI_" + suffix
		_, pSet := os.LookupEnv(primaryKey)
		lVal, lSet := os.LookupEnv(legacyKey)
		if !pSet && (!lSet || strings.TrimSpace(lVal) == "") {
			continue
		}
		retired := retiredPointsEnvSuffixes[suffix]
		sensitive := isSensitiveEnvSuffix(suffix)
		_, sourceKey, deprecated, conflict := nisooEnvDetail(suffix)
		item := envAliasDiagnostic{
			Suffix:     suffix,
			PrimaryKey: primaryKey,
			LegacyKey:  legacyKey,
			SourceKey:  sourceKey,
			Deprecated: deprecated,
			Conflict:   conflict,
			Sensitive:  sensitive,
			Retired:    retired,
		}
		summary.Items = append(summary.Items, item)
		if retired {
			summary.RetiredIgnored = append(summary.RetiredIgnored, sourceKey)
		}
		if deprecated {
			summary.DeprecatedKeys = append(summary.DeprecatedKeys, legacyKey)
		}
		if conflict && sensitive {
			summary.SensitiveConflicts = append(summary.SensitiveConflicts, primaryKey)
		}
	}
	return summary
}
