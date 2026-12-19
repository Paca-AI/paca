import {
	useInfiniteQuery,
	useMutation,
	useQueryClient,
} from "@tanstack/react-query";
import { Ban, Copy, Link2, Lock, Plus, Trash2 } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Spinner } from "@/components/ui/spinner";
import { ApiErrorCode, getApiErrorCode } from "@/lib/api-error";
import { saveTaskOptimistically } from "@/lib/cache-patch";
import {
	createTaskLink,
	type DisplayLinkType,
	deleteTaskLink,
	projectTaskLinksKey,
	type TaskLink,
	taskLinksQueryOptions,
	updateTask,
} from "@/lib/interaction-api";
import { notifyError } from "@/lib/notify";
import type { TaskStatus, TaskType } from "@/lib/project-api";
import { cn } from "@/lib/utils";
import {
	AddTaskLinkModal,
	type AddTaskLinkPayload,
} from "./add-task-link-modal";
import { SubtaskRow } from "./subtask-row";

interface TaskLinksSectionProps {
	projectId: string;
	taskId: string;
	taskIdPrefix?: string;
	canEdit?: boolean;
	statuses: TaskStatus[];
	taskTypes?: TaskType[];
	/** Types a linked task may be switched between (all but Epic) */
	normalTaskTypes?: TaskType[];
	onNavigateToTask?: (taskId: string) => void;
}

// Groups links by their display type label
type GroupedLinks = Record<string, TaskLink[]>;

const LINK_TYPE_LABEL_KEYS = {
	blocks: "taskDetail.links.types.blocks",
	is_blocked_by: "taskDetail.links.types.isBlockedBy",
	relates_to: "taskDetail.links.types.relatesTo",
	duplicates: "taskDetail.links.types.duplicates",
	is_duplicated_by: "taskDetail.links.types.isDuplicatedBy",
} as const satisfies Record<DisplayLinkType, string>;

const LINK_TYPE_ICONS = {
	blocks: { Icon: Ban, className: "" },
	// The one relationship that holds this task up, so it stands out.
	is_blocked_by: { Icon: Ban, className: "text-amber-600 dark:text-amber-500" },
	relates_to: { Icon: Link2, className: "" },
	duplicates: { Icon: Copy, className: "" },
	is_duplicated_by: { Icon: Copy, className: "" },
} as const satisfies Record<DisplayLinkType, unknown>;

const DISPLAY_ORDER: DisplayLinkType[] = [
	"blocks",
	"is_blocked_by",
	"relates_to",
	"duplicates",
	"is_duplicated_by",
];

function groupLinks(links: TaskLink[]): GroupedLinks {
	const groups: GroupedLinks = {};
	for (const link of links) {
		const key = link.display_link_type;
		if (!groups[key]) groups[key] = [];
		groups[key].push(link);
	}
	return groups;
}

