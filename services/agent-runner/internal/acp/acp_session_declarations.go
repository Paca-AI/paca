package acp

import "encoding/json"

type NewSessionParams struct {
	Cwd        string            `json:"cwd"`
	MCPServers []MCPServerConfig `json:"mcpServers"`
	Meta       *NewSessionMeta   `json:"_meta,omitempty"`
}

type NewSessionMeta struct {
	EnabledExtensions []GooseExtension `json:"enabledExtensions"`
}

type GooseExtension struct {
	Type    string             `json:"type"`
	Name    string             `json:"name,omitempty"`
	Server  *UntaggedMcpServer `json:"server,omitempty"`
	EnvKeys []string           `json:"envKeys,omitempty"`
}

type UntaggedMcpServer struct {
	Type    string         `json:"type,omitempty"`
	Name    string         `json:"name"`
	Command string         `json:"command,omitempty"`
	Args    *[]string      `json:"args,omitempty"`
	Env     *[]EnvVariable `json:"env,omitempty"`
	URL     string         `json:"url,omitempty"`
	Headers *[]HTTPHeader  `json:"headers,omitempty"`
}

type McpServerType string

const (
	McpServerStdio McpServerType = "stdio"
	McpServerHTTP  McpServerType = "http"
	McpServerSSE   McpServerType = "sse"
)

type MCPServerConfig struct {
	Type    McpServerType  `json:"type"`
	Name    string         `json:"name"`
	Command string         `json:"command,omitempty"`
	Args    *[]string      `json:"args,omitempty"`
	Env     *[]EnvVariable `json:"env,omitempty"`
	URL     string         `json:"url,omitempty"`
	Headers *[]HTTPHeader  `json:"headers,omitempty"`
}

type EnvVariable struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type HTTPHeader struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type newSessionResult struct {
	SessionID string          `json:"sessionId"`
	Modes     json.RawMessage `json:"modes,omitempty"`
	Models    json.RawMessage `json:"models,omitempty"`
}

type LoadSessionParams struct {
	SessionID  string            `json:"sessionId"`
	Cwd        string            `json:"cwd"`
	MCPServers []MCPServerConfig `json:"mcpServers"`
	Meta       *NewSessionMeta   `json:"_meta,omitempty"`
}

const GooseNewSessionDefaultTitle = "New Chat"

type sessionInfoResult struct {
	Session struct {
		Title string `json:"title"`
	} `json:"session"`
}
