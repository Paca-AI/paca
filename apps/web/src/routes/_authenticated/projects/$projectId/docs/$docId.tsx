import { createFileRoute } from "@tanstack/react-router";
import { DocumentPane } from "@/components/projects/docs/document-pane";
import { redirectIfPageHidden } from "@/lib/project-page-guard";

export const Route = createFileRoute(
	"/_authenticated/projects/$projectId/docs/$docId",
)({
	beforeLoad: ({ params, context }) =>
		redirectIfPageHidden(context.queryClient, params.projectId, "docs"),
	component: DocEditorPage,
});

function DocEditorPage() {
	const { projectId, docId } = Route.useParams();
	return <DocumentPane projectId={projectId} docId={docId} />;
}
