import { useQueries, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import type { DateUpdate } from "@/components/projects/interactions/gantt-scale";
import { GanttView } from "@/components/projects/interactions/gantt-view";
import { Skeleton } from "@/components/ui/skeleton";
import type { Initiative } from "@/lib/initiative-api";
import {
	projectTaskLinksQueryOptions,
	type Task,
	updateTask,
} from "@/lib/interaction-api";
import { hasAction } from "@/lib/policy/actions";
import {
	myProjectPermissionsQueryOptions,
	taskStatusesQueryOptions,
	taskTypesQueryOptions,
} from "@/lib/project-api";
import { useInvalidateInitiatives } from "./use-invalidate-initiatives";
import { useLinkedWork } from "./use-linked-work";
import { useRememberedZoom } from "./use-remembered-zoom";

/** The linked work on a timeline, grouped by project. Dragging a bar saves to
 *  the task in its own project. */
export function WorkTimeline({ initiative }: { initiative: Initiative }) {
	const { t } = useTranslation("initiatives");
	const navigate = useNavigate();
	const queryClient = useQueryClient();
	const invalidate = useInvalidateInitiatives();
	const [zoom, setZoom] = useRememberedZoom("initiative", "week");
	const { tasks, isPending, isError } = useLinkedWork(initiative.id);
	const projects = initiative.work.projects;

	// Ids are unique across projects, so their lists can simply be joined.
	const statuses = useQueries({
		queries: projects.map((p) => taskStatusesQueryOptions(p.project_id)),
		combine: (results) => results.flatMap((r) => r.data ?? []),
	});
	const taskTypes = useQueries({
		queries: projects.map((p) => taskTypesQueryOptions(p.project_id)),
		combine: (results) => results.flatMap((r) => r.data ?? []),
	});
	const blockLinks = useQueries({
		queries: projects.map((p) =>
			projectTaskLinksQueryOptions(p.project_id, "blocks"),
		),
		combine: (results) => results.flatMap((r) => r.data ?? []),
	});
	const writable = useQueries({
		queries: projects.map((p) =>
			myProjectPermissionsQueryOptions(p.project_id),
		),
		combine: (results) =>
			new Set(
				projects
					.filter((_, i) => hasAction(results[i]?.data ?? [], "tasks:write"))
					.map((p) => p.project_id),
			),
	});
	const prefixes = new Map(
		projects.map((p) => [p.project_id, p.task_id_prefix]),
	);

	const reschedule = async (taskId: string, update: DateUpdate, task: Task) => {
		await updateTask(task.project_id, taskId, update);
		await Promise.all([
			queryClient.invalidateQueries({
				queryKey: ["projects", task.project_id, "tasks"],
			}),
			invalidate(),
		]);
	};

	if (isPending) return <Skeleton className="m-6 h-40" />;
	if (isError) {
		return <p className="p-6 text-sm text-destructive">{t("loadError")}</p>;
	}
	return (
		<div className="flex h-full flex-col">
			<div className="min-h-0 flex-1">
				<GanttView
					viewKey={`initiative:${initiative.id}`}
					tasks={tasks}
					statuses={statuses}
					taskTypes={taskTypes}
					columnBy="project"
					projects={projects.map((p) => ({ id: p.project_id, name: p.name }))}
					// Each task row names its own project: subtasks, IDs and
					// permissions all follow it.
					nestByTaskProject
					taskIdPrefixOf={(task) => prefixes.get(task.project_id) ?? ""}
					canEdit={writable.size > 0}
					canRescheduleTask={(task) => writable.has(task.project_id)}
					onRescheduleTask={reschedule}
					blockLinks={blockLinks}
					zoom={zoom}
					onZoomChange={setZoom}
					onTaskClick={(task) =>
						void navigate({
							to: "/projects/$projectId/tasks/$taskId",
							params: { projectId: task.project_id, taskId: task.id },
						})
					}
					hideContextMenu
					emptyLabel={
						initiative.work.partial ? t("work.allHidden") : t("work.none")
					}
				/>
			</div>
		</div>
	);
}
