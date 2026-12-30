import { describe, expect, it, vi } from "vitest";
import {
	getProjectActivityTools,
	handleProjectActivityTool,
} from "../../tools/project-activity-tools.js";

const activity = {
	id: "act-1",
	entity_type: "task",
	entity_id: "t1",
	entity_title: "Fix login bug",
	entity_deleted: false,
	actor_id: "member-1",
	actor_name: "Alice",
	actor_username: "alice",
	origin: "user",
	activity_type: "task.updated",
	content: { changes: [{ field: "status", old: "Todo", new: "Done" }] },
	created_at: "2026-01-02T03:04:05Z",
};

function makeClient(
	items: any[] = [activity],
	nextCursor: string | null = null,
) {
	return {
		listProjectActivities: vi.fn().mockResolvedValue({ items, nextCursor }),
	} as any;
}

async function textFor(overrides: Record<string, any>): Promise<string> {
	const result = await handleProjectActivityTool(
		"list_project_activities",
		{ projectId: "p1" },
		makeClient([{ ...activity, ...overrides }]),
	);
	return result.content[0].text;
}

describe("getProjectActivityTools", () => {
	it("returns list_project_activities, requiring only projectId", () => {
		const tools = getProjectActivityTools();
		expect(tools.map((t) => t.name)).toEqual(["list_project_activities"]);
		expect(tools[0].inputSchema.required).toEqual(["projectId"]);
	});
});

describe("handleProjectActivityTool – arguments", () => {
	it("passes every filter and paging option to the client", async () => {
		const client = makeClient();
		const options = {
			entityTypes: ["task", "doc"],
			actorIds: ["member-1"],
			origins: ["agent"],
			activityTypes: ["task.updated"],
			createdAfter: "2026-01-01",
			createdBefore: "2026-02-01T00:00:00Z",
			search: "login",
			cursor: "abc",
			pageSize: 10,
		};
		await handleProjectActivityTool(
			"list_project_activities",
			{ projectId: "p1", ...options },
			client,
		);
		expect(client.listProjectActivities).toHaveBeenCalledWith("p1", options);
	});

	it.each([
		{},
		{ projectId: "p1", entityTypes: ["banana"] },
		{ projectId: "p1", origins: ["banana"] },
		{ projectId: "p1", pageSize: 101 },
	])("returns an error result for invalid arguments %j", async (args) => {
		const client = makeClient();
		const result = await handleProjectActivityTool(
			"list_project_activities",
			args,
			client,
		);
		expect(result.isError).toBe(true);
		expect(result.content[0].text).toContain("Error: Invalid arguments:");
		expect(client.listProjectActivities).not.toHaveBeenCalled();
	});

	it("returns an error result when the API call fails", async () => {
		const client = {
			listProjectActivities: vi
				.fn()
				.mockRejectedValue(new Error("invalid created_after (HTTP 400)")),
		} as any;
		expect(
			await handleProjectActivityTool(
				"list_project_activities",
				{ projectId: "p1", createdAfter: "yesterday" },
				client,
			),
		).toEqual({
			content: [
				{ type: "text", text: "Error: invalid created_after (HTTP 400)" },
			],
			isError: true,
		});
	});

	it("returns an error result for an unknown tool", async () => {
		const result = await handleProjectActivityTool("nope", {}, makeClient());
		expect(result.isError).toBe(true);
		expect(result.content[0].text).toBe(
			"Error: Unknown project activity tool: nope",
		);
	});
});

