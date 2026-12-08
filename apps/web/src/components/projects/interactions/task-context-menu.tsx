import {
	Check,
	Copy,
	Layers,
	Link2,
	Search,
	Sparkles,
	Trash2,
	User,
} from "lucide-react";
import { type ReactNode, useState } from "react";
import { useTranslation } from "react-i18next";
import { getTaskTypeIconComponent } from "@/components/projects/task-types/task-type-icons";
import {
	ContextMenu,
	ContextMenuContent,
	ContextMenuGroup,
	ContextMenuItem,
	ContextMenuLabel,
	ContextMenuSeparator,
	ContextMenuShortcut,
	ContextMenuSub,
	ContextMenuSubContent,
	ContextMenuSubTrigger,
	ContextMenuTrigger,
} from "@/components/ui/context-menu";
import { KbdChord } from "@/components/ui/kbd";
import { Spinner } from "@/components/ui/spinner";
import { useJevEnabled } from "@/hooks/use-jev-enabled";
import { useMemberSearch } from "@/hooks/use-member-search";
import { copyToClipboard } from "@/lib/clipboard";
import type { Task } from "@/lib/interaction-api";
import { taskShareUrl } from "@/lib/interaction-api";
import {
	findEpicType,
	type TaskStatus,
	type TaskType,
} from "@/lib/project-api";
import { createLoadMoreScrollHandler } from "@/lib/scroll-pagination";
import { isMacPlatform, SHORTCUT_DISPLAY } from "@/lib/shortcuts/keymap";
import { toBulkChanges, useBulkTaskActions } from "./bulk-task-actions";
import {
	getPriority,
	IMPORTANCE_BUCKET_VALUES,
	PRIORITY_LEVELS,
} from "./priority";
import { useSelectionIncluding } from "./task-selection";
import { useEpicSearch } from "./use-epic-search";
import {
	type ColumnGroupDef,
	createEpicScrollHandler,
	type EpicsPagination,
	isAutoAssignPending,
	type TaskFieldUpdate,
} from "./view-utils";

const shortcutChord = (id: string) =>
	SHORTCUT_DISPLAY.find((e) => e.id === id)?.chords[0];

function Hint({ actionId }: { actionId: string }) {
	const chord = shortcutChord(actionId);
	if (!chord) return null;
	return (
		<ContextMenuShortcut>
			<KbdChord chord={chord} className="gap-0" />
		</ContextMenuShortcut>
	);
}

interface TaskContextMenuProps {
	task: Task;
	statuses: TaskStatus[];
	taskTypes: TaskType[];
	epics: Task[];
	/** Load-more state for the epic submenu — omitted when the caller
	 * doesn't paginate epics (e.g. fewer than one page's worth). */
	epicsPagination?: EpicsPagination;
	canEdit: boolean;
	onOpen: () => void;
	onUpdate?: (taskId: string, update: TaskFieldUpdate) => void;
	onDelete?: (taskId: string) => void;
	/** All columns of the active view — omitted for views with no column
	 * concept (e.g. Gantt), which hides the "Move to" submenu. */
	columnDefs?: ColumnGroupDef[];
	onMoveToColumnDef?: (task: Task, colDef: ColumnGroupDef) => void;
	taskIdPrefix?: string;
	projectId: string;
	children: ReactNode;
}

/** Right-click menu for a task card/row — mirrors the Mod+key task
 * shortcuts, showing each item's key as a hint (see keymap.ts). */
