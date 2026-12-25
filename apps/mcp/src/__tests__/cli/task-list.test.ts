import { afterEach, beforeEach, describe, expect, it } from "vitest";
import {
	MEMBERS,
	makeTask,
	NO_PREFIX,
	PROJECT,
	SPRINTS,
	STATUSES,
	startPaca,
	TYPES,
	uuid,
} from "./fake-paca.js";
import { failure, ok } from "./fake-server.js";

const [TODO, DOING, DONE] = STATUSES.map((status) => status.id);
const tasks = [
	makeTask(1, {
		title: "First\ttask",
		assignee_ids: [MEMBERS[0].id, MEMBERS[2].id],
		due_date: "2026-03-01T00:00:00Z",
	}),
	makeTask(2, { status_id: DOING }),
	makeTask(3, { status_id: DONE }),
	makeTask(4, { status_id: undefined }),
];

let paca: Awaited<ReturnType<typeof startPaca>>;
beforeEach(async () => {
	paca = await startPaca(tasks);
});
afterEach(() => paca.close());

const list = (...flags: string[]) =>
	paca.run(["task", "list", "-p", "WEB", ...flags]);
const keys = (out: string) =>
	out
		.trimEnd()
		.split("\n")
		.map((line) => line.split("\t")[0]);

describe("paca task list", () => {
	it("lists open tasks, also those without a status", async () => {
		const { code, out, err } = await list();
		expect(code).toBe(0);
		expect(err).toBe("");
		expect(out).toBe(
			[
				"WEB-1\tTo do\tFirst task\tSam Lee, Helper\t2026-03-01",
				"WEB-2\tIn progress\tTask 2\t\t",
				"WEB-4\t\tTask 4\t\t",
				"",
			].join("\n"),
		);
	});

	it("lists closed or all tasks on request", async () => {
		expect(keys((await list("--state", "closed")).out)).toEqual(["WEB-3"]);
		expect(keys((await list("--state", "all")).out)).toHaveLength(4);
		const { code, err } = await list("--state", "done");
		expect(code).toBe(1);
		expect(err).toContain("open, closed, all");
	});

	it("does not list open tasks as closed when no status is a closed one", async () => {
		paca.close();
		paca = await startPaca(tasks, ({ path }) =>
			path.endsWith("/task-statuses")
				? { status: 200, body: { success: true, data: [STATUSES[0]] } }
				: undefined,
		);
		const { code, out, err } = await list("--state", "closed");
		expect(code).toBe(0);
		expect(out).toBe("");
		expect(err).toBe("No closed tasks found.\n");
	});

	it("cuts at the limit across both kinds of open tasks", async () => {
		let { out, err } = await list("--limit", "2");
		expect(keys(out)).toEqual(["WEB-1", "WEB-2"]);
		expect(err).toContain("first 2 of 3 open tasks");
		({ out, err } = await list("--limit", "3"));
		expect(keys(out)).toEqual(["WEB-1", "WEB-2", "WEB-4"]);
		expect(err).toBe("");
	});

	it("reads every page with --all", async () => {
		paca.close();
		paca = await startPaca(
			Array.from({ length: 250 }, (_, i) => makeTask(i + 1)),
		);
		const { out, err } = await list("--all");
		expect(keys(out)).toHaveLength(250);
		expect(new Set(keys(out)).size).toBe(250);
		expect(err).toBe("");
	});

	it("turns names into the API's filters", async () => {
		const { code } = await list(
			...["--status", "in PROGRESS", "--status", DONE],
			...["--type", "bug", "--tag", "a&b", "--tag", "c"],
			...["--assignee", "@me", "--assignee", "Anna Kim", "--reporter", "@anna"],
			...["--sprint", "sprint 1", "--parent", "WEB-1", "--search", "pay now"],
			...["--due-after", "2026-01-01", "--due-before", "2026-02-01"],
		);
		expect(code).toBe(0);
		const [query, ...others] = paca.taskQueries();
		expect(others).toEqual([]);
		expect(Object.fromEntries(query)).toEqual({
			status_ids: `${DOING},${DONE}`,
			task_type_ids: TYPES[1].id,
			tags: "a&b,c",
			assignee_ids: `${MEMBERS[0].id},${MEMBERS[1].id}`,
			reporter_ids: MEMBERS[1].id,
			sprint_id: SPRINTS[0].id,
			parent_task_id: tasks[0].id,
			search: "pay now",
			due_date_after: "2026-01-01",
			due_date_before: "2026-02-01",
			include: "assignees",
			page_size: "30",
		});
	});

	it("filters by nobody and by no sprint", async () => {
		await list("--assignee", "none", "--sprint", "none", "--state", "all");
		const [query] = paca.taskQueries();
		expect(query.get("assignee_id")).toBe("null");
		expect(query.get("sprint_id")).toBe("null");
	});

	it("refuses what the API would misread or ignore", async () => {
		for (const [flags, message] of [
			[["--tag", "a,b"], "cannot contain a comma"],
			[["--due-before", "2026-02-30"], "must be a date"],
			[["--due-before", "tomorrow"], "must be a date"],
			[["--status", "Nope"], "To do; In progress; Done"],
			[["--status", "Done", "--state", "open"], "either --status or --state"],
			[["--assignee", "none", "--assignee", "@me"], "cannot be combined"],
		] as const) {
			const { code, err } = await list(...flags);
			expect(code).toBe(1);
			expect(err).toContain(message);
		}
		expect(paca.taskQueries()).toEqual([]);
	});

	it("refuses an empty value rather than list everything", async () => {
		for (const flag of [
			...["--assignee", "--reporter", "--status", "--type", "--tag"],
			...["--sprint", "--parent", "--search", "--due-after", "--due-before"],
		]) {
			const { code, err } = await list(flag, "");
			expect(code).toBe(1);
			expect(err).toContain(`${flag} cannot be empty`);
		}
		expect(paca.requests).toEqual([]);
	});

	it("does not take @ for a member without a username", async () => {
		paca.close();
		paca = await startPaca(tasks, ({ path }) =>
			path.endsWith("/members")
				? ok({ items: [{ ...MEMBERS[0], username: "", full_name: "CI" }] })
				: undefined,
		);
		const { code, err } = await list("--assignee", "@");
		expect(code).toBe(1);
		expect(err).toContain("There is no member");
	});

	it("says which flag needs a list that may not be read", async () => {
		let denied = "";
		paca.close();
		paca = await startPaca(tasks, ({ path }) =>
			path.endsWith(denied)
				? failure(403, "FORBIDDEN", "forbidden")
				: undefined,
		);
		for (const [flag, path, what] of [
			["--assignee", "/members", "members"],
			["--reporter", "/members", "members"],
			["--sprint", "/sprints", "sprints"],
			["--type", "/task-types", "task types"],
			["--status", "/task-statuses", "statuses"],
		]) {
			denied = path;
			const { code, err } = await list(flag, "x");
			expect(code).toBe(1);
			expect(err).toBe(
				`Cannot use ${flag}: you may not read the ${what} of this project.\n`,
			);
		}
	});

	it("explains @me for a key without a user and for a non-member", async () => {
		paca.close();
		paca = await startPaca(tasks, ({ path }) =>
			path.endsWith("/users/me")
				? failure(404, "USER_NOT_FOUND", "user not found")
				: undefined,
		);
		expect((await list("--assignee", "@me")).err).toContain(
			"needs the API key of a person",
		);
		paca.close();
		paca = await startPaca(tasks, ({ path, query }) =>
			path.endsWith("/members") && query.has("ids")
				? { status: 200, body: { success: true, data: { items: [] } } }
				: undefined,
		);
		expect((await list("--assignee", "@me")).err).toContain(
			"sam is not a member of this project.\n",
		);
	});

	it("prints the API's objects with names and addresses as JSON", async () => {
		const { out } = await list("--json", "--limit", "1");
		expect(JSON.parse(out)).toEqual([
			{
				...tasks[0],
				key: "WEB-1",
				url: `${paca.url}/projects/${PROJECT.id}/tasks/${tasks[0].id}`,
				status_name: "To do",
				type_name: "Task",
			},
		]);
	});

	it("shows numbers in a project without a prefix", async () => {
		const { out } = await paca.run(["task", "list", "-p", "Ideas"]);
		expect(keys(out)[0]).toBe("#1");
		expect(NO_PREFIX.task_id_prefix).toBe("");
	});
});

describe("value lists", () => {
	it.each([
		["status", `To do\ttodo\t${TODO}`, STATUSES],
		["type", `Task\t${TYPES[0].id}`, TYPES],
		["sprint", `Sprint 1\tactive\t2026-01-05\t\t${SPRINTS[0].id}`, SPRINTS],
		["member", `sam\tSam Lee\thuman\t${uuid(5, 1)}`, MEMBERS],
	])("paca %s list", async (name, firstLine, all) => {
		const { code, out } = await paca.run([name, "list", "-p", "web"]);
		expect(code).toBe(0);
		expect(out.split("\n")[0]).toBe(firstLine);
		const json = await paca.run([name, "list", "-p", "web", "--json"]);
		expect(JSON.parse(json.out)).toEqual(all);
	});

	it("cuts at the limit", async () => {
		const { out, err } = await paca.run([
			...["status", "list", "-p", "web", "--limit", "2"],
		]);
		expect(out.trimEnd().split("\n")).toHaveLength(2);
		expect(err).toContain("first 2 statuses");
	});
});
