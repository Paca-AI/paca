import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { configPath } from "../../cli/config.js";
import { runCommandLine } from "./fake-context.js";
import {
	type FakeAnswer,
	type FakeRequest,
	failure,
	ok,
	startServer,
} from "./fake-server.js";

const USER = { id: "u1", username: "sam", full_name: "Sam Lee" };
const api = (req: FakeRequest): FakeAnswer | undefined => {
	if (!["key-1", "key-2"].includes(String(req.headers["x-api-key"])))
		return failure(401, "AUTH_UNAUTHENTICATED", "invalid api key");
	if (req.path === "/api/v1/projects") return ok({ items: [], total: 0 });
	if (req.path === "/api/v1/users/me") return ok(USER);
};

let home: string;
let server: Awaited<ReturnType<typeof startServer>>;
let file: string;

beforeEach(async () => {
	home = fs.mkdtempSync(path.join(os.tmpdir(), "paca-auth-"));
	file = path.join(home, "paca", "config.json");
	server = await startServer(api);
});
afterEach(() => {
	server.close();
	fs.rmSync(home, { recursive: true, force: true });
});

const paca = (argv: string[], { input, ...env }: Record<string, string> = {}) =>
	runCommandLine(argv, { env: { XDG_CONFIG_HOME: home, ...env }, input });
const signIn = (url = server.url, key = "key-1") =>
	paca(["auth", "login", "--url", url, "--with-token"], { input: `${key}\n` });
const saved = () => JSON.parse(fs.readFileSync(file, "utf8"));

describe("paca auth", () => {
	it("checks the key, then saves it in a file only the user can read", async () => {
		const { code, out, err } = await signIn(`${server.url}/projects/x?y=1`);
		expect(code).toBe(0);
		expect(out).toBe("");
		expect(err).toBe(`Signed in to ${server.url} as Sam Lee (sam).\n`);
		expect(saved()).toEqual({
			version: 1,
			current: server.url,
			hosts: { [server.url]: { api_key: "key-1" } },
		});
		expect(fs.statSync(file).mode & 0o777).toBe(0o600);
		expect(fs.statSync(path.dirname(file)).mode & 0o777).toBe(0o700);
		expect(fs.readdirSync(path.dirname(file))).toEqual(["config.json"]);
	});

	it("accepts a key without a user behind it", async () => {
		server.close();
		server = await startServer((req) =>
			req.path === "/api/v1/users/me"
				? failure(404, "USER_NOT_FOUND", "user not found")
				: api(req),
		);
		const { code, err } = await signIn();
		expect(code).toBe(0);
		expect(err).toContain("an agent or a service account");
	});

	it("saves nothing when the key is refused or malformed", async () => {
		for (const key of ["wrong", "two words", ""]) {
			const { code, err } = await signIn(server.url, key);
			expect(code).toBe(4);
			if (key) expect(err).not.toContain(key);
			expect(fs.existsSync(file)).toBe(false);
		}
	});

	it("names the address a server redirects to", async () => {
		const old = await startServer(() => ({
			status: 301,
			headers: { Location: `${server.url}/api/v1/projects` },
		}));
		const { code, err } = await signIn(old.url);
		old.close();
		expect(code).toBe(1);
		expect(err).toContain(`redirects to ${server.url}`);
		expect(server.requests).toHaveLength(0);
	});

	it("refuses an unencrypted remote address before sending the key", async () => {
		const { code, err } = await signIn("http://paca.example.com");
		expect(code).toBe(1);
		expect(err).toContain("--insecure-http");
		// 127.0.0.1.example.com is not a loopback address.
		expect((await signIn("http://127.0.0.1.example.com")).err).toContain(
			"--insecure-http",
		);
	});

	it("does not wait for an answer when stdin is not a terminal", async () => {
		let { code, err } = await paca(["auth", "login"]);
		expect(code).toBe(1);
		expect(err).toContain("--url");
		({ code, err } = await paca(["auth", "login", "--url", server.url]));
		expect(code).toBe(1);
		expect(err).toContain("--with-token");
	});

	it("keeps one key for each server and switches between them", async () => {
		const other = await startServer(api);
		try {
			await signIn();
			await signIn(other.url, "key-2");
			expect(saved().current).toBe(other.url);

			expect((await paca(["auth", "switch", server.url])).code).toBe(0);
			await paca(["auth", "status"]);
			expect(server.requests.at(-1)?.headers["x-api-key"]).toBe("key-1");
			await paca(["auth", "status", "--url", other.url]);
			expect(other.requests.at(-1)?.headers["x-api-key"]).toBe("key-2");

			const unknown = await paca(["auth", "switch", "https://no.example.com"]);
			expect(unknown.code).toBe(4);
			expect(unknown.err).toContain(`Saved: ${server.url}, ${other.url}`);
		} finally {
			other.close();
		}
	});

	it("removes a sign-in and then uses none", async () => {
		await signIn();
		const { code, err } = await paca(["auth", "logout"]);
		expect(code).toBe(0);
		expect(err).toContain("still works until you delete it");
		expect(saved()).toEqual({ version: 1, hosts: {} });

		const status = await paca(["auth", "status"]);
		expect(status.code).toBe(4);
		expect(status.err).toContain("paca auth login");
		expect((await paca(["auth", "logout"])).code).toBe(4);
	});

	it("names the other sign-ins when none is selected", async () => {
		await signIn();
		const { current: _, ...rest } = saved();
		fs.writeFileSync(file, JSON.stringify(rest));
		for (const command of ["status", "logout"]) {
			const { code, err } = await paca(["auth", command]);
			expect(code).toBe(4);
			expect(err).toContain(`signed in to ${server.url}`);
			expect(err).toContain("paca auth switch");
		}
	});

	it.skipIf(process.platform === "win32")(
		"keeps a config file that is a link",
		async () => {
			await signIn();
			const real = path.join(home, "dotfiles.json");
			fs.renameSync(file, real);
			fs.symlinkSync(real, file);
			expect((await signIn(server.url, "key-2")).code).toBe(0);
			expect(fs.lstatSync(file).isSymbolicLink()).toBe(true);
			expect(fs.readFileSync(real, "utf8")).toContain("key-2");
			expect(fs.statSync(real).mode & 0o777).toBe(0o600);

			// A link whose target does not exist yet.
			fs.rmSync(real);
			fs.rmSync(file);
			fs.symlinkSync("../new/dotfiles.json", file);
			expect((await signIn()).code).toBe(0);
			expect(fs.lstatSync(file).isSymbolicLink()).toBe(true);
			expect(saved().current).toBe(server.url);
		},
	);

	it("shows the status without the key", async () => {
		await signIn();
		const { code, out } = await paca(["auth", "status"]);
		expect(code).toBe(0);
		expect(out).toBe(
			[
				`Server\t${server.url}`,
				"Account\tSam Lee (sam)",
				`API key from\t${file}`,
				"Default project\tnone",
				`Saved sign-ins\t${server.url}`,
				"",
			].join("\n"),
		);
	});

	it("does not overwrite a config file it cannot read", async () => {
		fs.mkdirSync(path.dirname(file));
		for (const text of [
			'{"api_key": "sec',
			'{"version": 2, "hosts": {}}',
			'{"version": 1, "hosts": {"https://a.example.com": {}}}',
			'{"version": 1, "hosts": {"https://a.example.com": null}}',
		]) {
			fs.writeFileSync(file, text);
			const { code, err } = await signIn();
			expect(code).toBe(1);
			expect(err).toContain(`Cannot read ${file}: it is damaged`);
			expect(err).not.toContain("sec");
			expect(fs.readFileSync(file, "utf8")).toBe(text);
		}
	});
});