export function TaskContextMenu({
	task,
	statuses,
	taskTypes,
	epics,
	epicsPagination,
	canEdit,
	onOpen,
	onUpdate,
	onDelete,
	columnDefs,
	onMoveToColumnDef,
	taskIdPrefix = "",
	projectId,
	children,
}: TaskContextMenuProps) {
	const { t } = useTranslation("projects");
	const isMac = isMacPlatform();
	const jevEnabled = useJevEnabled(task.project_id);
	const isAutoAssign = isAutoAssignPending(task);
	const taskLabel = taskIdPrefix
		? `${taskIdPrefix}-${task.task_number}`
		: `#${task.task_number}`;

	const [assigneeSubOpen, setAssigneeSubOpen] = useState(false);
	const memberSearch = useMemberSearch(
		task.project_id,
		canEdit && assigneeSubOpen,
	);
	const [epicSubOpen, setEpicSubOpen] = useState(false);
	const epicTypeId = findEpicType(taskTypes)?.id;
	const {
		search: epicSearch,
		setSearch: setEpicSearch,
		isSearching: isEpicSearching,
		results: epicSearchResults,
		isLoading: epicSearchLoading,
		pagination: epicSearchPagination,
	} = useEpicSearch(task.project_id, epicTypeId, epicSubOpen);
	const displayedEpics = isEpicSearching ? epicSearchResults : epics;
	const activeEpicsPagination = isEpicSearching
		? epicSearchPagination
		: epicsPagination;

	// Right-clicking one of several selected tasks acts on all of them.
	const bulk = useBulkTaskActions();
	const selection = useSelectionIncluding(task.id);
	const targets = selection && bulk?.canEdit ? [...selection.values()] : null;
	const apply = (patch: TaskFieldUpdate) => {
		if (targets && bulk) void bulk.update(targets, toBulkChanges(patch));
		else onUpdate?.(task.id, patch);
	};
	/** Whether every task the menu acts on matches (for the check marks). */
	const all = (pred: (t: Task) => boolean) => (targets ?? [task]).every(pred);
	const labelOf = (t: Task) =>
		taskIdPrefix ? `${taskIdPrefix}-${t.task_number}` : `#${t.task_number}`;

	const copyId = () => {
		void copyToClipboard(targets ? targets.map(labelOf).join(", ") : taskLabel);
	};
	const copyLink = () => {
		void copyToClipboard(taskShareUrl(task, taskIdPrefix, projectId));
	};

	return (
		<ContextMenu>
			<ContextMenuTrigger>{children}</ContextMenuTrigger>
			<ContextMenuContent className="w-56">
				{targets && (
					<ContextMenuGroup>
						<ContextMenuLabel>
							{t("bulkEdit.menuTitle", { count: targets.length })}
						</ContextMenuLabel>
					</ContextMenuGroup>
				)}
				<ContextMenuItem onClick={onOpen}>
					{t("board.taskContextMenu.open")}
					<Hint actionId="task.open" />
				</ContextMenuItem>

				{canEdit &&
					columnDefs &&
					columnDefs.length > 0 &&
					onMoveToColumnDef && (
						<ContextMenuSub>
							<ContextMenuSubTrigger>
								{t("board.taskContextMenu.moveTo")}
							</ContextMenuSubTrigger>
							<ContextMenuSubContent className="w-48">
								{columnDefs.map((colDef) => (
									<ContextMenuItem
										key={colDef.key}
										onClick={() => onMoveToColumnDef(task, colDef)}
									>
										{colDef.color && (
											<span
												className="size-2 rounded-full shrink-0"
												style={{ background: colDef.color }}
											/>
										)}
										<span className="flex-1 truncate">{colDef.label}</span>
									</ContextMenuItem>
								))}
							</ContextMenuSubContent>
						</ContextMenuSub>
					)}

				{canEdit && statuses.length > 0 && (
					<ContextMenuSub>
						<ContextMenuSubTrigger>
							{t("board.taskContextMenu.status")}
						</ContextMenuSubTrigger>
						<ContextMenuSubContent className="w-44">
							{statuses.map((s) => (
								<ContextMenuItem
									key={s.id}
									onClick={() => apply({ status_id: s.id })}
								>
									<span
										className="size-2 rounded-full shrink-0"
										style={{ background: s.color ?? undefined }}
									/>
									<span className="flex-1 truncate">{s.name}</span>
									{all((tk) => tk.status_id === s.id) && (
										<Check className="size-3.5 text-primary shrink-0" />
									)}
								</ContextMenuItem>
							))}
						</ContextMenuSubContent>
					</ContextMenuSub>
				)}

				{canEdit && (
					<ContextMenuSub
						open={assigneeSubOpen}
						onOpenChange={setAssigneeSubOpen}
					>
						<ContextMenuSubTrigger>
							{targets
								? t("bulkEdit.addAssignee")
								: t("board.taskContextMenu.assignee")}
						</ContextMenuSubTrigger>
						<ContextMenuSubContent className="w-56 p-1.5">
							{jevEnabled && !targets && (
								<ContextMenuItem
									onClick={() =>
										onUpdate?.(
											task.id,
											isAutoAssign
												? { assignment_mode: "manual" }
												: { assignment_mode: "auto", assignee_ids: [] },
										)
									}
								>
									<Sparkles className="size-3.5 text-primary shrink-0" />
									<span className="flex-1 truncate">
										{t("taskDetail.properties.autoAssign")}
									</span>
									{isAutoAssign && (
										<Check className="size-3.5 text-primary shrink-0" />
									)}
								</ContextMenuItem>
							)}
							<ContextMenuItem
								onClick={() =>
									apply({
										...(isAutoAssign && !targets
											? { assignment_mode: "manual" as const }
											: {}),
										assignee_ids: [],
									})
								}
							>
								<User className="size-3.5 opacity-60" />
								<span className="flex-1 truncate">
									{targets
										? t("bulkEdit.unassignAll")
										: t("board.taskContextMenu.unassigned")}
								</span>
								{(targets
									? all((tk) => (tk.assignee_ids ?? []).length === 0)
									: !isAutoAssign &&
										(task.assignee_ids ?? []).length === 0) && (
									<Check className="size-3.5 text-primary shrink-0" />
								)}
							</ContextMenuItem>
							<div className="relative px-1 pt-1 pb-1.5">
								<Search className="pointer-events-none absolute left-3.5 top-1/2 size-3.5 -translate-y-1/2 text-muted-foreground/90" />
								<input
									type="text"
									value={memberSearch.query}
									onClick={(e) => e.stopPropagation()}
									onKeyDown={(e) => {
										// Let Escape still close the menu; swallow everything
										// else so typing doesn't trigger the menu's own arrow-key
										// navigation / type-ahead item selection.
										if (e.key !== "Escape") e.stopPropagation();
									}}
									onChange={(e) => memberSearch.onQueryChange(e.target.value)}
									placeholder={t("taskDetail.searchableList.searchPlaceholder")}
									aria-label={t("taskDetail.searchableList.searchPlaceholder")}
									className="w-full rounded-lg border border-border/50 bg-muted/25 py-1.5 pr-2 pl-8 text-sm placeholder:text-muted-foreground/90 transition-all duration-150 focus:border-primary/40 focus:outline-none focus:ring-2 focus:ring-primary/20"
								/>
							</div>
							<div
								className="max-h-64 overflow-y-auto"
								onScroll={createLoadMoreScrollHandler({
									hasMore: memberSearch.hasMore,
									isLoadingMore: memberSearch.isLoadingMore,
									onLoadMore: memberSearch.onLoadMore,
								})}
							>
								{memberSearch.members.map((m) => {
									const isSelected = targets
										? all((tk) => tk.assignee_ids?.includes(m.id) ?? false)
										: !isAutoAssign &&
											(task.assignee_ids?.includes(m.id) ?? false);
									return (
										<ContextMenuItem
											key={m.id}
											onClick={() => {
												if (targets && bulk) {
													void bulk.update(targets, {
														add_assignee_ids: [m.id],
													});
													return;
												}
												const current = isAutoAssign
													? []
													: (task.assignee_ids ?? []);
												onUpdate?.(task.id, {
													...(isAutoAssign
														? { assignment_mode: "manual" as const }
														: {}),
													assignee_ids: isSelected
														? current.filter((id) => id !== m.id)
														: [...current, m.id],
												});
											}}
										>
											<span className="flex-1 truncate">
												{m.full_name || m.username}
											</span>
											{isSelected && (
												<Check className="size-3.5 text-primary shrink-0" />
											)}
										</ContextMenuItem>
									);
								})}
								{memberSearch.isLoading ? (
									<div className="flex items-center justify-center py-4">
										<Spinner
											aria-hidden="true"
											className="text-muted-foreground/90"
										/>
									</div>
								) : memberSearch.members.length === 0 ? (
									<p className="px-3 py-4 text-center text-xs text-muted-foreground/90">
										{t("taskDetail.searchableList.noResults")}
									</p>
								) : null}
								{memberSearch.isLoadingMore && (
									<div className="flex items-center justify-center py-2 text-xs text-muted-foreground/90">
										<Spinner aria-hidden="true" className="size-3" />
									</div>
								)}
							</div>
						</ContextMenuSubContent>
					</ContextMenuSub>
				)}

				{canEdit && taskTypes.length > 0 && (
					<ContextMenuSub>
						<ContextMenuSubTrigger>
							{t("board.taskContextMenu.type")}
						</ContextMenuSubTrigger>
						<ContextMenuSubContent className="w-44">
							{taskTypes.map((tt) => {
								const Icon = getTaskTypeIconComponent(tt.icon);
								return (
									<ContextMenuItem
										key={tt.id}
										onClick={() => apply({ task_type_id: tt.id })}
									>
										{Icon && (
											<Icon
												className="size-3.5 shrink-0"
												style={tt.color ? { color: tt.color } : undefined}
											/>
										)}
										<span className="flex-1 truncate">{tt.name}</span>
										{all((tk) => tk.task_type_id === tt.id) && (
											<Check className="size-3.5 text-primary shrink-0" />
										)}
									</ContextMenuItem>
								);
							})}
						</ContextMenuSubContent>
					</ContextMenuSub>
				)}

				{canEdit && (
					<ContextMenuSub>
						<ContextMenuSubTrigger>
							{t("board.taskContextMenu.priority")}
						</ContextMenuSubTrigger>
						<ContextMenuSubContent className="w-40">
							{PRIORITY_LEVELS.map((level) => (
								<ContextMenuItem
									key={level.value}
									onClick={() =>
										apply({
											importance: IMPORTANCE_BUCKET_VALUES[level.value] ?? 0,
										})
									}
								>
									<span
										className="size-2 rounded-full shrink-0"
										style={{ background: level.color }}
									/>
									<span
										className="flex-1 truncate"
										style={{ color: level.color }}
									>
										{t(level.labelKey)}
									</span>
									{all(
										(tk) =>
											getPriority(tk.importance).labelKey === level.labelKey &&
											tk.importance > 0 === level.value > 0,
									) && <Check className="size-3.5 text-primary shrink-0" />}
								</ContextMenuItem>
							))}
						</ContextMenuSubContent>
					</ContextMenuSub>
				)}

				{canEdit && epics.length > 0 && (
					<ContextMenuSub open={epicSubOpen} onOpenChange={setEpicSubOpen}>
						<ContextMenuSubTrigger>
							{t("board.taskContextMenu.epic")}
							<Hint actionId="task.epic" />
						</ContextMenuSubTrigger>
						<ContextMenuSubContent className="w-64 p-1.5">
							<ContextMenuItem onClick={() => apply({ parent_task_id: null })}>
								<span className="flex-1 truncate">
									{t("board.taskContextMenu.noEpic")}
								</span>
								{all((tk) => !tk.parent_task_id) && (
									<Check className="size-3.5 text-primary shrink-0" />
								)}
							</ContextMenuItem>
							<div className="relative px-1 pt-1 pb-1.5">
								<Search className="pointer-events-none absolute left-3.5 top-1/2 size-3.5 -translate-y-1/2 text-muted-foreground/90" />
								<input
									type="text"
									value={epicSearch}
									onClick={(e) => e.stopPropagation()}
									onKeyDown={(e) => {
										// Let Escape still close the menu; swallow everything
										// else so typing doesn't trigger the menu's own arrow-key
										// navigation / type-ahead item selection.
										if (e.key !== "Escape") e.stopPropagation();
									}}
									onChange={(e) => setEpicSearch(e.target.value)}
									placeholder={t("epicPicker.searchPlaceholder")}
									className="w-full rounded-lg border border-border/50 bg-muted/25 py-1.5 pr-2 pl-8 text-sm placeholder:text-muted-foreground/90 transition-all duration-150 focus:border-primary/40 focus:outline-none focus:ring-2 focus:ring-primary/20"
								/>
							</div>
							<div
								className="max-h-64 overflow-y-auto"
								onScroll={createEpicScrollHandler(activeEpicsPagination)}
							>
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
											<ContextMenuItem
												key={e.id}
												onClick={() => apply({ parent_task_id: e.id })}
											>
												<Layers className="size-3.5 shrink-0 text-violet-500 opacity-70" />
												<span className="flex-1 truncate">{e.title}</span>
												{all((tk) => tk.parent_task_id === e.id) && (
													<Check className="size-3.5 text-primary shrink-0" />
												)}
											</ContextMenuItem>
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
						</ContextMenuSubContent>
					</ContextMenuSub>
				)}

				<ContextMenuSeparator />

				<ContextMenuItem onClick={copyId}>
					<Copy className="size-3.5" />
					{targets
						? t("bulkEdit.copyIds", { count: targets.length })
						: t("board.taskContextMenu.copyId", { id: taskLabel })}
				</ContextMenuItem>
				{!targets && (
					<ContextMenuItem onClick={copyLink}>
						<Link2 className="size-3.5" />
						{t("board.taskContextMenu.copyLink")}
					</ContextMenuItem>
				)}

				{canEdit && onDelete && (
					<>
						<ContextMenuSeparator />
						<ContextMenuItem
							variant="destructive"
							onClick={() => onDelete(task.id)}
						>
							<Trash2 className="size-3.5" />
							{targets
								? t("bulkEdit.deleteCount", { count: targets.length })
								: t("board.taskContextMenu.delete")}
							<ContextMenuShortcut>
								<KbdChord
									chord={{ mod: true, key: "⌫" }}
									className={isMac ? "gap-0" : "gap-1"}
								/>
							</ContextMenuShortcut>
						</ContextMenuItem>
					</>
				)}
			</ContextMenuContent>
		</ContextMenu>
	);
}
