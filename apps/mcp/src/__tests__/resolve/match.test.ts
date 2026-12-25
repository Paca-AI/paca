import { describe, expect, it } from "vitest";
import { matchOne } from "../../resolve/match.js";

const items = [
	{ id: "11111111-1111-4111-8111-111111111111", name: "In progress" },
	{ id: "22222222-2222-4222-8222-222222222222", name: "Done" },
	{ id: "33333333-3333-4333-8333-333333333333", name: "done" },
	{ id: "44444444-4444-4444-8444-444444444444", name: "K\u00e9sz" },
];
const find = (wanted: string, from = items) =>
	matchOne("status", wanted, from, (item) => [item.name]);

describe("matchOne", () => {
	it("matches a full name in any case, or an ID", () => {
		expect(find("IN PROGRESS")).toBe(items[0]);
		expect(find("Ke\u0301sz")).toBe(items[3]);
		expect(find(items[2].id.toUpperCase())).toBe(items[2]);
	});

	it("never matches an empty name", () => {
		const unnamed = [{ id: "1", name: "" }];
		expect(() => find("", unnamed)).toThrow('There is no status ""');
		expect(() => find(" ", unnamed)).toThrow('There is no status " "');
	});

	it("does not guess from a part of a name", () => {
		expect(() => find("progress")).toThrow(
			'There is no status "progress". Available: In progress; Done; done; K\u00e9sz.',
		);
	});

	it("lists the candidates with their IDs when several match", () => {
		expect(() => find("DONE")).toThrow(
			`"DONE" matches several: Done (${items[1].id}); done (${items[2].id})`,
		);
	});

	it("keeps the error short and says when nothing exists", () => {
		const many = Array.from({ length: 25 }, (_, i) => ({
			id: String(i),
			name: `s${i}`,
		}));
		expect(() => find("x", many)).toThrow(/; s19 and 5 more\.$/);
		expect(() => find("x", [])).toThrow("There are none at all.");
	});
});
