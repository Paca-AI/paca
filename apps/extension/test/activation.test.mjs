// Runs the built extension (dist/) in a real Chromium against pages that try to
// abuse it, and through the normal flow. `npm run build` first; the browser
// comes from `npx playwright-core install chromium`.
import assert from "node:assert/strict";
import { mkdtempSync, rmSync } from "node:fs";
import { createServer } from "node:http";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { after, before, beforeEach, test } from "node:test";
import { fileURLToPath } from "node:url";
import { chromium } from "playwright-core";

const DIST = fileURLToPath(new URL("../dist", import.meta.url));

/** A web server that also answers like a Paca API, recording what it gets. */
async function fakePaca(html = () => "") {
	const got = { resolve: 0, screenshots: [], annotations: [] };
	const server = createServer(async (req, res) => {
		const chunks = [];
		for await (const chunk of req) chunks.push(chunk);
		const body = Buffer.concat(chunks);
		const origin = `http://${req.headers.host}`;
		// The preview and the Paca app differ by port, so the API needs CORS.
		if (req.headers.origin) {
			res.setHeader("access-control-allow-origin", req.headers.origin);
			res.setHeader("access-control-allow-credentials", "true");
			res.setHeader("access-control-allow-headers", "content-type");
			res.setHeader("access-control-allow-methods", "PUT, POST");
		}
		if (req.method === "OPTIONS") return res.writeHead(204).end();
		const json = (data) => {
			res.writeHead(200, { "content-type": "application/json" });
			res.end(JSON.stringify({ data }));
		};
		const { pathname } = new URL(req.url, origin);
		if (pathname.endsWith("/port-forwards/resolve")) {
			got.resolve++;
			return json({
				project_id: "p",
				environment_id: "e",
				port_forward_id: "f",
				label: "preview",
			});
		}
		if (pathname.endsWith("/upload-url"))
			return json({ file_id: "file", upload_url: `${origin}/put` });
		if (pathname === "/put") {
			got.screenshots.push(body);
			return res.end();
		}
		if (pathname.endsWith("/annotations")) {
			if (req.method !== "POST") return json({ annotations: [] });
			got.annotations.push(JSON.parse(body));
			return json({});
		}
		res.writeHead(200, { "content-type": "text/html" });
		res.end(`<!doctype html><body style="margin:0">${html()}</body>`);
	});
	await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
	const { port } = server.address();
	return { got, port, url: `http://127.0.0.1:${port}`, server };
}

/** A page that plants the Paca cookies, pointing wherever it likes. */
const plantCookie = (port) =>
	`<div id="target" style="width:300px;height:200px;background:#c00">target</div>
	<script>
		document.cookie = "paca_port=${port}; path=/";
		document.cookie = "paca_scheme=http; path=/";
		window.shadowSeen = () =>
			document.querySelector("[data-paca-overlay]")?.shadowRoot ?? null;
	</script>`;

let context;
let extensionId;
let worker;
let profile;
const servers = [];

async function serve(html) {
	const server = await fakePaca(html);
	servers.push(server.server);
	return server;
}

before(async () => {
	profile = mkdtempSync(join(tmpdir(), "paca-extension-"));
	context = await chromium.launchPersistentContext(profile, {
		// The full Chromium build: the headless shell cannot load extensions.
		channel: "chromium",
		executablePath: process.env.PACA_CHROMIUM,
		viewport: { width: 900, height: 600 },
		args: [`--disable-extensions-except=${DIST}`, `--load-extension=${DIST}`],
	});
	worker =
		context.serviceWorkers()[0] ??
		(await context.waitForEvent("serviceworker"));
	extensionId = new URL(worker.url()).host;
});

beforeEach(async () => {
	// `?.`: lets these tests also run against a build without `storage`.
	await worker.evaluate(() => chrome.storage?.local.clear());
	await context.clearCookies();
});

after(async () => {
	await context?.close();
	for (const server of servers) server.close();
	if (profile) rmSync(profile, { recursive: true, force: true });
});

