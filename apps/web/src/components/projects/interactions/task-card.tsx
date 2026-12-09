import {
	Check,
	ChevronLeft,
	ChevronRight,
	GripVertical,
	Layers,
	Link,
	ListChecks,
	Search,
	User,
} from "lucide-react";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { getTaskTypeIconComponent } from "@/components/projects/task-types/task-type-icons";
import { EntityAvatar } from "@/components/shared/entity-avatar";
import {
	DropdownMenu,
	DropdownMenuContent,
	DropdownMenuItem,
	DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import {
	Popover,
	PopoverContent,
	PopoverTrigger,
} from "@/components/ui/popover";
import { Spinner } from "@/components/ui/spinner";
import { useJevEnabled } from "@/hooks/use-jev-enabled";
import { useIsMobile } from "@/hooks/use-mobile";
import {
	customFieldBadgeStyle,
	getCustomFieldOptionColor,
} from "@/lib/custom-field-colors";
import { formatDate } from "@/lib/format-date";
import type { Task } from "@/lib/interaction-api";
import { useMemberDirectory } from "@/lib/member-directory";
import {
	type CustomFieldDefinition,
	findEpicType,
	type TaskStatus,
	type TaskType,
} from "@/lib/project-api";
import { memberAvatar } from "@/lib/provider-logos";
import { useHoveredTaskStore } from "@/lib/shortcuts/hovered-task-store";
import { cn } from "@/lib/utils";
import { AssigneePicker } from "./assignee-picker";
import { useBulkTaskActions } from "./bulk-task-actions";
import {
	getPriority,
	IMPORTANCE_BUCKET_VALUES,
	PRIORITY_LEVELS,
} from "./priority";
import { TaskSelectionCheckbox } from "./selection-checkbox";
import { TaskAgentIndicator } from "./task-agent-indicator";
import {
	preventShiftTextSelection,
	SELECTABLE_TASK_ATTR,
	selectOnClick,
	setSelectionDragImage,
	useIsTaskSelected,
} from "./task-selection";
import { useEpicSearch } from "./use-epic-search";
import {
	createEpicScrollHandler,
	DEFAULT_VISIBLE_FIELDS,
	type EpicsPagination,
	isAutoAssignPending,
	type TaskFieldUpdate,
} from "./view-utils";

type UpdatePayload = TaskFieldUpdate;

interface TaskCardProps {
	task: Task;
	taskIdPrefix?: string;
	statuses: TaskStatus[];
	taskTypes: TaskType[];
	epics?: Task[];
	/** Load-more state for the epic picker Popover — omitted when the caller
	 * doesn't paginate epics (e.g. fewer than one page's worth). */
	epicsPagination?: EpicsPagination;
	visibleFields?: string[];
	customFields?: CustomFieldDefinition[];
	onClick?: () => void;
	onDragStart?: (e: React.DragEvent) => void;
	onDragEnd?: (e: React.DragEvent) => void;
	isDragging?: boolean;
	canEdit?: boolean;
	/** Native HTML5 drag-and-drop toggle. Defaults to `canEdit`; pass `false` to
	 *  disable it independently (e.g. inside a React Flow node, which drags via
	 *  its own pointer-based system and would conflict with native HTML5 DnD). */
	draggable?: boolean;
	onUpdate?: (taskId: string, payload: UpdatePayload) => void;
	/** Keyboard-shortcut hooks (Mod+Backspace / Mod+Left / Mod+Right) — fire
	 * only while this card is hovered. `onMoveLeft`/`onMoveRight` are omitted
	 * by the caller when there's no adjacent column (e.g. Gantt view). */
	onDelete?: (taskId: string) => void;
	onMoveLeft?: () => void;
	onMoveRight?: () => void;
}

export function TaskCard({
	task,
	taskIdPrefix = "",
	statuses,
	taskTypes,
	epics = [],
	epicsPagination,
	visibleFields = DEFAULT_VISIBLE_FIELDS,
	customFields = [],
	onClick,
	onDragStart,
	onDragEnd,
	isDragging,
	canEdit,
	draggable = canEdit,
	onUpdate,
	onDelete,
	onMoveLeft,
	onMoveRight,
}: TaskCardProps) {
	const { t } = useTranslation("projects");
	const isMobile = useIsMobile();
	const jevEnabled = useJevEnabled(task.project_id);
	const getMember = useMemberDirectory(task.project_id);
	const isAutoAssign = isAutoAssignPending(task);
	const [isHovered, setIsHovered] = useState(false);
	const [typePopoverOpen, setTypePopoverOpen] = useState(false);
	// Cards inside a view with bulk actions can be selected (not on touch
	// screens, which have no modifier keys or hover).
	const bulk = useBulkTaskActions();
	const selectable = !!bulk?.canEdit && !isMobile;
	const isSelected = useIsTaskSelected(task.id);
	const [epicOpen, setEpicOpen] = useState(false);
	const epicTypeId = findEpicType(taskTypes)?.id;
	const {
		search: epicSearch,
		setSearch: setEpicSearch,
		isSearching: isEpicSearching,
		results: epicSearchResults,
		isLoading: epicSearchLoading,
		pagination: epicSearchPagination,
	} = useEpicSearch(task.project_id, epicTypeId, epicOpen);
	const taskType = taskTypes.find((t) => t.id === task.task_type_id);
	const status = statuses.find((s) => s.id === task.status_id);

	// Keyboard shortcuts act on whichever task is hovered — see
	// hovered-task-store.ts and lib/shortcuts/provider.tsx.
	useEffect(() => {
		if (!isHovered) return;
		useHoveredTaskStore.getState().setActive({
			taskId: task.id,
			canEdit: !!canEdit,
			open: () => onClick?.(),
			openEpic: () => setEpicOpen(true),
			moveLeft: onMoveLeft,
			moveRight: onMoveRight,
			delete: () => onDelete?.(task.id),
		});
		return () => useHoveredTaskStore.getState().clearActive(task.id);
	}, [isHovered, canEdit, task.id, onClick, onMoveLeft, onMoveRight, onDelete]);

	/** Renders the chip/indicator for a single field key. */
	const renderField = (fieldKey: string) => {
		switch (fieldKey) {
			case "assignee":
				return (
					<AssigneePicker
						key="assignee"
						projectId={task.project_id}
						assigneeIds={task.assignee_ids ?? []}
						isAutoAssign={isAutoAssign}
						autoEnabled={jevEnabled}
						canEdit={!!canEdit}
						onChange={(patch) => onUpdate?.(task.id, patch)}
					/>
				);

			case "type":
				return canEdit && taskTypes.length > 0 ? (
					<Popover
						key="type"
						open={typePopoverOpen}
						onOpenChange={setTypePopoverOpen}
					>
						<PopoverTrigger
							type="button"
							onClick={(e) => e.stopPropagation()}
							className="nodrag flex items-center justify-center rounded-md p-0.5 transition-all duration-150 hover:bg-muted/60"
						>
							{taskType ? (
								(() => {
									const Icon = getTaskTypeIconComponent(taskType.icon);
									return Icon ? (
										<Icon
											className="size-3.5"
											style={
												taskType.color ? { color: taskType.color } : undefined
											}
										/>
									) : (
										<span
											className="text-xs font-bold"
											style={
												taskType.color ? { color: taskType.color } : undefined
											}
										>
											{taskType.name.slice(0, 2)}
										</span>
									);
								})()
							) : (
								<span className="text-xs text-muted-foreground/90">--</span>
							)}
						</PopoverTrigger>
						<PopoverContent
							className="w-44 p-1 rounded-xl border border-border/60 shadow-lg"
							align="start"
						>
							{taskTypes.map((tt) => {
								const TtIcon = getTaskTypeIconComponent(tt.icon);
								return (
									<button
										key={tt.id}
										type="button"
										className="flex w-full items-center gap-2 rounded-lg px-3 py-2 text-sm hover:bg-muted/60 transition-colors duration-100"
										onClick={(e) => {
											e.stopPropagation();
											onUpdate?.(task.id, { task_type_id: tt.id });
											setTypePopoverOpen(false);
										}}
									>
										{TtIcon && (
											<TtIcon
												className="size-3.5 text-muted-foreground shrink-0"
												style={tt.color ? { color: tt.color } : undefined}
											/>
										)}
										<span className="flex-1 text-left">{tt.name}</span>
										{tt.id === taskType?.id && (
											<Check className="size-3.5 text-primary" />
										)}
									</button>
								);
							})}
						</PopoverContent>
					</Popover>
				) : taskType ? (
					(() => {
						const Icon = getTaskTypeIconComponent(taskType.icon);
						return Icon ? (
							<Icon
								key="type"
								className="size-3.5 shrink-0"
								style={taskType.color ? { color: taskType.color } : undefined}
							/>
						) : (
							<span
								key="type"
								className="inline-flex items-center rounded-md px-1.5 py-0.5 text-xs font-bold leading-tight border shrink-0"
								style={{
									borderColor: taskType.color
										? `${taskType.color}44`
										: "var(--border)",
									backgroundColor: taskType.color
										? `${taskType.color}15`
										: "var(--muted)",
									color: taskType.color ?? "inherit",
								}}
							>
								{taskType.name}
							</span>
						);
					})()
				) : null;

			case "status":
				return canEdit && statuses.length > 0 ? (
					<DropdownMenu key="status">
						<DropdownMenuTrigger
							onClick={(e) => e.stopPropagation()}
							className="nodrag inline-flex items-center gap-1 rounded-full border border-border/60 bg-muted/40 px-1.5 py-0.5 text-xs font-semibold text-muted-foreground hover:opacity-80 transition-opacity cursor-pointer"
						>
							{status ? (
								<>
									<span
										className="size-1.5 rounded-full shrink-0"
										style={{ background: status.color ?? undefined }}
									/>
									{status.name}
								</>
							) : (
								<span className="text-xs text-muted-foreground/90">—</span>
							)}
						</DropdownMenuTrigger>
						<DropdownMenuContent align="start">
							{statuses.map((s) => (
								<DropdownMenuItem
									key={s.id}
									onClick={(e) => {
										e.stopPropagation();
										onUpdate?.(task.id, { status_id: s.id });
									}}
								>
									<span
										className="size-2 rounded-full shrink-0 mr-2"
										style={{ background: s.color ?? undefined }}
									/>
									{s.name}
									{s.id === task.status_id && (
										<Check className="size-3.5 text-primary ml-auto" />
									)}
								</DropdownMenuItem>
							))}
						</DropdownMenuContent>
					</DropdownMenu>
				) : status ? (
					<span
						key="status"
						className="inline-flex items-center gap-1 rounded-full border border-border/60 bg-muted/40 px-1.5 py-0.5 text-xs font-semibold text-muted-foreground"
					>
						<span
							className="size-1.5 rounded-full shrink-0"
							style={{ background: status.color ?? undefined }}
						/>
						{status.name}
					</span>
				) : null;

			case "story_points": {
				if (task.story_points == null) return null;
				return (
					<span
						key="story_points"
						title={t("board.taskCard.storyPointsTitle")}
						className="inline-flex items-center rounded-md bg-primary/10 px-1.5 py-0.5 text-xs font-bold text-primary/80 shrink-0 tabular-nums"
					>
						{task.story_points}
					</span>
				);
			}

			case "importance": {
				if (!task.importance && !canEdit) return null;
				const p = getPriority(task.importance);
				return canEdit ? (
					<DropdownMenu key="importance">
						<DropdownMenuTrigger
							onClick={(e) => e.stopPropagation()}
							className="nodrag inline-flex items-center gap-1 text-xs font-medium shrink-0 hover:opacity-80 transition-opacity cursor-pointer"
							style={task.importance > 0 ? { color: p.color } : undefined}
						>
							{task.importance > 0 ? (
								<>
									<span
										className="size-1.5 rounded-full shrink-0"
										style={{ background: p.color }}
									/>
									{t(p.labelKey)}
								</>
							) : (
								<span className="text-xs text-muted-foreground/90">
									{t("board.taskCard.priorityLabel")}
								</span>
							)}
						</DropdownMenuTrigger>
						<DropdownMenuContent align="start">
							{PRIORITY_LEVELS.map((level) => (
								<DropdownMenuItem
									key={level.value}
									onClick={(e) => {
										e.stopPropagation();
										onUpdate?.(task.id, {
											importance: IMPORTANCE_BUCKET_VALUES[level.value] ?? 0,
										});
									}}
								>
									<span
										className="size-2 rounded-full shrink-0 mr-2"
										style={{ background: level.color }}
									/>
									<span style={{ color: level.color }}>
										{t(level.labelKey)}
									</span>
									{getPriority(task.importance).labelKey === level.labelKey &&
										task.importance > 0 === level.value > 0 && (
											<Check className="size-3.5 text-primary ml-auto" />
										)}
								</DropdownMenuItem>
							))}
						</DropdownMenuContent>
					</DropdownMenu>
				) : task.importance > 0 ? (
					<span
						key="importance"
						className="inline-flex items-center gap-1 text-xs font-medium shrink-0"
						style={{ color: p.color }}
					>
						<span
							className="size-1.5 rounded-full shrink-0"
							style={{ background: p.color }}
						/>
						{t(p.labelKey)}
					</span>
				) : null;
			}

			case "reporter": {
				const reporter = task.reporter_id
					? getMember(task.reporter_id)
					: undefined;
				return (
					<span
						key="reporter"
						title={
							reporter
								? reporter.full_name || reporter.username
								: t("board.taskCard.reporterTitle")
						}
					>
						<EntityAvatar
							{...(reporter ? memberAvatar(reporter) : { name: "" })}
							fallback={<User className="size-3" />}
							size="sm"
						/>
					</span>
				);
			}

			case "start_date":
				return task.start_date ? (
					<span
						key="start_date"
						className="text-xs text-muted-foreground shrink-0"
					>
						{formatDate(
							task.start_date,
							{ month: "short", day: "numeric" },
							{ dateOnly: true },
						)}
					</span>
				) : null;

			case "due_date":
				return task.due_date ? (
					<span
						key="due_date"
						className="text-xs text-muted-foreground shrink-0"
					>
						{formatDate(
							task.due_date,
							{ month: "short", day: "numeric" },
							{ dateOnly: true },
						)}
					</span>
				) : null;

			case "created":
				return (
					<span
						key="created"
						className="text-xs text-muted-foreground/90 shrink-0"
					>
						{formatDate(task.created_at, { month: "short", day: "numeric" })}
					</span>
				);

			case "tags":
				return task.tags && task.tags.length > 0 ? (
					<span key="tags" className="inline-flex gap-0.5 flex-wrap">
						{task.tags.map((tag) => (
							<span
								key={tag}
								className="inline-flex items-center rounded-full bg-primary/10 px-1.5 py-0.5 text-xs font-medium text-primary/80"
							>
								{tag}
							</span>
						))}
					</span>
				) : null;

			case "epic": {
				const epic = task.parent_task_id
					? epics.find((e) => e.id === task.parent_task_id)
					: undefined;
				const displayedEpics = isEpicSearching ? epicSearchResults : epics;
				const activeEpicsPagination = isEpicSearching
					? epicSearchPagination
					: epicsPagination;
				return canEdit ? (
					<Popover key="epic" open={epicOpen} onOpenChange={setEpicOpen}>
						<PopoverTrigger
							type="button"
							onClick={(e) => e.stopPropagation()}
							className="nodrag inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-xs font-medium border border-violet-500/30 bg-violet-500/10 text-violet-600 dark:text-violet-400 hover:opacity-80 transition-opacity shrink-0"
						>
							<Layers className="size-2.5 shrink-0 opacity-70" />
							{epic ? (
								<span className="max-w-20 truncate">{epic.title}</span>
							) : (
								<span className="text-muted-foreground/90">
									{t("board.taskCard.epicLabel")}
								</span>
							)}
						</PopoverTrigger>
						<PopoverContent
							className="w-64 p-1.5 rounded-xl border border-border/60 shadow-lg"
							align="start"
						>
							<div className="relative mb-1">
								<Search className="pointer-events-none absolute left-2.5 top-1/2 size-3.5 -translate-y-1/2 text-muted-foreground/90" />
								<input
									type="text"
									value={epicSearch}
									onClick={(e) => e.stopPropagation()}
									onChange={(e) => setEpicSearch(e.target.value)}
									placeholder={t("epicPicker.searchPlaceholder")}
									className="w-full rounded-lg border border-border/50 bg-muted/25 py-1.5 pr-2 pl-8 text-sm placeholder:text-muted-foreground/90 transition-all duration-150 focus:border-primary/40 focus:outline-none focus:ring-2 focus:ring-primary/20"
								/>
							</div>
							<div
								className="max-h-64 overflow-y-auto"
								onScroll={createEpicScrollHandler(activeEpicsPagination)}
							>
								<button
									type="button"
									className="flex w-full items-center gap-2 rounded-lg px-3 py-2 text-sm text-muted-foreground hover:bg-muted/60 transition-colors duration-100"
									onClick={(e) => {
										e.stopPropagation();
										onUpdate?.(task.id, { parent_task_id: null });
									}}
								>
									<span className="flex-1 text-left">
										{t("board.taskCard.noEpic")}
									</span>
									{!task.parent_task_id && (
										<Check className="size-3.5 text-primary" />
									)}
								</button>
								{isEpicSearching && epicSearchLoading ? (
									<div className="flex items-center justify-center py-4">
										<Spinner
											aria-hidden="true"
											className="text-muted-foreground/90"
										/>
									</div>
								) : (
									<>
										{displayedEpics.map((e) => (
											<button
												key={e.id}
												type="button"
												className="flex w-full items-center gap-2 rounded-lg px-3 py-2 text-sm hover:bg-muted/60 transition-colors duration-100"
												onClick={(ev) => {
													ev.stopPropagation();
													onUpdate?.(task.id, { parent_task_id: e.id });
												}}
											>
												<Layers className="size-3.5 shrink-0 text-violet-500 opacity-70" />
												<span className="flex-1 text-left truncate">
													{e.title}
												</span>
												{e.id === task.parent_task_id && (
													<Check className="size-3.5 text-primary" />
												)}
											</button>
										))}
										{displayedEpics.length === 0 && (
											<p className="px-3 py-4 text-center text-xs text-muted-foreground/90">
												{isEpicSearching
													? t("epicPicker.noEpicsFound")
													: t("epicPicker.noEpicsYet")}
											</p>
										)}
									</>
								)}
								{activeEpicsPagination?.isLoadingMore && (
									<div className="flex items-center justify-center gap-1.5 py-2 text-xs text-muted-foreground/90">
										<Spinner aria-hidden="true" className="size-3" />
										{t("epicPicker.loadingMore")}
									</div>
								)}
							</div>
						</PopoverContent>
					</Popover>
				) : epic ? (
					<span
						key="epic"
						className="inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-xs font-medium border border-violet-500/30 bg-violet-500/10 text-violet-600 dark:text-violet-400 shrink-0"
					>
						<Layers className="size-2.5 shrink-0 opacity-70" />
						<span className="max-w-20 truncate">{epic.title}</span>
					</span>
				) : null;
			}

			default: {
				// Custom field
				const cf = customFields.find((f) => f.field_key === fieldKey);
				if (!cf) return null;
				const val = task.custom_fields[cf.field_key];
				if (val === null || val === undefined || val === "")
					return (
						<span key={fieldKey} className="text-xs text-muted-foreground/90">
							—
						</span>
					);

				switch (cf.field_type) {
					case "boolean":
						return val ? (
							<Check key={fieldKey} className="size-3 text-primary shrink-0" />
						) : (
							<span key={fieldKey} className="text-xs text-muted-foreground/90">
								✗
							</span>
						);
					case "number":
						return (
							<span
								key={fieldKey}
								className="text-xs font-medium text-foreground/70 shrink-0"
							>
								{String(val)}
							</span>
						);
					case "date":
						return (
							<span
								key={fieldKey}
								className="text-xs text-muted-foreground shrink-0"
							>
								{formatDate(
									String(val),
									{ month: "short", day: "numeric" },
									{ dateOnly: true },
								)}
							</span>
						);
					case "select": {
						const color = getCustomFieldOptionColor(cf.options, String(val));
						return (
							<span
								key={fieldKey}
								className={cn(
									"inline-flex items-center rounded-full px-1.5 py-0.5 text-xs font-medium shrink-0",
									!color && "bg-primary/10 text-primary/80",
								)}
								style={customFieldBadgeStyle(color)}
							>
								{String(val)}
							</span>
						);
					}
					case "multi_select": {
						const arr = Array.isArray(val) ? (val as string[]) : [String(val)];
						return (
							<span key={fieldKey} className="inline-flex gap-0.5 flex-wrap">
								{arr.map((v) => {
									const color = getCustomFieldOptionColor(cf.options, v);
									return (
										<span
											key={v}
											className={cn(
												"inline-flex items-center rounded-full px-1.5 py-0.5 text-xs font-medium",
												!color && "bg-primary/10 text-primary/80",
											)}
											style={customFieldBadgeStyle(color)}
										>
											{v}
										</span>
									);
								})}
							</span>
						);
					}
					case "url":
						return (
							<Link
								key={fieldKey}
								className="size-3 text-primary/60 shrink-0"
							/>
						);
					default:
						return (
							<span
								key={fieldKey}
								className="text-xs text-foreground/60 truncate max-w-24"
							>
								{String(val)}
							</span>
						);
				}
			}
		}
	};

	// Collect rendered fields (filter nulls)
	const fieldChips = visibleFields.map(renderField).filter(Boolean);

	return (
		// biome-ignore lint/a11y/noStaticElementInteractions: draggable kanban card; converting to button breaks drag-and-drop
		// biome-ignore lint/a11y/useKeyWithClickEvents: drag-and-drop card; keyboard nav handled by parent
		<div
			data-task-id={task.id}
			{...(selectable ? { [SELECTABLE_TASK_ATTR]: task.id } : {})}
			data-selected={isSelected || undefined}
			draggable={draggable}
			onDragStart={(e) => {
				onDragStart?.(e);
				if (selectable) {
					setSelectionDragImage(e, task.id, (count) =>
						t("bulkEdit.dragging", { count }),
					);
				}
			}}
			onDragEnd={onDragEnd}
			onClick={(e) => {
				if (selectable && selectOnClick(e, task)) return;
				onClick?.();
			}}
			onMouseDown={selectable ? preventShiftTextSelection : undefined}
			onMouseEnter={() => setIsHovered(true)}
			onMouseLeave={() => setIsHovered(false)}
			className={cn(
				"group relative rounded-xl border border-border/50 bg-card p-3 shadow-xs cursor-pointer transition-all duration-150 select-none",
				"hover:border-border/50 hover:shadow-sm",
				isDragging && "opacity-50 ring-2 ring-primary/30 shadow-lg rotate-1",
				draggable && "cursor-grab active:cursor-grabbing",
				isSelected &&
					"border-primary/50 bg-primary/[0.04] ring-1 ring-primary/40",
			)}
		>
			{selectable && (
				<TaskSelectionCheckbox
					task={task}
					className="absolute top-2.5 right-2.5 z-10"
				/>
			)}
			{draggable && (
				<div className="absolute left-1.5 top-1/2 -translate-y-1/2 opacity-0 group-hover:opacity-100 transition-opacity duration-200">
					<GripVertical className="size-3.5 text-muted-foreground/90" />
				</div>
			)}

			{(taskIdPrefix || task.task_number > 0) && (
				<div className="mb-1 flex items-center gap-1.5">
					<span className="font-[JetBrains_Mono,monospace] text-xs font-semibold text-muted-foreground/90 tracking-wide">
						{taskIdPrefix
							? `${taskIdPrefix}-${task.task_number}`
							: `#${task.task_number}`}
					</span>
					<TaskAgentIndicator projectId={task.project_id} taskId={task.id} />
				</div>
			)}

			<span className="text-sm font-medium leading-snug text-foreground line-clamp-2">
				{task.title}
			</span>

			{(fieldChips.length > 0 || (task.subtask_count ?? 0) > 0) && (
				<div className="mt-2 flex flex-wrap items-center gap-1.5">
					{fieldChips}
					{(task.subtask_count ?? 0) > 0 && (
						<span
							title={t("board.subtasks.progress", {
								done: task.subtask_done_count ?? 0,
								n: task.subtask_count,
							})}
							className={cn(
								"inline-flex items-center gap-1 rounded-md bg-muted/50 px-1.5 py-0.5 text-[11px] font-semibold tabular-nums text-muted-foreground",
								task.subtask_done_count === task.subtask_count &&
									"text-success",
							)}
						>
							<ListChecks className="size-3" aria-hidden />
							{task.subtask_done_count ?? 0}/{task.subtask_count}
						</span>
					)}
				</div>
			)}

			{/* Touch devices can't drag-and-drop (native HTML5 DnD doesn't fire
			 * from touch input), so this is the only way to move a card between
			 * columns on mobile — shown unconditionally rather than behind
			 * group-hover, which touch has no equivalent of. */}
			{isMobile && (onMoveLeft || onMoveRight) && (
				<div className="nodrag mt-2 flex items-center justify-end gap-1.5 border-t border-border/50 pt-2">
					<button
						type="button"
						disabled={!onMoveLeft}
						onClick={(e) => {
							e.stopPropagation();
							onMoveLeft?.();
						}}
						aria-label={t("board.taskCard.moveLeft")}
						className="flex size-7 items-center justify-center rounded-md border border-border/60 text-muted-foreground disabled:opacity-30"
					>
						<ChevronLeft className="size-3.5" />
					</button>
					<button
						type="button"
						disabled={!onMoveRight}
						onClick={(e) => {
							e.stopPropagation();
							onMoveRight?.();
						}}
						aria-label={t("board.taskCard.moveRight")}
						className="flex size-7 items-center justify-center rounded-md border border-border/60 text-muted-foreground disabled:opacity-30"
					>
						<ChevronRight className="size-3.5" />
					</button>
				</div>
			)}
		</div>
	);
}
