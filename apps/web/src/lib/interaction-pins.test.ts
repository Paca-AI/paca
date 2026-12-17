import { act, renderHook } from "@testing-library/react";
import { beforeEach, describe, expect, it } from "vitest";
import { useInteractionPins } from "./interaction-pins";

const KEY = "paca:sidebar-interaction-pins:p1";

beforeEach(() => {
	localStorage.clear();
});

describe("useInteractionPins", () => {
	it("starts with nothing pinned", () => {
		const { result } = renderHook(() => useInteractionPins("p1"));
		expect(result.current.pins).toEqual([]);
	});

	it("pins at the end of the list, unpins, and remembers both", () => {
		const { result } = renderHook(() => useInteractionPins("p1"));

		act(() => result.current.toggle("backlog"));
		act(() => result.current.toggle("sprint:s1"));
		expect(result.current.pins).toEqual(["backlog", "sprint:s1"]);
		expect(JSON.parse(localStorage.getItem(KEY) ?? "")).toEqual([
			"backlog",
			"sprint:s1",
		]);

		act(() => result.current.toggle("backlog"));
		act(() => result.current.toggle("sprint:s1"));
		expect(result.current.pins).toEqual([]);
		expect(localStorage.getItem(KEY)).toBeNull();
	});

	it("swaps the places of two pins", () => {
		localStorage.setItem(KEY, '["timeline","sprint:s1","backlog"]');
		const { result } = renderHook(() => useInteractionPins("p1"));

		act(() => result.current.swap("timeline", "backlog"));
		expect(result.current.pins).toEqual(["backlog", "sprint:s1", "timeline"]);
	});

	it("keeps each project's pins apart", () => {
		localStorage.setItem(KEY, '["timeline"]');
		const { result, rerender } = renderHook(
			({ projectId }) => useInteractionPins(projectId),
			{ initialProps: { projectId: "p1" } },
		);
		expect(result.current.pins).toEqual(["timeline"]);

		rerender({ projectId: "p2" });
		expect(result.current.pins).toEqual([]);
		act(() => result.current.toggle("backlog"));
		expect(localStorage.getItem(KEY)).toBe('["timeline"]');
	});

	it("ignores what it cannot read in storage", () => {
		localStorage.setItem(KEY, '["backlog","board",7,"sprint:","backlog"]');
		expect(
			renderHook(() => useInteractionPins("p1")).result.current.pins,
		).toEqual(["backlog"]);

		localStorage.setItem(KEY, "not json");
		expect(
			renderHook(() => useInteractionPins("p1")).result.current.pins,
		).toEqual([]);
	});
});
