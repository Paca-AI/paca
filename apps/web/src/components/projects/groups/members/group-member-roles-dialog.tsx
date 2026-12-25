import { useTranslation } from "react-i18next";
import { useRoleChoices } from "@/components/admin/global-roles/use-role-choices";
import { projectPermissionBadgeClass } from "@/components/projects/roles/utils";
import { memberRolesErrorKey } from "@/components/projects/team/member-errors";
import { InlineNotice } from "@/components/shared/inline-notice";
import { RoleChangeDialog } from "@/components/shared/role-change-dialog";
import { usePermissions } from "@/hooks/use-permissions";
import type { ProjectGroup, ProjectGroupMember } from "@/lib/project-group-api";
import { useImpactText } from "./use-impact-text";
import { useSetGroupMemberRoles } from "./use-set-group-member-roles";

export function GroupMemberRolesDialog({
	group,
	member,
	open,
	onClose,
}: {
	group: ProjectGroup;
	member: ProjectGroupMember;
	open: boolean;
	onClose: () => void;
}) {
	const { t } = useTranslation("projects");
	const { hasPermission, isLoading } = usePermissions();
	const impact = useImpactText(
		group,
		t("projectGroups.membersPage.impact.change"),
		member.type === "agent",
	);
	const canReadRoles = hasPermission("roles:read");
	const currentIds = member.roles.map((role) => role.id);
	const choices = useRoleChoices(open && canReadRoles, currentIds, undefined, {
		withTemplates: true,
	});
	const save = useSetGroupMemberRoles(group.id, {
		meta: { success: "updated", subject: "memberRoles", silent: true },
		onDone: onClose,
	});

	return (
		<RoleChangeDialog
			open={open}
			onOpenChange={(next) => {
				if (next) return;
				save.reset();
				onClose();
			}}
			title={t("team.roleChip.changeRole")}
			description={t("projectGroups.membersPage.roleDescription", {
				name: member.name,
			})}
			person={{
				avatar: { name: member.name, type: member.type },
				handle: member.username,
			}}
			roles={choices.roles}
			knownRoles={choices.knownRoles}
			remote={choices.remote}
			status={
				canReadRoles || isLoading ? (
					choices.status
				) : (
					<InlineNotice tone="info">
						{t("projectGroups.membersPage.noRoleAccess")}
					</InlineNotice>
				)
			}
			currentIds={currentIds}
			// Leaving the group is its own action.
			minSelected={1}
			badgeClass={projectPermissionBadgeClass}
			warnings={() => <InlineNotice tone="info">{impact}</InlineNotice>}
			saveLabel={t("team.roleChip.assign")}
			savingLabel={t("team.roleChip.assigning")}
			cancelLabel={t("projectGroups.cancel")}
			isPending={save.isPending}
			error={save.isError ? t(memberRolesErrorKey(save.error) as never) : null}
			onPick={save.reset}
			onSave={(roleIds) =>
				save.mutate({ accountId: member.account_id, roleIds })
			}
		/>
	);
}
