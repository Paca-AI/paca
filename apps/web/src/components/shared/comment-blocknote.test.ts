import { describe, expect, it } from "vitest";
import {
	convertAnnotationLinks,
	convertMermaidCodeBlocks,
	hasSendableContent,
	normalizeBlockContent,
	trimTrailingContent,
} from "./comment-blocknote";

describe("normalizeBlockContent", () => {
	it("returns the array unchanged when content is already a block array", () => {
		const blocks = [{ type: "paragraph", content: [] }];
		expect(normalizeBlockContent(blocks)).toBe(blocks);
	});

	it("wraps a plain string into a paragraph block instead of dropping it", () => {
		// This is the exact shape reported in GitHub issue #233: a plain string
		// stored as description/comment content, which used to crash BlockNote's
		// `.map()` calls over blocks.
		const result = normalizeBlockContent("just a plain string") as Array<{
			type: string;
			content: Array<{ text: string }>;
		}>;
		expect(result).toHaveLength(1);
		expect(result[0].type).toBe("paragraph");
		expect(result[0].content[0].text).toBe("just a plain string");
	});

	it("returns an empty array for null, undefined, empty string, or other scalars", () => {
		expect(normalizeBlockContent(null)).toEqual([]);
		expect(normalizeBlockContent(undefined)).toEqual([]);
		expect(normalizeBlockContent("")).toEqual([]);
		expect(normalizeBlockContent(42)).toEqual([]);
		expect(normalizeBlockContent({ type: "paragraph" })).toEqual([]);
	});
});

describe("convertMermaidCodeBlocks", () => {
	it("rewrites a mermaid code block into a mermaid block", () => {
		const input = [
			{
				type: "codeBlock",
				props: { language: "mermaid" },
				content: [{ type: "text", text: "erDiagram\n  A ||--o{ B : has" }],
			},
		];
		expect(convertMermaidCodeBlocks(input)).toEqual([
			{
				type: "mermaid",
				props: { code: "erDiagram\n  A ||--o{ B : has" },
				content: [],
			},
		]);
	});

	it("matches the language case-insensitively", () => {
		const input = [
			{
				type: "codeBlock",
				props: { language: "Mermaid" },
				content: [{ type: "text", text: "graph TD\n A-->B" }],
			},
		];
		const out = convertMermaidCodeBlocks(input) as Array<{ type: string }>;
		expect(out[0].type).toBe("mermaid");
	});

	it("joins multiple inline text runs into the code prop", () => {
		const input = [
			{
				type: "codeBlock",
				props: { language: "mermaid" },
				content: [
					{ type: "text", text: "graph TD\n" },
					{ type: "text", text: "  A-->B" },
				],
			},
		];
		const out = convertMermaidCodeBlocks(input) as Array<{
			props: { code: string };
		}>;
		expect(out[0].props.code).toBe("graph TD\n  A-->B");
	});

	it("leaves non-mermaid code blocks and other blocks untouched", () => {
		const input = [
			{
				type: "codeBlock",
				props: { language: "javascript" },
				content: [{ type: "text", text: "const x = 1;" }],
			},
			{ type: "paragraph", content: [{ type: "text", text: "hi" }] },
		];
		// unchanged → returns the SAME array reference (no needless churn)
		expect(convertMermaidCodeBlocks(input)).toBe(input);
	});

	it("handles an empty mermaid code block", () => {
		const input = [
			{ type: "codeBlock", props: { language: "mermaid" }, content: [] },
		];
		const out = convertMermaidCodeBlocks(input) as Array<{
			props: { code: string };
		}>;
		expect(out[0].props.code).toBe("");
	});

	it("tolerates malformed / non-object entries", () => {
		const input = [null, "x", 42, { type: "paragraph" }];
		expect(convertMermaidCodeBlocks(input)).toBe(input);
	});
});

describe("convertAnnotationLinks", () => {
	const url =
		"https://paca.example.com/projects/p1/environments/e1/port-forwards/pf1/comments/a1";

	it("rewrites a paragraph containing a comment link into an annotationCard block", () => {
		const input = [
			{ type: "paragraph", content: [{ type: "text", text: url }] },
		];
		expect(convertAnnotationLinks(input)).toEqual([
			{
				type: "annotationCard",
				props: {
					id: "a1",
					projectId: "p1",
					environmentId: "e1",
					portForwardId: "pf1",
				},
				content: [],
			},
		]);
	});

	it("joins multiple inline text runs before matching", () => {
		const input = [
			{
				type: "paragraph",
				content: [
					{ type: "text", text: url.slice(0, 40) },
					{ type: "text", text: url.slice(40) },
				],
			},
		];
		const out = convertAnnotationLinks(input) as Array<{ type: string }>;
		expect(out[0].type).toBe("annotationCard");
	});

	it("leaves a paragraph with no comment link untouched", () => {
		const input = [
			{ type: "paragraph", content: [{ type: "text", text: "just text" }] },
		];
		// unchanged → returns the SAME array reference (no needless churn)
		expect(convertAnnotationLinks(input)).toBe(input);
	});

	it("leaves a paragraph untouched, without dropping the surrounding text, when the link shares it with other prose", () => {
		// Regression test: converting used to be a plain substring match,
		// which replaced the ENTIRE paragraph with just the card — silently
		// discarding "See this bug:" and "— fix before Friday." on every
		// load thereafter.
		const input = [
			{
				type: "paragraph",
				content: [
					{ type: "text", text: `See this bug: ${url} — fix before Friday.` },
				],
			},
		];
		expect(convertAnnotationLinks(input)).toBe(input);
	});

	it("still converts when the link has only surrounding whitespace", () => {
		const input = [
			{ type: "paragraph", content: [{ type: "text", text: `  ${url}  ` }] },
		];
		const out = convertAnnotationLinks(input) as Array<{ type: string }>;
		expect(out[0].type).toBe("annotationCard");
	});

	it("leaves non-paragraph blocks untouched", () => {
		const input = [
			{ type: "mermaid", props: { code: "graph TD\nA-->B" }, content: [] },
		];
		expect(convertAnnotationLinks(input)).toBe(input);
	});

	it("tolerates malformed / non-object entries", () => {
		const input = [null, "x", 42, { type: "paragraph" }];
		expect(convertAnnotationLinks(input)).toBe(input);
	});
});

