// spec: Paca-AI/paca#747 PR 6 — MCP edit_doc against the real API.
//
// API only (the `request` fixture, no page): runs the MCP server's own
// edit_doc code with an API key, then checks that the nine blocks the edit
// did not touch are stored exactly as before. Also reads and edits a document
// whose table mentions someone.
//
// The MCP code is loaded from its build (apps/mcp/build: run `bun install`
// and `bun run build` in apps/mcp first) with a native import(): Playwright
// compiles specs to CommonJS, and BlockNote's CommonJS build cannot load
// its ESM-only dependencies, so importing apps/mcp/src does not work.

import fs from "node:fs";
import path from "node:path";
import { pathToFileURL } from "node:url";
import { expect, test } from "@playwright/test";
import {
	API_URL,
	authRequest,
	BASE_URL,
	createProject,
	newRunId,
} from "../helpers/e2e-api";

const PREFIX = "E2E_MCPEDIT_";
const MCP_BUILD = path.resolve(__dirname, "../../../mcp/build");

// Kept out of Playwright's transform, which would turn import() into require().
const nativeImport = new Function("p", "return import(p)") as (
	p: string,
	// biome-ignore lint/suspicious/noExplicitAny: an untyped built module.
) => Promise<any>;
const loadMcp = async (file: string) => {
	const full = path.join(MCP_BUILD, file);
	if (!fs.existsSync(full)) {
		throw new Error(
			`${full} is missing: run "bun install --frozen-lockfile && bun run build" in apps/mcp first.`,
		);
	}
	return nativeImport(pathToFileURL(full).href);
};

const text = (t: string, styles: Record<string, boolean> = {}) => ({
	type: "text",
	text: t,
	styles,
});
const props = {
	textColor: "default",
	backgroundColor: "default",
	textAlignment: "left",
};

/** The ids the ten blocks are created with (the API keeps ids as sent). */
const IDS = Array.from({ length: 10 }, (_, i) => `mcp-edit-b${i}`);

/** Ten blocks of the kinds people write: headings, styled text, lists, code. */
function tenBlocks() {
	return [
		{
			type: "heading",
			props: { ...props, level: 1, isToggleable: false },
			content: [text("Release plan")],
			children: [],
		},
		{
			type: "paragraph",
			props: { ...props, textColor: "red" },
			content: [
				text("Intro with "),
				text("bold", { bold: true }),
				text(" text."),
			],
			children: [],
		},
		{
			type: "heading",
			props: { ...props, level: 2, isToggleable: false },
			content: [text("Steps")],
			children: [],
		},
		{
			type: "numberedListItem",
			props,
			content: [text("Build the image")],
			children: [],
		},
		{
			type: "numberedListItem",
			props,
			content: [text("Push the image")],
			children: [],
		},
		{
			type: "checkListItem",
			props: { ...props, checked: true },
			content: [text("tag release")],
			children: [],
		},
		{
			type: "codeBlock",
			props: { language: "bash" },
			content: [text("# not a heading\nmake deploy")],
			children: [],
		},
		{
			type: "quote",
			props: { textColor: "default", backgroundColor: "default" },
			content: [text("Careful with prod.", { italic: true })],
			children: [],
		},
		{
			type: "heading",
			props: { ...props, level: 2, isToggleable: false },
			content: [text("Rollback")],
			children: [],
		},
		{
			type: "paragraph",
			props,
			content: [text("Run the previous tag.")],
			children: [],
		},
	].map((b, i) => ({ id: IDS[i], ...b }));
}

