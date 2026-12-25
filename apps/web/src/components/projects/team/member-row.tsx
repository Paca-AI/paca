import { Link } from "@tanstack/react-router";
import { MoreHorizontal, PenLine, Trash2, Users } from "lucide-react";
import { type ReactNode, useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { EntityAvatar } from "@/components/shared/entity-avatar";
import { HighlightMatch } from "@/components/shared/highlight-match";
import {
	enrichRoles,
	RoleBadge,
	RoleBadgeList,
} from "@/components/shared/role-badge";
import {
	DropdownMenu,
	DropdownMenuContent,
	DropdownMenuItem,
	DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import type { ProjectMember } from "@/lib/project-api";
import {
	canReadGroupMembers,
	type ProjectGroup,
} from "@/lib/project-group-api";
import { memberAvatar } from "@/lib/provider-logos";
import type { Role } from "@/lib/role-api";
import { cn } from "@/lib/utils";
import { DescriptionDialog } from "./description-dialog";
import { RoleChip } from "./member-role-control";

/** The roles a member holds, as one label. */
function memberRoleNames(member: ProjectMember): string {
	return member.roles.map((r) => r.name).join(", ");
}

/** A short remark next to a member's name. */
export function MemberTag({
	tone = "muted",
	children,
}: {
	tone?: "muted" | "warning";
	children: ReactNode;
}) {
	return (
		<span
			className={cn(
				"shrink-0 rounded-full px-1.5 py-0.5 text-[11px] font-medium leading-none",
				tone === "warning"
					? "bg-warning/10 text-warning"
					: "bg-muted text-muted-foreground",
			)}
		>
			{children}
		</span>
	);
}

// ── Member Row ─────────────────────────────────────────────────────────────────

export function MemberRow({
	member,
	projectId,
	group,
	roles,
	canManage,
	canAssignRoles,
	highlight = "",
	onRemove,
}: {
	member: ProjectMember;
	projectId: string;
	/** The project's group, when the viewer can see it. */
	group?: ProjectGroup;
	roles: Role[];
	canManage: boolean;
	/** Whether the viewer may change roles (roles:assign alone; not members:write). */
	canAssignRoles: boolean;
	/** Search text to highlight in the member's name and handle. */
	highlight?: string;
	onRemove: (member: ProjectMember) => void;
}) {
	const { t } = useTranslation("projects");
	const display = member.full_name || member.username;
	const isBot =
		member.member_type === "agent" ||
		member.username.startsWith("bot-") ||
		memberRoleNames(member).toLowerCase().includes("agent");
	const isServiceAccount = member.member_type === "service_account";

	const memberRoles = enrichRoles(member.roles, roles);
	const groupRoles = enrichRoles(member.group_roles, roles);
	const isFromGroup = groupRoles.length > 0;
	const groupRolesLabelId = useId();

	const [editingDescription, setEditingDescription] = useState(false);
	const canEditDescription = canManage && !isBot && !isServiceAccount;
	const editDescriptionItem = canEditDescription ? (
		<DropdownMenuItem onClick={() => setEditingDescription(true)}>
			<PenLine className="size-3.5 mr-2" />
			{t("team.descriptionChip.edit")}
		</DropdownMenuItem>
	) : null;

	return (
		<div className="flex flex-wrap content-center items-center gap-x-3 gap-y-2 rounded-xl border border-border/50 bg-card px-4 py-3 transition-colors hover:bg-muted/30">
			<EntityAvatar {...memberAvatar(member)} size="lg" className="size-9" />
			<div className="min-w-0 flex-1 basis-40">
				<p className="flex min-w-0 flex-wrap items-center gap-1.5 text-sm font-medium">
					<span className="min-w-0 break-words">
						<HighlightMatch text={display} query={highlight} />
					</span>
					{isBot ? (
						<MemberTag>{t("team.memberRow.agentBadge")}</MemberTag>
					) : null}
					{isServiceAccount ? (
						<MemberTag>{t("team.memberRow.serviceAccountBadge")}</MemberTag>
					) : null}
				</p>
				{isServiceAccount ? null : (
					<p className="text-xs text-muted-foreground truncate">
						@<HighlightMatch text={member.username} query={highlight} />
					</p>
				)}
			</div>
			<div className="ml-auto flex min-w-0 max-w-full items-center gap-1.5 max-sm:order-last max-sm:w-full max-sm:pl-12">
				<div className="flex min-w-0 flex-1 justify-end max-sm:justify-start">
					{canAssignRoles ? (
						<RoleChip member={member} projectId={projectId} roles={roles} />
					) : isFromGroup && memberRoles.length === 0 ? null : (
						<RoleBadgeList roles={memberRoles} max={3} fullNameOnPhone />
					)}
				</div>
				{canManage ? (
					<DropdownMenu>
						<DropdownMenuTrigger
							aria-label={t("team.memberRow.actions")}
							className="flex size-7 shrink-0 items-center justify-center rounded-md p-0 text-muted-foreground transition-colors hover:bg-accent hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
						>
							<MoreHorizontal className="size-4" />
						</DropdownMenuTrigger>
						{isFromGroup ? (
							<DropdownMenuContent align="end" className="w-64">
								{editDescriptionItem}
								{/* Takes the place of "Remove", so it has to stay readable. */}
								<DropdownMenuItem
									disabled
									className="text-xs break-words data-disabled:opacity-100"
								>
									{group
										? t("team.memberRow.fromGroup", { group: group.name })
										: t("team.memberRow.fromHiddenGroup")}
								</DropdownMenuItem>
								{group && canReadGroupMembers(group) ? (
									<DropdownMenuItem
										className="text-foreground"
										render={
											<Link
												to="/project-groups/$groupId"
												params={{ groupId: group.id }}
											/>
										}
									>
										<Users className="size-3.5 mr-2" />
										{t("team.memberRow.openGroupMembers")}
									</DropdownMenuItem>
								) : null}
							</DropdownMenuContent>
						) : (
							<DropdownMenuContent align="end" className="w-44">
								{editDescriptionItem}
								<DropdownMenuItem
									className="text-destructive focus:text-destructive focus:bg-destructive/10"
									onClick={() => onRemove(member)}
								>
									<Trash2 className="size-3.5 mr-2" />
									{t("team.memberRow.removeMember")}
								</DropdownMenuItem>
							</DropdownMenuContent>
						)}
					</DropdownMenu>
				) : null}
				{canEditDescription ? (
					<DescriptionDialog
						member={member}
						projectId={projectId}
						open={editingDescription}
						onClose={() => setEditingDescription(false)}
					/>
				) : null}
			</div>
			{isFromGroup ? (
				<div className="flex w-full flex-wrap items-center gap-1.5 pl-12 text-xs text-muted-foreground max-sm:order-last">
					<span id={groupRolesLabelId}>{t("team.groupRoles")}</span>
					<ul
						aria-labelledby={groupRolesLabelId}
						className="flex min-w-0 flex-wrap gap-1.5"
					>
						{groupRoles.map((role) => (
							<li key={role.id} className="flex min-w-0 max-w-full">
								<RoleBadge role={role} fullNameOnPhone className="max-w-full" />
							</li>
						))}
					</ul>
				</div>
			) : null}
		</div>
	);
}
