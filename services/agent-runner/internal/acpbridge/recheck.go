package acpbridge

import (
	"context"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
)

// credentialRecheckInterval bounds how long a bridge stays connected after its
// credential is revoked and services/api could not ask for the disconnect.
const credentialRecheckInterval = 30 * time.Second

// stillValid asks whether the credential a connection was opened with would
// still open one.
type stillValid func(context.Context) (bool, error)

// recheck closes conn once its credential has been taken back. services/api
// asks for the disconnect when that happens, but that request can be lost, and
// the bridge would stay connected and be given work. It runs until ctx ends.
func (s *Server) recheck(ctx context.Context, conn *websocket.Conn, agentID uuid.UUID, valid stillValid) {
	every := s.RecheckInterval
	if every <= 0 {
		every = credentialRecheckInterval
	}
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		ok, err := valid(ctx)
		if err != nil {
			// Keep the connection: a database blip must not drop every bridge.
			s.Log.Warn("acpbridge: failed to recheck bridge credential", "agent_id", agentID, "error", err)
			continue
		}
		if !ok {
			s.Log.Info("acpbridge: closing a bridge whose credential was revoked", "agent_id", agentID)
			_ = conn.Close(4401, "unauthorized")
			return
		}
	}
}
