// Previewing an uploaded file must never run anything the file carries, or
// fetch from wherever the file says. The hostile files only set `__pacaXss`
// and only point at attacker.invalid.

import path from "node:path";
import { expect, type Page, test } from "@playwright/test";
import {
	authRequest,
	BASE_URL,
	cleanupProjectsByPrefix,
	createProject,
	newRunId,
	signIn,
} from "../helpers/e2e-api";

const TEST_PREFIX = "E2E_PREVIEWXSS_";
const RUN_ID = newRunId();
const FIXTURES = path.resolve(
	__dirname,
	"../../../web/src/components/files/__fixtures__",
);

/** The frame (the page itself included) that shows the text, if any. */
async function frameShowing(page: Page, text: string) {
	for (const frame of page.frames()) {
		const found = frame.getByText(text);
		if (await found.count().catch(() => 0)) return frame;
	}
	return null;
}

const flags = (page: Page) =>
	Promise.all(
		page
			.frames()
			.map((frame) =>
				frame
					.evaluate(
						() => (window as Window & { __pacaXss?: string }).__pacaXss ?? null,
					)
					.catch(() => null),
			),
	);

const CASES = [
	{ file: "hostile.msg", shows: "message body", clicks: "a link" },
	{
		file: "hostile.docx",
		shows: "Open the appendix",
		clicks: "Open the appendix",
	},
	{ file: "hostile.md", shows: "Release notes", clicks: "a link" },
	{
		file: "hostile.mobi",
		shows: "a link in the book",
		clicks: "a link in the book",
	},
	{
		file: "hostile.epub",
		shows: "a link in the chapter",
		clicks: "a link in the chapter",
	},
	// The grid is painted on a canvas: its sheet tab shows the file was read.
	{ file: "hostile.xlsx", shows: "Budget", clicks: undefined },
	{
		file: "hostile.pptx",
		shows: "a link on the slide",
		clicks: "a link on the slide",
	},
	{
		file: "hostile.zip",
		shows: "page.html",
		clicks: "page.html",
		opens: "Page in the archive",
	},
	{ file: "hostile.svg", shows: undefined, clicks: undefined },
	{ file: "hostile.html", shows: "Web page body", clicks: undefined },
];

test.describe("File preview of hostile files", () => {
	let projectId: string;

	test.beforeEach(async ({ page, request }, testInfo) => {
		await authRequest(request);
		projectId = await createProject(
			request,
			`${TEST_PREFIX}${RUN_ID}_${testInfo.line}_${testInfo.title.slice(0, 16)}_${testInfo.retry}`,
		);
		await signIn(page);
		await page.goto(`${BASE_URL}/projects/${projectId}/files`);
		await expect(page.locator("[data-file-id]").first()).toBeVisible({
			timeout: 30_000,
		});
	});
	test.afterAll(async ({ request }) => {
		await cleanupProjectsByPrefix(request, `${TEST_PREFIX}${RUN_ID}`);
	});

	for (const { file, shows, clicks, opens } of CASES) {
		test(`${file} is inert`, async ({ page }) => {
			const calledOut: string[] = [];
			page.context().on("request", (request) => {
				if (request.url().includes("attacker.invalid")) {
					calledOut.push(request.url());
				}
			});

			await page
				.locator('input[type="file"]:not([webkitdirectory])')
				.setInputFiles(path.join(FIXTURES, file));
			const item = page
				.locator("[data-file-id]")
				.filter({ hasText: file })
				.first();
			await expect(item).toBeVisible({ timeout: 30_000 });
			await item.dblclick();
			const dialog = page.getByRole("dialog", { name: file });
			await expect(dialog).toBeVisible();

			if (shows) {
				await expect
					.poll(() => frameShowing(page, shows), { timeout: 30_000 })
					.not.toBeNull();
			}
			if (clicks) {
				// On a phone the EPUB reader's contents lie over the page.
				const contents = dialog.locator(".epub-toc");
				const width = page.viewportSize()?.width ?? 1280;
				if (width <= 720 && (await contents.isVisible())) {
					await dialog.locator(".epub-toolbar button.active").click();
					await expect(contents).toBeHidden();
				}
				const frame = await frameShowing(page, clicks);
				await frame?.getByText(clicks).last().click();
			}
			if (opens) {
				await expect
					.poll(() => frameShowing(page, opens), { timeout: 30_000 })
					.not.toBeNull();
			}
			// Gives an injected handler or script the time to run.
			await page.waitForTimeout(2_000);

			expect((await flags(page)).filter(Boolean)).toEqual([]);
			expect(calledOut).toEqual([]);
			expect(page.context().pages()).toHaveLength(1);
			// Still the app, still showing this file.
			await expect(dialog).toBeVisible();
			// The file's own styles must not restyle the app around it.
			await expect(dialog.getByRole("heading", { name: file })).toBeVisible();
		});
	}
});
