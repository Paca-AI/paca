import type {
	CustomFieldFilterConfig,
	DateRangeFilter,
	FilterConfig,
	NumberRangeFilter,
} from "@/lib/interaction-api";
import { PRIORITY_LEVELS } from "./priority";

/**
 * The quick filters a backlog, sprint or timeline page carries in its URL.
 * They narrow the active view's saved filters for whoever holds the link and
 * are never written to the view config.
 */
export interface QuickFilters {
	/** Member ids, and UNASSIGNED_ASSIGNEE_ID for tasks assigned to nobody. */
	assigneeIds: string[];
	/** Member ids. */
	reporterIds: string[];
	taskTypeIds: string[];
	statusIds: string[];
	/** Epic ids, and NO_EPIC_FILTER_ID for the tasks under no epic. */
	epicIds: string[];
	sprintIds: string[];
	/** Priority buckets ("0" None … "4" Critical), as in the view's importance filter. */
	priorities: string[];
	/** Tasks carrying any of these tags. */
	tags: string[];
	startDate: DateRangeFilter;
	dueDate: DateRangeFilter;
	storyPoints: NumberRangeFilter;
	/** Custom field filters by field key, in the shape a view saves them. */
	custom: Record<string, CustomFieldFilterConfig>;
}

/** What a custom field filter looks like in the address bar (compact: the
 *  picked values are listed, not wrapped in a FilterConfig). */
export interface QuickCustomSearchValue {
	values?: string[];
	min?: number;
	max?: number;
	after?: string;
	before?: string;
	contains?: string;
}

/** The value of the `assignee` param that stands for "assigned to nobody". */
export const UNASSIGNED_ASSIGNEE_ID = "unassigned";

/** The value of the `epic` param that stands for "under no epic". */
export const NO_EPIC_FILTER_ID = "none";

/** The search params the quick filters are kept in, each a comma-separated
 *  list of ids. An absent param means no filter on that field. */
export interface QuickFilterSearch {
	assignee?: string;
	reporter?: string;
	type?: string;
	status?: string;
	epic?: string;
	sprint?: string;
	priority?: string;
	/** Tags are free text, so they are a list, not a comma-separated string. */
	tags?: string[];
	/** A range as "from~to"; either side may be empty. */
	start?: string;
	due?: string;
	points?: string;
	/** Custom field filters by field key. */
	cf?: Record<string, QuickCustomSearchValue>;
}

const NO_IDS: string[] = [];
const NO_DATE_RANGE: DateRangeFilter = {};
const NO_NUMBER_RANGE: NumberRangeFilter = {};
const NO_CUSTOM: Record<string, CustomFieldFilterConfig> = {};

export const EMPTY_QUICK_FILTERS: QuickFilters = {
	assigneeIds: NO_IDS,
	reporterIds: NO_IDS,
	taskTypeIds: NO_IDS,
	statusIds: NO_IDS,
	epicIds: NO_IDS,
	sprintIds: NO_IDS,
	priorities: NO_IDS,
	tags: NO_IDS,
	startDate: NO_DATE_RANGE,
	dueDate: NO_DATE_RANGE,
	storyPoints: NO_NUMBER_RANGE,
	custom: NO_CUSTOM,
};

const RANGE_SEPARATOR = "~";

const UUID_PATTERN =
	/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

const isUuid = (id: string) => UUID_PATTERN.test(id);

const PRIORITY_IDS = new Set(
	PRIORITY_LEVELS.map((level) => String(level.value)),
);

/** A real calendar day as "YYYY-MM-DD", the only form the API takes. */
function isDay(value: string): boolean {
	if (!/^\d{4}-\d{2}-\d{2}$/.test(value)) return false;
	const time = Date.parse(`${value}T00:00:00Z`);
	return !Number.isNaN(time) && new Date(time).toISOString().startsWith(value);
}

/** A whole number short enough for the API to read as an integer. */
const isWholeNumber = (value: string) => /^-?\d{1,9}$/.test(value);

/**
 * The ids of a param that `isValid` accepts. The API answers 400 to a list
 * request carrying a value it cannot read, and the view would then show no
 * tasks at all, so a value a link got wrong is left out instead.
 */
