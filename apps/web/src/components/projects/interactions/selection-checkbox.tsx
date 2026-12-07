import { useTranslation } from "react-i18next";
import { Checkbox } from "@/components/ui/checkbox";
import type { Task } from "@/lib/interaction-api";
import { cn } from "@/lib/utils";
import {
	rememberSelectableTask,
	selectFromCheckbox,
	useHasSelection,
	useIsTaskSelected,
	useTaskSelection,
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
	label,
	className,
}: {
	task: Task;
	/** The task's display id, for the accessible name. */
	label: string;
	className?: string;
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
				checked={checked}
				aria-label={t("bulk.selectTask", { id: label })}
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
}: {
	tasks: Task[];
	groupLabel: string;
	className?: string;
}) {
	const { t } = useTranslation("projects");
	const selectedCount = useTaskSelection((s) => {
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
				checked={all}
				indeterminate={selectedCount > 0 && !all}
				aria-label={t("bulk.selectGroup", { group: groupLabel })}
				onCheckedChange={() => {
					const state = useTaskSelection.getState();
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
