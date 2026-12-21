import { useQuery } from "@tanstack/react-query";

import { myProjectMembershipQueryOptions } from "@/lib/project-api";

/**
 * Whether the caller lacks a membership in the project. Some actions (chatting
 * with the project's agents, commenting) need one even when the caller's
 * actions allow them: a workspace-wide role such as the super admin's "*"
 * grants the actions without making the caller a member (#950).
 *
 * True only once the API has said so. While loading, on an error, without a
 * project id, or when the API does not report membership, it is false, so
 * the server's 403 stays the fallback.
 */
export function useIsNotProjectMember(projectId?: string): boolean {
	const { data } = useQuery({
		...myProjectMembershipQueryOptions(projectId ?? ""),
		enabled: !!projectId,
	});
	return data === false;
}
