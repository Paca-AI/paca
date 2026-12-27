import { createFileRoute } from "@tanstack/react-router";
import { ProjectsPage } from "@/components/projects/groups/projects-page";

export const Route = createFileRoute("/_authenticated/projects/")({
	component: ProjectsPage,
});
