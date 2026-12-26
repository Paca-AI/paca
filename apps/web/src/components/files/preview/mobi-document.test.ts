import { describe, expect, it } from "vitest";
import { mobiPage } from "./mobi-document";

describe("mobiPage", () => {
	const page = mobiPage([
		`<p>Chapter one</p>
		<script>window.__x = 1</script>
		<img src="data:," onerror="window.__x = 1">
		<a href="javascript:window.__x=1">a link</a>
		<a href="https://attacker.invalid/">away</a>
		<img src="https://attacker.invalid/track.png">
		<style>body { display: none }</style>
		<iframe src="https://attacker.invalid/"></iframe>
		<form action="https://attacker.invalid/"><input name="p"></form>
		<img src="blob:http://localhost/own">`,
	]);
	const book = new DOMParser().parseFromString(page, "text/html").body;

	it("keeps the text and the book's own pictures", () => {
		expect(book.textContent).toContain("Chapter one");
		expect(book.querySelector('img[src^="blob:"]')).not.toBeNull();
	});

	it("drops script, links out, remote loads, styles and forms", () => {
		expect(book.querySelector("script, style, iframe, form, input")).toBeNull();
		expect(book.innerHTML).not.toMatch(/onerror|javascript:|attacker\.invalid/);
	});

	it("forbids script and network in the page itself", () => {
		expect(page).toContain("default-src 'none'");
	});
});
