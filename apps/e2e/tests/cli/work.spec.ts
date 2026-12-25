// spec: features/cli/work.feature
// seed: tests/seed.spec.ts
//
// Everyday work from the terminal: the real `paca` binary against the stack,
// naming things the way a person would, and the web app showing the result.
// The CLI signs in with an API key here; sign-in.spec.ts covers OAuth.
//
// The API ignores a query parameter it does not know, so every list filter is
// checked by what it leaves out: a filter sent under the wrong name fails here.

import fs from "node:fs";
import path from "node:path";
import { expect, test } from "@playwright/test";
import {
	API_URL,
	authRequest,
	BASE_URL,
	cleanupProjectsByPrefix,
	newRunId,
	signIn,
	USERNAME,
} from "../helpers/e2e-api";
import { buildPaca, PacaCli } from "../helpers/paca-cli";

const PREFIX = "E2E_CLIWORK_";

interface Task {
	id: string;
	title: string;
}

interface Page<T> {
	items: T[];
	next_cursor?: string;
}

test.describe("Working from the terminal", () => {
	let cli: PacaCli;
	let key: { id: string; key: string };
	/** The project's task prefix, such as W1A2B. */
	let prefix: string;
	let projectId: string;

	test.beforeAll(async ({ playwright }) => {
		test.setTimeout(180_000); // The first build of the CLI.
		buildPaca();
		const request = await playwright.request.newContext();
		await authRequest(request);
		const created = await request.post(`${API_URL}/users/me/api-keys`, {
			data: { name: `${PREFIX}KEY_${newRunId()}` },
		});
		expect(created.ok(), await created.text()).toBeTruthy();
		key = (await created.json()).data;
		await request.dispose();
	});

	test.beforeEach(async () => {
		cli = new PacaCli({ PACA_API_URL: BASE_URL, PACA_API_KEY: key.key });
		const run = newRunId();
		prefix = `W${run.slice(-4)}`;
		const project = await cli.json<{ id: string }>(
			"project",
			"create",
			"--name",
			`${PREFIX}${run}`,
			"--prefix",
			prefix,
		);
		projectId = project.id;
		// Every later command works in this project.
		await cli.ok("config", "set", "project", prefix);
	});

	test.afterEach(async () => {
		await cli.dispose();
	});

	test.afterAll(async ({ request }) => {
		await authRequest(request);
		await request.delete(`${API_URL}/users/me/api-keys/${key.id}`);
		await cleanupProjectsByPrefix(request, PREFIX);
	});

	const titles = async (...args: string[]) =>
		(await cli.json<Page<Task>>("task", "list", ...args)).items
			.map((task) => task.title)
			.sort();

	test("a project is planned by name, filtered, and shown in the web app", async ({
		page,
	}) => {
		await cli.ok("sprint", "create", "--name", "Sprint one");
		const alpha = await cli.json<Task>(
			"task",
			"create",
			"--title",
			"Alpha from the terminal",
			"--status",
			"Todo",
			"--type",
			"Bug",
			"--sprint",
			"Sprint one",
			"--assignee",
			USERNAME,
			"--importance",
			"5",
			"--tags",
			"cli",
		);
		await cli.ok("task", "create", "--title", "Beta", "--status", "Done");
		const both = ["Alpha from the terminal", "Beta"];
		const onlyAlpha = ["Alpha from the terminal"];

		expect(await titles()).toEqual(both);
		for (const filter of [
			["--status", "Todo"],
			["--type", "Bug"],
			["--sprint", "Sprint one"],
			["--assignee", USERNAME],
			["--tags", "cli"],
			["--search", "Alpha"],
			["--importance", '[{"min":5,"max":5}]'],
		]) {
			expect(await titles(...filter), filter.join(" ")).toEqual(onlyAlpha);
		}
		expect(await titles("--status", "Todo,Done")).toEqual(both);
		expect(await cli.json("task", "count", "--status", "Done")).toEqual({
			total_count: 1,
		});

		// A page says how to read on, and --all reads the rest itself.
		const first = await cli.run(["task", "list", "--limit", "1"]);
		expect(first.stderr).toContain("More: --cursor ");
		expect(await titles("--limit", "1", "--all")).toEqual(both);

		// A task is shown, and changed, by its number and by names.
		const shown = (await cli.ok("task", "view", `${prefix}-1`)).stdout;
		for (const name of ["Alpha from the terminal", "Todo", "Sprint one"]) {
			expect(shown).toContain(name);
		}
		await cli.ok("task", "update", `${prefix}-1`, "--status", "In Progress");
		expect(await titles("--status", "In Progress")).toEqual(onlyAlpha);
		await cli.ok(
			"task",
			"comment",
			"add",
			`${prefix}-1`,
			"--body",
			"Checked from **the terminal**.",
		);

		await signIn(page);
		await page.goto(`${BASE_URL}/projects/${projectId}/tasks/${alpha.id}`);
		// The mobile layout hides the breadcrumb that repeats the title.
		for (const text of ["Alpha from the terminal", "In Progress"]) {
			await expect(
				page.getByText(text).filter({ visible: true }).first(),
			).toBeVisible();
		}
		await expect(page.getByText("the terminal", { exact: true })).toBeVisible();
	});

	test("a document is written, edited and mirrored as Markdown", async ({
		page,
	}) => {
		const doc = "Guides/Deploying";
		const file = path.join(cli.home, "deploying.md");
		fs.writeFileSync(
			file,
			"# Deploying\n\nRun **make** first.\n\n- build\n- release\n",
		);
		const written = await cli.ok("doc", "write", doc, "--file", file);
		expect(written.stdout).toContain(`Created ${doc}`);
		const again = await cli.ok("doc", "write", doc, "--file", file);
		expect(again.stdout).toContain(`Unchanged ${doc}`);

		const read = async () => (await cli.ok("doc", "read", doc)).stdout;
		expect(await read()).toContain("# Deploying");
		expect(await read()).toContain("Run **make** first.");

		// Writing over a version that is no longer there is a conflict.
		fs.writeFileSync(file, "# Deploying\n\nSomething else.\n");
		const stale = await cli.run([
			"doc",
			"write",
			doc,
			"--file",
			file,
			"--if-match",
			"0".repeat(64),
		]);
		expect(stale.code, stale.stderr).toBe(2);

		// edit, grep, pull and push run the MCP server on this computer.
		await cli.ok("doc", "edit", doc, "--old", "release", "--new", "ship");
		expect(await read()).toContain("ship");
		expect((await cli.ok("doc", "grep", "ship")).stdout).toContain("ship");

		await cli.ok("doc", "pull", "--dir", "mirror");
		const mirrored = fs
			.readdirSync(path.join(cli.home, "mirror"), { recursive: true })
			.map(String)
			.find((name) => name.endsWith("Deploying.md"));
		expect(mirrored, "the pulled file").toBeTruthy();
		const copy = path.join("mirror", mirrored ?? "");
		const full = path.join(cli.home, copy);
		fs.writeFileSync(
			full,
			fs.readFileSync(full, "utf8").replace("build", "compile"),
		);
		await cli.ok("doc", "push", copy);
		expect(await read()).toContain("compile");

		const stored = await cli.json<{ id: string }>("doc", "read", doc);
		await signIn(page);
		await page.goto(`${BASE_URL}/projects/${projectId}/docs/${stored.id}`);
		await expect(page.getByText("compile", { exact: true })).toBeVisible();
		await expect(page.getByText("ship", { exact: true })).toBeVisible();
	});

	test("a file goes up and comes down unchanged, without overwriting", async () => {
		const bytes = Buffer.from(Array.from({ length: 4096 }, (_, i) => i % 256));
		const original = path.join(cli.home, "data.bin");
		fs.writeFileSync(original, bytes);
		await cli.ok("file", "upload", "data.bin");
		const listed = await cli.json<Page<{ id: string; name: string }>>(
			"file",
			"list",
		);
		const file = listed.items.find((item) => item.name === "data.bin");
		expect(file, "the uploaded file").toBeTruthy();
		const id = file?.id ?? "";

		await cli.ok("file", "download", id, "--output", "copy.bin");
		expect(
			fs.readFileSync(path.join(cli.home, "copy.bin")).equals(bytes),
		).toBeTruthy();

		// data.bin is already here: it is only replaced when asked to.
		fs.writeFileSync(original, "mine");
		const kept = await cli.run(["file", "download", id]);
		expect(kept.code).not.toBe(0);
		expect(kept.stderr).toContain("exists");
		expect(fs.readFileSync(original, "utf8")).toBe("mine");
	});

	test("failures have their own exit codes, and `api` reaches any endpoint", async () => {
		const missing = await cli.run(["task", "view", `${prefix}-999`]);
		expect(missing.code, missing.stderr).toBe(1);
		const nowhere = await cli.run(["project", "list"], {
			env: { PACA_API_URL: "http://127.0.0.1:1" },
		});
		expect(nowhere.code, nowhere.stderr).toBe(3);
		const stranger = await cli.run(["project", "list"], {
			env: { PACA_API_KEY: "paca_not_a_key" },
		});
		expect(stranger.code, stranger.stderr).toBe(4);

		const task = await cli.json<Task>(
			"api",
			"POST",
			"/projects/{project}/tasks",
			"-f",
			"title=Made with api",
		);
		expect(task.title).toBe("Made with api");
		expect(await titles()).toEqual(["Made with api"]);
	});
});
