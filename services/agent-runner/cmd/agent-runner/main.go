// Command agent-runner consumes paca:agent:triggers for llm-type agents,
// runs each conversation in a dedicated Goose sandbox container over ACP,
// and publishes events back to paca:agent:events — the Go replacement for
// services/ai-agent's llm-type execution path.
//
// This file is deliberately thin — it only constructs dependencies and
// wires them into a handler.Handler. The actual per-message behavior lives
// in internal/handler so it can be driven directly by tests (including
// test/e2e's real-infra suite) without going through the full binary.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/Paca-AI/agent-runner/internal/acpbridge"
	"github.com/Paca-AI/agent-runner/internal/bundledskills"
	"github.com/Paca-AI/agent-runner/internal/chatsandbox"
	"github.com/Paca-AI/agent-runner/internal/config"
	"github.com/Paca-AI/agent-runner/internal/executor"
	"github.com/Paca-AI/agent-runner/internal/handler"
	"github.com/Paca-AI/agent-runner/internal/messaging"
	"github.com/Paca-AI/agent-runner/internal/registry"
	"github.com/Paca-AI/agent-runner/internal/repository/postgres"
	"github.com/Paca-AI/agent-runner/internal/secret"
)

// idleReaperInterval is how often the chat-sandbox idle reaper wakes up to
// check for conversations past ChatSandboxIdleTimeout — mirrors
// reap_idle_chat_sandboxes's asyncio.sleep(20).
const idleReaperInterval = 20 * time.Second

