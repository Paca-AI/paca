import { Link } from "@tanstack/react-router";
import { UserPlus } from "lucide-react";
import { useTranslation } from "react-i18next";

import { useCanAssignProjectRole } from "@/hooks/use-can-assign-project-role";
import { usePermissions } from "@/hooks/use-permissions";
import { useProjectPermissions } from "@/hooks/use-project-permissions";

import { cn } from "@/lib/utils";

/**
 * Explains why an action that needs a project membership is unavailable to a
 * caller whose workspace-wide role (e.g. the super admin's "*") lets them see
 * the project without making them a member (#950).
 */
export function ProjectMembershipNotice({
	projectId,
	action,
	className,
}: {
	projectId: string;
	/** What the membership is needed for. */
	action: "chat" | "comment";
	className?: string;
}) {
	const { t } = useTranslation("projects");
	// The same gate as the Team page's add button: only a caller who may add
	// members is told to add themselves.
	const { hasPermission } = usePermissions();
	const { hasProjectPermission } = useProjectPermissions(projectId);
	const { canAssignRoles } = useCanAssignProjectRole(projectId);
	const canAddMembers =
		(hasPermission("project.members:write") ||
			hasProjectPermission("project.members:write")) &&
		canAssignRoles;
	return (
		<div
			role="note"
			className={cn(
				"flex items-start gap-3 rounded-lg border border-border/60 bg-muted/40 p-3 text-left",
				className,
			)}
		>
			<UserPlus className="mt-0.5 size-4 shrink-0 text-muted-foreground" />
			<div className="space-y-1">
				<p className="text-sm font-medium">{t("membershipNotice.title")}</p>
				<p className="text-xs text-muted-foreground">
					{t(`membershipNotice.${action}`)}
				</p>
				{canAddMembers ? (
					<Link
						to="/projects/$projectId/team"
						params={{ projectId }}
						className="text-xs font-medium text-primary hover:underline"
					>
						{t("membershipNotice.openTeam")}
					</Link>
				) : (
					<p className="text-xs text-muted-foreground">
						{t("membershipNotice.askAdmin")}
					</p>
				)}
			</div>
		</div>
	);
}
