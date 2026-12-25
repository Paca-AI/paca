import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { PacaAPIError } from "../../api/doc-client.js";
import { saveConfig } from "../../cli/config.js";
import { runCli } from "../../cli/index.js";
import { UnreachableError } from "../../cli/state.js";
import { PROJECT, startPaca } from "./fake-paca.js";
import { ok, startServer } from "./fake-server.js";

function io() {
	const out: string[] = [];
	const err: string[] = [];
	return {
		out,
		err,
		io: { out: (l: string) => out.push(l), err: (l: string) => err.push(l) },
	};
}

const id = (n: number) => `00000000-0000-4000-8000-00000000000${n}`;
const ID = { env: id(1), saved: id(2), flag: id(3) };
const ENV = {
	PACA_API_KEY: "k",
	PACA_API_URL: "http://paca.test",
	PACA_PROJECT_ID: ID.env,
};

describe("runCli", () => {
	it("--help lists both commands", async () => {
		const o = io();
		expect(await runCli(["pull", "--help"], {}, o.io)).toBe(0);
		const text = o.out.join("\n");
		expect(text).toContain(
			"pull [--project <project>] [--dir .paca/docs] [--force]",
		);
		expect(text).toContain("push <file>");
		expect(text).toContain("Exit codes");
	});

	it("needs an API key and a project", async () => {
		let o = io();
		const env = { PACA_PROJECT_ID: ID.env, XDG_CONFIG_HOME: "/nonexistent" };
		expect(await runCli(["pull"], env, o.io)).toBe(4);
		expect(o.err.join("\n")).toContain("PACA_API_KEY");
		o = io();
		expect(await runCli(["pull"], { PACA_API_KEY: "k" }, o.io)).toBe(1);
		expect(o.err.join("\n")).toContain("--project");
	});

	it("uses the saved sign-in only without a key in the environment", async () => {
		const XDG_CONFIG_HOME = fs.mkdtempSync(path.join(os.tmpdir(), "paca-"));
		await saveConfig(
			{ XDG_CONFIG_HOME },
			{
				version: 1,
				current: "https://saved.test",
				hosts: { "https://saved.test": { api_key: "s", project: ID.saved } },
			},
		);
		const push = vi.fn().mockResolvedValue(0);
		const run = (env: NodeJS.ProcessEnv) =>
			runCli(["push", "a.md"], { XDG_CONFIG_HOME, ...env }, io().io, { push });
		try {
			expect(await run({})).toBe(0);
			expect(await run(ENV)).toBe(0);
			expect(await run({ PACA_API_URL: "https://other.test" })).toBe(4);
		} finally {
			fs.rmSync(XDG_CONFIG_HOME, { recursive: true });
		}
		expect(push.mock.calls.map(([opts]) => opts)).toMatchObject([
			{ server: "https://saved.test", projectId: ID.saved },
			{ server: "http://paca.test", projectId: ID.env },
		]);
	});

	it("passes pull options and the configured client", async () => {
		const pull = vi.fn().mockResolvedValue(0);
		const o = io();
		const code = await runCli(
			["pull", "--project", ID.flag, "--dir", "mirror", "--force"],
			ENV,
			o.io,
			{ pull },
		);
		expect(code).toBe(0);
		const [opts, client] = pull.mock.calls[0];
		expect(opts).toEqual({ projectId: ID.flag, dir: "mirror", force: true });
		expect(typeof client.getChanges).toBe("function");
	});

	it("--images asks pull to download images, --prune-images asks push to delete stale ones", async () => {
		const pull = vi.fn().mockResolvedValue(0);
		const push = vi.fn().mockResolvedValue(0);
		const o = io();
		await runCli(["pull", "--project", ID.flag, "--images"], ENV, o.io, {
			pull,
		});
		await runCli(
			["push", "plan.md", "--project", ID.flag, "--prune-images"],
			ENV,
			o.io,
			{ push },
		);
		expect(pull.mock.calls[0][0]).toMatchObject({ images: true });
		expect(push.mock.calls[0][0]).toMatchObject({ pruneImages: true });
		// Not passed, neither is set: the defaults stay what they were.
		await runCli(["push", "plan.md", "--project", ID.flag], ENV, o.io, {
			push,
		});
		expect(push.mock.calls[1][0].pruneImages).toBeUndefined();
	});

	it("pull defaults to PACA_PROJECT_ID and .paca/docs", async () => {
		const pull = vi.fn().mockResolvedValue(2);
		expect(await runCli(["pull"], ENV, io().io, { pull })).toBe(2);
		expect(pull.mock.calls[0][0]).toEqual({
			projectId: ID.env,
			dir: ".paca/docs",
			force: false,
		});
	});

	it("passes push options and the client label", async () => {
		const push = vi.fn().mockResolvedValue(0);
		await runCli(
			[
				"push",
				"docs/plan.md",
				"--path",
				"Plans/X",
				"--note",
				"why",
				"--task",
				"PACA-88",
				"--lock",
				"--force",
				"--dry-run",
			],
			{ ...ENV, PACA_CLIENT: "claude-code/s1" },
			io().io,
			{ push },
		);
		expect(push.mock.calls[0][0]).toEqual({
			projectId: ID.env,
			file: "docs/plan.md",
			path: "Plans/X",
			note: "why",
			task: "PACA-88",
			lock: true,
			force: true,
			dryRun: true,
			client: "claude-code/s1",
			server: "http://paca.test",
		});
	});

	it("push labels the client paca-cli by default and needs a file", async () => {
		const push = vi.fn().mockResolvedValue(0);
		await runCli(["push", "a.md"], ENV, io().io, { push });
		expect(push.mock.calls[0][0].client).toBe("paca-cli");
		const o = io();
		expect(await runCli(["push"], ENV, o.io, { push })).toBe(1);
		expect(o.err.join("\n")).toContain("push needs a file");
	});

	it("rejects an unknown option", async () => {
		const o = io();
		expect(await runCli(["pull", "--nope"], ENV, o.io)).toBe(1);
		expect(o.err.join("\n")).toContain("--nope");
	});

	it("maps an unreachable server to exit 3, an API error to 1 and a refused key to 4", async () => {
		let o = io();
		const unreachable = vi
			.fn()
			.mockRejectedValue(new UnreachableError(new Error("ECONNREFUSED")));
		expect(await runCli(["pull"], ENV, o.io, { pull: unreachable })).toBe(3);
		expect(o.err.join("\n")).toContain("cannot reach the Paca server");
		o = io();
		const apiErr = vi
			.fn()
			.mockRejectedValue(
				new PacaAPIError("Permission denied", 403, "FORBIDDEN"),
			);
		expect(await runCli(["pull"], ENV, o.io, { pull: apiErr })).toBe(1);
		expect(o.err.join("\n")).toContain("Permission denied");
		const refused = vi.fn().mockRejectedValue(new PacaAPIError("no", 401));
		o = io();
		expect(await runCli(["pull"], ENV, o.io, { pull: refused })).toBe(4);
		expect(o.err.join("\n")).toContain("paca auth login");
	});

	it("prints an error without its control characters", async () => {
		const o = io();
		const pull = vi.fn().mockRejectedValue(new Error("a\u001b[2Jb\u202e"));
		await runCli(["pull"], ENV, o.io, { pull });
		expect(o.err).toEqual(["ab"]);
	});

	it("finds a project by its prefix or name, and an ID without a request", async () => {
		const paca = await startPaca();
		const pull = vi.fn().mockResolvedValue(0);
		const run = async (project: string, ...flags: string[]) => {
			const env = {
				...ENV,
				PACA_API_URL: paca.url,
				PACA_PROJECT_ID: project,
			};
			const o = io();
			const code = await runCli(["pull", ...flags], env, o.io, { pull });
			return { code, err: o.err.join("\n") };
		};
		try {
			await run(PROJECT.id);
			expect(paca.requests).toHaveLength(0);
			await run("web");
			await run("nope", "--project", "Web shop");
			expect(pull.mock.calls.map(([opts]) => opts.projectId)).toEqual(
				Array(3).fill(PROJECT.id),
			);
			expect((await run("nope")).err).toContain('There is no project "nope"');
			// An empty flag does not fall back to the environment.
			expect((await run("web", "--project", "")).code).toBe(1);
			expect(pull).toHaveBeenCalledTimes(3);
		} finally {
			paca.close();
		}
	});

	it("ignores slashes at the end of the address, but keeps its path", async () => {
		const push = vi.fn().mockResolvedValue(0);
		for (const PACA_API_URL of ["http://paca.test//", "http://a.test/paca/"])
			await runCli(["push", "a.md"], { ...ENV, PACA_API_URL }, io().io, {
				push,
			});
		expect(push.mock.calls.map(([opts]) => opts.server)).toEqual([
			"http://paca.test",
			"http://a.test/paca",
		]);
	});

	it("does not follow a redirect with the key", async () => {
		const target = await startServer(() => ok([]));
		const server = await startServer(({ path }) => ({
			status: 307,
			headers: { Location: `${target.url}${path}` },
		}));
		const o = io();
		const dir = fs.mkdtempSync(path.join(os.tmpdir(), "paca-"));
		try {
			const env = { ...ENV, PACA_API_URL: server.url };
			expect(await runCli(["pull", "--dir", dir], env, o.io)).toBe(1);
			expect(o.err.join("\n")).toContain(`redirects to ${target.url}`);
			expect(server.requests).toHaveLength(1);
			expect(target.requests).toHaveLength(0);
		} finally {
			fs.rmSync(dir, { recursive: true });
			server.close();
			target.close();
		}
	});
});

