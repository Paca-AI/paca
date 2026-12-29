package acpbridge

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/google/uuid"

	"github.com/Paca-AI/agent-runner/internal/agent"
	"github.com/Paca-AI/agent-runner/internal/messaging"
	"github.com/Paca-AI/agent-runner/internal/repository/postgres"
	"github.com/Paca-AI/agent-runner/internal/sandbox"
)

// helloTimeout bounds how long an unauthenticated WebSocket connection can
// sit open waiting for its first frame — mirrors routes/bridge.py's
// _HELLO_TIMEOUT_SECONDS.
const helloTimeout = 10 * time.Second

// helloReadLimit bounds the pre-auth frame. A hello carries only an agent id
// and a token or ticket, so a peer that has not authenticated yet must not be able to
// allocate the full bridge budget. The limit is raised once the token checks
// out, below in handleWS.
const helloReadLimit = 1 << 10

// maxPendingHellos caps concurrent unauthenticated handshakes. Excess
// upgrades are refused up front instead of occupying the 10s hello window.
const maxPendingHellos = 128

// helloSlots is the process-wide budget of unauthenticated handshakes.
var helloSlots = make(chan struct{}, maxPendingHellos)

// bridgeMessageReadLimit overrides coder/websocket's 32KiB default (see
// handleWS) — generous enough for a large tool-call payload (verbose
// command output, a sizeable file diff) without leaving this per-connection
// read buffer unbounded.
const bridgeMessageReadLimit = 10 * 1024 * 1024 // 10 MiB

// Server exposes the same HTTP surface routes/bridge.py does:
//   - GET  /agent-bridge/ws                    — the bridge daemon's WebSocket
//   - GET  /agent-bridge/status/{agentId}      — internal, proxied by services/api
//   - POST /agent-bridge/disconnect/{agentId}  — internal, ditto
//   - GET  /llm/models                         — proxied by services/api's
//     GetLLMModels; a static catalog, not a live LLM call
//
// Run in its own goroutine alongside messaging.Consumer.Run in
// cmd/agent-runner/main.go.
type Server struct {
	Registry      *Registry
	AgentRepo     *postgres.AgentRepository
	ConvRepo      *postgres.ConversationRepository
	Publisher     *messaging.Publisher
	InternalToken string
	// LLMModelsPath is the path to the static provider/model catalog file
	// (data/llm_models.json) served verbatim at GET /llm/models.
	LLMModelsPath string
	// RecheckInterval is how often an open bridge connection's credential is
	// checked again; zero means credentialRecheckInterval.
	RecheckInterval time.Duration

	// SandboxMgr/EnvironmentRepo back the static-environment endpoints in
	// environment_handlers.go (server-to-server, internal-token-guarded)
	// and the browser terminal WebSocket in terminal.go (public, ticket-
	// guarded) — see docs/ai-agent/environment-management.md. Both nil in
	// tests/tooling that never exercise either surface, which is safe:
	// every handler that reads them checks for nil first and fails the
	// individual request, not server startup.
	SandboxMgr      sandbox.FullBackend
	EnvironmentRepo *postgres.EnvironmentRepository
	// SSHKeyRepo backs both ExecuteCreateEnvironment's post-create sshd
	// bootstrap and the ssh-keys/sync endpoint (rendering
	// authorized_keys). SSHPortRangeStart/End gate the whole SSH feature —
	// both zero (the default) means ExecuteCreateEnvironment never assigns
	// a port at all (docs/ai-agent/environment-management.md's "Terminal /
	// SSH Access" section) — the environment's SSH port, once assigned, is
	// published directly by the backend (a Docker -p binding or a
	// Kubernetes NodePort Service entry — see
	// sandbox.EnvironmentConfig.PortMappings), never relayed through this
	// process.
	//
	// PortForwardRepo is the same idea for user-managed port forwards
	// (docs/ai-agent/environment-management.md's "Port Forwarding"
	// section) — reads/writes the environment_port_forwards rows
	// handlePortForwardsAssign/ExecuteRestartEnvironmentPorts assign host
	// ports to and read back to build a full PortMappings set.
	// PortForwardRangeStart/End is the same "both zero means never
	// configured" convention as SSH's own range.
	SSHKeyRepo            *postgres.SSHKeyRepository
	SSHPortRangeStart     int
	SSHPortRangeEnd       int
	PortForwardRepo       *postgres.PortForwardRepository
	PortForwardRangeStart int
	PortForwardRangeEnd   int
	// Backend is settings.SandboxBackend ("docker" or "kubernetes") —
	// echoed verbatim in ExecuteCreateEnvironment's response (its
	// createEnvironmentResponse.Backend field). Not derivable from a
	// sandbox.EnvironmentHandle (which carries only BackendRef/BaseURL, no
	// backend-kind field), so this is threaded through from config.Settings
	// instead — see environment_handlers.go's ExecuteCreateEnvironment.
	Backend string
	// MCPDevSourceDir mirrors config.Settings.MCPDevSourceDir — forwarded
	// into every sandbox.EnvironmentConfig this creates so a brand-new
	// environment gets the dev-mode bind mount from its very first
	// container, the same as executor.Executor's own copy does for every
	// later StartEnvironment call. See sandbox.EnvironmentConfig.
	// MCPDevSourceDir's doc comment.
	MCPDevSourceDir string

	Log Logger
}

