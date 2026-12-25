import {
	QueryClient,
	QueryClientProvider,
	useQuery,
} from "@tanstack/react-query";
import { renderHook, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { beforeEach, expect, it, vi } from "vitest";

const { get, put } = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn() }));
vi.mock("@/lib/api-client", () => ({ apiClient: { instance: { get, put } } }));

import { projectShortlistQueryOptions } from "@/lib/project-api";
import { useMarkProjectOpened } from "./use-mark-project-opened";

const shortlistKey = projectShortlistQueryOptions.queryKey;

function open(projectId: string) {
	const client = new QueryClient();
	client.setQueryData(shortlistKey, { starred: [], recent: [] });
	const wrapper = ({ children }: { children: ReactNode }) => (
		<QueryClientProvider client={client}>{children}</QueryClientProvider>
	);
	const view = renderHook(({ id }) => useMarkProjectOpened(id), {
		wrapper,
		initialProps: { id: projectId },
	});
	const isStale = () => client.getQueryState(shortlistKey)?.isInvalidated;
	return { ...view, isStale };
}

beforeEach(() => {
	put.mockReset().mockResolvedValue({});
});

it("records each project once per visit and refreshes the shortlist", async () => {
	const { rerender, isStale } = open("p1");
	rerender({ id: "p1" });
	expect(put.mock.calls).toEqual([["/projects/p1/opened"]]);
	await waitFor(() => expect(isStale()).toBe(true));

	rerender({ id: "p2" });
	expect(put.mock.calls).toEqual([
		["/projects/p1/opened"],
		["/projects/p2/opened"],
	]);
});

it("drops a shortlist that was asked for before the visit was recorded", async () => {
	const lists = [
		{ starred: [], recent: [] },
		{ starred: [], recent: [{ id: "p1" }] },
	];
	const answers: (() => void)[] = [];
	get.mockImplementation(
		() =>
			new Promise((resolve) => {
				const data = lists[answers.length];
				answers.push(() => resolve({ data: { data } }));
			}),
	);
	const client = new QueryClient();
	const wrapper = ({ children }: { children: ReactNode }) => (
		<QueryClientProvider client={client}>{children}</QueryClientProvider>
	);
	const { result } = renderHook(
		() => {
			useMarkProjectOpened("p1");
			return useQuery(projectShortlistQueryOptions).data;
		},
		{ wrapper },
	);
	await waitFor(() => expect(answers).toHaveLength(2));
	for (const answer of answers) answer();
	await waitFor(() => expect(result.current).toEqual(lists[1]));
});

it("ignores a failure", async () => {
	const failed = Promise.reject(new Error("offline"));
	put.mockReturnValue(failed);
	const { isStale } = open("p1");
	await failed.catch(() => {});
	await Promise.resolve();
	expect(isStale()).toBe(false);
});
