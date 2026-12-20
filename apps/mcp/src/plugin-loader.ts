/**
 * Plugin MCP loader.
 *
 * At MCP server startup this module:
 * 1. Fetches the list of enabled plugins from `GET /api/v1/plugins`.
 * 2. For each plugin that declares `manifest.mcp.remoteEntryUrl`, dynamically
 *    imports the remote entry module.
 * 3. Validates the module's default export against the PluginMCPEntry contract.
 * 4. Collects all tool definitions and registers dispatch mappings.
 *
 * The resulting {@link PluginRegistry} is consumed by `server.ts` to merge
 * plugin tools with core tools and route tool calls.
 */

import { resolve4, resolve6 } from "node:dns/promises";
import { isIPv4, isIPv6 } from "node:net";
import type { Tool } from "@modelcontextprotocol/sdk/types.js";
import { authHeader } from "./api/auth-header.js";
import type { PacaConfig } from "./types/index.js";

// ── Types ─────────────────────────────────────────────────────────────────────

interface InstalledPlugin {
	id: string;
	name: string;
	version: string;
	enabled: boolean;
	manifest: {
		mcp?: {
			remoteEntryUrl: string;
			/**
			 * Core tool IDs (e.g. "get_task") this plugin's `getToolContext`
			 * can contribute to. Declared up front so the host only calls
			 * into plugins that actually registered interest in a given
			 * tool, instead of invoking every loaded plugin on every call.
			 */
			toolContextHooks?: string[];
		};
	};
}

interface PluginListResponse {
	plugins: InstalledPlugin[];
}

/** The contract a plugin's default export must satisfy. */
interface PluginMCPEntry {
	tools: Tool[];
	handleToolCall(
		name: string,
		args: Record<string, unknown>,
		context: PluginMCPContext,
	): Promise<PluginToolResult>;
	/** Optional: contribute additional text to the response of any core tool call. */
	getToolContext?(
		toolId: string,
		args: Record<string, unknown>,
		context: PluginMCPContext,
	): Promise<string | null | undefined>;
}

/** A plugin-contributed section attached to a core tool's response. */
export interface PluginContextSection {
	pluginId: string;
	text: string;
}

interface PluginMCPContext {
	pluginId: string;
	baseURL: string;
	apiKey: string;
}

interface PluginToolResult {
	content: Array<{ type: string; [key: string]: unknown }>;
	isError?: boolean;
}

/** Loaded plugin: entry module + metadata. */
interface LoadedPlugin {
	pluginId: string;
	entry: PluginMCPEntry;
	/** Core tool IDs this plugin declared (in its manifest) it can add context to. */
	toolContextHooks: string[];
}

// ── Registry ──────────────────────────────────────────────────────────────────

/**
 * Holds all successfully loaded plugin MCP entries and their merged tool list.
 * Constructed by {@link loadPlugins}.
 */
export class PluginRegistry {
	private readonly loaded: LoadedPlugin[];
	/** Map from tool name → plugin ID (for fast dispatch). */
	private readonly toolOwner: Map<string, string>;
	/** Deduplicated tool definitions contributed by loaded plugins. */
	private readonly tools: Tool[];
	/**
	 * Map from core tool ID → plugins that declared (in their manifest) a
	 * `getToolContext` hook for it. Built once at load time so a call for a
	 * tool no plugin cares about costs a single Map lookup, not N plugin
	 * invocations.
	 */
	private readonly toolContextOwners: Map<string, LoadedPlugin[]>;

