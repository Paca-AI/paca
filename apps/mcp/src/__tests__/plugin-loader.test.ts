import { afterEach, describe, expect, it, vi } from "vitest";
import { PluginRegistry, resolveImportUrl } from "../plugin-loader.js";
import type { PacaConfig } from "../types/index.js";

const { mockFetch } = vi.hoisted(() => ({
	mockFetch:
		vi.fn<
			(url: string, isBlocked?: (ip: string) => boolean) => Promise<string>
		>(),
}));

vi.mock("../plugin-fetch.js", () => ({ fetchModuleSource: mockFetch }));

const config: PacaConfig = {
	apiKey: "test-key",
	baseURL: "http://localhost:8080",
};

// ---------------------------------------------------------------------------
// PluginRegistry.getToolContext
// ---------------------------------------------------------------------------

describe("PluginRegistry.getToolContext", () => {
	it("returns an empty array when no plugin is loaded", async () => {
		const registry = new PluginRegistry([]);
		const sections = await registry.getToolContext(
			"get_task",
			{ projectId: "p1", taskId: "t1" },
			config,
		);
		expect(sections).toEqual([]);
	});

	it("never calls a plugin that didn't declare a hook for this toolId", async () => {
		const getToolContext = vi.fn().mockResolvedValue("should not be called");
		const registry = new PluginRegistry([
			{
				pluginId: "com.paca.no-hook",
				entry: { tools: [], handleToolCall: vi.fn(), getToolContext },
				toolContextHooks: [], // implements the method but never declared it
			},
		]);
		const sections = await registry.getToolContext(
			"get_task",
			{ projectId: "p1", taskId: "t1" },
			config,
		);
		expect(sections).toEqual([]);
		expect(getToolContext).not.toHaveBeenCalled();
	});

	it("only calls plugins that declared a hook for the requested toolId", async () => {
		const taskHook = vi.fn().mockResolvedValue("## GitHub\nBranch: feat/t1");
		const sprintOnlyHook = vi
			.fn()
			.mockResolvedValue("should not run for get_task");
		const registry = new PluginRegistry([
			{
				pluginId: "com.paca.github",
				entry: { tools: [], handleToolCall: vi.fn(), getToolContext: taskHook },
				toolContextHooks: ["get_task"],
			},
			{
				pluginId: "com.paca.other",
				entry: {
					tools: [],
					handleToolCall: vi.fn(),
					getToolContext: sprintOnlyHook,
				},
				toolContextHooks: ["list_sprints"],
			},
		]);

		const sections = await registry.getToolContext(
			"get_task",
			{ projectId: "p1", taskId: "t1" },
			config,
		);
		expect(sections).toEqual([
			{ pluginId: "com.paca.github", text: "## GitHub\nBranch: feat/t1" },
		]);
		expect(taskHook).toHaveBeenCalledTimes(1);
		expect(sprintOnlyHook).not.toHaveBeenCalled();
	});

	it("collects text from every declared plugin that returns a non-empty section", async () => {
		const registry = new PluginRegistry([
			{
				pluginId: "com.paca.github",
				entry: {
					tools: [],
					handleToolCall: vi.fn(),
					getToolContext: vi
						.fn()
						.mockResolvedValue("## GitHub\nBranch: feat/t1"),
				},
				toolContextHooks: ["get_task"],
			},
			{
				pluginId: "com.paca.checklist",
				entry: {
					tools: [],
					handleToolCall: vi.fn(),
					getToolContext: vi.fn().mockResolvedValue("## Checklist\n- [ ] Item"),
				},
				toolContextHooks: ["get_task"],
			},
		]);
		const sections = await registry.getToolContext(
			"get_task",
			{ projectId: "p1", taskId: "t1" },
			config,
		);
		expect(sections).toEqual([
			{ pluginId: "com.paca.github", text: "## GitHub\nBranch: feat/t1" },
			{ pluginId: "com.paca.checklist", text: "## Checklist\n- [ ] Item" },
		]);
	});

	it("omits plugins that resolve to null (nothing to contribute)", async () => {
		const registry = new PluginRegistry([
			{
				pluginId: "com.paca.github",
				entry: {
					tools: [],
					handleToolCall: vi.fn(),
					getToolContext: vi.fn().mockResolvedValue(null),
				},
				toolContextHooks: ["get_task"],
			},
		]);
		const sections = await registry.getToolContext(
			"get_task",
			{ projectId: "p1", taskId: "t1" },
			config,
		);
		expect(sections).toEqual([]);
	});

	it("logs and contributes nothing when a declared plugin's module has no getToolContext", async () => {
		const registry = new PluginRegistry([
			{
				pluginId: "com.paca.mismatched",
				entry: { tools: [], handleToolCall: vi.fn() }, // no getToolContext impl
				toolContextHooks: ["get_task"], // but manifest declares it
			},
		]);
		const sections = await registry.getToolContext(
			"get_task",
			{ projectId: "p1", taskId: "t1" },
			config,
		);
		expect(sections).toEqual([]);
	});

	it("swallows a throwing plugin without affecting the others", async () => {
		const registry = new PluginRegistry([
			{
				pluginId: "com.paca.broken",
				entry: {
					tools: [],
					handleToolCall: vi.fn(),
					getToolContext: vi.fn().mockRejectedValue(new Error("boom")),
				},
				toolContextHooks: ["get_task"],
			},
			{
				pluginId: "com.paca.bdd",
				entry: {
					tools: [],
					handleToolCall: vi.fn(),
					getToolContext: vi.fn().mockResolvedValue("## BDD\nScenario: X"),
				},
				toolContextHooks: ["get_task"],
			},
		]);
		const sections = await registry.getToolContext(
			"get_task",
			{ projectId: "p1", taskId: "t1" },
			config,
		);
		expect(sections).toEqual([
			{ pluginId: "com.paca.bdd", text: "## BDD\nScenario: X" },
		]);
	});

	it("passes toolId, args, and per-plugin context to getToolContext", async () => {
		const getToolContext = vi.fn().mockResolvedValue("## GitHub\n...");
		const registry = new PluginRegistry([
			{
				pluginId: "com.paca.github",
				entry: { tools: [], handleToolCall: vi.fn(), getToolContext },
				toolContextHooks: ["get_task"],
			},
		]);
		await registry.getToolContext(
			"get_task",
			{ projectId: "p1", taskId: "t1" },
			config,
		);
		expect(getToolContext).toHaveBeenCalledWith(
			"get_task",
			{ projectId: "p1", taskId: "t1" },
			{
				pluginId: "com.paca.github",
				baseURL: config.baseURL,
				apiKey: config.apiKey,
			},
		);
	});
});

