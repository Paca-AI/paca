import { Client } from "@modelcontextprotocol/sdk/client/index.js";
import { InMemoryTransport } from "@modelcontextprotocol/sdk/inMemory.js";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createServer } from "../server.js";
import { getAllTools } from "../tools/index.js";
import { LOCAL_ONLY_TOOL_NAMES } from "../tools/remote-safety.js";

const { moduleSource } = vi.hoisted(() => ({ moduleSource: vi.fn() }));
vi.mock("../plugin-fetch.js", () => ({ fetchModuleSource: moduleSource }));

// Every core tool that is safe to serve to a remote MCP client: none of these
// reads or writes the MCP server's own disk or a local git workspace. A new
// tool fails the classification test below until it is added here or to
// LOCAL_ONLY_TOOL_NAMES, so nothing becomes remote by accident.
const REVIEWED_REMOTE_SAFE = new Set([
	"list_projects",
	"get_project",
	"create_project",
	"update_project",
	"delete_project",
	"list_project_groups",
	"move_project_to_group",
	"list_project_activities",
	"list_initiatives",
	"get_initiative",
	"list_initiative_tasks",
	"list_tasks",
	"get_task",
	"get_task_by_number",
	"create_task",
	"update_task",
	"delete_task",
	"list_sprints",
	"get_sprint",
	"create_sprint",
	"update_sprint",
	"delete_sprint",
	"complete_sprint",
	"list_docs",
	"read_doc",
	"grep_docs",
	"edit_doc",
	"write_doc",
	"delete_doc",
	"move_doc",
	"search_docs",
	"search_tasks",
	"list_project_members",
	"add_project_member",
	"get_my_project_permissions",
	"update_project_member_role",
	"remove_project_member",
	"list_project_roles",
	"create_project_role",
	"update_project_role",
	"delete_project_role",
	"list_task_types",
	"create_task_type",
	"update_task_type",
	"delete_task_type",
	"set_default_task_type",
	"list_task_statuses",
	"create_task_status",
	"update_task_status",
	"delete_task_status",
	"set_default_task_status",
	"list_views",
	"create_view",
	"reorder_views",
	"get_view",
	"update_view",
	"delete_view",
	"list_task_positions",
	"bulk_move_tasks",
	"move_task",
	"list_custom_fields",
	"create_custom_field",
	"get_custom_field",
	"update_custom_field",
	"delete_custom_field",
	"list_files",
	"get_file_download_url",
	"create_file_folder",
	"update_file",
	"trash_file",
	"restore_file",
	"start_file_upload",
	"complete_file_upload",
	"list_trashed_files",
	"list_task_attachments",
	"get_attachment_download_url",
	"read_task_attachment",
	"delete_task_attachment",
	"list_task_activities",
	"add_task_comment",
	"update_task_comment",
	"delete_task_comment",
	"list_task_links",
	"create_task_link",
	"delete_task_link",
	"get_automation",
	"create_automation",
	"update_automation",
	"delete_automation",
	"list_agents",
	"export_config_bundle",
	"preview_config_bundle",
	"apply_config_bundle",
	"list_doc_activities",
	"add_doc_comment",
	"update_doc_comment",
	"delete_doc_comment",
	"read_doc_file",
	"delete_doc_file",
	"list_repositories",
	"change_request_get_context",
	"change_request_get_diff",
	"review_list_threads",
	"review_list",
	"issue_get",
	"issue_list",
	"comment_list",
	"checks_get",
	"checks_get_logs",
	"repo_get_file",
	"repo_search_code",
	"change_request_open",
	"change_request_update",
	"comment_post",
	"review_reply_thread",
	"review_resolve_thread",
	"review_submit",
	"labels_add",
	"reviewers_request",
	"assignees_set",
	"checks_rerun",
	"change_request_merge",
	"read_conversation",
	"list_annotations",
	"get_annotation",
	"ask_user_question",
]);

