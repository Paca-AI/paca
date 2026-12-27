import { useQuery } from "@tanstack/react-query";
import { usePermissions } from "@/hooks/use-permissions";
import {
	canAddProjectsTo,
	projectGroupsQueryOptions,
} from "@/lib/project-group-api";

/** Whether the viewer can create a project: anywhere, or in some project group.
 *  The workspace-wide permissions do not show the second. */
export function useCanCreateProject(): boolean {
	const { hasPermission } = usePermissions();
	const { data: groups } = useQuery(projectGroupsQueryOptions);
	return hasPermission("projects:create") || !!groups?.some(canAddProjectsTo);
}
