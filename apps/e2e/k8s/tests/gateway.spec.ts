import { expect, test } from "@playwright/test";
import {
	API_URL,
	authRequest,
	BASE_URL,
	cleanupProjectsByPrefix,
	createProject,
	newRunId,
	signIn,
} from "../../tests/helpers/e2e-api";

const PREFIX = "E2E_K8SGW_";

test.afterAll(async ({ request }) => {
	await cleanupProjectsByPrefix(request, PREFIX);
});

test("routes the API and the web app", async ({ request }) => {
	expect((await request.get("/api/healthz")).ok()).toBeTruthy();

	// A client-side route has to fall back to the SPA's index.html.
	const page = await request.get("/projects");
	expect(page.ok()).toBeTruthy();
	expect(page.headers()["content-type"]).toContain("text/html");
});

test("routes the realtime handshake", async ({ request }) => {
	const response = await request.get("/ws/socket.io/?EIO=4&transport=polling");
	expect(response.ok()).toBeTruthy();
	expect(await response.text()).toContain('"sid"');
});

test("routes remote MCP and its OAuth discovery", async ({ request }) => {
	const discovery = await request.get(
		"/.well-known/oauth-protected-resource/mcp",
	);
	expect(discovery.ok()).toBeTruthy();
	expect((await discovery.json()).resource).toBe(`${BASE_URL}/mcp`);

	// Without a token the MCP server itself refuses, which proves the route.
	const mcp = await request.post("/mcp", { data: {} });
	expect(mcp.status()).toBe(401);
});

test("a file uploads to and downloads from RustFS through /storage", async ({
	request,
}) => {
	await authRequest(request);
	const projectId = await createProject(request, `${PREFIX}${newRunId()}`);
	const task = await request.post(`${API_URL}/projects/${projectId}/tasks`, {
		data: { title: "attachment" },
	});
	expect(task.ok()).toBeTruthy();
	const base = `${API_URL}/projects/${projectId}/tasks/${(await task.json()).data.id}/attachments`;

	const content = Buffer.from("stored through the gateway");
	const initiated = await request.post(`${base}/initiate-upload`, {
		data: {
			file_name: "k8s.txt",
			content_type: "text/plain",
			file_size: content.length,
		},
	});
	expect(initiated.ok()).toBeTruthy();
	const session = (await initiated.json()).data;
	expect(session.upload_url).toContain(`${BASE_URL}/storage/`);

	const put = await request.put(session.upload_url, {
		headers: { "Content-Type": "text/plain" },
		data: content,
	});
	expect(put.ok()).toBeTruthy();
	const completed = await request.post(`${base}/complete-upload`, {
		data: { file_id: session.file_id },
	});
	expect(completed.ok()).toBeTruthy();
	const attachmentId = (await completed.json()).data.id;

	const link = await request.get(`${base}/${attachmentId}/download-url`);
	expect(link.ok()).toBeTruthy();
	const download = await request.get((await link.json()).data.url);
	expect(download.ok()).toBeTruthy();
	expect(await download.body()).toEqual(content);
});

test("the admin can sign in", async ({ page }) => {
	await signIn(page);
});
