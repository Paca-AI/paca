import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { startPaca } from "./fake-paca.js";
import { failure } from "./fake-server.js";

const RAW = '{"success": true,  "data": "\u0085"}';
let paca: Awaited<ReturnType<typeof startPaca>>;
beforeEach(async () => {
	paca = await startPaca([], ({ path }) => {
		if (path.endsWith("/forbidden"))
			return failure(403, "FORBIDDEN", "not allowed");
		if (path.endsWith("/refused"))
			return failure(401, "AUTH_UNAUTHENTICATED", "invalid api key");
		if (path.endsWith("/empty")) return { status: 204, body: "" };
		return { status: 200, body: RAW };
	});
});
afterEach(() => paca.close());

const api = (...argv: string[]) => paca.run(["api", ...argv]);
const last = () => paca.requests[paca.requests.length - 1];

describe("paca api", () => {
	it("prints the answer as it came", async () => {
		const { code, out, err } = await api("/projects");
		expect({ code, out, err }).toEqual({ code: 0, out: RAW, err: "" });
		expect(last()).toMatchObject({ method: "GET", path: "/api/v1/projects" });
		expect(last().headers["x-api-key"]).toBe("k");
		expect((await api("/empty")).out).toBe("");
		const terminal = await paca.run(["api", "/projects"], { terminal: true });
		expect(terminal.out).toBe(`${RAW.replace("\u0085", "")}\n`);
	});

	it("accepts short, full and absolute paths of the server", async () => {
		for (const path of [
			"projects?a=1",
			"/projects?a=1",
			"/api/v1/projects?a=1",
			"api/v1/projects?a=1",
			`${paca.url}/api/v1/projects?a=1`,
		]) {
			expect((await api(path)).code).toBe(0);
			expect(last().path).toBe("/api/v1/projects");
			expect(last().query.get("a")).toBe("1");
		}
	});

	it("never sends the key outside the API", async () => {
		const before = paca.requests.length;
		for (const path of [
			"https://example.com/api/v1/projects",
			"/api/../account",
			"/api/%2e%2e/account",
			"/../../account",
			`${paca.url}/account`,
		]) {
			const { code, err } = await api(path);
			expect(code).toBe(1);
			expect(err).toContain("is not a path of the API");
		}
		expect(paca.requests).toHaveLength(before);
	});

	it("sends fields as JSON, or as the query of a GET", async () => {
		await api("/x", "-f", "title=a=b", "-f", "n=1");
		expect(last()).toMatchObject({
			method: "POST",
			body: { title: "a=b", n: "1" },
		});
		await api("/x?a=1", "-X", "get", "-f", "search=a&b");
		expect(last().method).toBe("GET");
		expect(Object.fromEntries(last().query)).toEqual({
			a: "1",
			search: "a&b",
		});
	});

	it("sends stdin as the body", async () => {
		await paca.run(["api", "/x", "-X", "PATCH", "--input", "-"], {
			input: '{"n": 1}',
		});
		expect(last()).toMatchObject({ method: "PATCH", body: { n: 1 } });
		const bytes = Buffer.from([0xff, 0x00, 0x80, 0xfe]);
		await paca.run(["api", "/x", "--input", "-"], { input: bytes });
		expect(last().body).toEqual(bytes);
	});

	it("prints an error answer and exits with its code", async () => {
		let { code, out, err } = await api("/forbidden");
		expect(code).toBe(1);
		expect(JSON.parse(out).error_code).toBe("FORBIDDEN");
		expect(err).toContain("not allowed");
		({ code, out, err } = await api("/refused"));
		expect(code).toBe(4);
	});

	it("explains wrong usage", async () => {
		const before = paca.requests.length;
		for (const [argv, message] of [
			[[], "needs <path>"],
			[["/x", "-f", "a"], "key=value"],
			[["/x", "-f", "a=1", "--input", "-"], "not both"],
			[["/x", "-X", "GET", "--input", "-"], "no body"],
			[["/x", "--input", "/no/such/file"], "Cannot read /no/such/file"],
		] as const) {
			const { code, err } = await api(...argv);
			expect(code).toBe(1);
			expect(err).toContain(message);
		}
		expect(paca.requests).toHaveLength(before);
		expect((await api("--help")).out).toContain("Usage: paca api <path>");
	});
});
