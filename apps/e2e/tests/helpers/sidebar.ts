import { expect, type Page } from "@playwright/test";

// On phones the sidebar is a closed Sheet. Its labels are translated, so it is
// found by its data attributes, whatever language the app is in.

const isPhone = (page: Page) => (page.viewportSize()?.width ?? 1280) < 768;
const sheet = (page: Page) =>
	page.locator('[data-slot="sidebar"][data-mobile="true"]');

/** Opens the sidebar on a phone. No-op on wider screens. */
export async function openSidebarOnPhone(page: Page) {
	if (!isPhone(page)) return;
	await page.getByRole("main").locator('[data-slot="sidebar-trigger"]').click();
	await expect(sheet(page)).toBeVisible();
}

/** Closes it again, so that the page behind it can be read. */
export async function closeSidebarOnPhone(page: Page) {
	if (!isPhone(page)) return;
	// A menu opened from inside the sidebar takes the first Escape.
	await expect(async () => {
		await page.keyboard.press("Escape");
		await expect(sheet(page)).toBeHidden({ timeout: 1_000 });
	}).toPass({ timeout: 10_000 });
}
