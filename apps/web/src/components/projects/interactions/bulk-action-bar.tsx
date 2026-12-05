import { X } from "lucide-react";
import { useEffect } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import {
	NativeSelect,
	NativeSelectOption,
} from "@/components/ui/native-select";
import type { ProjectMember, TaskStatus } from "@/lib/project-api";
import { useTaskSelectionStore } from "@/lib/task-selection-store";
import { IMPORTANCE_BUCKET_VALUES, PRIORITY_LEVELS } from "./priority";
import type { TaskFieldUpdate } from "./view-utils";

const UNASSIGNED = "__unassigned";

/**
 * The bar that appears at the bottom of the table view while rows are
 * ticked. Picking a value applies it to every ticked task through the same
 * per-task update the row's own inline controls use, then clears the
 * selection. Escape clears it too.
 */
export function BulkActionBar({
	statuses,
	members = [],
	onUpdateTaskField,
}: {
	statuses: TaskStatus[];
	/** People offered under "Assign to". Agents are left out on purpose:
	 *  assigning a task to one starts it working, and a bulk change should
	 *  not start a batch of agent runs by accident. */
	members?: ProjectMember[];
	onUpdateTaskField: (taskId: string, update: TaskFieldUpdate) => void;
}) {
	const { t } = useTranslation("projects");
	const count = useTaskSelectionStore((s) => s.count);
	const clear = useTaskSelectionStore((s) => s.clear);

	useEffect(() => {
		if (count === 0) return;
		const onKey = (e: KeyboardEvent) => {
			if (e.key === "Escape") clear();
		};
		window.addEventListener("keydown", onKey);
		return () => window.removeEventListener("keydown", onKey);
	}, [count, clear]);

	if (count === 0) return null;

	const people = members.filter(
		(m) => !m.member_type || m.member_type === "human",
	);

	const apply = (update: TaskFieldUpdate) => {
		for (const taskId of Object.keys(
			useTaskSelectionStore.getState().selected,
		)) {
			onUpdateTaskField(taskId, update);
		}
		clear();
	};

	return (
		<div
			role="toolbar"
			aria-label={t("bulkEdit.toolbarLabel")}
			className="fixed inset-x-4 bottom-20 z-50 mx-auto flex w-fit max-w-full flex-wrap items-center gap-2 rounded-xl border bg-popover px-3 py-2 text-popover-foreground shadow-lg"
		>
			<span className="px-1 text-sm font-medium tabular-nums">
				{t("bulkEdit.selected", { count })}
			</span>
			<NativeSelect
				size="sm"
				aria-label={t("bulkEdit.setStatus")}
				value=""
				onChange={(e) => {
					if (e.target.value) apply({ status_id: e.target.value });
				}}
			>
				<NativeSelectOption value="">
					{t("bulkEdit.setStatus")}
				</NativeSelectOption>
				{statuses.map((status) => (
					<NativeSelectOption key={status.id} value={status.id}>
						{status.name}
					</NativeSelectOption>
				))}
			</NativeSelect>
			<NativeSelect
				size="sm"
				aria-label={t("bulkEdit.setImportance")}
				value=""
				onChange={(e) => {
					if (e.target.value !== "") {
						apply({
							importance: IMPORTANCE_BUCKET_VALUES[Number(e.target.value)],
						});
					}
				}}
			>
				<NativeSelectOption value="">
					{t("bulkEdit.setImportance")}
				</NativeSelectOption>
				{PRIORITY_LEVELS.map((level) => (
					<NativeSelectOption key={level.value} value={String(level.value)}>
						{t(level.labelKey)}
					</NativeSelectOption>
				))}
			</NativeSelect>
			{people.length > 0 && (
				<NativeSelect
					size="sm"
					aria-label={t("bulkEdit.setAssignee")}
					value=""
					onChange={(e) => {
						if (e.target.value === UNASSIGNED) apply({ assignee_ids: [] });
						else if (e.target.value) {
							apply({ assignee_ids: [e.target.value] });
						}
					}}
				>
					<NativeSelectOption value="">
						{t("bulkEdit.setAssignee")}
					</NativeSelectOption>
					<NativeSelectOption value={UNASSIGNED}>
						{t("bulkEdit.unassigned")}
					</NativeSelectOption>
					{people.map((member) => (
						<NativeSelectOption key={member.id} value={member.id}>
							{member.full_name || member.username}
						</NativeSelectOption>
					))}
				</NativeSelect>
			)}
			<label className="flex items-center gap-1.5 text-sm text-muted-foreground">
				{t("bulkEdit.dueDate")}
				<input
					type="date"
					className="h-8 rounded-lg border border-input bg-transparent px-2 text-sm text-foreground"
					onChange={(e) => {
						if (e.target.value) {
							apply({ due_date: `${e.target.value}T00:00:00Z` });
						}
					}}
				/>
			</label>
			<Button
				variant="ghost"
				size="sm"
				onClick={() => apply({ due_date: null })}
			>
				{t("bulkEdit.clearDueDate")}
			</Button>
			<Button
				variant="ghost"
				size="icon-sm"
				aria-label={t("bulkEdit.clearSelection")}
				onClick={clear}
			>
				<X aria-hidden="true" />
			</Button>
		</div>
	);
}
