package main

import (
	"net/url"
	"path/filepath"
	"strings"
)

func sameDatabasePath(left, right string) bool {
	left, leftErr := filepath.Abs(filepath.Clean(left))
	right, rightErr := filepath.Abs(filepath.Clean(right))
	return leftErr == nil && rightErr == nil && left == right
}

func readOnlySQLiteURI(path string) (string, error) {
	absolute, err := filepath.Abs(filepath.Clean(path))
	if err != nil {
		return "", err
	}
	uriPath := filepath.ToSlash(absolute)
	// A Windows drive belongs in the URI path, not its authority (file://C:).
	if !strings.HasPrefix(uriPath, "/") {
		uriPath = "/" + uriPath
	}
	return (&url.URL{
		Scheme:   "file",
		Path:     uriPath,
		RawQuery: "mode=ro",
	}).String(), nil
}
