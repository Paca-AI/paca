// spec: features/cli/cli.feature
// seed: tests/seed.spec.ts
//
// Runs the built `paca` binary (apps/mcp/build: run `bun install` and `bun run
// build` in apps/mcp first) as a shell would, with pipes instead of a terminal.
// Every test has its own configuration folder, so the sign-in of whoever runs
// the tests is neither read nor changed.

import { spawn } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { type APIRequestContext, expect, test } from "@playwright/test";
import {
	API_URL,
	addProjectMember,
	authRequest,
	BASE_URL,
	cleanupProjectsByPrefix,
	cleanupUsersByPrefix,
	createUserWithPassword,
	newRunId,
	projectRoleIdByName,
	RESTRICTED_PASSWORD,
	signIn,
} from "../helpers/e2e-api";
import { loginContext } from "../helpers/profile-users";

const PREFIX = "E2E_CLI_";
const RUN_ID = newRunId();
const EDITOR = `${PREFIX}EDITOR_${RUN_ID}`;
const VIEWER = `${PREFIX}VIEWER_${RUN_ID}`;
const OUTSIDER = `${PREFIX}OUTSIDER_${RUN_ID}`;
const PROJECT = `${PREFIX}PROJECT_${RUN_ID}`;
const TASK_PREFIX = `CLI${RUN_ID}`;
const ORIGIN = new URL(BASE_URL).origin;
const PACA = path.resolve(__dirname, "../../../mcp/build/index.js");

interface Result {
	code: number | null;
	stdout: string;
	stderr: string;
}

/** Runs `paca` with nothing of Paca's in the environment but `env`. */
function run(
	args: string[],
	env: Record<string, string>,
	input = "",
): Promise<Result> {
	const inherited = Object.entries(process.env).filter(
		([name]) => !name.startsWith("PACA_"),
	);
	const child = spawn("node", [PACA, ...args], {
		env: { ...Object.fromEntries(inherited), ...env },
	});
	const result: Result = { code: null, stdout: "", stderr: "" };
	child.stdout.on("data", (chunk) => {
		result.stdout += chunk;
	});
	child.stderr.on("data", (chunk) => {
		result.stderr += chunk;
	});
	// A command that fails early closes stdin before it is read.
	child.stdin.on("error", () => {});
	child.stdin.end(input);
	return new Promise((resolve, reject) => {
		child.on("error", reject);
		child.on("close", (code) => resolve({ ...result, code }));
	});
}

async function mintKey(
	api: APIRequestContext,
): Promise<{ id: string; key: string }> {
	const response = await api.post(`${API_URL}/users/me/api-keys`, {
		data: { name: `${PREFIX}${RUN_ID}` },
	});
	expect(response.ok(), await response.text()).toBeTruthy();
	return (await response.json()).data;
}

