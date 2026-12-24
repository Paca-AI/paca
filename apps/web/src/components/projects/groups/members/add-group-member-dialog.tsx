import { useQuery } from "@tanstack/react-query";
import { Plus, Users } from "lucide-react";
import { useTranslation } from "react-i18next";
import { RoleOptionList } from "@/components/admin/global-roles/role-option-list";
import { useRoleChoices } from "@/components/admin/global-roles/use-role-choices";
import { projectPermissionBadgeClass } from "@/components/projects/roles/utils";
import { addMemberErrorKey } from "@/components/projects/team/member-errors";
import { MemberPicker } from "@/components/projects/team/member-picker";
import { useMemberSelection } from "@/components/projects/team/use-member-selection";
import { InlineNotice } from "@/components/shared/inline-notice";
import { Button } from "@/components/ui/button";
import {
	Dialog,
	DialogClose,
	DialogContent,
	DialogDescription,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { usePermissions } from "@/hooks/use-permissions";
import {
	type ProjectGroup,
	projectGroupMemberIdsQueryOptions,
} from "@/lib/project-group-api";
import { useImpactText } from "./use-impact-text";
import { useSetGroupMemberRoles } from "./use-set-group-member-roles";

export function AddGroupMemberDialog({
	group,
	onClose,
}: {
	group: ProjectGroup;
	onClose: () => void;
}) {
	const { t } = useTranslation("projects");
	const { hasPermission, isLoading } = usePermissions();
	const canReadRoles = hasPermission("roles:read");
	const choices = useRoleChoices(canReadRoles, [], undefined, {
		withTemplates: true,
	});
	// The picker leaves these people out, so it waits for them.
	const memberIds = useQuery(projectGroupMemberIdsQueryOptions(group.id));

	const add = useSetGroupMemberRoles(group.id, {
		meta: { success: "added", subject: "teamMember", silent: true },
		onDone: onClose,
	});
	const selection = useMemberSelection({
		open: !!memberIds.data,
		existingIds: memberIds.data,
		onChange: add.reset,
	});
	const { pickedId, roleIds } = selection;
	// Adding replaces the roles, so not for someone who got into the group since.
	const canAdd =
		!!pickedId && !memberIds.data?.has(pickedId) && roleIds.length > 0;
	const impact = useImpactText(
		group,
		t("projectGroups.membersPage.impact.add"),
		selection.mode === "agent",
	);

	return (
		<Dialog open onOpenChange={(open) => !open && !add.isPending && onClose()}>
			<DialogContent className="sm:max-w-xl">
				<DialogHeader>
					<div className="mb-2 flex size-10 items-center justify-center rounded-full bg-primary/10">
						<Users className="size-5 text-primary" />
					</div>
					<DialogTitle>{t("team.addMemberDialog.title")}</DialogTitle>
					<DialogDescription>
						{t("projectGroups.membersPage.addDescription")}
					</DialogDescription>
				</DialogHeader>

				{/* Nothing in here can change while the request runs. */}
				<fieldset disabled={add.isPending} className="min-w-0 space-y-4 py-1">
					{memberIds.isPending ? (
						<Skeleton className="h-40 rounded-lg" />
					) : memberIds.data ? (
						<MemberPicker selection={selection} />
					) : (
						<InlineNotice tone="error">
							{t("projectGroups.membersPage.loadError")}{" "}
							<button
								type="button"
								className="underline"
								onClick={() => void memberIds.refetch()}
							>
								{t("projectGroups.retry")}
							</button>
						</InlineNotice>
					)}
					<div className="space-y-1.5">
						<p className="text-sm font-medium">
							{t("team.addMemberDialog.roleLabel")}
						</p>
						{canReadRoles || isLoading ? (
							(choices.status ?? (
								<RoleOptionList
									roles={choices.roles}
									knownRoles={choices.knownRoles}
									remote={choices.remote}
									values={roleIds}
									onChange={selection.onRoleIdsChange}
									label={t("team.addMemberDialog.roleLabel")}
									badgeClass={projectPermissionBadgeClass}
									disabled={add.isPending}
								/>
							))
						) : (
							<InlineNotice tone="info">
								{t("projectGroups.membersPage.noRoleAccess")}
							</InlineNotice>
						)}
					</div>
					<InlineNotice tone="info">{impact}</InlineNotice>
					{add.isError && (
						<InlineNotice tone="error">
							{t(addMemberErrorKey(add.error) as never)}
						</InlineNotice>
					)}
				</fieldset>

				<DialogFooter>
					<DialogClose
						render={
							<Button variant="outline" size="sm" disabled={add.isPending} />
						}
					>
						{t("team.addMemberDialog.cancel")}
					</DialogClose>
					<Button
						size="sm"
						disabled={!canAdd || add.isPending}
						focusableWhenDisabled={add.isPending}
						onClick={() =>
							pickedId && add.mutate({ accountId: pickedId, roleIds })
						}
					>
						{add.isPending ? (
							<Spinner aria-hidden="true" className="size-3.5" />
						) : (
							<Plus className="size-3.5" />
						)}
						{t("team.addMemberDialog.addMember")}
					</Button>
				</DialogFooter>
			</DialogContent>
		</Dialog>
	);
}
