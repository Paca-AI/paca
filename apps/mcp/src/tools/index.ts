import type { CallToolRequest } from "@modelcontextprotocol/sdk/types.js";
import { formatToolError } from "../utils/index.js";
import { dispatchPrimary } from "./dispatch-primary.js";
import { dispatchSecondary } from "./dispatch-secondary.js";
import type { ToolClients } from "./tool-clients.js";

export { getAllTools } from "./catalog.js";
export type { ToolClients } from "./tool-clients.js";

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
		// Always await so that async rejections are caught below and returned
		// as isError tool results rather than JSON-RPC -32603 protocol errors.
		return await result;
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
