import { createFileRoute } from "@tanstack/react-router";
import { TeamPage } from "@/components/projects/team/team-page";

export const Route = createFileRoute(
	"/_authenticated/projects/$projectId/team/",
)({
	// Neither roles nor the member list itself is prefetched here. Roles are
	// only needed for the role-switcher dropdown and the add-member dialog
	// (both gated behind project.members.write/project.roles.write already);
	// TeamPage's own useQuery already defaults roles to [] while
	// loading/erroring. The member list needs project.members.read, which
	// this page's own canManageMembers check (project.members.write) doesn't
	// imply — prefetching it unconditionally meant every visit without that
	// read permission threw from both the loader *and* the component's own
	// useQuery on mount, hitting the API twice per visit for a request that
	// was always going to 403. Gated on canRead + NoPermissionState below
	// instead, same as the agents/environments/automation list pages.
	component: TeamRoute,
});

function TeamRoute() {
	const { projectId } = Route.useParams();
	return <TeamPage projectId={projectId} />;
}
