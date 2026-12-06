import type { TFunction } from "i18next";
import type { CustomFieldDefinition } from "@/lib/project-api";
import { EMPTY_QUICK_FILTERS, type QuickFilters } from "./quick-filters";

/**
 * The fields a view's quick filter bar can offer: every field the view filters
 * can narrow. A custom field's key is `cf:<field_key>`; the others are listed
 * below. Which of them a view shows (and in what order) is `ViewConfig.quick_filters`.
 */
export const QUICK_FILTER_BUILTIN_FIELDS = [
	{ key: "assignee", labelKey: "layout.shell.quickFilters.assignee" },
	{ key: "type", labelKey: "layout.shell.quickFilters.type" },
	{ key: "status", labelKey: "layout.shell.quickFilters.status" },
	{ key: "epic", labelKey: "layout.shell.quickFilters.epic" },
	{ key: "sprint", labelKey: "layout.shell.quickFilters.sprint" },
	{ key: "priority", labelKey: "layout.shell.quickFilters.priority" },
	{ key: "tags", labelKey: "layout.shell.quickFilters.tags" },
	{ key: "start_date", labelKey: "layout.shell.quickFilters.startDate" },
	{ key: "due_date", labelKey: "layout.shell.quickFilters.dueDate" },
	{ key: "story_points", labelKey: "layout.shell.quickFilters.storyPoints" },
] as const;

export type QuickFilterBuiltinKey =
	(typeof QUICK_FILTER_BUILTIN_FIELDS)[number]["key"];

/** What a view offers until its settings pick the fields. */
export const DEFAULT_QUICK_FILTER_FIELDS: readonly string[] = [
	"assignee",
	"type",
	"status",
	"epic",
];

const CUSTOM_PREFIX = "cf:";

export const customQuickFilterKey = (fieldKey: string) =>
	`${CUSTOM_PREFIX}${fieldKey}`;

/** The custom field key behind a quick filter key, or null for a built-in one. */
export function customFieldKeyOf(key: string): string | null {
	return key.startsWith(CUSTOM_PREFIX) ? key.slice(CUSTOM_PREFIX.length) : null;
}

/** The fields a view's bar lists: its saved choice, else the default set. */
export function resolveQuickFilterFields(
	saved: string[] | undefined,
): string[] {
	return saved && saved.length > 0 ? saved : [...DEFAULT_QUICK_FILTER_FIELDS];
}

/** Every field the settings can add to the bar, with its label. */
export function quickFilterFieldOptions(
	customFields: CustomFieldDefinition[],
	t: TFunction<"projects">,
): { key: string; label: string }[] {
	return [
		...QUICK_FILTER_BUILTIN_FIELDS.map((f) => ({
			key: f.key as string,
			label: t(f.labelKey),
		})),
		...customFields.map((cf) => ({
			key: customQuickFilterKey(cf.field_key),
			label: cf.display_name,
		})),
	];
}

/**
 * The quick filters that apply: a value picked for a field the bar does not
 * list (a link from a view with other fields, or a field the settings have
 * since removed) is ignored, because the user could neither see nor clear it.
 */
export function visibleQuickFilters(
	filters: QuickFilters,
	shown: readonly string[],
): QuickFilters {
	const has = (key: string) => shown.includes(key);
	const custom: QuickFilters["custom"] = {};
	for (const [fieldKey, value] of Object.entries(filters.custom)) {
		if (has(customQuickFilterKey(fieldKey))) custom[fieldKey] = value;
	}
	const E = EMPTY_QUICK_FILTERS;
	return {
		assigneeIds: has("assignee") ? filters.assigneeIds : E.assigneeIds,
		taskTypeIds: has("type") ? filters.taskTypeIds : E.taskTypeIds,
		statusIds: has("status") ? filters.statusIds : E.statusIds,
		epicIds: has("epic") ? filters.epicIds : E.epicIds,
		sprintIds: has("sprint") ? filters.sprintIds : E.sprintIds,
		priorities: has("priority") ? filters.priorities : E.priorities,
		tags: has("tags") ? filters.tags : E.tags,
		startDate: has("start_date") ? filters.startDate : E.startDate,
		dueDate: has("due_date") ? filters.dueDate : E.dueDate,
		storyPoints: has("story_points") ? filters.storyPoints : E.storyPoints,
		custom: Object.keys(custom).length > 0 ? custom : E.custom,
	};
}
