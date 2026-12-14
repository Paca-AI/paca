import { useInfiniteQuery, useMutation, useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { ChevronRight, Plus, X } from "lucide-react";
import { Fragment, useState } from "react";
import { useTranslation } from "react-i18next";
import { AssigneePicker } from "@/components/projects/interactions/assignee-picker";
import {
	AlertDialog,
	AlertDialogAction,
	AlertDialogCancel,
	AlertDialogContent,
	AlertDialogDescription,
	AlertDialogFooter,
	AlertDialogHeader,
	AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import {
	type Initiative,
	type InitiativeProjectWork,
	type InitiativeTask,
	removeInitiativeProject,
	removeInitiativeTask,
} from "@/lib/initiative-api";
import {
	childTasksInfiniteQueryOptions,
	type Task,
} from "@/lib/interaction-api";
import { taskStatusesQueryOptions } from "@/lib/project-api";
import { cn } from "@/lib/utils";
import { COLUMN_HEADING, CountBadge, GroupHeader } from "./group-header";
import { elapsedShare, formatDay } from "./initiative-meta";
import { ProgressBar } from "./progress-bar";
import { useInvalidateInitiatives } from "./use-invalidate-initiatives";

const COLUMNS = 6;

/** The linked epics and tasks, grouped by the project each one lives in, the
 *  way a backlog groups its rows. A project's heading carries its share of the
 *  work. Rows open to subtasks. */
export function WorkList({
	initiative,
	tasks,
	canWrite,
	onAddWork,
}: {
	initiative: Initiative;
	tasks: InitiativeTask[];
	canWrite: boolean;
	onAddWork: (projectId: string) => void;
}) {
	const today = elapsedShare(initiative);

	return (
		<>
			{initiative.work.projects.map((project) => (
				<ProjectGroup
					key={project.project_id}
					initiativeId={initiative.id}
					project={project}
					tasks={tasks.filter((t) => t.project_id === project.project_id)}
					today={today}
					canWrite={canWrite}
					onAddWork={onAddWork}
				/>
			))}
		</>
	);
}

function ProjectGroup({
	initiativeId,
	project,
	tasks,
	today,
	canWrite,
	onAddWork,
}: {
	initiativeId: string;
	project: InitiativeProjectWork;
	tasks: InitiativeTask[];
	today: number | null;
	canWrite: boolean;
	onAddWork: (projectId: string) => void;
}) {
	const { t } = useTranslation("initiatives");
	const [open, setOpen] = useState(true);
	const [confirmingRemove, setConfirmingRemove] = useState(false);
	const invalidate = useInvalidateInitiatives();
	const remove = useMutation({
		mutationFn: () => removeInitiativeProject(initiativeId, project.project_id),
		onSuccess: invalidate,
	});

	return (
		<section aria-label={project.name} className="border-b border-border/50">
			<GroupHeader
				name={project.name}
				open={open}
				onToggle={() => setOpen((v) => !v)}
			>
				{project.total > 0 && (
					<ProgressBar
						measure="work"
						label={project.name}
						ratio={project.done / project.total}
						today={today}
						className="h-1.5 w-28 shrink-0"
					/>
				)}
				<CountBadge>
					{project.done}/{project.total}
				</CountBadge>
				{canWrite && (
					<Button
						variant="ghost"
						size="icon-sm"
						aria-label={t("work.removeProject", { name: project.name })}
						title={t("work.removeProjectHint")}
						disabled={remove.isPending}
						onClick={() => setConfirmingRemove(true)}
					>
						<X className="size-3.5" />
					</Button>
				)}
			</GroupHeader>
			{open && (
				<>
					<div className="overflow-x-auto">
						<table className="w-full min-w-[42rem] table-fixed text-sm">
							<thead className="bg-muted/20">
								<tr
									className={cn(
										COLUMN_HEADING,
										"border-y border-border/50 text-left [&>th]:px-3 [&>th]:py-1.5 [&>th]:font-bold",
									)}
								>
									<th className="truncate">{t("work.task")}</th>
									<th className="w-36 truncate">{t("fields.status")}</th>
									<th className="w-28 truncate">{t("work.assignees")}</th>
									<th className="w-28 truncate">{t("work.dueDate")}</th>
									<th className="w-16 truncate">{t("work.done")}</th>
									<th className="w-12">
										<span className="sr-only">{t("work.actions")}</span>
									</th>
								</tr>
							</thead>
							<tbody>
								{tasks.map((task) => (
									<WorkRow
										key={task.id}
										task={task}
										project={project}
										progress={task.progress}
										depth={0}
										unlink={canWrite ? initiativeId : undefined}
									/>
								))}
								{tasks.length === 0 && (
									<tr className="border-b border-dashed border-border/50">
										<td
											colSpan={COLUMNS}
											className="px-10 py-3 text-xs text-muted-foreground"
										>
											{t("work.nothingInProject")}
										</td>
									</tr>
								)}
							</tbody>
						</table>
					</div>
					{canWrite && (
						<button
							type="button"
							aria-label={t("work.addFrom", { name: project.name })}
							onClick={() => onAddWork(project.project_id)}
							className="flex w-full items-center gap-2.5 px-4 py-2.5 text-sm text-muted-foreground hover:bg-muted/30 hover:text-foreground"
						>
							<Plus className="size-3" />
							{t("work.add")}
						</button>
					)}
				</>
			)}
			<AlertDialog open={confirmingRemove} onOpenChange={setConfirmingRemove}>
				<AlertDialogContent>
					<AlertDialogHeader>
						<AlertDialogTitle>
							{t("work.removeProjectTitle", { name: project.name })}
						</AlertDialogTitle>
						<AlertDialogDescription>
							{t("work.removeProjectDescription")}
						</AlertDialogDescription>
					</AlertDialogHeader>
					<AlertDialogFooter>
						<AlertDialogCancel>{t("actions.cancel")}</AlertDialogCancel>
						<AlertDialogAction
							variant="destructive"
							disabled={remove.isPending}
							onClick={() => remove.mutate()}
						>
							{t("actions.remove")}
						</AlertDialogAction>
					</AlertDialogFooter>
				</AlertDialogContent>
			</AlertDialog>
		</section>
	);
}

function WorkRow({
	task,
	project,
	progress,
	depth,
	unlink,
}: {
	task: Task;
	project: InitiativeProjectWork;
	/** Leaf progress, for a directly linked task. */
	progress?: { done: number; total: number };
	depth: number;
	/** The initiative to unlink from; only directly linked rows have it. */
	unlink?: string;
}) {
	const { t, i18n } = useTranslation("initiatives");
	const [open, setOpen] = useState(false);
	const invalidate = useInvalidateInitiatives();
	const { data: statuses = [] } = useQuery(
		taskStatusesQueryOptions(task.project_id),
	);
	const status = statuses.find((s) => s.id === task.status_id);
	const children = task.subtask_count ?? 0;
	const key = project.task_id_prefix
		? `${project.task_id_prefix}-${task.task_number}`
		: `#${task.task_number}`;
	const remove = useMutation({
		mutationFn: (initiativeId: string) =>
			removeInitiativeTask(initiativeId, task.id),
		onSuccess: invalidate,
	});

	return (
		<Fragment>
			<tr className="border-b border-dashed border-border/50 hover:bg-muted/30 [&>td]:px-3 [&>td]:py-2.5">
				<td>
					<div
						className="flex min-w-0 items-center gap-1.5"
						style={{ paddingLeft: depth * 20 }}
					>
						{children > 0 ? (
							<button
								type="button"
								aria-expanded={open}
								aria-label={t("work.subtasks", { title: task.title })}
								onClick={() => setOpen((v) => !v)}
								className="flex size-6 shrink-0 items-center justify-center rounded-md text-muted-foreground hover:bg-muted"
							>
								<ChevronRight className={cn("size-3.5", open && "rotate-90")} />
							</button>
						) : (
							<span aria-hidden className="size-6 shrink-0" />
						)}
						<Link
							to="/projects/$projectId/tasks/$taskId"
							params={{ projectId: task.project_id, taskId: task.id }}
							className="flex min-w-0 items-center gap-2 hover:underline"
						>
							<span className="shrink-0 font-[JetBrains_Mono,monospace] text-xs font-semibold tracking-wider text-muted-foreground">
								{key}
							</span>
							<span className="truncate font-medium">{task.title}</span>
						</Link>
					</div>
				</td>
				<td>
					{status ? (
						<span className="inline-flex max-w-full items-center gap-1.5 rounded-full border border-border/60 bg-muted/40 px-2.5 py-0.5 text-xs font-semibold text-muted-foreground">
							<span
								aria-hidden
								className="size-1.5 rounded-full"
								style={{ background: status.color ?? "currentColor" }}
							/>
							<span className="truncate">{status.name}</span>
						</span>
					) : (
						"–"
					)}
				</td>
				<td>
					<AssigneePicker
						projectId={task.project_id}
						assigneeIds={task.assignee_ids ?? []}
						canEdit={false}
						onChange={() => {}}
					/>
				</td>
				<td className="whitespace-nowrap text-xs">
					{task.due_date
						? formatDay(task.due_date.slice(0, 10), i18n.language)
						: "–"}
				</td>
				<td className="text-xs tabular-nums">
					{progress
						? `${progress.done}/${progress.total}`
						: children > 0
							? `${task.subtask_done_count ?? 0}/${children}`
							: "–"}
				</td>
				<td>
					{unlink && (
						<Button
							variant="ghost"
							size="icon-sm"
							aria-label={t("work.unlink", { title: task.title })}
							disabled={remove.isPending}
							onClick={() => remove.mutate(unlink)}
						>
							<X className="size-3.5" />
						</Button>
					)}
				</td>
			</tr>
			{open && <ChildRows parent={task} project={project} depth={depth + 1} />}
		</Fragment>
	);
}

/** A row's subtasks, fetched from its project when it opens. */
function ChildRows({
	parent,
	project,
	depth,
}: {
	parent: Task;
	project: InitiativeProjectWork;
	depth: number;
}) {
	const { t } = useTranslation("initiatives");
	const query = useInfiniteQuery(
		childTasksInfiniteQueryOptions(parent.project_id, parent.id),
	);
	const note = (content: React.ReactNode) => (
		<tr>
			<td
				colSpan={COLUMNS}
				className="px-2 py-1.5 text-xs text-muted-foreground"
			>
				<div style={{ paddingLeft: depth * 20 + 30 }}>{content}</div>
			</td>
		</tr>
	);
	if (query.isPending) return note("…");
	if (query.isError) return note(t("loadError"));
	return (
		<>
			{query.data.pages
				.flatMap((p) => p.items)
				.map((child) => (
					<WorkRow
						key={child.id}
						task={child}
						project={project}
						depth={depth}
					/>
				))}
			{query.hasNextPage &&
				note(
					<button
						type="button"
						className="font-semibold"
						onClick={() => query.fetchNextPage()}
					>
						{t("loadMore")}
					</button>,
				)}
		</>
	);
}