	constructor(loaded: LoadedPlugin[]) {
		this.loaded = loaded;
		this.toolOwner = new Map();
		this.tools = [];
		this.toolContextOwners = new Map();
		for (const p of loaded) {
			for (const tool of p.entry.tools) {
				if (this.toolOwner.has(tool.name)) {
					const existingPluginId = this.toolOwner.get(tool.name);
					console.warn(
						`Duplicate plugin MCP tool name "${tool.name}" declared by plugin "${p.pluginId}"; already registered by plugin "${existingPluginId}". Skipping duplicate.`,
					);
					continue;
				}

				this.toolOwner.set(tool.name, p.pluginId);
				this.tools.push(tool);
			}

			if (p.toolContextHooks.length > 0 && !p.entry.getToolContext) {
				// Manifest/module mismatch is static once the entry is loaded —
				// warn once here rather than on every matching tool call.
				console.error(
					`[plugin-loader] Plugin "${p.pluginId}" declared toolContextHooks (${p.toolContextHooks.join(", ")}) but its module has no getToolContext method`,
				);
				continue;
			}

			for (const toolId of p.toolContextHooks) {
				const owners = this.toolContextOwners.get(toolId) ?? [];
				owners.push(p);
				this.toolContextOwners.set(toolId, owners);
			}
		}
	}

	/** All unique tool definitions contributed by loaded plugins. */
	getAllTools(): Tool[] {
		return this.tools;
	}

	/**
	 * Dispatch a tool call to the owning plugin.
	 * Returns `null` if no loaded plugin owns the given tool name.
	 */
	async handleToolCall(
		toolName: string,
		args: Record<string, unknown>,
		config: PacaConfig,
	): Promise<PluginToolResult | null> {
		const pluginId = this.toolOwner.get(toolName);
		if (!pluginId) return null;

		const plugin = this.loaded.find((p) => p.pluginId === pluginId);
		if (!plugin) return null;

		const context: PluginMCPContext = {
			pluginId,
			baseURL: config.baseURL,
			apiKey: config.apiKey,
		};

		try {
			return await plugin.entry.handleToolCall(toolName, args, context);
		} catch (error) {
			const message =
				error instanceof Error ? error.message : "Unknown plugin tool error";

			return {
				content: [
					{
						type: "text",
						text: `Plugin tool "${toolName}" failed: ${message}`,
					},
				],
				isError: true,
			};
		}
	}

	/**
	 * Collect context sections for a given core tool call, but only from
	 * plugins that declared a `getToolContext` hook for that exact tool ID
	 * in their manifest (`mcp.toolContextHooks`). Plugins that didn't
	 * register interest in `toolId` are never invoked — this is a Map
	 * lookup, not a fan-out over every loaded plugin.
	 *
	 * A registered plugin that throws contributes nothing — one broken
	 * plugin cannot blank out the rest of the response. A manifest/module
	 * mismatch (declared but not implemented) is filtered out and logged
	 * once at load time (see the constructor), so it never reaches here.
	 *
	 * Results are returned in `candidates` (i.e. plugin load) order
	 * regardless of which plugin's call resolves first — the requests
	 * themselves still run concurrently via `Promise.all`, only the
	 * ordering of the resolved output is fixed, so a slow plugin can't
	 * shuffle the sections a caller sees on one call vs. the next.
	 */
	async getToolContext(
		toolId: string,
		args: Record<string, unknown>,
		config: PacaConfig,
	): Promise<PluginContextSection[]> {
		const candidates = this.toolContextOwners.get(toolId);
		if (!candidates || candidates.length === 0) return [];

		const results = await Promise.all(
			candidates.map(async (p): Promise<PluginContextSection | null> => {
				// Guaranteed non-null: only plugins that pass this check at
				// load time are ever added to toolContextOwners. Narrows the
				// optional method for TS rather than guarding against a case
				// that can occur here.
				if (!p.entry.getToolContext) return null;

				const context: PluginMCPContext = {
					pluginId: p.pluginId,
					baseURL: config.baseURL,
					apiKey: config.apiKey,
				};

				try {
					const text = await p.entry.getToolContext(toolId, args, context);
					return text ? { pluginId: p.pluginId, text } : null;
				} catch (error) {
					console.error(
						`[plugin-loader] Plugin "${p.pluginId}" getToolContext("${toolId}") failed:`,
						error,
					);
					return null;
				}
			}),
		);

		return results.filter((s): s is PluginContextSection => s !== null);
	}
}

// ── Loader ────────────────────────────────────────────────────────────────────

/**
 * Fetch all enabled plugins from the Paca API and load any that declare an
 * `mcp.remoteEntryUrl` in their manifest.
 *
 * Failures for individual plugins are logged and skipped so that a broken
 * third-party plugin does not prevent the server from starting.
 */
