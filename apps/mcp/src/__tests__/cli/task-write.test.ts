import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it } from "vitest";
import {
	MEMBERS,
	makeTask,
	PROJECT,
	SPRINTS,
	STATUSES,
	startPaca,
	TYPES,
} from "./fake-paca.js";
import { failure, ok } from "./fake-server.js";

const [SAM, ANNA, HELPER] = MEMBERS.map((member) => member.id);
const existing = makeTask(1, {
	assignee_ids: [SAM, HELPER],
	tags: ["api", "ui"],
	version: 7,
});

let paca: Awaited<ReturnType<typeof startPaca>>;
afterEach(() => paca.close());

/** Starts a server that accepts writes. The first `conflicts` updates find
 *  that someone else has just added a tag. */
async function start(task = existing, conflicts = 0) {
	const current = { ...task };
	paca = await startPaca([current], ({ method, path, body }) => {
		if (method === "GET") return undefined;
		if (path.endsWith("/comments"))
			return ok({ id: "c1", activity_type: "comment", ...body }, 201);
		if (method === "POST") return ok(makeTask(5, body), 201);
		if (conflicts-- > 0) {
			current.version++;
			current.tags = [...current.tags, `other${current.version}`];
			return failure(412, "VERSION_CONFLICT", "the task has changed");
		}
		return ok({ ...current, ...body });
	});
}
const writes = () =>
	paca.requests.filter((request) => request.method !== "GET");
const task = (...argv: string[]) => paca.run(["task", ...argv]);
const url = (id: string) => `${paca.url}/projects/${PROJECT.id}/tasks/${id}\n`;
const paragraph = (text: string) =>
	expect.objectContaining({
		type: "paragraph",
		content: [{ type: "text", text, styles: {} }],
	});

describe("paca task create", () => {
	it("sends every field and prints the task's address", async () => {
		await start();
		const { code, out, err } = await task(
			"create",
			...["-p", "WEB", "-t", "Fix login", "--body", "Some text"],
			...["--status", "in progress", "--type", "Bug", "--sprint", "Sprint 1"],
			...["--parent", "WEB-1", "--importance", "3", "--points", "5"],
			...["--assignee", "@me", "--assignee", "anna", "--tag", "a,b"],
			...["--start", "2026-01-02", "--due", "2026-01-31"],
		);
		expect(err).toBe("Created WEB-5.\n");
		expect(code).toBe(0);
		expect(out).toBe(url(makeTask(5).id));
		const [request] = writes();
		expect(request.path).toBe(`/api/v1/projects/${PROJECT.id}/tasks`);
		expect(request.body).toEqual({
			project_id: PROJECT.id,
			title: "Fix login",
			description: [paragraph("Some text")],
			status_id: STATUSES[1].id,
			task_type_id: TYPES[1].id,
			sprint_id: SPRINTS[0].id,
			parent_task_id: existing.id,
			importance: 3,
			story_points: 5,
			assignee_ids: [SAM, ANNA],
			tags: ["a,b"],
			start_date: "2026-01-02T00:00:00Z",
			due_date: "2026-01-31T00:00:00Z",
		});
	});

	it("leaves status and type to the server", async () => {
		await start();
		await task("create", "-p", "WEB", "-t", "x");
		expect(writes()[0].body).toEqual({
			project_id: PROJECT.id,
			title: "x",
			description: null,
			assignee_ids: [],
		});
	});

	it("reads the description from a file or stdin", async () => {
		await start();
		const dir = fs.mkdtempSync(path.join(os.tmpdir(), "paca-body-"));
		const file = path.join(dir, "notes.md");
		fs.writeFileSync(file, "From a file");
		const create = ["task", "create", "-p", "WEB", "-t", "x", "--body-file"];
		await paca.run([...create, file]);
		await paca.run([...create, "-"], { input: "From stdin" });
		fs.rmSync(dir, { recursive: true });
		expect(writes().map(({ body }) => body.description)).toEqual([
			[paragraph("From a file")],
			[paragraph("From stdin")],
		]);
		const { code, err } = await paca.run([...create, file]);
		expect(code).toBe(1);
		expect(err).toContain(`Cannot read ${file}`);
	});

	it("says that an assigned agent may start working", async () => {
		await start();
		const { err } = await task(
			...["create", "-p", "WEB", "-t", "x", "--assignee", "helper"],
		);
		expect(err).toContain("Helper is an agent and may start working");
	});

	it("creates nothing when something is wrong", async () => {
		await start();
		for (const [flags, message] of [
			[[], "--title"],
			[["-t", "  "], "cannot be empty"],
			[["-t", "x", "--status", "nope"], 'no status "nope"'],
			[["-t", "x", "--assignee", "nope"], 'no member "nope"'],
			[["-t", "x", "--points", "1.5"], "whole number"],
			[["-t", "x", "--due", "31-01-2026"], "must be a date"],
			[["-t", "x", "--body", "a", "--body-file", "b"], "not both"],
		] as const) {
			const { code, err } = await task("create", "-p", "WEB", ...flags);
			expect(code).toBe(1);
			expect(err).toContain(message);
		}
		expect(writes()).toEqual([]);
	});
});

