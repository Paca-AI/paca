import { useQuery } from "@tanstack/react-query";
import {
	createFileRoute,
	Outlet,
	redirect,
	useMatches,
} from "@tanstack/react-router";
import { AlertCircle } from "lucide-react";
import { useTranslation } from "react-i18next";
import { AIChatFloat } from "@/components/projects/ai-chat-float";
import { RequestAccess } from "@/components/projects/request-access";
import { ReportIssueButton } from "@/components/report-issue-button";
import { useMarkProjectOpened } from "@/hooks/use-mark-project-opened";
import { useProjectPermissions } from "@/hooks/use-project-permissions";
import { useProjectRealtime } from "@/hooks/use-project-realtime";
import { isForbiddenError } from "@/lib/api-error";
import { projectQueryOptions } from "@/lib/project-api";

export const Route = createFileRoute("/_authenticated/projects/$projectId")({
	loader: async ({ context: { queryClient }, params: { projectId } }) => {
		await queryClient
			.ensureQueryData(projectQueryOptions(projectId))
			.catch((error) => {
				if (isForbiddenError(error)) return; // ProjectRoute offers to ask
				throw redirect({ to: "/home" });
			});
	},
	component: ProjectRoute,
});

function ProjectRoute() {
	const { projectId } = Route.useParams();
	// The loader has just asked; asking again would only blank the page.
	const { error } = useQuery({
		...projectQueryOptions(projectId),
		retryOnMount: false,
	});
	return isForbiddenError(error) ? (
		<RequestAccess key={projectId} projectId={projectId} />
	) : (
		<ProjectLayout />
	);
}

function ProjectLayout() {
	const { t } = useTranslation("projects");
	const { projectId } = Route.useParams();
	const {
		data: project,
		isError,
		error,
	} = useQuery(projectQueryOptions(projectId));

	// Join realtime rooms for this project.  The hook subscribes on mount and
	// leaves / cleans up on unmount (i.e. when navigating away from the project).
	useProjectRealtime(projectId);
	useMarkProjectOpened(projectId);

	// The Conversations page has its own dedicated "New conversation" entry
	// point in its header, so the floating chat launcher would just be a
	// redundant second way to start a chat there — hide it on that page (and
	// its nested conversation routes) while keeping it available everywhere
	// else in the project.
	const matches = useMatches();
	const onConversationsPage = matches.some((m) =>
		m.routeId.startsWith("/_authenticated/projects/$projectId/conversations"),
	);

	// The float exists to start/reply to chats — a PROJECT_VIEWER
	// (conversations.read only) can't do either (see router.go's
	// conversation routes), so showing it would just offer a control that
	// 403s on click.
	const { hasProjectPermission } = useProjectPermissions(projectId);
	const canChat = hasProjectPermission("conversations:write");

	if (isError || !project) {
		return (
			<div className="flex flex-1 flex-col items-center justify-center gap-3 p-8 text-muted-foreground">
				<AlertCircle className="size-8 opacity-40" />
				<p className="text-sm">{t("project.notFound")}</p>
				{isError && <ReportIssueButton error={error} />}
			</div>
		);
	}

	return (
		<>
			<Outlet />
			{!onConversationsPage && canChat && <AIChatFloat projectId={projectId} />}
		</>
	);
}
