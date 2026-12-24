import { useEffectiveActions } from "@/hooks/use-effective-actions";

export interface ConversationAccess {
	/** May open the conversations list and transcripts. */
	canRead: boolean;
	/** May start, reply to, stop, rename and delete conversations. */
	canWrite: boolean;
	/** True while the permissions are in flight; both flags are false then,
	 *  exactly as for a confirmed denial. */
	isLoading: boolean;
}

/**
 * What the caller may do with agent conversations: inside a project when
 * `projectId` is given, in global chat (global agents, outside any project)
 * when it is omitted.
 *
 * Global chat needs `conversations:read` to be of any use, since starting a
 * chat goes on to load the conversation, so `canWrite` is false there without
 * it.
 */
export function useConversationAccess(projectId?: string): ConversationAccess {
	const { has, isLoading } = useEffectiveActions(projectId);
	const canRead = has("conversations:read");
	const canWrite =
		has("conversations:write") && (projectId !== undefined || canRead);
	return { canRead, canWrite, isLoading };
}