export async function loadPlugins(config: PacaConfig): Promise<PluginRegistry> {
	let plugins: InstalledPlugin[] = [];

	try {
		plugins = await fetchInstalledPlugins(config);
	} catch (err) {
		console.error(
			"[plugin-loader] Failed to fetch plugin list — starting without plugins:",
			err,
		);
		return new PluginRegistry([]);
	}

	const mcpPlugins = plugins.filter(
		(p) => p.enabled && p.manifest?.mcp?.remoteEntryUrl,
	);

	if (mcpPlugins.length === 0) {
		return new PluginRegistry([]);
	}

	console.error(
		`[plugin-loader] Loading ${mcpPlugins.length} plugin(s) with MCP tools...`,
	);

	const loaded: LoadedPlugin[] = [];

	for (const plugin of mcpPlugins) {
		// biome-ignore lint/style/noNonNullAssertion: filtered above
		const url = plugin.manifest.mcp!.remoteEntryUrl;
		// Use gatewayURL when set — MCP bundles are served by the gateway (Caddy),
		// not the API service, so relative URLs must be resolved against the gateway.
		const pluginBaseURL = config.gatewayURL ?? config.baseURL;
		try {
			const entry = await loadPluginEntry(plugin.name, url, pluginBaseURL);
			const toolContextHooks = plugin.manifest.mcp?.toolContextHooks ?? [];
			loaded.push({ pluginId: plugin.name, entry, toolContextHooks });
			console.error(
				`[plugin-loader] Loaded "${plugin.name}" (${entry.tools.length} tool(s)` +
					(toolContextHooks.length > 0
						? `, context hooks: ${toolContextHooks.join(", ")})`
						: ")"),
			);
		} catch (err) {
			console.error(
				`[plugin-loader] Failed to load plugin "${plugin.name}" from ${url}:`,
				err,
			);
		}
	}

	return new PluginRegistry(loaded);
}

// ── Helpers ───────────────────────────────────────────────────────────────────

async function fetchInstalledPlugins(
	config: PacaConfig,
): Promise<InstalledPlugin[]> {
	const url = `${config.baseURL}/api/v1/plugins`;
	const response = await fetch(url, {
		headers: {
			"Content-Type": "application/json",
			...authHeader(config.apiKey),
		},
	});

	if (!response.ok) {
		const text = await response.text();
		throw new Error(
			`GET /api/v1/plugins failed: ${response.status} ${response.statusText} — ${text}`,
		);
	}

	const body = await response.json();

	// Handle SuccessEnvelope wrapper
	if (body && typeof body === "object" && "success" in body && body.success) {
		const data = body.data as PluginListResponse;
		return data.plugins ?? [];
	}

	// Direct array fallback
	if (Array.isArray(body)) return body;

	return [];
}

async function loadPluginEntry(
	pluginId: string,
	url: string,
	baseURL: string,
): Promise<PluginMCPEntry> {
	// resolveImportUrl returns something Node's default ESM loader can
	// actually import(): a file:// URL as-is, or a data: URL carrying the
	// fetched source for http(s):// entries — Node can't import() remote URLs
	// (network imports were experimental and removed in Node 22).
	const importUrl = await resolveImportUrl(url, baseURL);
	const mod = await import(importUrl);

	const entry: unknown = mod.default ?? mod;

	assertPluginMCPEntry(pluginId, entry);
	return entry;
}

/**
 * Resolve a plugin entry URL to a form that Node.js `import()` can consume,
 * while enforcing URL safety rules:
 *
 * - Relative / path-only URLs (e.g. `/plugins-mcp/<id>/mcp.js`) are resolved
 *   against `baseURL` so that Node's `import()` receives an absolute URL.
 * - Only `https://`, `file://`, and `http://` (localhost-only or baseURL host)
 *   URLs are accepted.  Any other scheme is rejected.
 * - For `https://` URLs the hostname is resolved via DNS and the function
 *   throws if any resolved address falls inside a private / internal IP range
 *   (SSRF protection, similar to the API marketplace URL validator) — except
 *   when the hostname is `baseURL`'s own host, which the operator configured
 *   and which may legitimately resolve to a LAN address (split-horizon DNS).
 *   The source is then fetched and re-exposed as a `data:` URL, because Node's
 *   default ESM loader cannot `import()` a remote URL of any scheme (network
 *   imports were experimental and removed in Node 22).
 * - For `http://` URLs the hostname must be localhost, a loopback address, or
 *   the same hostname as `baseURL` (trusted operator-configured gateway).
 *   The source is fetched and re-exposed as a `data:` URL for the same reason.
 */
