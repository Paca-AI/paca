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

interface AddMemberVariables {
	roleIds: string[];
	user?: { id: string; description: string };
	agent?: { id: string; handle: string };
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
		onError: (err: unknown, vars: AddMemberVariables) => {
			const code = getApiErrorCode(err);
			setError(
				code === ApiErrorCode.ProjectMemberAlreadyAdded
					? t("team.addMemberDialog.errors.alreadyAdded")
					: code === ApiErrorCode.ProjectAgentHandleConflict
						? t("team.addMemberDialog.errors.handleConflict", {
								handle: vars.agent?.handle ?? "",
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

	function handleSelectUser(next: User | null) {
		setSelectedUser(next);
		setError(null);
	}

	function handleSelectAgent(next: ChattableAgent | null) {
		setSelectedAgent(next);
		setError(null);
	}

	function handleSelectServiceAccount(next: ServiceAccount | null) {
		setSelectedServiceAccount(next);
		setError(null);
	}

	function handleRoleChange(ids: string[]) {
		setSelectedRoleIds(ids);
		setError(null);
	}

	function handleSubmit() {
		if (selectedRoleIds.length === 0) return;
		if (mode === "service_account" && selectedServiceAccount) {
			addMutation.mutate({
				roleIds: selectedRoleIds,
				serviceAccount: { id: selectedServiceAccount.id },
			});
			return;
		}
		if (mode === "agent" && selectedAgent) {
			addMutation.mutate({
				roleIds: selectedRoleIds,
				agent: { id: selectedAgent.id, handle: selectedAgent.handle },
			});
			return;
		}
		if (selectedUser) {
			addMutation.mutate({
				roleIds: selectedRoleIds,
				user: { id: selectedUser.id, description: description.trim() },
			});
		}
	}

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
		handleSelectUser,
		selectedAgent,
		handleSelectAgent,
		selectedServiceAccount,
		handleSelectServiceAccount,
		selectedRoleIds,
		handleRoleChange,
		description,
		setDescription,
		error,
		canInviteServiceAccounts,
		candidates,
		isSubmitting: addMutation.isPending,
		handleSubmit,
		canSubmit,
		handleClose,
	};
}
