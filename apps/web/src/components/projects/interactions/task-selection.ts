import type React from "react";
import type { Task } from "@/lib/interaction-api";
import { isMacPlatform } from "@/lib/shortcuts/keymap";
import {
	rememberedTask,
	rememberSelectableTask,
	useTaskSelectionStore,
} from "@/lib/task-selection-store";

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
	const state = useTaskSelectionStore.getState();
	rememberSelectableTask(task);
	if (range && state.anchorId && state.anchorId !== task.id) {
		const root = from?.closest(`[${SELECTION_ROOT_ATTR}]`) ?? document;
		const ids = idsBetween(root, state.anchorId, task.id);
		if (ids) {
			state.add(
				ids.flatMap((id) => {
					const t = rememberedTask(id);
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
	return useTaskSelectionStore((s) => s.selected.has(id));
}

export function useHasSelection(): boolean {
	return useTaskSelectionStore((s) => s.selected.size > 0);
}

/** The selected tasks an action on `id` should apply to: all of them when
 *  `id` is one of two or more selected tasks, otherwise null (just `id`). */
export function selectionIncluding(id: string): Task[] | null {
	const { selected } = useTaskSelectionStore.getState();
	if (selected.size < 2 || !selected.has(id)) return null;
	return [...selected.values()];
}

/** Reactive selectionIncluding: the selection map when `id` is one of two or
 *  more selected tasks, else null. */
export function useSelectionIncluding(id: string): Map<string, Task> | null {
	return useTaskSelectionStore((s) =>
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

/**
 * Anchors the drag image of `el` where the pointer grabbed it. Without an
 * explicit offset some browsers anchor the snapshot at the top-left once the
 * drag-start re-render has transformed the element. The live element is used
 * as the image: cloning a card into the document made the drag start slow.
 */
export function setElementDragImage(e: React.DragEvent, el: HTMLElement): void {
	if (!e.dataTransfer?.setDragImage) return;
	const rect = el.getBoundingClientRect();
	const inside =
		e.clientX >= rect.left &&
		e.clientX <= rect.right &&
		e.clientY >= rect.top &&
		e.clientY <= rect.bottom;
	// Grabbed outside `el` (e.g. a gantt row's chart area): keep the image next
	// to the pointer rather than at the far end of the element.
	const x = inside ? e.clientX - rect.left : Math.min(24, rect.width / 2);
	const y = inside ? e.clientY - rect.top : rect.height / 2;
	e.dataTransfer.setDragImage(el, x, y);
}

/**
 * Drag image for a single task: a small chip with its label, built off-screen.
 * Independent of the row's layout (sticky cells, scrolled charts), so it always
 * sits just below-right of the pointer.
 */
export function setTaskChipDragImage(e: React.DragEvent, label: string): void {
	if (!e.dataTransfer?.setDragImage || typeof document === "undefined") return;
	const chip = document.createElement("div");
	chip.textContent = label;
	chip.style.cssText =
		"position:fixed;top:-1000px;left:-1000px;max-width:280px;overflow:hidden;" +
		"text-overflow:ellipsis;padding:6px 12px;border-radius:8px;" +
		"font:500 13px system-ui,sans-serif;color:#111;background:#fff;" +
		"border:1px solid rgba(0,0,0,.15);box-shadow:0 4px 12px rgba(0,0,0,.2);" +
		"white-space:nowrap";
	document.body.appendChild(chip);
	e.dataTransfer.setDragImage(chip, 12, 12);
	// The browser snapshots the element when the drag starts.
	setTimeout(() => chip.remove(), 0);
}
