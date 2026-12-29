import { describe, expect, it } from "vitest";

import { portForwardUrl } from "./environment-api";

const HOST = "preview.example.com";
const origin = `${window.location.protocol}//${HOST}:4100`;

describe("portForwardUrl", () => {
	it("keeps a normal page path as it is", () => {
		expect(portForwardUrl(HOST, 4100, "/cart?step=2#pay")).toBe(
			`${origin}/cart?step=2#pay`,
		);
	});

	it("links to the preview's root when there is no path", () => {
		expect(portForwardUrl(HOST, 4100)).toBe(origin);
	});

	// page_path is stored as sent, so anyone who can leave a comment picks it.
	it.each([
		"@evil.example/phish",
		":x@evil.example",
		"5@evil.example",
		".evil.example",
		"\t@evil.example",
		"\\@evil.example",
		"//evil.example",
		"https://evil.example",
	])("never leaves the preview's origin for %j", (path) => {
		const url = new URL(portForwardUrl(HOST, 4100, path));
		expect(url.origin).toBe(new URL(origin).origin);
		expect(url.username).toBe("");
		expect(url.password).toBe("");
	});
});
