// spec: features/cli/git.feature
//
// The `git`, `repo`, `pr`, `issue`, `task git` and `agent git` commands. No Git
// host is reached: a stand-in provider plugin
// (services/api/test/e2e/testdata/gitstandin) is built and put into the stack's
// API container, and it answers from memory what it has been told. The specs
// need `docker` and `go`, and skip themselves on a stack they cannot reach into.

import { execFileSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { expect } from "@playwright/test";
import { cleanupProjects, newProject, test } from "../helpers/cli-test";
import { BASE_URL, newRunId } from "../helpers/e2e-api";
import { compose, stackReachable } from "../helpers/git-stack";
import { PacaCli } from "../helpers/paca-cli";

const PROVIDER = "com.paca.e2e-git";
const PLUGIN_DIR = `/plugins/${PROVIDER}`;
const API_DIR = path.resolve(__dirname, "../../../../services/api");

/** Builds the stand-in and puts it where the API loads plugins from. */
function placeProvider(): void {
	const dir = fs.mkdtempSync(path.join(os.tmpdir(), "paca-e2e-git-"));
	const wasm = path.join(dir, "backend.wasm");
	execFileSync(
		"go",
		[
			"build",
			"-buildmode=c-shared",
			"-o",
			wasm,
			"./test/e2e/testdata/gitstandin",
		],
		{
			cwd: API_DIR,
			env: { ...process.env, GOOS: "wasip1", GOARCH: "wasm" },
			stdio: "inherit",
		},
	);
	compose(["exec", "-T", "api", "mkdir", "-p", PLUGIN_DIR]);
	compose(["cp", wasm, `api:${PLUGIN_DIR}/backend.wasm`]);
	fs.rmSync(dir, { recursive: true, force: true });
}

const pluginId = async (cli: PacaCli) =>
	(await cli.items<{ id: string; name: string }>("plugin", "list")).find(
		(plugin) => plugin.name === PROVIDER,
	)?.id;

test.describe("Git from the terminal", () => {
	let admin: PacaCli;

	test.beforeAll(async ({ apiKey }) => {
		test.skip(!stackReachable(), "needs the compose stack's containers");
		test.setTimeout(180_000);
		placeProvider();
		admin = new PacaCli({ PACA_API_URL: BASE_URL, PACA_API_KEY: apiKey });
		const left = await pluginId(admin);
		if (left) await admin.ok("admin", "plugin", "delete", left, "--yes");
		const manifest = path.join(admin.home, "plugin.json");
		fs.writeFileSync(
			manifest,
			JSON.stringify({
				id: PROVIDER,
				displayName: "Stand-in Git",
				version: "1.0.0",
				capabilities: ["git-provider"],
				backend: {},
			}),
		);
		await admin.ok(
			"admin",
			"plugin",
			"install-manifest",
			"--name",
			PROVIDER,
			"--version",
			"1.0.0",
			"--manifest",
			`@${manifest}`,
			"--enabled",
		);
	});

	test.afterAll(async ({ request }) => {
		if (!admin) return;
		await cleanupProjects(request, "G");
		const id = await pluginId(admin);
		if (id) await admin.ok("admin", "plugin", "delete", id, "--yes");
		compose(["exec", "-T", "api", "rm", "-rf", PLUGIN_DIR]);
		await admin.dispose();
	});

	/** Connects the current project to the stand-in and returns the connection. */
	async function connect(cli: PacaCli, name: string): Promise<string> {
		const step = await cli.json<{ state: string }>(
			"git",
			"connection",
			"setup",
			"--provider",
			PROVIDER,
			"--return-url",
			`${BASE_URL}/done`,
		);
		const done = await cli.json<{ identity: { id: string } }>(
			"git",
			"connection",
			"complete",
			"--state",
			step.state,
			"--params",
			JSON.stringify({ name }),
		);
		return done.identity.id;
	}

	test("a repository is connected, and its pull requests and issues worked", async ({
		cli,
	}) => {
		const project = await newProject(cli, "G");
		const repo = `acme/widgets-${newRunId()}`.toLowerCase();

		expect(await cli.table("git", "provider", "list")).toContainEqual({
			NAME: "Stand-in Git",
			ID: PROVIDER,
		});
		const connection = await connect(cli, "From the terminal");
		expect(await cli.table("git", "connection", "list")).toContainEqual(
			expect.objectContaining({ NAME: "From the terminal", ID: connection }),
		);
		expect(
			await cli.table(
				"git",
				"connection",
				"repos",
				connection,
				"--search",
				"gadgets",
			),
		).toEqual([
			{ REPOSITORY: "stand-in/gadgets", BRANCH: "main", PRIVATE: "true" },
		]);

		const grant = await cli.json<{ state: string; url: string }>(
			"git",
			"access",
			"begin",
			"--provider",
			PROVIDER,
			"--owner",
			"acme",
			// The workspace may have connections of its own.
			"--identity",
			connection,
		);
		expect(grant.url).toContain("owner=acme");
		expect(
			await cli.json(
				"git",
				"access",
				"complete",
				"--state",
				grant.state,
				"--params",
				'{"owner":"acme"}',
			),
		).toMatchObject({ owner: "acme" });

		// The repository, named by its path from here on.
		await cli.ok(
			"repo",
			"link",
			"--provider",
			PROVIDER,
			"--path",
			repo,
			"--description",
			"Ours",
		);
		expect(await cli.table("repo", "list")).toEqual([
			expect.objectContaining({ REPOSITORY: repo, PROVIDER }),
		]);
		expect(
			await cli.json("repo", "edit", repo, "--description", "Changed"),
		).toMatchObject({ description: "Changed" });
		await cli.ok("repo", "webhook", repo);
		expect(
			await cli.json("repo", "reconnect", repo, "--identity", connection),
		).toMatchObject({ identity_id: connection });
		for (const access of ["read", "write"]) {
			expect(await cli.json("repo", "credential", access, repo)).toMatchObject({
				secret: `secret-to-${access}`,
			});
		}
		expect(
			(
				await cli.ok(
					"repo",
					"file",
					repo,
					"--path",
					"README.md",
					"--ref",
					"main",
				)
			).stdout,
		).toBe("contents of README.md at main");
		expect(await cli.table("repo", "search", repo, "--q", "needle")).toEqual([
			{ PATH: "src/main.go", LINE: "1", TEXT: "needle" },
		]);

		// Git clones a local copy in place of the host that is not there, and
		// asks paca for the password to that host.
		const origin = path.join(cli.home, "origin");
		execFileSync("git", ["init", "--quiet", "--bare", origin]);
		const env = {
			GIT_CONFIG_COUNT: "1",
			GIT_CONFIG_KEY_0: `url.${origin}.insteadOf`,
			GIT_CONFIG_VALUE_0: `https://git.example.test/${repo}.git`,
			GIT_TERMINAL_PROMPT: "0",
		};
		const cloned = await cli.run(["repo", "clone", repo, "copy"], { env });
		expect(cloned.code, cloned.stderr).toBe(0);
		const filled = execFileSync("git", ["credential", "fill"], {
			cwd: path.join(cli.home, "copy"),
			env: {
				...process.env,
				PACA_API_KEY: cli.env.PACA_API_KEY,
				PACA_CONFIG_DIR: path.join(cli.home, "config"),
				GIT_TERMINAL_PROMPT: "0",
			},
			input: "protocol=https\nhost=git.example.test\n\n",
			encoding: "utf8",
		});
		expect(filled).toContain("password=secret-to-");

		// Issues and comments.
		expect(await cli.table("issue", "list", repo)).toEqual([
			{ NUMBER: "1", TITLE: "Stand-in issue 1", STATE: "open" },
		]);
		expect(await cli.table("issue", "list", repo, "--state", "closed")).toEqual(
			[expect.objectContaining({ NUMBER: "2", STATE: "closed" })],
		);
		await cli.ok("repo", "comment", repo, "issue", "1", "--body", "Looking");
		expect(await cli.table("repo", "comments", repo, "issue", "1")).toEqual([
			expect.objectContaining({ BODY: expect.stringContaining("Looking") }),
		]);
		await cli.ok("repo", "label", repo, "issue", "1", "--label", "bug,ui");
		await cli.ok("repo", "assign", repo, "issue", "1", "--login", "dave");
		expect(await cli.json("issue", "view", repo, "1")).toMatchObject({
			labels: ["bug", "ui"],
			assignees: ["dave"],
		});

		// A pull request, from opening to merging.
		const opened = await cli.json<{ number: string }>(
			"pr",
			"open",
			repo,
			"--title",
			"From the CLI",
			"--head",
			"feat",
			"--base",
			"main",
			"--body",
			"Please look",
			"--draft",
			"--label",
			"cli",
			"--reviewer",
			"bob",
		);
		const number = opened.number;
		const pr = async () =>
			(
				await cli.json<{ change_request: Record<string, unknown> }>(
					"pr",
					"view",
					repo,
					number,
				)
			).change_request;
		expect(await pr()).toMatchObject({
			title: "From the CLI",
			draft: true,
			head: { ref: "feat" },
			labels: ["cli"],
			reviewers: ["bob"],
		});
		await cli.ok(
			"pr",
			"edit",
			repo,
			number,
			"--title",
			"Renamed",
			"--body",
			"Look again",
			"--draft",
			"false",
		);
		await cli.ok("pr", "request-review", repo, number, "--login", "carol");
		const edited = await pr();
		expect(edited).toMatchObject({ title: "Renamed", reviewers: ["carol"] });
		expect(edited.body).toContain("Look again");
		expect(edited.draft).toBeFalsy();

		expect(await cli.table("pr", "files", repo, number)).toEqual([
			{ PATH: "src/main.go", STATUS: "modified", ADDED: "2", REMOVED: "1" },
		]);
		expect(
			(await cli.ok("pr", "diff", repo, number, "--path", "x.go")).stdout,
		).toMatch(/^diff --git a\/x\.go /);

		const thread = async () =>
			(await cli.table("pr", "threads", repo, number))[0];
		expect(await thread()).toMatchObject({
			PATH: "src/main.go",
			RESOLVED: "false",
		});
		await cli.ok("pr", "reply", repo, number, "thread-1", "--body", "Because");
		await cli.ok("pr", "resolve", repo, number, "thread-1", "--resolved");
		expect(await thread()).toMatchObject({ RESOLVED: "true" });

		await cli.ok(
			"pr",
			"review",
			repo,
			number,
			"--verdict",
			"comment",
			"--summary",
			"Looks fine",
		);
		await cli.ok("pr", "approve", repo, number);
		expect(await cli.table("pr", "reviews", repo, number)).toEqual([
			expect.objectContaining({
				STATE: "comment",
				// Followed by who posted it, which core adds.
				BODY: expect.stringContaining("Looks fine"),
			}),
			expect.objectContaining({ STATE: "approve" }),
		]);

		const checks = (...args: string[]) =>
			cli.table("pr", "checks", repo, ...args);
		expect(await checks("--change-request", number)).toEqual([
			{ NAME: "build", STATE: "failure", REQUIRED: "true", ID: "check-1" },
		]);
		expect((await cli.ok("pr", "check-logs", repo, "check-1")).stdout).toBe(
			"the log of check-1",
		);
		await cli.ok("pr", "rerun", repo, "--ref", "abc1234");
		expect(await checks("--ref", "abc1234")).toEqual([
			expect.objectContaining({ STATE: "pending" }),
		]);

		// A task's branches and pull requests.
		await cli.ok("task", "create", "--title", "With code");
		const task = `${project.prefix}-1`;
		const linked = () =>
			cli.json<{
				branches: { branch: string }[];
				change_requests: { number: string | number }[];
			}>("task", "git", "view", task);
		const named = ["--repository", repo];
		await cli.ok(
			"task",
			"git",
			"create-branch",
			task,
			...named,
			"--branch",
			"feat/x",
			"--from",
			"main",
		);
		await cli.ok(
			"task",
			"git",
			"link-branch",
			task,
			...named,
			"--branch",
			"main",
		);
		await cli.ok("task", "git", "link-pr", task, ...named, "--number", number);
		let git = await linked();
		expect(git.branches.map((b) => b.branch).sort()).toEqual([
			"feat/x",
			"main",
		]);
		expect(git.change_requests.map((c) => String(c.number))).toEqual([number]);
		await cli.ok(
			"task",
			"git",
			"unlink-branch",
			task,
			...named,
			"--branch",
			"main",
			"--yes",
		);
		await cli.ok("task", "git", "unlink-pr", task, number, ...named, "--yes");
		git = await linked();
		expect(git.branches.map((b) => b.branch)).toEqual(["feat/x"]);
		expect(git.change_requests).toEqual([]);

		await cli.ok(
			"pr",
			"merge",
			repo,
			number,
			"--head-sha",
			"abc1234",
			"--method",
			"squash",
		);
		expect(await pr()).toMatchObject({ state: "merged" });

		await cli.ok(
			"git",
			"settings",
			"set",
			"--paused",
			"--min-actor-permission",
			"admin",
		);
		expect(await cli.json("git", "settings", "view")).toMatchObject({
			paused: true,
			min_actor_permission: "admin",
		});
		expect(await cli.items("git", "runs", "--limit", "5")).toEqual([]);

		await cli.ok("repo", "unlink", repo, "--yes");
		expect(await cli.items("repo", "list")).toEqual([]);
		await cli.ok("git", "connection", "delete", connection, "--yes");
		// The workspace's connections stay; the project's own is gone.
		expect(
			(await cli.items("git", "connection", "list")).map((c) => c.id),
		).not.toContain(connection);
	});

	test("an agent gets a Git identity of its own", async ({ cli }) => {
		await newProject(cli, "G");
		const handle = `e2ecli-git-${newRunId()}`.toLowerCase();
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
		const step = await cli.json<{ state: string }>(
			"agent",
			"git",
			"identity",
			"setup",
			handle,
			"--provider",
			PROVIDER,
		);
		// An agent's identity is nobody's project's: it is finished where the
		// workspace's are.
		await cli.ok("admin", "git", "identity", "complete", "--state", step.state);
		expect(
			(await cli.ok("agent", "git", "identity", "view", handle)).stdout,
		).toContain("stand-in-bot");

		const grant = await cli.json<{ state: string }>(
			"agent",
			"git",
			"identity",
			"access",
			handle,
			"--provider",
			PROVIDER,
			"--owner",
			"acme",
		);
		await cli.ok(
			"git",
			"access",
			"complete",
			"--state",
			grant.state,
			"--params",
			'{"owner":"acme"}',
		);

		const mention = async () =>
			(
				await cli.items<{ kind: string; enabled: boolean }>(
					"agent",
					"git",
					"triggers",
					handle,
				)
			).find((trigger) => trigger.kind === "mention")?.enabled;
		for (const enabled of ["false", "true"]) {
			await cli.ok(
				"agent",
				"git",
				"trigger",
				"set",
				handle,
				"mention",
				"--enabled",
				enabled,
			);
			expect(await mention()).toBe(enabled === "true");
		}

		await cli.ok(
			"agent",
			"git",
			"identity",
			"delete",
			handle,
			"--provider",
			PROVIDER,
			"--yes",
		);
		expect(
			(await cli.ok("agent", "git", "identity", "view", handle)).stdout,
		).not.toContain("stand-in-bot");
	});

	test("an administrator connects Git for the whole workspace", async ({
		cli,
	}) => {
		expect(await cli.table("admin", "git", "provider", "list")).toContainEqual({
			NAME: "Stand-in Git",
			ID: PROVIDER,
		});
		const name = `Workspace bot ${newRunId()}`;
		const step = await cli.json<{ state: string }>(
			"admin",
			"git",
			"identity",
			"setup",
			"--provider",
			PROVIDER,
		);
		const done = await cli.json<{ identity: { id: string } }>(
			"admin",
			"git",
			"identity",
			"complete",
			"--state",
			step.state,
			"--params",
			JSON.stringify({ name }),
		);
		const listed = () => cli.table("admin", "git", "identity", "list");
		expect(await listed()).toContainEqual(
			expect.objectContaining({ NAME: name, ID: done.identity.id }),
		);
		await cli.ok(
			"admin",
			"git",
			"identity",
			"delete",
			done.identity.id,
			"--yes",
		);
		expect(
			(await cli.ok("admin", "git", "identity", "list")).stdout,
		).not.toContain(done.identity.id);
	});
});
