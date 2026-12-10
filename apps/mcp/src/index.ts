#!/usr/bin/env node

import { createRequire } from "node:module";
import { StdioServerTransport } from "@modelcontextprotocol/sdk/server/stdio.js";
import { createServer } from "./server.js";
import type { PacaConfig } from "./types/index.js";

const require = createRequire(import.meta.url);

/**
 * Main entry point for the Paca MCP server.
 * Initializes the API clients and starts the MCP server.
 */
async function main() {
	// `pull` and `push` are command-line tools, not the server.
	const command = process.argv[2];
	if (command === "pull" || command === "push") {
		const { runCli } = await import("./cli/index.js");
		const code = await runCli(process.argv.slice(2), process.env, {
			out: (line) => console.log(line),
			err: (line) => console.error(line),
		});
		// Not process.exit: it can drop output still waiting on a pipe.
		process.exitCode = code;
		return;
	}
	// Experimental and off by default: the remote (Streamable HTTP) mode,
	// where each caller authenticates with their own API key. Dispatched
	// before the PACA_API_KEY check below because it must not use one.
	if (command === "serve-http") {
		const { serveHttp } = await import("./http/server.js");
		const server = await serveHttp();
		console.error(`Paca MCP listening on ${JSON.stringify(server.address())}`);
		for (const signal of ["SIGINT", "SIGTERM"] as const) {
			process.once(signal, () => {
				void server.shutdown().then(() => process.exit(0));
			});
		}
		return;
	}
	if (process.argv.includes("--help") || process.argv.includes("-h")) {
		const { USAGE } = await import("./cli/index.js");
		console.log(USAGE);
		return;
	}

	// Handle --version flag
	if (process.argv.includes("--version") || process.argv.includes("-v")) {
		const { version } = require("../package.json") as { version: string };
		console.log(version);
		process.exit(0);
	}

	// Get configuration from environment variables
	const apiKey = process.env.PACA_API_KEY;
	const baseURL = process.env.PACA_API_URL || "http://localhost:8080";
	const gatewayURL = process.env.PACA_GATEWAY_URL || undefined;
	const agentId = process.env.PACA_AGENT_ID || undefined;
	const projectId = process.env.PACA_PROJECT_ID || undefined;
	const conversationId = process.env.PACA_CONVERSATION_ID || undefined;
	// Comma-separated plugin names — see agent-runner's executor.go
	// buildMCPServers, which sets this from trigger.RepoPluginIDs (itself
	// decoded from the paca:agent:triggers stream's repo_plugin_ids field).
	const repoPluginIds = process.env.PACA_REPO_PLUGIN_IDS
		? process.env.PACA_REPO_PLUGIN_IDS.split(",").filter(Boolean)
		: undefined;

	// Validate required configuration
	if (!apiKey) {
		console.error(
			"PACA_API_KEY environment variable is required. Please set it to your Paca API key.",
		);
		console.error("\nExample:");
		console.error("  export PACA_API_KEY='your-api-key-here'");
		console.error("  export PACA_API_URL='http://localhost:8080'");
		process.exit(1);
	}

	// PACA_PROJECT_ID pins every tool call to a single project ("single-project
	// agent mode" — see server.ts). It's optional when PACA_AGENT_ID is set:
	// a global-scope agent (services/agent-runner's buildMCPServers omits
	// PACA_PROJECT_ID entirely for a global-chat conversation) runs "unpinned"
	// instead, the same mode a personal API key with no project already uses —
	// each tool call may target any project the caller has permission in
	// (e.g. list/create/update a project, or work within one it's been
	// invited into), passed explicitly per call rather than pinned once at
	// startup. The API itself enforces permissions on each call (a
	// disallowed call comes back as 403); the MCP server no longer
	// pre-filters the tool list by permission.

	// Create configuration object
	const config: PacaConfig = {
		apiKey,
		baseURL,
		gatewayURL,
		agentId,
		projectId,
		conversationId,
		repoPluginIds,
	};

	// Create and configure MCP server (loads plugin modules asynchronously)
	const server = await createServer(config);

	// Connect to stdio transport
	const transport = new StdioServerTransport();
	await server.connect(transport);
}

// Handle errors and exit gracefully
main().catch((error) => {
	console.error("Server error:", error);
	process.exit(1);
});
