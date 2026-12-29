package acp

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/Paca-AI/agent-runner/internal/hooks"
)

// PermissionGate configures tool.call.before hooks for session/request_permission.
// Set it before Prompt; without a gate, permission requests are auto-approved.
type PermissionGate struct {
	// Executor runs matching hooks through the sandbox.
	Executor hooks.Executor
	// Hooks are evaluated in Position order; an empty list auto-approves.
	Hooks []hooks.Hook
	// AgentID, ProjectID, and ConversationID populate the hook trigger.
	AgentID        string
	ProjectID      string
	ConversationID string
	// Workdir is the sandbox working directory passed to each hook.
	Workdir string
}

// SetPermissionGate configures hooks used for tool permission requests.
func (c *Client) SetPermissionGate(gate PermissionGate) {
	c.permissionGate = &gate
}

type permissionOption struct {
	OptionID string `json:"optionId"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
}

type permissionRequestParams struct {
	SessionID string             `json:"sessionId"`
	ToolCall  json.RawMessage    `json:"toolCall"`
	Options   []permissionOption `json:"options"`
}

type permissionToolCall struct {
	ToolCallID string          `json:"toolCallId"`
	Title      string          `json:"title"`
	Name       string          `json:"name"`
	Kind       string          `json:"kind"`
	Status     string          `json:"status"`
	RawInput   json.RawMessage `json:"rawInput"`
}

func (t permissionToolCall) context(known gooseToolIdentity) (hooks.ToolContext, []string) {
	candidates := make([]string, 0, 2)
	name := known.canonicalName()
	if name != "" {
		candidates = append(candidates, name)
		if known.ToolName != "" && known.ToolName != name {
			candidates = append(candidates, known.ToolName)
		}
	} else {
		switch {
		case t.Name != "":
			name = t.Name
		case t.Title != "":
			name = titleToolName(t.Title)
		case t.Kind != "":
			name = t.Kind
		}
		if name != "" {
			candidates = append(candidates, name)
		}
	}
	var args any
	if len(t.RawInput) > 0 {
		if err := json.Unmarshal(t.RawInput, &args); err != nil {
			args = string(t.RawInput)
		}
	}
	return hooks.ToolContext{Name: name, Args: args, Status: t.Status}, candidates
}

type rpcResponse struct {
	JSONRPC string    `json:"jsonrpc"`
	ID      rpcID     `json:"id"`
	Result  any       `json:"result,omitempty"`
	Error   *rpcError `json:"error,omitempty"`
}

func isIncomingRequest(frame rpcFrame) bool {
	return frame.ID != nil && frame.Method != ""
}

func selectedOutcome(optionID string) map[string]any {
	return map[string]any{
		"outcome": map[string]any{
			"outcome":  "selected",
			"optionId": optionID,
		},
	}
}

func cancelledOutcome() map[string]any {
	return map[string]any{
		"outcome": map[string]any{
			"outcome": "cancelled",
		},
	}
}

func allowPermissionOutcome(options []permissionOption) map[string]any {
	for _, option := range options {
		if option.Kind == "allow_once" {
			return selectedOutcome(option.OptionID)
		}
	}
	for _, option := range options {
		if strings.HasPrefix(option.Kind, "allow") {
			return selectedOutcome(option.OptionID)
		}
	}
	if len(options) > 0 {
		return selectedOutcome(options[0].OptionID)
	}
	return selectedOutcome("allow_once")
}

func denyPermissionOutcome(options []permissionOption) map[string]any {
	for _, option := range options {
		if option.Kind == "reject_once" {
			return selectedOutcome(option.OptionID)
		}
	}
	for _, option := range options {
		if strings.HasPrefix(option.Kind, "reject") {
			return selectedOutcome(option.OptionID)
		}
	}
	return cancelledOutcome()
}

func titleToolName(title string) string {
	name := strings.TrimSpace(title)
	if i := strings.Index(name, " · "); i > 0 {
		name = name[:i]
	}
	if i := strings.LastIndex(name, ": "); i >= 0 {
		name = name[i+2:]
	}
	return strings.TrimSpace(name)
}

func matchingPermissionHooks(all []hooks.Hook, toolNames []string) []hooks.Hook {
	ordered := append([]hooks.Hook(nil), all...)
	sort.SliceStable(ordered, func(i, j int) bool {
		return ordered[i].Position < ordered[j].Position
	})
	matched := make([]hooks.Hook, 0, len(ordered))
	for _, hook := range ordered {
		if !hook.Enabled || hook.Event != hooks.EventToolCallBefore {
			continue
		}
		if !matcherMatchesTool(hook.Matcher, toolNames) {
			continue
		}
		matched = append(matched, hook)
	}
	return matched
}

func matcherMatchesTool(matcher string, toolNames []string) bool {
	if matcher == "" || matcher == "*" {
		return true
	}
	for _, name := range toolNames {
		if matcher == name {
			return true
		}
	}
	return false
}

func (c *Client) permissionOutcome(
	ctx context.Context,
	frame rpcFrame,
	turnID int64,
	iteration int,
	toolNames map[string]gooseToolIdentity,
) map[string]any {
	var params permissionRequestParams
	if err := json.Unmarshal(frame.Params, &params); err != nil {
		return allowPermissionOutcome(nil)
	}
	gate := c.permissionGate
	if gate == nil {
		return allowPermissionOutcome(params.Options)
	}
	var toolCall permissionToolCall
	_ = json.Unmarshal(params.ToolCall, &toolCall)
	var known gooseToolIdentity
	if toolCall.ToolCallID != "" {
		known = toolNames[toolCall.ToolCallID]
	}
	tool, toolNamesForMatcher := toolCall.context(known)
	for _, hook := range matchingPermissionHooks(gate.Hooks, toolNamesForMatcher) {
		trigger := hooks.Trigger{
			Event:          hooks.EventToolCallBefore,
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
		if result.Decision == hooks.DecisionBlock {
			return denyPermissionOutcome(params.Options)
		}
	}
	return allowPermissionOutcome(params.Options)
}

func (c *Client) handleServerRequest(
	ctx context.Context,
	frame rpcFrame,
	turnID int64,
	iteration int,
	toolNames map[string]gooseToolIdentity,
) error {
	var result any
	var rpcErr *rpcError
	switch frame.Method {
	case "session/request_permission":
		result = c.permissionOutcome(ctx, frame, turnID, iteration, toolNames)
	default:
		rpcErr = &rpcError{Code: -32601, Message: "Method not found: " + frame.Method}
	}
	return c.respond(ctx, *frame.ID, c.sessionID, result, rpcErr)
}

func (c *Client) respond(
	ctx context.Context,
	id rpcID,
	sessionID string,
	result any,
	rpcErr *rpcError,
) error {
	body, err := json.Marshal(rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result:  result,
		Error:   rpcErr,
	})
	if err != nil {
		return fmt.Errorf("encoding response: %w", err)
	}
	return c.send(ctx, body, sessionID)
}
