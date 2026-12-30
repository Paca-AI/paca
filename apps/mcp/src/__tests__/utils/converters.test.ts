import { describe, expect, it } from "vitest";
import {
	blocknoteToMarkdown,
	markdownToBlocknote,
} from "../../utils/converters.js";

// ---------------------------------------------------------------------------
// blocknoteToMarkdown
// ---------------------------------------------------------------------------

describe("blocknoteToMarkdown", () => {
	it("returns empty string for null input", () => {
		expect(blocknoteToMarkdown(null)).toBe("");
	});

	it("returns empty string for an empty array", () => {
		expect(blocknoteToMarkdown([])).toBe("");
	});

	it("returns .text value when input is an object with a string text property", () => {
		const input = { text: "plain text content", content: [] };
		expect(blocknoteToMarkdown(input)).toBe("plain text content");
	});

	it("returns empty string for an object without .text and with non-array .content", () => {
		const input = { content: "not-an-array" as any };
		expect(blocknoteToMarkdown(input)).toBe("");
	});

	it("converts simple paragraph blocks to markdown text", () => {
		const blocks = [
			{
				id: "1",
				type: "paragraph",
				props: {},
				content: [{ type: "text", text: "Hello world", styles: {} }],
				children: [],
			},
		];
		const result = blocknoteToMarkdown(blocks);
		expect(result).toContain("Hello world");
	});

	it("converts heading blocks to markdown headings", () => {
		const blocks = [
			{
				id: "1",
				type: "heading",
				props: { level: 1 },
				content: [{ type: "text", text: "My Heading", styles: {} }],
				children: [],
			},
		];
		const result = blocknoteToMarkdown(blocks);
		expect(result).toContain("My Heading");
	});

	it("handles teamMention inline content by converting to @name (id: id) text", () => {
		const blocks = [
			{
				id: "1",
				type: "paragraph",
				props: {},
				content: [
					{
						type: "teamMention",
						props: { name: "Alice", id: "user-1" },
					},
				],
				children: [],
			},
		];
		const result = blocknoteToMarkdown(blocks);
		expect(result).toContain("@Alice (id: user-1)");
	});

	it("handles taskReference by converting to #title (id: id) text", () => {
		const blocks = [
			{
				id: "1",
				type: "paragraph",
				props: {},
				content: [
					{
						type: "taskReference",
						props: { title: "Fix bug", id: "task-42" },
					},
				],
				children: [],
			},
		];
		const result = blocknoteToMarkdown(blocks);
		expect(result).toContain("#Fix bug (id: task-42)");
	});

	it("handles docReference by converting to 📄 title (id: id) text", () => {
		const blocks = [
			{
				id: "1",
				type: "paragraph",
				props: {},
				content: [
					{
						type: "docReference",
						props: { title: "Design Doc", id: "doc-1" },
					},
				],
				children: [],
			},
		];
		const result = blocknoteToMarkdown(blocks);
		expect(result).toContain("📄 Design Doc (id: doc-1)");
	});

	it.each([
		["tableCell objects", (content: any[]) => ({ type: "tableCell", content })],
		["plain arrays", (content: any[]) => content],
	])("converts mentions and references in table cells (%s)", (_, cell) => {
		const text = (t: string) => [{ type: "text", text: t, styles: {} }];
		const chip = (type: string, props: Record<string, string>) => [
			{ type, props },
		];
		const blocks = [
			{
				id: "1",
				type: "table",
				props: {},
				content: {
					type: "tableContent",
					headerRows: 1,
					rows: [
						{ cells: [cell(text("What")), cell(text("Link"))] },
						{
							cells: [
								cell(text("Owner")),
								cell(chip("teamMention", { name: "Alice", id: "user-1" })),
							],
						},
						{
							cells: [
								cell(text("Task")),
								cell(chip("taskReference", { title: "Fix a|b", id: "task-1" })),
							],
						},
						{
							cells: [
								cell(text("Doc")),
								cell(chip("docReference", { title: "Plan", id: "doc-1" })),
							],
						},
					],
				},
				children: [],
			},
		];
		const rows = blocknoteToMarkdown(blocks)
			.split("\n")
			.map((line) => line.replace(/\s+/g, " ").trim());
		expect(rows).toContain("| Owner | @Alice (id: user-1) |");
		// A pipe in the title stays inside its cell.
		expect(rows).toContain("| Task | #Fix a\\|b (id: task-1) |");
		expect(rows).toContain("| Doc | 📄 Plan (id: doc-1) |");
	});

	it("handles teamMention with no id gracefully", () => {
		const blocks = [
			{
				id: "1",
				type: "paragraph",
				props: {},
				content: [
					{
						type: "teamMention",
						props: { name: "Bob", id: "" },
					},
				],
				children: [],
			},
		];
		const result = blocknoteToMarkdown(blocks);
		expect(result).toContain("@Bob");
	});

	// Regression test: mermaid/annotationCard are custom block types (see
	// apps/web/src/components/shared/blocknote-schema.tsx) the bare
	// BlockNoteEditor this file builds has never heard of. Left unconverted,
	// blocksToMarkdownLossy looks up the block's type in its own schema and
	// throws "Cannot read properties of undefined (reading 'propSchema')" —
	// this broke every list_tasks call for a project with a mermaid diagram
	// or a comment-reference card in any task's description (conversation
	// 269da86a-05c8-4e12-9619-49397a85949e).
	it("handles mermaid blocks by degrading to a fenced mermaid code block", () => {
		const blocks = [
			{
				id: "1",
				type: "mermaid",
				props: { code: "graph TD; A-->B;" },
				content: [],
				children: [],
			},
		];
		const result = blocknoteToMarkdown(blocks);
		expect(result).toContain("```mermaid");
		expect(result).toContain("graph TD; A-->B;");
	});

	it("handles annotationCard blocks by degrading to a plain reference line", () => {
		const blocks = [
			{
				id: "1",
				type: "annotationCard",
				props: {
					id: "annotation-1",
					projectId: "p1",
					environmentId: "e1",
					portForwardId: "pf1",
				},
				content: [],
				children: [],
			},
		];
		const result = blocknoteToMarkdown(blocks);
		expect(result).toContain("[Comment reference (id: annotation-1)]");
	});

	it("does not crash when mermaid/annotationCard blocks are mixed with ordinary content", () => {
		const blocks = [
			{
				id: "1",
				type: "paragraph",
				props: {},
				content: [{ type: "text", text: "Before", styles: {} }],
				children: [],
			},
			{
				id: "2",
				type: "mermaid",
				props: { code: "graph TD; A-->B;" },
				content: [],
				children: [],
			},
			{
				id: "3",
				type: "annotationCard",
				props: {
					id: "annotation-1",
					projectId: "p1",
					environmentId: "e1",
					portForwardId: "pf1",
				},
				content: [],
				children: [],
			},
			{
				id: "4",
				type: "paragraph",
				props: {},
				content: [{ type: "text", text: "After", styles: {} }],
				children: [],
			},
		];
		const result = blocknoteToMarkdown(blocks);
		expect(result).toContain("Before");
		expect(result).toContain("```mermaid");
		expect(result).toContain("[Comment reference (id: annotation-1)]");
		expect(result).toContain("After");
	});
});

