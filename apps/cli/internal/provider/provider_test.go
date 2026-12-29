package provider

import (
	"reflect"
	"testing"
)

func TestResolveBuiltinProviderUsesDefaultCommand(t *testing.T) {
	cmd, err := ResolveCommand("claude-code", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cmd[0] != "npx" || cmd[1] != "-y" {
		t.Fatalf("command = %v, want it to start with [npx -y ...]", cmd)
	}
}

func TestResolveGooseUsesLocalOverride(t *testing.T) {
	// goose isn't an OpenHands built-in — this is a local addition, so it's
	// tested for the exact literal command rather than a prefix.
	cmd, err := ResolveCommand("goose", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{"goose", "acp"}
	if !reflect.DeepEqual(cmd, want) {
		t.Fatalf("command = %v, want %v", cmd, want)
	}
}

func TestResolveNamedProviderIgnoresExplicitCommand(t *testing.T) {
	// A named built-in's default always wins over an explicit command —
	// only "custom" ever consults it.
	cmd, err := ResolveCommand("goose", []string{"should-be-ignored"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{"goose", "acp"}
	if !reflect.DeepEqual(cmd, want) {
		t.Fatalf("command = %v, want %v", cmd, want)
	}
}

func TestResolveCustomProviderUsesExplicitCommand(t *testing.T) {
	cmd, err := ResolveCommand("custom", []string{"my-server", "--flag"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{"my-server", "--flag"}
	if !reflect.DeepEqual(cmd, want) {
		t.Fatalf("command = %v, want %v", cmd, want)
	}
}

func TestResolveCustomProviderWithoutCommandErrors(t *testing.T) {
	if _, err := ResolveCommand("custom", nil); err == nil {
		t.Fatal("expected an error for custom provider with no explicit command")
	}
}

func TestResolveUnknownProviderFallsBackToExplicitCommand(t *testing.T) {
	cmd, err := ResolveCommand("not-a-real-provider", []string{"fallback-cmd"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{"fallback-cmd"}
	if !reflect.DeepEqual(cmd, want) {
		t.Fatalf("command = %v, want %v", cmd, want)
	}
}

func TestResolveOpenCodeDefaultCommandWinsOverExplicit(t *testing.T) {
	want := []string{"opencode", "acp"}
	for _, explicit := range [][]string{nil, {"should-be-ignored"}} {
		cmd, err := ResolveCommand("opencode", explicit)
		if err != nil {
			t.Fatalf("ResolveCommand: %v", err)
		}
		if !reflect.DeepEqual(cmd, want) {
			t.Errorf("ResolveCommand(opencode, %v) = %v, want %v", explicit, cmd, want)
		}
	}
}

func TestResolveUnknownProviderWithoutExplicitCommandErrors(t *testing.T) {
	if _, err := ResolveCommand("not-a-real-provider", nil); err == nil {
		t.Fatal("expected an error for an unknown provider with no explicit command")
	}
}

func TestPermissionModeKnownAndUnknownProviders(t *testing.T) {
	cases := map[string]string{
		"claude-code": "bypassPermissions",
		"codex":       "agent-full-access",
		"gemini-cli":  "default",
		"goose":       "",
		"opencode":    "",
		"custom":      "",
		"unknown":     "",
	}
	for provider, want := range cases {
		if got := PermissionMode(provider); got != want {
			t.Errorf("PermissionMode(%q) = %q, want %q", provider, got, want)
		}
	}
}

func TestModelEnv(t *testing.T) {
	if got := ModelEnv("claude-code", "my-model"); len(got) != 1 || got[0] != "ANTHROPIC_MODEL=my-model" {
		t.Errorf("claude-code ModelEnv = %v", got)
	}
	if got := ModelEnv("claude-code", ""); got != nil {
		t.Errorf("empty model must add no env, got %v", got)
	}
	if got := ModelEnv("codex", "gpt-5"); got != nil {
		t.Errorf("codex has no env mechanism, got %v", got)
	}
}

// The claude-code default must launch an adapter new enough to support the
// models Paca offers. claude-agent-acp@0.44.0 bundles Claude Code 2.1.170,
// which rejects claude-opus-5-5 with "version 2.1.280 or newer is required".
func TestClaudeCodeDefaultUsesCurrentAdapter(t *testing.T) {
	cmd, err := ResolveCommand("claude-code", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{"npx", "-y", "@agentclientprotocol/claude-agent-acp@0.107.0"}
	if !reflect.DeepEqual(cmd, want) {
		t.Fatalf("command = %v, want %v", cmd, want)
	}
}

func TestAskSettings(t *testing.T) {
	for name, want := range map[string]struct{ mode, env string }{
		"claude-code": {mode: "default"},
		"codex":       {mode: "read-only"},
		"goose":       {env: "GOOSE_MODE=approve"},
		"custom":      {},
	} {
		env := ""
		if entries := AskEnv(name); len(entries) > 0 {
			env = entries[0]
		}
		if AskMode(name) != want.mode || env != want.env {
			t.Errorf("%s: mode %q, env %q; want %+v", name, AskMode(name), env, want)
		}
	}
}

func TestActsUnasked(t *testing.T) {
	for _, tc := range []struct {
		provider, mode string
		want           bool
	}{
		{"codex", "agent-full-access", true},
		{"codex", "agent", true}, // its default edits the workspace unasked
		{"codex", "read-only", false},
		{"claude-code", "bypassPermissions", true},
		{"claude-code", "default", false},
		{"claude-code", "acceptEdits", false}, // the user's own choice
		{"gemini-cli", "default", false},
		{"custom", "", false},
	} {
		if got := ActsUnasked(tc.provider, tc.mode); got != tc.want {
			t.Errorf("ActsUnasked(%q, %q) = %v, want %v", tc.provider, tc.mode, got, tc.want)
		}
	}
}