describe("index.ts dispatch", () => {
	const argv = process.argv;
	const { isTTY } = process.stdin;
	beforeEach(() => {
		vi.resetModules();
		process.stdin.isTTY = false;
	});
	afterEach(() => {
		process.argv = argv;
		process.stdin.isTTY = isTTY;
		process.exitCode = undefined;
		vi.doUnmock("../../cli/index.js");
		vi.doUnmock("../../server.js");
		vi.doUnmock("@modelcontextprotocol/sdk/server/stdio.js");
		vi.restoreAllMocks();
	});

	it("runs the command and sets its exit code instead of starting the server", async () => {
		const runCliMock = vi.fn().mockResolvedValue(2);
		const createServer = vi.fn();
		vi.doMock("../../cli/index.js", () => ({ runCli: runCliMock }));
		vi.doMock("../../server.js", () => ({ createServer }));
		// process.exit would drop output still waiting on a pipe.
		const exit = vi.spyOn(process, "exit").mockImplementation((() => {
			throw new Error("process.exit called");
		}) as never);
		process.argv = ["node", "paca", "push", "a.md"];
		await import("../../index.js");
		await vi.waitFor(() => expect(process.exitCode).toBe(2));
		expect(exit).not.toHaveBeenCalled();
		expect(runCliMock.mock.calls[0][0]).toEqual(["push", "a.md"]);
		expect(createServer).not.toHaveBeenCalled();
	});
	it("with no arguments starts the MCP server", async () => {
		const connect = vi.fn().mockResolvedValue(undefined);
		const createServer = vi.fn().mockResolvedValue({ connect });
		vi.doMock("../../server.js", () => ({ createServer }));
		vi.doMock("@modelcontextprotocol/sdk/server/stdio.js", () => ({
			StdioServerTransport: class {},
		}));
		const exit = vi.spyOn(process, "exit").mockImplementation((() => {
			throw new Error("process.exit called");
		}) as never);
		const log = vi.spyOn(console, "log").mockImplementation(() => {});
		vi.stubEnv("PACA_API_KEY", "k");
		process.argv = ["node", "paca"];
		await import("../../index.js");
		await vi.waitFor(() => expect(connect).toHaveBeenCalledTimes(1));
		expect(createServer.mock.calls[0][0]).toMatchObject({ apiKey: "k" });
		expect(exit).not.toHaveBeenCalled();
		expect(log).not.toHaveBeenCalled();
		vi.unstubAllEnvs();
	});
});
