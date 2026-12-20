import { createFileRoute } from "@tanstack/react-router";
import { FilesPage, parseFilesSearch } from "@/components/files/files-page";
import { redirectIfPageHidden } from "@/lib/project-page-guard";

export const Route = createFileRoute(
	"/_authenticated/projects/$projectId/files/starred",
)({
	validateSearch: parseFilesSearch,
	beforeLoad: ({ params, context }) =>
		redirectIfPageHidden(context.queryClient, params.projectId, "files"),
	component: ProjectFilesRoute,
});

function ProjectFilesRoute() {
	const { projectId } = Route.useParams();
	const search = Route.useSearch();
	return <FilesPage projectId={projectId} section="starred" search={search} />;
}
