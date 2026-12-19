import { usePermissions } from "@/hooks/use-permissions";
import { useProjectPermissions } from "@/hooks/use-project-permissions";
import {
	type InteractionPageAccess,
	interactionPageAccess,
} from "@/lib/interaction-page-access";

/**
 * The Interactions pages (Timeline, backlog, sprints) open to the caller in a
 * project, from their workspace-wide and project actions. An empty project id
 * means "not in a project" and only the workspace-wide actions count.
 */
export function useInteractionPageAccess(
	projectId: string,
): InteractionPageAccess {
	const { hasPermission } = usePermissions();
	const { hasProjectPermission } = useProjectPermissions(projectId);
	return interactionPageAccess(
		(action) => hasPermission(action) || hasProjectPermission(action),
	);
}
