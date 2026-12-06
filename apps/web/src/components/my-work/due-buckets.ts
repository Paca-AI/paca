import { DUE_THIS_WEEK_DAYS, daysUntilDue } from "@/components/home/due-dates";
import type { Task } from "@/lib/interaction-api";

/** The sections of the My Work page, in display order. */
export const DUE_BUCKETS = [
	"overdue",
	"today",
	"thisWeek",
	"later",
	"noDate",
] as const;
export type DueBucket = (typeof DUE_BUCKETS)[number];

export interface BucketedTask {
	task: Task;
	/** Whole days until the due date (negative = overdue); null without one. */
	days: number | null;
}

/** Which section a task belongs to. "This week" is tomorrow through the next
 *  DUE_THIS_WEEK_DAYS days, the same window as the home header's count. */
export function dueBucket(days: number | null): DueBucket {
	if (days === null) return "noDate";
	if (days < 0) return "overdue";
	if (days === 0) return "today";
	if (days <= DUE_THIS_WEEK_DAYS) return "thisWeek";
	return "later";
}

/**
 * Splits tasks into the due-date sections. Inside a section the soonest due
 * date comes first (the most overdue first under "overdue"); ties, and every
 * task without a date, keep the server's order, which is importance first.
 */
export function bucketTasksByDue(
	tasks: Task[],
	now: Date = new Date(),
): Record<DueBucket, BucketedTask[]> {
	const buckets: Record<DueBucket, BucketedTask[]> = {
		overdue: [],
		today: [],
		thisWeek: [],
		later: [],
		noDate: [],
	};
	tasks.forEach((task) => {
		const days = daysUntilDue(task.due_date, now);
		buckets[dueBucket(days)].push({ task, days });
	});
	for (const key of DUE_BUCKETS) {
		// Array.prototype.sort is stable, so equal days keep server order.
		buckets[key].sort((a, b) => (a.days ?? 0) - (b.days ?? 0));
	}
	return buckets;
}