describe("which server and key are used", () => {
	const status = (env: Record<string, string>, ...flags: string[]) =>
		paca(["auth", "status", ...flags], env);

	it("takes both from the environment and says so", async () => {
		await signIn();
		const { out, err } = await status({
			PACA_API_URL: server.url,
			PACA_API_KEY: "key-2",
		});
		expect(out).toContain("API key from\tPACA_API_KEY");
		expect(err).toContain("PACA_API_KEY is set in the environment");
		expect(server.requests.at(-1)?.headers["x-api-key"]).toBe("key-2");
	});

	it("does not mention the environment when --url names a saved server", async () => {
		await signIn();
		const env = { PACA_API_URL: "https://other.example.com" };
		const { code, err } = await status(env, "--url", server.url);
		expect({ code, err }).toEqual({ code: 0, err: "" });
	});

	it("refuses a key without an address", async () => {
		await signIn();
		const { code, err } = await status({ PACA_API_KEY: "key-2" });
		expect(code).toBe(4);
		expect(err).toContain("PACA_API_URL");
	});

	it("never sends a key to a server it does not belong to", async () => {
		const other = await startServer(api);
		await signIn();
		const env = { PACA_API_URL: server.url, PACA_API_KEY: "key-1" };
		const asked = [
			await status(env, "--url", other.url),
			await status({ PACA_API_URL: other.url }),
		];
		other.close();
		for (const { code, err } of asked) {
			expect(code).toBe(4);
			expect(err).toContain(`not signed in to ${other.url}`);
		}
		expect(other.requests).toHaveLength(0);
	});

	it("uses the saved key for an address in the environment", async () => {
		await signIn();
		const { code } = await status({ PACA_API_URL: `${server.url}/` });
		expect(code).toBe(0);
	});

	it("rejects an address without http or https", async () => {
		for (const url of ["paca.example.com", "localhost:3000"]) {
			const { code, err } = await status({}, "--url", url);
			expect(code).toBe(1);
			expect(err).toContain("is not a server address");
		}
	});
});

it("keeps the config where each platform expects it", () => {
	expect(configPath({ XDG_CONFIG_HOME: "/x" }, "linux")).toBe(
		path.join("/x", "paca", "config.json"),
	);
	expect(configPath({}, "darwin")).toBe(
		path.join(os.homedir(), ".config", "paca", "config.json"),
	);
	expect(configPath({ APPDATA: "/a", XDG_CONFIG_HOME: "/x" }, "win32")).toBe(
		path.join("/a", "paca", "config.json"),
	);
});