function idsParam(
	value: unknown,
	isValid: (id: string) => boolean,
): string | undefined {
	// A single all-digit id is parsed from the URL as a number.
	const raw =
		typeof value === "string"
			? value
			: typeof value === "number"
				? String(value)
				: "";
	const ids = parseIds(raw).filter(isValid);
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

function isRecord(value: unknown): value is Record<string, unknown> {
	return typeof value === "object" && value !== null && !Array.isArray(value);
}

function tagsParam(value: unknown): string[] | undefined {
	if (!Array.isArray(value)) return undefined;
	const tags = [
		...new Set(
			value
				.filter((v): v is string => typeof v === "string")
				.map((v) => v.trim())
				.filter(Boolean),
		),
	];
	return tags.length > 0 ? tags : undefined;
}

/** "from~to" → its two sides; an absent or empty side is left out. */
function splitRange(value: unknown): [string | undefined, string | undefined] {
	if (typeof value !== "string") return [undefined, undefined];
	const [from, to] = value.split(RANGE_SEPARATOR);
	return [from?.trim() || undefined, to?.trim() || undefined];
}

/** A range param with the sides `isValid` rejects left out. */
function rangeParam(
	value: unknown,
	isValid: (side: string) => boolean,
): string | undefined {
	const [from, to] = splitRange(value).map((side) =>
		side && isValid(side) ? side : undefined,
	);
	return from || to ? `${from ?? ""}${RANGE_SEPARATOR}${to ?? ""}` : undefined;
}

function finiteNumber(value: unknown): number | undefined {
	const n = typeof value === "string" ? Number(value) : value;
	return typeof n === "number" && Number.isFinite(n) ? n : undefined;
}

function cleanCustomSearch(value: unknown): QuickCustomSearchValue | undefined {
	if (!isRecord(value)) return undefined;
	const out: QuickCustomSearchValue = {};
	const values = tagsParam(value.values);
	if (values) out.values = values;
	const min = finiteNumber(value.min);
	if (min !== undefined) out.min = min;
	const max = finiteNumber(value.max);
	if (max !== undefined) out.max = max;
	if (typeof value.after === "string" && value.after) out.after = value.after;
	if (typeof value.before === "string" && value.before) {
		out.before = value.before;
	}
	if (typeof value.contains === "string" && value.contains) {
		out.contains = value.contains;
	}
	return Object.keys(out).length > 0 ? out : undefined;
}

function customParam(
	value: unknown,
): Record<string, QuickCustomSearchValue> | undefined {
	if (!isRecord(value)) return undefined;
	const out: Record<string, QuickCustomSearchValue> = {};
	for (const [key, entry] of Object.entries(value)) {
		const clean = cleanCustomSearch(entry);
		if (key && clean) out[key] = clean;
	}
	return Object.keys(out).length > 0 ? out : undefined;
}

function selectorIds(config: FilterConfig | undefined): string[] {
	if (!config || config.all) return NO_IDS;
	return Object.entries(config.items ?? {})
		.filter(([, v]) => v === true)
		.map(([id]) => id);
}

function customFromSearch(
	cf: Record<string, QuickCustomSearchValue> | undefined,
): Record<string, CustomFieldFilterConfig> {
	if (!cf) return NO_CUSTOM;
	const out: Record<string, CustomFieldFilterConfig> = {};
	for (const [key, v] of Object.entries(cf)) {
		const { values, ...rest } = v;
		out[key] = values?.length
			? { ...rest, selector: filterConfigOf(values) }
			: rest;
	}
	return out;
}

function customToSearch(
	custom: Record<string, CustomFieldFilterConfig>,
): Record<string, QuickCustomSearchValue> | undefined {
	const out: Record<string, QuickCustomSearchValue> = {};
	for (const [key, f] of Object.entries(custom)) {
		const { selector, ...rest } = f;
		const clean = cleanCustomSearch({
			...rest,
			values: selectorIds(selector),
		});
		if (clean) out[key] = clean;
	}
	return Object.keys(out).length > 0 ? out : undefined;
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
		assignee: idsParam(
			search.assignee,
			(id) => id === UNASSIGNED_ASSIGNEE_ID || isUuid(id),
		),
		reporter: idsParam(search.reporter, isUuid),
		type: idsParam(search.type, isUuid),
		status: idsParam(search.status, isUuid),
		epic: idsParam(search.epic, (id) => id === NO_EPIC_FILTER_ID || isUuid(id)),
		sprint: idsParam(search.sprint, isUuid),
		priority: idsParam(search.priority, (id) => PRIORITY_IDS.has(id)),
		tags: tagsParam(search.tags),
		start: rangeParam(search.start, isDay),
		due: rangeParam(search.due, isDay),
		points: rangeParam(search.points, isWholeNumber),
		cf: customParam(search.cf),
		taskId: typeof search.taskId === "string" ? search.taskId : undefined,
	};
}

