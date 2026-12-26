import { useTranslation } from "react-i18next";
import {
	AlertDialog,
	AlertDialogAction,
	AlertDialogCancel,
	AlertDialogContent,
	AlertDialogDescription,
	AlertDialogFooter,
	AlertDialogHeader,
	AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { isForbiddenError } from "@/lib/api-error";
import { showErrorToast } from "@/lib/notify";
import type { ProjectGroup, ProjectGroupMember } from "@/lib/project-group-api";
import { useImpactText } from "./use-impact-text";
import { useSetGroupMemberRoles } from "./use-set-group-member-roles";

export function RemoveGroupMemberDialog({
	group,
	member,
	onClose,
}: {
	group: ProjectGroup;
	member: ProjectGroupMember;
	onClose: () => void;
}) {
	const { t } = useTranslation("projects");
	// Two people can have the same name, and this is the last check.
	const name = member.username
		? `${member.name} (@${member.username})`
		: member.name;
	const impact = useImpactText(
		group,
		t("projectGroups.membersPage.impact.remove", { name }),
		member.type === "agent",
	);
	const remove = useSetGroupMemberRoles(group.id, {
		meta: { success: "removed", subject: "teamMember" },
		onDone: onClose,
		onError: (error) =>
			showErrorToast({
				title: t("team.removeDialog.removeFailed"),
				description: isForbiddenError(error)
					? t("team.roleChip.errors.roleForbidden")
					: undefined,
				error,
			}),
	});

	return (
		<AlertDialog
			open
			onOpenChange={(open) => !open && !remove.isPending && onClose()}
		>
			<AlertDialogContent>
				<AlertDialogHeader>
					<AlertDialogTitle>
						{t("projectGroups.membersPage.removeTitle")}
					</AlertDialogTitle>
					<AlertDialogDescription className="break-words">
						{member.deleted
							? t("projectGroups.membersPage.removeDeleted", { name })
							: impact}
					</AlertDialogDescription>
				</AlertDialogHeader>
				<AlertDialogFooter>
					<AlertDialogCancel disabled={remove.isPending}>
						{t("projectGroups.cancel")}
					</AlertDialogCancel>
					<AlertDialogAction
						variant="destructive"
						disabled={remove.isPending}
						focusableWhenDisabled
						onClick={() =>
							remove.mutate({ accountId: member.account_id, roleIds: [] })
						}
					>
						{t("team.memberRow.removeMember")}
					</AlertDialogAction>
				</AlertDialogFooter>
			</AlertDialogContent>
		</AlertDialog>
	);
}
