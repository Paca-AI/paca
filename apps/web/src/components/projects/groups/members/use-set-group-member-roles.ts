import {
	type MutationMeta,
	useMutation,
	useQueryClient,
} from "@tanstack/react-query";
import {
	invalidateGroupAccess,
	setProjectGroupMemberRoles,
} from "@/lib/project-group-api";

/** Saves which roles somebody has in the group. `onDone` runs once the lists
 *  are up to date. */
export function useSetGroupMemberRoles(
	groupId: string,
	{
		meta,
		onDone,
		onError,
	}: {
		meta: MutationMeta;
		onDone: () => void;
		onError?: (error: unknown) => void;
	},
) {
	const queryClient = useQueryClient();
	return useMutation({
		meta,
		mutationFn: (vars: { accountId: string; roleIds: string[] }) =>
			setProjectGroupMemberRoles(groupId, vars.accountId, vars.roleIds),
		onError,
		// Also after an error: the member or the group may have changed.
		onSettled: async (_data, error) => {
			await invalidateGroupAccess(queryClient);
			if (!error) onDone();
		},
	});
}
