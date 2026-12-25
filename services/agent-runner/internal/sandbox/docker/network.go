package docker

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"slices"

	"github.com/moby/moby/client"
)

// Sandboxes run code an LLM wrote, so they must not share a network with
// Postgres, Valkey or object storage. Manager.SandboxNetwork names a network
// that holds only what a sandbox legitimately calls (api, gateway) plus
// agent-runner, which calls the sandbox. Without it a sandbox joins
// agent-runner's own network, which in Compose is the control plane's.

// sandboxNetwork is the network a new sandbox is attached to when this
// process runs in a container.
func (m *Manager) sandboxNetwork(ctx context.Context) (string, error) {
	if m.SandboxNetwork != "" {
		return m.SandboxNetwork, nil
	}
	return m.ownNetworkName(ctx)
}

// ownNetworks lists the Docker networks this process's container is on.
func (m *Manager) ownNetworks(ctx context.Context) ([]string, error) {
	hostname, err := os.Hostname()
	if err != nil {
		return nil, fmt.Errorf("sandbox/docker: get own hostname: %w", err)
	}
	resp, err := m.docker.ContainerInspect(ctx, hostname, client.ContainerInspectOptions{})
	if err != nil {
		return nil, fmt.Errorf("sandbox/docker: inspect own container %s: %w", hostname, err)
	}
	var names []string
	if resp.Container.NetworkSettings != nil {
		for name := range resp.Container.NetworkSettings.Networks {
			names = append(names, name)
		}
	}
	return names, nil
}

// controlPlaneNetworks returns agent-runner's networks other than the sandbox
// one. An error means sandboxNet is not among them, so no sandbox on it could
// be reached.
func controlPlaneNetworks(own []string, sandboxNet string) ([]string, error) {
	if !slices.Contains(own, sandboxNet) {
		return nil, fmt.Errorf("sandbox/docker: agent-runner is not attached to SANDBOX_NETWORK %q (its networks: %v)", sandboxNet, own)
	}
	return slices.DeleteFunc(slices.Clone(own), func(n string) bool { return n == sandboxNet }), nil
}

// networkMoves returns the control-plane networks a sandbox attached to
// attached has to leave, and whether it first has to join sandboxNet. A
// sandbox on no control-plane network is left alone.
func networkMoves(attached, controlPlane []string, sandboxNet string) (join bool, leave []string) {
	for _, n := range attached {
		if slices.Contains(controlPlane, n) {
			leave = append(leave, n)
		}
	}
	return len(leave) > 0 && !slices.Contains(attached, sandboxNet), leave
}

// IsolateSandboxes checks SandboxNetwork at startup and moves sandboxes that
// an earlier version left on a control-plane network (long-lived
// environments, mostly) onto it. It does nothing when this process does not
// run in a container: sandboxes then get Docker's default bridge.
func (m *Manager) IsolateSandboxes(ctx context.Context) error {
	if !isInsideDocker() {
		return nil
	}
	if m.SandboxNetwork == "" {
		slog.Warn("SANDBOX_NETWORK is not set: agent sandboxes share agent-runner's network and can reach everything on it")
		return nil
	}
	own, err := m.ownNetworks(ctx)
	if err != nil {
		return err
	}
	controlPlane, err := controlPlaneNetworks(own, m.SandboxNetwork)
	if err != nil {
		return err
	}
	list, err := m.docker.ContainerList(ctx, client.ContainerListOptions{
		All:     true,
		Filters: client.Filters{}.Add("label", labelManaged+"=true"),
	})
	if err != nil {
		return fmt.Errorf("sandbox/docker: list sandboxes: %w", err)
	}
	for _, c := range list.Items {
		// One sandbox that can't be moved must not keep the rest exposed, or
		// stop agent-runner from starting.
		if err := m.isolate(ctx, c.ID, controlPlane); err != nil {
			slog.Error("could not move sandbox off the control-plane network", "container", c.ID, "error", err)
		}
	}
	return nil
}

// isolate moves one container off every network in controlPlane and onto
// SandboxNetwork. It joins before it leaves, so the container is never without
// a network.
func (m *Manager) isolate(ctx context.Context, containerID string, controlPlane []string) error {
	resp, err := m.docker.ContainerInspect(ctx, containerID, client.ContainerInspectOptions{})
	if err != nil {
		return fmt.Errorf("sandbox/docker: inspect container %s: %w", containerID, err)
	}
	if resp.Container.NetworkSettings == nil {
		return nil
	}
	var attached []string
	for name := range resp.Container.NetworkSettings.Networks {
		attached = append(attached, name)
	}
	join, leave := networkMoves(attached, controlPlane, m.SandboxNetwork)
	if join {
		if _, err := m.docker.NetworkConnect(ctx, m.SandboxNetwork, client.NetworkConnectOptions{Container: containerID}); err != nil {
			return fmt.Errorf("sandbox/docker: attach %s to %s: %w", containerID, m.SandboxNetwork, err)
		}
	}
	for _, n := range leave {
		if _, err := m.docker.NetworkDisconnect(ctx, n, client.NetworkDisconnectOptions{Container: containerID}); err != nil {
			return fmt.Errorf("sandbox/docker: detach %s from %s: %w", containerID, n, err)
		}
		slog.Info("moved sandbox off the control-plane network", "container", containerID, "network", n)
	}
	return nil
}
