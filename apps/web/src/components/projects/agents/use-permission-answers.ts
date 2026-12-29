import { useMutation } from "@tanstack/react-query";
import { useMemo } from "react";
import type { ChatPermissions } from "@/components/chat/chat-context";
import { useConversationAccess } from "@/hooks/use-conversation-access";
import { useIsNotProjectMember } from "@/hooks/use-project-membership";
import { answerPermissionRequest } from "@/lib/agent-api";
import { useMemberDirectory } from "@/lib/member-directory";

/** Lets a chat thread answer the permission requests of its conversation, in a
 *  project or (without projectId) in global chat. */
export function usePermissionAnswers(
	projectId: string | undefined,
	conversationId: string | null,
): ChatPermissions {
	const { canWrite } = useConversationAccess(projectId);
	const notMember = useIsNotProjectMember(projectId);
	// Global chat names nobody: its only reader is the one who answered.
	const getMember = useMemberDirectory(projectId ?? "");
	const { mutateAsync } = useMutation({
		mutationFn: (v: { requestId: string; optionId: string }) =>
			answerPermissionRequest(
				projectId,
				conversationId ?? "",
				v.requestId,
				v.optionId,
			),
	});

	const canAnswer = canWrite && !notMember && !!conversationId;
	return useMemo(
		() => ({
			canAnswer,
			answer: (requestId, optionId) => mutateAsync({ requestId, optionId }),
			nameOf: (id) => {
				const m = projectId ? getMember(id) : undefined;
				return m ? m.full_name || m.username : undefined;
			},
		}),
		[canAnswer, mutateAsync, getMember, projectId],
	);
}