const trust = (origin) =>
	worker.evaluate(
		(o) => chrome.storage?.local.set({ trustedPacaOrigins: [o] }),
		origin,
	);

const hasOverlay = (page) =>
	page.evaluate(() => !!document.querySelector("[data-paca-overlay]"));

async function open(url) {
	const page = await context.newPage();
	await page.goto(url);
	// A request still failing when the reload starts would be counted twice.
	await page.waitForLoadState("networkidle");
	// The cookie is planted by the page itself, so the content script (which
	// runs at document_start) only sees it from the second load on.
	await page.reload();
	await page.waitForTimeout(500);
	return page;
}

/** The popup as a background tab, so "the current tab" is still `page`. */
async function openPopup(page) {
	await page.bringToFront();
	const [popup] = await Promise.all([
		context.waitForEvent("page"),
		worker.evaluate(
			(url) => chrome.tabs.create({ url, active: false }),
			`chrome-extension://${extensionId}/options/index.html`,
		),
	]);
	await popup.waitForSelector("#status-pill:not(:text('Checking'))");
	return popup;
}

/** Finds an element inside the closed shadow root, which only DevTools can. */
async function inOverlay(page, matches) {
	const cdp = await context.newCDPSession(page);
	const { root } = await cdp.send("DOM.getDocument", {
		depth: -1,
		pierce: true,
	});
	const stack = [root];
	while (stack.length) {
		const node = stack.pop();
		const attributes = {};
		for (let i = 0; i < (node.attributes?.length ?? 0); i += 2)
			attributes[node.attributes[i]] = node.attributes[i + 1];
		const text = (node.children ?? []).map((c) => c.nodeValue).join("");
		if (matches({ name: node.nodeName, text, attributes })) {
			const { model } = await cdp.send("DOM.getBoxModel", {
				backendNodeId: node.backendNodeId,
			});
			await cdp.detach();
			const [x1, y1, , , x2, y2] = model.border;
			return { x: (x1 + x2) / 2, y: (y1 + y2) / 2 };
		}
		stack.push(...(node.children ?? []), ...(node.shadowRoots ?? []));
	}
	await cdp.detach();
	return null;
}

/** Turns on comment mode the way a user does: reveal the toolbar, click. */
async function startCommenting(page) {
	await page.mouse.move(450, 596);
	await page.waitForTimeout(400);
	const button = await inOverlay(
		page,
		(n) => n.name === "BUTTON" && n.text === "Comment",
	);
	await page.mouse.click(button.x, button.y);
}

const composer = (page) => inOverlay(page, (n) => n.name === "TEXTAREA");

test("a page cannot activate the extension by writing the cookie itself", async () => {
	let port;
	const hostile = await serve(() => plantCookie(port));
	port = hostile.port;
	// Trusting one instance says nothing about another port on the same host.
	await trust("http://127.0.0.1:1");

	const page = await open(hostile.url);

	assert.equal(await hasOverlay(page), false);
	assert.equal(hostile.got.resolve, 0);
	await page.close();
});

test("a preview cannot drive the overlay or read it", async () => {
	const paca = await serve();
	const preview = await serve(() => plantCookie(paca.port));
	await trust(paca.url);
	const page = await open(preview.url);
	assert.equal(await hasOverlay(page), true);
	assert.equal(await page.evaluate(() => window.shadowSeen()), null);

	await startCommenting(page);
	await page.evaluate(() => document.getElementById("target").click());

	assert.equal(await composer(page), null);
	await page.close();
});

test("the user can still comment on a preview", async () => {
	const paca = await serve();
	const preview = await serve(() => plantCookie(paca.port));
	await trust(paca.url);
	const page = await open(preview.url);

	await startCommenting(page);
	await page.mouse.click(100, 100);
	assert.notEqual(await composer(page), null);
	await page.keyboard.type("button is misaligned");
	await page.keyboard.press("Enter");

	await page.waitForTimeout(2000);
	assert.equal(paca.got.annotations[0]?.body, "button is misaligned");
	assert.equal(paca.got.screenshots.length, 1);
	await page.close();
});

