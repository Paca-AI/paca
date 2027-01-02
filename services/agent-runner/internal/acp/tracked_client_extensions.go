package acp

func buildEnabledExtensions(mcpServers []MCPServerConfig) []GooseExtension {
	extensions := make([]GooseExtension, 0, len(mcpServers)+1)
	extensions = append(extensions, GooseExtension{Type: "platform", Name: "skills"})
	for _, s := range mcpServers {
		if ext, ok := mcpServerToGooseExtension(s); ok {
			extensions = append(extensions, ext)
		}
	}
	return extensions
}

// mcpServerToGooseExtension converts one MCPServerConfig into the "mcp"
// variant of GooseExtension. ok is false for a transport this variant has
// no representation for (see UntaggedMcpServer's doc comment on "sse") —
// the server is dropped rather than sent malformed, matching
// executor.buildMCPServers's own tolerance for skipping an unsupported
// transport ("oauth") rather than erroring.
func mcpServerToGooseExtension(s MCPServerConfig) (ext GooseExtension, ok bool) {
	switch s.Type {
	case McpServerStdio:
		args := []string{}
		if s.Args != nil {
			args = *s.Args
		}
		envKeys := make([]string, 0)
		if s.Env != nil {
			for _, ev := range *s.Env {
				envKeys = append(envKeys, ev.Name)
			}
		}
		return GooseExtension{
			Type: "mcp",
			Server: &UntaggedMcpServer{
				Name:    s.Name,
				Command: s.Command,
				Args:    &args,
				Env:     &[]EnvVariable{},
			},
			EnvKeys: envKeys,
		}, true

	case McpServerHTTP:
		// "type":"http" is required here: ACP tags the http/sse arms of
		// McpServer and leaves only stdio untagged (see UntaggedMcpServer's
		// doc comment). Headers travel inline with real values, unlike
		// stdio's env — see GooseExtension's doc comment.
		return GooseExtension{
			Type: "mcp",
			Server: &UntaggedMcpServer{
				Type:    string(McpServerHTTP),
				Name:    s.Name,
				URL:     s.URL,
				Headers: s.Headers,
			},
		}, true

	default:
		return GooseExtension{}, false
	}
}

// Prompt sends one turn's message and streams session/update notifications
// to onEvent as they arrive. Returns the turn's stopReason and, when goose
// reported one, this turn's token usage (see Usage's doc comment — nil on
// any error return, and possibly nil even on success per promptResult.Usage's
// doc comment).
//
// maxToolCalls bounds the number of tool_call notifications this turn may
// receive before Prompt cancels the request and returns ErrMaxToolCalls —
// see ErrMaxToolCalls's doc comment for why this exists at all. Pass 0 for
// no limit (not recommended against a real, paid LLM).
//
// ctx cancellation (e.g. from a user-initiated "stop") stops Prompt from
// waiting any further; callers should treat ctx.Err() coming back through
// the returned error as a clean stop, not a failure.
//
// Every exit that did not receive this turn's terminal response cancels the
// run (session/cancel — see cancelRun) rather than leaving it running:
// goose keeps executing a prompt after this call stops waiting for it, and a
// session whose abandoned run is still active rejects its *next*
// session/prompt with -32602 "session already has active run `<id>`; use
// _goose/unstable/session/steer" — which is how a Stop followed by a new
// message in the same chat used to end that conversation failed. A run that
// is still unwinding when this turn's prompt is sent (the cancel above is
// fire-and-forget, and a tool call in flight can hold the run briefly) is
// handled by cancelling and re-sending that prompt a bounded number of
// times — see runActiveRetryDelay.
