import { renderHook } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const { mockUseQuery } = vi.hoisted(() => ({ mockUseQuery: vi.fn() }));

vi.mock("@tanstack/react-query", async () => {
	const actual = await vi.importActual<typeof import("@tanstack/react-query")>(
		"@tanstack/react-query",
	);
	return { ...actual, useQuery: mockUseQuery };
});

import { useIsNotProjectMember } from "./use-project-membership";

describe("useIsNotProjectMember", () => {
	beforeEach(() => {
		vi.clearAllMocks();
	});

	it("is true only when the API reports member: false", () => {
		// The hook selects `member` out of the cached answer; useQuery is mocked,
		// so data here is the selected value.
		mockUseQuery.mockReturnValue({ data: false });
		expect(renderHook(() => useIsNotProjectMember("p1")).result.current).toBe(
			true,
		);
		mockUseQuery.mockReturnValue({ data: true });
		expect(renderHook(() => useIsNotProjectMember("p1")).result.current).toBe(
			false,
		);
	});

	it("is false while loading or when the API does not report membership", () => {
		mockUseQuery.mockReturnValue({ data: undefined });
		expect(renderHook(() => useIsNotProjectMember("p1")).result.current).toBe(
			false,
		);
	});

	it("shares the permissions query and queries nothing without a project id", () => {
		mockUseQuery.mockReturnValue({ data: undefined });
		renderHook(() => useIsNotProjectMember("p1"));
		const options = mockUseQuery.mock.calls[0][0];
		expect(options).toMatchObject({
			queryKey: ["projects", "p1", "members", "me", "permissions"],
			enabled: true,
		});
		expect(options.select({ actions: ["*"], member: false })).toBe(false);
		renderHook(() => useIsNotProjectMember(undefined));
		expect(mockUseQuery.mock.calls[1][0]).toMatchObject({ enabled: false });
	});
});