export async function resolveImportUrl(
	url: string,
	baseURL: string,
): Promise<string> {
	// Always resolve against baseURL so the URL constructor handles absolute,
	// relative, and protocol-relative URLs correctly without fragile heuristics:
	//   "/plugins-mcp/id/mcp.js" → "<baseURL>/plugins-mcp/id/mcp.js"
	//   "//cdn.example.com/mcp.js" → inherits baseURL's scheme
	//   "https://cdn.example.com/mcp.js" → unchanged (base ignored for absolute URLs)
	let resolved: URL;
	try {
		resolved = new URL(url, baseURL);
	} catch {
		throw new Error(`Plugin entry URL is invalid: "${url}"`);
	}

	const scheme = resolved.protocol; // includes trailing ':', e.g. "https:"

	if (scheme === "file:") {
		return resolved.href;
	}

	// The operator-configured base/gateway host is trusted for both schemes:
	// the http:// branch below already allows it, and an https:// plugin
	// entry on that same host must not be rejected just because the host
	// resolves to a private IP — the normal situation for a LAN / split-
	// horizon-DNS deployment (e.g. paca.example.lan → 192.168.x.x), where
	// every plugin's `/plugins-mcp/<id>/mcp.js` resolves against exactly
	// this host and would otherwise never load.
	//
	// Compared as `host` (hostname + effective port), not `hostname` alone:
	// trusting every port on the base host would let a manifest reach other
	// TLS services on that machine that the guard otherwise blocks. Not
	// compared as full `origin` either — the scheme is already fixed by the
	// branch below, and `URL.host` omits a default port, so
	// `https://paca.example.lan` and a path-only entry resolved against it
	// compare equal while `https://paca.example.lan:8443` does not.
	let baseURLHost: string | undefined;
	try {
		baseURLHost = new URL(baseURL).host;
	} catch {
		// ignore — baseURL may be invalid; fall through to the strict checks
	}
	const isBaseURLHost =
		baseURLHost !== undefined && resolved.host === baseURLHost;

	if (scheme === "https:") {
		// Guard against SSRF: reject hostnames that resolve to private IPs —
		// unless it is the configured base/gateway host itself (see above).
		if (!isBaseURLHost) {
			await assertNotPrivateHost(resolved.hostname);
		}
		// Node's default ESM loader can't import() an https:// URL either —
		// network imports were experimental and removed in Node 22 — so fetch
		// the source and evaluate it via a data: URL, same as http:// below.
		return fetchAsDataUrl(resolved.href);
	}

	if (scheme === "http:") {
		// http:// is allowed for localhost/loopback OR the operator-configured
		// baseURL host (e.g. an internal Docker gateway service, port included).
		const isTrustedHost = isLocalhostHostname(resolved.hostname) || isBaseURLHost;
		if (!isTrustedHost) {
			throw new Error(
				`http:// plugin URLs are only allowed for localhost or the configured gateway host. ` +
					`Got "${resolved.hostname}" — use https:// for remote plugins.`,
			);
		}

		// Node.js cannot import() http:// URLs — fetch source and wrap in a
		// data: URL so import() can evaluate it without network restrictions.
		return fetchAsDataUrl(resolved.href);
	}

	throw new Error(
		`Plugin entry URL scheme "${scheme.replace(":", "")}" is not allowed. ` +
			`Only https://, http:// (localhost only), and file:// are permitted.`,
	);
}

/**
 * Fetches JavaScript source over http(s) and returns it as a base64 `data:`
 * URL that Node's default ESM loader can import(). Neither http:// nor
 * https:// URLs are importable directly — network imports were experimental
 * and removed in Node 22 — so both schemes route through here.
 */
