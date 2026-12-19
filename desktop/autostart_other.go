//go:build !windows && !darwin && !linux

package main

func isAutostartSupported() bool {
	return false
}

func isAutostartEnabled() bool {
	return false
}

func setAutostartEnabled(_ bool) error {
	return nil
}
