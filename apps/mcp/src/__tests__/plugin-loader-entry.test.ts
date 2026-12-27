import { createServer, type Server } from "node:http";
import type { AddressInfo } from "node:net";
import { afterAll, beforeAll, describe, expect, it, vi } from "vitest";
import { resolveImportUrl } from "../plugin-loader.js";

// GHSA-q6g7 HIGH-08: the server names what the MCP process import()s. These
// run against a real loopback server, the way `bun run dev` setups do.

let server: Server;
let base: string;

beforeAll(async () => {
	server = createServer((req, res) => {
		if (req.url === "/plugins-mcp/huge/mcp.js") {
			res.end(Buffer.alloc(11 * 1024 * 1024, " "));
			return;
		}
		if (req.url === "/plugins-mcp/moved/mcp.js") {
			res.writeHead(302, { Location: "/plugins-mcp/ok/mcp.js" }).end();
			return;
		}
		res.end("export default {}");
	});
	await new Promise<void>((done) => server.listen(0, "127.0.0.1", done));
	base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
});

afterAll(() => {
	server.closeAllConnections();
	server.close();
});

describe("plugin entry resolution", () => {
	it("loads a bundle from the configured host", async () => {
		const url = await resolveImportUrl("/plugins-mcp/ok/mcp.js", base);
		expect(url.startsWith("data:text/javascript;base64,")).toBe(true);
	});

	it("refuses a file:// entry", async () => {
		await expect(
			resolveImportUrl("file:///tmp/mcp.js", base),
		).rejects.toThrow(/scheme "file" is not allowed/);
	});

	it("refuses a loopback entry when the Paca server is remote", async () => {
		const fetchSpy = vi.spyOn(globalThis, "fetch");
		await expect(
			resolveImportUrl(`${base}/plugins-mcp/ok/mcp.js`, "https://paca.example.com"),
		).rejects.toThrow(/only allowed for localhost or the configured gateway host/);
		expect(fetchSpy).not.toHaveBeenCalled();
		fetchSpy.mockRestore();
	});

	it("refuses a bundle over the size limit", async () => {
		await expect(
			resolveImportUrl("/plugins-mcp/huge/mcp.js", base),
		).rejects.toThrow(/larger than/);
	});

	it("does not follow redirects", async () => {
		await expect(
			resolveImportUrl("/plugins-mcp/moved/mcp.js", base),
		).rejects.toThrow();
	});
});