// ---------------------------------------------------------------------------
// resolveImportUrl — importable-form resolution + SSRF guard
// ---------------------------------------------------------------------------

describe("resolveImportUrl", () => {
	afterEach(() => {
		mockFetch.mockReset();
	});

	function decodeDataUrl(dataUrl: string): string {
		const m = /^data:text\/javascript;base64,(.*)$/.exec(dataUrl);
		if (!m) throw new Error(`not a js data: URL: ${dataUrl.slice(0, 40)}`);
		return Buffer.from(m[1], "base64").toString("utf8");
	}

	it("fetches an https:// entry and returns it as a data: URL (Node can't import() https)", async () => {
		mockFetch.mockResolvedValue("export default { hello: 1 }");

		// Bare *public* IP host: passes the SSRF guard without any DNS lookup.
		const out = await resolveImportUrl(
			"https://8.8.8.8/plugins-mcp/x/mcp.js",
			"https://paca.example.com",
		);

		// Not the baseURL host, so the connection is made with the address guard.
		expect(mockFetch).toHaveBeenCalledWith(
			"https://8.8.8.8/plugins-mcp/x/mcp.js", expect.any(Function));
		expect(decodeDataUrl(out)).toBe("export default { hello: 1 }");
	});

	it("resolves a path-only entry against baseURL, then fetches it", async () => {
		mockFetch.mockResolvedValue("export default {}");

		const out = await resolveImportUrl(
			"/plugins-mcp/x/mcp.js",
			"https://8.8.8.8",
		);

		expect(mockFetch).toHaveBeenCalledWith(
			"https://8.8.8.8/plugins-mcp/x/mcp.js", undefined);
		expect(out.startsWith("data:text/javascript;base64,")).toBe(true);
	});

	it("rejects an https:// host that is a private IP (SSRF) without fetching", async () => {
		
		await expect(
			resolveImportUrl("https://10.0.0.5/mcp.js", "https://paca.example.com"),
		).rejects.toThrow(/private\/internal IP/);
		expect(mockFetch).not.toHaveBeenCalled();
	});

	it("trusts the configured baseURL host over https:// even when it resolves to a private IP", async () => {
		// LAN / split-horizon deployment: PACA_API_URL=https://paca.example.lan
		// resolves to 192.168.x.x. Every plugin's path-only remoteEntryUrl
		// resolves against that same host, so rejecting it would mean no
		// plugin tools ever load. The http:// branch already trusts this host.
		mockFetch.mockResolvedValue("export default {}");

		const out = await resolveImportUrl(
			"/plugins-mcp/com.paca.bdd/mcp.js",
			"https://paca.example.lan",
		);

		// No address guard for the trusted host.
		expect(mockFetch).toHaveBeenCalledWith(
			"https://paca.example.lan/plugins-mcp/com.paca.bdd/mcp.js",
			undefined,
		);
		expect(out.startsWith("data:text/javascript;base64,")).toBe(true);
	});

	it("still applies the private-IP guard to an https:// host that is NOT the baseURL host", async () => {
		
		await expect(
			resolveImportUrl("https://192.168.1.10/mcp.js", "https://paca.example.lan"),
		).rejects.toThrow(/private\/internal IP/);
		expect(mockFetch).not.toHaveBeenCalled();
	});

	it("does not trust a different port on the baseURL host (host match includes the port)", async () => {
		
		// Same hostname as baseURL but another port: the private-IP guard
		// applies again. A bare private IP makes that observable without DNS.
		await expect(
			resolveImportUrl(
				"https://192.168.1.10:8443/mcp.js",
				"https://192.168.1.10",
			),
		).rejects.toThrow(/private\/internal IP/);
		expect(mockFetch).not.toHaveBeenCalled();

		// http:// branch shares the rule: another port on the gateway host is
		// not the configured gateway.
		await expect(
			resolveImportUrl("http://gateway:9000/mcp.js", "http://gateway:8080"),
		).rejects.toThrow(/only allowed for localhost or the configured gateway host/);
		expect(mockFetch).not.toHaveBeenCalled();
	});

	it("matches the baseURL host with its explicit port (internal gateway over http)", async () => {
		mockFetch.mockResolvedValue("export default {}");

		const out = await resolveImportUrl(
			"/plugins-mcp/com.paca.bdd/mcp.js",
			"http://paca-gateway.paca-ns.svc:8080",
		);

		expect(mockFetch).toHaveBeenCalledWith(
			"http://paca-gateway.paca-ns.svc:8080/plugins-mcp/com.paca.bdd/mcp.js",
			undefined,
		);
		expect(out.startsWith("data:text/javascript;base64,")).toBe(true);
	});

	it("refuses a file:// entry: the server must not pick local files to run", async () => {
		await expect(
			resolveImportUrl("file:///tmp/mcp.js", "https://paca.example.com"),
		).rejects.toThrow(/scheme "file" is not allowed/);
		expect(mockFetch).not.toHaveBeenCalled();
	});

	it.each([
		["loopback ::1", "https://[::1]/mcp.js"],
		["unspecified ::", "https://[::]/mcp.js"],
		["link-local fe80::1", "https://[fe80::1]/mcp.js"],
		["unique-local fc00::1", "https://[fc00::1]/mcp.js"],
		["unique-local fd12:3456::1", "https://[fd12:3456::1]/mcp.js"],
		["deprecated site-local fec0::1", "https://[fec0::1]/mcp.js"],
		["multicast ff02::1", "https://[ff02::1]/mcp.js"],
		["discard-only 100::1", "https://[100::1]/mcp.js"],
		["IPv4-mapped loopback", "https://[::ffff:127.0.0.1]/mcp.js"],
		["IPv4-mapped metadata", "https://[::ffff:169.254.169.254]/mcp.js"],
		["IPv4-translated SIIT metadata", "https://[::ffff:0:169.254.169.254]/mcp.js"],
		["deprecated IPv4-compatible loopback", "https://[::127.0.0.1]/mcp.js"],
		["NAT64 well-known metadata", "https://[64:ff9b::169.254.169.254]/mcp.js"],
		["NAT64 local-use prefix", "https://[64:ff9b:1::8.8.8.8]/mcp.js"],
		["6to4 embedded metadata", "https://[2002:a9fe:a9fe::1]/mcp.js"],
		["Teredo private server", "https://[2001:0:a9fe:a9fe::f7f7:f7f7]/mcp.js"],
		["Teredo private client", "https://[2001:0:0808:0808::5601:5601]/mcp.js"],
	])(
		"rejects literal IPv6 private/internal https:// host (%s) without fetching",
		async (_label, url) => {
			
			await expect(
				resolveImportUrl(url, "https://paca.example.com"),
			).rejects.toThrow(/private\/internal IP/);
			expect(mockFetch).not.toHaveBeenCalled();
		},
	);

	it.each([
		["this-network 0.0.0.0/8", "https://0.0.0.1/mcp.js"],
		["CGNAT 100.64.0.0/10", "https://100.64.0.1/mcp.js"],
		["Alibaba metadata in CGNAT", "https://100.100.100.200/mcp.js"],
		["IETF protocol / Oracle metadata", "https://192.0.0.192/mcp.js"],
		["benchmarking 198.18.0.0/15", "https://198.18.0.1/mcp.js"],
		["multicast 224.0.0.0/4", "https://224.0.0.1/mcp.js"],
		["reserved 240.0.0.0/4", "https://240.0.0.1/mcp.js"],
		["limited broadcast", "https://255.255.255.255/mcp.js"],
	])(
		"rejects non-public special-use IPv4 https:// host (%s) without fetching",
		async (_label, url) => {
			
			await expect(
				resolveImportUrl(url, "https://paca.example.com"),
			).rejects.toThrow(/private\/internal IP/);
			expect(mockFetch).not.toHaveBeenCalled();
		},
	);

	it.each([
		["global unicast IPv6", "https://[2606:4700:4700::1111]/mcp.js"],
		["public IPv4-mapped IPv6", "https://[::ffff:8.8.8.8]/mcp.js"],
		["public NAT64 well-known", "https://[64:ff9b::8.8.8.8]/mcp.js"],
		["public 6to4", "https://[2002:0808:0808::1]/mcp.js"],
		["public Teredo", "https://[2001:0:0808:0808::f7f7:f7f7]/mcp.js"],
		["adjacent public IPv4 below CGNAT", "https://100.63.255.255/mcp.js"],
		["adjacent public IPv4 above CGNAT", "https://100.128.0.0/mcp.js"],
		["adjacent public IPv4 above 192.0.0.0/24", "https://192.0.1.1/mcp.js"],
		["adjacent public IPv4 above 198.18.0.0/15", "https://198.20.0.1/mcp.js"],
	])(
		"allows public literal IP https:// host (%s)",
		async (_label, url) => {
			mockFetch.mockResolvedValue("export default {}");

			const out = await resolveImportUrl(url, "https://paca.example.com");

			expect(mockFetch).toHaveBeenCalledTimes(1);
			expect(out.startsWith("data:text/javascript;base64,")).toBe(true);
		},
	);

	it("allows http:// on IPv6 loopback hosts next to a loopback baseURL only", async () => {
		mockFetch.mockResolvedValue("export default {}");

		await resolveImportUrl("http://[::1]:5174/mcp.js", "http://localhost:8080");
		await resolveImportUrl(
			"http://[::ffff:127.0.0.1]:5174/mcp.js",
			"http://localhost:8080",
		);
		expect(mockFetch).toHaveBeenCalledTimes(2);

		for (const [url, base] of [
			["http://[::1]:8080/mcp.js", "https://paca.example.com"],
			["http://localhost:5174/mcp.js", "http://gateway:8080"],
			["http://[::ffff:169.254.169.254]/mcp.js", "http://localhost:8080"],
			["http://[fe80::1]/mcp.js", "http://localhost:8080"],
		]) {
			await expect(resolveImportUrl(url, base)).rejects.toThrow(
				/only allowed for localhost or the configured gateway host/,
			);
		}
		expect(mockFetch).toHaveBeenCalledTimes(2);
	});
});
