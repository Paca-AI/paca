import { Server } from "@modelcontextprotocol/sdk/server/index.js";
import {
	CallToolRequestSchema,
	ListToolsRequestSchema,
} from "@modelcontextprotocol/sdk/types.js";
import {
	PacaAPIAgentClient,
	PacaAPIAnnotationClient,
	PacaAPIAutomationClient,
	PacaAPIClient,
	PacaAPIConfigBundleClient,
	PacaAPIConversationClient,
	PacaAPIDocClient,
	PacaAPIExtendedClient,
	PacaAPITaskExtendedClient,
	PacaAPIViewsClient,
} from "./api/index.js";
import {
	loadPlugins,
	type PluginContextSection,
	PluginRegistry,
} from "./plugin-loader.js";
import { GIT_TOOL_NAMES } from "./tools/git-tools.js";
import { getAllTools, handleToolCall } from "./tools/index.js";
import { LOCAL_ONLY_TOOL_NAMES } from "./tools/remote-safety.js";
import { WORKSPACE_TOOL_NAMES } from "./tools/workspace-tools.js";
import type { PacaConfig } from "./types/index.js";

const REPO_TOOL_NAMES = new Set([
	"list_repositories",
	"clone_repository",
	"push_branch",
	...WORKSPACE_TOOL_NAMES,
	...GIT_TOOL_NAMES,
]);

/**
 * Creates and configures the Paca MCP server.
 * Loads plugin MCP modules from the Paca API before returning.
 *
 * @param config - Paca configuration
 * @returns Configured MCP server
 */
export async function createServer(config: PacaConfig): Promise<Server> {
	// Initialize all API clients
	const apiClient = new PacaAPIClient(config);
	const extendedClient = new PacaAPIExtendedClient(config);
	const viewsClient = new PacaAPIViewsClient(config);
	const taskExtendedClient = new PacaAPITaskExtendedClient(config);
	const docClient = new PacaAPIDocClient(config);
	const automationClient = new PacaAPIAutomationClient(config);
	const conversationClient = new PacaAPIConversationClient(config);
	const annotationClient = new PacaAPIAnnotationClient(config);
	const agentClient = new PacaAPIAgentClient(config);
	const configBundleClient = new PacaAPIConfigBundleClient(config);

	// Load plugin MCP modules from the Paca API.
	// Failures for individual plugins are logged and skipped.
	// Remote mode loads none: plugin code runs in this process, and nothing
	// yet says which plugin tools are safe to serve to a remote caller, so
	// plugin tools (and their context hooks) stay local-only until it does.
	const pluginRegistry = config.remote
		? new PluginRegistry([])
		: await loadPlugins(config);

	const clients = {
		apiClient,
		extendedClient,
		viewsClient,
		taskExtendedClient,
		docClient,
		automationClient,
		conversationClient,
		annotationClient,
		agentClient,
		configBundleClient,
	};

	const server = new Server(
		{
			name: "paca",
			version: "0.1.0",
		},
		{
			capabilities: {
				tools: {},
			},
		},
	);

	// Handler for listing available tools (core + plugins)
	server.setRequestHandler(ListToolsRequestSchema, async (_request) => {
		const allCoreTools = getAllTools();
		const allPluginTools = pluginRegistry.getAllTools();

		// All tools are always listed — permissions are enforced by the API
		// itself (a call the caller isn't allowed to make comes back as a 403,
		// which formatApiRequestError turns into a "Permission denied: ..."
		// tool error). The MCP server used to pre-filter this list by fetching
		// the caller's permissions at startup and hiding tools it predicted
		// would fail, but that duplicated the backend's own authorization
		// logic and could drift from it — e.g. an unpinned caller (no
		// PACA_PROJECT_ID) whose permission fetch returned little or nothing
		// saw almost no tools at all, even though many of those calls would
		// have succeeded.
		//
		// Repo tools are still hidden entirely when no Git provider is
		// installed for this conversation — mirrors executor.py's has_repos
		// gate, which never attaches these tools to the agent at all rather
		// than attaching them to fail against an empty plugin list. This isn't
		// a permission check: without a repo plugin these tools have no
		// backend to call at all.
		const hasRepoPlugins = (config.repoPluginIds?.length ?? 0) > 0;
		const visibleCoreTools = allCoreTools.filter(
			(tool) =>
				(hasRepoPlugins || !REPO_TOOL_NAMES.has(tool.name)) &&
				!(config.remote && LOCAL_ONLY_TOOL_NAMES.has(tool.name)),
		);

		return {
			tools: [...visibleCoreTools, ...allPluginTools],
		};
	});

	// Handler for executing tool calls
	server.setRequestHandler(CallToolRequestSchema, async (request) => {
		const { name, arguments: args } = request.params;

		// A remote caller is never shown local-only tools; refuse them by name
		// too, so a client that calls one anyway can't reach the server's disk.
		if (config.remote && LOCAL_ONLY_TOOL_NAMES.has(name)) {
			return {
				content: [
					{
						type: "text",
						text: `Error: ${name} works on the machine the MCP server runs on, so it is not available over a remote connection. Use the local (stdio) Paca MCP server for it.`,
					},
				],
				isError: true,
			};
		}

		// Validate projectId in single-project mode
		if (
			config.projectId &&
			args &&
			typeof args === "object" &&
			"projectId" in args
		) {
			if (args.projectId !== config.projectId) {
				return {
					content: [
						{
							type: "text",
							text: `Error: projectId must be ${config.projectId} in single-project agent mode. Got ${args.projectId}`,
						},
					],
					isError: true,
				};
			}
		}

		// Try plugin registry first (plugin tool names are chosen by developers,
		// so we check plugins before falling through to core tools to make
		// routing explicit).
		const pluginResult = await pluginRegistry.handleToolCall(
			name,
			(args ?? {}) as Record<string, unknown>,
			config,
		);
		if (pluginResult !== null) {
			return pluginResult;
		}

		// Fall through to core tool handlers
		const result = await handleToolCall(request, clients);

		// Let every loaded plugin optionally attach context to this core
		// tool's response (e.g. linked GitHub branches on get_task). Skipped
		// for error results so a failure isn't buried under unrelated data.
		if (!result?.isError) {
			const sections = await pluginRegistry.getToolContext(
				name,
				(args ?? {}) as Record<string, unknown>,
				config,
			);
			if (sections.length > 0) {
				return mergePluginContext(result, sections);
			}
		}

		return result;
	});

	return server;
}

/**
 * Merge plugin-contributed context sections into a core tool's result.
 *
 * Merges into the *last* text content block rather than appending a new
 * content entry: agents reliably read the one continuous text block a core
 * tool returns, but have been observed treating a separate trailing block
 * as unrelated/easy to miss — e.g. calling a follow-up lookup right
 * after get_task despite the answer already being in a second block. Falls
 * back to appending a new text block when the result has no existing text
 * block to merge into (e.g. empty content array).
 *
 * Exported for testing; `sections` is expected to be non-empty — callers
 * should skip invoking this when there's nothing to merge.
 */
export function mergePluginContext(
	result: any,
	sections: PluginContextSection[],
): any {
	const extra = sections.map((s) => s.text).join("\n\n");
	const content = [...result.content];
	const lastIdx = content.length - 1;
	if (lastIdx >= 0 && content[lastIdx]?.type === "text") {
		content[lastIdx] = {
			...content[lastIdx],
			text: `${content[lastIdx].text}\n\n${extra}`,
		};
	} else {
		content.push({ type: "text", text: extra });
	}
	return { ...result, content };
}
