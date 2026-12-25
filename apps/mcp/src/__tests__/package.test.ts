import { type ChildProcess, spawn, spawnSync } from "node:child_process";
import { once } from "node:events";
import fs from "node:fs";
import http from "node:http";
import type { AddressInfo } from "node:net";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { afterAll, beforeAll, describe, expect, it } from "vitest";

// Runs the package as npm would publish it: packed (which builds it), unpacked
// and started as its own process. Its dependencies are linked from here, so
// the test needs no network.
const root = fileURLToPath(new URL("../..", import.meta.url));
const modules = path.join(root, "node_modules");
let dir: string;
let bin: string;
/** The same package without the converter's and the MCP server's modules. */
let bareBin: string;
let api: http.Server;
let env: NodeJS.ProcessEnv;

/** Unpacks the tarball into its own folder and returns the `paca` file. */
function install(name: string, tarball: string): string {
	const target = path.join(dir, name);
	fs.mkdirSync(target);
	spawnSync("tar", ["-xzf", path.join(dir, tarball)], { cwd: target });
	const installed = path.join(target, "package");
	const { bin } = JSON.parse(
		fs.readFileSync(path.join(installed, "package.json"), "utf8"),
	);
	return path.join(installed, bin.paca);
}

beforeAll(async () => {
	dir = fs.mkdtempSync(path.join(os.tmpdir(), "paca-package-"));
	const packed = spawnSync(
		"npm",
		["pack", "--json", "--pack-destination", dir],
		{ cwd: root, encoding: "utf8" },
	);
	expect(packed.status, packed.stderr).toBe(0);
	const tarball = fs.readdirSync(dir).find((name) => name.endsWith(".tgz"));
	bin = install("full", String(tarball));
	fs.symlinkSync(modules, path.join(dir, "full", "node_modules"));
	bareBin = install("bare", String(tarball));
	fs.mkdirSync(path.join(dir, "bare", "node_modules"));
	fs.symlinkSync(
		path.join(modules, "zod"),
		path.join(dir, "bare", "node_modules", "zod"),
	);

	api = http.createServer((req, res) => {
		const data = req.url?.endsWith("/users/me")
			? { id: "u1", username: "sam", full_name: "Sam Lee" }
			: [];
		res.end(JSON.stringify({ success: true, data }));
	});
	await new Promise<void>((done) => api.listen(0, "127.0.0.1", done));
	env = {
		PATH: process.env.PATH,
		XDG_CONFIG_HOME: path.join(dir, "config"),
		PACA_API_KEY: "k",
		PACA_API_URL: `http://127.0.0.1:${(api.address() as AddressInfo).port}`,
	};
}, 120_000);
afterAll(() => {
	api?.close();
	fs.rmSync(dir, { recursive: true, force: true });
});

const paca = (...args: string[]) =>
	spawnSync(process.execPath, [bin, ...args], {
		encoding: "utf8",
		env,
		input: "",
		timeout: 20_000,
	});

/** Sends MCP `initialize` to a started server and returns its answer. */
function initialize(server: ChildProcess): Promise<any> {
	const request = {
		jsonrpc: "2.0",
		id: 1,
		method: "initialize",
		params: {
			protocolVersion: "2025-06-18",
			capabilities: {},
			clientInfo: { name: "test", version: "1" },
		},
	};
	server.stdin?.write(`${JSON.stringify(request)}\n`);
	return new Promise((resolve, reject) => {
		let out = "";
		server.stdout?.on("data", (chunk) => {
			out += chunk;
			if (out.includes("\n")) resolve(JSON.parse(out.split("\n")[0]));
		});
		server.on("exit", (code) => reject(new Error(`exited with ${code}`)));
	});
}

// Runs a program in a pseudo-terminal; Node cannot open one itself. The first
// argument is JSON: what to type after which text, as [["text", "keys"], ...].
const PTY = `
import json, os, pty, sys
answers = json.loads(sys.argv[1])
pid, fd = pty.fork()
if pid == 0:
    os.execvp(sys.argv[2], sys.argv[2:])
seen = b""
while True:
    try:
        data = os.read(fd, 4096)
    except OSError:
        break
    if not data:
        break
    os.write(1, data)
    seen += data
    if answers and answers[0][0].encode() in seen:
        os.write(fd, answers.pop(0)[1].encode())
sys.exit(os.waitstatus_to_exitcode(os.waitpid(pid, 0)[1]))
`;

