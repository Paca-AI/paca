import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { type RunOptions, runCommandLine } from "./fake-context.js";
import { ok, startServer } from "./fake-server.js";

const id = (n: number) =>
	`00000000-0000-4000-8000-${String(n).padStart(12, "0")}`;
const projects = Array.from({ length: 120 }, (_, i) => ({
	id: id(i),
	name: `Project ${i}`,
	description: "",
	task_id_prefix: `P${i}`,
}));
projects[1] = { ...projects[1], name: "Web\tshop\u001b[31m", description: "a" };

projects[119] = { ...projects[119], name: "P7", task_id_prefix: "" };

let home: string;
let server: Awaited<ReturnType<typeof startServer>>;
beforeEach(async () => {
	home = fs.mkdtempSync(path.join(os.tmpdir(), "paca-project-"));
	server = await startServer(({ path: route, query }) => {
		if (route === "/api/v1/projects") {
			const size = Number(query.get("page_size"));
			const start = (Number(query.get("page") ?? 1) - 1) * size;
			return ok({
				items: projects.slice(start, start + size),
				total: projects.length,
			});
		}
		const project = projects.find((p) => route === `/api/v1/projects/${p.id}`);
		return project && ok(project);
	});
});
afterEach(() => {
	server.close();
	fs.rmSync(home, { recursive: true, force: true });
});

const paca = (argv: string[], opts: RunOptions = {}) =>
	runCommandLine(argv, {
		...opts,
		env: {
			XDG_CONFIG_HOME: home,
			PACA_API_URL: server.url,
			PACA_API_KEY: "k",
			...opts.env,
		},
	});

describe("paca project", () => {
	it("lists 30 projects and says that there are more", async () => {
		const { code, out, err } = await paca(["project", "list"]);
		expect(code).toBe(0);
		const lines = out.trimEnd().split("\n");
		expect(lines).toHaveLength(30);
		expect(lines[0]).toBe(`P0\tProject 0\t${id(0)}`);
		expect(lines[1].split("\t")).toHaveLength(3);
		expect(err).toContain("first 30 of 120 projects");
	});

	it("lists as many as asked", async () => {
		const count = async (...flags: string[]) => {
			const { out, err } = await paca(["project", "list", "--json", ...flags]);
			return { listed: JSON.parse(out), err };
		};
		const all = await count("--all");
		expect(all.listed.map((p: { id: string }) => p.id)).toEqual(
			projects.map((p) => p.id),
		);
		expect(all.err).toBe("");
		expect((await count("--limit", "110")).listed).toHaveLength(110);

		for (const flags of [
			["--limit", "0"],
			["--limit", "ten"],
			["--limit", "5", "--all"],
		]) {
			const { code, err } = await paca(["project", "list", ...flags]);
			expect(code).toBe(1);
			expect(err).toContain("--limit");
		}
	});

	it("prints an aligned table that fits a terminal", async () => {
		const { out } = await paca(["project", "list", "--limit", "2"], {
			terminal: true,
			columns: 55,
		});
		const { out: plain } = await paca(["project", "list", "--limit", "2"], {
			terminal: true,
			env: { NO_COLOR: "1" },
		});
		expect(out).toContain("\u001b[1mPREFIX");
		expect(out).not.toContain("\u001b[31m");
		expect(plain.split("\n")).toEqual([
			"PREFIX  NAME       ID",
			`P0      Project 0  ${id(0)}`,
			`P1      Web shop   ${id(1)}`,
			"",
		]);
	});

	it("keeps the server's text as it is in JSON", async () => {
		const { out } = await paca(["project", "list", "--json"], {
			terminal: true,
		});
		expect(JSON.parse(out)[1]).toEqual({
			...projects[1],
			url: `${server.url}/projects/${id(1)}`,
		});
	});

	it("finds a project by prefix, name or ID", async () => {
		for (const ref of ["p110", "project 110", id(110)]) {
			const { code, out } = await paca(["project", "view", ref]);
			expect(code).toBe(0);
			expect(out).toContain(`URL\t${server.url}/projects/${id(110)}\n`);
		}
		// Another project is named "P7".
		const { out } = await paca(["project", "view", "p7"]);
		expect(out).toContain(id(7));
		const { code, err } = await paca(["project", "view", "nope"]);
		expect(code).toBe(1);
		expect(err).toContain('There is no project "nope"');
	});

	it("uses the environment's project before the saved one", async () => {
		await runCommandLine(
			["auth", "login", "--url", server.url, "--with-token"],
			{
				env: { XDG_CONFIG_HOME: home },
				input: "k",
			},
		);
		const used = await paca(["project", "use", "P5"]);
		expect(used.code).toBe(0);
		const viewed = async (env = {}) =>
			JSON.parse((await paca(["project", "view", "--json"], { env })).out).id;
		expect(await viewed()).toBe(id(5));
		expect(await viewed({ PACA_PROJECT_ID: id(6) })).toBe(id(6));
		expect(await viewed({ PACA_PROJECT_ID: "" })).toBe(id(5));
		for (const ref of ["", " "]) {
			const { code, err } = await paca(["project", "view", ref]);
			expect(code).toBe(1);
			expect(err).toContain("cannot be empty");
		}

		// Signing in again, with a new key for instance, keeps the default.
		await runCommandLine(
			["auth", "login", "--url", server.url, "--with-token"],
			{
				env: { XDG_CONFIG_HOME: home },
				input: "k2",
			},
		);
		expect(await viewed()).toBe(id(5));
	});

	it("says what to do without a project or a saved sign-in", async () => {
		let { code, err } = await paca(["project", "view"]);
		expect(code).toBe(1);
		expect(err).toContain("paca project use");
		({ code, err } = await paca(["project", "use", "P5"]));
		expect(code).toBe(1);
		expect(err).toContain("PACA_PROJECT_ID");
	});
});
