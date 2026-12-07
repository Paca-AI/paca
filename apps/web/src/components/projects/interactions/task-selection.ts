import type React from "react";
import { create } from "zustand";
import type { Task } from "@/lib/interaction-api";
import { isMacPlatform } from "@/lib/shortcuts/keymap";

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
	/** Replaces the snapshots of selected tasks with fresher copies. */
	refresh: (tasks: Task[]) => void;
	clear: () => void;
}

/** Last seen copy of every selectable task, so a Shift-click range (found
 *  in the DOM by id) can select tasks whose rows were never clicked. */
const seenTasks = new Map<string, Task>();

export const useTaskSelection = create<TaskSelectionState>((set, get) => ({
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
	refresh: (tasks) => {
		const current = get().selected;
		if (!tasks.some((t) => current.has(t.id))) return;
		const selected = new Map(current);
		for (const task of tasks) {
			if (selected.has(task.id)) selected.set(task.id, task);
		}
		set({ selected });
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

/** Marks the element of a selectable task; a Shift-click range is every
 *  marked element between two tasks, in the order they appear on screen. */
export const SELECTABLE_TASK_ATTR = "data-selectable-task";
/** Marks the view element a Shift-click range stays inside. */
export const SELECTION_ROOT_ATTR = "data-task-selection-root";

/** The ids of the selectable tasks from `fromId` to `toId` inclusive, in
 *  screen order (groups, expanded subtasks and board columns included), or
 *  null when either is not on screen. */
export function idsBetween(
	root: ParentNode,
	fromId: string,
	toId: string,
): string[] | null {
	const ids: string[] = [];
	const seen = new Set<string>();
	for (const el of root.querySelectorAll(`[${SELECTABLE_TASK_ATTR}]`)) {
		const id = el.getAttribute(SELECTABLE_TASK_ATTR);
		if (id && !seen.has(id)) {
			seen.add(id);
			ids.push(id);
		}
	}
	const a = ids.indexOf(fromId);
	const b = ids.indexOf(toId);
	if (a < 0 || b < 0) return null;
	return ids.slice(Math.min(a, b), Math.max(a, b) + 1);
}

/** Selects from the anchor to `task` (Shift), or toggles `task` alone. */
function select(task: Task, range: boolean, from: Element | null): void {
	const state = useTaskSelection.getState();
	rememberSelectableTask(task);
	if (range && state.anchorId && state.anchorId !== task.id) {
		const root = from?.closest(`[${SELECTION_ROOT_ATTR}]`) ?? document;
		const ids = idsBetween(root, state.anchorId, task.id);
		if (ids) {
			state.add(
				ids.flatMap((id) => {
					const t = seenTasks.get(id);
					return t ? [t] : [];
				}),
			);
			return;
		}
	}
	state.toggle(task);
}

/** True when the click asks to toggle one task: ⌘ on a Mac, Ctrl elsewhere
 *  (on a Mac Ctrl-click opens the context menu). */
function isToggleClick(e: { metaKey: boolean; ctrlKey: boolean }): boolean {
	return isMacPlatform() ? e.metaKey : e.ctrlKey;
}

/**
 * Handles a click on a selectable row or card: ⌘-click (Ctrl-click off a
 * Mac) toggles the task, Shift-click selects from the last toggled task to
 * this one. Returns true when the click selected, so the caller does not
 * also open the task.
 */
export function selectOnClick(
	e: React.MouseEvent<HTMLElement>,
	task: Task,
): boolean {
	if (!e.shiftKey && !isToggleClick(e)) return false;
	e.preventDefault();
	e.stopPropagation();
	select(task, e.shiftKey, e.currentTarget);
	return true;
}

/** A selection checkbox was clicked: Shift extends the range, anything else
 *  toggles the task. */
export function selectFromCheckbox(
	task: Task,
	shiftKey: boolean,
	from: Element | null,
): void {
	select(task, shiftKey, from);
}

/** Stops Shift-mousedown from starting a text selection across the rows a
 *  Shift-click range is about to select. */
export function preventShiftTextSelection(e: React.MouseEvent): void {
	if (e.shiftKey) e.preventDefault();
}

export function useIsTaskSelected(id: string): boolean {
	return useTaskSelection((s) => s.selected.has(id));
}

export function useHasSelection(): boolean {
	return useTaskSelection((s) => s.selected.size > 0);
}

/** The selected tasks an action on `id` should apply to: all of them when
 *  `id` is one of two or more selected tasks, otherwise null (just `id`). */
export function selectionIncluding(id: string): Task[] | null {
	const { selected } = useTaskSelection.getState();
	if (selected.size < 2 || !selected.has(id)) return null;
	return [...selected.values()];
}

/** Reactive selectionIncluding: the selection map when `id` is one of two or
 *  more selected tasks, else null. */
export function useSelectionIncluding(id: string): Map<string, Task> | null {
	return useTaskSelection((s) =>
		s.selected.size > 1 && s.selected.has(id) ? s.selected : null,
	);
}

/**
 * When the dragged task is one of several selected, replaces the browser's
 * drag image with a "N tasks" chip, so it is clear the drop moves all of them.
 */
export function setSelectionDragImage(
	e: React.DragEvent,
	taskId: string,
	label: (count: number) => string,
): void {
	const targets = selectionIncluding(taskId);
	if (!targets || typeof document === "undefined") return;
	const chip = document.createElement("div");
	chip.textContent = label(targets.length);
	chip.style.cssText =
		"position:fixed;top:-1000px;left:-1000px;padding:6px 12px;border-radius:9999px;" +
		"font:600 13px system-ui,sans-serif;color:#fff;background:#4f46e5;" +
		"box-shadow:0 4px 12px rgba(0,0,0,.2);white-space:nowrap";
	document.body.appendChild(chip);
	e.dataTransfer.setDragImage(chip, 12, 12);
	// The browser snapshots the element when the drag starts.
	setTimeout(() => chip.remove(), 0);
}
