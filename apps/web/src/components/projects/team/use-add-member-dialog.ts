import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { usePermissions } from "@/hooks/use-permissions";
import type { User } from "@/lib/admin-api";
import type { ChattableAgent } from "@/lib/agent-api";
import { ApiErrorCode, getApiErrorCode } from "@/lib/api-error";
import { invalidateMemberDirectory } from "@/lib/member-directory";
import { addProjectMember, projectMembersKey } from "@/lib/project-api";
import type { ServiceAccount } from "@/lib/service-account-api";
import {
	type AddMemberMode,
	useAddMemberCandidates,
} from "./use-add-member-candidates";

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
	const { hasPermission: can } = usePermissions();
	const canReadUsers = can("users:read");
	const canInviteServiceAccounts = can("service_accounts:read");

	const [mode, setMode] = useState<AddMemberMode>("user");
	const [selectedServiceAccount, setSelectedServiceAccount] =
		useState<ServiceAccount | null>(null);
	const [selectedUser, setSelectedUser] = useState<User | null>(null);
	const [selectedAgent, setSelectedAgent] = useState<ChattableAgent | null>(
		null,
	);
	const [selectedRoleIds, setSelectedRoleIds] = useState<string[]>([]);
	const [description, setDescription] = useState("");
	const [error, setError] = useState<string | null>(null);

	const candidates = useAddMemberCandidates({
		open,
		mode,
		projectId,
		canReadUsers,
		canInviteServiceAccounts,
	});

	const addMutation = useMutation({
		meta: { success: "added", subject: "teamMember" },
		mutationFn: () => {
			if (selectedRoleIds.length === 0) {
				return Promise.reject(new Error("Role is required"));
			}
			if (mode === "service_account") {
				if (!selectedServiceAccount) {
					return Promise.reject(new Error("Service account is required"));
				}
				return addProjectMember(projectId, {
					service_account_id: selectedServiceAccount.id,
					role_ids: selectedRoleIds,
				});
			}
			if (mode === "agent") {
				if (!selectedAgent) {
					return Promise.reject(new Error("Agent is required"));
				}
				return addProjectMember(projectId, {
					agent_id: selectedAgent.id,
					role_ids: selectedRoleIds,
				});
			}
			if (!selectedUser) {
				return Promise.reject(new Error("User is required"));
			}
			return addProjectMember(projectId, {
				user_id: selectedUser.id,
				role_ids: selectedRoleIds,
				description: description.trim(),
			});
		},
		onSuccess: async () => {
			await queryClient.invalidateQueries({
				queryKey: projectMembersKey(projectId),
			});
			invalidateMemberDirectory(projectId);
			handleClose();
		},
		onError: (err: unknown) => {
			const code = getApiErrorCode(err);
			setError(
				code === ApiErrorCode.ProjectMemberAlreadyAdded
					? t("team.addMemberDialog.errors.alreadyAdded")
					: code === ApiErrorCode.ProjectAgentHandleConflict
						? t("team.addMemberDialog.errors.handleConflict", {
								handle: selectedAgent?.handle ?? "",
							})
						: code === ApiErrorCode.ProjectAgentNotInvitable
							? t("team.addMemberDialog.errors.agentNotInvitable")
							: code === ApiErrorCode.AgentProjectNotAllowed
								? t("team.addMemberDialog.errors.agentNotAllowed")
								: code === ApiErrorCode.Forbidden
									? t("team.addMemberDialog.errors.roleForbidden")
									: code === ApiErrorCode.RoleNotAttachable ||
											code === ApiErrorCode.RoleNotFound
										? t("team.addMemberDialog.errors.roleNotFound")
										: t("team.addMemberDialog.errors.addFailed"),
			);
		},
	});

	function handleClose() {
		setMode("user");
		setSelectedUser(null);
		setSelectedAgent(null);
		setSelectedServiceAccount(null);
		setSelectedRoleIds([]);
		candidates.resetSearch();
		setDescription("");
		setError(null);
		onOpenChange(false);
	}

	function handleModeChange(next: AddMemberMode) {
		setMode(next);
		setSelectedUser(null);
		setSelectedAgent(null);
		setSelectedServiceAccount(null);
		setError(null);
	}

	const canSubmit =
		selectedRoleIds.length > 0 &&
		!addMutation.isPending &&
		(mode === "agent"
			? !!selectedAgent
			: mode === "service_account"
				? !!selectedServiceAccount
				: !!selectedUser);

	return {
		mode,
		handleModeChange,
		selectedUser,
		setSelectedUser,
		selectedAgent,
		setSelectedAgent,
		selectedServiceAccount,
		setSelectedServiceAccount,
		selectedRoleIds,
		setSelectedRoleIds,
		description,
		setDescription,
		error,
		canInviteServiceAccounts,
		candidates,
		addMutation,
		canSubmit,
		handleClose,
	};
}
