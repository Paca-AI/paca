package acp

import (
	"encoding/json"
	"strings"
)

type gooseToolIdentity struct {
	ToolName      string
	ExtensionName string
}

type toolCallIdentityUpdate struct {
	ToolCallID string `json:"toolCallId"`
	Meta       *struct {
		Goose *struct {
			ToolCall *struct {
				ToolName      string `json:"toolName"`
				ExtensionName string `json:"extensionName"`
			} `json:"toolCall"`
			MCPApp *struct {
				ToolName      string `json:"toolName"`
				ExtensionName string `json:"extensionName"`
			} `json:"mcpApp"`
		} `json:"goose"`
	} `json:"_meta"`
}

// toolIdentityFromUpdate extracts Goose's real tool identity from the
// session/update tool_call payload. Permission requests themselves only carry
// a display title, so awaitTurn records this by toolCallId and the gate looks
// it up when session/request_permission arrives.
func toolIdentityFromUpdate(raw json.RawMessage) (toolCallID string, identity gooseToolIdentity) {
	var update toolCallIdentityUpdate
	if err := json.Unmarshal(raw, &update); err != nil {
		return "", gooseToolIdentity{}
	}
	if update.ToolCallID == "" || update.Meta == nil || update.Meta.Goose == nil {
		return "", gooseToolIdentity{}
	}
	if tc := update.Meta.Goose.ToolCall; tc != nil && tc.ToolName != "" {
		return update.ToolCallID, gooseToolIdentity{
			ToolName:      strings.TrimSpace(tc.ToolName),
			ExtensionName: strings.TrimSpace(tc.ExtensionName),
		}
	}
	if app := update.Meta.Goose.MCPApp; app != nil && app.ToolName != "" {
		return update.ToolCallID, gooseToolIdentity{
			ToolName:      strings.TrimSpace(app.ToolName),
			ExtensionName: strings.TrimSpace(app.ExtensionName),
		}
	}
	return "", gooseToolIdentity{}
}

// canonicalName joins Goose's extension and tool names when the raw tool name
// does not already carry the extension prefix. Built-in developer tools come
// through as toolName="shell" plus extensionName="developer", while MCP tools
// already include their extension in toolName (e.g. "happier__change_title").
func (id gooseToolIdentity) canonicalName() string {
	if id.ToolName == "" {
		return ""
	}
	if id.ExtensionName != "" && !strings.HasPrefix(id.ToolName, id.ExtensionName+"__") {
		return id.ExtensionName + "__" + id.ToolName
	}
	return id.ToolName
}
