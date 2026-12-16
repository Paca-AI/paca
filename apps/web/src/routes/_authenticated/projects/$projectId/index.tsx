import { createFileRoute, redirect } from "@tanstack/react-router";
import { resolveStartPage } from "@/lib/project-start-page";

export const Route = createFileRoute("/_authenticated/projects/$projectId/")({
	beforeLoad: async ({ params, context }) => {
		const { projectId } = params;
		const target = await resolveStartPage(context.queryClient, projectId);
		if (target.page === "sprint") {
			throw redirect({
				to: "/projects/$projectId/interactions/sprints/$sprintId",
				params: { projectId, sprintId: target.sprintId },
			});
		}
		throw redirect({
			to:
				target.page === "backlog"
					? "/projects/$projectId/interactions/backlog"
					: "/projects/$projectId/interactions/timeline",
			params: { projectId },
		});
	},
});
