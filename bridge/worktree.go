package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

type RepoWhitelist struct {
	roots []string
}

func NewRepoWhitelist(paths []string) (*RepoWhitelist, error) {
	var cleaned []string
	seen := map[string]struct{}{}
	for _, raw := range paths {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			return nil, fmt.Errorf("invalid repo path %q: %w", p, err)
		}
		norm := filepath.Clean(abs)
		key := strings.ToLower(norm)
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
	if strings.Contains(req, "..") {
		return "", errors.New("path traversal is not allowed in repo")
	}
	// Match by exact path or basename of a whitelisted root
	for _, root := range w.roots {
		if strings.EqualFold(filepath.Base(root), req) {
			return root, nil
		}
	}
	absReq, err := filepath.Abs(req)
	if err == nil {
		cleanReq := filepath.Clean(absReq)
		for _, root := range w.roots {
			if strings.EqualFold(cleanReq, root) {
				return root, nil
			}
		}
	}
	return "", fmt.Errorf("repository %q is outside whitelist", requested)
}