// Not spawnSync: the fake API runs in this process and must be able to answer.
const inTerminal = async (
	args: string[],
	answers: [string, string][],
	terminalEnv = env,
) => {
	const child = spawn(
		"python3",
		["-c", PTY, JSON.stringify(answers), process.execPath, bin, ...args],
		{ env: terminalEnv, timeout: 20_000 },
	);
	let stdout = "";
	child.stdout.on("data", (chunk) => {
		stdout += chunk;
	});
	const [status] = await once(child, "close");
	return { stdout, status };
};

describe("the packed package", { timeout: 30_000 }, () => {
	it("prints its version", () => {
		const { version } = JSON.parse(
			fs.readFileSync(path.join(root, "package.json"), "utf8"),
		);
		expect(paca("--version").stdout).toBe(`${version}\n`);
	});

	it.each([
		[[]],
		[["mcp"]],
		[["--stdio"]],
	])("answers MCP initialize when a program starts it with %j", async (args) => {
		const server = spawn(process.execPath, [bin, ...args], { env });
		try {
			const answer = await initialize(server);
			expect(answer.result.serverInfo.name).toBeTruthy();
		} finally {
			server.kill();
		}
	}, 30_000);

	describe.skipIf(process.platform === "win32")("in a terminal", () => {
		it("prints the help when a person starts it", async () => {
			const result = await inTerminal([], []);
			expect(result.stdout).toContain("Usage: paca <command>");
			expect(result.status).toBe(0);
		});

		it("asks for the address and the key, and does not show the key", async () => {
			const { PATH, XDG_CONFIG_HOME, PACA_API_URL } = env;
			const result = await inTerminal(
				["auth", "login"],
				[
					["Server address", `${PACA_API_URL}\r`],
					["Paste it here", "secret-key\r"],
				],
				{ PATH, XDG_CONFIG_HOME },
			);
			expect(result.stdout).toContain(`${PACA_API_URL}/account/api-keys`);
			expect(result.stdout).toContain("Signed in to");
			expect(result.stdout).not.toContain("secret-key");
			expect(result.status).toBe(0);
			expect(
				fs.readFileSync(
					path.join(String(XDG_CONFIG_HOME), "paca", "config.json"),
					"utf8",
				),
			).toContain("secret-key");
		});

		it("saves nothing when the question is cancelled", async () => {
			const cancelled = path.join(dir, "cancelled");
			const result = await inTerminal(
				["auth", "login", "--url", String(env.PACA_API_URL)],
				[["Paste it here", "\u0003"]],
				{ PATH: env.PATH, XDG_CONFIG_HOME: cancelled },
			);
			expect(result.stdout).toContain("Cancelled.");
			expect(result.status).toBe(1);
			expect(fs.existsSync(cancelled)).toBe(false);
		});
	});

	it("runs commands without loading BlockNote, jsdom or the MCP SDK", async () => {
		const child = spawn(process.execPath, [bareBin, "auth", "status"], {
			env,
		});
		let stderr = "";
		child.stderr.on("data", (chunk) => {
			stderr += chunk;
		});
		const [status] = await once(child, "close");
		expect(stderr).not.toContain("ERR_MODULE_NOT_FOUND");
		expect(status).toBe(0);
	});

	it.each([
		["help", "pull"],
		["help", "serve-http"],
		["serve-http", "--help"],
	])("prints help for `paca %s %s`", (...args) => {
		const result = paca(...args);
		expect(result.stdout).toContain("Usage:");
		expect(result.stderr).toBe("");
		expect(result.status).toBe(0);
	});

	it("does not start the server for a mistyped command", () => {
		const result = paca("taks");
		expect(result.status).toBe(1);
		expect(result.stdout).toBe("");
		expect(result.stderr).toContain("Unknown command");
	});
});
