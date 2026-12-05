import { useInfiniteQuery, useQueries } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { AlertCircle, CheckCircle2 } from "lucide-react";
import { useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { ReportIssueButton } from "@/components/report-issue-button";
import { Skeleton } from "@/components/ui/skeleton";
import { formatDate } from "@/lib/format-date";
import { assignedTasksQueryOptions } from "@/lib/interaction-api";
import {
	projectsLookupInfiniteQueryOptions,
	type TaskStatus,
	taskStatusesQueryOptions,
} from "@/lib/project-api";
import { cn } from "@/lib/utils";
import {
	type BucketedTask,
	bucketTasksByDue,
	DUE_BUCKETS,
	type DueBucket,
} from "./due-buckets";

const ALL_PROJECTS = "all";
const NO_STATUSES: TaskStatus[] = [];

function combineStatuses(results: { data?: TaskStatus[] }[]) {
	return new Map(
		results.flatMap((r) => r.data ?? NO_STATUSES).map((s) => [s.id, s]),
	);
}

/**
 * Everything assigned to the signed-in person, across projects, as one list
 * ordered by when it is due: overdue, today, this week, later, no date.
 *
 * The home page shows the same tasks grouped by project. This page answers
 * "what do I do next" instead, so it loads every page of the list up front:
 * a section built from the first page only would hide later-dated work
 * behind a "load more" at the bottom of an unrelated section.
 */
export function MyWorkPage() {
	const { t } = useTranslation("shared");
	const [projectFilter, setProjectFilter] = useState(ALL_PROJECTS);

	const {
		data,
		isLoading,
		isError,
		error,
		fetchNextPage,
		hasNextPage,
		isFetchingNextPage,
		isFetchNextPageError,
	} = useInfiniteQuery(assignedTasksQueryOptions());
	useEffect(() => {
		if (hasNextPage && !isFetchingNextPage && !isFetchNextPageError) {
			void fetchNextPage();
		}
	}, [hasNextPage, isFetchingNextPage, isFetchNextPageError, fetchNextPage]);

	const {
		data: projectsData,
		fetchNextPage: fetchNextProjectsPage,
		hasNextPage: hasMoreProjects,
		isFetchingNextPage: isFetchingMoreProjects,
		isFetchNextPageError: projectsPageFetchErrored,
	} = useInfiniteQuery(projectsLookupInfiniteQueryOptions());
	useEffect(() => {
		if (
			hasMoreProjects &&
			!isFetchingMoreProjects &&
			!projectsPageFetchErrored
		) {
			void fetchNextProjectsPage();
		}
	}, [
		hasMoreProjects,
		isFetchingMoreProjects,
		projectsPageFetchErrored,
		fetchNextProjectsPage,
	]);

	const tasks = useMemo(
		() => data?.pages.flatMap((page) => page.items) ?? [],
		[data],
	);
	const projectsById = useMemo(
		() =>
			new Map(
				(projectsData?.pages.flatMap((p) => p.items) ?? []).map((p) => [
					p.id,
					p,
				]),
			),
		[projectsData],
	);
	// Projects that have work for this person, with how much, in list order.
	const projectTabs = useMemo(() => {
		const counts = new Map<string, number>();
		for (const task of tasks) {
			counts.set(task.project_id, (counts.get(task.project_id) ?? 0) + 1);
		}
		return [...counts.entries()].map(([id, count]) => ({ id, count }));
	}, [tasks]);
	const statusById = useQueries({
		queries: projectTabs.map((p) => taskStatusesQueryOptions(p.id)),
		combine: combineStatuses,
	});

	// Fall back to "All" when the selected project has no tasks left.
	const activeProject = projectTabs.some((p) => p.id === projectFilter)
		? projectFilter
		: ALL_PROJECTS;
	const buckets = useMemo(
		() =>
			bucketTasksByDue(
				activeProject === ALL_PROJECTS
					? tasks
					: tasks.filter((task) => task.project_id === activeProject),
			),
		[tasks, activeProject],
	);

	return (
		<div className="mx-auto w-full max-w-5xl px-6 py-8">
			<header className="mb-6">
				<h1 className="font-[Syne] text-2xl font-semibold">
					{t("home.myWork.title")}
				</h1>
				<p className="mt-1 text-sm text-muted-foreground">
					{t("home.myWork.subtitle")}
				</p>
			</header>

			{isLoading ? (
				<div className="space-y-2">
					{[0, 1, 2, 3].map((i) => (
						<Skeleton key={i} className="h-11 w-full" />
					))}
				</div>
			) : isError ? (
				<div className="flex flex-col items-center justify-center gap-2 rounded-xl border border-destructive/20 bg-destructive/5 py-10 text-center">
					<AlertCircle className="size-6 text-destructive/40" />
					<p className="text-sm font-medium text-destructive">
						{t("home.myTasks.loadError")}
					</p>
					<ReportIssueButton error={error} />
				</div>
			) : tasks.length === 0 ? (
				<div className="flex flex-col items-center justify-center gap-2 rounded-xl border border-dashed border-border/60 bg-muted/10 py-10 text-center">
					<CheckCircle2 className="size-6 text-muted-foreground/90" />
					<p className="text-sm font-medium text-foreground/70">
						{t("home.myTasks.emptyTitle")}
					</p>
					<p className="max-w-xs text-xs text-muted-foreground">
						{t("home.myTasks.emptyDescription")}
					</p>
				</div>
			) : (
				<>
					{projectTabs.length > 1 ? (
						<div
							role="tablist"
							aria-label={t("home.myWork.projectFilterLabel")}
							className="mb-4 flex flex-wrap items-center gap-1"
						>
							<ProjectTab
								selected={activeProject === ALL_PROJECTS}
								onSelect={() => setProjectFilter(ALL_PROJECTS)}
								label={t("home.myWork.allProjects")}
								count={tasks.length}
							/>
							{projectTabs.map((p) => (
								<ProjectTab
									key={p.id}
									selected={activeProject === p.id}
									onSelect={() => setProjectFilter(p.id)}
									label={projectsById.get(p.id)?.name ?? p.id}
									count={p.count}
								/>
							))}
						</div>
					) : null}
					<div className="space-y-5">
						{DUE_BUCKETS.map((bucket) =>
							buckets[bucket].length > 0 ? (
								<DueSection
									key={bucket}
									bucket={bucket}
									items={buckets[bucket]}
									projectName={(id) => projectsById.get(id)?.name}
									projectPrefix={(id) => projectsById.get(id)?.task_id_prefix}
									statusById={statusById}
								/>
							) : null,
						)}
					</div>
				</>
			)}
		</div>
	);
}

function ProjectTab({
	selected,
	onSelect,
	label,
	count,
}: {
	selected: boolean;
	onSelect: () => void;
	label: string;
	count: number;
}) {
	return (
		<button
			type="button"
			role="tab"
			aria-selected={selected}
			onClick={onSelect}
			className={cn(
				"flex items-center gap-1.5 rounded-full border px-3 py-1 text-xs font-medium transition-colors",
				selected
					? "border-primary/40 bg-primary/10 text-primary"
					: "border-border/60 text-muted-foreground hover:bg-muted/50",
			)}
		>
			<span className="max-w-48 truncate">{label}</span>
			<span className="tabular-nums opacity-70">{count}</span>
		</button>
	);
}

function DueSection({
	bucket,
	items,
	projectName,
	projectPrefix,
	statusById,
}: {
	bucket: DueBucket;
	items: BucketedTask[];
	projectName: (id: string) => string | undefined;
	projectPrefix: (id: string) => string | undefined;
	statusById: Map<string, TaskStatus>;
}) {
	const { t } = useTranslation("shared");
	const relative = (days: number) => {
		if (days < 0) return t("home.dueSoon.overdue", { count: -days });
		if (days === 0) return t("home.dueSoon.today");
		if (days === 1) return t("home.dueSoon.tomorrow");
		return t("home.dueSoon.inDays", { count: days });
	};
	const headingId = `my-work-${bucket}`;
	return (
		<section
			aria-labelledby={headingId}
			className="overflow-hidden rounded-xl border border-border/60 bg-card"
		>
			<h2
				id={headingId}
				className={cn(
					"flex items-center justify-between border-b border-border/50 px-4 py-2.5 text-xs font-semibold uppercase tracking-wide",
					bucket === "overdue" ? "text-destructive" : "text-muted-foreground",
				)}
			>
				<span>{t(`home.myWork.groups.${bucket}`)}</span>
				<span className="tabular-nums">{items.length}</span>
			</h2>
			<ul>
				{items.map(({ task, days }) => {
					const prefix = projectPrefix(task.project_id);
					const status = task.status_id
						? statusById.get(task.status_id)
						: undefined;
					return (
						<li
							key={task.id}
							className="border-b border-border/50 last:border-0"
						>
							<Link
								to="/projects/$projectId/tasks/$taskId"
								params={{ projectId: task.project_id, taskId: task.id }}
								className="flex items-center gap-3 px-4 py-2.5 transition-colors hover:bg-muted/50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary/40"
							>
								<span className="w-20 shrink-0 truncate font-mono text-xs text-muted-foreground">
									{prefix ? `${prefix}-${task.task_number}` : ""}
								</span>
								<span className="min-w-0 flex-1">
									<span className="block truncate text-sm text-foreground">
										{task.title}
									</span>
									<span className="block truncate text-xs text-muted-foreground">
										{projectName(task.project_id) ?? ""}
									</span>
								</span>
								{status ? (
									<span className="hidden shrink-0 items-center gap-1.5 rounded-full border border-border/60 px-2 py-0.5 text-xs text-muted-foreground sm:flex">
										<span
											aria-hidden="true"
											className="size-1.5 rounded-full bg-muted-foreground/60"
											style={
												status.color
													? { backgroundColor: status.color }
													: undefined
											}
										/>
										{status.name}
									</span>
								) : null}
								{days !== null && task.due_date ? (
									<span
										className={cn(
											"w-36 shrink-0 text-right text-xs",
											days < 0
												? "text-destructive"
												: days <= 2
													? "text-amber-600 dark:text-amber-400"
													: "text-muted-foreground",
										)}
									>
										<span className="block">{relative(days)}</span>
										<span className="block text-[11px] text-muted-foreground">
											{formatDate(
												task.due_date,
												{ day: "numeric", month: "short" },
												{ dateOnly: true },
											)}
										</span>
									</span>
								) : null}
							</Link>
						</li>
					);
				})}
			</ul>
		</section>
	);
}