test.describe("MCP edit_doc", () => {
	for (const by of ["docId", "path"] as const) {
		test(`changing one line by ${by} leaves the nine other stored blocks identical`, async ({
			request,
		}) => {
			const { PacaAPIClient, PacaAPIDocClient, PacaAPIExtendedClient } =
				await loadMcp("api/index.js");
			const { handleFilesystemDocTool } = await loadMcp(
				"tools/filesystem-doc-tools.js",
			);
			const run = newRunId();
			const title = `${PREFIX}${by}_${run}`;
			await authRequest(request);
			const projectId = await createProject(request, title);
			const keyRes = await request.post(`${API_URL}/users/me/api-keys`, {
				data: { name: title },
			});
			expect(keyRes.ok()).toBeTruthy();
			const key = (await keyRes.json()).data as { id: string; key: string };

			try {
				const created = await request.post(
					`${API_URL}/projects/${projectId}/docs`,
					{ data: { title, content: tenBlocks() } },
				);
				expect(created.ok()).toBeTruthy();
				const docId = (await created.json()).data.id as string;
				const readBlocks = async () => {
					const res = await request.get(
						`${API_URL}/projects/${projectId}/docs/${docId}`,
					);
					expect(res.ok()).toBeTruthy();
					return (await res.json()).data.content as Array<{ id: string }>;
				};
				const beforeBlocks = await readBlocks();
				const before = beforeBlocks.map((b) => JSON.stringify(b));
				expect(beforeBlocks.map((b) => b.id)).toEqual(IDS);

				const config = { baseURL: BASE_URL, apiKey: key.key };
				// By path, edit_doc reads through the by-path route and sends
				// that response's ETag as If-Match; a rejected If-Match would
				// fail twice (412, retry, 412) and end in a tool error.
				const result = await handleFilesystemDocTool(
					"edit_doc",
					{
						projectId,
						...(by === "docId" ? { docId } : { path: title }),
						old_string: "Push the image",
						new_string: "Push the tag",
						note: `e2e: one-line edit by ${by}`,
					},
					new PacaAPIClient(config),
					new PacaAPIDocClient(config),
					new PacaAPIExtendedClient(config),
				);
				expect(result.isError, result.content?.[0]?.text).toBeFalsy();

				const afterBlocks = await readBlocks();
				const after = afterBlocks.map((b) => JSON.stringify(b));
				// Every id unchanged, the edited block's included.
				expect(afterBlocks.map((b) => b.id)).toEqual(IDS);
				for (let i = 0; i < 10; i++) {
					if (i === 4) {
						expect(after[i]).toContain("Push the tag");
						continue;
					}
					expect(after[i], `block ${i}`).toBe(before[i]);
				}
			} finally {
				await request.delete(`${API_URL}/users/me/api-keys/${key.id}`);
				await request.delete(`${API_URL}/projects/${projectId}`);
			}
		});
	}

	test("a document with a mention in a table cell can be read, and an edit next to the table leaves it as stored", async ({
		request,
	}) => {
		const { PacaAPIClient, PacaAPIDocClient, PacaAPIExtendedClient } =
			await loadMcp("api/index.js");
		const { handleFilesystemDocTool } = await loadMcp(
			"tools/filesystem-doc-tools.js",
		);
		const title = `${PREFIX}table_${newRunId()}`;
		await authRequest(request);
		const projectId = await createProject(request, title);
		const keyRes = await request.post(`${API_URL}/users/me/api-keys`, {
			data: { name: title },
		});
		expect(keyRes.ok()).toBeTruthy();
		const key = (await keyRes.json()).data as { id: string; key: string };

		try {
			const cell = (content: unknown[]) => ({
				type: "tableCell",
				props: { ...props, colspan: 1, rowspan: 1 },
				content,
			});
			const created = await request.post(
				`${API_URL}/projects/${projectId}/docs`,
				{
					data: {
						title,
						content: [
							{
								id: "mcp-table-b0",
								type: "table",
								props: { textColor: "default" },
								content: {
									type: "tableContent",
									columnWidths: [null, null],
									headerRows: 1,
									rows: [
										{ cells: [cell([text("Area")]), cell([text("Owner")])] },
										{
											cells: [
												cell([text("Billing")]),
												cell([
													{
														type: "teamMention",
														props: { id: "u1", name: "Ann", avatar: "" },
													},
												]),
											],
										},
									],
								},
								children: [],
							},
							{
								id: "mcp-table-b1",
								type: "paragraph",
								props,
								content: [text("Ask before Friday.")],
								children: [],
							},
						],
					},
				},
			);
			expect(created.ok()).toBeTruthy();
			const docId = (await created.json()).data.id as string;
			const readBlocks = async () => {
				const res = await request.get(
					`${API_URL}/projects/${projectId}/docs/${docId}`,
				);
				expect(res.ok()).toBeTruthy();
				return (await res.json()).data.content as unknown[];
			};
			const before = await readBlocks();

			const config = { baseURL: BASE_URL, apiKey: key.key };
			const call = (tool: string, args: Record<string, unknown>) =>
				handleFilesystemDocTool(
					tool,
					{ projectId, docId, ...args },
					new PacaAPIClient(config),
					new PacaAPIDocClient(config),
					new PacaAPIExtendedClient(config),
				);

			const read = await call("read_doc", {});
			expect(read.isError, read.content?.[0]?.text).toBeFalsy();
			expect(read.content[0].text).toMatch(/Billing\s*\|\s*@Ann \(id: u1\)/);

			const edited = await call("edit_doc", {
				old_string: "Friday",
				new_string: "Monday",
			});
			expect(edited.isError, edited.content?.[0]?.text).toBeFalsy();
			const after = await readBlocks();
			expect(JSON.stringify(after[1])).toContain("Ask before Monday.");
			expect(JSON.stringify(after[0])).toBe(JSON.stringify(before[0]));
		} finally {
			await request.delete(`${API_URL}/users/me/api-keys/${key.id}`);
			await request.delete(`${API_URL}/projects/${projectId}`);
		}
	});
});