describe("handleProjectActivityTool – output", () => {
	it("shows the entity, actor, origin, type, summary and time", async () => {
		expect(await textFor({})).toBe(`Project Activities (newest first):

[task] Fix login bug
Entity ID: t1
Activity: task.updated
Actor: Alice (member-1)
Origin: user
Summary: status: Todo → Done
Created: 2026-01-02T03:04:05Z`);
	});

	it("summarises several changes, including empty and list values", async () => {
		const text = await textFor({
			content: {
				changes: [
					{ field: "due_date", old: null, new: "2026-03-01" },
					{ field: "tags", old: [], new: ["a", "b"] },
					{ field: "importance", old: 0, new: 2 },
				],
			},
		});
		expect(text).toContain(
			"Summary: due_date: None → 2026-03-01; tags: None → a, b; importance: 0 → 2",
		);
	});

	it("names a sprint that was deleted, whose ID leads nowhere", async () => {
		const text = await textFor({
			content: {
				changes: [
					{ field: "sprint", old: "s-gone", new: "", old_name: "Sprint 7" },
				],
			},
		});
		expect(text).toContain("Summary: sprint: Sprint 7 → None");
	});

	it("shows rich text changes as text, not raw blocks", async () => {
		const block = (text: string) => [
			{ type: "paragraph", content: [{ type: "text", text, styles: {} }] },
		];
		const text = await textFor({
			content: {
				changes: [
					{ field: "description", old: block("before"), new: block("after") },
				],
			},
		});
		expect(text).toContain("Summary: description: before → after");
	});

	it("accepts changes given as bare field names", async () => {
		const text = await textFor({
			entity_type: "project",
			activity_type: "project.updated",
			content: { project_id: "p1", changes: ["name", "description"] },
		});
		expect(text).toContain("Summary: name; description\n");
	});

	it("shows a comment as Markdown on one line", async () => {
		const text = await textFor({
			activity_type: "comment",
			content: [
				{
					type: "paragraph",
					content: [{ type: "text", text: "First line", styles: {} }],
				},
				{
					type: "paragraph",
					content: [{ type: "text", text: "second line", styles: {} }],
				},
			],
		});
		expect(text).toContain("Summary: First line second line\n");
	});

	it("shows other fields, without the project and entity IDs", async () => {
		const text = await textFor({
			entity_type: "member",
			entity_id: "m2",
			activity_type: "member.role_changed",
			content: {
				project_id: "p1",
				member_id: "m2",
				previous_role_name: "Viewer",
				role_name: "Editor",
			},
		});
		expect(text).toContain(
			"Summary: previous_role_name: Viewer; role_name: Editor\n",
		);
	});

	it("does not repeat the entity's current title, but keeps an old one", async () => {
		const created = await textFor({
			activity_type: "task.created",
			content: { title: "Fix login bug" },
		});
		expect(created).not.toContain("Summary:");

		const beforeRename = await textFor({
			activity_type: "task.created",
			content: { title: "Login broken" },
		});
		expect(beforeRename).toContain("Summary: title: Login broken\n");
	});

	it("keeps long values and summaries short", async () => {
		const longValue = await textFor({
			content: {
				changes: [{ field: "title", old: "x".repeat(500), new: "y" }],
			},
		});
		expect(longValue).toContain(`title: ${"x".repeat(80)}… → y`);

		const longComment = await textFor({
			activity_type: "comment",
			content: { text: "z".repeat(5000) },
		});
		expect(longComment).toContain(`Summary: ${"z".repeat(300)}…\n`);
	});

	it.each([
		{},
		null,
		[],
	])("leaves out the summary for content %j", async (content) => {
		expect(await textFor({ content })).not.toContain("Summary:");
	});

	it("marks a deleted entity and falls back to its recorded name", async () => {
		const text = await textFor({
			entity_type: "sprint",
			entity_title: "",
			entity_deleted: true,
			activity_type: "sprint.deleted",
			content: { name: "Sprint 4" },
		});
		expect(text).toContain("[sprint] Sprint 4 (deleted)");
		expect(text).not.toContain("Summary:");
	});

	it("still shows the page when one entry's rich text cannot be converted", async () => {
		// An inline type the converter does not know.
		const unknown = { type: "futureChip", props: { id: "m1", name: "Bob" } };
		const inTable = [
			{
				type: "table",
				content: {
					type: "tableContent",
					rows: [
						{ cells: [[{ type: "text", text: "Ask", styles: {} }, unknown]] },
					],
				},
			},
		];
		const result = await handleProjectActivityTool(
			"list_project_activities",
			{ projectId: "p1" },
			makeClient([
				{ ...activity, activity_type: "comment", content: inTable },
				{ ...activity, content: { nodes: [{ type: "trigger" }] } },
				activity,
			]),
		);
		expect(result.isError).toBeUndefined();
		const text = result.content[0].text;
		expect(text).toContain("Summary: Ask\n");
		expect(text).toContain('Summary: nodes: [{"type":"trigger"}]\n');
		expect(text).toContain("Summary: status: Todo → Done\n");
	});

	it("shows only the field name when a change has no values", async () => {
		const text = await textFor({
			content: {
				changes: [
					{ field: "custom_fields", old: null, new: null },
					{ field: "custom_fields" },
				],
			},
		});
		expect(text).toContain("Summary: custom_fields; custom_fields\n");
	});

	it("says edited when the shown parts of a change are the same", async () => {
		const blocks = (end: string) =>
			[...Array(20).fill("same"), end].map((text) => ({
				type: "paragraph",
				content: [{ type: "text", text, styles: {} }],
			}));
		const text = await textFor({
			content: {
				changes: [
					{ field: "content", old: blocks("old"), new: blocks("new") },
					{
						field: "title",
						old: `${"x".repeat(90)}a`,
						new: `${"x".repeat(90)}b`,
					},
				],
			},
		});
		expect(text).toContain("Summary: content: edited; title: edited\n");
	});

	it("marks rich text as cut when it has more blocks than are read", async () => {
		const text = await textFor({
			activity_type: "comment",
			content: Array.from({ length: 11 }, (_, i) => ({
				type: "paragraph",
				content: [{ type: "text", text: `p${i}`, styles: {} }],
			})),
		});
		expect(text).toContain("Summary: p0 p1 p2 p3 p4 p5 p6 p7 p8 p9…\n");
	});

	it("never cuts an emoji in half", async () => {
		const text = await textFor({
			content: {
				changes: [{ field: "title", old: `${"x".repeat(79)}😀more`, new: "y" }],
			},
		});
		expect(text).toContain(`title: ${"x".repeat(79)}😀… → y`);
	});

	it.each([
		["user", "Unknown user"],
		["agent", "Unknown agent"],
		["automation", "System"],
	])("names a missing %s actor %s", async (origin, name) => {
		const text = await textFor({
			actor_id: undefined,
			actor_name: "",
			actor_username: "",
			origin,
		});
		expect(text).toContain(`Actor: ${name}\n`);
	});

	it("shows System when an entry has no actor", async () => {
		const text = await textFor({
			actor_id: undefined,
			actor_name: "",
			actor_username: "",
			origin: "system",
		});
		expect(text).toContain("Actor: System\nOrigin: system");
	});

	it("says so when nothing matched", async () => {
		const result = await handleProjectActivityTool(
			"list_project_activities",
			{ projectId: "p1" },
			makeClient([]),
		);
		expect(result.content[0].text).toContain("No activities found.");
	});

	it("tells the agent how to reach older entries, only when there are some", async () => {
		const result = await handleProjectActivityTool(
			"list_project_activities",
			{ projectId: "p1" },
			makeClient([activity], "older"),
		);
		expect(result.content[0].text).toContain(
			'call list_project_activities again with cursor="older"',
		);
		expect(await textFor({})).not.toContain("cursor=");
	});
});