test.describe("Paca command line", () => {
	test.use({ storageState: { cookies: [], origins: [] } });

	let home: string;
	let projectId: string;

	const configFile = () => path.join(home, "paca", "config.json");
	const paca = (args: string[], input?: string) =>
		run(args, { XDG_CONFIG_HOME: home, APPDATA: home }, input);
	/** `paca` for a command that must succeed; returns its stdout. */
	const ok = async (...args: string[]) => {
		const { code, stdout, stderr } = await paca(args);
		expect(code, `paca ${args.join(" ")}\n${stderr}`).toBe(0);
		return stdout;
	};
	const login = async (key: string) => {
		const result = await paca(
			["auth", "login", "--url", BASE_URL, "--with-token"],
			`${key}\n`,
		);
		expect(result.code, result.stderr).toBe(0);
		return result;
	};

	async function cleanup(request: APIRequestContext) {
		await cleanupProjectsByPrefix(request, PREFIX);
		await cleanupUsersByPrefix(request, PREFIX);
	}

	test.beforeAll(async ({ request, playwright }) => {
		if (!fs.existsSync(PACA))
			throw new Error(
				`${PACA} is missing: run "bun install --frozen-lockfile && bun run build" in apps/mcp first.`,
			);
		await cleanup(request);
		const created = await request.post(`${API_URL}/projects`, {
			data: { name: PROJECT, task_id_prefix: TASK_PREFIX },
		});
		expect(created.ok(), await created.text()).toBeTruthy();
		projectId = (await created.json()).data.id;

		const users = { [EDITOR]: "Editor", [VIEWER]: "Viewer", [OUTSIDER]: null };
		for (const [username, role] of Object.entries(users)) {
			const id = await createUserWithPassword(request, playwright, {
				username,
				fullName: username,
			});
			if (role)
				await addProjectMember(request, projectId, id, [
					await projectRoleIdByName(request, projectId, role),
				]);
		}
	});

	test.afterAll(async ({ request }) => {
		await cleanup(request);
	});

	test.beforeEach(() => {
		home = fs.mkdtempSync(path.join(os.tmpdir(), "paca-e2e-cli-"));
	});

	test.afterEach(() => {
		fs.rmSync(home, { recursive: true, force: true });
	});

	test("Sign in with a key made in the app", async ({ page }) => {
		await signIn(page, EDITOR, RESTRICTED_PASSWORD);
		await page.goto(`${BASE_URL}/account/api-keys`);
		await page.getByRole("button", { name: "New key" }).click();
		const form = page.getByRole("dialog", { name: "Create API key" });
		await form.getByRole("textbox", { name: "Name" }).fill("Laptop");
		await form.getByRole("button", { name: "Create key" }).click();
		const key = await page
			.getByRole("dialog", { name: "API key created" })
			.getByText(/^paca_[0-9a-f]{64}$/)
			.innerText();

		const signedIn = await login(key);
		expect(signedIn.stderr).toContain(`Signed in to ${ORIGIN} as ${EDITOR}`);
		const status = await ok("auth", "status");
		expect(status).toContain(`Server\t${ORIGIN}\n`);
		expect(status).toContain(EDITOR);
		expect(signedIn.stdout + signedIn.stderr + status).not.toContain(key);

		expect(fs.readFileSync(configFile(), "utf8")).toContain(key);
		if (process.platform !== "win32")
			expect(fs.statSync(configFile()).mode & 0o777).toBe(0o600);

		expect(await ok("project", "list")).toContain(
			`${TASK_PREFIX}\t${PROJECT}\t${projectId}\n`,
		);
	});

	test("Work on a task from the command line and see it in the web app", async ({
		page,
		playwright,
	}) => {
		// Starts a dozen processes, which takes a while on a busy machine.
		test.slow();
		const api = await loginContext(playwright, EDITOR);
		await login((await mintKey(api)).key);
		await api.dispose();
		await signIn(page, EDITOR, RESTRICTED_PASSWORD);
		await ok("project", "use", TASK_PREFIX);

		const created = await paca(
			"task create --title Login --body-file - --tag web --assignee @me".split(
				" ",
			),
			"The button does **nothing** on a phone.",
		);
		expect(created.code, created.stderr).toBe(0);
		const url = created.stdout.trim();
		expect(url).toMatch(
			new RegExp(`^${ORIGIN}/projects/${projectId}/tasks/[0-9a-f-]{36}$`),
		);
		const key = /^Created (\S+)\.$/m.exec(created.stderr)?.[1] ?? "";
		expect(key).toMatch(new RegExp(`^${TASK_PREFIX}-\\d+$`));

		await page.goto(url);
		await expect(page.getByTestId("task-title")).toContainText("Login");
		const done = page.getByRole("button", { name: "Done", exact: true });
		await expect(done).toHaveCount(0);
		// Only the formatted word is bold, so the Markdown was converted.
		await expect(
			page.locator("strong").filter({ hasText: /^nothing$/ }),
		).toBeVisible();

		expect(
			await ok("task", "list", "--assignee", "@me", "--tag", "web"),
		).toContain(`${key}\t`);
		const shown = JSON.parse(await ok("task", "view", key, "--json"));
		expect(shown).toMatchObject({
			key,
			url,
			title: "Login",
			tags: ["web"],
		});
		expect(shown.description_markdown).toContain("**nothing**");

		const title = "Login on phones";
		expect(
			await ok("task", "update", key, "--title", title, "--status", "done"),
		).toBe(`${url}\n`);
		await ok("task", "comment", key, "--body", "Deployed to staging");

		await page.reload();
		await expect(page.getByTestId("task-title")).toContainText(title);
		await expect(done.first()).toBeVisible();
		await expect(page.getByText("Deployed to staging")).toBeVisible();
		expect(await ok("task", "view", key, "--comments")).toContain(
			"Deployed to staging",
		);

		expect(await ok("task", "list")).not.toContain(`${key}\t`);
		expect(await ok("task", "list", "--state", "closed")).toContain(
			`${key}\tDone\t${title}\t`,
		);
	});

	test("No access is not the same as not signed in", async ({
		request,
		playwright,
	}) => {
		await authRequest(request);
		const response = await request.post(
			`${API_URL}/projects/${projectId}/tasks`,
			{ data: { title: "Not for everybody" } },
		);
		expect(response.ok(), await response.text()).toBeTruthy();
		const key = `${TASK_PREFIX}-${(await response.json()).data.task_number}`;
		const missing = `${TASK_PREFIX}-999999`;

		const outsider = await loginContext(playwright, OUTSIDER);
		await login((await mintKey(outsider)).key);
		await outsider.dispose();
		for (const ref of [key, missing]) {
			expect(await paca(["task", "view", ref])).toEqual({
				code: 1,
				stdout: "",
				stderr: `${ref} not found, or you have no access to it.\n`,
			});
		}

		const viewer = await loginContext(playwright, VIEWER);
		await login((await mintKey(viewer)).key);
		await viewer.dispose();
		const list = () => ok("task", "list", "-p", TASK_PREFIX, "--state", "all");
		const before = await list();
		expect(before).toContain("Not for everybody");
		const create = ["task", "create", "-p", TASK_PREFIX, "-t", "Not allowed"];
		const refused = await paca(create);
		expect(refused.code, refused.stderr).toBe(1);
		expect(refused.stdout).toBe("");
		expect(refused.stderr).not.toBe("");
		expect(await list()).toBe(before);
	});

	test("A key the server does not accept", async ({ playwright }) => {
		const madeUp = `paca_${"0".repeat(64)}`;
		const wrong = await paca(
			["auth", "login", "--url", BASE_URL, "--with-token"],
			madeUp,
		);
		expect(wrong.code, wrong.stderr).toBe(4);
		expect(wrong.stdout + wrong.stderr).not.toContain(madeUp);
		expect(fs.existsSync(configFile())).toBe(false);

		const api = await loginContext(playwright, EDITOR);
		const { id, key } = await mintKey(api);
		await login(key);
		await ok("project", "list");
		const revoked = await api.delete(`${API_URL}/users/me/api-keys/${id}`);
		expect(revoked.ok()).toBeTruthy();
		await api.dispose();

		const after = await paca(["project", "list"]);
		expect(after.code, after.stderr).toBe(4);
		expect(after.stdout).toBe("");
		expect(after.stderr).toContain("paca auth login");
	});

	test("Output and exit codes for scripts", async ({ playwright }) => {
		const unknown = await paca(["task", "list"]);
		expect(unknown.code, unknown.stderr).toBe(4);

		const api = await loginContext(playwright, EDITOR);
		const { key } = await mintKey(api);
		await api.dispose();
		await login(key);
		const tag = ["--tag", "script"];
		for (const title of ["First", "Second"])
			await ok("task", "create", "-p", TASK_PREFIX, "-t", title, ...tag);
		const list = ["task", "list", "-p", TASK_PREFIX, ...tag];

		const rows = (await ok(...list)).replace(/\n$/, "").split("\n");
		expect(rows).toHaveLength(2);
		for (const row of rows)
			expect(row).toMatch(
				new RegExp(`^${TASK_PREFIX}-\\d+\\t[^\\t]+\\t(First|Second)\\t\\t$`),
			);

		const tasks = JSON.parse(await ok(...list, "--json"));
		expect(tasks.map((task: { title: string }) => task.title).sort()).toEqual([
			"First",
			"Second",
		]);
		for (const task of tasks) {
			expect(task.key).toMatch(new RegExp(`^${TASK_PREFIX}-\\d+$`));
			expect(task.url).toBe(`${ORIGIN}/projects/${projectId}/tasks/${task.id}`);
			expect(task.status_name).toBeTruthy();
		}

		const cut = await paca([...list, "--limit", "1"]);
		expect(cut.code).toBe(0);
		expect(cut.stdout.trimEnd().split("\n")).toHaveLength(1);
		expect(cut.stderr).toContain("--all");

		const none = await paca([...list, "--search", "no such title"]);
		expect(none).toMatchObject({ code: 0, stdout: "" });

		const wrongStatus = await paca([...list, "--status", "Nowhere"]);
		expect(wrongStatus.code).toBe(1);
		expect(wrongStatus.stdout).toBe("");
		expect(wrongStatus.stderr).toContain('There is no status "Nowhere"');

		const unreachable = await run(["project", "list"], {
			XDG_CONFIG_HOME: home,
			PACA_API_URL: "http://paca.invalid",
			PACA_API_KEY: key,
		});
		expect(unreachable.code, unreachable.stderr).toBe(3);
	});
});
