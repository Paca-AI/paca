package config

import (
	"strings"
	"testing"
	"time"

	"github.com/Paca-AI/agent-runner/internal/messaging"
)

func TestLoadSandboxPodReadyTimeout(t *testing.T) {
	for key, value := range map[string]string{
		"DATABASE_URL": "postgres://test", "VALKEY_URL": "redis://test",
		"ENCRYPTION_KEY": strings.Repeat("a", 64), "AGENT_SERVER_IMAGE": "test:latest",
		"INTERNAL_API_KEY": "test", "AGENT_RUNNER_ALLOWED_AGENT_IDS": "*",
		"SANDBOX_NAMESPACE": "paca-sandbox",
	} {
		t.Setenv(key, value)
	}
	for _, tc := range []struct {
		name, backend, raw string
		want               time.Duration
		wantErr            bool
	}{
		{"unset uses backend default", "kubernetes", "", 0, false},
		{"five minutes", "kubernetes", "5m", 5 * time.Minute, false},
		{"legacy wait", "kubernetes", "60s", time.Minute, false},
		{"compound duration", "kubernetes", "2m30s", 150 * time.Second, false},
		{"malformed", "kubernetes", "later", 0, true},
		{"missing unit", "kubernetes", "300", 0, true},
		{"zero", "kubernetes", "0s", 0, true},
		{"negative", "kubernetes", "-1m", 0, true},
		{"overflow", "kubernetes", "999999999999999999h", 0, true},
		{"docker ignores Kubernetes setting", "docker", "invalid", 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("SANDBOX_BACKEND", tc.backend)
			t.Setenv("SANDBOX_POD_READY_TIMEOUT", tc.raw)
			settings, err := Load()
			if tc.wantErr {
				if err == nil || !strings.Contains(err.Error(), "SANDBOX_POD_READY_TIMEOUT") {
					t.Fatalf("Load() error = %v, want timeout validation error", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if settings.SandboxPodReadyTimeout != tc.want {
				t.Fatalf("timeout = %s, want %s", settings.SandboxPodReadyTimeout, tc.want)
			}
		})
	}
}

func TestValidatePortRange(t *testing.T) {
	cases := []struct {
		name       string
		start, end int
		wantErr    bool
	}{
		{"both zero disables the feature", 0, 0, false},
		{"valid range", 2200, 2299, false},
		{"start equals end", 2200, 2200, false},
		{"only start set", 2200, 0, true},
		{"only end set", 0, 2299, true},
		{"end before start", 2299, 2200, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validatePortRange("SSH_BASTION_PORT_RANGE", tc.start, tc.end)
			if tc.wantErr && err == nil {
				t.Errorf("validatePortRange(%d, %d) = nil, want error", tc.start, tc.end)
			}
			if !tc.wantErr && err != nil {
				t.Errorf("validatePortRange(%d, %d) = %v, want nil", tc.start, tc.end, err)
			}
		})
	}
}

func TestAgentHooksEnabledDefaultsAndOverride(t *testing.T) {
	for key := range map[string]string{
		"DATABASE_URL": "", "VALKEY_URL": "", "ENCRYPTION_KEY": "", "AGENT_SERVER_IMAGE": "", "INTERNAL_API_KEY": "", "AGENT_RUNNER_ALLOWED_AGENT_IDS": "",
	} {
		t.Setenv(key, "")
	}
	t.Setenv("DATABASE_URL", "postgres://db")
	t.Setenv("VALKEY_URL", "redis://valkey")
	t.Setenv("ENCRYPTION_KEY", strings.Repeat("a", 64))
	t.Setenv("AGENT_SERVER_IMAGE", "goose:latest")
	t.Setenv("INTERNAL_API_KEY", "secret")
	t.Setenv("AGENT_RUNNER_ALLOWED_AGENT_IDS", "*")
	t.Setenv("SANDBOX_BACKEND", "docker")
	if got, err := Load(); err != nil || !got.AgentHooksEnabled {
		t.Fatalf("default AgentHooksEnabled=%v err=%v", got.AgentHooksEnabled, err)
	}
	t.Setenv("AGENT_HOOKS_ENABLED", "false")
	got, err := Load()
	if err != nil || got.AgentHooksEnabled {
		t.Fatalf("disabled AgentHooksEnabled=%v err=%v", got.AgentHooksEnabled, err)
	}
}

func TestLoadEventStreamMaxLen(t *testing.T) {
	for key, value := range map[string]string{
		"DATABASE_URL": "postgres://test", "VALKEY_URL": "redis://test",
		"ENCRYPTION_KEY": strings.Repeat("a", 64), "AGENT_SERVER_IMAGE": "test:latest",
		"INTERNAL_API_KEY": "test", "AGENT_RUNNER_ALLOWED_AGENT_IDS": "*",
		"SANDBOX_BACKEND": "docker",
	} {
		t.Setenv(key, value)
	}
	if DefaultEventStreamMaxLen != messaging.DefaultEventStreamMaxLen {
		t.Fatalf("config.DefaultEventStreamMaxLen = %d, messaging.DefaultEventStreamMaxLen = %d; they must match",
			DefaultEventStreamMaxLen, messaging.DefaultEventStreamMaxLen)
	}
	for _, tc := range []struct {
		name, raw string
		want      int64
		wantErr   bool
	}{
		{"unset uses default", "", DefaultEventStreamMaxLen, false},
		{"explicit value", "5000", 5000, false},
		{"zero disables trimming", "0", 0, false},
		{"negative", "-1", 0, true},
		{"not a number", "lots", 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("AGENT_EVENTS_STREAM_MAXLEN", tc.raw)
			settings, err := Load()
			if tc.wantErr {
				if err == nil || !strings.Contains(err.Error(), "AGENT_EVENTS_STREAM_MAXLEN") {
					t.Fatalf("Load() error = %v, want AGENT_EVENTS_STREAM_MAXLEN validation error", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if settings.EventStreamMaxLen != tc.want {
				t.Fatalf("EventStreamMaxLen = %d, want %d", settings.EventStreamMaxLen, tc.want)
			}
		})
	}
}

func TestLoadStatusStreamMaxLen(t *testing.T) {
	for key, value := range map[string]string{
		"DATABASE_URL": "postgres://test", "VALKEY_URL": "redis://test",
		"ENCRYPTION_KEY": strings.Repeat("a", 64), "AGENT_SERVER_IMAGE": "test:latest",
		"INTERNAL_API_KEY": "test", "AGENT_RUNNER_ALLOWED_AGENT_IDS": "*",
		"SANDBOX_BACKEND": "docker",
	} {
		t.Setenv(key, value)
	}
	if DefaultStatusStreamMaxLen != messaging.DefaultStatusStreamMaxLen {
		t.Fatalf("config.DefaultStatusStreamMaxLen = %d, messaging.DefaultStatusStreamMaxLen = %d; they must match",
			DefaultStatusStreamMaxLen, messaging.DefaultStatusStreamMaxLen)
	}
	for _, tc := range []struct {
		name, raw string
		want      int64
		wantErr   bool
	}{
		{"unset uses default", "", DefaultStatusStreamMaxLen, false},
		{"explicit value", "5000", 5000, false},
		{"zero disables trimming", "0", 0, false},
		{"negative", "-1", 0, true},
		{"not a number", "lots", 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("AGENT_STATUS_STREAM_MAXLEN", tc.raw)
			settings, err := Load()
			if tc.wantErr {
				if err == nil || !strings.Contains(err.Error(), "AGENT_STATUS_STREAM_MAXLEN") {
					t.Fatalf("Load() error = %v, want AGENT_STATUS_STREAM_MAXLEN validation error", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if settings.StatusStreamMaxLen != tc.want {
				t.Fatalf("StatusStreamMaxLen = %d, want %d", settings.StatusStreamMaxLen, tc.want)
			}
		})
	}
}
