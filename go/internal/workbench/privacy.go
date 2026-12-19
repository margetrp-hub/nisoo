package workbench

import (
	"bufio"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

var sensitiveDirSegments = map[string]bool{
	".git":         true,
	".svn":         true,
	".hg":          true,
	"node_modules": true,
	"dist":         true,
	"build":        true,
	"__pycache__":  true,
	".venv":        true,
	"venv":         true,
	"go-build":     true,
	"go-tmp":       true,
	".obsidian":    true,
	".erdai":       true,
}

var sensitiveFileExts = map[string]bool{
	".pem":  true,
	".key":  true,
	".p12":  true,
	".pfx":  true,
	".jks":  true,
	".kdbx": true,
	".crt":  true,
	".der":  true,
}

// IsSensitiveRelPath reports whether a relative POSIX path inside a workspace
// points to credentials, keys, system internals, or excluded vendor trees.
func IsSensitiveRelPath(rel string) bool {
	cleaned := strings.TrimSpace(strings.ReplaceAll(rel, "\\", "/"))
	cleaned = strings.TrimLeft(cleaned, "/")
	if cleaned == "" {
		return false
	}
	parts := strings.Split(cleaned, "/")
	for idx, seg := range parts {
		lower := strings.ToLower(strings.TrimSpace(seg))
		if lower == "" || lower == "." || lower == ".." || strings.HasPrefix(lower, ".") {
			return true
		}
		if sensitiveDirSegments[lower] {
			return true
		}
		if lower == "managed-credentials.env" ||
			lower == "credentials.json" ||
			strings.HasPrefix(lower, "id_rsa") ||
			strings.HasPrefix(lower, "id_ed25519") ||
			strings.Contains(lower, "secret") ||
			strings.Contains(lower, "credential") ||
			strings.Contains(lower, "password") ||
			strings.Contains(lower, "token.json") ||
			strings.Contains(lower, "private_key") {
			return true
		}
		if idx == len(parts)-1 {
			ext := strings.ToLower(filepath.Ext(lower))
			if sensitiveFileExts[ext] {
				return true
			}
		}
	}
	return false
}

// LoadIgnoreRules loads optional patterns from <root>/.erdaiignore.
func LoadIgnoreRules(rootDir string) []string {
	root, err := os.OpenRoot(rootDir)
	if err != nil {
		return nil
	}
	defer root.Close()
	if info, err := root.Lstat(".erdaiignore"); err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil
	}
	f, err := root.Open(".erdaiignore")
	if err != nil {
		return nil
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 64*1024))
	if err != nil {
		return nil
	}
	var rules []string
	sc := bufio.NewScanner(strings.NewReader(string(raw)))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(strings.ReplaceAll(line, "\\", "/"), "/")
		if line != "" {
			rules = append(rules, line)
		}
	}
	return rules
}

// MatchIgnoreRules reports whether rel matches any .erdaiignore rule.
func MatchIgnoreRules(rel string, rules []string) bool {
	if len(rules) == 0 {
		return false
	}
	norm := strings.ToLower(strings.TrimLeft(strings.ReplaceAll(rel, "\\", "/"), "/"))
	base := strings.ToLower(filepath.Base(norm))
	for _, rawRule := range rules {
		rule := strings.ToLower(strings.TrimSpace(rawRule))
		if rule == "" {
			continue
		}
		if strings.HasSuffix(rule, "/") {
			prefix := strings.TrimSuffix(rule, "/")
			if norm == prefix || strings.HasPrefix(norm, prefix+"/") {
				return true
			}
			continue
		}
		if matched, _ := filepath.Match(rule, norm); matched {
			return true
		}
		if !strings.Contains(rule, "/") {
			if matched, _ := filepath.Match(rule, base); matched {
				return true
			}
		}
		if strings.HasPrefix(norm, rule+"/") || norm == rule {
			return true
		}
	}
	return false
}

// HasLocalOnlyFrontmatter determines whether note metadata forbids AI/cloud egress.
func HasLocalOnlyFrontmatter(meta map[string]string) bool {
	if len(meta) == 0 {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(meta["privacy"]), "local_only") ||
		strings.EqualFold(strings.TrimSpace(meta["privacy"]), "local") ||
		strings.EqualFold(strings.TrimSpace(meta["privacy"]), "private") {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(meta["ai_access"]), "deny") ||
		strings.EqualFold(strings.TrimSpace(meta["ai_access"]), "false") ||
		strings.EqualFold(strings.TrimSpace(meta["local_only"]), "true") {
		return true
	}
	return false
}

func checkBlockedWorkspacePath(cleaned string) error {
	vol := filepath.VolumeName(cleaned)
	rest := strings.TrimPrefix(cleaned, vol)
	if rest == "" || rest == string(filepath.Separator) || rest == "/" {
		return errors.New("refusing to mount filesystem root as workspace")
	}
	lower := strings.ToLower(cleaned)
	for _, blocked := range []string{
		`c:\windows`, `c:\program files`, `c:\program files (x86)`,
		`/etc`, `/private/etc`, `/usr`, `/bin`, `/sbin`, `/var`, `/root`, `/proc`, `/sys`, `/dev`,
	} {
		if lower == blocked || strings.HasPrefix(lower, blocked+string(filepath.Separator)) {
			return errors.New("refusing to mount protected system directory")
		}
	}
	return nil
}

