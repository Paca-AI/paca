import { create } from "zustand";

/**
 * Multi-select state for the table view: which task rows are ticked for a
 * bulk change. A store rather than props so a row subscribes only to its own
 * tick (and to whether selecting is possible at all) without the selection
 * being threaded through every group and nesting level in between.
 *
 * `enabled` is switched on by the view that renders the bulk bar and off
 * again when it unmounts; rows in views without one show no checkbox.
 */
interface TaskSelectionState {
	enabled: boolean;
	selected: Record<string, true>;
	count: number;
	setEnabled: (enabled: boolean) => void;
	toggle: (taskId: string) => void;
	/** Replace the selection, e.g. with the tasks a bulk change failed on. */
	setSelected: (taskIds: string[]) => void;
	clear: () => void;
}

export const useTaskSelectionStore = create<TaskSelectionState>((set) => ({
	enabled: false,
	selected: {},
	count: 0,
	setEnabled: (enabled) =>
		set(
			enabled ? { enabled: true } : { enabled: false, selected: {}, count: 0 },
		),
	toggle: (taskId) =>
		set((state) => {
			const selected = { ...state.selected };
			if (selected[taskId]) delete selected[taskId];
			else selected[taskId] = true;
			return { selected, count: Object.keys(selected).length };
		}),
	setSelected: (taskIds) =>
		set({
			selected: Object.fromEntries(taskIds.map((id) => [id, true as const])),
			count: new Set(taskIds).size,
		}),
	clear: () => set({ selected: {}, count: 0 }),
}));
