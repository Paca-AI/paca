import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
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
import { moveProjectToGroup, type Project } from "@/lib/project-api";
import {
	invalidateGroupAccess,
	type ProjectGroup,
} from "@/lib/project-group-api";

/** Asks before moving `project` to `group`, or out of its group, as that
 *  changes who has access to it. */
export function MoveProjectDialog({
	project,
	group,
	onClose,
}: {
	project: Project;
	group: ProjectGroup | null;
	onClose: () => void;
}) {
	const { t } = useTranslation("projects");
	const queryClient = useQueryClient();
	// As asked: the lists are fetched again before the dialog closes.
	const [leavesGroup] = useState(!!project.project_group_id);
	const move = useMutation({
		meta: { success: "moved", subject: "project" },
		mutationFn: () => moveProjectToGroup(project.id, group?.id ?? null),
		onError: (error) =>
			showErrorToast({
				title: t("projectGroups.move.failed"),
				description: isForbiddenError(error)
					? t("projectGroups.move.forbidden")
					: undefined,
				error,
			}),
		// Also after a refusal: the group may be gone.
		onSettled: async (_data, error) => {
			await invalidateGroupAccess(queryClient);
			if (!error) onClose();
		},
	});

	return (
		<AlertDialog
			open
			onOpenChange={(open) => !open && !move.isPending && onClose()}
		>
			<AlertDialogContent>
				<AlertDialogHeader>
					<AlertDialogTitle className="min-w-0 break-words">
						{group
							? t("projectGroups.move.confirm.title", {
									name: project.name,
									group: group.name,
								})
							: t("projectGroups.move.confirm.titleOut", {
									name: project.name,
								})}
					</AlertDialogTitle>
					<AlertDialogDescription>
						{group && `${t("projectGroups.move.confirm.gain")} `}
						{leavesGroup && `${t("projectGroups.move.confirm.lose")} `}
						{t("projectGroups.move.confirm.directRoles")}
					</AlertDialogDescription>
				</AlertDialogHeader>
				<AlertDialogFooter>
					<AlertDialogCancel disabled={move.isPending}>
						{t("projectGroups.cancel")}
					</AlertDialogCancel>
					<AlertDialogAction
						disabled={move.isPending}
						focusableWhenDisabled
						onClick={() => move.mutate()}
					>
						{group
							? t("projectGroups.move.confirm.submit")
							: t("projectGroups.move.confirm.submitOut")}
					</AlertDialogAction>
				</AlertDialogFooter>
			</AlertDialogContent>
		</AlertDialog>
	);
}
