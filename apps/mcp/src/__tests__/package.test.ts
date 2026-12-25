import { type ChildProcess, spawn, spawnSync } from "node:child_process";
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
let dir: string;
let bin: string;
let api: http.Server;
let env: NodeJS.ProcessEnv;

beforeAll(async () => {
	dir = fs.mkdtempSync(path.join(os.tmpdir(), "paca-package-"));
	const packed = spawnSync(
		"npm",
		["pack", "--json", "--pack-destination", dir],
		{ cwd: root, encoding: "utf8" },
	);
	expect(packed.status, packed.stderr).toBe(0);
	const tarball = fs.readdirSync(dir).find((name) => name.endsWith(".tgz"));
	spawnSync("tar", ["-xzf", String(tarball)], { cwd: dir });
	fs.symlinkSync(
		path.join(root, "node_modules"),
		path.join(dir, "node_modules"),
	);
	const installed = path.join(dir, "package");
	const { bin: bins } = JSON.parse(
		fs.readFileSync(path.join(installed, "package.json"), "utf8"),
	);
	bin = path.join(installed, bins.paca);

	api = http.createServer((_req, res) =>
		res.end(JSON.stringify({ success: true, data: [] })),
	);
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

// Runs a program in a pseudo-terminal; Node cannot open one itself.
const PTY = `
import os, pty, sys
pid, fd = pty.fork()
if pid == 0:
    os.execvp(sys.argv[1], sys.argv[1:])
while True:
    try:
        data = os.read(fd, 4096)
    except OSError:
        break
    if not data:
        break
    os.write(1, data)
sys.exit(os.waitstatus_to_exitcode(os.waitpid(pid, 0)[1]))
`;

describe("the packed package", () => {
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

	it.skipIf(process.platform === "win32")(
		"prints the help when a person starts it in a terminal",
		() => {
			const result = spawnSync("python3", ["-c", PTY, process.execPath, bin], {
				encoding: "utf8",
				env,
			});
			expect(result.stdout).toContain("Usage: paca <command>");
			expect(result.status).toBe(0);
		},
	);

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
