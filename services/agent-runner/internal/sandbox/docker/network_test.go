package docker

import (
	"context"
	"slices"
	"testing"
)

func TestSandboxNetwork_ConfiguredNetworkWins(t *testing.T) {
	// No Docker client: a configured network must not depend on inspecting
	// this process's own container, which is on several networks.
	m := &Manager{SandboxNetwork: "paca_sandbox"}
	got, err := m.sandboxNetwork(context.Background())
	if err != nil || got != "paca_sandbox" {
		t.Fatalf("sandboxNetwork() = %q, %v; want paca_sandbox", got, err)
	}
}

func TestControlPlaneNetworks(t *testing.T) {
	got, err := controlPlaneNetworks([]string{"paca_sandbox", "paca_default"}, "paca_sandbox")
	if err != nil || !slices.Equal(got, []string{"paca_default"}) {
		t.Fatalf("controlPlaneNetworks() = %v, %v; want [paca_default]", got, err)
	}
	if _, err := controlPlaneNetworks([]string{"paca_default"}, "paca_sandbox"); err == nil {
		t.Fatal("want an error when agent-runner is not on the sandbox network")
	}
}

func TestNetworkMoves(t *testing.T) {
	controlPlane := []string{"paca_default"}
	tests := []struct {
		name     string
		attached []string
		join     bool
		leave    []string
	}{
		{"made before the upgrade", []string{"paca_default", "paca-env-dind-1"}, true, []string{"paca_default"}},
		{"half moved", []string{"paca_default", "paca_sandbox"}, false, []string{"paca_default"}},
		{"already isolated", []string{"paca_sandbox"}, false, nil},
		{"another stack's sandbox", []string{"other_default"}, false, nil},
		{"dind sidecar", []string{"paca-env-dind-1"}, false, nil},
	}
	for _, tt := range tests {
		join, leave := networkMoves(tt.attached, controlPlane, "paca_sandbox")
		if join != tt.join || !slices.Equal(leave, tt.leave) {
			t.Errorf("%s: networkMoves() = %v, %v; want %v, %v", tt.name, join, leave, tt.join, tt.leave)
		}
	}
}
