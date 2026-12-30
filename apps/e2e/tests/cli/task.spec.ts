// spec: features/cli/task.feature
//
// Every `task` command but the Git ones (git.spec.ts): naming tasks by number
// and key, comments, links, attachments, several tasks at once, and the lists
// of what is yours. work.spec.ts covers the list filters.

import fs from "node:fs";
import path from "node:path";
import { expect } from "@playwright/test";
import { cleanupProjects, newProject, test } from "../helpers/cli-test";
import { newRunId, USERNAME } from "../helpers/e2e-api";

interface Task {
	id: string;
	title: string;
}

test.describe("Tasks from the terminal", () => {
	test.afterAll(async ({ request }) => {
		await cleanupProjects(request, "T");
	});

	test("are found by number and key, linked, discussed and deleted", async ({
		cli,
	}) => {
		const project = await newProject(cli, "T");
		const first = await cli.json<Task>(
			"task",
			"create",
			"--title",
			"First",
			"--assignee",
			USERNAME,
			"--tags",
			"a,b",
			"--story-points",
			"3",
		);
		const second = await cli.json<Task>("task", "create", "--title", "Second");
		const key = `${project.prefix}-1`;

		expect(await cli.json("task", "number", "1")).toMatchObject({
			id: first.id,
		});
		expect(await cli.json("task", "key", key)).toMatchObject({ id: first.id });
		expect(await cli.json("task", "view", "2")).toMatchObject({
			id: second.id,
		});
		expect(await cli.table("task", "list")).toContainEqual(
			expect.objectContaining({ TITLE: "First", POINTS: "3" }),
		);
		expect((await cli.ok("task", "tags")).stdout).toContain("a");
		expect(
			JSON.stringify(await cli.json("task", "columns", "--column-by", "tags")),
		).toContain('"a"');
		expect(await cli.table("task", "mine", "--all")).toContainEqual(
			expect.objectContaining({ TITLE: "First", ID: first.id }),
		);
		await cli.ok("task", "waiting");
		await cli.ok("task", "initiatives", key);

		await cli.ok("task", "link", "add", key, "--to", "2", "--type", "blocks");
		const links = () => cli.items("task", "link", "list", key);
		const [link] = await links();
		expect(JSON.stringify(link)).toContain(second.id);
		expect(
			JSON.stringify(await cli.json("task", "link", "all", "--type", "blocks")),
		).toContain(second.id);
		await cli.ok("task", "link", "remove", key, link.id, "--yes");
		expect(await links()).toEqual([]);

		const comment = await cli.json<{ id: string }>(
			"task",
			"comment",
			"add",
			key,
			"--body",
			"Started",
		);
		await cli.ok(
			"task",
			"comment",
			"edit",
			key,
			comment.id,
			"--body",
			"Finished",
		);
		const activity = async () =>
			JSON.stringify(await cli.json("task", "activity", key));
		expect(await activity()).toContain("Finished");
		expect(await cli.table("task", "activity", key)).toContainEqual(
			expect.objectContaining({ WHO: "Admin", ID: comment.id }),
		);
		await cli.ok("task", "comment", "delete", key, comment.id, "--yes");
		expect(await activity()).not.toContain("Finished");

		await cli.ok(
			"task",
			"bulk-edit",
			"--task",
			"1,2",
			"--status",
			"Todo",
			"--importance",
			"3",
		);
		expect(await cli.json("task", "count", "--status", "Todo")).toEqual({
			total_count: 2,
		});
		await cli.ok("task", "bulk-delete", "--task", "2", "--yes");
		await cli.ok("task", "delete", key, "--yes");
		expect(await cli.items("task", "list")).toEqual([]);
	});

	test("carry files, which come back as they went", async ({ cli }) => {
		await newProject(cli, "T");
		await cli.ok("task", "create", "--title", "With a file");
		const bytes = Buffer.from("name,value\nalpha,1\n");
		fs.writeFileSync(path.join(cli.home, "table.csv"), bytes);
		await cli.ok("task", "attach", "1", "table.csv");

		const attachments = () => cli.table("task", "attachment", "list", "1");
		const [attached] = await attachments();
		expect(attached).toMatchObject({ NAME: "table.csv", SIZE: "19" });
		expect(
			JSON.stringify(
				await cli.json("task", "attachment", "view", "1", attached.ID),
			),
		).toContain("table.csv");
		const { url } = await cli.json<{ url: string }>(
			"task",
			"attachment",
			"url",
			"1",
			attached.ID,
		);
		expect(url).toContain("http");
		expect(
			(await cli.ok("task", "attachment", "read", "1", attached.ID)).stdout,
		).toContain("alpha,1");
		await cli.ok(
			"task",
			"attachment",
			"download",
			"1",
			attached.ID,
			"--output",
			"copy.csv",
		);
		expect(fs.readFileSync(path.join(cli.home, "copy.csv"))).toEqual(bytes);
		await cli.ok("task", "attachment", "delete", "1", attached.ID, "--yes");
		expect(await cli.items("task", "attachment", "list", "1")).toEqual([]);

		// A list longer than a page says so, and --all reads the rest.
		for (const name of ["one.csv", "two.csv"]) {
			fs.writeFileSync(path.join(cli.home, name), bytes);
			await cli.ok("task", "attach", "1", name);
		}
		const paged = ["task", "attachment", "list", "1", "--limit", "1"];
		expect((await cli.ok(...paged)).stderr).toContain("More: --cursor ");
		expect(await cli.table(...paged, "--all")).toHaveLength(2);

		// A file can be moved into a folder of the task, and stays attached.
		const mkdir = (...args: string[]) =>
			cli.json<{ id: string }>("task", "attachment", "mkdir", "1", ...args);
		const specs = await mkdir("--name", "Specs");
		const drafts = await mkdir("--name", "Drafts", "--parent", specs.id);
		expect(
			await cli.json("task", "attachment", "folders", "1"),
		).toMatchObject({
			folders: [
				{ name: "Drafts", parent_id: specs.id, file_count: 0 },
				{ name: "Specs", file_count: 0 },
			],
		});
		const [moved] = await attachments();
		await cli.ok("file", "edit", moved.ID, "--move", "--parent", drafts.id);
		expect(
			await cli.table("task", "attachment", "list", "1", "--folder", drafts.id),
		).toMatchObject([{ ID: moved.ID }]);
		expect(await attachments()).toHaveLength(2);
	});

	test("are grouped as a board shows them, and can be written by an agent", async ({
		cli,
	}) => {
		await newProject(cli, "T");
		await cli.ok("task", "create", "--title", "Board card", "--type", "Bug");
		expect(
			(await cli.ok("task", "board", "--swimlane-by", "type")).stdout,
		).toContain("swimlanes");

		// The agent has no computer running it: the request is queued for one.
		const handle = `e2ecli-writer-${newRunId()}`.toLowerCase();
		await cli.ok(
			"agent",
			"create",
			"--name",
			handle,
			"--handle",
			handle,
			"--type",
			"acp",
			"--acp-provider",
			"claude-code",
			"--role",
			"Editor",
		);
		await cli.ok("task", "write-with-ai", "1", "--agent", handle);
		expect(await cli.items("conversation", "list")).toHaveLength(1);
	});
});
