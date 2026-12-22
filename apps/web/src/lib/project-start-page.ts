import type { QueryClient } from "@tanstack/react-query";
import { myPermissionsQueryOptions } from "@/lib/admin-api";
import { sprintsInfiniteQueryOptions } from "@/lib/interaction-api";
import { interactionPageAccessFromActions } from "@/lib/interaction-page-access";
import {
	myProjectAccessQueryOptions,
	projectQueryOptions,
} from "@/lib/project-api";
import { type ProjectPage, parseHiddenPages } from "@/lib/project-pages";

/** projects.settings key for the screen a project opens on. */
export const START_PAGE_KEY = "start_page";

/**
 * The screens a project can open on. "sprint" is the project's open sprint,
 * and the backlog while it has none.
 */
export const START_PAGES = ["timeline", "sprint", "backlog"] as const;
export type StartPage = (typeof START_PAGES)[number];

/** The start page a project's settings ask for: Timeline unless they name
 *  another one. */
export function parseStartPage(
	settings: Record<string, unknown> | undefined,
): StartPage {
	const value = settings?.[START_PAGE_KEY];
	return START_PAGES.find((page) => page === value) ?? "timeline";
}

export type StartPageTarget =
	| { page: "timeline" | "backlog" }
	| { page: "sprint"; sprintId: string };

/** The page of settings.pages.hidden each start page is on. */
export const START_PAGE_PROJECT_PAGE = {
	timeline: "timeline",
	backlog: "backlog",
	sprint: "sprints",
} as const satisfies Record<StartPage, ProjectPage>;

/** Whether the user may open each start page, from their actions. */
type StartPageAccess = Record<StartPage, boolean>;

/**
 * The start pages open to the user, from their workspace-wide and project
 * actions. Undefined when either cannot be read: the caller then goes where it
 * did before start pages followed permissions.
 */
async function readStartPageAccess(
	queryClient: QueryClient,
	projectId: string,
): Promise<StartPageAccess | undefined> {
	try {
		const [globalActions, projectActions] = await Promise.all([
			queryClient.ensureQueryData(myPermissionsQueryOptions),
			queryClient
				.ensureQueryData(myProjectAccessQueryOptions(projectId))
				.then((access) => access.actions),
		]);
		const access = interactionPageAccessFromActions(
			globalActions,
			projectActions,
		);
		return {
			timeline: access.timeline,
			backlog: access.backlog,
			sprint: access.sprints,
		};
	} catch {
		return undefined;
	}
}

/**
 * Where opening a project leads, from its start page setting and the pages
 * the user may open.
 *
 * A start page the user may not open, or that the project hides, gives way to
 * the first of Timeline, the backlog and the open sprint that is neither. When
 * none is left, it is Timeline, as before: the page itself then says what is
 * missing. The Timeline route lets a hidden Timeline render in that case (see
 * lib/project-page-guard.ts), so nothing redirects back here. Docs and Files
 * are never a start page: the docs index itself redirects here.
 *
 * Nothing here fails: a project that can't be read opens on Timeline, as every
 * project did before the setting, sprints that can't be listed count as no
 * open sprint, and permissions that can't be read let every page count as
 * open. The screen it leads to reports what is wrong, and retries on its own;
 * a failed read is not retried here, where it would only hold the project
 * closed.
 */
export async function resolveStartPage(
	queryClient: QueryClient,
	projectId: string,
): Promise<StartPageTarget> {
	const [project, access] = await Promise.all([
		queryClient
			.ensureQueryData({ ...projectQueryOptions(projectId), retry: false })
			.catch(() => undefined),
		readStartPageAccess(queryClient, projectId),
	]);
	const configured = parseStartPage(project?.settings);
	const hidden = parseHiddenPages(project?.settings);
	const allowed = (page: StartPage) =>
		(access?.[page] ?? true) && !hidden.includes(START_PAGE_PROJECT_PAGE[page]);

	const candidates = [
		...new Set<StartPage>([configured, "timeline", "backlog", "sprint"]),
	];
	for (const page of candidates) {
		if (!allowed(page)) continue;
		if (page !== "sprint") return { page };

		// The sidebar lists the open sprints from this same query.
		const open = await queryClient
			.ensureInfiniteQueryData({
				...sprintsInfiniteQueryOptions(projectId, { status: ["active"] }),
				retry: false,
			})
			.catch(() => undefined);
		const sprint = open?.pages[0]?.items[0];
		if (sprint) return { page: "sprint", sprintId: sprint.id };
		// A project that opens on its sprint opens on the backlog while none
		// is open.
		if (configured === "sprint" && allowed("backlog")) {
			return { page: "backlog" };
		}
	}
	return { page: "timeline" };
}
