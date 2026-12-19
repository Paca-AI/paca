import { createContext, useCallback, useContext } from "react";
import type { BulkTaskChanges, Task } from "@/lib/interaction-api";
import { selectionIncluding } from "./task-selection";
import type { TaskFieldUpdate } from "./view-utils";

/**
 * What a bulk action can do, provided by the interaction layout to the views,
 * the task context menu and the bulk action bar. Absent (null) outside a
 * layout, where every action applies to one task only.
 */
export interface BulkTaskActions {
	projectId: string;
	taskIdPrefix: string;
	canEdit: boolean;
	canDelete: boolean;
	/** Applies one change to every task given, reporting the outcome. */
	update: (tasks: Task[], changes: BulkTaskChanges) => Promise<void>;
	/** Asks to confirm deleting every task given, then deletes them. */
	requestDelete: (tasks: Task[]) => void;
}

export const BulkTaskActionsContext = createContext<BulkTaskActions | null>(
	null,
);

export function useBulkTaskActions(): BulkTaskActions | null {
	return useContext(BulkTaskActionsContext);
}

/** The mounted layout's actions, for drop targets outside it (the sidebar). */
let mountedActions: BulkTaskActions | null = null;

/** Makes `actions` reachable from outside the layout; returns the undo. */
export function registerBulkTaskActions(actions: BulkTaskActions): () => void {
	mountedActions = actions;
	return () => {
		if (mountedActions === actions) mountedActions = null;
	};
}

/**
 * useApplyToSelection for a drop target outside the layout: when `taskId` is one
 * of several selected tasks of this project, applies `changes` to all of them
 * and returns true. The changes are applied as given, since the drop names its
 * target sprint for every task.
 */
export function applyToSelectionOutside(
	projectId: string,
	taskId: string,
	changes: BulkTaskChanges,
): boolean {
	const bulk = mountedActions;
	if (!bulk?.canEdit || bulk.projectId !== projectId) return false;
	const targets = selectionIncluding(taskId);
	if (!targets) return false;
	void bulk.update(targets, changes);
	return true;
}

/**
 * The bulk form of a single-task update. A drag that keeps the dragged task in
 * its own sprint (Board sets sprint_id to the task's sprint on a status move)
 * must not pull the other selected tasks into that sprint, so a sprint_id equal
 * to the dragged task's is left out: each task then keeps its own.
 * assignment_mode is per task and has no bulk form.
 */
export function toBulkChanges(
	update: TaskFieldUpdate,
	dragged?: Task,
): BulkTaskChanges {
	const { assignment_mode: _mode, ...changes } = update;
	if (
		dragged &&
		changes.sprint_id !== undefined &&
		changes.sprint_id === (dragged.sprint_id ?? null)
	) {
		delete changes.sprint_id;
	}
	return changes;
}

/**
 * For a drag or move of one task (or its id): when it is one of several
 * selected tasks, applies `update` to all of them and returns true, so the
 * caller does not also move the task alone. Returns false otherwise.
 */
export function useApplyToSelection(): (
	task: Task | string,
	update: TaskFieldUpdate,
) => boolean {
	const bulk = useBulkTaskActions();
	return useCallback(
		(task: Task | string, update: TaskFieldUpdate) => {
			if (!bulk?.canEdit) return false;
			const id = typeof task === "string" ? task : task.id;
			const targets = selectionIncluding(id);
			if (!targets) return false;
			const dragged =
				typeof task === "string" ? targets.find((t) => t.id === id) : task;
			void bulk.update(targets, toBulkChanges(update, dragged));
			return true;
		},
		[bulk],
	);
}