// Routes returns the HTTP handler for all of the bridge's endpoints.
func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /agent-bridge/ws", s.handleWS)
	mux.HandleFunc("GET /agent-bridge/status/{agentId}", s.requireInternalToken(s.handleStatus))
	mux.HandleFunc("POST /agent-bridge/disconnect/{agentId}", s.requireInternalToken(s.handleDisconnect))
	mux.HandleFunc("GET /llm/models", s.handleLLMModels)
	s.registerEnvironmentRoutes(mux)
	s.registerTerminalRoute(mux)
	s.registerEnvironmentStatsRoute(mux)
	return mux
}

// requireInternalToken rejects a request missing the correct
// X-Internal-Token header — mirrors routes/bridge.py's
// _require_internal_key dependency. Constant-time comparison, matching
// Python's secrets.compare_digest.
func (s *Server) requireInternalToken(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := r.Header.Get("X-Internal-Token")
		if subtle.ConstantTimeCompare([]byte(token), []byte(s.InternalToken)) != 1 {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}

// helloFrame proves who is connecting with one of two credentials: the
// agent's long-lived bridge token, or a short-lived ticket services/api signs
// for an agent signed in with `paca agent login` (see ticket.go).
type helloFrame struct {
	Type    string `json:"type"`
	AgentID string `json:"agent_id"`
	Token   string `json:"token"`
	Ticket  string `json:"ticket"`
	// Capabilities is missing in the hello of an older bridge.
	Capabilities []string `json:"capabilities"`
}

// authenticateHello returns the agent the hello proves to be, or nil, and how
// to ask later whether the credential it used still does.
func (s *Server) authenticateHello(ctx context.Context, hello helloFrame, agentID uuid.UUID) (*agent.ACPConfig, stillValid) {
	if hello.Token != "" {
		hash := hashToken(hello.Token)
		cfg, err := s.AgentRepo.FindByBridgeTokenHash(ctx, hash)
		if err != nil {
			s.Log.Warn("acpbridge: bridge token lookup failed", "error", err)
			return nil, nil
		}
		if cfg == nil || cfg.ID != agentID {
			return nil, nil
		}
		return cfg, func(ctx context.Context) (bool, error) {
			now, err := s.AgentRepo.FindByBridgeTokenHash(ctx, hash)
			return now != nil && now.ID == agentID, err
		}
	}
	// An empty key would make every ticket forgeable.
	if s.InternalToken == "" {
		return nil, nil
	}
	opened, grantID, err := verifyBridgeTicket([]byte(s.InternalToken), hello.Ticket, agentID)
	if err == nil {
		err = s.Registry.consumeTicket(ctx, opened)
	}
	if err != nil {
		s.Log.Warn("acpbridge: bridge ticket refused", "agent_id", agentID, "error", err)
		return nil, nil
	}
	live := func(ctx context.Context) (bool, error) { return s.AgentRepo.AgentGrantLive(ctx, agentID, grantID) }
	// The grant may have been revoked since the ticket was signed.
	if ok, err := live(ctx); err != nil || !ok {
		s.Log.Warn("acpbridge: bridge ticket's sign-in is gone", "agent_id", agentID, "error", err)
		return nil, nil
	}
	cfg, err := s.AgentRepo.FindACPByID(ctx, agentID)
	if err != nil {
		s.Log.Warn("acpbridge: agent of bridge ticket not found", "agent_id", agentID, "error", err)
		return nil, nil
	}
	return cfg, live
}

// handleWS is the bridge daemon's WebSocket endpoint — mirrors
// routes/bridge.py's bridge_ws. The agent id and bridge token travel as a
// first WebSocket frame ("hello") sent right after the handshake
// completes, not as connection headers validated before accept — see
// routes/bridge.py's own doc comment on why (a wire-compatible,
// self-describing handshake that degrades gracefully across daemon/server
// version skew, which headers rejected pre-accept wouldn't).
func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	select {
	case helloSlots <- struct{}{}:
	default:
		// Refuse before upgrading: a saturated service must not accept more
		// sockets it cannot authenticate or bound.
		http.Error(w, "too many pending bridge handshakes", http.StatusServiceUnavailable)
		return
	}
	held := true
	release := func() {
		if held {
			<-helloSlots
			held = false
		}
	}
	defer release()

	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	conn.SetReadLimit(helloReadLimit)

	helloCtx, cancel := context.WithTimeout(r.Context(), helloTimeout)
	var hello helloFrame
	err = wsjson.Read(helloCtx, conn, &hello)
	cancel()
	if err != nil || hello.Type != "hello" || hello.AgentID == "" || (hello.Token == "" && hello.Ticket == "") {
		_ = conn.Close(4400, "invalid or missing hello frame")
		return
	}

	agentID, err := uuid.Parse(hello.AgentID)
	if err != nil {
		_ = conn.Close(4400, "invalid agent_id")
		return
	}

	cfg, valid := s.authenticateHello(r.Context(), hello, agentID)
	if cfg == nil {
		_ = conn.Close(4401, "unauthorized")
		return
	}

	// Authenticated: free the handshake budget and allow bridge-sized frames.
	release()
	conn.SetReadLimit(bridgeMessageReadLimit)

	// TODO: cover this raise with a post-auth frame above helloReadLimit
	// (the e2e fake bridge currently sends only a small event payload).

	sessionID, err := s.Registry.Register(r.Context(), agentID, cfg.ProjectID, wsConn{conn}, hello.Capabilities...)
	if err != nil {
		s.Log.Error("acpbridge: failed to register bridge connection", "agent_id", agentID, "error", err)
		_ = conn.Close(websocket.StatusInternalError, "registration failed")
		return
	}
	s.Log.Info("acpbridge: bridge connected", "agent_id", agentID)

	if err := wsjson.Write(r.Context(), conn, map[string]string{"type": "hello_ack"}); err != nil {
		s.Registry.Unregister(context.WithoutCancel(r.Context()), agentID, cfg.ProjectID, sessionID)
		return
	}

	relayCtx, stopRecheck := context.WithCancel(r.Context())
	defer stopRecheck()
	go s.recheck(relayCtx, conn, agentID, valid)
	s.relayMessages(relayCtx, conn, agentID, sessionID)

	s.Registry.Unregister(context.WithoutCancel(r.Context()), agentID, cfg.ProjectID, sessionID)
	s.Log.Info("acpbridge: bridge disconnected", "agent_id", agentID)
}

