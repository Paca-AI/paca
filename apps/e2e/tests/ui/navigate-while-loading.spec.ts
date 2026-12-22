// spec: features/ui/navigate-while-loading.feature
// seed: tests/seed.spec.ts
//
// Leaving the page while a lazy chunk is still loading makes Safari and Firefox
// cancel the request, which looks to the app like a failed chunk. It must not
// answer that with a reload, which would replace the navigation under way.
//
// Playwright cannot make the browser cancel a chunk on demand, so the spec raises
// the event Vite raises for one, while the next page is still on its way.

import { expect, test } from "@playwright/test";
import { BASE_URL, signIn } from "../helpers/e2e-api";

test("navigating away while a page is loading goes where it was sent", async ({
	page,
}) => {
	await signIn(page);
	await page.waitForLoadState("networkidle");

	// Hold the next document, so the page being left stays alive for a while.
	let release = () => {};
	const held = new Promise<void>((resolve) => {
		release = resolve;
	});
	let requested = false;
	await page.route("**/admin/plugins", async (route) => {
		requested = true;
		await held;
		await route.continue();
	});

	// Armed beforehand: Chromium runs no new script in a page that is leaving.
	await page.evaluate(() => {
		setTimeout(
			() => dispatchEvent(new Event("vite:preloadError", { cancelable: true })),
			500,
		);
	});
	const navigation = page.goto(`${BASE_URL}/admin/plugins`);
	// Settled below; this keeps an early rejection from going unhandled.
	navigation.catch(() => {});
	await expect.poll(() => requested).toBe(true);
	// Time for the chunk error, and for a reload if it is going to cause one.
	await page.waitForTimeout(1_500);
	release();

	await navigation;
	await expect(
		page.getByRole("heading", { name: "Plugin Settings" }),
	).toBeVisible();
	await expect(page).toHaveURL(/\/admin\/plugins$/);
});
