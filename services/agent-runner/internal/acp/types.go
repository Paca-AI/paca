// Package acp is a minimal Agent Client Protocol client for talking to
// `goose serve`'s HTTP+SSE /acp endpoint from a Go process that spawned the
// container it's running in.
//
// This is deliberately hand-rolled instead of built on
// github.com/coder/acp-go-sdk: that SDK's Connection type assumes a single
// continuous duplex stream (the shape stdio-based ACP servers like `goose
// acp` use), but `goose serve` speaks one-POST-per-call with an SSE-framed
// response per call — the same "Streamable HTTP" shape MCP uses, not a
// persistent stream. Forcing the SDK's stdio-shaped Connection onto that
// transport would need an io.Reader/io.Writer adapter faking a duplex
// stream on top of discrete request/response exchanges, which is more
// indirection than just decoding the (small, now-verified) message shapes
// directly. Revisit if the SDK grows a native HTTP transport.
//
// All wire shapes here were captured empirically against a live `goose
// serve` (originally image ghcr.io/block/goose@sha256:d85a724...30, goose
// 1.30.0; re-verified against ghcr.io/aaif-goose/goose@sha256:3c961bac...46,
// goose 1.46.0 — see services/agent-server/Dockerfile's doc comment on the
// block->aaif-goose rename). initialize's response shape (this file's one
// load-bearing check, agentCapabilities.loadSession) was re-verified again
// live against goose 1.50.1 (2026-09-15, alongside that Dockerfile's 1.46.0
// -> 1.50.1 bump): still "loadSession":true, same authMethods shape (one
// "goose-provider" entry), same /status "ok" response (manual curl probe).
// Separately, test/e2e/acp_client_test.go's
// TestACPClientAgainstRealGooseContainer (PACA_E2E=1) was actually run
// against this same 1.50.1 digest and passed — this package's real
// Initialize/NewSession/Prompt round trip, tool_call events included,
// against a fake OpenAI-compatible backend. session/load specifically
// (resuming a session, replaying its history) was NOT re-exercised in
// either pass — no test here drives that path — so LoadSession's own
// behavior still rests on the 1.46.0-era spike; see LoadSession's own doc
// comment. Fields not exercised in any of these passes are marked below;
// verify before depending on them.
package acp

// ─── initialize ─────────────────────────────────────────────────────────────
