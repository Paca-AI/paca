// spec: features/projects/environment-terminal.feature
// seed: tests/seed.spec.ts
//
// The stack may not be able to launch a sandbox, so the environment's status,
// the terminal ticket and the shell behind the WebSocket are stubbed. The
// terminal, its stylesheet and its frame protocol are the real ones.

import { expect, test } from "@playwright/test";
import {
	authRequest,
	BASE_URL,
	cleanupProjectsByPrefix,
	createProject,
	newRunId,
	signIn,
} from "../helpers/e2e-api";
import {
	cleanupEnvironmentsInProjectsByPrefix,
	createEnvironment,
} from "../helpers/environments";

const PREFIX = "E2E_TERM_";
const RUN_ID = newRunId();
const FRAME_DATA = 0x01;
const FRAME_RESIZE = 0x02;

test.afterAll(async ({ request }) => {
	// Cleanup first waits for provisioning to settle, up to 30s on its own.
	test.setTimeout(90_000);
	await cleanupEnvironmentsInProjectsByPrefix(request, PREFIX);
	await cleanupProjectsByPrefix(request, PREFIX);
});

test("shell output is drawn and typing reaches the shell", async ({
	page,
	request,
	isMobile,
}) => {
	await authRequest(request);
	const projectId = await createProject(request, `${PREFIX}PROJECT_${RUN_ID}`);
	const env = await createEnvironment(request, projectId, `${PREFIX}${RUN_ID}`);

	await page.route(`**/environments/${env.id}`, async (route) => {
		const response = await route.fetch();
		const body = await response.json();
		body.data.status = "running";
		await route.fulfill({ response, json: body });
	});
	await page.route(`**/environments/${env.id}/terminal-ticket`, (route) =>
		route.fulfill({
			json: {
				success: true,
				data: { ws_url: `/environments/${env.id}/terminal/ws` },
			},
		}),
	);

	let typed = "";
	const sizes: { rows: number; cols: number }[] = [];
	await page.routeWebSocket(/\/terminal\/ws$/, (ws) => {
		const print = (text: string) =>
			ws.send(
				Buffer.concat([Buffer.from([FRAME_DATA]), Buffer.from(text, "utf8")]),
			);
		ws.onMessage((message) => {
			const frame = Buffer.from(message);
			if (frame[0] === FRAME_RESIZE) {
				sizes.push({
					rows: frame.readUInt16BE(1),
					cols: frame.readUInt16BE(3),
				});
				if (sizes.length === 1) print("paca@e2e:~$ ");
				return;
			}
			const data = frame.subarray(1).toString("utf8");
			typed += data;
			print(data === "\r" ? "\r\nhello-from-shell\r\npaca@e2e:~$ " : data);
		});
	});

	await signIn(page);
	await page.goto(
		`${BASE_URL}/projects/${projectId}/environments/${env.id}/terminal`,
	);

	await expect(page.getByText("Connected", { exact: true })).toBeVisible();
	const screen = page.locator(".xterm-rows");
	await expect(screen).toContainText("paca@e2e:~$");
	// The terminal's stylesheet loaded: its input box is kept off screen.
	await expect(page.locator(".xterm-helpers")).toHaveCSS(
		"position",
		"absolute",
	);
	// The terminal takes the size of its page, not xterm's default 80x24: wider
	// on a desktop, narrower on a phone.
	if (isMobile) {
		await expect.poll(() => sizes.at(-1)?.cols ?? 80).toBeLessThan(80);
		expect(sizes.at(-1)?.cols).toBeGreaterThan(20);
	} else {
		await expect.poll(() => sizes.at(-1)?.cols ?? 0).toBeGreaterThan(80);
	}
	expect(sizes.at(-1)?.rows).toBeGreaterThan(20);

	await page.locator(".xterm-screen").click();
	await page.keyboard.type("echo hi");
	await page.keyboard.press("Enter");
	await expect.poll(() => typed).toBe("echo hi\r");
	await expect(screen).toContainText("echo hi");
	await expect(screen).toContainText("hello-from-shell");

	const wide = sizes.at(-1)?.cols ?? 0;
	// Narrower than now: a phone's screen is already below 700.
	await page.setViewportSize({
		width: Math.min(
			700,
			Math.round((page.viewportSize()?.width ?? 1280) * 0.7),
		),
		height: 600,
	});
	await expect.poll(() => sizes.at(-1)?.cols).toBeLessThan(wide);
});