// ValidateExternalWorkspaceDir ensures a user-supplied directory is safe and not a filesystem root.
func ValidateExternalWorkspaceDir(dir string) (string, error) {
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" {
		return "", errors.New("workspace directory cannot be empty")
	}
	abs, err := filepath.Abs(trimmed)
	if err != nil {
		return "", err
	}
	cleaned := filepath.Clean(abs)
	if err := checkBlockedWorkspacePath(cleaned); err != nil {
		return "", err
	}
	realPath, err := filepath.EvalSymlinks(cleaned)
	if err != nil {
		return "", err
	}
	realPath = filepath.Clean(realPath)
	if err := checkBlockedWorkspacePath(realPath); err != nil {
		return "", err
	}
	info, err := os.Stat(realPath)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", errors.New("workspace path must be a directory")
	}
	return realPath, nil
}

// SafeResolveReadPath resolves a workspace-relative file safely, rejecting traversal, symlinks, and sensitive files.
func SafeResolveReadPath(rootDir, reqPath string) (string, string, error) {
	cleaned := strings.TrimSpace(strings.ReplaceAll(reqPath, "\\", "/"))
	cleaned = strings.TrimLeft(cleaned, "/")
	if cleaned == "" || strings.Contains(cleaned, "..") {
		return "", "", errors.New("invalid path")
	}
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return "", "", err
	}
	absTarget := filepath.Clean(filepath.Join(absRoot, filepath.FromSlash(cleaned)))
	rel, err := filepath.Rel(absRoot, absTarget)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return "", "", errors.New("path escapes workspace root")
	}
	cleanRel := filepath.ToSlash(rel)
	if IsSensitiveRelPath(cleanRel) {
		return "", "", errors.New("sensitive file access is denied")
	}
	rules := LoadIgnoreRules(absRoot)
	if MatchIgnoreRules(cleanRel, rules) {
		return "", "", errors.New("file excluded by .erdaiignore")
	}
	if realRoot, rErr := filepath.EvalSymlinks(absRoot); rErr == nil {
		realRoot = filepath.Clean(realRoot)
		if realTarget, tErr := filepath.EvalSymlinks(absTarget); tErr == nil {
			realTarget = filepath.Clean(realTarget)
			realRel, relErr := filepath.Rel(realRoot, realTarget)
			if relErr != nil || realRel == "." || strings.HasPrefix(realRel, "..") {
				return "", "", errors.New("path escapes workspace root")
			}
			realCleanRel := filepath.ToSlash(realRel)
			if IsSensitiveRelPath(realCleanRel) {
				return "", "", errors.New("sensitive file access is denied")
			}
			if MatchIgnoreRules(realCleanRel, rules) {
				return "", "", errors.New("file excluded by .erdaiignore")
			}
		}
	}
	return absTarget, cleanRel, nil
}

// SafeResolveWriteNotePath restricts note creation strictly to <root>/<bucket>/<safeFile>.md
// where bucket is "notes" or "inbox".
func SafeResolveWriteNotePath(rootDir, bucket, fileName string) (string, string, error) {
	normBucket := strings.ToLower(strings.TrimSpace(bucket))
	if normBucket != "inbox" {
		normBucket = "notes"
	}
	raw := strings.TrimSpace(strings.ReplaceAll(fileName, "\\", "/"))
	raw = filepath.Base(raw)
	raw = strings.Trim(raw, ". ")
	if raw == "" || raw == "." || raw == ".." || strings.Contains(raw, "..") {
		return "", "", errors.New("invalid note filename")
	}
	var b strings.Builder
	for _, r := range raw {
		switch {
		case r == '<' || r == '>' || r == ':' || r == '"' || r == '/' || r == '\\' || r == '|' || r == '?' || r == '*':
			b.WriteByte('-')
		case r < 32:
			continue
		default:
			b.WriteRune(r)
		}
	}
	safeName := strings.Trim(b.String(), "-. ")
	if safeName == "" {
		safeName = "note"
	}
	if !strings.EqualFold(filepath.Ext(safeName), ".md") {
		safeName += ".md"
	}
	if len([]rune(safeName)) > 96 {
		runes := []rune(safeName)
		safeName = string(runes[:90]) + ".md"
	}
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return "", "", err
	}
	target := filepath.Clean(filepath.Join(absRoot, normBucket, safeName))
	rel, err := filepath.Rel(absRoot, target)
	if err != nil || strings.HasPrefix(rel, "..") {
		return "", "", errors.New("note path escapes workspace")
	}
	cleanRel := filepath.ToSlash(rel)
	if IsSensitiveRelPath(cleanRel) {
		return "", "", errors.New("refusing sensitive note filename")
	}
	return target, cleanRel, nil
}
