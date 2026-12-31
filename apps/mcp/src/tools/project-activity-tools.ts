import type { Tool } from "@modelcontextprotocol/sdk/types.js";
import { z } from "zod";
import type { PacaAPIClient } from "../api/index.js";
import { moreNotice, pagingFields, pagingProperties } from "../api/paginate.js";
import type { ProjectActivity } from "../types/index.js";
import { blocknoteToMarkdown, formatToolError } from "../utils/index.js";

/** Values the API accepts; keep in sync with projectActivityEntityTypes and
 *  projectActivityOrigins in services/api's project_activity_handler.go. */
const ENTITY_TYPES = [
	"task",
	"doc",
	"sprint",
	"view",
	"automation",
	"environment",
	"member",
	"project",
	"role",
	"agent",
] as const;
const ORIGINS = [
	"user",
	"agent",
	"automation",
	"jev",
	"annotation",
	"system",
] as const;

/** Longest single value, and longest whole summary, of one entry. */
const MAX_VALUE_LENGTH = 80;
const MAX_SUMMARY_LENGTH = 300;
/** Blocks of rich text read per value. Converting whole documents is slow, and
 *  only the start is shown. */
const MAX_BLOCKS = 10;

/** Names for an actor who is no longer known, by origin. */
const UNKNOWN_ACTORS: Record<string, string> = {
	user: "Unknown user",
	agent: "Unknown agent",
};

const ListProjectActivitiesSchema = z.object({
	projectId: z.string(),
	entityTypes: z.array(z.enum(ENTITY_TYPES)).optional(),
	actorIds: z.array(z.string()).optional(),
	origins: z.array(z.enum(ORIGINS)).optional(),
	activityTypes: z.array(z.string()).optional(),
	createdAfter: z.string().optional(),
	createdBefore: z.string().optional(),
	search: z.string().optional(),
	...pagingFields,
});

/**
 * Returns the project activity log MCP tools.
 */
export function getProjectActivityTools(): Tool[] {
	return [
		{
			name: "list_project_activities",
			description:
				"List what changed in a project — tasks, docs, sprints, views, members and more — newest first, one page per call. " +
				"Use it to catch up on a project (e.g. with createdAfter) instead of calling list_task_activities or list_doc_activities on every task and doc. " +
				"Filters combine with AND; values inside one list combine with OR. For older entries pass the returned cursor and repeat the same filters.",
			inputSchema: {
				type: "object",
				properties: {
					projectId: {
						type: "string",
						description:
							"The technical UUID of the project (e.g., '550e8400-e29b-41d4-a716-446655440000'). Use list_projects to get the project ID. Do NOT use the project name.",
					},
					entityTypes: {
						type: "array",
						items: { type: "string", enum: [...ENTITY_TYPES] },
						description: "Only entries about these kinds of entity.",
					},
					actorIds: {
						type: "array",
						items: { type: "string" },
						description:
							"Only entries by these project members. These are Member IDs, NOT User IDs; use list_project_members to get them.",
					},
					origins: {
						type: "array",
						items: { type: "string", enum: [...ORIGINS] },
						description: "Only entries that came from these sources.",
					},
					activityTypes: {
						type: "array",
						items: { type: "string" },
						description:
							"Only entries of exactly these types, e.g. 'task.created', 'task.updated', 'sprint.completed', 'comment'.",
					},
					createdAfter: {
						type: "string",
						description:
							"Only entries at or after this time: RFC 3339 timestamp (e.g. '2026-01-31T09:00:00Z') or 'YYYY-MM-DD' (start of that UTC day).",
					},
					createdBefore: {
						type: "string",
						description:
							"Only entries before this time: RFC 3339 timestamp (exclusive) or 'YYYY-MM-DD' (that whole UTC day is included).",
					},
					search: {
						type: "string",
						description:
							"Only entries whose entity title or content contains this text (case-insensitive).",
					},
					...pagingProperties,
				},
				required: ["projectId"],
			},
		},
	];
}

function shorten(text: string, max: number): string {
	const line = text.replace(/\s+/g, " ").trim();
	// By character, so that an emoji is never cut in half.
	const chars = Array.from(line);
	return chars.length > max ? `${chars.slice(0, max).join("")}…` : line;
}

function isRecord(value: unknown): value is Record<string, unknown> {
	return typeof value === "object" && value !== null && !Array.isArray(value);
}

/** The text inside a value, at any depth. */
function plainText(value: unknown): string {
	if (Array.isArray(value)) {
		return value.map(plainText).filter(Boolean).join(" ");
	}
	if (!isRecord(value)) return "";
	if (typeof value.text === "string") return value.text;
	return plainText([value.content, value.rows, value.cells, value.children]);
}

/** Rich text (BlockNote blocks) as short Markdown. Content the converter
 *  rejects becomes plain text, so one bad entry cannot fail the whole page. */
