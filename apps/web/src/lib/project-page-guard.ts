import type { QueryClient } from "@tanstack/react-query";
import { redirect } from "@tanstack/react-router";
import { projectQueryOptions } from "@/lib/project-api";
import { type ProjectPage, parseHiddenPages } from "@/lib/project-pages";
import {
	resolveStartPage,
	START_PAGE_PROJECT_PAGE,
} from "@/lib/project-start-page";

/**
 * For a route's beforeLoad: sends a direct link to a page the project hides
 * to the project index, which opens the project's start page.
 *
 * It never loops. The index resolves to a page the project hides only when
 * none of the Interactions pages is left (see resolveStartPage), and then to
 * Timeline; a hidden page that the index would open anyway renders instead
 * of redirecting. Docs and Files are never a start page.
 *
 * A project that cannot be read redirects nowhere: the page then loads as it
 * did before the setting and reports what is wrong.
 */
export async function redirectIfPageHidden(
	queryClient: QueryClient,
	projectId: string,
	page: ProjectPage,
): Promise<void> {
	const project = await queryClient
		.ensureQueryData({ ...projectQueryOptions(projectId), retry: false })
		.catch(() => undefined);
	if (!project || !parseHiddenPages(project.settings).includes(page)) return;

	if (page === "timeline" || page === "backlog" || page === "sprints") {
		const target = await resolveStartPage(queryClient, projectId);
		if (START_PAGE_PROJECT_PAGE[target.page] === page) return;
	}
	throw redirect({ to: "/projects/$projectId", params: { projectId } });
}
