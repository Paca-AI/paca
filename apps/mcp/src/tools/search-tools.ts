import type { Tool } from "@modelcontextprotocol/sdk/types.js";
import { z } from "zod";
import type { PacaAPIClient, PacaAPIDocClient } from "../api/index.js";
import type { DocumentFolder } from "../types/index.js";

const SearchDocsSchema = z.object({
	projectId: z.string(),
	query: z.string().trim().min(1),
	limit: z.number().int().min(1).max(50).optional().default(20),
});

const SearchTasksSchema = z.object({
	projectId: z.string(),
	query: z.string().trim().min(1),
	statusId: z.string().optional(),
	sprintId: z.string().nullable().optional(),
	cursor: z.string().optional(),
	pageSize: z.number().int().min(1).max(200).optional().default(20),
});

const SNIPPET_RADIUS = 80;

/**
 * Returns the project search MCP tools.
 */
export function getSearchTools(): Tool[] {
	return [
		{
			name: "search_docs",
			description:
				"Search a project's documentation by keyword across BOTH document titles and body text (case-insensitive, literal match — not fuzzy or semantic). " +
				"Returns each match's path, where it matched (title or content), a short excerpt and, when the server reports it, the block number of the first match (blocks counted in document order, nested blocks after their parent; not a Markdown line number). " +
				"Use this to find relevant docs quickly instead of walking list_docs; then open a result with read_doc.",
			inputSchema: {
				type: "object",
				properties: {
					projectId: {
						type: "string",
						description:
							"The technical UUID of the project. Use list_projects to get the project ID.",
					},
					query: {
						type: "string",
						description:
							"Text to look for, matched literally within one block. A phrase that crosses bold, italic or a link usually matches; if a phrase finds nothing, retry with one or two distinctive words.",
					},
					limit: {
						type: "number",
						description:
							"Maximum number of documents to return (1-50, default 20).",
					},
				},
				required: ["projectId", "query"],
			},
		},
		{
			name: "search_tasks",
			description:
				"Search a project's tasks by keyword across the title, the '#<number>' id and the description text (case-insensitive, literal match). " +
				"Returns compact results with an excerpt of where the description matched; use get_task for full details.",
			inputSchema: {
				type: "object",
				properties: {
					projectId: {
						type: "string",
						description:
							"The technical UUID of the project. Use list_projects to get the project ID.",
					},
					query: {
						type: "string",
						description:
							"Text to look for, e.g. 'login timeout' or '#42'. Matched literally, not fuzzily.",
					},
					statusId: {
						type: "string",
						description: "Only return tasks in this status ID.",
					},
					sprintId: {
						type: ["string", "null"],
						description:
							"Only return tasks in this sprint ID. Pass null to search only the backlog.",
					},
					cursor: {
						type: "string",
						description:
							"Opaque pagination cursor returned by a previous search_tasks call.",
					},
					pageSize: {
						type: "number",
						description: "Tasks per page (1-200, default 20).",
					},
				},
				required: ["projectId", "query"],
			},
		},
	];
}

/** Concatenates the inline "text" nodes of BlockNote JSON, one line per block. */
export function extractPlainText(blocks: unknown): string {
	const parts: string[] = [];
	const walk = (node: unknown): void => {
		if (Array.isArray(node)) {
			for (const child of node) walk(child);
			return;
		}
		if (!node || typeof node !== "object") return;
		const n = node as Record<string, unknown>;
		if (typeof n.text === "string") parts.push(n.text);
		walk(n.content);
		walk(n.children);
		if ("id" in n) parts.push("\n");
	};
	walk(blocks);
	return parts.join("").trim();
}

/** Excerpt around the first case-insensitive occurrence of query, or "". */
export function buildSnippet(text: string, query: string): string {
	// Search the original text: lowercasing can change its length (e.g. "İ"),
	// which would shift an index taken from the lowercased copy.
	const m = new RegExp(query.replace(/[.*+?^${}()|[\]\\]/g, "\\$&"), "i").exec(
		text,
	);
	if (!m) return "";
	const idx = m.index;
	const start = Math.max(0, idx - SNIPPET_RADIUS);
	const end = Math.min(text.length, idx + m[0].length + SNIPPET_RADIUS);
	const body = text.slice(start, end).split(/\s+/).filter(Boolean).join(" ");
	return `${start > 0 ? "…" : ""}${body}${end < text.length ? "…" : ""}`;
}

function docPath(title: string, folderPath: DocumentFolder[]): string {
	return [...folderPath.map((f) => f.name), title].join("/");
}

const text = (t: string) => ({ content: [{ type: "text", text: t }] });

/**
 * Handles search_docs / search_tasks tool calls.
 */
export async function handleSearchTool(
	toolName: string,
	args: unknown,
	apiClient: PacaAPIClient,
	docClient: PacaAPIDocClient,
): Promise<any> {
	switch (toolName) {
		case "search_docs": {
			const { projectId, query, limit } = SearchDocsSchema.parse(args);
			const hits = await docClient.searchDocuments(projectId, query, limit);
			if (hits.length === 0) {
				return text(
					`No documents matched "${query}" in titles or body text. Try a shorter or different keyword, or browse with list_docs.`,
				);
			}
			// A hit's location is its folder chain, read once per distinct folder
			// (at most `limit` lookups) rather than by loading the whole tree.
			const folderIds = [
				...new Set(
					hits.map((h) => h.folder_id).filter((id): id is string => !!id),
				),
			];
			const chains = new Map<string, DocumentFolder[]>(
				await Promise.all(
					folderIds.map(
						async (id) =>
							[
								id,
								await docClient.getFolderPath(projectId, id).catch(() => []),
							] as const,
					),
				),
			);
			const lines = hits.map((h) => {
				const path = docPath(
					h.title,
					h.folder_id ? (chains.get(h.folder_id) ?? []) : [],
				);
				const where =
					h.matched_in === "title"
						? "title match"
						: h.block
							? `content match, block ${h.block}`
							: "content match";
				return `📄 ${path}  (${where}, id: ${h.id})${h.snippet ? `\n    ${h.snippet}` : ""}`;
			});
			return text(
				`Documents matching "${query}" (${hits.length}${hits.length === limit ? ", may be more — raise limit or refine the query" : ""}):\n\n${lines.join("\n\n")}\n\nOpen one with read_doc (path or docId).`,
			);
		}

		case "search_tasks": {
			const { projectId, query, statusId, sprintId, cursor, pageSize } =
				SearchTasksSchema.parse(args);
			const result = await apiClient.listTasks(projectId, {
				search: query,
				searchContent: true,
				statusId,
				sprintId,
				cursor,
				pageSize,
			});
			if (result.items.length === 0) {
				return text(
					`No tasks matched "${query}" in titles, numbers or descriptions.`,
				);
			}
			const lines = result.items.map((t) => {
				const snippet = buildSnippet(extractPlainText(t.description), query);
				return `#${t.task_number} ${t.title}  (id: ${t.id}, status: ${t.status_id || "None"})${snippet ? `\n    ${snippet}` : ""}`;
			});
			const more = result.nextCursor
				? `\n\n_More results available — call search_tasks again with cursor="${result.nextCursor}"._`
				: "";
			return text(
				`Tasks matching "${query}" (${result.items.length} returned):\n\n${lines.join("\n\n")}${more}\n\nUse get_task for full details.`,
			);
		}

		default:
			throw new Error(`Unknown search tool: ${toolName}`);
	}
}