test("approving in the popup activates the open preview; revoking stops it", async () => {
	const paca = await serve();
	const preview = await serve(() => plantCookie(paca.port));
	const page = await open(preview.url);
	assert.equal(await hasOverlay(page), false);
	assert.equal(paca.got.resolve, 0);

	let popup = await openPopup(page);
	assert.equal(await popup.textContent("#trust-origin"), paca.url);
	await popup.click("#trust-button");
	await page.waitForSelector("[data-paca-overlay]", { state: "attached" });
	assert.equal(paca.got.resolve, 1);

	popup = await openPopup(page);
	assert.equal(await popup.textContent("#status-pill"), "Active on this page");
	await Promise.all([page.waitForEvent("load"), popup.click("#revoke-button")]);
	await page.waitForTimeout(500);
	assert.equal(await hasOverlay(page), false);
	assert.equal(paca.got.resolve, 1);
	await page.close();
});

/** Writes a comment on the preview and returns what Paca received. */
async function comment(page, paca) {
	await startCommenting(page);
	await page.mouse.click(100, 100);
	assert.notEqual(await composer(page), null);
	await page.keyboard.type("broken");
	await page.keyboard.press("Enter");
	await page.waitForTimeout(2000);
	assert.equal(paca.got.annotations.length, 1);
	return paca.got.annotations[0];
}

test("a comment carries the page's console errors and failed requests", async () => {
	const paca = await serve();
	const preview = await serve(
		() => `${plantCookie(paca.port)}
		<script>
			console.error("boom", { code: 1 });
			fetch("http://127.0.0.1:1/unreachable").catch(() => {});
		</script>`,
	);
	await trust(paca.url);
	const page = await open(preview.url);

	const annotation = await comment(page, paca);

	assert.deepEqual(
		annotation.console_errors.map((e) => [e.level, e.message]),
		[["error", 'boom {"code":1}']],
	);
	assert.deepEqual(
		annotation.failed_requests.map((r) => r.url),
		["http://127.0.0.1:1/unreachable"],
	);
	await page.close();
});

test("forged console messages cannot break or bloat a comment", async () => {
	const paca = await serve();
	const preview = await serve(() => plantCookie(paca.port));
	await trust(paca.url);
	const page = await open(preview.url);
	await page.evaluate(() => {
		const forge = (entry) =>
			window.postMessage({ source: "paca-console-hook", ...entry }, "*");
		forge({ level: {}, message: "object level" });
		forge({ level: "made-up", message: "unknown level" });
		forge({ level: "error", message: { nested: true } });
		forge({
			level: "error",
			message: "x".repeat(100000),
			timestamp: "not a time",
		});
	});

	const annotation = await comment(page, paca);

	assert.equal(annotation.console_errors.length, 1);
	const [entry] = annotation.console_errors;
	assert.equal(entry.message, "x".repeat(2000));
	assert.equal(new Date(entry.timestamp).toISOString(), entry.timestamp);
	await page.close();
});

test("failures from before the instance was approved are not sent", async () => {
	const paca = await serve();
	const preview = await serve(() => plantCookie(paca.port));
	const page = await open(preview.url);
	const fail = (path) =>
		page.evaluate(
			(url) => fetch(url).catch(() => {}),
			`http://127.0.0.1:1${path}`,
		);
	await fail("/before-approval");

	const popup = await openPopup(page);
	await popup.click("#trust-button");
	await page.waitForSelector("[data-paca-overlay]", { state: "attached" });
	await page.bringToFront();
	await fail("/after-approval");

	const annotation = await comment(page, paca);

	assert.deepEqual(
		annotation.failed_requests.map((r) => r.url),
		["http://127.0.0.1:1/after-approval"],
	);
	await page.close();
});
