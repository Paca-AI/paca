package acp

import (
	"encoding/json"
	"fmt"
)

// rpcRequest is what the client sends for every call it expects an answer to.
type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int64  `json:"id"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

// rpcNotification is the JSON-RPC notification form used by session/cancel.
type rpcNotification struct {
	JSONRPC string `json:"jsonrpc"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type cancelParams struct {
	SessionID string `json:"sessionId"`
}

type closeSessionParams struct {
	SessionID string `json:"sessionId"`
}

// rpcFrame is one SSE data frame. Goose uses both numeric and string request
// IDs, so rpcID preserves whichever form arrived.
type rpcFrame struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      *rpcID          `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

func (f rpcFrame) isNotification() bool { return f.ID == nil && f.Method != "" }
func (f rpcFrame) isResponse() bool     { return f.ID != nil && f.Method == "" }

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

func (e *rpcError) Error() string {
	if e.Data != nil {
		return fmt.Sprintf("%s: %v", e.Message, e.Data)
	}
	return e.Message
}

type initializeParams struct {
	ProtocolVersion    int            `json:"protocolVersion"`
	ClientCapabilities map[string]any `json:"clientCapabilities"`
}

// AuthMethod describes an authentication method supported by the ACP agent.
type AuthMethod struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

type initializeResult struct {
	AgentCapabilities struct {
		LoadSession         bool `json:"loadSession"`
		SessionCapabilities struct {
			Close *struct{} `json:"close"`
		} `json:"sessionCapabilities"`
	} `json:"agentCapabilities"`
}