async function fetchAsDataUrl(url: string): Promise<string> {
	// redirect: "error" is load-bearing for SSRF safety: assertNotPrivateHost
	// only validated the *initial* URL's host, so following a redirect could
	// land on an internal address (cloud metadata 169.254.169.254, RFC-1918,
	// …) that the guard never re-checked. Plugin modules are served directly
	// from the operator's gateway and shouldn't redirect, so reject any
	// redirect outright rather than re-validating each hop.
	const response = await fetch(url, { redirect: "error" });
	if (!response.ok) {
		throw new Error(
			`Failed to fetch plugin module from ${url}: ${response.status} ${response.statusText}`,
		);
	}
	const source = await response.text();
	// base64 to avoid issues with special characters in the source
	const b64 = Buffer.from(source, "utf8").toString("base64");
	return `data:text/javascript;base64,${b64}`;
}

/** Strips the surrounding `[...]` from WHATWG URL IPv6 hostnames. */
function stripIPv6Brackets(hostname: string): string {
	return hostname.startsWith("[") && hostname.endsWith("]")
		? hostname.slice(1, -1)
		: hostname;
}

/** Returns true if the hostname is a loopback / localhost address. */
function isLocalhostHostname(hostname: string): boolean {
	const lower = stripIPv6Brackets(hostname).toLowerCase();
	// Plain loopback names and addresses
	if (lower === "localhost" || lower === "127.0.0.1" || lower === "::1") {
		return true;
	}
	// 127.0.0.0/8 loopback
	if (isIPv4(lower) && lower.startsWith("127.")) {
		return true;
	}
	// IPv6 loopback (including uncompressed forms) and IPv4-mapped IPv6
	// loopback (::ffff:127.0.0.0/104, normalized by URL.hostname to hex like
	// ::ffff:7f00:1).
	if (isIPv6(lower)) {
		const bytes = parseIPv6Bytes(lower);
		if (!bytes) return false;
		if (bytes.slice(0, 15).every((b) => b === 0) && bytes[15] === 1) {
			return true;
		}
		const isIPv4Mapped =
			bytes.slice(0, 10).every((b) => b === 0) &&
			bytes[10] === 0xff &&
			bytes[11] === 0xff;
		if (isIPv4Mapped && bytes[12] === 127) {
			return true;
		}
	}
	return false;
}

/**
 * Throws if `hostname` is an IP in a private / internal range, or if it
 * resolves via DNS to such an IP.  Mirrors the Go `IsPrivateOrInternalIP`
 * helper used by the API marketplace URL validator.
 *
 * Note: like the Go implementation this is susceptible to DNS rebinding.
 * For production deployments consider an egress proxy with allowlist filtering.
 */
async function assertNotPrivateHost(hostname: string): Promise<void> {
	// URL.hostname keeps brackets around IPv6 literals (e.g. "[::1]"), which
	// net.isIPv6 rejects; strip them before checking whether it is a bare IP.
	const bareHost = stripIPv6Brackets(hostname);
	if (isIPv4(bareHost) || isIPv6(bareHost)) {
		if (isPrivateIP(bareHost)) {
			throw new Error(
				`Plugin entry URL hostname "${bareHost}" is a private/internal IP address`,
			);
		}
		return;
	}

	// Resolve the hostname and check every resulting IP.
	const ips: string[] = [];
	const [v4Result, v6Result] = await Promise.allSettled([
		resolve4(hostname),
		resolve6(hostname),
	]);
	if (v4Result.status === "fulfilled") ips.push(...v4Result.value);
	if (v6Result.status === "fulfilled") ips.push(...v6Result.value);

	if (ips.length === 0) {
		throw new Error(
			`Failed to resolve plugin entry URL hostname "${hostname}"`,
		);
	}

	for (const ip of ips) {
		if (isPrivateIP(ip)) {
			throw new Error(
				`Plugin entry URL hostname "${hostname}" resolves to private/internal IP "${ip}"`,
			);
		}
	}
}

