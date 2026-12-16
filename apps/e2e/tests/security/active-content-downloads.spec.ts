// spec: GHSA-6cw3-9qj7-7ch6 (stored XSS via attachments served inline)
// seed: tests/seed.spec.ts
//
// Files a project member uploads (task attachments, document files) are
// served from the same origin as the app under /storage. HTML/SVG/XML/JS/CSS
// must therefore always be a download, never rendered, whatever the uploader
// declared and whatever the caller asked for. Ordinary files stay inline.

import { type APIRequestContext, expect, test } from "@playwright/test";
import {
	API_URL,
	authRequest,
	cleanupProjectsByPrefix,
	createProject,
	newRunId,
	signIn,
} from "../helpers/e2e-api";

const TEST_PREFIX = "E2E_XSSDL_";
const RUN_ID = newRunId();

const SCRIPT = "<script>document.title='pwned'</script>";
const SAMPLES = [
	{
		label: "html",
		name: "report.html",
		type: "text/html",
		body: `<!doctype html>${SCRIPT}`,
		active: true,
	},
	{
		label: "svg",
		name: "diagram.svg",
		type: "image/svg+xml",
		body: `<svg xmlns="http://www.w3.org/2000/svg">${SCRIPT}</svg>`,
		active: true,
	},
	{
		label: "html declared as text/plain",
		name: "notes.html",
		type: "text/plain",
		body: `<!doctype html>${SCRIPT}`,
		active: true,
	},
	{
		label: "svg declared as png",
		name: "image.png",
		type: "image/svg+xml",
		body: `<svg xmlns="http://www.w3.org/2000/svg">${SCRIPT}</svg>`,
		active: true,
	},
	{
		label: "text",
		name: "plain.txt",
		type: "text/plain",
		body: "just text",
		active: false,
	},
] as const;

async function putAndComplete(
	request: APIRequestContext,
	base: string,
	sample: (typeof SAMPLES)[number],
): Promise<string> {
	const init = await request.post(`${base}/initiate-upload`, {
		data: {
			file_name: sample.name,
			content_type: sample.type,
			file_size: Buffer.byteLength(sample.body),
		},
	});
	expect(init.ok()).toBeTruthy();
	const session = (await init.json()).data as {
		file_id: string;
		upload_url: string;
	};
	const put = await request.put(session.upload_url, {
		data: sample.body,
		headers: { "Content-Type": sample.type },
	});
	expect(put.ok()).toBeTruthy();
	const done = await request.post(`${base}/complete-upload`, {
		data: { file_id: session.file_id },
	});
	expect(done.ok()).toBeTruthy();
	// Task attachments return the attachment record (its id is what the
	// download-url route takes); doc files are addressed by file id.
	const record = (await done.json()).data as { id?: string };
	return base.includes("/attachments")
		? (record.id as string)
		: session.file_id;
}

async function expectDisposition(
	request: APIRequestContext,
	url: string,
	sample: (typeof SAMPLES)[number],
) {
	const res = await request.get(url);
	expect(res.ok()).toBeTruthy();
	const cd = res.headers()["content-disposition"] ?? "";
	if (sample.active) {
		expect(cd).toMatch(/^attachment/i);
		expect(cd).toContain(sample.name);
	} else {
		expect(cd).not.toMatch(/^attachment/i);
	}
}

test.describe("Active content is never served inline", () => {
	let projectId: string;
	let taskId: string;
	let docId: string;

	test.beforeEach(async ({ request }) => {
		await cleanupProjectsByPrefix(request, TEST_PREFIX);
		await authRequest(request);
		projectId = await createProject(request, `${TEST_PREFIX}${RUN_ID}`);
		const task = await request.post(`${API_URL}/projects/${projectId}/tasks`, {
			data: { title: "xss task" },
		});
		expect(task.ok()).toBeTruthy();
		taskId = (await task.json()).data.id as string;
		const doc = await request.post(`${API_URL}/projects/${projectId}/docs`, {
			data: { title: "xss doc" },
		});
		expect(doc.ok()).toBeTruthy();
		docId = (await doc.json()).data.id as string;
	});

	test.afterEach(async ({ request }) => {
		await cleanupProjectsByPrefix(request, TEST_PREFIX);
	});

	for (const sample of SAMPLES) {
		test(`task attachment (${sample.label}) ${sample.active ? "is forced to download" : "stays inline"}`, async ({
			request,
		}) => {
			const base = `${API_URL}/projects/${projectId}/tasks/${taskId}/attachments`;
			const attId = await putAndComplete(request, base, sample);

			// Both with and without ?download=true.
			for (const q of ["", "?download=true"]) {
				const r = await request.get(`${base}/${attId}/download-url${q}`);
				expect(r.ok()).toBeTruthy();
				const url = (await r.json()).data.url as string;
				if (q === "") await expectDisposition(request, url, sample);
				else
					expect(
						(await request.get(url)).headers()["content-disposition"],
					).toMatch(/^attachment/i);
			}
		});

		test(`doc file (${sample.label}) ${sample.active ? "is forced to download" : "stays inline"}`, async ({
			request,
		}) => {
			const base = `${API_URL}/projects/${projectId}/docs/${docId}/files`;
			const fileId = await putAndComplete(request, base, sample);
			const r = await request.get(`${base}/${fileId}/download-url`);
			expect(r.ok()).toBeTruthy();
			await expectDisposition(
				request,
				(await r.json()).data.url as string,
				sample,
			);
		});
	}

	test("opening an uploaded HTML file in the browser downloads it and runs no script", async ({
		page,
		request,
	}) => {
		const base = `${API_URL}/projects/${projectId}/docs/${docId}/files`;
		const fileId = await putAndComplete(request, base, SAMPLES[0]);
		const r = await request.get(`${base}/${fileId}/download-url`);
		const url = (await r.json()).data.url as string;

		await signIn(page);
		const [download] = await Promise.all([
			page.waitForEvent("download"),
			page.evaluate((u) => {
				window.location.href = u;
			}, url),
		]);
		expect(download.suggestedFilename()).toBe("report.html");
		// The page stayed on the app: the planted script did not replace it.
		expect(await page.title()).not.toBe("pwned");
	});
});
