import { createFileRoute } from "@tanstack/react-router";
import { MyWorkPage } from "@/components/my-work/my-work-page";
import { assignedTasksQueryOptions } from "@/lib/interaction-api";

export const Route = createFileRoute("/_authenticated/my-work/")({
	loader: ({ context: { queryClient } }) =>
		queryClient.ensureInfiniteQueryData(assignedTasksQueryOptions()),
	component: MyWorkPage,
});
