/**
 * Shared by plugin specs (apps/e2e/scripts/plugin-e2e.sh): installing the
 * plugin, calling its API, seeding a task and calling its MCP tools.
 */
import { type APIRequestContext, expect } from "@playwright/test";
import { execFileSync, spawn } from "node:child_process";
import path from "node:path";
import { createInterface } from "node:readline";
import { API_URL, authRequest, BASE_URL } from "./e2e-api";

export interface PluginManifest {
	id: string;
	version: string;
	[key: string]: unknown;
}

/** The privileged capabilities the manifest asks an administrator to approve. */
function requestedCapabilities(manifest: PluginManifest): string[] {
	const backend = (manifest.backend ?? {}) as {
		allowedConfigKeys?: string[];
		requestedSensitiveFields?: string[];
		allowedOutboundDomains?: string[];
	};
	const permissions = (manifest.permissions ?? []) as string[];
	return [
		...(backend.allowedConfigKeys ?? []).filter((k) => k === "ENCRYPTION_KEY"),
		...(backend.requestedSensitiveFields ?? []).map(
			(f) => `sensitive_field:${f.toLowerCase()}`,
		),
		...(backend.allowedOutboundDomains ?? [])
			.filter((d) => d.trim() === "*")
			.map(() => "outbound:*"),
		...(backend.allowedOutboundDomains ?? [])
			.filter((d) => d.trim().startsWith("*."))
			.map((d) => `outbound:${d.trim().toLowerCase()}`),
		...permissions.filter(
			(p) => p === "email.send" || p === "users.password_set_token.issue",
		),
	];
}

export async function installPlugin(
	request: APIRequestContext,
	manifest: PluginManifest,
): Promise<void> {
	await authRequest(request);
	const listed = await request.get(`${API_URL}/plugins`);
	expect(listed.ok(), await listed.text()).toBeTruthy();
	const installed = (await listed.json()).data.plugins as Array<{
		id: string;
		name: string;
	}>;
	const existing = installed.find((p) => p.name === manifest.id);
	const data = {
		version: manifest.version,
		manifest,
		enabled: true,
		// The specs stand in for the administrator who approves the plugin.
		approved_config_keys: requestedCapabilities(manifest),
	};
	const response = existing
		? await request.patch(`${API_URL}/admin/plugins/${existing.id}`, { data })
		: await request.post(`${API_URL}/admin/plugins`, {
				data: { name: manifest.id, ...data },
			});
	expect(response.ok(), await response.text()).toBeTruthy();
}

/** The URL of one of the plugin's backend routes. */
export function pluginUrl(pluginId: string, path: string): string {
	return `${API_URL}/plugins/${pluginId}${path}`;
}

export async function createTask(
	request: APIRequestContext,
	projectId: string,
	title: string,
): Promise<{ id: string; task_number: number }> {
	const response = await request.post(
		`${API_URL}/projects/${projectId}/tasks`,
		{ data: { title } },
	);
	expect(response.ok(), await response.text()).toBeTruthy();
	return (await response.json()).data;
}

export interface McpToolResult {
	content?: Array<{ type: string; text?: string }>;
	isError?: boolean;
}

export interface McpClient {
	toolNames(): Promise<string[]>;
	callTool(
		name: string,
		args: Record<string, unknown>,
	): Promise<McpToolResult>;
	close(): Promise<void>;
}

const MCP_ENTRY = path.resolve(__dirname, "../../../mcp/build/index.js");

/**
 * The MCP server run over stdio as an agent runs it, signed in with a new API
 * key of whoever `request` is signed in as. Plugin tools are loaded only by the
 * local server (the remote /mcp endpoint serves core tools only) and only at
 * start, so call this after the plugin is installed. Needs a built apps/mcp,
 * which plugin-e2e.sh does for a plugin with an mcp/ folder.
 */
export async function openMcp(
	request: APIRequestContext,
	keyName: string,
): Promise<McpClient> {
	const created = await request.post(`${API_URL}/users/me/api-keys`, {
		data: { name: keyName },
	});
	expect(created.ok(), await created.text()).toBeTruthy();
	const { id, key } = (await created.json()).data as {
		id: string;
		key: string;
	};
	const client = await openMcpWithKey(key);
	return {
		...client,
		async close() {
			await client.close();
			await request.delete(`${API_URL}/users/me/api-keys/${id}`);
		},
	};
}

/** Use an existing key, e.g. an agent's own key for read_conversation. */
export async function openMcpWithKey(key: string): Promise<McpClient> {
	const server = spawn("node", [MCP_ENTRY], {
		env: {
			...process.env,
			PACA_API_KEY: key,
			PACA_API_URL: BASE_URL,
			PACA_GATEWAY_URL: BASE_URL,
		},
		stdio: ["pipe", "pipe", "pipe"],
	});
	let log = "";
	server.stderr.on("data", (chunk) => {
		log += chunk;
	});
	const pending = new Map<number, (message: RpcMessage) => void>();
	createInterface({ input: server.stdout }).on("line", (line) => {
		const message = JSON.parse(line) as RpcMessage;
		pending.get(message.id)?.(message);
	});

	const write = (message: object) =>
		server.stdin.write(`${JSON.stringify({ jsonrpc: "2.0", ...message })}\n`);
	let nextId = 1;
	const send = (method: string, params: unknown) => {
		const requestId = nextId++;
		return new Promise<NonNullable<RpcMessage["result"]>>((resolve, reject) => {
			const timer = setTimeout(
				() => reject(new Error(`MCP ${method} timed out\n${log}`)),
				20_000,
			);
			pending.set(requestId, (message) => {
				clearTimeout(timer);
				if (message.result) resolve(message.result);
				else reject(new Error(`MCP ${method}: ${message.error?.message}`));
			});
			write({ id: requestId, method, params });
		});
	};

	await send("initialize", {
		protocolVersion: "2025-03-26",
		capabilities: {},
		clientInfo: { name: "paca-plugin-e2e", version: "0.0.0" },
	});
	write({ method: "notifications/initialized" });

	return {
		async toolNames() {
			const result = await send("tools/list", {});
			return (result.tools ?? []).map((tool) => tool.name);
		},
		callTool: (name, args) => send("tools/call", { name, arguments: args }),
		async close() {
			server.kill();
		},
	};
}

interface RpcMessage {
	id: number;
	result?: McpToolResult & { tools?: Array<{ name: string }> };
	error?: { message: string };
}

/**
 * Counts rows in one of the plugin's own tables, for what its API cannot show
 * (rows of a deleted task). Uses the compose project plugin-e2e.sh set up.
 */
export function countPluginRows(
	pluginId: string,
	table: string,
	taskId: string,
): number {
	const schema = `plugin_data_${pluginId.replaceAll(/[.-]/g, "_")}`;
	if (!/^\w+$/.test(table) || !/^[0-9a-f-]{36}$/.test(taskId)) {
		throw new Error("unsafe table or task id");
	}
	const output = execFileSync(
		"docker",
		[
			..."compose exec -T postgres psql -U paca -d paca -tAc".split(" "),
			`SELECT count(*) FROM ${schema}.${table} WHERE task_id = '${taskId}'`,
		],
		{ encoding: "utf8", timeout: 30_000 },
	);
	return Number(output.trim());
}
