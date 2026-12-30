package acp

import (
	"context"
	"encoding/json"
	"strconv"

	"github.com/Paca-AI/agent-runner/internal/hooks"
)

// isTerminalToolStatus reports whether a tool_call_update status ends the
// tool call, which is when tool.call.after hooks fire.
func isTerminalToolStatus(status string) bool {
	switch status {
	case "completed", "failed", "cancelled":
		return true
	default:
		return false
	}
}

// runToolCallAfterHooks executes matching tool.call.after hooks for one
// session/update frame, at most once per toolCallId per turn (fired tracks
// ids already handled). Non-terminal updates and turns without a gate are
// no-ops. Results are deliberately not surfaced: tool.call.after is
// observational, so a failing hook must never affect the turn.
func (c *Client) runToolCallAfterHooks(
	ctx context.Context,
	raw json.RawMessage,
	turnID int64,
	iteration int,
	toolNames map[string]gooseToolIdentity,
	fired map[string]bool,
) {
	gate := c.permissionGate
	if gate == nil {
		return
	}
	var call permissionToolCall
	if err := json.Unmarshal(raw, &call); err != nil {
		return
	}
	if !isTerminalToolStatus(call.Status) {
		return
	}
	if call.ToolCallID != "" {
		if fired[call.ToolCallID] {
			return
		}
		fired[call.ToolCallID] = true
	}
	tool, toolNamesForMatcher := call.context(toolNames[call.ToolCallID])
	for _, hook := range hooks.MatchingHooks(gate.Hooks, hooks.EventToolCallAfter, toolNamesForMatcher) {
		trigger := hooks.Trigger{
			Event:          hooks.EventToolCallAfter,
			HookID:         hook.ID,
			AgentID:        gate.AgentID,
			ProjectID:      gate.ProjectID,
			ConversationID: gate.ConversationID,
			Tool:           &tool,
			Turn: &hooks.TurnContext{
				ID:        strconv.FormatInt(turnID, 10),
				Iteration: iteration,
			},
			Workdir: gate.Workdir,
		}
		result := gate.Executor.Execute(ctx, hook, trigger)
		if gate.Log != nil && (result.Error != "" || result.TimedOut) {
			gate.Log.Warn("acp: tool.call.after hook failed",
				"hook_id", hook.ID, "exit_code", result.ExitCode,
				"timed_out", result.TimedOut, "error", result.Error)
		}
	}
}
