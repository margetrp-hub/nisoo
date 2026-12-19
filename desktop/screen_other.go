//go:build !windows

package main

func captureScreenNative() (string, error) {
	return "", nil
}