// ---------------------------------------------------------------------------
// markdownToBlocknote
// ---------------------------------------------------------------------------

describe("markdownToBlocknote", () => {
	it("returns empty array for empty string", () => {
		expect(markdownToBlocknote("")).toEqual([]);
	});

	it("parses a checklist item's text without the space a blank line next to it used to add", () => {
		const text = (md: string) =>
			markdownToBlocknote(md).map(function f(b: any): any {
				return [
					b.type,
					(b.content ?? []).map((r: any) => r.text),
					(b.children ?? []).map(f),
				];
			});
		expect(text("* a\n\n* [ ] task2\n")).toEqual([
			["bulletListItem", ["a"], []],
			["checkListItem", ["task2"], []],
		]);
		expect(text("* [ ] a\n\n* [x] b\n")).toEqual([
			["checkListItem", ["a"], []],
			["checkListItem", ["b"], []],
		]);
		expect(text("* [ ] a\n\n  * x\n")).toEqual([
			["checkListItem", ["a"], [["bulletListItem", ["x"], []]]],
		]);
		// A styled first run: the space before it goes, the styles stay.
		expect(text("* a\n\n* [ ] **b** c\n")[1]).toEqual([
			"checkListItem",
			["b", " c"],
			[],
		]);
		// The same as written tight.
		expect(text("* a\n\n* [ ] task2\n")).toEqual(text("* a\n* [ ] task2\n"));
		// A non-breaking space is text, and stays.
		expect(text("* [ ] \u00a0a\n")[0][1]).toEqual(["\u00a0a"]);
		// Other blocks are not touched.
		expect(text("* a\n\n* b\n")).toEqual([
			["bulletListItem", ["a"], []],
			["bulletListItem", ["b"], []],
		]);
	});

	it("reads Paca's own render of checklist items back as the blocks it came from", () => {
		const P = {
			backgroundColor: "default",
			textColor: "default",
			textAlignment: "left",
		};
		const ck = (t: string, children: any[] = []) => ({
			type: "checkListItem",
			props: { ...P, checked: false },
			content: [{ type: "text", text: t, styles: {} }],
			children,
		});
		const bl = (t: string, children: any[] = []) => ({
			type: "bulletListItem",
			props: P,
			content: [{ type: "text", text: t, styles: {} }],
			children,
		});
		const strip = (bs: any[]) =>
			JSON.parse(JSON.stringify(bs, (k, v) => (k === "id" ? undefined : v)));
		for (const doc of [
			[ck("a"), ck("b")],
			[ck("a", [bl("x")])],
			[bl("a"), ck("b")],
			[ck("a"), bl("b")],
			[bl("a", [ck("x"), ck("y")])],
		]) {
			const md = blocknoteToMarkdown(JSON.parse(JSON.stringify(doc)));
			expect(strip(markdownToBlocknote(md)), md).toEqual(strip(doc));
		}
	});

	it.each([
		"Close the <store> on <day> please.",
		"Returns Promise<string> to the caller.",
		"<details>x</details> end",
		"GET https://example.com/orders/<id>",
		"www.example.com/<store>/orders",
		"[report](<project>/report.md)",
		"<!-- note --> Keep this sentence.",
	])("keeps text in angle brackets: %s", (markdown) => {
		const shown = (blocks: any[]) =>
			blocks
				.flatMap((b) => b.content)
				.map((c) => (c.type === "link" ? c.content[0].text : c.text))
				.join("");
		const blocks = markdownToBlocknote(markdown);
		expect(shown(blocks)).toBe(markdown);
		expect(shown(markdownToBlocknote(blocknoteToMarkdown(blocks)))).toBe(
			markdown,
		);
	});

	it("leaves code and <https://…> links as they are", () => {
		const [p] = markdownToBlocknote("Run `a <b>` at <https://example.com>");
		expect(p.content).toMatchObject([
			{ text: "Run " },
			{ text: "a <b>", styles: { code: true } },
			{ text: " at " },
			{ type: "link", href: "https://example.com" },
		]);
		const [code] = markdownToBlocknote("```\n<store>\n```");
		expect(code).toMatchObject({
			type: "codeBlock",
			content: [{ text: "<store>" }],
		});
	});

	it("keeps a <https://…> link after a byte order mark", () => {
		const [p] = markdownToBlocknote("\uFEFF<https://example.com>");
		expect(p.content).toMatchObject([
			{ type: "link", href: "https://example.com" },
		]);
	});

	it("returns empty array for whitespace-only string", () => {
		expect(markdownToBlocknote("   ")).toEqual([]);
	});

	it("returns an array of blocks for non-empty markdown", () => {
		const result = markdownToBlocknote("Hello world");
		expect(Array.isArray(result)).toBe(true);
		expect(result.length).toBeGreaterThan(0);
	});

	it("parses a simple paragraph into blocks", () => {
		const result = markdownToBlocknote("Some text");
		expect(result[0]).toMatchObject({ type: "paragraph" });
	});

	it("round-trips back to markdown with the same content", () => {
		const markdown = "Simple paragraph";
		const blocks = markdownToBlocknote(markdown);
		const back = blocknoteToMarkdown(blocks);
		expect(back.trim()).toContain("Simple paragraph");
	});

	it("keeps a pipe inside a table cell escaped on a markdown round trip (#968)", () => {
		const md = [
			"| h1 | h2 |",
			"| --- | --- |",
			"| a | b |",
			"| x \\| y | z |",
			"| `p\\|q` | [l\\|k](https://e.com) |",
		].join("\n");
		const out = blocknoteToMarkdown(markdownToBlocknote(md));
		expect(out).toContain("x \\| y");
		expect(out).toContain("`p\\|q`");
		expect(out).toContain("[l\\|k](https://e.com)");
		// stable: a second pass keeps the same 2-column rows
		expect(blocknoteToMarkdown(markdownToBlocknote(out))).toBe(out);
	});
});
