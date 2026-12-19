package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
)

type RepoWhitelist struct {
	roots []string
}

func pathFoldKey(p string) string {
	if runtime.GOOS == "windows" {
		return strings.ToLower(p)
	}
	return p
}

func pathsEqualOS(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func canonicalizePath(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	clean := filepath.Clean(abs)
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		return filepath.Clean(resolved), nil
	}
	return clean, nil
}

func hasParentTraversal(req string) bool {
	for _, seg := range strings.Split(filepath.ToSlash(req), "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

func NewRepoWhitelist(paths []string) (*RepoWhitelist, error) {
	var cleaned []string
	seen := map[string]struct{}{}
	for _, raw := range paths {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		norm, err := canonicalizePath(p)
		if err != nil {
			return nil, fmt.Errorf("invalid repo path %q: %w", p, err)
		}
		key := pathFoldKey(norm)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		cleaned = append(cleaned, norm)
	}
	return &RepoWhitelist{roots: cleaned}, nil
}

func (w *RepoWhitelist) Roots() []string {
	if w == nil {
		return nil
	}
	return append([]string(nil), w.roots...)
}

func (w *RepoWhitelist) Resolve(requested string) (string, error) {
	if w == nil || len(w.roots) == 0 {
		return "", errors.New("no whitelisted repositories configured")
	}
	req := strings.TrimSpace(requested)
	if req == "" {
		if len(w.roots) == 1 {
			return w.roots[0], nil
		}
		return "", fmt.Errorf("repo is required; allowed: %v", w.roots)
	}
	if hasParentTraversal(req) {
		return "", errors.New("path traversal is not allowed in repo")
	}
	// Match by basename of a whitelisted root
	for _, root := range w.roots {
		if pathsEqualOS(filepath.Base(root), req) {
			return root, nil
		}
	}
	if normReq, err := canonicalizePath(req); err == nil {
		for _, root := range w.roots {
			if pathsEqualOS(normReq, root) {
				return root, nil
			}
		}
	}
	return "", fmt.Errorf("repository %q is outside whitelist", requested)
}
