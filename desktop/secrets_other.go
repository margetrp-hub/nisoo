//go:build !windows

package main

import "errors"

func protectDesktopSecret(plaintext string) (string, error) {
	return "", errors.New("OS DPAPI unavailable on this platform")
}

func unprotectDesktopSecret(encoded string) (string, error) {
	return "", errors.New("OS DPAPI unavailable on this platform")
}
