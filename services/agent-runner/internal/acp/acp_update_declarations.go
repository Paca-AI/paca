package acp

import (
	"encoding/json"
	"strings"
)

// SessionUpdateKind identifies the kind of update emitted during an ACP turn.
type SessionUpdateKind string

const (
	// UpdateAgentMessageChunk identifies an agent message chunk update.
	UpdateAgentMessageChunk SessionUpdateKind = "agent_message_chunk"
	// UpdateToolCall identifies a tool call update.
	UpdateToolCall SessionUpdateKind = "tool_call"
	// UpdateToolCallUpdate identifies a tool call progress update.
	UpdateToolCallUpdate SessionUpdateKind = "tool_call_update"
	// UpdateUsage identifies a usage update.
	UpdateUsage SessionUpdateKind = "usage_update"
	// UpdateHookRun identifies a hook execution update.
	UpdateHookRun SessionUpdateKind = "hook_run"
)

// UsageUpdate reports usage consumed during an ACP turn.
type UsageUpdate struct {
	Used int64 `json:"used"`
	Size int64 `json:"size"`
	Cost *Cost `json:"cost,omitempty"`
}

// Cost reports the monetary cost associated with usage.
type Cost struct {
	Amount   float64 `json:"amount"`
	Currency string  `json:"currency"`
}

type sessionUpdateNotification struct {
	SessionID string                `json:"sessionId"`
	Update    sessionUpdateEnvelope `json:"update"`
}

type sessionUpdateEnvelope struct {
	Kind SessionUpdateKind
	raw  json.RawMessage
}

func (e *sessionUpdateEnvelope) UnmarshalJSON(data []byte) error {
	var disc struct {
		SessionUpdate SessionUpdateKind `json:"sessionUpdate"`
	}
	if err := json.Unmarshal(data, &disc); err != nil {
		return err
	}
	e.Kind = disc.SessionUpdate
	e.raw = append(json.RawMessage(nil), data...)
	return nil
}

// AgentMessageChunk contains a piece of an agent response.
type AgentMessageChunk struct {
	Content ContentBlock `json:"content"`
}

// ToolCall describes a tool invocation emitted by the agent.
type ToolCall struct {
	ToolCallID string `json:"toolCallId"`
	Title      string `json:"title"`
}

// ToolCallUpdate reports the status and content of a tool invocation.
type ToolCallUpdate struct {
	ToolCallID string            `json:"toolCallId"`
	Status     string            `json:"status"`
	Content    []toolCallContent `json:"content"`
}

type toolCallContent struct {
	Type    string       `json:"type"`
	Content ContentBlock `json:"content"`
}

// Text joins the textual content blocks in the tool update.
func (u ToolCallUpdate) Text() string {
	var out strings.Builder
	for _, c := range u.Content {
		out.WriteString(c.Content.Text)
	}
	return out.String()
}
