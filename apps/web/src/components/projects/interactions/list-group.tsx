import { ChevronDown, ChevronRight, Pencil, Play, Plus } from "lucide-react";
import { Fragment, memo, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";

import { useIsMobile } from "@/hooks/use-mobile";
import { useStableCallback } from "@/hooks/use-stable-callback";
import { useStableValue } from "@/hooks/use-stable-value";

import type { ChildTaskFilters, Sprint, Task } from "@/lib/interaction-api";
import {
	type CustomFieldDefinition,
	findEpicType,
	type ProjectMember,
	type TaskStatus,
	type TaskType,
} from "@/lib/project-api";
import { cn } from "@/lib/utils";

import { AddTaskRow } from "./add-task-row";
import { useApplyToSelection, useBulkTaskActions } from "./bulk-task-actions";
import {
	DRAG_FOLLOWER_CLASS,
	DRAG_ITEM_ATTR,
	DRAG_ITEM_CLASS,
	DRAG_SHIFT_ATTR,
	DRAG_ZONE_ATTR,
	landDrop,
	startDragSession,
	useDragEnd,
	useDragGap,
} from "./drag-animation";
import { EditSprintDialog } from "./edit-sprint-dialog";
import { GroupSelectionCheckbox } from "./selection-checkbox";
import type { SprintFormPayload } from "./sprint-form-modal";
import { SprintStatusBadge } from "./sprint-status-badge";
import { StartSprintModal } from "./start-sprint-modal";
import { SubtaskRows } from "./subtask-rows";
import { TaskContextMenu } from "./task-context-menu";
import { getRowColConfig, TaskRow } from "./task-row";
import { setSelectionDragImage } from "./task-selection";
import type { CellPagination } from "./use-task-view";
import {
	buildColumnDropUpdate,
	type ColumnGroupDef,
	defaultCreateStatusId,
	type EpicsPagination,
	getTaskSwimlaneKey,
	type TaskFieldUpdate,
} from "./view-utils";

const EMPTY_EPICS: Task[] = [];

// The copy of an Epic shown without its subtask counts, kept per source task so
// the row it feeds stays memoized between renders.
const countlessEpics = new WeakMap<Task, Task>();
function withoutSubtaskCounts(task: Task): Task {
	let copy = countlessEpics.get(task);
	if (!copy) {
		copy = { ...task, subtask_count: 0, subtask_done_count: 0 };
		countlessEpics.set(task, copy);
	}
	return copy;
}

// ── Props ────────────────────────────────────────────────────────────────────

export interface ListGroupProps {
	groupDef: ColumnGroupDef;
	tasks: Task[];
	statuses: TaskStatus[];
	taskTypes: TaskType[];
	members: ProjectMember[];
	reporters?: ProjectMember[];
	customFields: CustomFieldDefinition[];
	epics?: Task[];
	/** Load-more state for the epic picker, shared by every row in this group. */
	epicsPagination?: EpicsPagination;
	canCreate: boolean;
	defaultCollapsed?: boolean;
	fieldSum?: string;
	swimlaneDefs: ColumnGroupDef[];
	swimlaneBy: string | undefined;
	onCreateTask: (
		statusId: string,
		title: string,
		taskTypeId?: string | null,
		extraFields?: TaskFieldUpdate,
	) => Promise<void>;
	onTaskClick: (task: Task) => void;
	manualSort?: boolean;
	onReorderTask?: (groupKey: string, taskId: string, newIndex: number) => void;
	onStatusChange?: (taskId: string, newStatusId: string) => void;
	canEdit?: boolean;
	isStatusGrouping: boolean;
	sortBy?: string;
	onUpdateTaskField?: (taskId: string, update: TaskFieldUpdate) => void;
	visibleFields: string[];
	taskIdPrefix?: string;
	/** Sprint data when column_by === "sprint" */
	sprint?: Sprint;
	/** Another sprint already active in the project, if any — passed through
	 * to the Start Sprint modal's non-blocking warning. */
	otherActiveSprint?: Sprint | null;
	onStartSprint?: (
		sprintId: string,
		payload: SprintFormPayload,
	) => Promise<void>;
	onCreateSprint?: () => void;
	/** Whether the sprint's group header offers editing it (name, goal, dates). */
	canEditSprint?: boolean;
	/** Extra fields merged into the create-task payload (e.g. sprint_id) */
	extraCreateFields?: TaskFieldUpdate;
	columnBy?: string;
	/** Adjacent groups for the Mod+Left/Right "move column" shortcut. */
	prevGroupDef?: ColumnGroupDef;
	nextGroupDef?: ColumnGroupDef;
	/** All groups of the active view, for the context menu's "Move to" submenu. */
	allGroupDefs?: ColumnGroupDef[];
	/** Opens the delete-confirmation dialog — Mod+Backspace shortcut. */
	onDeleteTask?: (taskId: string) => void;
	projectId: string;
	onCollapseChange?: (collapsed: boolean) => void;
	groupPagination?: CellPagination & {
		/** With swimlanes, each band pages on its own. */
		lanes?: Record<string, CellPagination>;
	};
	/** Total task count from the API, used in place of tasks.length in the header badge */
	totalCount?: number;
	/** Field sum from the API, used in place of the front-end computed sum in the header badge */
	apiFieldSum?: number;
	/** Set when the view nests subtasks under their parents. */
	nesting?: SubtaskNesting;
}

export interface SubtaskNesting {
	isExpanded: (taskId: string) => boolean;
	onToggle: (taskId: string) => void;
	/** The view's filters/sort, applied to each parent's children. */
	filters: ChildTaskFilters;
	filtersActive: boolean;
}

interface ListRowContentProps {
	task: Task;
	taskIdPrefix: string;
	statuses: TaskStatus[];
	taskTypes: TaskType[];
	epics: Task[];
	epicsPagination: EpicsPagination | undefined;
	customFields: CustomFieldDefinition[];
	visibleFields: string[];
	canEdit: boolean;
	isDragging: boolean;
	draggable: boolean;
	projectId: string;
	columnDefs: ColumnGroupDef[] | undefined;
	prevGroupDef: ColumnGroupDef | undefined;
	nextGroupDef: ColumnGroupDef | undefined;
	nested: boolean;
	expanded: boolean;
	onOpen: (task: Task) => void;
	onUpdateTaskField:
		| ((taskId: string, update: TaskFieldUpdate) => void)
		| undefined;
	onDelete: ((taskId: string) => void) | undefined;
	onMoveToGroupDef: (task: Task, target: ColumnGroupDef) => void;
	onToggleSubtasks: (taskId: string) => void;
}

/** A table row and its context menu. Memoized with stable props, so opening a
 *  task or loading more rows re-renders only the rows that changed instead of
 *  every row in the table. */
const ListRowContent = memo(function ListRowContent({
	task,
	taskIdPrefix,
	statuses,
	taskTypes,
	epics,
	epicsPagination,
	customFields,
	visibleFields,
	canEdit,
	isDragging,
	draggable,
	projectId,
	columnDefs,
	prevGroupDef,
	nextGroupDef,
	nested,
	expanded,
	onOpen,
	onUpdateTaskField,
	onDelete,
	onMoveToGroupDef,
	onToggleSubtasks,
}: ListRowContentProps) {
	return (
		<TaskContextMenu
			task={task}
			statuses={statuses}
			taskTypes={taskTypes}
			epics={epics}
			epicsPagination={epicsPagination}
			canEdit={canEdit}
			onOpen={() => onOpen(task)}
			onUpdate={onUpdateTaskField}
			onDelete={canEdit ? onDelete : undefined}
			columnDefs={columnDefs}
			onMoveToColumnDef={onMoveToGroupDef}
			taskIdPrefix={taskIdPrefix}
			projectId={projectId}
		>
			<TaskRow
				task={task}
				taskIdPrefix={taskIdPrefix}
				statuses={statuses}
				taskTypes={taskTypes}
				epics={epics}
				epicsPagination={epicsPagination}
				customFields={customFields}
				visibleFields={visibleFields}
				onClick={() => onOpen(task)}
				isDragging={isDragging}
				draggable={draggable}
				canEdit={canEdit}
				onUpdateTaskField={onUpdateTaskField}
				onDelete={canEdit ? onDelete : undefined}
				onMoveLeft={
					canEdit && prevGroupDef
						? () => onMoveToGroupDef(task, prevGroupDef)
						: undefined
				}
				onMoveRight={
					canEdit && nextGroupDef
						? () => onMoveToGroupDef(task, nextGroupDef)
						: undefined
				}
				subtasks={
					nested
						? { expanded, onToggle: () => onToggleSubtasks(task.id) }
						: undefined
				}
			/>
		</TaskContextMenu>
	);
});

// ── Component ────────────────────────────────────────────────────────────────

export function ListGroup({
	groupDef,
	tasks,
	statuses,
	taskTypes,
	members,
	reporters,
	customFields,
	epics = EMPTY_EPICS,
	epicsPagination,
	canCreate,
	defaultCollapsed,
	fieldSum,
	swimlaneDefs,
	swimlaneBy,
	onCreateTask,
	onTaskClick,
	manualSort,
	onReorderTask,
	onStatusChange,
	canEdit,
	isStatusGrouping,
	onUpdateTaskField,
	visibleFields,
	taskIdPrefix = "",
	sprint,
	otherActiveSprint,
	onStartSprint,
	onCreateSprint,
	canEditSprint,
	extraCreateFields,
	columnBy,
	prevGroupDef,
	nextGroupDef,
	allGroupDefs,
	onDeleteTask,
	projectId,
	onCollapseChange,
	groupPagination,
	totalCount,
	apiFieldSum,
	nesting,
}: ListGroupProps) {
	const { t } = useTranslation("projects");
	const isMobile = useIsMobile();
	const [collapsed, setCollapsed] = useState(defaultCollapsed ?? false);
	const [draggingId, setDraggingId] = useState<string | null>(null);
	const drag = useDragGap();
	const [dragOverSwimKey, setDragOverSwimKey] = useState<string | null>(null);
	const [isDropTarget, setIsDropTarget] = useState(false);
	const [orderedTasks, setOrderedTasks] = useState<Task[]>(tasks);
	const [startSprintOpen, setStartSprintOpen] = useState(false);
	const [startSprintError, setStartSprintError] = useState<string | null>(null);
	const [editSprintOpen, setEditSprintOpen] = useState(false);

	useEffect(() => {
		setOrderedTasks(tasks);
	}, [tasks]);

	const isDraggable = !!(canEdit || manualSort);
	const bulk = useBulkTaskActions();
	const selectable = !!bulk?.canEdit && !isMobile;

	// A drag or move into another group moves the whole selection when the
	// task is one of several selected (see useApplyToSelection); inline cell
	// edits stay on their own task.
	const applyToSelection = useApplyToSelection();
	const moveDropped = (taskId: string, update: TaskFieldUpdate) => {
		if (applyToSelection(taskId, update)) return;
		onUpdateTaskField?.(taskId, update);
	};
	const statusDropped = (taskId: string, statusId: string) => {
		if (applyToSelection(taskId, { status_id: statusId })) return;
		onStatusChange?.(taskId, statusId);
	};
	/** In a manually sorted view, keeps a row moved here where it was dropped:
	 * before `targetTaskId`, or at the end of the group. */
	const placeDropped = (taskId: string, targetTaskId?: string) => {
		if (!manualSort || taskId === targetTaskId) return;
		const at = orderedTasks.findIndex((tk) => tk.id === targetTaskId);
		const from = orderedTasks.findIndex((tk) => tk.id === taskId);
		let index = orderedTasks.length;
		if (at !== -1) index = from !== -1 && from < at ? at - 1 : at;
		onReorderTask?.(groupDef.key, taskId, index);
	};
	const getViewCtxTasks = () => orderedTasks;

	useDragEnd(() => {
		setDraggingId(null);
		setDragOverSwimKey(null);
		setIsDropTarget(false);
	});

	/** Moves a task into `targetGroupDef` — mirrors the cross-group drop
	 * branch below so the Mod+Left/Right shortcut behaves identically to
	 * dragging a row into an adjacent group. */
	const moveTaskToGroupDef = (task: Task, targetGroupDef: ColumnGroupDef) => {
		if (isStatusGrouping) {
			statusDropped(task.id, targetGroupDef.key);
			return;
		}
		const colUpdate = buildColumnDropUpdate(
			columnBy,
			targetGroupDef.fieldValue,
			customFields,
		);
		if (Object.keys(colUpdate).length > 0) moveDropped(task.id, colUpdate);
	};

	// Stable handles for the memoized rows (see ListRowContent): a row only
	// re-renders when something it shows changes, not on every render of the
	// group — which a task opening or a page of tasks loading triggers.
	const stableTaskClick = useStableCallback((task: Task) => onTaskClick(task));
	const stableUpdateField = useStableCallback(
		(taskId: string, update: TaskFieldUpdate) =>
			onUpdateTaskField?.(taskId, update),
	);
	const stableDelete = useStableCallback((taskId: string) =>
		onDeleteTask?.(taskId),
	);
	const stableMoveToGroupDef = useStableCallback(
		(task: Task, target: ColumnGroupDef) => moveTaskToGroupDef(task, target),
	);
	const stableToggleSubtasks = useStableCallback((taskId: string) =>
		nesting?.onToggle(taskId),
	);
	const stablePrevGroupDef = useStableValue(prevGroupDef);
	const stableNextGroupDef = useStableValue(nextGroupDef);
	const stableAllGroupDefs = useStableValue(allGroupDefs);

	// Builds onCreateTask arguments for either grouping mode
	const handleAdd = (title: string, typeId: string | null) => {
		if (isStatusGrouping) {
			return onCreateTask(groupDef.key as string, title, typeId);
		}
		return onCreateTask(
			defaultCreateStatusId(statuses),
			title,
			typeId,
			extraCreateFields,
		);
	};

	// ── Drag helpers ─────────────────────────────────────────────────────────

	const handleIntraGroupDrop = (
		e: React.DragEvent,
		targetTask: Task,
		targetIndex: number,
	) => {
		e.preventDefault();
		e.stopPropagation();
		const taskId = e.dataTransfer.getData("text/plain");
		const sourceGroupKey = e.dataTransfer.getData(
			"application/x-source-group-key",
		);

		if (sourceGroupKey && sourceGroupKey !== groupDef.key) {
			if (canEdit) {
				if (isStatusGrouping) {
					statusDropped(taskId, groupDef.key as string);
					placeDropped(taskId, targetTask.id);
				} else {
					const colUpdate = buildColumnDropUpdate(
						columnBy,
						groupDef.fieldValue,
						customFields,
					);
					if (Object.keys(colUpdate).length > 0) {
						moveDropped(taskId, colUpdate);
						placeDropped(taskId, targetTask.id);
					}
				}
			}
			setDraggingId(null);
			setIsDropTarget(false);
			return;
		}

		if (!manualSort) {
			setDraggingId(null);
			setIsDropTarget(false);
			return;
		}

		const currentDraggingId = draggingId;
		if (!currentDraggingId || currentDraggingId === targetTask.id) return;
		const sourceIndex = orderedTasks.findIndex(
			(tk) => tk.id === currentDraggingId,
		);
		if (sourceIndex === -1) return;
		// After removing source, indices shift by -1 for elements past it.
		// Adjust so the item lands BEFORE the visual drop target (top-border indicator).
		const adjustedTarget =
			sourceIndex < targetIndex ? targetIndex - 1 : targetIndex;
		const updated = [...orderedTasks];
		const [moved] = updated.splice(sourceIndex, 1);
		updated.splice(adjustedTarget, 0, moved);
		setOrderedTasks(updated);
		onReorderTask?.(groupDef.key, currentDraggingId, adjustedTarget);
		setDraggingId(null);
	};

	/** Runs before the row, band and group drop handlers: animates the landing,
	 * and when a gap is open, drops into it rather than onto whatever is under
	 * the pointer. */
	const handleDropCapture = (e: React.DragEvent) => {
		if (!isDraggable) return;
		landDrop(e);
		const gap = drag.gap && drag.at(drag.gap.zone);
		if (!gap) return;
		e.preventDefault();
		e.stopPropagation();
		drag.clear();
		setDraggingId(null);
		setDragOverSwimKey(null);
		setIsDropTarget(false);

		const taskId = e.dataTransfer.getData("text/plain");
		const sourceGroupKey = e.dataTransfer.getData(
			"application/x-source-group-key",
		);
		const sourceSwimKey = e.dataTransfer.getData(
			"application/x-source-swim-key",
		);
		const swimKey = gap.zone.slice(`${groupDef.key}|`.length);
		const beforeId = gap.beforeId ?? undefined;

		if (
			swimKey &&
			swimKey !== "__all" &&
			sourceSwimKey &&
			sourceSwimKey !== swimKey
		) {
			if (!canEdit) return;
			const swimUpdate = buildColumnDropUpdate(
				swimlaneBy,
				swimlaneDefs.find((s) => s.key === swimKey)?.fieldValue,
				customFields,
			);
			if (Object.keys(swimUpdate).length > 0) {
				moveDropped(taskId, swimUpdate);
				placeDropped(taskId, beforeId);
			}
		} else if (sourceGroupKey && sourceGroupKey !== groupDef.key) {
			if (!canEdit) return;
			if (isStatusGrouping) {
				statusDropped(taskId, groupDef.key as string);
				placeDropped(taskId, beforeId);
			} else {
				const colUpdate = buildColumnDropUpdate(
					columnBy,
					groupDef.fieldValue,
					customFields,
				);
				if (Object.keys(colUpdate).length > 0) {
					moveDropped(taskId, colUpdate);
					placeDropped(taskId, beforeId);
				}
			}
		} else if (manualSort) {
			const from = orderedTasks.findIndex((tk) => tk.id === taskId);
			if (from === -1) return;
			const updated = [...orderedTasks];
			const [moved] = updated.splice(from, 1);
			const found = updated.findIndex((tk) => tk.id === beforeId);
			const index = found === -1 ? updated.length : found;
			updated.splice(index, 0, moved);
			setOrderedTasks(updated);
			onReorderTask?.(groupDef.key, taskId, index);
		}
	};

	/** Opens the gap under the pointer, over a band or the whole group. */
	const openGap = (e: React.DragEvent, zone: string, hasTask: boolean) => {
		if (!isDraggable) return;
		if (!hasTask && !canEdit) return;
		drag.over(e, zone, !!manualSort);
	};

	const renderGap = (zone: string, beforeId: string | null) =>
		drag.gap?.zone === zone && drag.gap.beforeId === beforeId ? (
			<div
				data-drag-gap
				aria-hidden
				className="border-2 border-dashed border-primary/40 bg-primary/5"
				style={{ height: drag.gap.height }}
			/>
		) : null;

	const handleGroupDragOver = (e: React.DragEvent) => {
		if (!isDraggable) return;
		e.preventDefault();
		e.dataTransfer.dropEffect = "move";
		setIsDropTarget(true);
	};

	const handleGroupDrop = (e: React.DragEvent) => {
		e.preventDefault();
		const taskId = e.dataTransfer.getData("text/plain");
		const sourceGroupKey = e.dataTransfer.getData(
			"application/x-source-group-key",
		);
		setIsDropTarget(false);
		setDraggingId(null);
		if (!taskId || !canEdit) return;
		if (sourceGroupKey && sourceGroupKey !== groupDef.key) {
			if (isStatusGrouping) {
				statusDropped(taskId, groupDef.key as string);
				placeDropped(taskId);
			} else {
				const colUpdate = buildColumnDropUpdate(
					columnBy,
					groupDef.fieldValue,
					customFields,
				);
				if (Object.keys(colUpdate).length > 0) {
					moveDropped(taskId, colUpdate);
					placeDropped(taskId);
				}
			}
		}
	};

	const hasSwimlanes = swimlaneBy && swimlaneBy !== "none";

	// ── Column-header row ─────────────────────────────────────────────────────

	const columnHeaders = (
		<div
			{...{ [DRAG_SHIFT_ATTR]: true }}
			className={cn(
				"group/selectable relative flex items-center gap-2 px-4 py-1.5 bg-muted/20 border-b border-border/50 sm:gap-3",
				selectable && "pl-8",
			)}
		>
			{selectable && (
				// In the left padding, lined up with the rows' checkboxes.
				<GroupSelectionCheckbox
					tasks={tasks}
					groupLabel={groupDef.label}
					className="absolute left-3 top-1/2 -translate-y-1/2"
					checkboxClassName="size-3.5"
				/>
			)}
			{/* Same footprint as the rows' expand/collapse slot. */}
			{nesting && (
				<span aria-hidden className="-ml-1.5 -mr-1.5 size-6 shrink-0" />
			)}
			<div className="w-14 shrink-0 sm:w-20 text-xs font-bold uppercase tracking-[0.08em] text-muted-foreground/90">
				{t("board.listGroup.columnHeaders.id")}
			</div>
			<div className="flex-1 text-xs font-bold uppercase tracking-[0.08em] text-muted-foreground/90">
				{t("board.listGroup.columnHeaders.title")}
			</div>
			{visibleFields.map((fk) => {
				const col = getRowColConfig(fk, customFields, t);
				return (
					// Columns have fixed widths and labels vary a lot by language:
					// a long one is cut with an ellipsis (full text in the tooltip)
					// instead of running over the next column's header.
					<div
						key={fk}
						title={col.headerLabel}
						className={cn(
							col.className,
							"truncate text-xs font-bold uppercase tracking-[0.08em] text-muted-foreground/90",
							col.responsive ? "hidden sm:block" : "",
						)}
					>
						{col.headerLabel}
					</div>
				);
			})}
		</div>
	);

	// ── Task row renderer ─────────────────────────────────────────────────────

	const renderTaskRowInner = (
		task: Task,
		index: number,
		groupKey: string,
		swimKey?: string,
	) => (
		// biome-ignore lint/a11y/noStaticElementInteractions: drag-and-drop row slot
		<div
			key={task.id}
			className={cn("relative", DRAG_ITEM_CLASS)}
			{...{ [DRAG_ITEM_ATTR]: task.id }}
			draggable={isDraggable}
			onDragStart={(e) => {
				startDragSession(e, task.id, e.currentTarget);
				e.dataTransfer.effectAllowed = "move";
				e.dataTransfer.setData("text/plain", task.id);
				e.dataTransfer.setData("application/x-paca-task-id", task.id);
				e.dataTransfer.setData("application/x-source-group-key", groupKey);
				if (swimKey) {
					e.dataTransfer.setData("application/x-source-swim-key", swimKey);
				}
				if (selectable) {
					setSelectionDragImage(e, task.id, (count) =>
						t("bulkEdit.dragging", { count }),
					);
				}
				setDraggingId(task.id);
			}}
			onDragEnd={() => {
				setDraggingId(null);
				setIsDropTarget(false);
				drag.clear();
			}}
			onDragOver={(e) => {
				e.preventDefault();
			}}
			onDrop={
				swimKey
					? (e) => {
							e.preventDefault();
							e.stopPropagation();
							const taskId = e.dataTransfer.getData("text/plain");
							const sourceGroupKey = e.dataTransfer.getData(
								"application/x-source-group-key",
							);
							const sourceSwimKey = e.dataTransfer.getData(
								"application/x-source-swim-key",
							);
							setDragOverSwimKey(null);
							// Cross-band drop
							if (
								swimKey !== "__all" &&
								sourceSwimKey &&
								sourceSwimKey !== swimKey
							) {
								setDraggingId(null);
								if (canEdit) {
									const swimUpdate = buildColumnDropUpdate(
										swimlaneBy,
										swimlaneDefs.find((s) => s.key === swimKey)?.fieldValue,
										customFields,
									);
									if (Object.keys(swimUpdate).length > 0) {
										moveDropped(taskId, swimUpdate);
										placeDropped(taskId, task.id);
									}
								}
								return;
							}
							if (sourceGroupKey && sourceGroupKey !== groupDef.key) {
								if (canEdit) {
									if (isStatusGrouping) {
										statusDropped(taskId, groupDef.key as string);
										placeDropped(taskId, task.id);
									} else {
										const colUpdate = buildColumnDropUpdate(
											columnBy,
											groupDef.fieldValue,
											customFields,
										);
										if (Object.keys(colUpdate).length > 0) {
											moveDropped(taskId, colUpdate);
											placeDropped(taskId, task.id);
										}
									}
								}
								setDraggingId(null);
								setIsDropTarget(false);
								return;
							}
							if (!manualSort) {
								setDraggingId(null);
								setIsDropTarget(false);
								return;
							}
							const currentDraggingId = draggingId;
							if (!currentDraggingId || currentDraggingId === task.id) return;
							const sourceOrderedIndex = orderedTasks.findIndex(
								(tk) => tk.id === currentDraggingId,
							);
							const targetOrderedIndex = orderedTasks.findIndex(
								(tk) => tk.id === task.id,
							);
							if (sourceOrderedIndex === -1 || targetOrderedIndex === -1)
								return;
							const adjustedTarget =
								sourceOrderedIndex < targetOrderedIndex
									? targetOrderedIndex - 1
									: targetOrderedIndex;
							const updated = [...orderedTasks];
							const [moved] = updated.splice(sourceOrderedIndex, 1);
							updated.splice(adjustedTarget, 0, moved);
							setOrderedTasks(updated);
							onReorderTask?.(groupDef.key, currentDraggingId, adjustedTarget);
							setDraggingId(null);
						}
					: (e) => handleIntraGroupDrop(e, task, index)
			}
		>
			<ListRowContent
				task={task}
				taskIdPrefix={taskIdPrefix}
				statuses={statuses}
				taskTypes={taskTypes}
				epics={epics}
				epicsPagination={epicsPagination}
				customFields={customFields}
				visibleFields={visibleFields}
				canEdit={!!canEdit}
				isDragging={draggingId === task.id}
				draggable={isDraggable}
				projectId={projectId}
				columnDefs={stableAllGroupDefs}
				prevGroupDef={stablePrevGroupDef}
				nextGroupDef={stableNextGroupDef}
				nested={!!nesting}
				expanded={!!nesting?.isExpanded(task.id)}
				onOpen={stableTaskClick}
				onUpdateTaskField={onUpdateTaskField ? stableUpdateField : undefined}
				onDelete={onDeleteTask ? stableDelete : undefined}
				onMoveToGroupDef={stableMoveToGroupDef}
				onToggleSubtasks={stableToggleSubtasks}
			/>
		</div>
	);

	const epicTypeId = findEpicType(taskTypes)?.id;
	const renderTaskRow = (
		listed: Task,
		index: number,
		groupKey: string,
		swimKey?: string,
	) => {
		// An Epic's children are also listed flat here, so the Table doesn't
		// nest them (only the Timeline does).
		const task =
			epicTypeId && listed.task_type_id === epicTypeId
				? withoutSubtaskCounts(listed)
				: listed;
		return (
			<Fragment key={task.id}>
				{renderGap(`${groupKey}|${swimKey ?? ""}`, task.id)}
				{renderTaskRowInner(task, index, groupKey, swimKey)}
				{nesting?.isExpanded(task.id) && (task.subtask_count ?? 0) > 0 && (
					<div {...{ [DRAG_SHIFT_ATTR]: true }} className={DRAG_FOLLOWER_CLASS}>
						<SubtaskRows
							projectId={projectId}
							parent={task}
							depth={1}
							filters={nesting.filters}
							filtersActive={nesting.filtersActive}
							rowProps={{
								taskIdPrefix,
								statuses,
								taskTypes,
								epics,
								epicsPagination,
								customFields,
								visibleFields,
								canEdit,
								onUpdateTaskField,
								onDelete: canEdit ? onDeleteTask : undefined,
							}}
							statuses={statuses}
							creatableTypes={taskTypes}
							canCreate={canCreate}
							isExpanded={nesting.isExpanded}
							onToggle={nesting.onToggle}
							onTaskClick={onTaskClick}
						/>
					</div>
				)}
			</Fragment>
		);
	};

	const showAddTask =
		canCreate &&
		groupDef.key !== "__none" &&
		(isStatusGrouping || !!extraCreateFields);

	const renderViewMore = (page: CellPagination | undefined) =>
		page?.hasMore ? (
			<button
				type="button"
				onClick={page.onLoadMore}
				disabled={page.isLoadingMore}
				className="flex w-full items-center justify-center border-t border-border/50 py-2 text-xs font-medium text-muted-foreground/90 hover:text-primary hover:bg-primary/5 transition-all duration-150 disabled:opacity-50"
			>
				{page.isLoadingMore
					? t("board.listGroup.loading")
					: t("board.listGroup.viewMore")}
			</button>
		) : null;

	// ── Render ────────────────────────────────────────────────────────────────

	return (
		// biome-ignore lint/a11y/noStaticElementInteractions: drag-and-drop group
		<div
			className={cn(
				"border-b border-border/50 last:border-0 transition-all duration-150",
				isDropTarget && "bg-primary/5 ring-inset ring-2 ring-primary/20",
			)}
			onDragOver={(e) => {
				handleGroupDragOver(e);
				// Bands place their own gap.
				if (!hasSwimlanes && !collapsed) {
					openGap(
						e,
						`${groupDef.key}|`,
						orderedTasks.some((tk) => tk.id === draggingId),
					);
				}
			}}
			onDragLeave={(e) => {
				if (e.currentTarget.contains(e.relatedTarget as Node)) return;
				setIsDropTarget(false);
				drag.clear();
			}}
			onDropCapture={handleDropCapture}
			{...(hasSwimlanes ? {} : { [DRAG_ZONE_ATTR]: `${groupDef.key}|` })}
			onDrop={handleGroupDrop}
		>
			{/* Group header */}
			{/* biome-ignore lint/a11y/useSemanticElements: div contains child buttons and cannot be converted to button element */}
			<div
				onClick={() => {
					const next = !collapsed;
					setCollapsed(next);
					onCollapseChange?.(next);
				}}
				onKeyDown={(e) => {
					if (e.key === "Enter" || e.key === " ") {
						const next = !collapsed;
						setCollapsed(next);
						onCollapseChange?.(next);
					}
				}}
				role="button"
				tabIndex={0}
				{...{ [DRAG_SHIFT_ATTR]: true }}
				className="flex w-full items-center gap-2.5 px-4 py-3 hover:bg-muted/30 transition-colors duration-150 cursor-pointer"
			>
				{collapsed ? (
					<ChevronRight className="size-3.5 text-muted-foreground/90 shrink-0" />
				) : (
					<ChevronDown className="size-3.5 text-muted-foreground/90 shrink-0" />
				)}
				{groupDef.color && (
					<span
						className="size-1.75 rounded-full shrink-0"
						style={{
							background: groupDef.color,
							boxShadow: `0 0 6px ${groupDef.color}40`,
						}}
					/>
				)}
				<div className="flex min-w-0 flex-1 items-center gap-1">
					<span className="text-xs font-bold uppercase tracking-[0.08em] text-foreground/80 text-left truncate">
						{groupDef.label}
					</span>
					{/* Sprint: "Edit sprint" button, next to the name it renames */}
					{sprint && canEditSprint && (
						<button
							type="button"
							aria-label={t("layout.sprintDetail.editSprint")}
							title={t("layout.sprintDetail.editSprint")}
							onClick={(e) => {
								e.stopPropagation();
								setEditSprintOpen(true);
							}}
							// Enter and Space belong to this button, not to the header's
							// collapse toggle around it.
							onKeyDown={(e) => e.stopPropagation()}
							className="flex size-6 shrink-0 items-center justify-center rounded-md text-muted-foreground/70 hover:bg-muted hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring transition-colors duration-150"
						>
							<Pencil className="size-3" />
						</button>
					)}
				</div>
				{sprint && (
					<SprintStatusBadge status={sprint.status} className="shrink-0" />
				)}

				{/* Sprint: "Start sprint" button */}
				{sprint && sprint.status === "planned" && onStartSprint && (
					<button
						type="button"
						onClick={(e) => {
							e.stopPropagation();
							setStartSprintError(null);
							setStartSprintOpen(true);
						}}
						className="flex items-center gap-1.5 rounded-md bg-success px-2.5 py-1 text-xs font-semibold text-white shadow-sm hover:bg-success active:scale-95 transition-all duration-150 shrink-0"
					>
						<Play className="size-3 fill-white" />
						{t("board.listGroup.startSprint")}
					</button>
				)}

				{/* Backlog: "New sprint" button */}
				{groupDef.key === "__backlog" && onCreateSprint && (
					<button
						type="button"
						onClick={(e) => {
							e.stopPropagation();
							onCreateSprint();
						}}
						className="flex items-center gap-1.5 rounded-md border border-dashed border-primary/40 bg-primary/5 px-2.5 py-1 text-xs font-semibold text-primary hover:bg-primary/10 hover:border-primary/60 active:scale-95 transition-all duration-150 shrink-0"
					>
						<Plus className="size-3" />
						{t("board.listGroup.newSprint")}
					</button>
				)}

				{/* Task count / field sum badge */}
				<span className="rounded-full bg-muted/60 px-2 py-0.5 text-xs font-bold text-muted-foreground tabular-nums">
					{fieldSum && fieldSum !== "count"
						? `${apiFieldSum ?? 0}`
						: (totalCount ?? tasks.length)}
				</span>
			</div>

			{/* Start Sprint modal */}
			{sprint && onStartSprint && (
				<StartSprintModal
					sprint={sprint}
					open={startSprintOpen}
					onOpenChange={setStartSprintOpen}
					onSubmit={async (sid, payload) => {
						try {
							await onStartSprint(sid, payload);
						} catch (err) {
							setStartSprintError(t("layout.startSprintModal.error"));
							throw err;
						}
					}}
					otherActiveSprint={otherActiveSprint}
					errorMessage={startSprintError}
				/>
			)}

			{/* Edit Sprint dialog */}
			{sprint && canEditSprint && (
				<EditSprintDialog
					projectId={projectId}
					sprint={sprint}
					open={editSprintOpen}
					onOpenChange={setEditSprintOpen}
				/>
			)}

			{!collapsed &&
				(hasSwimlanes ? (
					<>
						{/* Swimlane bands */}
						{swimlaneDefs.map((swimDef) => {
							const viewCtxForSwim = {
								statuses,
								taskTypes,
								members,
								reporters,
								customFields,
							};
							const laneTasks =
								swimDef.key === "__all"
									? getViewCtxTasks()
									: getViewCtxTasks().filter(
											(tk) =>
												getTaskSwimlaneKey(tk, swimlaneBy, viewCtxForSwim) ===
												swimDef.key,
										);

							const lanePage = groupPagination?.lanes?.[swimDef.key];

							const handleSwimBandDragOver = (e: React.DragEvent) => {
								if (!isDraggable || swimDef.key === "__all") return;
								e.preventDefault();
								e.dataTransfer.dropEffect = "move";
								setDragOverSwimKey(swimDef.key);
							};

							const handleSwimBandDrop = (e: React.DragEvent) => {
								e.preventDefault();
								const taskId = e.dataTransfer.getData("text/plain");
								const sourceSwimKey = e.dataTransfer.getData(
									"application/x-source-swim-key",
								);
								setDragOverSwimKey(null);
								setDraggingId(null);
								if (!taskId || !canEdit || swimDef.key === "__all") return;
								if (sourceSwimKey && sourceSwimKey !== swimDef.key) {
									const swimUpdate = buildColumnDropUpdate(
										swimlaneBy,
										swimDef.fieldValue,
										customFields,
									);
									if (Object.keys(swimUpdate).length > 0)
										moveDropped(taskId, swimUpdate);
								}
							};

							return (
								// biome-ignore lint/a11y/noStaticElementInteractions: drag-and-drop swimlane band
								<div
									key={swimDef.key}
									className={cn(
										"border-t border-border/50",
										dragOverSwimKey === swimDef.key &&
											isDraggable &&
											"bg-primary/5 ring-inset ring-1 ring-primary/20",
									)}
									onDragOver={(e) => {
										handleSwimBandDragOver(e);
										openGap(
											e,
											`${groupDef.key}|${swimDef.key}`,
											laneTasks.some((tk) => tk.id === draggingId),
										);
									}}
									onDragLeave={(e) => {
										if (!e.currentTarget.contains(e.relatedTarget as Node)) {
											setDragOverSwimKey(null);
										}
									}}
									onDrop={handleSwimBandDrop}
									{...{ [DRAG_ZONE_ATTR]: `${groupDef.key}|${swimDef.key}` }}
								>
									{swimDef.key !== "__all" && (
										<div
											{...{ [DRAG_SHIFT_ATTR]: true }}
											className="flex items-center gap-2 px-8 py-1.5 bg-muted/10"
										>
											<span className="text-xs font-bold uppercase tracking-widest text-muted-foreground/90">
												{swimDef.label}
											</span>
										</div>
									)}
									{/* Column headers shown once for the first band */}
									{swimDef.key === (swimlaneDefs[0]?.key ?? "__all") &&
										columnHeaders}
									{laneTasks.length === 0 && !lanePage?.hasMore ? (
										<div className="flex flex-col items-center py-5 text-muted-foreground/90">
											<p className="text-sm font-medium">
												{t("board.listGroup.noTasks")}
											</p>
										</div>
									) : (
										laneTasks.map((task, index) =>
											renderTaskRow(task, index, groupDef.key, swimDef.key),
										)
									)}
									{renderGap(`${groupDef.key}|${swimDef.key}`, null)}
									{lanePage?.hasMore && (
										<div {...{ [DRAG_SHIFT_ATTR]: true }}>
											{renderViewMore(lanePage)}
										</div>
									)}
								</div>
							);
						})}

						<div {...{ [DRAG_SHIFT_ATTR]: true }}>
							{/* Add task button after all swimlane bands */}
							{showAddTask && (
								<AddTaskRow
									variant="list"
									taskTypes={taskTypes}
									onAdd={handleAdd}
								/>
							)}
						</div>
					</>
				) : (
					<>
						{columnHeaders}
						{orderedTasks.length === 0 && !groupPagination?.hasMore ? (
							<div className="flex flex-col items-center py-8 text-muted-foreground/90">
								<p className="text-sm font-medium">
									{t("board.listGroup.noTasks")}
								</p>
							</div>
						) : (
							orderedTasks.map((task, index) =>
								renderTaskRow(task, index, groupDef.key),
							)
						)}
						{renderGap(`${groupDef.key}|`, null)}
						<div {...{ [DRAG_SHIFT_ATTR]: true }}>
							{renderViewMore(groupPagination)}

							{showAddTask && (
								<AddTaskRow
									variant="list"
									taskTypes={taskTypes}
									onAdd={handleAdd}
								/>
							)}
						</div>
					</>
				))}
		</div>
	);
}
