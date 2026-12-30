package logger

import (
	"context"
	"log/slog"
	"testing"
)

func TestNew_ProductionUsesJSONHandler(t *testing.T) {
	l := New("production")
	if l == nil {
		t.Fatal("expected non-nil logger")
	}
	if _, ok := l.Handler().(*slog.JSONHandler); !ok {
		t.Fatalf("expected JSON handler in production, got %T", l.Handler())
	}
}

func TestNew_NonProductionUsesTextHandler(t *testing.T) {
	l := New("development")
	if l == nil {
		t.Fatal("expected non-nil logger")
	}
	if _, ok := l.Handler().(*slog.TextHandler); !ok {
		t.Fatalf("expected text handler outside production, got %T", l.Handler())
	}
}

func TestParseLevel(t *testing.T) {
	cases := []struct {
		raw  string
		want slog.Level
	}{
		{"", slog.LevelInfo},
		{"debug", slog.LevelDebug},
		{"DEBUG", slog.LevelDebug},
		{" info ", slog.LevelInfo},
		{"warn", slog.LevelWarn},
		{"WARNING", slog.LevelWarn},
		{"error", slog.LevelError},
		{"invalid", slog.LevelInfo},
	}
	for _, tc := range cases {
		if got := ParseLevel(tc.raw); got != tc.want {
			t.Errorf("ParseLevel(%q) = %v, want %v", tc.raw, got, tc.want)
		}
	}
}

func TestNewRespectsLogLevelEnv(t *testing.T) {
	t.Setenv("LOG_LEVEL", "debug")
	log := New("development")
	if !log.Enabled(context.Background(), slog.LevelDebug) {
		t.Fatalf("expected debug logging to be enabled when LOG_LEVEL=debug")
	}

	t.Setenv("LOG_LEVEL", "warn")
	log = New("production")
	if log.Enabled(context.Background(), slog.LevelInfo) {
		t.Fatalf("expected info logging to be disabled when LOG_LEVEL=warn")
	}
	if !log.Enabled(context.Background(), slog.LevelWarn) {
		t.Fatalf("expected warn logging to be enabled when LOG_LEVEL=warn")
	}
}
