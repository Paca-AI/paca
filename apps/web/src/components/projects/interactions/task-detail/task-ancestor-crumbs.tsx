import { useQueries, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { Fragment } from "react";
import { useTranslation } from "react-i18next";
import {
	BreadcrumbEllipsis,
	BreadcrumbItem,
	BreadcrumbSeparator,
} from "@/components/ui/breadcrumb";
import {
	DropdownMenu,
	DropdownMenuContent,
	DropdownMenuItem,
	DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Skeleton } from "@/components/ui/skeleton";
import { type Task, taskQueryOptions } from "@/lib/interaction-api";

/** How far up its parents the breadcrumb follows a task. */
const MAX_ANCESTORS = 10;
/** A longer chain keeps its two ends — the topmost parent (usually the Epic)
 *  and the direct one — and folds the ones between into a menu. */
const MAX_VISIBLE = 3;

/**
 * A task's parents, topmost first: its Epic, then every task between the two.
 *
 * Each parent is the same cached query the rest of the app reads a single task
 * from, so a rename or a move shows up here as it does anywhere else. The chain
 * is followed through that cache, one level per render: a parent's own parent
 * is only known once the parent has loaded.
 */
export function useTaskAncestors(
	projectId: string,
	task: Pick<Task, "id" | "parent_task_id">,
): { ancestors: Task[]; isLoading: boolean } {
	const qc = useQueryClient();

	const ids: string[] = [];
	const seen = new Set([task.id]);
	let next = task.parent_task_id;
	while (next && !seen.has(next) && ids.length < MAX_ANCESTORS) {
		ids.push(next);
		seen.add(next);
		next = qc.getQueryData(
			taskQueryOptions(projectId, next).queryKey,
		)?.parent_task_id;
	}

	const results = useQueries({
		queries: ids.map((id) => taskQueryOptions(projectId, id)),
	});

	// A parent that can't be read (deleted, or out of the viewer's reach) ends
	// the chain: what sits above it is unknown.
	const ancestors: Task[] = [];
	for (const result of results) {
		if (!result.data) break;
		ancestors.push(result.data);
	}
	return {
		ancestors: ancestors.reverse(),
		isLoading: results.some((result) => result.isPending),
	};
}

const CRUMB_CLASSES =
	"block max-w-32 truncate text-muted-foreground transition-colors hover:text-foreground";

/**
 * The breadcrumb items for a task's parents, each followed by its separator —
 * to sit right before the task's own title. Renders nothing for a task without
 * a parent.
 */
export function TaskAncestorCrumbs({
	projectId,
	task,
}: {
	projectId: string;
	task: Pick<Task, "id" | "parent_task_id">;
}) {
	const { t } = useTranslation("projects");
	const navigate = useNavigate();
	const { ancestors, isLoading } = useTaskAncestors(projectId, task);

	// Hold the row back until the whole chain is known, so it appears once
	// instead of growing leftwards a level at a time.
	if (isLoading) {
		return (
			<>
				<BreadcrumbItem>
					<Skeleton className="h-4 w-20" />
				</BreadcrumbItem>
				<BreadcrumbSeparator />
			</>
		);
	}
	if (ancestors.length === 0) return null;

	const folded = ancestors.length > MAX_VISIBLE ? ancestors.slice(1, -1) : [];
	const shown =
		folded.length > 0
			? [ancestors[0], ancestors[ancestors.length - 1]]
			: ancestors;

	return (
		<>
			{shown.map((ancestor, index) => (
				<Fragment key={ancestor.id}>
					<BreadcrumbItem className="min-w-0">
						<Link
							to="/projects/$projectId/tasks/$taskId"
							params={{ projectId, taskId: ancestor.id }}
							title={ancestor.title}
							className={CRUMB_CLASSES}
						>
							{ancestor.title}
						</Link>
					</BreadcrumbItem>
					<BreadcrumbSeparator />
					{index === 0 && folded.length > 0 && (
						<>
							<BreadcrumbItem>
								<DropdownMenu>
									<DropdownMenuTrigger
										aria-label={t("taskDetail.header.moreParents")}
										className="rounded-md transition-colors hover:bg-muted/60 hover:text-foreground"
									>
										<BreadcrumbEllipsis />
									</DropdownMenuTrigger>
									<DropdownMenuContent align="start" className="w-56">
										{folded.map((hidden) => (
											<DropdownMenuItem
												key={hidden.id}
												onClick={() =>
													navigate({
														to: "/projects/$projectId/tasks/$taskId",
														params: { projectId, taskId: hidden.id },
													})
												}
											>
												<span className="truncate">{hidden.title}</span>
											</DropdownMenuItem>
										))}
									</DropdownMenuContent>
								</DropdownMenu>
							</BreadcrumbItem>
							<BreadcrumbSeparator />
						</>
					)}
				</Fragment>
			))}
		</>
	);
}
