import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { useRoleChoices } from "@/components/admin/global-roles/use-role-choices";
import { projectPermissionBadgeClass } from "@/components/projects/roles/utils";
import { enrichRoles } from "@/components/shared/role-badge";
import { RoleChangeDialog } from "@/components/shared/role-change-dialog";
import { RoleChangeTrigger } from "@/components/shared/role-change-trigger";
import { ApiErrorCode, getApiErrorCode } from "@/lib/api-error";
import { invalidateMemberDirectory } from "@/lib/member-directory";
import { type ProjectMember, projectMembersKey } from "@/lib/project-api";
import { memberAvatar } from "@/lib/provider-logos";
import { type Role, replaceMemberRoles } from "@/lib/role-api";

// ── Member role control (badges + a button that opens a dialog) ──────────────
//
// Same flow as the users page: the member's role badges, a "Change role"
// button, and a dialog with the roles multi-select and an Assign button.

export function RoleChip({
	member,
	projectId,
	roles,
}: {
	member: ProjectMember;
	projectId: string;
	roles: Role[];
}) {
	const { t } = useTranslation("projects");
	const [open, setOpen] = useState(false);

	return (
		<>
			<RoleChangeTrigger
				roles={enrichRoles(member.roles, roles)}
				label={t("team.roleChip.changeRole")}
				onClick={() => setOpen(true)}
			/>
			<MemberRoleDialog
				member={member}
				projectId={projectId}
				open={open}
				onOpenChange={setOpen}
			/>
		</>
	);
}

function MemberRoleDialog({
	member,
	projectId,
	open,
	onOpenChange,
}: {
	member: ProjectMember;
	projectId: string;
	open: boolean;
	onOpenChange: (open: boolean) => void;
}) {
	const { t } = useTranslation("projects");
	const queryClient = useQueryClient();
	const [error, setError] = useState<string | null>(null);
	const currentIds = member.roles.map((r) => r.id);
	// Every role assignable in the project, not just those held by loaded members.
	const { roles, knownRoles, remote, status } = useRoleChoices(
		open,
		currentIds,
		projectId,
	);

	const handleOpenChange = (next: boolean) => {
		if (!next) setError(null);
		onOpenChange(next);
	};

	const mutation = useMutation({
		meta: { success: "updated", subject: "memberRoles" },
		mutationFn: (roleIds: string[]) =>
			replaceMemberRoles(projectId, member.id, roleIds),
		onError: (err: unknown) => {
			const code = getApiErrorCode(err);
			void queryClient.invalidateQueries({
				queryKey: projectMembersKey(projectId),
			});
			invalidateMemberDirectory(projectId);
			setError(
				code === ApiErrorCode.ProjectMemberNotFound
					? t("team.roleChip.errors.memberNotFound")
					: code === ApiErrorCode.Forbidden
						? t("team.roleChip.errors.roleForbidden")
						: code === ApiErrorCode.RoleNotAttachable ||
								code === ApiErrorCode.RoleNotFound
							? t("team.roleChip.errors.roleNotFound")
							: t("team.roleChip.errors.changeFailed"),
			);
		},
		// Close once the list has the new roles, so the badges never flash the
		// old ones behind a closing dialog.
		onSuccess: async () => {
			await queryClient.invalidateQueries({
				queryKey: projectMembersKey(projectId),
			});
			invalidateMemberDirectory(projectId);
			handleOpenChange(false);
		},
	});

	return (
		<RoleChangeDialog
			open={open}
			onOpenChange={handleOpenChange}
			title={t("team.roleChip.changeRole")}
			description={t("team.roleChip.dialogDescription", {
				name: member.full_name || member.username,
			})}
			person={{ avatar: memberAvatar(member), handle: member.username }}
			roles={roles}
			knownRoles={knownRoles}
			remote={remote}
			status={status}
			currentIds={currentIds}
			// A member keeps at least one role: with none they could do nothing,
			// and removing them is its own action.
			minSelected={1}
			badgeClass={projectPermissionBadgeClass}
			saveLabel={t("team.roleChip.assign")}
			savingLabel={t("team.roleChip.assigning")}
			cancelLabel={t("team.addMemberDialog.cancel")}
			isPending={mutation.isPending}
			error={error}
			onPick={() => setError(null)}
			onSave={(ids) => mutation.mutate(ids)}
		/>
	);
}
