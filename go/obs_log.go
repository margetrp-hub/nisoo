package main

import (
	"log/slog"
	"os"
	"strings"
	"sync"
)

var (
	runtimeSlogMu     sync.RWMutex
	runtimeSlogLogger *slog.Logger
	runtimeSlogLevel  string
)

func getRuntimeLogger() *slog.Logger {
	rawLevel := strings.ToLower(strings.TrimSpace(os.Getenv("ERDAI_LOG_LEVEL")))
	runtimeSlogMu.RLock()
	if runtimeSlogLogger != nil && runtimeSlogLevel == rawLevel {
		logger := runtimeSlogLogger
		runtimeSlogMu.RUnlock()
		return logger
	}
	runtimeSlogMu.RUnlock()

	runtimeSlogMu.Lock()
	defer runtimeSlogMu.Unlock()
	if runtimeSlogLogger != nil && runtimeSlogLevel == rawLevel {
		return runtimeSlogLogger
	}
	level := slog.LevelInfo
	switch rawLevel {
	case "debug":
		level = slog.LevelDebug
	case "warn", "warning":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	}
	handler := slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: level})
	runtimeSlogLogger = slog.New(handler)
	runtimeSlogLevel = rawLevel
	return runtimeSlogLogger
}

// logRuntimeEvent emits structured operational JSON logs to stderr without leaking secrets or user content.
func logRuntimeEvent(level, event string, attrs ...any) {
	logger := getRuntimeLogger()
	args := make([]any, 0, len(attrs)+2)
	args = append(args, "event", event)
	args = append(args, attrs...)
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "debug":
		logger.Debug("erdai_event", args...)
	case "warn", "warning":
		logger.Warn("erdai_event", args...)
	case "error":
		logger.Error("erdai_event", args...)
	default:
		logger.Info("erdai_event", args...)
	}
}
