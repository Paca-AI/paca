import { useTranslation } from "react-i18next";
import { Checkbox } from "@/components/ui/checkbox";
import type { Task } from "@/lib/interaction-api";
import {
	rememberSelectableTask,
	useTaskSelectionStore,
} from "@/lib/task-selection-store";
import { cn } from "@/lib/utils";
import {
	selectFromCheckbox,
	useHasSelection,
	useIsTaskSelected,
} from "./task-selection";

/** Swallows events so checking a box never opens, drags or right-clicks the
 *  row or card around it. */
const stop = (e: React.SyntheticEvent) => e.stopPropagation();

/**
 * The selection checkbox of one task row or card. Hidden until the row is
 * hovered (the parent carries Tailwind's `group`), and always shown once
 * anything is selected so the selection is visible at a glance. Shift-click
 * selects the range from the last toggled task.
 */
export function TaskSelectionCheckbox({
	task,
	className,
	checkboxClassName,
}: {
	task: Task;
	className?: string;
	checkboxClassName?: string;
}) {
	const { t } = useTranslation("projects");
	const checked = useIsTaskSelected(task.id);
	const anySelected = useHasSelection();
	rememberSelectableTask(task);
	return (
		// biome-ignore lint/a11y/noStaticElementInteractions: wrapper only stops the row's click/drag; the checkbox inside is the control
		// biome-ignore lint/a11y/useKeyWithClickEvents: keyboard toggling goes through the checkbox itself
		<span
			className={cn(
				"flex shrink-0 items-center transition-opacity duration-150",
				checked || anySelected
					? "opacity-100"
					: "opacity-0 group-hover:opacity-100 focus-within:opacity-100",
				className,
			)}
			draggable={false}
			onClick={stop}
			onDoubleClick={stop}
			onPointerDown={stop}
			onMouseDown={(e) => {
				e.stopPropagation();
				// Shift-click must not also select text across the rows.
				if (e.shiftKey) e.preventDefault();
			}}
			onDragStart={(e) => {
				e.preventDefault();
				e.stopPropagation();
			}}
		>
			<Checkbox
				className={checkboxClassName}
				checked={checked}
				aria-label={t("bulkEdit.selectTask", { title: task.title })}
				onCheckedChange={(_, details) => {
					const ev = details.event as MouseEvent | KeyboardEvent | undefined;
					selectFromCheckbox(
						task,
						!!ev?.shiftKey,
						(ev?.target as Element | null) ?? null,
					);
				}}
			/>
		</span>
	);
}

/**
 * Selects or unselects every loaded task of a group (a list group, a board
 * column, a Gantt group). Checked when all are selected, indeterminate when
 * some are.
 */
export function GroupSelectionCheckbox({
	tasks,
	groupLabel,
	className,
	checkboxClassName,
}: {
	tasks: Task[];
	groupLabel: string;
	className?: string;
	checkboxClassName?: string;
}) {
	const { t } = useTranslation("projects");
	const selectedCount = useTaskSelectionStore((s) => {
		let n = 0;
		for (const task of tasks) if (s.selected.has(task.id)) n++;
		return n;
	});
	const anySelected = useHasSelection();
	if (tasks.length === 0) return null;
	const all = selectedCount === tasks.length;
	return (
		// biome-ignore lint/a11y/noStaticElementInteractions: wrapper only stops the header's own click (collapse); the checkbox inside is the control
		// biome-ignore lint/a11y/useKeyWithClickEvents: keyboard toggling goes through the checkbox itself
		<span
			className={cn(
				"flex shrink-0 items-center transition-opacity duration-150",
				selectedCount > 0 || anySelected
					? "opacity-100"
					: "opacity-0 group-hover/selectable:opacity-100 focus-within:opacity-100",
				className,
			)}
			onClick={stop}
			onPointerDown={stop}
			onMouseDown={stop}
		>
			<Checkbox
				className={checkboxClassName}
				checked={all}
				indeterminate={selectedCount > 0 && !all}
				aria-label={t("bulkEdit.selectGroup", { group: groupLabel })}
				onCheckedChange={() => {
					const state = useTaskSelectionStore.getState();
					if (all) state.remove(tasks.map((task) => task.id));
					else {
						for (const task of tasks) rememberSelectableTask(task);
						state.add(tasks);
					}
				}}
			/>
		</span>
	);
}
