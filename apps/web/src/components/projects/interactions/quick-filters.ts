import type { FilterConfig } from "@/lib/interaction-api";

/**
 * The quick filters a backlog, sprint or timeline page carries in its URL.
 * They narrow the active view's saved filters for whoever holds the link and
 * are never written to the view config.
 */
export interface QuickFilters {
	/** Member ids, and UNASSIGNED_ASSIGNEE_ID for tasks assigned to nobody. */
	assigneeIds: string[];
	taskTypeIds: string[];
	statusIds: string[];
	/** Epic ids, and NO_EPIC_FILTER_ID for the tasks under no epic. */
	epicIds: string[];
}

/** The value of the `assignee` param that stands for "assigned to nobody". */
export const UNASSIGNED_ASSIGNEE_ID = "unassigned";

/** The value of the `epic` param that stands for "under no epic". */
export const NO_EPIC_FILTER_ID = "none";

/** The search params the quick filters are kept in, each a comma-separated
 *  list of ids. An absent param means no filter on that field. */
export interface QuickFilterSearch {
	assignee?: string;
	type?: string;
	status?: string;
	epic?: string;
}

const NO_IDS: string[] = [];

export const EMPTY_QUICK_FILTERS: QuickFilters = {
	assigneeIds: NO_IDS,
	taskTypeIds: NO_IDS,
	statusIds: NO_IDS,
	epicIds: NO_IDS,
};

function idsParam(value: unknown): string | undefined {
	// A single all-digit id is parsed from the URL as a number.
	const raw =
		typeof value === "string"
			? value
			: typeof value === "number"
				? String(value)
				: "";
	const ids = parseIds(raw);
	return ids.length > 0 ? ids.join(",") : undefined;
}

function parseIds(value: string | undefined): string[] {
	if (!value) return NO_IDS;
	const ids = [
		...new Set(
			value
				.split(",")
				.map((id) => id.trim())
				.filter(Boolean),
		),
	];
	return ids.length > 0 ? ids : NO_IDS;
}

/**
 * `validateSearch` for the routes that render an InteractionLayout. It keeps
 * `taskId` (the open task, which the layout writes to the address bar itself)
 * so that a filter change does not drop it from the URL.
 */
export function parseInteractionSearch(
	search: Record<string, unknown>,
): QuickFilterSearch & { taskId?: string } {
	return {
		assignee: idsParam(search.assignee),
		type: idsParam(search.type),
		status: idsParam(search.status),
		epic: idsParam(search.epic),
		taskId: typeof search.taskId === "string" ? search.taskId : undefined,
	};
}

export function quickFiltersFromSearch(
	search: QuickFilterSearch,
): QuickFilters {
	return {
		assigneeIds: parseIds(search.assignee),
		taskTypeIds: parseIds(search.type),
		statusIds: parseIds(search.status),
		epicIds: parseIds(search.epic),
	};
}

export function quickFiltersToSearch(filters: QuickFilters): QuickFilterSearch {
	const param = (ids: string[]) => (ids.length > 0 ? ids.join(",") : undefined);
	return {
		assignee: param(filters.assigneeIds),
		type: param(filters.taskTypeIds),
		status: param(filters.statusIds),
		epic: param(filters.epicIds),
	};
}

export function hasQuickFilters(filters: QuickFilters): boolean {
	return (
		filters.assigneeIds.length > 0 ||
		filters.taskTypeIds.length > 0 ||
		filters.statusIds.length > 0 ||
		filters.epicIds.length > 0
	);
}

export function toggleId(ids: string[], id: string): string[] {
	return ids.includes(id) ? ids.filter((x) => x !== id) : [...ids, id];
}

/**
 * The selected ids that are among the options the view offers. A link can
 * carry ids the current view filters out, or that no longer exist; those are
 * ignored instead of being sent to the API. While the options are still
 * loading (`undefined`) the selection is kept as is, so a shared link does not
 * flash the unfiltered list first.
 */
export function selectedAmong(
	selectedIds: string[],
	optionIds: string[] | undefined,
): string[] {
	if (selectedIds.length === 0 || !optionIds) return selectedIds;
	const kept = selectedIds.filter((id) => optionIds.includes(id));
	return kept.length === selectedIds.length ? selectedIds : kept;
}

/** A view filter config that selects exactly `ids`. */
export function filterConfigOf(ids: string[]): FilterConfig {
	return {
		all: false,
		items: Object.fromEntries(ids.map((id) => [id, true as const])),
	};
}
