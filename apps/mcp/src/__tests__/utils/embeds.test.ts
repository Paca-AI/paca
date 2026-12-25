import { expect, it } from "vitest";
import { findEmbeds } from "../../utils/embeds.js";

const text = { type: "text", text: "image", styles: {} };

it("finds nothing in plain content", () => {
	expect(findEmbeds(null)).toEqual([]);
	expect(findEmbeds([{ type: "paragraph", content: [text] }])).toEqual([]);
});

it("finds embeds in nested blocks and table cells, each kind once", () => {
	const mention = { type: "teamMention", props: {} };
	expect(
		findEmbeds([
			{ type: "bulletListItem", children: [{ content: [mention, mention] }] },
			{
				type: "table",
				content: { rows: [{ cells: [[{ type: "taskReference" }]] }] },
			},
			{ type: "image", props: { url: "x" } },
		]),
	).toEqual(["mentions", "task links", "images"]);
});
