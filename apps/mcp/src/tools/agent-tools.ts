import type { Tool } from "@modelcontextprotocol/sdk/types.js";
import { z } from "zod";
import type { AgentSummary, PacaAPIAgentClient } from "../api/index.js";
import { moreNotice, pagingFields, pagingProperties } from "../api/paginate.js";
import { formatList } from "../utils/index.js";

export const AGENT_TOOL_NAMES: Record<string, true> = { list_agents: true };

const PROJECT_ID_DESC =
	"The technical UUID of the project (e.g., '550e8400-e29b-41d4-a716-446655440000'). Use list_projects to get the project ID. Do NOT use the project name.";

const ListAgentsSchema = z
	.object({
		projectId: z.string().min(1),
		search: z.string().optional(),
		...pagingFields,
	})
	.strict();

/** Returns the agent discovery tools. */
export function getAgentTools(): Tool[] {
	return [
		{
			name: "list_agents",
			description:
				"List the agents visible in a project, one page at a time. Use the returned agent IDs with export_config_bundle. When more remain, the reply says so and gives a cursor to pass to the next call.",
			inputSchema: {
				type: "object",
				properties: {
					projectId: { type: "string", description: PROJECT_ID_DESC },
					search: {
						type: "string",
						description:
							"Optional text filter; every word must match the agent's name, handle or description.",
					},
					...pagingProperties,
				},
				required: ["projectId"],
			},
		},
	];
}

function formatAgent(agent: AgentSummary): string {
	const lines = [
		`Agent: ${agent.name} (${agent.handle})`,
		`ID: ${agent.id}`,
		`Type: ${agent.agent_type}`,
	];
	if (agent.agent_scope) {
		lines.push(`Scope: ${agent.agent_scope}`);
	}
	if (agent.member_id) {
		lines.push(`Member ID: ${agent.member_id}`);
	}
	if (agent.description) {
		lines.push(`Description: ${agent.description}`);
	}
	return lines.join("\n");
}

/** Handles agent discovery tool calls. */
export async function handleAgentTool(
	name: string,
	args: unknown,
	client: PacaAPIAgentClient,
): Promise<any> {
	switch (name) {
		case "list_agents": {
			const { projectId, search, cursor, pageSize } =
				ListAgentsSchema.parse(args);
			const page = await client.listAgents(projectId, {
				search,
				cursor,
				pageSize,
			});
			const formatted = formatList(page.items, formatAgent);
			return {
				content: [
					{
						type: "text",
						text: `Agents:\n\n${formatted}${moreNotice(page, "list_agents")}`,
					},
				],
			};
		}
		default:
			throw new Error(`Unknown agent tool: ${name}`);
	}
}
