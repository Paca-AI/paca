import { useQuery } from "@tanstack/react-query";
import { projectQueryOptions } from "@/lib/project-api";
import { type ProjectPage, parseHiddenPages } from "@/lib/project-pages";

/**
 * The pages a project hides from navigation, for everyone in it, admins
 * included. Nothing is hidden outside a project (an empty id) or while the
 * project is loading or cannot be read.
 */
export function useHiddenPages(projectId: string): readonly ProjectPage[] {
	const { data: project } = useQuery({
		...projectQueryOptions(projectId),
		enabled: !!projectId,
	});
	return parseHiddenPages(project?.settings);
}