// environmentReaperInterval is how often the static-environment idle
// reaper wakes up to check for environments past their own per-row
// idle_timeout_minutes (see EnvironmentRepository.ListIdleRunningEnvironments).
// A static environment's idle timeout is measured in minutes (environments.
// idle_timeout_minutes, DB default 60) — much coarser than a chat
// sandbox's (idleReaperInterval above polls every 20s for a timeout
// usually measured in a few minutes), so polling once a minute is plenty
// responsive at that grain without adding meaningful extra DB load.
const environmentReaperInterval = 1 * time.Minute

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))

	if err := run(log); err != nil {
		log.Error("agent-runner: fatal", "error", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	settings, err := config.Load()
	if err != nil {
		return err
	}

	db, err := postgres.Open(settings.DatabaseURL)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	redisOpts, err := redis.ParseURL(settings.ValkeyURL)
	if err != nil {
		return fmt.Errorf("main: parse VALKEY_URL: %w", err)
	}
	redisClient := redis.NewClient(redisOpts)
	defer func() { _ = redisClient.Close() }()

	keyBytes, err := secret.DecodeHexKey(settings.EncryptionKey)
	if err != nil {
		return fmt.Errorf("main: %w", err)
	}
	encryptor, err := secret.NewEncryptor(keyBytes)
	if err != nil {
		return fmt.Errorf("main: %w", err)
	}

	sandboxBackend, err := newSandboxBackend(settings)
	if err != nil {
		return fmt.Errorf("main: %w", err)
	}

	envRepo := postgres.NewEnvironmentRepository(db)
	sshKeyRepo := postgres.NewSSHKeyRepository(db)
	portForwardRepo := postgres.NewPortForwardRepository(db)
	convRepo := postgres.NewConversationRepository(db)

	exec := executor.New(sandboxBackend, envRepo, convRepo, portForwardRepo, encryptor, executor.Options{
		Image:             settings.AgentServerImage,
		AgentKeys:         postgres.NewAgentKeyRepository(db, keyBytes),
		PacaAPIURL:        settings.PacaAPIURL,
		PacaGatewayURL:    settings.PacaGatewayURL,
		MCPDevSourceDir:   settings.MCPDevSourceDir,
		PortForwardHost:   settings.PortForwardHost,
		AgentHooksEnabled: settings.AgentHooksEnabled,
	}, log)

	chatSandboxes := chatsandbox.New()
	// providerCLIEnvClients is handler.Handler.ProviderCLIEnvClients — see
	// that field's own doc comment for why provider_cli environment
	// conversations need a persistent-client registry when ordinary llm/acp
	// ones don't. A second chatsandbox.Registry instance, deliberately kept
	// separate from chatSandboxes above: the two have different lifecycles
	// (this one only ever holds environment-attached conversations, whose
	// container the registry never owns/stops) and mixing them into one map
	// would make TeardownPausedChatSandbox's chat-specific status/StopSandbox
	// side effects fire for a provider_cli entry too.
	providerCLIEnvClients := chatsandbox.New()
	inFlight := registry.New()
	publisher := messaging.NewPublisher(
		redisClient,
		messaging.WithEventStreamMaxLen(settings.EventStreamMaxLen),
		messaging.WithStatusStreamMaxLen(settings.StatusStreamMaxLen),
	)
	agentRepo := postgres.NewAgentRepository(db).WithEncryptor(encryptor)

	acpRegistry := acpbridge.New(redisClient, publisher, log)
	acpDispatcher := &acpbridge.Dispatcher{
		Registry:  acpRegistry,
		ConvRepo:  convRepo,
		Publisher: publisher,
		Log:       log,
	}

	h := &handler.Handler{
		Gate:                  config.NewGate(settings.AllowedAgentIDs),
		AgentRepo:             agentRepo,
		ConvRepo:              convRepo,
		BundledSkills:         bundledskills.NewClient(settings.PacaAPIURL),
		Publisher:             publisher,
		Executor:              exec,
		InFlight:              inFlight,
		ChatSandboxes:         chatSandboxes,
		ProviderCLIEnvClients: providerCLIEnvClients,
		ACPDispatcher:         acpDispatcher,
		ACPRegistry:           acpRegistry,
		EnvironmentRepo:       envRepo,
		Log:                   log,
	}

	consumer := messaging.NewConsumer(redisClient, settings.WorkerConcurrency, h.Handle, h.HandleControl, log).
		WithHeartbeat(h.StartConversationHeartbeat)

	acpServer := &acpbridge.Server{
		Registry:              acpRegistry,
		AgentRepo:             agentRepo,
		ConvRepo:              convRepo,
		Publisher:             publisher,
		InternalToken:         settings.InternalAPIKey,
		LLMModelsPath:         settings.LLMModelsPath,
		SandboxMgr:            sandboxBackend,
		EnvironmentRepo:       envRepo,
		SSHKeyRepo:            sshKeyRepo,
		SSHPortRangeStart:     settings.SSHBastionPortRangeStart,
		SSHPortRangeEnd:       settings.SSHBastionPortRangeEnd,
		PortForwardRepo:       portForwardRepo,
		PortForwardRangeStart: settings.PortForwardRangeStart,
		PortForwardRangeEnd:   settings.PortForwardRangeEnd,
		Backend:               settings.SandboxBackend,
		MCPDevSourceDir:       settings.MCPDevSourceDir,
		Log:                   log,
	}
	envCommandConsumer := messaging.NewEnvironmentCommandConsumer(
		redisClient,
		settings.EnvironmentProvisionConcurrency,
		acpServer.ExecuteEnvironmentCommand,
		log,
	)

	httpServer := &http.Server{Addr: settings.HTTPAddr, Handler: acpServer.Routes()}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	log.Info("agent-runner: starting",
		"image", settings.AgentServerImage,
		"sandbox_backend", settings.SandboxBackend,
		"allowed_agent_ids", settings.AllowedAgentIDs,
		"chat_sandbox_idle_timeout", settings.ChatSandboxIdleTimeout,
		"http_addr", settings.HTTPAddr,
		"mcp_dev_source_dir", settings.MCPDevSourceDir,
	)
	// Backgrounded, not awaited — see reconcileEnvironmentsOnStartup's own
	// doc comment for why blocking here used to be a crash-loop risk.
	go reconcileEnvironmentsOnStartup(ctx, envRepo, encryptor, acpServer, settings.MCPDevSourceDir, log)
	go reconcileRunningConversationsOnStartup(ctx, convRepo, sandboxBackend, publisher, log)
	go reapStaleConversations(ctx, convRepo, publisher, func(conv postgres.RunningConversation) bool {
		return acpDispatcher.Watching(conv.ID) || acpDispatcher.AwaitingAnswer(ctx, conv.ID)
	}, log)
	go reapIdleChatSandboxes(ctx, h, chatSandboxes, inFlight, settings.ChatSandboxIdleTimeout, log)
	go reapIdleProviderCLIClients(ctx, h, providerCLIEnvClients, inFlight, settings.ChatSandboxIdleTimeout, log)
	go reapIdleEnvironments(ctx, envRepo, sandboxBackend, log)
	go runHTTPServer(ctx, httpServer, log)
	go envCommandConsumer.Run(ctx)
	consumer.Run(ctx)
	// Give turns the shutdown just cut off a bounded window to record their
	// "runner_shutdown" status (handler.recordShutdownInterruption) before
	// exiting. Kept under the 10s `docker stop` default grace period.
	if !consumer.WaitForInFlight(shutdownDrainTimeout) {
		log.Warn("agent-runner: shutting down with turns still in flight; startup reconciliation will fail them as orphaned")
	}
	return nil
}

// shutdownDrainTimeout bounds how long shutdown waits for in-flight turns to
// record how they ended — see messaging.Consumer.WaitForInFlight.
const shutdownDrainTimeout = 8 * time.Second