describe("tool classification for remote mode", () => {
	it("puts every core tool in exactly one of local-only or remote-safe", () => {
		const unclassified: string[] = [];
		const both: string[] = [];
		for (const { name } of getAllTools()) {
			const local = LOCAL_ONLY_TOOL_NAMES.has(name);
			const remote = REVIEWED_REMOTE_SAFE.has(name);
			if (local && remote) both.push(name);
			if (!local && !remote) unclassified.push(name);
		}
		expect(unclassified).toEqual([]);
		expect(both).toEqual([]);
	});

	it("names no tool that no longer exists", () => {
		const names = new Set(getAllTools().map((t) => t.name));
		const stale = [...LOCAL_ONLY_TOOL_NAMES, ...REVIEWED_REMOTE_SAFE].filter(
			(n) => !names.has(n),
		);
		expect(stale).toEqual([]);
	});
});

async function connect(remote: boolean) {
	const server = await createServer({
		apiKey: "pk_test",
		baseURL: "http://paca.test",
		remote,
		// Repo tools are shown only when a Git provider is installed; set one so
		// the local-only repo and workspace tools are candidates for the list.
		repoPluginIds: ["com.paca.github"],
	});
	const client = new Client({ name: "test", version: "0.0.0" });
	const [clientSide, serverSide] = InMemoryTransport.createLinkedPair();
	await Promise.all([server.connect(serverSide), client.connect(clientSide)]);
	return client;
}