function formatIPv4(a: number, b: number, c: number, d: number): string {
	return `${a}.${b}.${c}.${d}`;
}

/**
 * Returns true if `ip` falls within a private, internal, or non-publicly
 * routable IPv4 or IPv6 range, including IPv6 transition mechanisms that carry
 * an embedded private IPv4 address (IPv4-mapped, SIIT, IPv4-compatible, NAT64,
 * 6to4, and Teredo).
 */
function isPrivateIP(ip: string): boolean {
	const bare = stripIPv6Brackets(ip);
	if (isIPv4(bare)) {
		const [a, b, c] = bare.split(".").map(Number);
		// 0.0.0.0/8 — "this network" / unspecified (RFC 1122)
		if (a === 0) return true;
		// 10.0.0.0/8 — RFC 1918
		if (a === 10) return true;
		// 100.64.0.0/10 — CGNAT shared address space (RFC 6598)
		if (a === 100 && b >= 64 && b <= 127) return true;
		// 127.0.0.0/8 — loopback
		if (a === 127) return true;
		// 169.254.0.0/16 — link-local / cloud metadata
		if (a === 169 && b === 254) return true;
		// 172.16.0.0/12 — RFC 1918
		if (a === 172 && b >= 16 && b <= 31) return true;
		// 192.0.0.0/24 — IETF protocol assignments (RFC 6890)
		if (a === 192 && b === 0 && c === 0) return true;
		// 192.168.0.0/16 — RFC 1918
		if (a === 192 && b === 168) return true;
		// 198.18.0.0/15 — benchmarking (RFC 2544)
		if (a === 198 && (b === 18 || b === 19)) return true;
		// 224.0.0.0/4 — multicast, 240.0.0.0/4 — reserved & broadcast
		if (a >= 224) return true;
		return false;
	}

	if (isIPv6(bare)) {
		const bytes = parseIPv6Bytes(bare);
		// Fail closed if an IPv6 literal cannot be normalized to 16 bytes.
		if (!bytes) return true;

		const b0 = bytes[0];
		const b1 = bytes[1];

		// :: — unspecified, ::1 — loopback
		if (
			bytes.slice(0, 15).every((b) => b === 0) &&
			(bytes[15] === 0 || bytes[15] === 1)
		) {
			return true;
		}
		// 100::/64 — discard-only prefix (RFC 6666)
		if (b0 === 0x01 && bytes.slice(1, 8).every((b) => b === 0)) return true;
		// fc00::/7 — unique local: first 7 bits are 1111110x (b0 & 0xfe === 0xfc)
		if ((b0 & 0xfe) === 0xfc) return true;
		// fe80::/10 — link-local: first 10 bits are 1111111010
		if (b0 === 0xfe && (b1 & 0xc0) === 0x80) return true;
		// fec0::/10 — deprecated site-local (RFC 3879)
		if (b0 === 0xfe && (b1 & 0xc0) === 0xc0) return true;
		// ff00::/8 — multicast
		if (b0 === 0xff) return true;

		// ::ffff:0:0/96 — IPv4-mapped: delegate to IPv4 check
		if (
			bytes.slice(0, 10).every((b) => b === 0) &&
			bytes[10] === 0xff &&
			bytes[11] === 0xff
		) {
			return isPrivateIP(
				formatIPv4(bytes[12], bytes[13], bytes[14], bytes[15]),
			);
		}
		// ::ffff:0:0:0/96 — IPv4-translated SIIT (RFC 2765)
		if (
			bytes.slice(0, 8).every((b) => b === 0) &&
			bytes[8] === 0xff &&
			bytes[9] === 0xff &&
			bytes[10] === 0 &&
			bytes[11] === 0
		) {
			return isPrivateIP(
				formatIPv4(bytes[12], bytes[13], bytes[14], bytes[15]),
			);
		}
		// ::/96 — deprecated IPv4-compatible (::a.b.c.d)
		if (bytes.slice(0, 12).every((b) => b === 0)) {
			return isPrivateIP(
				formatIPv4(bytes[12], bytes[13], bytes[14], bytes[15]),
			);
		}
		// 64:ff9b:1::/48 — local-use NAT64 prefix (RFC 8215), always block
		if (
			b0 === 0x00 &&
			b1 === 0x64 &&
			bytes[2] === 0xff &&
			bytes[3] === 0x9b &&
			bytes[4] === 0x00 &&
			bytes[5] === 0x01
		) {
			return true;
		}
		// 64:ff9b::/96 — well-known NAT64 prefix (RFC 6052)
		if (
			b0 === 0x00 &&
			b1 === 0x64 &&
			bytes[2] === 0xff &&
			bytes[3] === 0x9b &&
			bytes.slice(4, 12).every((b) => b === 0)
		) {
			return isPrivateIP(
				formatIPv4(bytes[12], bytes[13], bytes[14], bytes[15]),
			);
		}
		// 2002::/16 — 6to4 (RFC 3056) carries IPv4 in bytes 2-5
		if (b0 === 0x20 && b1 === 0x02) {
			return isPrivateIP(formatIPv4(bytes[2], bytes[3], bytes[4], bytes[5]));
		}
		// 2001::/32 — Teredo (RFC 4380) carries server IPv4 in bytes 4-7 and
		// XOR-obfuscated client IPv4 in bytes 12-15.
		if (b0 === 0x20 && b1 === 0x01 && bytes[2] === 0x00 && bytes[3] === 0x00) {
			const serverIPv4 = formatIPv4(bytes[4], bytes[5], bytes[6], bytes[7]);
			const clientIPv4 = formatIPv4(
				bytes[12] ^ 0xff,
				bytes[13] ^ 0xff,
				bytes[14] ^ 0xff,
				bytes[15] ^ 0xff,
			);
			return isPrivateIP(serverIPv4) || isPrivateIP(clientIPv4);
		}
		return false;
	}

	return false;
}

