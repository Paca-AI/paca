import type { CallToolResult, Tool } from "@modelcontextprotocol/sdk/types.js";
import { z } from "zod";
import type { PacaAPIClient } from "../api/index.js";
import { pagingFields, pagingProperties } from "../api/paginate.js";
import { INITIATIVE_STATUSES } from "../types/index.js";
import { blocknoteToMarkdown } from "../utils/index.js";

const ListInitiatives = z
	.object({
		statuses: z.array(z.enum(INITIATIVE_STATUSES)).min(1).optional(),
		ownerId: z.string().uuid().optional(),
		...pagingFields,
	})
	.strict();
const GetInitiative = z.object({ initiativeId: z.string().uuid() }).strict();
const ListInitiativeTasks = GetInitiative.extend(pagingFields);

const initiativeId = {
	type: "string",
	format: "uuid",
	description: "Initiative UUID, e.g. from list_initiatives.",
};
const progressNote =
	"Work counts distinct visible leaf tasks. When work.partial is true, report counts as partial, even when total is zero.";

export function getInitiativeTools(): Tool[] {
	return [
		{
			name: "list_initiatives",
			annotations: { readOnlyHint: true },
			description:
				"List workspace initiatives. Pass nextCursor as cursor with the same filters for the next page. " +
				progressNote,
			inputSchema: {
				type: "object",
				additionalProperties: false,
				properties: {
					statuses: {
						type: "array",
						items: { type: "string", enum: [...INITIATIVE_STATUSES] },
						minItems: 1,
						description: "Match any of these statuses.",
					},
					ownerId: {
						type: "string",
						format: "uuid",
						description: "Owner user UUID.",
					},
					...pagingProperties,
				},
			},
		},
		{
			name: "get_initiative",
			annotations: { readOnlyHint: true },
			description:
				"Read one initiative directly by UUID, even with access only to that initiative. Includes per-project work and the raw success metric ratio (metric.progress can be negative, above 1 or null if unknown). " +
				progressNote,
			inputSchema: {
				type: "object",
				additionalProperties: false,
				properties: { initiativeId },
				required: ["initiativeId"],
			},
		},
		{
			name: "list_initiative_tasks",
			annotations: { readOnlyHint: true },
			description:
				"List visible tasks directly linked to an initiative. Pass nextCursor as cursor for the next page. Subtrees can overlap. Use get_initiative for deduplicated progress and partial visibility.",
			inputSchema: {
				type: "object",
				additionalProperties: false,
				properties: { initiativeId, ...pagingProperties },
				required: ["initiativeId"],
			},
		},
	];
}

function result(data: unknown): CallToolResult {
	return { content: [{ type: "text", text: JSON.stringify(data) }] };
}

export async function handleInitiativeTool(
	name: string,
	args: unknown,
	client: PacaAPIClient,
): Promise<CallToolResult> {
	switch (name) {
		case "list_initiatives": {
			const page = await client.listInitiatives(
				ListInitiatives.parse(args ?? {}),
			);
			// Keep potentially long descriptions and project breakdowns on the detail tool.
			const items = page.items.map(
				({ id, title, status, owner, target_date, metric, work }) => ({
					id,
					title,
					status,
					owner,
					target_date,
					metric,
					work: { done: work.done, total: work.total, partial: work.partial },
				}),
			);
			return result({ ...page, items });
		}
		case "get_initiative": {
			const { initiativeId } = GetInitiative.parse(args);
			const item = await client.getInitiative(initiativeId);
			return result({
				...item,
				description: item.description
					? blocknoteToMarkdown(item.description)
					: null,
			});
		}
		case "list_initiative_tasks": {
			const { initiativeId, ...options } = ListInitiativeTasks.parse(args);
			const page = await client.listInitiativeTasks(initiativeId, options);
			const items = page.items.map(
				({ id, project_id, key, title, status_id, due_date, progress }) => ({
					id,
					project_id,
					key,
					title,
					status_id,
					due_date,
					progress,
				}),
			);
			return result({ ...page, items });
		}
		default:
			throw new Error(`Unknown initiative tool: ${name}`);
	}
}
