import { afterEach, describe, expect, it, vi } from "vitest";
import { openInBrowser } from "../../cli/browser.js";
import {
	MEMBERS,
	makeTask,
	PROJECT,
	SPRINTS,
	startPaca,
	uuid,
} from "./fake-paca.js";
import { type FakeRequest, failure, ok } from "./fake-server.js";

vi.mock("../../cli/browser.js", () => ({ openInBrowser: vi.fn() }));

const paragraph = (text: string) => ({
	type: "paragraph",
	content: [{ type: "text", text, styles: {} }],
});
const parent = makeTask(1, { title: "Epic" });
const task = makeTask(2, {
	description: [paragraph("Hello"), paragraph("World\u001b[2J")],
	assignee_ids: [MEMBERS[0].id, MEMBERS[1].id],
	reporter_id: MEMBERS[1].id,
	sprint_id: SPRINTS[0].id,
	parent_task_id: parent.id,
	story_points: 0,
	tags: ["api", "ui"],
	due_date: "2026-03-01T00:00:00Z",
});
const url = (base: string) => `${base}/projects/${PROJECT.id}/tasks/${task.id}`;

const activity = (n: number, type: string, text: string) => ({
	id: uuid(8, n),
	activity_type: type,
	actor_name: "Anna Kim",
	created_at: `2026-01-0${n}T10:20:30Z`,
	content: type === "comment" ? [paragraph(text)] : {},
});
const activities = ({ path }: FakeRequest) =>
	path.endsWith("/activities")
		? ok({
				items: [
					activity(3, "comment", "newer"),
					activity(2, "task.updated", ""),
					activity(1, "comment", "older"),
				],
				next_cursor: null,
			})
		: undefined;

let paca: Awaited<ReturnType<typeof startPaca>>;
const start = async (answer?: Parameters<typeof startPaca>[1]) => {
	paca = await startPaca([parent, task], answer);
	return (...args: string[]) => paca.run(["task", "view", ...args]);
};
afterEach(() => paca.close());

describe("paca task view", () => {
	it("shows a task by its key with names for the IDs", async () => {
		const view = await start();
		const { code, out, err } = await view("web-2");
		expect(code).toBe(0);
		expect(err).toBe("");
		expect(out).toBe(
			[
				"Task\tWEB-2",
				"Title\tTask 2",
				"Status\tTo do",
				"Type\tTask",
				"Assignees\tSam Lee, Anna Kim",
				"Reporter\tAnna Kim",
				"Sprint\tSprint 1",
				"Parent\t#1 Epic",
				"Importance\t0",
				"Story points\t0",
				"Tags\tapi, ui",
				"Due\t2026-03-01",
				`URL\t${url(paca.url)}`,
				"",
				"Hello",
				"",
				"World\u001b[2J",
				"",
			].join("\n"),
		);
	});

	it("does not let a task drive the terminal", async () => {
		await start();
		const { out } = await paca.run(["task", "view", "WEB-2"], {
			terminal: true,
		});
		expect(out).toContain("Title:         Task 2");
		expect(out).toContain("World");
		expect(out).not.toContain("\u001b");
	});

	it("finds a task by number or ID in a project", async () => {
		const view = await start();
		for (const ref of ["2", "#2", task.id])
			expect((await view(ref, "-p", "WEB")).out).toContain("Task\tWEB-2\n");
		expect((await view("2", "-p", "Ideas")).out).toContain("Task\t#2\n");

		let { code, err } = await view("2");
		expect(code).toBe(1);
		expect(err).toContain("Name a project with -p");
		({ code, err } = await view("two", "-p", "WEB"));
		expect(code).toBe(1);
		expect(err).toContain("is not a task");
	});

	it("takes the key from the task, not from what was typed", async () => {
		const view = await start();
		expect((await view("web-002")).out).toContain("Task\tWEB-2\n");
	});

	it("refuses a key from another project than -p names", async () => {
		const view = await start();
		expect((await view("WEB-2", "-p", "Web shop")).code).toBe(0);
		const { code, out, err } = await view("WEB-2", "-p", "Ideas");
		expect({ code, out }).toEqual({ code: 1, out: "" });
		expect(err).toContain("WEB-2 is not in the project Ideas");
		expect((await view("WEB-2", "-p", "nope")).err).toContain(
			'There is no project "nope"',
		);
	});

	it("says when the connection breaks in the middle of the answer", async () => {
		const view = await start(({ path }) =>
			path.includes("/by-key/")
				? { status: 200, body: '{"success":', cut: true }
				: undefined,
		);
		const { code, err } = await view("WEB-2");
		expect(code).toBe(3);
		expect(err).toContain("broke off in the middle of its answer");
	});

	it("says that a task may be missing or forbidden", async () => {
		const view = await start();
		const { code, err } = await view("WEB-99");
		expect(code).toBe(1);
		expect(err).toBe("WEB-99 not found, or you have no access to it.\n");
	});

	it("shows IDs when the names may not be read", async () => {
		const view = await start(({ path }) =>
			/members|sprints/.test(path)
				? failure(403, "FORBIDDEN", "forbidden")
				: undefined,
		);
		const { code, out } = await view("WEB-2");
		expect(code).toBe(0);
		expect(out).toContain(`Reporter\t${MEMBERS[1].id}`);
		expect(out).toContain(`Sprint\t${SPRINTS[0].id}`);
	});

	it("shows the comments, oldest first", async () => {
		const view = await start(activities);
		const { out } = await view("WEB-2", "--comments");
		expect(out).toMatch(
			/--- Anna Kim, 2026-01-01 10:20 UTC\nolder\n\n--- Anna Kim, 2026-01-03 10:20 UTC\nnewer\n$/,
		);
	});

	it("prints JSON with the description and comments as Markdown", async () => {
		const view = await start(activities);
		const shown = JSON.parse((await view("WEB-2", "--json")).out);
		expect(shown).toEqual({
			...task,
			key: "WEB-2",
			url: url(paca.url),
			status_name: "To do",
			type_name: "Task",
			description_markdown: "Hello\n\nWorld\u001b[2J",
		});
		const { comments } = JSON.parse(
			(await view("WEB-2", "--json", "--comments")).out,
		);
		expect(
			comments.map((c: { content_markdown: string }) => c.content_markdown),
		).toEqual(["older", "newer"]);
	});

	it("opens the browser", async () => {
		const view = await start();
		const { code, out } = await view("WEB-2", "--web");
		expect(code).toBe(0);
		expect(out).toBe("");
		expect(openInBrowser).toHaveBeenCalledExactlyOnceWith(url(paca.url));
	});
});
