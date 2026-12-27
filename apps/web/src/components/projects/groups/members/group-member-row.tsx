import { MoreHorizontal, Trash2 } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { MemberTag } from "@/components/projects/team/member-row";
import { EntityAvatar } from "@/components/shared/entity-avatar";
import { HighlightMatch } from "@/components/shared/highlight-match";
import { enrichRoles, RoleBadgeList } from "@/components/shared/role-badge";
import { RoleChangeTrigger } from "@/components/shared/role-change-trigger";
import { Button } from "@/components/ui/button";
import {
	DropdownMenu,
	DropdownMenuContent,
	DropdownMenuItem,
	DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import {
	canManageGroupMembers,
	type ProjectGroup,
	type ProjectGroupMember,
} from "@/lib/project-group-api";
import type { Role } from "@/lib/role-api";
import { GroupMemberRolesDialog } from "./group-member-roles-dialog";
import { RemoveGroupMemberDialog } from "./remove-group-member-dialog";

export function GroupMemberRow({
	group,
	member,
	roles,
	highlight,
}: {
	group: ProjectGroup;
	member: ProjectGroupMember;
	/** What is known about the roles the members hold. */
	roles: Role[];
	/** Search text to highlight in the member's name. */
	highlight: string;
}) {
	const { t } = useTranslation("projects");
	const [dialog, setDialog] = useState<"roles" | "remove" | null>(null);
	const badges = enrichRoles(member.roles, roles);
	const canManage = canManageGroupMembers(group);

	return (
		<li className="flex flex-wrap content-center items-center gap-x-3 gap-y-2 rounded-xl border border-border/50 bg-card px-4 py-3">
			<EntityAvatar
				name={member.name}
				type={member.type}
				size="lg"
				className="size-9"
			/>
			<div className="min-w-0 flex-1 basis-40">
				<p className="flex flex-wrap items-center gap-1.5 text-sm font-medium">
					<span className="min-w-0 break-words">
						<HighlightMatch text={member.name} query={highlight} />
					</span>
					{member.type === "agent" && (
						<MemberTag>{t("team.memberRow.agentBadge")}</MemberTag>
					)}
					{member.type === "service_account" && (
						<MemberTag>{t("team.memberRow.serviceAccountBadge")}</MemberTag>
					)}
					{member.deleted && (
						<MemberTag tone="warning">
							{t("projectGroups.membersPage.deleted")}
						</MemberTag>
					)}
					{member.limited_by_allowlist && (
						<MemberTag tone="warning">
							{t("projectGroups.membersPage.limited")}
						</MemberTag>
					)}
				</p>
				{member.username && (
					<p className="text-xs break-words text-muted-foreground">
						@<HighlightMatch text={member.username} query={highlight} />
					</p>
				)}
				{member.limited_by_allowlist && (
					<p className="mt-0.5 text-xs text-muted-foreground">
						{t("projectGroups.membersPage.limitedHint")}
					</p>
				)}
			</div>
			<div className="ml-auto flex max-w-full min-w-0 items-center gap-1.5 max-sm:w-full max-sm:pl-12">
				<div className="flex min-w-0 flex-1 justify-end max-sm:justify-start">
					{canManage && !member.deleted ? (
						<RoleChangeTrigger
							roles={badges}
							label={t("team.roleChip.changeRole")}
							onClick={() => setDialog("roles")}
						/>
					) : (
						<RoleBadgeList roles={badges} max={3} fullNameOnPhone />
					)}
				</div>
				{canManage && (
					<DropdownMenu>
						<DropdownMenuTrigger
							render={
								<Button
									variant="ghost"
									size="icon-sm"
									aria-label={`${t("team.memberRow.actions")}: ${member.name}`}
									className="text-muted-foreground"
								/>
							}
						>
							<MoreHorizontal className="size-4" />
						</DropdownMenuTrigger>
						<DropdownMenuContent align="end" className="w-auto">
							<DropdownMenuItem
								variant="destructive"
								onClick={() => setDialog("remove")}
							>
								<Trash2 />
								{t("team.memberRow.removeMember")}
							</DropdownMenuItem>
						</DropdownMenuContent>
					</DropdownMenu>
				)}
			</div>
			<GroupMemberRolesDialog
				group={group}
				member={member}
				open={dialog === "roles"}
				onClose={() => setDialog(null)}
			/>
			{dialog === "remove" && (
				<RemoveGroupMemberDialog
					group={group}
					member={member}
					onClose={() => setDialog(null)}
				/>
			)}
		</li>
	);
}
