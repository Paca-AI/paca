import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { invalidateMemberDirectory } from "@/lib/member-directory";
import { addProjectMember, projectMembersKey } from "@/lib/project-api";
import { addMemberErrorKey } from "./member-errors";
import { useMemberSelection } from "./use-member-selection";

interface AddMemberVariables {
	roleIds: string[];
	user?: { id: string; description: string };
	agent?: { id: string };
	serviceAccount?: { id: string };
}

export function useAddMemberDialog({
	open,
	onOpenChange,
	projectId,
}: {
	open: boolean;
	onOpenChange: (open: boolean) => void;
	projectId: string;
}) {
	const { t } = useTranslation("projects");
	const queryClient = useQueryClient();
	const [description, setDescription] = useState("");
	const [error, setError] = useState<string | null>(null);

	const selection = useMemberSelection({
		open,
		projectId,
		onChange: () => setError(null),
	});

	const addMutation = useMutation({
		meta: { success: "added", subject: "teamMember" },
		mutationFn: (vars: AddMemberVariables) => {
			if (vars.agent) {
				return addProjectMember(projectId, {
					agent_id: vars.agent.id,
					role_ids: vars.roleIds,
				});
			}
			if (vars.serviceAccount) {
				return addProjectMember(projectId, {
					service_account_id: vars.serviceAccount.id,
					role_ids: vars.roleIds,
				});
			}
			if (vars.user) {
				return addProjectMember(projectId, {
					user_id: vars.user.id,
					role_ids: vars.roleIds,
					description: vars.user.description,
				});
			}
			return Promise.reject(new Error("Member selection is required"));
		},
		onSuccess: async () => {
			await queryClient.invalidateQueries({
				queryKey: projectMembersKey(projectId),
			});
			invalidateMemberDirectory(projectId);
			handleClose();
		},
		onError: (err: unknown) => setError(t(addMemberErrorKey(err) as never)),
	});

	function handleSubmit() {
		const { mode, pickedId, roleIds } = selection;
		if (roleIds.length === 0 || !pickedId) return;
		const picked = { id: pickedId };
		addMutation.mutate({
			roleIds,
			...(mode === "service_account"
				? { serviceAccount: picked }
				: mode === "agent"
					? { agent: picked }
					: { user: { ...picked, description: description.trim() } }),
		});
	}

	function handleClose() {
		selection.reset();
		setDescription("");
		setError(null);
		onOpenChange(false);
	}

	const canSubmit =
		selection.roleIds.length > 0 &&
		!!selection.pickedId &&
		!addMutation.isPending;

	return {
		selection,
		description,
		setDescription,
		error,
		isSubmitting: addMutation.isPending,
		handleSubmit,
		canSubmit,
		handleClose,
	};
}
