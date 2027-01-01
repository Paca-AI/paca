package acp

import (
	"encoding/json"
	"strings"
)

type SessionUpdateKind string

const (
	UpdateAgentMessageChunk SessionUpdateKind = "agent_message_chunk"
	UpdateToolCall          SessionUpdateKind = "tool_call"
	UpdateToolCallUpdate    SessionUpdateKind = "tool_call_update"
	UpdateUsage             SessionUpdateKind = "usage_update"
	UpdateHookRun           SessionUpdateKind = "hook_run"
)

type UsageUpdate struct {
	Used int64 `json:"used"`
	Size int64 `json:"size"`
	Cost *Cost `json:"cost,omitempty"`
}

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

type AgentMessageChunk struct {
	Content ContentBlock `json:"content"`
}

type ToolCall struct {
	ToolCallID string `json:"toolCallId"`
	Title      string `json:"title"`
}

type ToolCallUpdate struct {
	ToolCallID string            `json:"toolCallId"`
	Status     string            `json:"status"`
	Content    []toolCallContent `json:"content"`
}

type toolCallContent struct {
	Type    string       `json:"type"`
	Content ContentBlock `json:"content"`
}

func (u ToolCallUpdate) Text() string {
	var out strings.Builder
	for _, c := range u.Content {
		out.WriteString(c.Content.Text)
	}
	return out.String()
}
