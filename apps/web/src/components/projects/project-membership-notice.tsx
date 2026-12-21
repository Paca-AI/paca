import { Link } from "@tanstack/react-router";
import { UserPlus } from "lucide-react";
import { useTranslation } from "react-i18next";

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
				<Link
					to="/projects/$projectId/team"
					params={{ projectId }}
					className="text-xs font-medium text-primary hover:underline"
				>
					{t("membershipNotice.openTeam")}
				</Link>
			</div>
		</div>
	);
}