export function quickFiltersFromSearch(
	search: QuickFilterSearch,
): QuickFilters {
	return {
		assigneeIds: parseIds(search.assignee),
		reporterIds: parseIds(search.reporter),
		taskTypeIds: parseIds(search.type),
		statusIds: parseIds(search.status),
		epicIds: parseIds(search.epic),
		sprintIds: parseIds(search.sprint),
		priorities: parseIds(search.priority),
		tags: search.tags?.length ? search.tags : NO_IDS,
		startDate: dateRangeFromParam(search.start),
		dueDate: dateRangeFromParam(search.due),
		storyPoints: numberRangeFromParam(search.points),
		custom: customFromSearch(search.cf),
	};
}

function dateRangeFromParam(value: string | undefined): DateRangeFilter {
	const [after, before] = splitRange(value);
	return after || before ? { after, before } : NO_DATE_RANGE;
}

function numberRangeFromParam(value: string | undefined): NumberRangeFilter {
	const [min, max] = splitRange(value);
	const range = { min: finiteNumber(min), max: finiteNumber(max) };
	return range.min !== undefined || range.max !== undefined
		? range
		: NO_NUMBER_RANGE;
}

function rangeToParam(from: unknown, to: unknown): string | undefined {
	const a = from == null ? "" : String(from);
	const b = to == null ? "" : String(to);
	return a || b ? `${a}${RANGE_SEPARATOR}${b}` : undefined;
}

export function quickFiltersToSearch(filters: QuickFilters): QuickFilterSearch {
	const param = (ids: string[]) => (ids.length > 0 ? ids.join(",") : undefined);
	return {
		assignee: param(filters.assigneeIds),
		reporter: param(filters.reporterIds),
		type: param(filters.taskTypeIds),
		status: param(filters.statusIds),
		epic: param(filters.epicIds),
		sprint: param(filters.sprintIds),
		priority: param(filters.priorities),
		tags: filters.tags.length > 0 ? filters.tags : undefined,
		start: rangeToParam(filters.startDate.after, filters.startDate.before),
		due: rangeToParam(filters.dueDate.after, filters.dueDate.before),
		points: rangeToParam(filters.storyPoints.min, filters.storyPoints.max),
		cf: customToSearch(filters.custom),
	};
}

/**
 * A change to the quick filters: the fields to replace, worked out from the
 * filters in effect when it is applied.
 */
export type QuickFilterUpdate = (
	current: QuickFilters,
) => Partial<QuickFilters>;

/**
 * The search params once `update` is applied to the filters `search` holds.
 * A change is applied to the search params of the moment, not to the filters
 * the bar was last rendered with: a navigation takes a while to reach the
 * page, and a second change made meanwhile must build on the first.
 */
export function updateQuickFilterSearch(
	search: QuickFilterSearch,
	update: QuickFilterUpdate,
): QuickFilterSearch {
	const current = quickFiltersFromSearch(search);
	return quickFiltersToSearch({ ...current, ...update(current) });
}

export function hasQuickFilters(filters: QuickFilters): boolean {
	return (
		filters.assigneeIds.length > 0 ||
		filters.reporterIds.length > 0 ||
		filters.taskTypeIds.length > 0 ||
		filters.statusIds.length > 0 ||
		filters.epicIds.length > 0 ||
		filters.sprintIds.length > 0 ||
		filters.priorities.length > 0 ||
		filters.tags.length > 0 ||
		isRangeSet(filters.startDate.after, filters.startDate.before) ||
		isRangeSet(filters.dueDate.after, filters.dueDate.before) ||
		isRangeSet(filters.storyPoints.min, filters.storyPoints.max) ||
		Object.keys(filters.custom).length > 0
	);
}

function isRangeSet(from: unknown, to: unknown): boolean {
	return (from != null && from !== "") || (to != null && to !== "");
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
