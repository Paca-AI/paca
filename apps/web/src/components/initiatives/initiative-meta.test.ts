import { describe, expect, it } from "vitest";
import { daysUntil, elapsedShare } from "./initiative-meta";

const now = new Date(2026, 11, 11, 23, 30);
const dated = (start_date: string, target_date: string) => ({
	status: "active" as const,
	start_date,
	target_date,
});

describe("daysUntil", () => {
	it("counts calendar days, whatever the time of day", () => {
		expect(daysUntil("2026-12-11", now)).toBe(0);
		expect(daysUntil("2026-12-14", now)).toBe(3);
		expect(daysUntil("2026-12-01", now)).toBe(-10);
	});
});

describe("elapsedShare", () => {
	it("places today inside the date window", () => {
		expect(elapsedShare(dated("2026-12-01", "2026-12-21"), now)).toBe(0.5);
	});

	it("stays on the scale before the start and after the target", () => {
		expect(elapsedShare(dated("2027-01-01", "2027-02-01"), now)).toBe(0);
		expect(elapsedShare(dated("2026-10-01", "2026-11-01"), now)).toBe(1);
		expect(elapsedShare(dated("2026-12-11", "2026-12-11"), now)).toBe(1);
	});

	it("is unknown without both dates or once closed", () => {
		expect(
			elapsedShare({ ...dated("2026-12-01", "x"), target_date: null }, now),
		).toBeNull();
		expect(
			elapsedShare(
				{ ...dated("2026-12-01", "2026-12-21"), status: "completed" },
				now,
			),
		).toBeNull();
	});
});
