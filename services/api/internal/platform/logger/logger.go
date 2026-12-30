// Package logger provides a structured logger backed by log/slog.
package logger

import (
	"log/slog"
	"os"
	"strings"
)

// ParseLevel parses a log level name (debug, info, warn/warning, error),
// defaulting to slog.LevelInfo when empty or unrecognized.
func ParseLevel(raw string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// New returns a *slog.Logger configured for the given environment.
// In production, JSON output is used; otherwise, text output is used.
// The minimum level is read from LOG_LEVEL (defaulting to info).
func New(env string) *slog.Logger {
	var handler slog.Handler
	opts := &slog.HandlerOptions{Level: ParseLevel(os.Getenv("LOG_LEVEL"))}

	if env == "production" {
		handler = slog.NewJSONHandler(os.Stdout, opts)
	} else {
		handler = slog.NewTextHandler(os.Stdout, opts)
	}

	return slog.New(handler)
}
