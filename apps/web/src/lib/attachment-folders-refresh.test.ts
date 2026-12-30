import { QueryClient } from "@tanstack/react-query";
import { describe, expect, it, vi } from "vitest";
import {
	attachmentFoldersQueryOptions,
	refreshAttachmentsForChanges,
	taskAttachmentsQueryOptions,
} from "./attachment-api";
import { applyFileChange } from "./files-api";

/** Two tasks in the cache: t1 has the folder "a" in "root1", t2 has none yet. */
function cache() {
	const qc = new QueryClient();
	qc.setQueryData(attachmentFoldersQueryOptions("p", "t1").queryKey, {
		root_id: "root1",
		folders: [{ id: "a", parent_id: "root1", name: "A", file_count: 0 }],
	});
	qc.setQueryData(attachmentFoldersQueryOptions("p", "t2").queryKey, {
		root_id: null,
		folders: [],
	});
	qc.setQueryData(taskAttachmentsQueryOptions("p", "t1", "a").queryKey, {
		pages: [],
		pageParams: [],
	});
	const stale = (key: readonly unknown[]) =>
		qc.getQueryState(key)?.isInvalidated;
	return {
		qc,
		t1: () => stale(attachmentFoldersQueryOptions("p", "t1").queryKey),
		t1Files: () => stale(taskAttachmentsQueryOptions("p", "t1", "a").queryKey),
		t2: () => stale(attachmentFoldersQueryOptions("p", "t2").queryKey),
	};
}

describe("refreshAttachmentsForChanges", () => {
	it("refreshes the task whose folder changed, with the files in it", () => {
		const c = cache();
		refreshAttachmentsForChanges(c.qc, "p", [
			{
				kind: "folder",
				change: "updated",
				node_id: "new",
				folder_ids: ["root1"],
			},
		]);
		expect([c.t1(), c.t1Files(), c.t2()]).toEqual([true, true, false]);
	});

	it("leaves tasks alone when other files of the project change", () => {
		const c = cache();
		refreshAttachmentsForChanges(c.qc, "p", [
			{
				kind: "file",
				change: "created",
				node_id: "f",
				folder_ids: ["elsewhere"],
			},
		]);
		expect([c.t1(), c.t1Files(), c.t2()]).toEqual([false, false, false]);
	});

	it("asks again for a task without a folder when a folder is made", () => {
		const c = cache();
		refreshAttachmentsForChanges(c.qc, "p", [
			{
				kind: "folder",
				change: "created",
				node_id: "new",
				folder_ids: ["root2"],
			},
		]);
		expect([c.t1(), c.t2()]).toEqual([false, true]);
	});

	it("refreshes at the start and the end of a burst, not every time", async () => {
		vi.useFakeTimers();
		const c = cache();
		const refreshed = vi.spyOn(c.qc, "invalidateQueries");
		const attachments = () =>
			refreshed.mock.calls.filter(([f]) => f?.queryKey?.[4] === "attachments")
				.length;
		for (let i = 0; i < 20; i++) {
			applyFileChange(
				c.qc,
				{ projectId: "p" },
				{
					kind: "file",
					change: "updated",
					node_id: `f${i}`,
					folder_ids: ["a"],
				},
			);
		}
		expect(attachments()).toBe(1);
		await vi.advanceTimersByTimeAsync(1000);
		expect(attachments()).toBe(2);
		vi.useRealTimers();
	});

	it("does not touch another project", () => {
		const c = cache();
		refreshAttachmentsForChanges(c.qc, "other", [
			{
				kind: "folder",
				change: "created",
				folder_ids: ["root1"],
			},
		]);
		expect([c.t1(), c.t2()]).toEqual([false, false]);
	});
});
