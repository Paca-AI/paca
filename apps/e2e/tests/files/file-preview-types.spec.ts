// One file of each family the preview handles opens and shows its content.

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

const TEST_PREFIX = "E2E_PREVIEWTYPES_";
const RUN_ID = newRunId();
const FIXTURES = path.resolve(
	__dirname,
	"../../../web/src/components/files/__fixtures__",
);

const text = (name: string, content: string) => ({
	name,
	mimeType: "application/octet-stream",
	buffer: Buffer.from(content),
});

/** A one-page PDF that says "Hello PDF". */
function pdf() {
	const stream = "BT /F1 24 Tf 40 100 Td (Hello PDF) Tj ET";
	const objects = [
		"<</Type/Catalog/Pages 2 0 R>>",
		"<</Type/Pages/Kids[3 0 R]/Count 1>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 300 200]/Contents 4 0 R/Resources<</Font<</F1 5 0 R>>>>>>",
		`<</Length ${stream.length}>>stream\n${stream}\nendstream`,
		"<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>",
	];
	let body = "%PDF-1.4\n";
	const offsets = objects.map((object, i) => {
		const offset = body.length;
		body += `${i + 1} 0 obj${object}endobj\n`;
		return offset;
	});
	const xref = body.length;
	body += `xref\n0 ${objects.length + 1}\n0000000000 65535 f \n`;
	for (const offset of offsets) {
		body += `${String(offset).padStart(10, "0")} 00000 n \n`;
	}
	body += `trailer<</Size ${objects.length + 1}/Root 1 0 R>>\nstartxref\n${xref}\n%%EOF`;
	return text("page.pdf", body);
}

const DXF = [
	...["0", "SECTION", "2", "ENTITIES", "0", "LINE", "8", "0"],
	...["10", "0", "20", "0", "11", "10", "21", "10"],
	...["0", "ENDSEC", "0", "EOF"],
].join("\n");

async function preview(
	page: Page,
	file: string | ReturnType<typeof text>,
	name: string,
) {
	await page
		.locator('input[type="file"]:not([webkitdirectory])')
		.setInputFiles(file);
	const item = page.locator("[data-file-id]").filter({ hasText: name }).first();
	await expect(item).toBeVisible({ timeout: 30_000 });
	await item.dblclick();
	return page.getByRole("dialog", { name });
}

async function showsText(page: Page, expected: string) {
	await expect
		.poll(
			async () => {
				for (const frame of page.frames()) {
					if (
						await frame
							.getByText(expected)
							.count()
							.catch(() => 0)
					) {
						return true;
					}
				}
				return false;
			},
			{ timeout: 30_000 },
		)
		.toBe(true);
}

test.describe("File preview types", () => {
	test.beforeEach(async ({ page, request }, testInfo) => {
		await authRequest(request);
		const projectId = await createProject(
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

	for (const [name, file, shows] of [
		["notes.txt", text("notes.txt", "plain words"), "plain words"],
		[
			"clip.srt",
			text("clip.srt", "1\n00:00:01,000 --> 00:00:02,000\nA subtitle line\n"),
			"A subtitle line",
		],
		[
			"data.csv",
			text("data.csv", "city,country\nHanoi,Vietnam\n"),
			"2 rows, 2 columns",
		],
		["page.pdf", pdf(), "Hello PDF"],
		["hostile.docx", path.join(FIXTURES, "hostile.docx"), "Quarterly report"],
		["hostile.msg", path.join(FIXTURES, "hostile.msg"), "Quarterly report"],
		[
			"hostile.mobi",
			path.join(FIXTURES, "hostile.mobi"),
			"Chapter one of the book",
		],
	] as const) {
		test(`${name} shows its text`, async ({ page }) => {
			await preview(page, file as ReturnType<typeof text>, name);
			await showsText(page, shows);
		});
	}

	// The HEIC decoder builds functions at runtime in a worker, which the
	// gateway's Content-Security-Policy has to allow.
	test("a HEIC photo is shown as a picture", async ({ page }) => {
		const dialog = await preview(
			page,
			path.join(FIXTURES, "photo.heic") as unknown as ReturnType<typeof text>,
			"photo.heic",
		);
		await expect
			.poll(
				() =>
					dialog
						.locator("img")
						.first()
						.evaluate((img: HTMLImageElement) => img.naturalWidth)
						.catch(() => 0),
				{ timeout: 30_000 },
			)
			.toBe(64);
	});

	test("a DXF drawing is shown as a picture", async ({ page }) => {
		const dialog = await preview(page, text("plan.dxf", DXF), "plan.dxf");
		await expect(dialog.locator("img").first()).toBeVisible({
			timeout: 30_000,
		});
	});

	for (const colorScheme of ["light", "dark"] as const) {
		test(`the viewer takes the app's colors in ${colorScheme} mode`, async ({
			page,
		}) => {
			await page.emulateMedia({ colorScheme });
			const dialog = await preview(page, text("a.txt", "bye"), "a.txt");
			await showsText(page, "bye");
			const background = (element: Element) =>
				getComputedStyle(element).backgroundColor;
			await expect(dialog.locator(".file-viewer-web-toolbar")).toHaveCSS(
				"background-color",
				await dialog.evaluate(background),
			);
		});
	}

	test("a type with no viewer offers the download", async ({ page }) => {
		const dialog = await preview(page, text("part.stl", "solid t"), "part.stl");
		await expect(dialog).toContainText("cannot be previewed");
		await expect(
			dialog.getByRole("button", { name: "Download" }),
		).toBeVisible();
	});

	test("Escape closes the preview", async ({ page }) => {
		const dialog = await preview(page, text("a.txt", "bye"), "a.txt");
		await showsText(page, "bye");
		await page.keyboard.press("Escape");
		await expect(dialog).toHaveCount(0);
	});
});
