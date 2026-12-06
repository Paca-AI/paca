import { describe, expect, it } from "vitest";
import type { Task } from "@/lib/interaction-api";
import { bucketTasksByDue, dueBucket } from "./due-buckets";

const NOW = new Date(2026, 11, 7, 15, 0, 0); // local Monday afternoon

function task(id: string, due?: string): Task {
	return {
		id,
		project_id: "p1",
		task_number: 1,
		title: id,
		importance: 0,
		due_date: due ? `${due}T00:00:00Z` : null,
	} as unknown as Task;
}

describe("dueBucket", () => {
	it("maps day distances to sections", () => {
		expect(dueBucket(null)).toBe("noDate");
		expect(dueBucket(-1)).toBe("overdue");
		expect(dueBucket(0)).toBe("today");
		expect(dueBucket(1)).toBe("thisWeek");
		expect(dueBucket(7)).toBe("thisWeek");
		expect(dueBucket(8)).toBe("later");
	});
});

describe("bucketTasksByDue", () => {
	it("splits tasks into sections and sorts each by due date", () => {
		const buckets = bucketTasksByDue(
			[
				task("later", "2026-12-30"),
				task("yesterday", "2026-12-06"),
				task("no-date-a"),
				task("friday", "2026-12-11"),
				task("today", "2026-12-07"),
				task("last-week", "2026-12-01"),
				task("tomorrow", "2026-12-08"),
				task("no-date-b"),
			],
			NOW,
		);
		const ids = (key: keyof typeof buckets) =>
			buckets[key].map((b) => b.task.id);
		expect(ids("overdue")).toEqual(["last-week", "yesterday"]);
		expect(ids("today")).toEqual(["today"]);
		expect(ids("thisWeek")).toEqual(["tomorrow", "friday"]);
		expect(ids("later")).toEqual(["later"]);
		// No date: the server's (importance) order is kept.
		expect(ids("noDate")).toEqual(["no-date-a", "no-date-b"]);
		expect(buckets.overdue[0].days).toBe(-6);
	});

	it("keeps server order for tasks due the same day", () => {
		const buckets = bucketTasksByDue(
			[task("first", "2026-12-09"), task("second", "2026-12-09")],
			NOW,
		);
		expect(buckets.thisWeek.map((b) => b.task.id)).toEqual(["first", "second"]);
	});
});
