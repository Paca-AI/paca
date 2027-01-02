package acp

import "encoding/json"

// NewSessionParams contains the arguments for creating an ACP session.
type NewSessionParams struct {
	Cwd        string            `json:"cwd"`
	MCPServers []MCPServerConfig `json:"mcpServers"`
	Meta       *NewSessionMeta   `json:"_meta,omitempty"`
}

// NewSessionMeta contains optional metadata for a new ACP session.
type NewSessionMeta struct {
	EnabledExtensions []GooseExtension `json:"enabledExtensions"`
}

// GooseExtension enables a Goose ACP extension for a session.
type GooseExtension struct {
	Type    string             `json:"type"`
	Name    string             `json:"name,omitempty"`
	Server  *UntaggedMcpServer `json:"server,omitempty"`
	EnvKeys []string           `json:"envKeys,omitempty"`
}

// UntaggedMcpServer describes an MCP server in Goose's extension format.
type UntaggedMcpServer struct {
	Type    string         `json:"type,omitempty"`
	Name    string         `json:"name"`
	Command string         `json:"command,omitempty"`
	Args    *[]string      `json:"args,omitempty"`
	Env     *[]EnvVariable `json:"env,omitempty"`
	URL     string         `json:"url,omitempty"`
	Headers *[]HTTPHeader  `json:"headers,omitempty"`
}

// McpServerType identifies the transport used by an MCP server.
type McpServerType string

const (
	// McpServerStdio identifies an MCP server using standard input/output.
	McpServerStdio McpServerType = "stdio"
	// McpServerHTTP identifies an MCP server using HTTP.
	McpServerHTTP McpServerType = "http"
	// McpServerSSE identifies an MCP server using server-sent events.
	McpServerSSE McpServerType = "sse"
)

// MCPServerConfig contains the connection details for an MCP server.
type MCPServerConfig struct {
	Type    McpServerType  `json:"type"`
	Name    string         `json:"name"`
	Command string         `json:"command,omitempty"`
	Args    *[]string      `json:"args,omitempty"`
	Env     *[]EnvVariable `json:"env,omitempty"`
	URL     string         `json:"url,omitempty"`
	Headers *[]HTTPHeader  `json:"headers,omitempty"`
}

// EnvVariable is an environment variable passed to an MCP server.
type EnvVariable struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// HTTPHeader is an HTTP header passed to an MCP server.
type HTTPHeader struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type newSessionResult struct {
	SessionID string          `json:"sessionId"`
	Modes     json.RawMessage `json:"modes,omitempty"`
	Models    json.RawMessage `json:"models,omitempty"`
}

// LoadSessionParams contains the arguments for loading an ACP session.
type LoadSessionParams struct {
	SessionID  string            `json:"sessionId"`
	Cwd        string            `json:"cwd"`
	MCPServers []MCPServerConfig `json:"mcpServers"`
	Meta       *NewSessionMeta   `json:"_meta,omitempty"`
}

// GooseNewSessionDefaultTitle is the title Goose assigns to a new session.
const GooseNewSessionDefaultTitle = "New Chat"

type sessionInfoResult struct {
	Session struct {
		Title string `json:"title"`
	} `json:"session"`
}