// relayMessages reads event/turn_status/ping messages from the daemon until
// the connection closes — mirrors bridge_ws's `while True: ... receive_json()`
// loop.
func (s *Server) relayMessages(ctx context.Context, conn *websocket.Conn, agentID uuid.UUID, sessionID string) {
	for {
		var msg map[string]any
		if err := wsjson.Read(ctx, conn, &msg); err != nil {
			var closeErr websocket.CloseError
			if !errors.As(err, &closeErr) {
				s.Log.Warn("acpbridge: bridge connection read failed", "agent_id", agentID, "error", err)
			}
			return
		}
		switch msgType, _ := msg["type"].(string); msgType {
		case "event":
			s.handleEventMessage(ctx, agentID, msg)
		case "turn_status":
			s.handleTurnStatusMessage(ctx, agentID, msg)
		case "ping":
			if err := s.Registry.Heartbeat(ctx, agentID, sessionID); err != nil {
				s.Log.Warn("acpbridge: failed to refresh heartbeat", "agent_id", agentID, "error", err)
			}
			if err := wsjson.Write(ctx, conn, map[string]string{"type": "pong"}); err != nil {
				return
			}
			if err := s.stopAbandonedTurns(ctx, conn, agentID, msg["waiting"]); err != nil {
				return
			}
		default:
			s.Log.Warn("acpbridge: unknown bridge message type", "agent_id", agentID, "type", msgType)
		}
	}
}

// maxWaitingPerPing bounds the lookups one ping can cause.
const maxWaitingPerPing = 100

