import { useTranslation } from "react-i18next";
import { usePermissions } from "@/hooks/use-permissions";
import type { ProjectGroup } from "@/lib/project-group-api";

/** Says what a change to a member of the group does to their access: `effect`,
 *  how many projects that is, and what the change does not reach. */
export function useImpactText(
	group: ProjectGroup,
	effect: string,
	isAgent: boolean,
): string {
	const { t } = useTranslation("projects");
	const { hasPermission } = usePermissions();
	const count = group.project_count;
	return [
		effect,
		// The count leaves out the projects the viewer cannot see, so without
		// this right it would promise too little.
		!hasPermission("projects:read")
			? t("projectGroups.membersPage.impact.hiddenProjects")
			: count === 0
				? t("projectGroups.membersPage.impact.noProjects")
				: t("projectGroups.membersPage.impact.projects", { count }),
		isAgent && t("projectGroups.membersPage.agentProjects"),
		t("projectGroups.membersPage.directRoles"),
	]
		.filter(Boolean)
		.join(" ");
}
