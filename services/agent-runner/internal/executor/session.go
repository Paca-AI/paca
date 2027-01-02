package executor

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/Paca-AI/agent-runner/internal/acp"
)

func (e *Executor) attachEnvironmentSession(ctx context.Context, client *acp.Client, conversationID uuid.UUID, workdir string, mcpServers []acp.MCPServerConfig) (string, bool, error) {
	if e.convRepo != nil {
		stored, err := e.convRepo.GetACPSessionID(ctx, conversationID)
		if err != nil {
			// A real error here (a DB blip, not "no session yet" — see
			// GetACPSessionID's own doc comment on that distinction) must
			// not fall through to NewSession: the fallback below persists
			// whatever session id it mints over the one already stored,
			// so treating a transient read failure as "no session" would
			// silently and permanently destroy this conversation's real,
			// resumable history the moment it happened to race a DB
			// hiccup. Fail the turn instead — it's retryable, and nothing
			// has been overwritten yet.
			return "", false, fmt.Errorf("executor: look up stored acp session id: %w", err)
		}
		if stored != "" {
			if loadErr := client.LoadSession(ctx, stored, workdir, mcpServers); loadErr == nil {
				return stored, false, nil
			} else {
				e.log.Warn("executor: failed to resume stored acp session, starting a fresh session",
					"conversation_id", conversationID, "session_id", stored, "error", loadErr)
			}
		}
	}

	sessionID, err := client.NewSession(ctx, workdir, mcpServers)
	if err != nil {
		return "", false, err
	}
	if e.convRepo != nil {
		if err := e.convRepo.SetACPSessionID(ctx, conversationID, sessionID); err != nil {
			e.log.Warn("executor: failed to persist new acp session id",
				"conversation_id", conversationID, "session_id", sessionID, "error", err)
		}
	}
	return sessionID, true, nil
}

// pacaMCPBinPath is the absolute path to the Paca MCP server's own
// executable inside the pinned Goose sandbox image
// (services/agent-server/Dockerfile) — `npm install -g @paca-ai/paca-mcp`
// creates this symlink automatically from the package's own `bin` field
// ({"paca": "./build/index.js"}), since that Dockerfile's npm prefix is
// /usr. ACP's schema requires McpServerStdio.command to be an absolute
// path ("Absolute path to the MCP server executable"), not a bare name
// resolved via PATH lookup. Confirmed by inspecting that exact image; if
// the image's Node install or the package's bin name ever moves, this
// must move with it.
//
// Deliberately NOT invoked via `npx -y @paca-ai/paca-mcp` (an earlier
// version of this constant pointed at /usr/bin/npx with those args) —
// measured directly inside a real sandbox container: npx added ~1.2s of
// its own overhead on top of this binary's own ~1.4s Node/import startup
// cost, entirely from npx's registry version-check, even though the
// package is already installed globally and npx never needed to install
// anything. That's real latency on every single conversation's cold
// start, for a check that can never find anything to do here — the image
// is rebuilt to update this package's version, not resolved freshly per
// session.