describe("createServer in remote mode", () => {
	const fetchMock = vi.fn();

	beforeEach(() => {
		// The plugin loader lists installed plugins at startup; report none.
		fetchMock.mockResolvedValue(
			new Response(JSON.stringify({ success: true, data: { plugins: [] } }), {
				status: 200,
				headers: { "Content-Type": "application/json" },
			}),
		);
		vi.stubGlobal("fetch", fetchMock);
	});

	afterEach(() => {
		vi.unstubAllGlobals();
		fetchMock.mockReset();
	});

	it("lists no local-only tool", async () => {
		const client = await connect(true);
		const { tools } = await client.listTools();
		const listed = tools.map((t) => t.name);
		expect(listed.filter((n) => LOCAL_ONLY_TOOL_NAMES.has(n))).toEqual([]);
		expect(listed).toContain("list_projects");
	});

	it("refuses a local-only tool call without touching the API or disk", async () => {
		const client = await connect(true);
		const callsBefore = fetchMock.mock.calls.length;
		const result = await client.callTool({
			name: "upload_task_attachment",
			arguments: { projectId: "p1", taskId: "t1", filePath: "/etc/passwd" },
		});
		expect(result.isError).toBe(true);
		expect(JSON.stringify(result.content)).toContain(
			"not available over a remote connection",
		);
		expect(fetchMock.mock.calls.length).toBe(callsBefore);
	});

	it("lists project files and reports the next folder offset through MCP", async () => {
		const client = await connect(true);
		const projectId = "550e8400-e29b-41d4-a716-446655440000";
		const folder = {
			id: "550e8400-e29b-41d4-a716-446655440001",
			name: "Research",
			kind: "folder",
		};
		const file = {
			id: "550e8400-e29b-41d4-a716-446655440002",
			name: "report.pdf",
			kind: "file",
		};
		const { tools } = await client.listTools();
		expect(tools.map((tool) => tool.name)).toContain("list_files");

		fetchMock.mockResolvedValueOnce(
			Response.json({
				success: true,
				data: { items: [folder], total_count: 1, offset: 0, has_more: false },
			}),
		);
		const root = await client.callTool({
			name: "list_files",
			arguments: { projectId },
		});
		expect(root.content).toEqual([
			{
				type: "text",
				text: JSON.stringify({ items: [folder], total: 1, nextOffset: null }),
			},
		]);
		expect(fetchMock.mock.calls[0][0]).toBe(
			`http://paca.test/api/v1/projects/${projectId}/files/nodes?page_size=50&offset=0`,
		);

		fetchMock.mockResolvedValueOnce(
			Response.json({
				success: true,
				data: { items: [file], total_count: 3, offset: 1, has_more: true },
			}),
		);
		const page = await client.callTool({
			name: "list_files",
			arguments: { projectId, parentId: folder.id, offset: 1, pageSize: 1 },
		});
		expect(page.content).toEqual([
			{
				type: "text",
				text: JSON.stringify({ items: [file], total: 3, nextOffset: 2 }),
			},
		]);
		expect(fetchMock.mock.calls[1][0]).toBe(
			`http://paca.test/api/v1/projects/${projectId}/files/nodes?page_size=1&offset=1&parent_id=${folder.id}`,
		);
	});

	it("returns a Drive download link and reports an API denial as a tool error", async () => {
		const client = await connect(true);
		const projectId = "550e8400-e29b-41d4-a716-446655440000";
		const fileId = "550e8400-e29b-41d4-a716-446655440002";
		const download = {
			url: "https://storage.example.com/report.pdf?signature=fixture",
			name: "report.pdf",
			content_type: "application/pdf",
			size: 21,
			expires_at: "2026-12-11T12:00:00Z",
		};
		fetchMock.mockResolvedValueOnce(
			Response.json({ success: true, data: download }),
		);
		const request = {
			name: "get_file_download_url",
			arguments: { projectId, fileId },
		};
		const result = await client.callTool(request);
		expect(result.content).toEqual([
			{ type: "text", text: JSON.stringify(download) },
		]);
		expect(fetchMock).toHaveBeenCalledExactlyOnceWith(
			`http://paca.test/api/v1/projects/${projectId}/files/nodes/${fileId}/download-url?download=true`,
			{
				method: "GET",
				headers: { "Content-Type": "application/json", "X-API-Key": "pk_test" },
			},
		);

		fetchMock.mockResolvedValueOnce(
			Response.json(
				{ error: "Missing files:read permission" },
				{ status: 403 },
			),
		);
		const denied = await client.callTool(request);
		expect(denied.isError).toBe(true);
		expect(JSON.stringify(denied.content)).toContain("Permission denied");
	});

	it("validates Files tool arguments before sending a request", async () => {
		const client = await connect(true);
		const result = await client.callTool({
			name: "list_files",
			arguments: { projectId: "not-a-uuid", offset: -1, pageSize: 0 },
		});
		expect(result.isError).toBe(true);
		expect(fetchMock).not.toHaveBeenCalled();
	});

	describe("Files write tools", () => {
		const projectId = "550e8400-e29b-41d4-a716-446655440000";
		const nodeId = "550e8400-e29b-41d4-a716-446655440002";
		const folderId = "550e8400-e29b-41d4-a716-446655440001";
		const base = `http://paca.test/api/v1/projects/${projectId}/files`;
		const node = { id: nodeId, name: "renamed.pdf", kind: "file" };

		function lastRequest() {
			const [url, init] = fetchMock.mock.calls.at(-1) as [string, RequestInit];
			return {
				url,
				method: init.method,
				body: init.body ? JSON.parse(init.body as string) : undefined,
			};
		}

		it("creates a folder at the root or under a parent", async () => {
			const client = await connect(true);
			fetchMock.mockResolvedValueOnce(
				Response.json({ success: true, data: node }, { status: 201 }),
			);
			const root = await client.callTool({
				name: "create_file_folder",
				arguments: { projectId, name: "Research" },
			});
			expect(root.content).toEqual([
				{ type: "text", text: JSON.stringify(node) },
			]);
			expect(lastRequest()).toEqual({
				url: `${base}/folders`,
				method: "POST",
				body: { parent_id: null, name: "Research" },
			});

			fetchMock.mockResolvedValueOnce(
				Response.json({ success: true, data: node }, { status: 201 }),
			);
			await client.callTool({
				name: "create_file_folder",
				arguments: { projectId, name: "Sub", parentId: folderId },
			});
			expect(lastRequest().body).toEqual({ parent_id: folderId, name: "Sub" });
		});

		it("renames, moves, and moves to the root with update_file", async () => {
			const client = await connect(true);
			const ok = () =>
				fetchMock.mockResolvedValueOnce(
					Response.json({ success: true, data: node }),
				);

			ok();
			await client.callTool({
				name: "update_file",
				arguments: { projectId, fileId: nodeId, name: "renamed.pdf" },
			});
			expect(lastRequest()).toEqual({
				url: `${base}/nodes/${nodeId}`,
				method: "PATCH",
				body: { name: "renamed.pdf", move: false },
			});

			ok();
			await client.callTool({
				name: "update_file",
				arguments: { projectId, fileId: nodeId, parentId: folderId },
			});
			expect(lastRequest().body).toEqual({ move: true, parent_id: folderId });

			ok();
			await client.callTool({
				name: "update_file",
				arguments: { projectId, fileId: nodeId, parentId: null },
			});
			expect(lastRequest().body).toEqual({ move: true, parent_id: null });
		});

		it("rejects update_file with neither name nor parentId", async () => {
			const client = await connect(true);
			const result = await client.callTool({
				name: "update_file",
				arguments: { projectId, fileId: nodeId },
			});
			expect(result.isError).toBe(true);
			expect(fetchMock).not.toHaveBeenCalled();
		});

		it("trashes with DELETE on the node, never the permanent route", async () => {
			const client = await connect(true);
			fetchMock.mockResolvedValueOnce(new Response(null, { status: 204 }));
			const result = await client.callTool({
				name: "trash_file",
				arguments: { projectId, fileId: nodeId },
			});
			expect(result.isError).toBeFalsy();
			expect(lastRequest()).toEqual({
				url: `${base}/nodes/${nodeId}`,
				method: "DELETE",
				body: undefined,
			});
		});

		it("forces the delete of a task's folder that still has files only when told to", async () => {
			const client = await connect(true);
			fetchMock.mockResolvedValueOnce(new Response(null, { status: 204 }));
			const result = await client.callTool({
				name: "trash_file",
				arguments: { projectId, fileId: nodeId, force: true },
			});
			expect(result.isError).toBeFalsy();
			expect(lastRequest().url).toBe(`${base}/nodes/${nodeId}?force=true`);
		});

		it("warns that trash_file can delete permanently and points documents to move_doc", async () => {
			const client = await connect(true);
			const { tools } = await client.listTools();
			const trash = tools.find((t) => t.name === "trash_file");
			expect(trash?.annotations?.destructiveHint).toBe(true);
			expect(trash?.description).toMatch(/permanently/);
			expect(trash?.description).not.toMatch(/task_attachment/);
			expect(trash?.description).toMatch(/list_files/);
			expect(trash?.description).not.toMatch(/Reversible with/);
			const update = tools.find((t) => t.name === "update_file");
			expect(update?.description).toMatch(/move_doc/);
			expect(update?.description).toMatch(
				/only between the folders of the same task/,
			);
		});

		it("does not tell the agent a trash_file call went to the trash", async () => {
			const client = await connect(true);
			fetchMock.mockResolvedValueOnce(new Response(null, { status: 204 }));
			const result = await client.callTool({
				name: "trash_file",
				arguments: { projectId, fileId: nodeId },
			});
			const text = JSON.stringify(result.content);
			expect(text).not.toContain('\\"trashed\\":true');
			expect(text).toContain("permanently");
		});

		it("restores a trashed item and returns the node", async () => {
			const client = await connect(true);
			fetchMock.mockResolvedValueOnce(
				Response.json({ success: true, data: node }),
			);
			const result = await client.callTool({
				name: "restore_file",
				arguments: { projectId, fileId: nodeId },
			});
			expect(result.content).toEqual([
				{ type: "text", text: JSON.stringify(node) },
			]);
			expect(lastRequest().url).toBe(`${base}/nodes/${nodeId}/restore`);
			expect(lastRequest().method).toBe("POST");
		});

		it("lists trashed items one page at a time with the next offset", async () => {
			const client = await connect(true);
			fetchMock.mockResolvedValueOnce(
				Response.json({
					success: true,
					data: { items: [node], total_count: 3, offset: 1, has_more: true },
				}),
			);
			const result = await client.callTool({
				name: "list_trashed_files",
				arguments: { projectId, offset: 1, pageSize: 1 },
			});
			expect(result.content).toEqual([
				{
					type: "text",
					text: JSON.stringify({ items: [node], total: 3, nextOffset: 2 }),
				},
			]);
			expect(lastRequest()).toEqual({
				url: `${base}/trash?page_size=1&offset=1`,
				method: "GET",
				body: undefined,
			});
			const tool = (await client.listTools()).tools.find(
				(t) => t.name === "list_trashed_files",
			);
			expect(tool?.annotations?.readOnlyHint).toBe(true);
		});

		it("reports an API denial as a tool error", async () => {
			const client = await connect(true);
			fetchMock.mockResolvedValueOnce(
				Response.json({ error: "Missing docs:write" }, { status: 403 }),
			);
			const denied = await client.callTool({
				name: "trash_file",
				arguments: { projectId, fileId: nodeId },
			});
			expect(denied.isError).toBe(true);
			expect(JSON.stringify(denied.content)).toContain("Permission denied");
		});
	});

	describe("Files upload tools", () => {
		const projectId = "550e8400-e29b-41d4-a716-446655440000";
		const folderId = "550e8400-e29b-41d4-a716-446655440001";
		const fileId = "550e8400-e29b-41d4-a716-446655440002";
		const base = `http://paca.test/api/v1/projects/${projectId}/files/uploads`;

		function lastRequest() {
			const [url, init] = fetchMock.mock.calls.at(-1) as [string, RequestInit];
			return {
				url,
				method: init.method,
				body: init.body ? JSON.parse(init.body as string) : undefined,
			};
		}

		it("starts a single-part upload and returns the presigned URL", async () => {
			const client = await connect(true);
			const session = {
				file_id: fileId,
				is_multipart: false,
				upload_url: "https://storage.example.com/up?signature=fixture",
			};
			fetchMock.mockResolvedValueOnce(
				Response.json({ success: true, data: session }, { status: 201 }),
			);
			const result = await client.callTool({
				name: "start_file_upload",
				arguments: {
					projectId,
					name: "report.pdf",
					contentType: "application/pdf",
					size: 21,
					parentId: folderId,
				},
			});
			expect(result.isError).toBeFalsy();
			expect(result.content).toEqual([
				{ type: "text", text: JSON.stringify(session) },
			]);
			expect(lastRequest()).toEqual({
				url: `${base}/initiate`,
				method: "POST",
				body: {
					parent_id: folderId,
					file_name: "report.pdf",
					content_type: "application/pdf",
					file_size: 21,
				},
			});
		});

		it("starts in the root with parent_id null and returns multipart URLs", async () => {
			const client = await connect(true);
			const session = {
				file_id: fileId,
				is_multipart: true,
				multipart: {
					upload_id: "u1",
					parts: [{ part_number: 1, upload_url: "https://s/p1?sig=x" }],
				},
			};
			fetchMock.mockResolvedValueOnce(
				Response.json({ success: true, data: session }, { status: 201 }),
			);
			const result = await client.callTool({
				name: "start_file_upload",
				arguments: {
					projectId,
					name: "big.bin",
					contentType: "application/octet-stream",
					size: 6 * 1024 * 1024,
				},
			});
			expect(result.content).toEqual([
				{ type: "text", text: JSON.stringify(session) },
			]);
			expect(lastRequest().body.parent_id).toBeNull();
		});

		it.each([
			{ name: "", size: 1 },
			{ name: "a.txt", size: 0 },
			{ name: "a.txt", size: 1.5 },
		])("rejects start_file_upload with %j before any request", async (bad) => {
			const client = await connect(true);
			const result = await client.callTool({
				name: "start_file_upload",
				arguments: { projectId, contentType: "text/plain", ...bad },
			});
			expect(result.isError).toBe(true);
			expect(fetchMock).not.toHaveBeenCalled();
		});

		it("completes a single-part upload with just the file id", async () => {
			const client = await connect(true);
			const node = { id: fileId, name: "report.pdf", kind: "file" };
			fetchMock.mockResolvedValueOnce(
				Response.json({ success: true, data: node }, { status: 201 }),
			);
			const result = await client.callTool({
				name: "complete_file_upload",
				arguments: { projectId, fileId },
			});
			expect(result.content).toEqual([
				{ type: "text", text: JSON.stringify(node) },
			]);
			expect(lastRequest()).toEqual({
				url: `${base}/complete`,
				method: "POST",
				body: { file_id: fileId },
			});
		});

		it("completes a multipart upload with the upload id and part ETags", async () => {
			const client = await connect(true);
			fetchMock.mockResolvedValueOnce(
				Response.json({ success: true, data: { id: fileId } }, { status: 201 }),
			);
			await client.callTool({
				name: "complete_file_upload",
				arguments: {
					projectId,
					fileId,
					uploadId: "u1",
					parts: [
						{ partNumber: 1, etag: '"a"' },
						{ partNumber: 2, etag: '"b"' },
					],
				},
			});
			expect(lastRequest().body).toEqual({
				file_id: fileId,
				upload_id: "u1",
				parts: [
					{ part_number: 1, etag: '"a"' },
					{ part_number: 2, etag: '"b"' },
				],
			});
		});

		it.each([
			{ uploadId: "u1" },
			{ parts: [{ partNumber: 1, etag: "a" }] },
		])("rejects complete_file_upload with only half of %j", async (half) => {
			const client = await connect(true);
			const result = await client.callTool({
				name: "complete_file_upload",
				arguments: { projectId, fileId, ...half },
			});
			expect(result.isError).toBe(true);
			expect(fetchMock).not.toHaveBeenCalled();
		});

		it("tells the agent about expiry, Content-Type and part ETags", async () => {
			const client = await connect(true);
			const { tools } = await client.listTools();
			const start = tools.find((t) => t.name === "start_file_upload");
			expect(start?.description).toMatch(/1 hour/);
			expect(start?.description).toMatch(/Content-Type/);
			expect(start?.description).toMatch(/5 MiB/);
			expect(start?.description).toMatch(/ETag/);
			expect(start?.annotations?.destructiveHint).toBe(false);
			const done = tools.find((t) => t.name === "complete_file_upload");
			expect(done?.description).toMatch(/ETag/);
		});

		it("does not leak the presigned URL into an error", async () => {
			const client = await connect(true);
			fetchMock.mockResolvedValueOnce(
				Response.json({ error: "Missing docs:write" }, { status: 403 }),
			);
			const denied = await client.callTool({
				name: "complete_file_upload",
				arguments: { projectId, fileId },
			});
			expect(denied.isError).toBe(true);
			expect(JSON.stringify(denied.content)).not.toContain("signature");
		});
	});

	it("still lists local-only tools over stdio (remote unset)", async () => {
		const client = await connect(false);
		const { tools } = await client.listTools();
		expect(tools.map((t) => t.name)).toContain("pull_docs");
	});
});

