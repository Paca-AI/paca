import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useCallback, useMemo, useRef, useState } from "react";
import {
	getTaskView,
	type ListTasksOptions,
	listAllTasks,
	MAX_VIEW_CELL_LIMIT,
	type TaskViewCell,
	type TaskViewCellLimit,
	type TaskViewOptions,
	type TaskViewResult,
} from "@/lib/interaction-api";
import { cellKey } from "./view-utils";

/** Load-more state of one cell. */
export interface CellPagination {
	hasMore: boolean;
	isLoadingMore: boolean;
	onLoadMore: () => void;
	/** Stops an automatic load-more from retrying at once. */
	lastLoadMoreFailed?: boolean;
}

/** A column's header totals and load-more state: its own when the view has no
 *  swimlanes, one per swimlane (in `lanes`) when it has. */
export interface ColumnPagination extends CellPagination {
	totalCount?: number;
	fieldSum?: number;
	lanes?: Record<string, CellPagination>;
}

export const NO_SWIMLANE_KEY = "__all";

/** The options that list the tasks of one cell, for its next page. */
function cellListOptions(
	{
		columnBy,
		swimlaneBy,
		limit: _limit,
		columnKeys: _columnKeys,
		...filters
	}: TaskViewOptions,
	cell: TaskViewCell,
): ListTasksOptions {
	return {
		...filters,
		groupBy: columnBy,
		groupKey: cell.column,
		swimlaneBy,
		swimlaneKey: swimlaneBy ? cell.swimlane : undefined,
	};
}

/**
 * A board or table view loaded in one request, paged per column × swimlane
 * cell. "Load more" appends to the cached cell and remembers its depth, so a
 * later refetch of the view returns as many tasks as are on screen.
 */
export function useTaskView({
	projectId,
	options,
	pageSize,
	enabled,
}: {
	projectId: string;
	options: TaskViewOptions;
	/** Tasks a "load more" adds. */
	pageSize: number;
	enabled: boolean;
}) {
	const queryClient = useQueryClient();
	const queryKey = useMemo(
		() => ["projects", projectId, "tasks", "view", options] as const,
		[projectId, options],
	);
	// The columns asked for don't change what a cell holds.
	const { columnKeys: _columnKeys, ...scope } = options;
	const scopeKey = JSON.stringify([projectId, scope]);
	// How deep each cell of each scope has been loaded.
	const depths = useRef(new Map<string, Map<string, TaskViewCellLimit>>());

	const query = useQuery({
		queryKey,
		queryFn: () =>
			getTaskView(projectId, options, [
				...(depths.current.get(scopeKey)?.values() ?? []),
			]),
		enabled,
		staleTime: 15_000,
		// Listing more columns (more sprints) keeps the ones on screen.
		placeholderData: (previous, previousQuery) => {
			const prev = previousQuery?.queryKey[4];
			if (!previous || !prev) return undefined;
			const { columnKeys: _k, ...prevScope } = prev;
			return JSON.stringify([previousQuery.queryKey[1], prevScope]) === scopeKey
				? previous
				: undefined;
		},
	});

	const [loading, setLoading] = useState<Record<string, boolean>>({});
	const [failed, setFailed] = useState<Record<string, boolean>>({});
	// Read synchronously: scrolling asks many times before `loading` renders.
	const loadingRef = useRef(new Set<string>());

	const data = query.data;
	const loadMore = useCallback(
		async (column: string, swimlane: string) => {
			const key = cellKey(column, swimlane);
			const cell = queryClient
				.getQueryData<TaskViewResult>(queryKey)
				?.cells.find((c) => c.column === column && c.swimlane === swimlane);
			if (!cell?.next_cursor || loadingRef.current.has(key)) return;
			loadingRef.current.add(key);
			setLoading((prev) => ({ ...prev, [key]: true }));
			try {
				const page = await listAllTasks(projectId, {
					...cellListOptions(options, cell),
					pageSize,
					cursor: cell.next_cursor,
				});
				let depth = 0;
				queryClient.setQueryData<TaskViewResult>(queryKey, (old) =>
					old
						? {
								...old,
								cells: old.cells.map((c) => {
									if (c.column !== column || c.swimlane !== swimlane) return c;
									const held = new Set(c.items.map((task) => task.id));
									const items = [
										...c.items,
										...page.items.filter((task) => !held.has(task.id)),
									];
									depth = items.length;
									return { ...c, items, next_cursor: page.next_cursor ?? null };
								}),
							}
						: old,
				);
				if (depth > 0) {
					let cells = depths.current.get(scopeKey);
					if (!cells) {
						cells = new Map();
						depths.current.set(scopeKey, cells);
					}
					// The API returns no more than this for a cell on a refetch.
					const limit = Math.min(depth, MAX_VIEW_CELL_LIMIT);
					cells.set(key, { column, swimlane, limit });
					// A refetch already on its way asked for the old depth.
					if (queryClient.isFetching({ queryKey, exact: true }) > 0) {
						void queryClient.refetchQueries({ queryKey, exact: true });
					}
				}
				// No progress yet more to come counts as a failure, or an automatic
				// load-more would ask again at once, forever.
				const stalled = page.items.length === 0 && !!page.next_cursor;
				setFailed((prev) => ({ ...prev, [key]: stalled }));
			} catch (error) {
				console.error(error);
				setFailed((prev) => ({ ...prev, [key]: true }));
			} finally {
				loadingRef.current.delete(key);
				setLoading((prev) => ({ ...prev, [key]: false }));
			}
		},
		[queryClient, queryKey, projectId, options, pageSize, scopeKey],
	);

	/** Every loaded task once, in cell order. */
	const tasks = useMemo(() => {
		const seen = new Set<string>();
		return (data?.cells ?? []).flatMap((cell) =>
			cell.items.filter((task) => {
				if (seen.has(task.id)) return false;
				seen.add(task.id);
				return true;
			}),
		);
	}, [data]);

	/** Pagination and totals of the columns on screen. */
	const paginationFor = useCallback(
		(columnKeys: string[]): Record<string, ColumnPagination> => {
			if (!data) return {};
			const summed = !!options.sumField && options.sumField !== "count";
			const cellPagination = (
				column: string,
				cell: TaskViewCell | undefined,
				swimlane: string,
			): CellPagination => {
				const key = cellKey(column, swimlane);
				return {
					hasMore: !!cell?.next_cursor,
					isLoadingMore: !!loading[key],
					onLoadMore: () => void loadMore(column, swimlane),
					lastLoadMoreFailed: !!failed[key],
				};
			};
			return Object.fromEntries(
				columnKeys.map((column) => {
					const totals = data.columns.find((c) => c.key === column);
					const cells = data.cells.filter((c) => c.column === column);
					const own = options.swimlaneBy
						? undefined
						: cells.find((c) => c.swimlane === NO_SWIMLANE_KEY);
					return [
						column,
						{
							...cellPagination(column, own, NO_SWIMLANE_KEY),
							totalCount: totals?.total ?? 0,
							fieldSum: summed ? (totals?.field_sum ?? 0) : undefined,
							lanes: options.swimlaneBy
								? Object.fromEntries(
										cells.map((c) => [
											c.swimlane,
											cellPagination(column, c, c.swimlane),
										]),
									)
								: undefined,
						},
					];
				}),
			);
		},
		[data, options.sumField, options.swimlaneBy, loading, failed, loadMore],
	);

	return {
		data,
		tasks,
		paginationFor,
		isError: query.isError,
		isLoading: data === undefined && query.fetchStatus !== "idle",
	};
}