/**
 * Parse an IPv6 address string into a 16-byte Uint8Array.
 * Handles compressed (::) and mixed IPv4-embedded notation by normalizing
 * through the URL API first.
 * Returns null if parsing fails.
 */
function parseIPv6Bytes(ip: string): Uint8Array | null {
	try {
		const bare = stripIPv6Brackets(ip);
		const zoneIndex = bare.indexOf("%");
		const withoutZone = zoneIndex === -1 ? bare : bare.slice(0, zoneIndex);
		// Wrap in a URL to let the Node URL parser normalize the address.
		const u = new URL(`http://[${withoutZone}]/`);
		// URL.hostname keeps brackets around IPv6 literals per the WHATWG URL spec.
		const normalized = stripIPv6Brackets(u.hostname);

		// Expand :: shorthand.
		const halves = normalized.split("::");
		if (halves.length > 2) return null;
		let groups: string[];
		if (halves.length === 2) {
			const left = halves[0] ? halves[0].split(":") : [];
			const right = halves[1] ? halves[1].split(":") : [];
			const missing = 8 - left.length - right.length;
			if (missing < 0) return null;
			const fill = Array<string>(missing).fill("0");
			groups = [...left, ...fill, ...right];
		} else {
			groups = normalized.split(":");
		}

		if (groups.length !== 8) return null;

		const bytes = new Uint8Array(16);
		for (let i = 0; i < 8; i++) {
			if (!/^[0-9a-f]{1,4}$/.test(groups[i])) return null;
			const val = Number.parseInt(groups[i], 16);
			bytes[i * 2] = (val >> 8) & 0xff;
			bytes[i * 2 + 1] = val & 0xff;
		}
		return bytes;
	} catch {
		return null;
	}
}

function assertPluginMCPEntry(
	pluginId: string,
	value: unknown,
): asserts value is PluginMCPEntry {
	if (!value || typeof value !== "object") {
		throw new Error(`Plugin "${pluginId}": default export is not an object`);
	}
	const entry = value as Record<string, unknown>;
	if (!Array.isArray(entry.tools)) {
		throw new Error(
			`Plugin "${pluginId}": default export must have a "tools" array`,
		);
	}
	if (typeof entry.handleToolCall !== "function") {
		throw new Error(
			`Plugin "${pluginId}": default export must have a "handleToolCall" function`,
		);
	}
}
