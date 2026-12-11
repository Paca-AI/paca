import { afterEach, describe, expect, it } from "vitest";
import {
	commentDraftKey,
	loadCommentDraft,
	pruneCommentDrafts,
	saveCommentDraft,
} from "./comment-draft";

const paragraph = (text: string) => ({
	type: "paragraph",
	content: [{ type: "text", text, styles: {} }],
	children: [],
});

const DAY = 24 * 60 * 60 * 1000;

describe("comment draft", () => {
	afterEach(() => window.localStorage.clear());

	it("round-trips a draft and drops it once the composer is emptied", () => {
		const key = commentDraftKey("p1", "t1");
		expect(loadCommentDraft(key)).toBeNull();

		const blocks = [paragraph("half-written comment")];
		saveCommentDraft(key, blocks);
		expect(loadCommentDraft(key)).toEqual(blocks);

		// Sending clears the composer, which must clear the stored draft too.
		saveCommentDraft(key, []);
		expect(loadCommentDraft(key)).toBeNull();
		expect(window.localStorage.getItem(key)).toBeNull();
	});

	it("keeps the drafts of different tasks and projects apart", () => {
		saveCommentDraft(commentDraftKey("p1", "t1"), [paragraph("p1 t1")]);
		saveCommentDraft(commentDraftKey("p1", "t2"), [paragraph("p1 t2")]);
		saveCommentDraft(commentDraftKey("p2", "t1"), [paragraph("p2 t1")]);

		expect(loadCommentDraft(commentDraftKey("p1", "t1"))).toEqual([
			paragraph("p1 t1"),
		]);
		expect(loadCommentDraft(commentDraftKey("p1", "t2"))).toEqual([
			paragraph("p1 t2"),
		]);
		expect(loadCommentDraft(commentDraftKey("p2", "t1"))).toEqual([
			paragraph("p2 t1"),
		]);
	});

	it("drops a draft that has not changed for two weeks", () => {
		const key = commentDraftKey("p1", "t1");
		const savedAt = Date.UTC(2026, 0, 1);
		saveCommentDraft(key, [paragraph("old")], savedAt);

		expect(loadCommentDraft(key, savedAt + 13 * DAY)).not.toBeNull();
		expect(loadCommentDraft(key, savedAt + 15 * DAY)).toBeNull();
		expect(window.localStorage.getItem(key)).toBeNull();
	});

	it("ignores and removes a corrupt entry", () => {
		const key = commentDraftKey("p1", "t1");
		window.localStorage.setItem(key, "{not json");
		expect(loadCommentDraft(key)).toBeNull();

		window.localStorage.setItem(key, JSON.stringify({ blocks: "nope" }));
		expect(loadCommentDraft(key)).toBeNull();
		expect(window.localStorage.getItem(key)).toBeNull();
	});

	it("prunes only expired drafts and leaves other keys alone", () => {
		const now = Date.UTC(2026, 0, 31);
		saveCommentDraft(
			commentDraftKey("p1", "old"),
			[paragraph("x")],
			now - 20 * DAY,
		);
		saveCommentDraft(commentDraftKey("p1", "new"), [paragraph("y")], now - DAY);
		window.localStorage.setItem("paca:activity-filter", "all");

		pruneCommentDrafts(now);

		expect(
			window.localStorage.getItem(commentDraftKey("p1", "old")),
		).toBeNull();
		expect(loadCommentDraft(commentDraftKey("p1", "new"), now)).toEqual([
			paragraph("y"),
		]);
		expect(window.localStorage.getItem("paca:activity-filter")).toBe("all");
	});
});