// stopAbandonedTurns repeats a stop that the bridge missed. waiting is what its
// ping says: the conversations whose agent waits for a person's answer. A stop
// goes over Valkey Pub/Sub, so one sent while the bridge was away is lost, and
// a turn that waits would never end by itself: it would keep its session, and
// with it every other conversation on the same task, busy for good.
func (s *Server) stopAbandonedTurns(ctx context.Context, conn *websocket.Conn, agentID uuid.UUID, waiting any) error {
	ids, _ := waiting.([]any)
	for _, raw := range ids[:min(len(ids), maxWaitingPerPing)] {
		text, _ := raw.(string)
		convID, err := uuid.Parse(text)
		if err != nil {
			continue
		}
		running, err := s.ConvRepo.IsRunning(ctx, convID, agentID)
		if err != nil {
			s.Log.Warn("acpbridge: failed to check a waiting conversation", "conversation_id", convID, "error", err)
			continue
		}
		if running {
			continue
		}
		s.Log.Info("acpbridge: stopping a turn that waits although its conversation is over",
			"conversation_id", convID, "agent_id", agentID)
		if err := wsjson.Write(ctx, conn, map[string]string{"type": "stop_turn", "conversation_id": convID.String()}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) handleEventMessage(ctx context.Context, agentID uuid.UUID, msg map[string]any) {
	convIDStr, _ := msg["conversation_id"].(string)
	if convIDStr == "" {
		return
	}
	convID, err := uuid.Parse(convIDStr)
	if err != nil {
		return
	}

	ownerID, _, err := s.ConvRepo.GetConversationAgentType(ctx, convID)
	if err != nil || ownerID != agentID {
		s.Log.Warn("acpbridge: dropping event for a conversation not owned by this agent",
			"conversation_id", convID, "agent_id", agentID)
		return
	}

	projectID, ownerAccountID, err := s.ConvRepo.GetConversationRealtimeContext(ctx, convID)
	if err != nil {
		s.Log.Warn("acpbridge: failed to resolve realtime context", "conversation_id", convID, "error", err)
		return
	}
	eventIndex, err := s.ConvRepo.NextEventIndex(ctx, convID)
	if err != nil {
		s.Log.Warn("acpbridge: failed to allocate event index", "conversation_id", convID, "error", err)
		return
	}

	eventType, _ := msg["event_type"].(string)
	if eventType == "" {
		eventType = "ACPEvent"
	}
	eventSource, _ := msg["event_source"].(string)
	if eventSource == "" {
		eventSource = "agent"
	}
	// paca_acp_bridge.runner._event_payload serializes the ACP event once
	// with Pydantic and sends it as a JSON *string* (byte-for-byte, so it
	// never diverges from the SDK's own encoding — see commit 59fea550's
	// message on apps/cli). Re-marshaling that string here would
	// wrap it in another layer of quotes, turning the stored/broadcast
	// payload into a JSON string instead of the object it actually is —
	// which is exactly what made GET .../events 500 with "cannot unmarshal
	// string into ... map[string]interface{}" for every event a bridged
	// (acp-type) conversation persisted. Use the string's bytes directly;
	// only non-string payloads (or a missing one) need marshaling.
	var payload []byte
	if s, ok := msg["payload"].(string); ok {
		payload = []byte(s)
	} else {
		var err error
		payload, err = json.Marshal(msg["payload"])
		if err != nil {
			payload = []byte("{}")
		}
	}

	id := uuid.New()
	createdAt := time.Now().UTC()
	if err := s.ConvRepo.InsertEvent(ctx, id, convID, eventType, eventSource, eventIndex, payload, createdAt); err != nil {
		s.Log.Warn("acpbridge: failed to persist bridge event", "conversation_id", convID, "error", err)
	}
	if err := s.Publisher.PublishEvent(ctx, convID, projectID, eventType, eventSource, eventIndex, payload, "running"); err != nil {
		s.Log.Warn("acpbridge: failed to publish bridge event", "conversation_id", convID, "error", err)
	}
	if eventType == "permission_resolved" {
		// The agent goes on now, possibly long after its turn began. Without
		// this, reconciliation would take the age of a turn that no watchdog
		// covers any more for that of an orphan.
		if err := s.ConvRepo.TouchRunningConversation(ctx, convID); err != nil {
			s.Log.Warn("acpbridge: failed to refresh conversation", "conversation_id", convID, "error", err)
		}
	}
	if eventType == "turn_usage" {
		// Durably persisted/streamed above (so services/api's
		// conversationCols can sum/read it the same way it already does for
		// llm-type agents' turn_usage rows), but never broadcast to the live
		// chat transcript — mirrors internal/handler.Handler's own
		// turn_usage persistence, which likewise skips PublishRealtime: a
		// usage snapshot has no place there.
		return
	}
	// Full row, not just event_index — see
	// internal/handler.Handler.persistAndPublish's doc comment on why: the
	// frontend needs enough here to append the event directly instead of
	// re-fetching from GET .../events on every message.
	if err := s.Publisher.PublishRealtime(ctx, projectID, convID,
		fmt.Sprintf("agent.%s", eventType), map[string]any{
			"id":           id.String(),
			"event_index":  eventIndex,
			"event_type":   eventType,
			"event_source": eventSource,
			"payload":      json.RawMessage(payload),
			"created_at":   createdAt.Format(time.RFC3339Nano),
		}, ownerAccountID); err != nil {
		s.Log.Warn("acpbridge: failed to publish realtime bridge event", "conversation_id", convID, "error", err)
	}
}

func (s *Server) handleTurnStatusMessage(ctx context.Context, agentID uuid.UUID, msg map[string]any) {
	convIDStr, _ := msg["conversation_id"].(string)
	statusStr, hasStatus := msg["status"].(string)
	if convIDStr == "" || !hasStatus {
		return
	}
	convID, err := uuid.Parse(convIDStr)
	if err != nil {
		return
	}

	ownerID, _, err := s.ConvRepo.GetConversationAgentType(ctx, convID)
	if err != nil || ownerID != agentID {
		s.Log.Warn("acpbridge: dropping turn_status for a conversation not owned by this agent",
			"conversation_id", convID, "agent_id", agentID)
		return
	}

	var errMsg *string
	if m, ok := msg["error_message"].(string); ok && m != "" {
		errMsg = &m
	}
	// The bridge reports no cause beyond its error text, so a failed turn is
	// recorded as a generic interruption; any other status clears it.
	var interruptReason string
	if statusStr == "failed" {
		interruptReason = agent.InterruptError
	}
	if err := s.ConvRepo.UpdateStatusInterrupted(ctx, convID, statusStr, errMsg, interruptReason); err != nil {
		s.Log.Warn("acpbridge: failed to record turn_status", "conversation_id", convID, "error", err)
		return
	}
	// A terminal turn_status must also reach StreamAgentConversationStatus, the
	// same as handler.publishTerminalStatus does for sandboxed agents: it is the
	// only event services/api's AgentQueueConsumer runs AdvanceQueue on. Without
	// it, a conversation queued behind this agent stays "queued" forever once the
	// running turn ends — only a StopConversation (which publishes on its own)
	// would ever free it. Published before the realtime lookup below so a failure
	// there can't swallow it.
	if isTerminalStatus(statusStr) {
		if err := s.Publisher.PublishConversationStatus(ctx, convID, statusStr); err != nil {
			s.Log.Warn("acpbridge: failed to publish conversation status", "conversation_id", convID, "status", statusStr, "error", err)
		}
	}

	projectID, ownerAccountID, err := s.ConvRepo.GetConversationRealtimeContext(ctx, convID)
	if err != nil {
		s.Log.Warn("acpbridge: failed to resolve realtime context", "conversation_id", convID, "error", err)
		return
	}
	if err := s.Publisher.PublishRealtime(ctx, projectID, convID,
		fmt.Sprintf("agent.conversation.%s", statusStr), nil, ownerAccountID); err != nil {
		s.Log.Warn("acpbridge: failed to publish turn_status realtime event", "conversation_id", convID, "error", err)
	}
}

// handleStatus handles GET /agent-bridge/status/{agentId} — internal,
// proxied by services/api's GetACPBridgeStatus/GetGlobalACPBridgeStatus.
func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	agentID, err := uuid.Parse(r.PathValue("agentId"))
	if err != nil {
		http.Error(w, "invalid agentId", http.StatusBadRequest)
		return
	}
	online, err := s.Registry.IsOnline(r.Context(), agentID)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]bool{"connected": online})
}

// handleDisconnect handles POST /agent-bridge/disconnect/{agentId} —
// internal, called by services/api right after a bridge token is
// regenerated (see agent_handler.go's GenerateACPBridgeToken).
func (s *Server) handleDisconnect(w http.ResponseWriter, r *http.Request) {
	agentID, err := uuid.Parse(r.PathValue("agentId"))
	if err != nil {
		http.Error(w, "invalid agentId", http.StatusBadRequest)
		return
	}
	if err := s.Registry.Evict(r.Context(), agentID); err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]bool{"ok": true})
}

// handleLLMModels serves the static provider/model catalog from
// data/llm_models.json — used by the frontend's provider dropdown, proxied
// through services/api's GetLLMModels.
func (s *Server) handleLLMModels(w http.ResponseWriter, r *http.Request) {
	f, err := os.Open(s.LLMModelsPath)
	if err != nil {
		http.Error(w, "model catalog not available", http.StatusInternalServerError)
		return
	}
	defer func() { _ = f.Close() }()
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.Copy(w, f)
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
