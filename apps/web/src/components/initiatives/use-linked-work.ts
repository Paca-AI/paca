import { useInfiniteQuery } from "@tanstack/react-query";
import { useEffect, useMemo } from "react";
import { initiativeTasksInfiniteQueryOptions } from "@/lib/initiative-api";

/** Every directly linked task the caller can read. All pages are loaded,
 *  because the rows are grouped by project. */
export function useLinkedWork(initiativeId: string) {
	const query = useInfiniteQuery(
		initiativeTasksInfiniteQueryOptions(initiativeId),
	);
	const { hasNextPage, isFetchingNextPage, isFetchNextPageError } = query;
	const { fetchNextPage } = query;
	useEffect(() => {
		if (hasNextPage && !isFetchingNextPage && !isFetchNextPageError) {
			void fetchNextPage();
		}
	}, [hasNextPage, isFetchingNextPage, isFetchNextPageError, fetchNextPage]);
	const tasks = useMemo(
		() => query.data?.pages.flatMap((p) => p.items) ?? [],
		[query.data],
	);
	return { tasks, isPending: query.isPending, isError: query.isError };
}
