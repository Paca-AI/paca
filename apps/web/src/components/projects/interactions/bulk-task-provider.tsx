import { type QueryKey, useQueryClient } from "@tanstack/react-query";
import { type ReactNode, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { create } from "zustand";
import { Button } from "@/components/ui/button";
import {
	Dialog,
	DialogContent,
	DialogDescription,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog";
import { Spinner } from "@/components/ui/spinner";
import { toast } from "@/components/ui/toast";
import { useStableCallback } from "@/hooks/use-stable-callback";
import { applyDeletedTasks, beginTaskChange } from "@/lib/cache-patch";
import {
	type BulkTaskChanges,
	type BulkTaskFailure,
	bulkDeleteTasks,
	bulkUpdateTasks,
	MAX_BULK_TASKS,
	type Sprint,
	type Task,
} from "@/lib/interaction-api";
import { notifyError } from "@/lib/notify";
import type { TaskStatus, TaskType } from "@/lib/project-api";
import { useTaskSelectionStore } from "@/lib/task-selection-store";
import { BulkActionBar } from "./bulk-action-bar";
import {
	type BulkTaskActions,
	BulkTaskActionsContext,
	registerBulkTaskActions,
} from "./bulk-task-actions";
import type { EpicsPagination } from "./view-utils";

/** Tasks waiting for the bulk delete confirmation. A store rather than
 *  provider state so the layout's Mod+Backspace / context-menu delete path
 *  (outside the provider) can ask for it too. */
const useBulkDeleteRequest = create<{
	tasks: Task[] | null;
	set: (tasks: Task[] | null) => void;
}>((set) => ({ tasks: null, set: (tasks) => set({ tasks }) }));

/** Opens the bulk delete confirmation for `tasks`. */
export function requestBulkDelete(tasks: Task[]): void {
	useBulkDeleteRequest.getState().set(tasks);
}

function chunks<T>(items: T[], size: number): T[][] {
	const out: T[][] = [];
	for (let i = 0; i < items.length; i += size) {
		out.push(items.slice(i, i + size));
	}
	return out;
}

/** True when keyboard input belongs to a text field rather than the view. */
function isEditableTarget(target: EventTarget | null): boolean {
	if (!(target instanceof HTMLElement)) return false;
	return (
		target.isContentEditable ||
		target.tagName === "INPUT" ||
		target.tagName === "TEXTAREA" ||
		target.tagName === "SELECT"
	);
}

interface BulkTaskProviderProps {
	projectId: string;
	taskIdPrefix: string;
	canEdit: boolean;
	canDelete: boolean;
	/** The view the selection belongs to; switching it clears the selection.
	 *  Null for views without multi-select (Calendar, Notes, plugins). */
	scope: string | null;
	statuses: TaskStatus[];
	/** The types the Type action offers: the ones this view can create. */
	taskTypes: TaskType[];
	/** The project's epic type, from all its types: the epic action and the
	 *  rule that an epic cannot belong to an epic depend on it, whichever
	 *  types the view can create. */
	epicTypeId?: string;
	sprints: Sprint[];
	epics: Task[];
	epicsPagination?: EpicsPagination;
	tasksListQueryKey: QueryKey;
	/** Called with the ids of tasks a bulk delete removed. */
	onTasksDeleted?: (ids: string[]) => void;
	/** Told of a change as it is made, with the tasks it goes on to update. */
	onMoving?: (tasks: Task[], saved: Promise<Task[]>) => void;
	children: ReactNode;
}

/**
 * Provides bulk actions (see BulkTaskActions) to a view, and shows the bulk
 * action bar while tasks are selected and the delete confirmation. Each bulk
 * request goes through POST /tasks/bulk-update or /tasks/bulk-delete, which
 * apply the change to each task as a single edit would and report the tasks
 * they could not change.
 */
export function BulkTaskProvider({
	projectId,
	taskIdPrefix,
	canEdit,
	canDelete,
	scope,
	statuses,
	taskTypes,
	epicTypeId,
	sprints,
	epics,
	epicsPagination,
	tasksListQueryKey,
	onTasksDeleted,
	onMoving,
	children,
}: BulkTaskProviderProps) {
	const { t } = useTranslation("projects");
	const qc = useQueryClient();
	const hasSelection = useTaskSelectionStore((s) => s.selected.size > 0);
	const setScope = useTaskSelectionStore((s) => s.setScope);
	const pendingDelete = useBulkDeleteRequest((s) => s.tasks);
	const [isDeleting, setIsDeleting] = useState(false);
	// Bulk updates still running: the bar's controls wait for them.
	const [pendingUpdates, setPendingUpdates] = useState(0);

	useEffect(() => {
		setScope(scope);
	}, [scope, setScope]);
	useEffect(() => () => useTaskSelectionStore.getState().setScope(null), []);

	// Escape clears the selection, unless a dialog or menu is open (Escape
	// closes that instead) or the key goes to a text field.
	useEffect(() => {
		if (!hasSelection) return;
		const onKeyDown = (e: KeyboardEvent) => {
			if (e.key !== "Escape" || e.defaultPrevented) return;
			if (isEditableTarget(e.target)) return;
			if (document.querySelector('[role="dialog"], [role="menu"]')) return;
			useTaskSelectionStore.getState().clear();
		};
		window.addEventListener("keydown", onKeyDown);
		return () => window.removeEventListener("keydown", onKeyDown);
	}, [hasSelection]);

	const label = useStableCallback((task: Task | undefined, id: string) => {
		if (!task) return id.slice(0, 8);
		return taskIdPrefix
			? `${taskIdPrefix}-${task.task_number}`
			: `#${task.task_number}`;
	});

	/** One line per distinct reason: "PRJ-3, PRJ-7: <reason>". */
	const describeFailures = useStableCallback(
		(failed: BulkTaskFailure[], byId: Map<string, Task>) => {
			const byReason = new Map<string, string[]>();
			for (const f of failed) {
				const ids = byReason.get(f.error) ?? [];
				ids.push(label(byId.get(f.task_id), f.task_id));
				byReason.set(f.error, ids);
			}
			return [...byReason.entries()]
				.map(([reason, ids]) =>
					t("bulkEdit.failedLine", { tasks: ids.join(", "), reason }),
				)
				.join("\n");
		},
	);

	const refreshAfterChange = useStableCallback(() => {
		void qc.invalidateQueries({ queryKey: tasksListQueryKey });
		// A task's status or sprint changes its sprint's incomplete-task count.
		void qc.invalidateQueries({ queryKey: ["projects", projectId, "sprints"] });
	});

	const update = useStableCallback(
		async (targets: Task[], changes: BulkTaskChanges) => {
			if (targets.length === 0) return;
			let tasks = targets;
			let skippedEpics = 0;
			// An epic cannot belong to another epic: leave epics out of setting
			// an epic rather than have each one fail. Clearing it applies to all.
			if (changes.parent_task_id) {
				tasks = targets.filter(
					(task) =>
						task.id !== changes.parent_task_id &&
						!(epicTypeId && task.task_type_id === epicTypeId),
				);
				skippedEpics = targets.length - tasks.length;
				if (tasks.length === 0) {
					toast.add({ type: "info", title: t("bulkEdit.onlyEpics") });
					return;
				}
			}

			const byId = new Map(tasks.map((task) => [task.id, task]));
			const updated: Task[] = [];
			const failed: BulkTaskFailure[] = [];
			setPendingUpdates((n) => n + 1);
			// Shown at once; taken back for the tasks the server does not change.
			const change = beginTaskChange(
				qc,
				projectId,
				new Map(tasks.map((task) => [task.id, changes])),
			);
			let settle: (saved: Task[]) => void = () => {};
			onMoving?.(
				tasks,
				new Promise<Task[]>((resolve) => {
					settle = resolve;
				}),
			);
			try {
				for (const part of chunks(tasks, MAX_BULK_TASKS)) {
					const res = await bulkUpdateTasks(
						projectId,
						part.map((task) => task.id),
						changes,
					);
					updated.push(...res.updated);
					failed.push(...res.failed);
				}
			} catch (err) {
				notifyError(err);
			} finally {
				setPendingUpdates((n) => n - 1);
				const done = new Set(updated.map((task) => task.id));
				change.rollback([...byId.keys()].filter((id) => !done.has(id)));
				change.commit(updated);
				settle(updated);
				// The tasks that changed leave the selection; the ones that did
				// not (refused, or left out) stay selected to fix and retry. When
				// everything changed the selection is empty.
				useTaskSelectionStore.getState().remove(updated.map((task) => task.id));
				refreshAfterChange();
			}
			if (updated.length === 0 && failed.length === 0) return;

			const notes: string[] = [];
			if (failed.length > 0) notes.push(describeFailures(failed, byId));
			if (skippedEpics > 0) {
				notes.push(t("bulkEdit.epicsSkipped", { count: skippedEpics }));
			}
			if (failed.length > 0) {
				toast.add({
					type: "error",
					title: t("bulkEdit.updatedPartial", {
						updated: updated.length,
						total: tasks.length,
					}),
					description: notes.join("\n"),
					timeout: 10000,
				});
			} else {
				toast.add({
					type: "success",
					title: t("bulkEdit.updated", { count: updated.length }),
					description: notes.join("\n") || undefined,
				});
			}
		},
	);

	const confirmDelete = useStableCallback(async () => {
		const tasks = useBulkDeleteRequest.getState().tasks;
		if (!tasks || tasks.length === 0) return;
		setIsDeleting(true);
		const byId = new Map(tasks.map((task) => [task.id, task]));
		const deleted: string[] = [];
		const failed: BulkTaskFailure[] = [];
		try {
			for (const part of chunks(tasks, MAX_BULK_TASKS)) {
				const res = await bulkDeleteTasks(
					projectId,
					part.map((task) => task.id),
				);
				deleted.push(...res.deleted);
				failed.push(...res.failed);
			}
		} catch (err) {
			notifyError(err);
		} finally {
			setIsDeleting(false);
			useBulkDeleteRequest.getState().set(null);
			if (deleted.length > 0) {
				void applyDeletedTasks(qc, projectId, deleted);
				useTaskSelectionStore.getState().remove(deleted);
				onTasksDeleted?.(deleted);
			}
			refreshAfterChange();
		}
		if (failed.length > 0) {
			toast.add({
				type: "error",
				title: t("bulkEdit.deletedPartial", {
					deleted: deleted.length,
					total: tasks.length,
				}),
				description: describeFailures(failed, byId),
				timeout: 10000,
			});
		} else if (deleted.length > 0) {
			toast.add({
				type: "success",
				title: t("bulkEdit.deleted", { count: deleted.length }),
			});
		}
	});

	const actions = useMemo<BulkTaskActions>(
		() => ({
			projectId,
			taskIdPrefix,
			canEdit,
			canDelete,
			update,
			requestDelete: requestBulkDelete,
		}),
		[projectId, taskIdPrefix, canEdit, canDelete, update],
	);

	useEffect(() => registerBulkTaskActions(actions), [actions]);

	const deleteCount = pendingDelete?.length ?? 0;

	return (
		<BulkTaskActionsContext.Provider value={actions}>
			{children}
			{scope !== null && canEdit && hasSelection && (
				<BulkActionBar
					projectId={projectId}
					statuses={statuses}
					taskTypes={taskTypes}
					epicTypeId={epicTypeId}
					busy={pendingUpdates > 0}
					sprints={sprints}
					epics={epics}
					epicsPagination={epicsPagination}
				/>
			)}
			<Dialog
				open={deleteCount > 0}
				onOpenChange={(open) => {
					if (!open && !isDeleting) useBulkDeleteRequest.getState().set(null);
				}}
			>
				<DialogContent className="max-w-sm">
					<DialogHeader>
						<DialogTitle>
							{t("bulkEdit.deleteDialog.title", { count: deleteCount })}
						</DialogTitle>
						<DialogDescription>
							{t("bulkEdit.deleteDialog.description", { count: deleteCount })}
						</DialogDescription>
					</DialogHeader>
					<DialogFooter>
						<Button
							variant="outline"
							onClick={() => useBulkDeleteRequest.getState().set(null)}
							disabled={isDeleting}
						>
							{t("bulkEdit.deleteDialog.cancel")}
						</Button>
						<Button
							variant="destructive"
							onClick={() => void confirmDelete()}
							disabled={isDeleting}
						>
							{isDeleting ? (
								<Spinner aria-hidden="true" />
							) : (
								t("bulkEdit.deleteDialog.delete", { count: deleteCount })
							)}
						</Button>
					</DialogFooter>
				</DialogContent>
			</Dialog>
		</BulkTaskActionsContext.Provider>
	);
}
