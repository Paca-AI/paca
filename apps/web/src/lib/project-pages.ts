/** projects.settings key for the pages a project hides from navigation. */
export const PAGES_KEY = "pages";

/**
 * The pages a project can hide, in the order the API and the settings card
 * list them. Hiding one only changes navigation (the sidebar, the go-to
 * shortcuts, the start page and direct links); roles still decide what data
 * someone may read.
 */
export const PROJECT_PAGES = [
	"timeline",
	"backlog",
	"sprints",
	"docs",
	"files",
] as const;
export type ProjectPage = (typeof PROJECT_PAGES)[number];

const isRecord = (value: unknown): value is Record<string, unknown> =>
	typeof value === "object" && value !== null && !Array.isArray(value);

/**
 * The pages a project's settings hide, in canonical order. Anything the
 * settings hold that is not a known page is ignored, so a bad value never
 * hides a page.
 */
export function parseHiddenPages(
	settings: Record<string, unknown> | undefined,
): ProjectPage[] {
	const pages = settings?.[PAGES_KEY];
	const hidden =
		isRecord(pages) && Array.isArray(pages.hidden) ? pages.hidden : [];
	return PROJECT_PAGES.filter((page) => hidden.includes(page));
}

/**
 * The project's settings with the hidden pages replaced, everything else
 * kept: PATCH replaces the settings object as a whole. The list is stored
 * without duplicates and in canonical order, as the API expects.
 */
export function withHiddenPages(
	settings: Record<string, unknown> | undefined,
	hidden: readonly ProjectPage[],
): Record<string, unknown> {
	const pages = settings?.[PAGES_KEY];
	return {
		...(settings ?? {}),
		[PAGES_KEY]: {
			...(isRecord(pages) ? pages : {}),
			hidden: PROJECT_PAGES.filter((page) => hidden.includes(page)),
		},
	};
}
