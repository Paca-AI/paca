import { create } from "zustand";
import type { Task } from "@/lib/interaction-api";

/**
 * The tasks selected for a bulk action in the active view (Table, Board or
 * Gantt). One selection exists at a time and it belongs to a scope (the view):
 * switching views clears it. Rows and cards subscribe per task id, so
 * selecting one re-renders only that row, not the whole view.
 */
interface TaskSelectionState {
	scope: string | null;
	/** Selected tasks by id, in the order they were selected. */
	selected: Map<string, Task>;
	/** The task a Shift-click range starts from: the last one toggled. */
	anchorId: string | null;
	setScope: (scope: string | null) => void;
	toggle: (task: Task) => void;
	/** Selects every task given (a range, a whole group). */
	add: (tasks: Task[]) => void;
	/** Unselects every task given. */
	remove: (ids: Iterable<string>) => void;
	clear: () => void;
}

/** Last seen copy of every selectable task, so a Shift-click range (found
 *  in the DOM by id) can select tasks whose rows were never clicked. */
const seenTasks = new Map<string, Task>();

export const useTaskSelectionStore = create<TaskSelectionState>((set, get) => ({
	scope: null,
	selected: new Map(),
	anchorId: null,
	setScope: (scope) => {
		if (get().scope === scope) return;
		seenTasks.clear();
		set({ scope, selected: new Map(), anchorId: null });
	},
	toggle: (task) => {
		const selected = new Map(get().selected);
		if (selected.has(task.id)) selected.delete(task.id);
		else selected.set(task.id, task);
		set({ selected, anchorId: task.id });
	},
	add: (tasks) => {
		if (tasks.length === 0) return;
		const selected = new Map(get().selected);
		for (const task of tasks) selected.set(task.id, task);
		set({ selected });
	},
	remove: (ids) => {
		const selected = new Map(get().selected);
		let changed = false;
		for (const id of ids) changed = selected.delete(id) || changed;
		if (!changed) return;
		const anchorId = get().anchorId;
		set({
			selected,
			anchorId: anchorId && selected.has(anchorId) ? anchorId : null,
		});
	},
	clear: () => {
		if (get().selected.size === 0 && get().anchorId === null) return;
		set({ selected: new Map(), anchorId: null });
	},
}));

/** Records the latest copy of a task a view renders as selectable. Cheap and
 *  side-effect free for React (no state), so it may be called while rendering. */
export function rememberSelectableTask(task: Task): void {
	seenTasks.set(task.id, task);
}

/** The last copy of a selectable task seen by rememberSelectableTask. */
export function rememberedTask(id: string): Task | undefined {
	return seenTasks.get(id);
}
