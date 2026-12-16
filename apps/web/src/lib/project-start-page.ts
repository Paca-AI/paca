import type { QueryClient } from "@tanstack/react-query";
import { sprintsInfiniteQueryOptions } from "@/lib/interaction-api";
import { projectQueryOptions } from "@/lib/project-api";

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

/**
 * Where opening a project leads, from its start page setting.
 *
 * Nothing here fails: a project that can't be read opens on Timeline, as every
 * project did before the setting, and sprints that can't be listed count as no
 * open sprint. The screen it leads to reports what is wrong, and retries on
 * its own; a failed read is not retried here, where it would only hold the
 * project closed.
 */
export async function resolveStartPage(
	queryClient: QueryClient,
	projectId: string,
): Promise<StartPageTarget> {
	const project = await queryClient
		.ensureQueryData({ ...projectQueryOptions(projectId), retry: false })
		.catch(() => undefined);
	const page = parseStartPage(project?.settings);
	if (page !== "sprint") return { page };

	// The sidebar lists the open sprints from this same query.
	const open = await queryClient
		.ensureInfiniteQueryData({
			...sprintsInfiniteQueryOptions(projectId, { status: ["active"] }),
			retry: false,
		})
		.catch(() => undefined);
	const sprint = open?.pages[0]?.items[0];
	return sprint ? { page: "sprint", sprintId: sprint.id } : { page: "backlog" };
}
