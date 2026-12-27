import { describe, expect, it } from "vitest";
import html from "../../index.html?raw";

describe("index.html", () => {
	// The gateway's Content-Security-Policy refuses inline script, so one added
	// here would silently not run in production.
	it("has no inline script or event handler", () => {
		const page = new DOMParser().parseFromString(html, "text/html");
		for (const script of page.querySelectorAll("script")) {
			expect(script.getAttribute("src")).toBeTruthy();
			expect(script.textContent?.trim()).toBe("");
		}
		for (const element of page.querySelectorAll("*")) {
			expect(
				element.getAttributeNames().filter((n) => n.startsWith("on")),
			).toEqual([]);
		}
	});
});