export function TaskLinksSection({
	projectId,
	taskId,
	taskIdPrefix = "",
	canEdit = true,
	statuses,
	taskTypes = [],
	normalTaskTypes = [],
	onNavigateToTask,
}: TaskLinksSectionProps) {
	const { t } = useTranslation("projects");
	const qc = useQueryClient();
	const [modalOpen, setModalOpen] = useState(false);

	const linksQuery = useInfiniteQuery(taskLinksQueryOptions(projectId, taskId));
	const links = linksQuery.data?.pages.flatMap((p) => p.items) ?? [];

	const createMutation = useMutation({
		meta: { success: "added", subject: "taskLink" },
		mutationFn: ({
			sourceTaskId,
			targetTaskId,
			linkType,
		}: AddTaskLinkPayload) =>
			createTaskLink(projectId, sourceTaskId, {
				target_task_id: targetTaskId,
				link_type: linkType,
			}),
		onSuccess: () => {
			qc.invalidateQueries({
				queryKey: taskLinksQueryOptions(projectId, taskId).queryKey,
			});
			// The Gantt view draws its dependency arrows from these.
			qc.invalidateQueries({ queryKey: projectTaskLinksKey(projectId) });
		},
		onError: (err: unknown) => {
			const code = getApiErrorCode(err);
			if (code === ApiErrorCode.TaskLinkAlreadyExists) {
				notifyError(err, t("taskDetail.links.errors.alreadyExists"));
				return;
			}
			if (code === ApiErrorCode.TaskLinkSelf) {
				notifyError(err, t("taskDetail.links.errors.cannotLinkSelf"));
				return;
			}
			if (code === ApiErrorCode.TaskLinkCrossProject) {
				notifyError(err, t("taskDetail.links.errors.crossProject"));
				return;
			}
			if (code === ApiErrorCode.TaskLinkCycle) {
				notifyError(err, t("taskDetail.links.errors.cycle"));
				return;
			}
			notifyError(err, t("taskDetail.links.errors.createFailed"));
		},
	});

	const deleteMutation = useMutation({
		meta: { success: "removed", subject: "taskLink" },
		mutationFn: (linkId: string) => deleteTaskLink(projectId, taskId, linkId),
		onSuccess: () => {
			qc.invalidateQueries({
				queryKey: taskLinksQueryOptions(projectId, taskId).queryKey,
			});
			// The Gantt view draws its dependency arrows from these.
			qc.invalidateQueries({ queryKey: projectTaskLinksKey(projectId) });
		},
		onError: (err: unknown) => {
			notifyError(
				err,
				getApiErrorCode(err) === ApiErrorCode.TaskLinkNotFound
					? t("taskDetail.links.errors.notFound")
					: t("taskDetail.links.errors.deleteFailed"),
			);
		},
	});

	const updateMutation = useMutation({
		mutationFn: ({
			linkedTaskId,
			payload,
		}: {
			linkedTaskId: string;
			payload: Parameters<typeof updateTask>[2];
		}) =>
			saveTaskOptimistically(qc, projectId, linkedTaskId, payload, () =>
				updateTask(projectId, linkedTaskId, payload),
			),
		// Prefix: refreshes these rows along with the linked task everywhere else.
		onSuccess: () => {
			return qc.invalidateQueries({
				queryKey: ["projects", projectId, "tasks"],
			});
		},
		onError: (err: unknown) => {
			notifyError(err, t("taskDetail.links.errors.updateFailed"));
		},
	});

	function handleAdd(payload: AddTaskLinkPayload) {
		setModalOpen(false);
		createMutation.mutate(payload);
	}

	const grouped = groupLinks(links);
	const orderedKeys = DISPLAY_ORDER.filter((k) => grouped[k]?.length > 0);

	return (
		<div className="space-y-3">
			<h3 className="text-xs font-semibold uppercase tracking-[0.08em] text-muted-foreground flex items-center gap-2">
				<span>{t("taskDetail.links.title")}</span>
				<div className="flex-1 h-px bg-linear-to-r from-border/40 to-transparent" />
			</h3>

			{(links.length > 0 || canEdit) && (
				<div className="rounded-xl border border-border/50 bg-card/50 divide-y divide-border/50 overflow-hidden">
					{orderedKeys.map((displayType) => {
						const { Icon, className } = LINK_TYPE_ICONS[displayType];
						return (
							<div key={displayType}>
								<p
									className={cn(
										"flex items-center gap-1.5 px-3.5 pt-2.5 pb-1 text-[11px] font-semibold uppercase tracking-[0.08em] text-muted-foreground",
										className,
									)}
								>
									<Icon aria-hidden="true" className="size-3" />
									{t(LINK_TYPE_LABEL_KEYS[displayType])}
								</p>
								{grouped[displayType].map((link) => {
									const linkedTask = link.linked_task;
									const removeButton = canEdit && (
										<button
											type="button"
											onClick={() => deleteMutation.mutate(link.id)}
											className="size-6 rounded flex items-center justify-center text-muted-foreground/90 hover:text-destructive hover:bg-destructive/10 opacity-0 group-hover:opacity-100 focus-visible:opacity-100 transition-all duration-150"
											title={t("taskDetail.links.removeLink")}
											aria-label={t("taskDetail.links.removeLink")}
										>
											<Trash2 className="size-3" />
										</button>
									);
									// A task the caller may not read: show that the link
									// exists, but no details and nothing to open or edit.
									if (linkedTask.restricted) {
										return (
											<div
												key={link.id}
												className="group flex items-center gap-2 px-3.5 py-2 text-sm italic text-muted-foreground"
											>
												<Lock
													aria-hidden="true"
													className="size-3.5 shrink-0"
												/>
												<span className="flex-1 truncate">
													{t("taskDetail.links.restricted")}
												</span>
												{removeButton}
											</div>
										);
									}
									// Epic is the one type tied to the task's place in the
									// hierarchy; normal or missing types can change.
									const typeEditable =
										!linkedTask.task_type_id ||
										normalTaskTypes.some(
											(tt) => tt.id === linkedTask.task_type_id,
										);
									return (
										<SubtaskRow
											key={link.id}
											task={{ ...linkedTask, project_id: projectId }}
											taskIdPrefix={taskIdPrefix}
											statuses={statuses}
											taskTypes={typeEditable ? normalTaskTypes : taskTypes}
											showTypeField
											canEdit={canEdit}
											canEditType={typeEditable}
											onUpdate={(linkedTaskId, payload) =>
												updateMutation.mutate({ linkedTaskId, payload })
											}
											onClick={
												onNavigateToTask
													? () => onNavigateToTask(linkedTask.id)
													: undefined
											}
											actions={removeButton}
										/>
									);
								})}
							</div>
						);
					})}
					{linksQuery.hasNextPage && (
						<button
							type="button"
							onClick={() => void linksQuery.fetchNextPage()}
							disabled={linksQuery.isFetchingNextPage}
							className="flex w-full items-center justify-center gap-1.5 py-2.5 text-xs font-medium text-muted-foreground/90 hover:text-primary hover:bg-primary/5 transition-all duration-150 disabled:opacity-50"
						>
							{linksQuery.isFetchingNextPage ? (
								<>
									<Spinner aria-hidden="true" className="size-3" />
									{t("taskDetail.links.loadingMore")}
								</>
							) : (
								t("taskDetail.links.loadMore")
							)}
						</button>
					)}
					{canEdit && (
						<button
							type="button"
							onClick={() => setModalOpen(true)}
							className="flex items-center gap-1.5 px-4 py-2.5 text-sm text-muted-foreground hover:text-foreground hover:bg-muted/30 transition-all duration-150 w-full"
						>
							<Plus className="size-3" />
							{t("taskDetail.links.addButton")}
						</button>
					)}
				</div>
			)}

			{!canEdit && links.length === 0 && (
				<div className="flex items-center gap-3 px-1 py-3 text-muted-foreground/90">
					<Link2 className="size-4 opacity-70" />
					<p className="text-sm italic">{t("taskDetail.links.empty")}</p>
				</div>
			)}

			<AddTaskLinkModal
				open={modalOpen}
				onClose={() => setModalOpen(false)}
				onAdd={handleAdd}
				projectId={projectId}
				currentTaskId={taskId}
				taskIdPrefix={taskIdPrefix}
			/>
		</div>
	);
}