describe("paca task update", () => {
	it("sends only what was asked for", async () => {
		await start();
		const { code, out, err } = await task(
			"update",
			"WEB-1",
			"--status",
			"done",
		);
		expect(code).toBe(0);
		expect(out).toBe(url(existing.id));
		expect(err).toBe("Updated WEB-1.\n");
		expect(writes()).toHaveLength(1);
		expect(writes()[0]).toMatchObject({
			method: "PATCH",
			path: `/api/v1/projects/${PROJECT.id}/tasks/${existing.id}`,
			body: { status_id: STATUSES[2].id },
		});
		expect(Object.keys(writes()[0].body)).toEqual(["status_id"]);
	});

	it("adds and removes tags and assignees on the version it read", async () => {
		await start();
		await task(
			...["edit", "WEB-1", "--add-tag", "new", "--add-tag", "api"],
			...["--remove-tag", "ui"],
			...["--add-assignee", "Anna Kim", "--remove-assignee", "@me"],
		);
		const [request] = writes();
		expect(request.body).toEqual({
			tags: ["api", "new"],
			assignee_ids: [HELPER, ANNA],
		});
		expect(request.headers["if-match"]).toBe("7");
	});

	it("keeps what someone else changed at the same time", async () => {
		await start(existing, 3);
		const { code } = await task("update", "WEB-1", "--add-tag", "new");
		expect(code).toBe(0);
		const requests = writes();
		expect(requests).toHaveLength(4);
		expect(requests[3].headers["if-match"]).toBe("10");
		expect(requests[3].body.tags).toEqual([
			...["api", "ui", "other8", "other9", "other10", "new"],
		]);
	});

	it("gives up with exit code 2 after three retries", async () => {
		await start(existing, 100);
		const { code, out, err } = await task("update", "WEB-1", "--add-tag", "x");
		expect(code).toBe(2);
		expect(out).toBe("");
		expect(err).toContain("nothing was saved");
		expect(writes()).toHaveLength(4);
	});

	it("names the tasks that block a task from being closed", async () => {
		paca = await startPaca([existing], ({ method }) =>
			method === "PATCH"
				? {
						status: 409,
						body: {
							success: false,
							error_code: "TASK_BLOCKED_BY_OPEN_TASKS",
							error: "cannot be completed while blocking tasks are open",
							error_details: { blocking_task_numbers: "12,15" },
						},
					}
				: undefined,
		);
		for (const [ref, blockers] of [
			[["WEB-1"], "WEB-12, WEB-15"],
			[["1", "-p", "Ideas"], "#12, #15"],
		] as const) {
			const { code, err } = await task("update", ...ref, "--status", "Done");
			expect(code).toBe(1);
			expect(err).toContain(`before the tasks that block it: ${blockers}.`);
		}
	});

	it("changes nothing when the task is not in the project of -p", async () => {
		await start();
		for (const argv of [
			["update", "WEB-1", "-p", "Ideas", "--title", "x"],
			["comment", "WEB-1", "-p", "Ideas", "--body", "x"],
		]) {
			const { code, err } = await task(...argv);
			expect(code).toBe(1);
			expect(err).toContain("WEB-1 is not in the project Ideas");
		}
		expect(writes()).toEqual([]);
	});

	it("says which flag needs a list that may not be read", async () => {
		paca = await startPaca([existing], ({ path }) =>
			path.endsWith("/members") || path.endsWith("/sprints")
				? failure(403, "FORBIDDEN", "forbidden")
				: undefined,
		);
		for (const [flag, what] of [
			["--add-assignee", "members"],
			["--remove-assignee", "members"],
			["--sprint", "sprints"],
		]) {
			const { code, err } = await task("update", "WEB-1", flag, "x");
			expect(code).toBe(1);
			expect(err).toContain(`Cannot use ${flag}: you may not read the ${what}`);
		}
	});

	it("clears fields", async () => {
		await start();
		await task(
			...["update", "WEB-1", "--due", "none", "--start", "none"],
			...["--sprint", "none", "--parent", "none", "--points", "none"],
			...["--body", ""],
		);
		expect(writes()[0].body).toEqual({
			description: null,
			due_date: null,
			start_date: null,
			sprint_id: null,
			parent_task_id: null,
			story_points: null,
		});
	});

	it("does not drop mentions and embeds unless told to", async () => {
		const description = [
			{ type: "paragraph", content: [{ type: "teamMention", props: {} }] },
			{ type: "image", props: { url: "docfile://x" } },
		];
		await start(makeTask(1, { description }));
		const { code, err } = await task("update", "WEB-1", "--body", "New");
		expect(code).toBe(1);
		expect(err).toContain("has mentions, images");
		expect(err).toContain("--force");
		expect(writes()).toEqual([]);

		expect((await task("update", "WEB-1", "--title", "New")).code).toBe(0);
		await task("update", "WEB-1", "--body", "New", "--force");
		expect(writes()[1].body.description).toEqual([paragraph("New")]);
	});

	it("warns only about agents that were not assigned before", async () => {
		await start();
		const add = ["update", "WEB-1", "--add-assignee", "helper"];
		expect((await task(...add)).err).not.toContain("agent");
		paca.close();
		await start(makeTask(1));
		expect((await task(...add)).err).toContain("Helper is an agent");
	});

	it("needs something to change and a title that is not empty", async () => {
		await start();
		for (const [flags, message] of [
			[[], "Nothing to change"],
			[["--force"], "Nothing to change"],
			[["--title", ""], "cannot be empty"],
		] as const) {
			const { code, err } = await task("update", "WEB-1", ...flags);
			expect(code).toBe(1);
			expect(err).toContain(message);
		}
		expect(writes()).toEqual([]);
	});

	it("prints the task as JSON", async () => {
		await start();
		const { out } = await task(
			...["update", "WEB-1", "--status", "Done", "--json"],
		);
		expect(JSON.parse(out)).toMatchObject({
			id: existing.id,
			key: "WEB-1",
			status_name: "Done",
			type_name: "Task",
		});
	});
});

describe("paca task comment", () => {
	it("posts Markdown with mentions", async () => {
		await start();
		const { code, out, err } = await task(
			...["comment", "WEB-1", "--body", "Hi @anna"],
		);
		expect(code).toBe(0);
		expect(out).toBe(url(existing.id));
		expect(err).toBe("Commented on WEB-1.\n");
		const [request] = writes();
		expect(request.path).toBe(
			`/api/v1/projects/${PROJECT.id}/tasks/${existing.id}/activities/comments`,
		);
		expect(JSON.stringify(request.body.content)).toContain(
			'"type":"teamMention"',
		);
	});

	it("refuses an empty comment", async () => {
		await start();
		for (const flags of [[], ["--body", " "]]) {
			const { code, err } = await task("comment", "WEB-1", ...flags);
			expect(code).toBe(1);
			expect(err).toContain("--body-file");
		}
		expect(writes()).toEqual([]);
	});
});
