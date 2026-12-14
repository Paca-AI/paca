import type { Initiative, InitiativeStatus } from "@/lib/initiative-api";

export const STATUS_COLORS: Record<InitiativeStatus, string> = {
	proposed: "#94a3b8",
	active: "#3b82f6",
	paused: "#f59e0b",
	completed: "#22c55e",
	canceled: "#ef4444",
};

export const STATUS_LABEL_KEYS = {
	proposed: "status.proposed",
	active: "status.active",
	paused: "status.paused",
	completed: "status.completed",
	canceled: "status.canceled",
} as const satisfies Record<InitiativeStatus, string>;

/** Past its target date while still open. Compares calendar days, so an
 *  initiative due today is not overdue. */
export function isOverdue(
	initiative: Pick<Initiative, "status" | "target_date">,
	now: Date = new Date(),
): boolean {
	const { status, target_date } = initiative;
	if (!target_date || status === "completed" || status === "canceled") {
		return false;
	}
	const today = [
		now.getFullYear(),
		String(now.getMonth() + 1).padStart(2, "0"),
		String(now.getDate()).padStart(2, "0"),
	].join("-");
	return target_date < today;
}

const DAY_MS = 86_400_000;

/** Whole calendar days from today to `day`; negative once it has passed. */
export function daysUntil(day: string, now: Date = new Date()): number {
	const today = Date.UTC(now.getFullYear(), now.getMonth(), now.getDate());
	return Math.round((Date.parse(`${day}T00:00:00Z`) - today) / DAY_MS);
}

/** How much of the date window has gone by, 0 to 1: where "today" sits on the
 *  same scale as progress. Null without both dates, and once the initiative is
 *  closed, when being behind the calendar no longer means anything. */
export function elapsedShare(
	initiative: Pick<Initiative, "status" | "start_date" | "target_date">,
	now: Date = new Date(),
): number | null {
	const { status, start_date, target_date } = initiative;
	if (!start_date || !target_date) return null;
	if (status === "completed" || status === "canceled") return null;
	const left = daysUntil(target_date, now);
	const length = left - daysUntil(start_date, now);
	if (length <= 0) return left > 0 ? 0 : 1;
	return Math.min(1, Math.max(0, 1 - left / length));
}

/** A ratio as a whole percentage, not clamped. */
export function percent(ratio: number): number {
	return Math.round(ratio * 100);
}

/** A calendar day ("YYYY-MM-DD") in the reader's language. Formatted in UTC
 *  so that no time zone moves it to the day before. */
export function formatDay(day: string, locale: string): string {
	return new Date(`${day}T00:00:00Z`).toLocaleDateString(locale, {
		month: "short",
		day: "numeric",
		year: "numeric",
		timeZone: "UTC",
	});
}