function formatRichText(content: ProjectActivity["content"], max: number) {
	const cut = Array.isArray(content) && content.length > MAX_BLOCKS;
	const shown = cut ? content.slice(0, MAX_BLOCKS) : content;
	let text: string;
	try {
		text = blocknoteToMarkdown(shown);
	} catch {
		text = plainText(shown) || JSON.stringify(shown);
	}
	const short = shorten(text, max);
	return cut && !short.endsWith("…") ? `${short}…` : short;
}

/** One value as short plain text. Rich text (an array of BlockNote blocks)
 *  becomes Markdown. */
function formatValue(value: unknown): string {
	if (value === null || value === undefined || value === "") return "None";
	if (typeof value === "string") return shorten(value, MAX_VALUE_LENGTH);
	if (Array.isArray(value)) {
		if (value.length === 0) return "None";
		if (value.every((v) => isRecord(v) && typeof v.type === "string")) {
			return formatRichText(value, MAX_VALUE_LENGTH) || "(no text)";
		}
		if (value.every((v) => typeof v !== "object")) {
			return shorten(value.join(", "), MAX_VALUE_LENGTH);
		}
	}
	return shorten(JSON.stringify(value), MAX_VALUE_LENGTH);
}

/** A change is `{ field, old, new }` on tasks and docs, and just the field's
 *  name on projects and members. Custom field changes have no values. When what
 *  `old` is the ID of was deleted, `old_name` is what it was called. */
function formatChange(change: unknown): string {
	if (!isRecord(change) || typeof change.field !== "string") {
		return formatValue(change);
	}
	const before = change.old_name || (change.old ?? null);
	const after = change.new ?? null;
	if (before === null && after === null) return change.field;

	const from = formatValue(before);
	const to = formatValue(after);
	// Long values can differ only after the part that is shown.
	return from === to
		? `${change.field}: edited`
		: `${change.field}: ${from} → ${to}`;
}

/** Summarises an entry's content, whose shape depends on its activity type.
 *  Empty when there is nothing worth showing. */
function summarize(activity: ProjectActivity, title: string): string {
	const { content } = activity;
	if (activity.activity_type === "comment") {
		return formatRichText(content, MAX_SUMMARY_LENGTH);
	}
	if (!isRecord(content)) return "";

	const parts: string[] = [];
	for (const [key, value] of Object.entries(content)) {
		if (key === "changes" && Array.isArray(value)) {
			parts.push(...value.map(formatChange));
			continue;
		}
		// Skip blanks and what the entry already says elsewhere.
		if (value === null || value === "" || key === "project_id") continue;
		if (value === activity.entity_id || value === title) continue;
		parts.push(`${key}: ${formatValue(value)}`);
	}
	return shorten(parts.join("; "), MAX_SUMMARY_LENGTH);
}

function formatProjectActivity(activity: ProjectActivity): string {
	const content = isRecord(activity.content) ? activity.content : {};
	const recordedName = typeof content.name === "string" ? content.name : "";
	const title = activity.entity_title || recordedName || "(untitled)";
	const deleted = activity.entity_deleted ? " (deleted)" : "";
	const actorName =
		activity.actor_name ||
		activity.actor_username ||
		UNKNOWN_ACTORS[activity.origin] ||
		"System";
	const actor = activity.actor_id
		? `${actorName} (${activity.actor_id})`
		: actorName;
	const summary = summarize(activity, title);

	return `[${activity.entity_type}] ${title}${deleted}
Entity ID: ${activity.entity_id || "None"}
Activity: ${activity.activity_type}
Actor: ${actor}
Origin: ${activity.origin}
${summary ? `Summary: ${summary}\n` : ""}Created: ${activity.created_at}`;
}

/**
 * Handles project activity log tool calls. Errors become a normal tool result
 * here, because handleToolCall's try/catch does not see async rejections.
 */
export async function handleProjectActivityTool(
	toolName: string,
	args: any,
	client: PacaAPIClient,
): Promise<any> {
	try {
		switch (toolName) {
			case "list_project_activities": {
				const { projectId, ...options } =
					ListProjectActivitiesSchema.parse(args);
				const page = await client.listProjectActivities(projectId, options);
				const body =
					page.items.length > 0
						? page.items.map(formatProjectActivity).join("\n\n---\n\n")
						: "No activities found.";
				return {
					content: [
						{
							type: "text",
							text: `Project Activities (newest first):\n\n${body}${moreNotice(page, "list_project_activities")}`,
						},
					],
				};
			}

			default:
				throw new Error(`Unknown project activity tool: ${toolName}`);
		}
	} catch (error) {
		return {
			content: [{ type: "text", text: `Error: ${formatToolError(error)}` }],
			isError: true,
		};
	}
}
