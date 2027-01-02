//go:build linux || android

package main

import (
	"context"
	"net"
	"os"
	"time"
)

// installAndroidDNSFallback installs a pure-Go public/local DNS fallback when
// running inside an Android APK sandbox where /etc/resolv.conf does not exist.
// This allows CGO_ENABLED=0 GOOS=linux GOARCH=arm64 builds to resolve HTTPS
// endpoints seamlessly on every Android phone with zero NDK/CGO dependency.
func installAndroidDNSFallback() {
	if _, err := os.Stat("/etc/resolv.conf"); err == nil && !isTruthyEnvFlag("NISOO_ANDROID_MODE") {
		return
	}
	servers := []string{"223.5.5.5:53", "1.1.1.1:53", "8.8.8.8:53"}
	dialer := &net.Dialer{Timeout: 4 * time.Second}
	net.DefaultResolver = &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var lastErr error
			for _, srv := range servers {
				conn, err := dialer.DialContext(ctx, "udp", srv)
				if err == nil {
					return conn, nil
				}
				lastErr = err
			}
			return nil, lastErr
		},
	}
}
