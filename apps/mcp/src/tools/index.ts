import type { CallToolRequest } from "@modelcontextprotocol/sdk/types.js";
import { formatToolError } from "../utils/index.js";
import { dispatchPrimary } from "./dispatch-primary.js";
import { dispatchSecondary } from "./dispatch-secondary.js";
import { DRIVE_FILE_TOOL_NAMES } from "./drive-file-tools.js";
import type { ToolClients } from "./tool-clients.js";

export { getAllTools } from "./catalog.js";
export type { ToolClients } from "./tool-clients.js";

const AWAITED_TOOL_NAMES: Record<string, true> = {
	list_initiatives: true,
	get_initiative: true,
	list_initiative_tasks: true,
};

function isAwaitedTool(name: string): boolean {
	return AWAITED_TOOL_NAMES[name] === true || DRIVE_FILE_TOOL_NAMES.has(name);
}

/**
 * Handles incoming tool calls, routing them to the owning domain handler.
 */
export async function handleToolCall(
	request: CallToolRequest,
	clients: ToolClients,
): Promise<any> {
	const { name, arguments: args } = request.params;

	try {
		const result =
			dispatchPrimary(name, args, clients) ??
			dispatchSecondary(name, args, clients);
		if (result === undefined) {
			throw new Error(`Unknown tool: ${name}`);
		}
		// Initiative and project-file handlers are awaited so their rejections
		// become formatted tool errors, as they did before routing was split.
		if (isAwaitedTool(name)) {
			return await result;
		}
		return result;
	} catch (error) {
		return {
			content: [
				{
					type: "text",
					text: `Error: ${formatToolError(error)}`,
				},
			],
			isError: true,
		};
	}
}
