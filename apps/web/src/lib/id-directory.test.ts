import { assert, describe, it, vi } from "vitest";
import { IdDirectory } from "./id-directory";

describe("IdDirectory resolution notifications", () => {
	it("notifies subscribers when an id first resolves to missing", async () => {
		vi.useFakeTimers();
		try {
			const fetchBatch = vi.fn(async (_ids: string[]) => [] as string[]);
			const dir = new IdDirectory<string>(fetchBatch, (item) => [item]);
			const listener = vi.fn();
			dir.subscribe(listener);

			assert.isFalse(dir.isResolved("missing-1"));
			dir.get("missing-1");
			await vi.advanceTimersByTimeAsync(10);

			assert.isTrue(dir.isResolved("missing-1"));
			assert.isUndefined(dir.get("missing-1"));
			assert.isAtLeast(listener.mock.calls.length, 1);

			// A repeat read of the settled miss schedules no new lookup and
			// notifies nobody.
			const callsAfterSettle = listener.mock.calls.length;
			dir.get("missing-1");
			await vi.advanceTimersByTimeAsync(60_000);
			assert.equal(listener.mock.calls.length, callsAfterSettle);
			assert.equal(fetchBatch.mock.calls.length, 1);
		} finally {
			vi.useRealTimers();
		}
	});

	it("notifies subscribers and serves the item when an id resolves found", async () => {
		vi.useFakeTimers();
		try {
			const dir = new IdDirectory<string>(
				async (ids) => ids.filter((id) => id === "user-1"),
				(item) => [item],
			);
			const listener = vi.fn();
			dir.subscribe(listener);

			assert.isFalse(dir.isResolved("user-1"));
			dir.get("user-1");
			await vi.advanceTimersByTimeAsync(10);

			assert.isTrue(dir.isResolved("user-1"));
			assert.equal(dir.get("user-1"), "user-1");
			assert.isAtLeast(listener.mock.calls.length, 1);
		} finally {
			vi.useRealTimers();
		}
	});
});
