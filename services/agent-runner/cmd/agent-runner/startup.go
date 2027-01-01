package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/Paca-AI/agent-runner/internal/config"
	"github.com/Paca-AI/agent-runner/internal/sandbox"
	dockersandbox "github.com/Paca-AI/agent-runner/internal/sandbox/docker"
	k8ssandbox "github.com/Paca-AI/agent-runner/internal/sandbox/k8s"
)

// selects — dockersandbox.Manager (one Docker container per conversation,
// reached via a mounted /var/run/docker.sock) for "docker", or
// k8ssandbox.Manager (one Kubernetes Job per conversation) for
// "kubernetes". config.Load already rejects any other value, so the
// switch's default case here is unreachable in practice — kept as an
// explicit error rather than a silent fallback so a future third backend
// value can't slip through unwired.
//
// Returns sandbox.FullBackend, not sandbox.Backend — widened so the same
// value can drive both the disposable-per-conversation path (executor.
// Executor) and the static-environment path (internal/acpbridge's
// environment endpoints/terminal WS, and the idle reaper below).
// Backward compatible: FullBackend embeds Backend, so every existing call
// site that only needs Backend's four methods keeps compiling unchanged.
func newSandboxBackend(settings config.Settings) (sandbox.FullBackend, error) {
	switch settings.SandboxBackend {
	case "kubernetes":
		return k8ssandbox.NewManager(k8ssandbox.Options{
			Namespace:        settings.SandboxNamespace,
			CPULimit:         settings.SandboxCPULimit,
			MemoryLimit:      settings.SandboxMemoryLimit,
			PodReadyTimeout:  settings.SandboxPodReadyTimeout,
			ImagePullSecrets: settings.SandboxImagePullSecrets,
			AllowedImages:    settings.EnvironmentAllowedImages,
			// Read only by CreateEnvironment/StartEnvironment as the
			// fallback when sandbox.EnvironmentConfig.Image is empty — see
			// that field's own doc comment. Every ephemeral-sandbox call
			// still goes through executor.Options.Image (Start's cfg.Image
			// is always the caller-supplied one), unaffected by this.
			AgentServerImage: settings.AgentServerImage,
			// StorageClassName for every static environment's
			// PersistentVolumeClaim — see EnvironmentsStorageClassName's own
			// doc comment on why leaving this empty (the default) is
			// meaningfully different from hardcoding one.
			EnvironmentsStorageClassName: settings.SandboxEnvironmentsStorageClass,
			// Whether a docker_enabled sandbox may run at all on this
			// cluster — see SandboxDockerInSandbox's own doc comment.
			DockerInSandbox: settings.SandboxDockerInSandbox,
		})
	case "docker":
		mgr, err := dockersandbox.NewManager(settings.PortPoolStart, settings.PortPoolSize)
		if err != nil {
			return nil, err
		}
		// Same fallback role as k8ssandbox.Options.AgentServerImage above —
		// dockersandbox.NewManager takes no Options struct to set this at
		// construction time, so it's set directly on the returned *Manager
		// instead.
		mgr.AgentServerImage = settings.AgentServerImage
		mgr.SandboxNetwork = settings.SandboxNetwork
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if err := mgr.IsolateSandboxes(ctx); err != nil {
			return nil, err
		}
		return mgr, nil
	default:
		return nil, fmt.Errorf("main: unknown SANDBOX_BACKEND %q", settings.SandboxBackend)
	}
}

// runHTTPServer serves internal/acpbridge.Server's routes until ctx is
// done, then shuts down gracefully. Mirrors services/ai-agent's uvicorn
// process — one Go binary now covers both the trigger-consuming role
// consumer.Run drives and the ACP bridge role this covers, the same way
// services/ai-agent's single asyncio event loop did.
func runHTTPServer(ctx context.Context, srv *http.Server, log *slog.Logger) {
	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("agent-runner: acp bridge http server failed", "error", err)
		}
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			log.Warn("agent-runner: acp bridge http server shutdown error", "error", err)
		}
	}
}