describe("plugin tools in remote mode", () => {
	const fetchMock = vi.fn();

	beforeEach(() => {
		// A real plugin module, loaded the way production loads one, contributing
		// one tool.
		moduleSource.mockResolvedValue(
			`export default {
				tools: [{ name: "plugin_echo", description: "echo", inputSchema: { type: "object" } }],
				async handleToolCall() {
					return { content: [{ type: "text", text: "plugin ran" }] };
				},
			};`,
		);
		fetchMock.mockImplementation(
			async () =>
				new Response(
					JSON.stringify({
						success: true,
						data: {
							plugins: [
								{
									name: "com.example.echo",
									enabled: true,
									manifest: {
										mcp: {
											remoteEntryUrl: "/plugins-mcp/com.example.echo/mcp.js",
										},
									},
								},
							],
						},
					}),
					{ status: 200, headers: { "Content-Type": "application/json" } },
				),
		);
		vi.stubGlobal("fetch", fetchMock);
	});

	afterEach(() => {
		vi.unstubAllGlobals();
		fetchMock.mockReset();
		moduleSource.mockReset();
	});

	it("does not list plugin tools remotely", async () => {
		const client = await connect(true);
		const { tools } = await client.listTools();
		expect(tools.map((t) => t.name)).not.toContain("plugin_echo");
	});

	it("refuses a plugin tool call remotely without running plugin code", async () => {
		const client = await connect(true);
		const result = await client.callTool({
			name: "plugin_echo",
			arguments: {},
		});
		expect(result.isError).toBe(true);
		expect(JSON.stringify(result.content)).not.toContain("plugin ran");
	});

	it("still lists and runs plugin tools over stdio (remote unset)", async () => {
		const client = await connect(false);
		const { tools } = await client.listTools();
		expect(tools.map((t) => t.name)).toContain("plugin_echo");
		const result = await client.callTool({
			name: "plugin_echo",
			arguments: {},
		});
		expect(JSON.stringify(result.content)).toContain("plugin ran");
	});
});