describe("trimTrailingContent", () => {
	const paragraph = (...content: unknown[]) => ({
		type: "paragraph",
		props: { textColor: "default" },
		content,
		children: [],
	});
	const text = (t: string) => ({ type: "text", text: t, styles: {} });
	const mention = {
		type: "mention",
		props: { id: "u1", label: "Mac Mini Coder" },
	};

	it("trims trailing whitespace from the last text run", () => {
		const out = trimTrailingContent([paragraph(text("y ahora? "))]);
		expect(out).toEqual([paragraph(text("y ahora?"))]);
	});

	it("drops every trailing empty paragraph, not just one", () => {
		const out = trimTrailingContent([
			paragraph(text("hola")),
			paragraph(),
			paragraph(text("  ")),
			paragraph(),
		]);
		expect(out).toEqual([paragraph(text("hola"))]);
	});

	it("keeps the space between a mention and the text after it", () => {
		const out = trimTrailingContent([paragraph(mention, text(" y ahora? "))]);
		expect(out).toEqual([paragraph(mention, text(" y ahora?"))]);
	});

	it("leaves a block that ends with a mention untouched", () => {
		const input = [paragraph(text("hola "), mention)];
		expect(trimTrailingContent(input)).toEqual(input);
	});

	it("drops a whitespace-only trailing run and trims the one before it", () => {
		const out = trimTrailingContent([paragraph(text("hola "), text("  "))]);
		expect(out).toEqual([paragraph(text("hola"))]);
	});

	it("removes a trailing line break left by shift+enter", () => {
		const out = trimTrailingContent([paragraph(text("hola\n"))]);
		expect(out).toEqual([paragraph(text("hola"))]);
	});

	it("keeps blocks without inline content at the end", () => {
		const image = { type: "image", props: { url: "x.png" }, children: [] };
		const out = trimTrailingContent([
			paragraph(text("ver:")),
			image,
			paragraph(),
		]);
		expect(out).toEqual([paragraph(text("ver:")), image]);
	});

	it("keeps a mermaid block that was normalized with an empty content array", () => {
		const mermaid = {
			type: "mermaid",
			props: { code: "graph TD" },
			content: [],
		};
		expect(trimTrailingContent([mermaid])).toEqual([mermaid]);
	});

	it("keeps a custom block even when its content is only whitespace", () => {
		const custom = { type: "annotationCard", props: {}, content: [text(" ")] };
		expect(trimTrailingContent([custom])).toEqual([custom]);
	});

	it("trims inside the last nested child", () => {
		const out = trimTrailingContent([
			{
				type: "bulletListItem",
				content: [text("padre")],
				children: [paragraph(text("hijo ")), paragraph()],
			},
		]);
		expect(out).toEqual([
			{
				type: "bulletListItem",
				content: [text("padre")],
				children: [paragraph(text("hijo"))],
			},
		]);
	});

	it("trims the parent once all its children were empty", () => {
		const out = trimTrailingContent([
			{
				type: "bulletListItem",
				content: [text("padre ")],
				children: [paragraph()],
			},
		]);
		expect(out).toEqual([
			{ type: "bulletListItem", content: [text("padre")], children: [] },
		]);
	});

	it("returns an empty array when everything is whitespace", () => {
		expect(trimTrailingContent([paragraph(), paragraph(text(" "))])).toEqual(
			[],
		);
	});

	it("returns the same elements when nothing needs trimming", () => {
		const first = paragraph(text("a"));
		const last = paragraph(text("b"));
		const out = trimTrailingContent([first, last]);
		expect(out[0]).toBe(first);
		expect(out[1]).toBe(last);
	});
});

describe("hasSendableContent", () => {
	it("accepts an image-only comment", () => {
		const blocks = [
			{ type: "image", props: { url: "attachment://1" }, children: [] },
		];
		expect(hasSendableContent(blocks)).toBe(true);
	});

	it("rejects empty or missing content", () => {
		expect(hasSendableContent([])).toBe(false);
		expect(hasSendableContent(null)).toBe(false);
		expect(hasSendableContent(undefined)).toBe(false);
	});
});
