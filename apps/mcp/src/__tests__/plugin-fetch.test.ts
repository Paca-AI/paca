import { createServer, type Server } from "node:http";
import type { AddressInfo } from "node:net";
import { afterAll, beforeAll, describe, expect, it, vi } from "vitest";
import { fetchModuleSource } from "../plugin-fetch.js";

const { mockLookup } = vi.hoisted(() => ({ mockLookup: vi.fn() }));
vi.mock("node:dns", () => ({ lookup: mockLookup }));

/** Makes every hostname resolve to `address`. */
function resolvesTo(address: string) {
	mockLookup.mockImplementation((_host, _options, callback) =>
		callback(null, [{ address, family: address.includes(":") ? 6 : 4 }]),
	);
}

let server: Server;
let port: number;
let requests = 0;

beforeAll(async () => {
	server = createServer((_req, res) => {
		requests += 1;
		res.end("export default {}");
	});
	await new Promise<void>((done) => server.listen(0, "127.0.0.1", done));
	port = (server.address() as AddressInfo).port;
});

afterAll(() => {
	server.closeAllConnections();
	server.close();
});

describe("fetchModuleSource", () => {
	it("checks the address it connects to, so a rebound name is refused", async () => {
		resolvesTo("127.0.0.1");
		const isBlocked = vi.fn((ip: string) => ip === "127.0.0.1");

		await expect(
			fetchModuleSource(`http://rebind.example.com:${port}/mcp.js`, isBlocked),
		).rejects.toThrow(/resolves to private\/internal IP "127\.0\.0\.1"/);
		expect(isBlocked).toHaveBeenCalledWith("127.0.0.1");
		expect(requests).toBe(0);
	});

	it("connects to the address the guard saw", async () => {
		resolvesTo("127.0.0.1");

		await expect(
			fetchModuleSource(`http://ok.example.com:${port}/mcp.js`, () => false),
		).resolves.toBe("export default {}");
		expect(requests).toBe(1);
	});

	it.each([
		"::1",
		"::",
		"fe80::1",
		"fe80::1%eth0",
		"fc00::1",
		"::ffff:127.0.0.1",
		"::ffff:169.254.169.254",
		"64:ff9b::169.254.169.254",
		"2002:a9fe:a9fe::1",
	])("refuses a plugin host resolving to private IPv6 %s", async (address) => {
		resolvesTo(address);
		const { resolveImportUrl } = await import("../plugin-loader.js");

		await expect(
			resolveImportUrl(
				"https://evil.example.com/mcp.js",
				"https://paca.example.com",
			),
		).rejects.toThrow(/resolves to private\/internal IP/);
	});
});
