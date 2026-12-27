// spec: features/cli/automation.feature
//
// `automation`, `initiative`, `bundle` and `export`: rules built node by node
// and seen to run, goals that reach across projects, agents and rules carried
// as a file, and a project dumped to one.

import fs from "node:fs";
import path from "node:path";
import { expect } from "@playwright/test";
import { cleanupProjects, newProject, test } from "../helpers/cli-test";
import { newRunId } from "../helpers/e2e-api";

test.describe("Automations and initiatives from the terminal", () => {
	test.afterAll(async ({ request }) => {
		await cleanupProjects(request, "U");
	});

	test("an automation is built, runs on a new task, and is taken apart", async ({
		cli,
	}) => {
		await newProject(cli, "U");
		const rule = await cli.json<{ id: string }>(
			"automation",
			"create",
			"--name",
			"Greet",
		);
		await cli.ok("automation", "edit", "Greet", "--description", "Says hello");
		expect(await cli.json("automation", "view", "Greet")).toMatchObject({
			automation: { description: "Says hello" },
		});
		const addNode = (kind: string, type: string, config?: unknown) =>
			cli.json<{ id: string }>(
				"automation",
				"node",
				"add",
				"Greet",
				"--kind",
				kind,
				"--type",
				type,
				...(config ? ["--config", JSON.stringify(config)] : []),
			);
		const trigger = await addNode("trigger", "task_created");
		const action = await addNode("action", "add_comment");
		await cli.ok(
			"automation",
			"node",
			"edit",
			"Greet",
			action.id,
			"--config",
			'{"comment":{"text":"Welcome aboard"}}',
			"--x",
			"200",
		);
		const edge = await cli.json<{ id: string }>(
			"automation",
			"edge",
			"add",
			"Greet",
			"--from",
			trigger.id,
			"--to",
			action.id,
		);
		const hook = await addNode("trigger", "api_trigger");
		expect(
			JSON.stringify(
				await cli.json("automation", "node", "webhook-token", "Greet", hook.id),
			),
		).toContain("token");
		await cli.ok("automation", "node", "remove", "Greet", hook.id, "--yes");

		await cli.ok("automation", "activate", "Greet");
		expect(await cli.table("automation", "list")).toContainEqual(
			expect.objectContaining({ NAME: "Greet", STATUS: "active" }),
		);
		await cli.ok("automation", "dependencies");
		await cli.ok("automation", "node-types");

		await cli.ok("task", "create", "--title", "Newcomer");
		const runs = () =>
			cli.table("automation", "runs", "Greet") as Promise<
				{ STATUS: string; ID: string }[]
			>;
		await expect
			.poll(async () => (await runs())[0]?.STATUS, { timeout: 60_000 })
			.toBe("completed");
		const [run] = await runs();
		expect(
			await cli.table("automation", "steps", "Greet", run.ID),
		).toContainEqual(expect.objectContaining({ NODE: action.id }));
		expect(JSON.stringify(await cli.json("task", "activity", "1"))).toContain(
			"Welcome aboard",
		);

		await cli.ok("automation", "deactivate", "Greet");
		await cli.ok("automation", "edge", "remove", "Greet", edge.id, "--yes");
		expect(
			JSON.stringify(await cli.json("automation", "view", rule.id)),
		).not.toContain(edge.id);
		await cli.ok("automation", "delete", "Greet", "--yes");
		expect((await cli.ok("automation", "list")).stdout).not.toContain("Greet");
	});

	test("an initiative gathers a project and its tasks", async ({ cli }) => {
		const project = await newProject(cli, "U");
		const task = await cli.json<{ id: string }>(
			"task",
			"create",
			"--title",
			"Toward the goal",
		);
		const title = `E2E goal ${newRunId()}`;
		const goal = await cli.json<{ id: string }>(
			"initiative",
			"create",
			"--title",
			title,
		);
		try {
			await cli.ok(
				"initiative",
				"edit",
				goal.id,
				"--description",
				"Ship it",
				"--importance",
				"3",
			);
			expect(await cli.json("initiative", "view", title)).toMatchObject({
				importance: 3,
			});
			expect(await cli.table("initiative", "list", "--all")).toContainEqual(
				expect.objectContaining({ ID: goal.id }),
			);

			await cli.ok("initiative", "project", "add", goal.id, project.prefix);
			await cli.ok("initiative", "task", "add", goal.id, project.prefix, "1");
			const tasks = () => cli.items("initiative", "tasks", goal.id);
			expect((await tasks()).map((t) => t.id)).toEqual([task.id]);
			expect(
				JSON.stringify(await cli.json("task", "initiatives", "1")),
			).toContain(goal.id);
			await cli.ok("initiative", "task", "remove", goal.id, task.id, "--yes");
			expect(await tasks()).toEqual([]);
			await cli.ok(
				"initiative",
				"project",
				"remove",
				goal.id,
				project.prefix,
				"--yes",
			);
			expect(
				JSON.stringify(await cli.json("initiative", "view", goal.id)),
			).not.toContain(project.id);
		} finally {
			await cli.ok("initiative", "delete", goal.id, "--yes");
		}
	});

	test("agents and automations travel as a bundle, and a project as an export", async ({
		cli,
	}) => {
		await newProject(cli, "U");
		const handle = `e2ecli-moved-${newRunId()}`.toLowerCase();
		const agent = await cli.json<{ id: string }>(
			"agent",
			"create",
			"--name",
			handle,
			"--handle",
			handle,
			// An ACP agent cannot be exported: its setup is on a computer.
			"--type",
			"llm",
			"--llm-provider",
			"anthropic",
			"--llm-model",
			"claude-sonnet-5",
			"--llm-api-key",
			"not-a-key",
			"--role",
			"Editor",
		);
		const rule = await cli.json<{ id: string }>(
			"automation",
			"create",
			"--name",
			"Carried",
		);
		const bundle = await cli.ok(
			"bundle",
			"export",
			"--agent-id",
			agent.id,
			"--automation-id",
			rule.id,
		);
		const file = path.join(cli.home, "bundle.json");
		fs.writeFileSync(file, bundle.stdout);

		// Into another project, under another handle.
		await newProject(cli, "U");
		const rename = ["--handle", `${handle}=${handle}-2`];
		expect(
			(await cli.ok("bundle", "preview", file, ...rename)).stdout,
		).toContain(handle);
		const viewer = (await cli.table("role", "list")).find(
			(r) => r.NAME === "Viewer",
		);
		await cli.ok(
			"bundle",
			"apply",
			file,
			...rename,
			"--role-id",
			viewer?.ID ?? "",
		);
		expect((await cli.ok("agent", "list")).stdout).toContain(`${handle}-2`);
		expect((await cli.ok("automation", "list")).stdout).toContain("Carried");

		const asked = await cli.json<{ id: string }>("export", "request");
		await expect
			.poll(
				async () =>
					(await cli.json<{ status: string }>("export", "view", asked.id))
						.status,
				{ timeout: 90_000 },
			)
			.toBe("completed");
		expect(await cli.table("export", "list")).toContainEqual(
			expect.objectContaining({ STATUS: "completed", ID: asked.id }),
		);
		const out = path.join(cli.home, "project.export");
		await cli.ok("export", "download", asked.id, "--output", out);
		expect(fs.statSync(out).size).toBeGreaterThan(0);
	});
});
