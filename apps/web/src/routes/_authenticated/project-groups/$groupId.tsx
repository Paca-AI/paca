import { createFileRoute } from "@tanstack/react-router";
import { GroupMembersPage } from "@/components/projects/groups/members/group-members-page";

export const Route = createFileRoute("/_authenticated/project-groups/$groupId")(
	{ component: GroupMembersRoute },
);

function GroupMembersRoute() {
	const { groupId } = Route.useParams();
	return <GroupMembersPage key={groupId} groupId={groupId} />;
}
