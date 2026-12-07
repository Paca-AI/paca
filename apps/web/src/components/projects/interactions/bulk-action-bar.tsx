import {
	ChevronDown,
	CircleDot,
	Flag,
	IterationCcw,
	Layers,
	Search,
	Shapes,
	Trash2,
	User,
	X,
} from "lucide-react";
import { type ReactNode, useState } from "react";
import { useTranslation } from "react-i18next";
import { getTaskTypeIconComponent } from "@/components/projects/task-types/task-type-icons";
import {
	DropdownMenu,
	DropdownMenuContent,
	DropdownMenuItem,
	DropdownMenuSeparator,
	DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Spinner } from "@/components/ui/spinner";
import { useMemberSearch } from "@/hooks/use-member-search";
import type { BulkTaskChanges, Sprint, Task } from "@/lib/interaction-api";
import {
	findEpicType,
	type TaskStatus,
	type TaskType,
} from "@/lib/project-api";
import { createLoadMoreScrollHandler } from "@/lib/scroll-pagination";
import { cn } from "@/lib/utils";
import { useBulkTaskActions } from "./bulk-task-actions";
import { EpicIcon, EpicPickerList } from "./epic-picker-list";
import { IMPORTANCE_BUCKET_VALUES, PRIORITY_LEVELS } from "./priority";
import { useTaskSelection } from "./task-selection";
import { useEpicSearch } from "./use-epic-search";
import type { EpicsPagination } from "./view-utils";

interface BulkActionBarProps {
	projectId: string;
	statuses: TaskStatus[];
	taskTypes: TaskType[];
	sprints: Sprint[];
	epics: Task[];
	epicsPagination?: EpicsPagination;
}

const triggerClass =
	"inline-flex h-8 items-center gap-1.5 rounded-lg px-2.5 text-sm font-medium text-foreground/85 transition-colors hover:bg-muted focus-visible:outline-2 focus-visible:outline-primary data-popup-open:bg-muted";

function BarMenu({
	icon,
	label,
	children,
	open,
	onOpenChange,
	contentClassName,
}: {
	icon: ReactNode;
	label: string;
	children: ReactNode;
	open?: boolean;
	onOpenChange?: (open: boolean) => void;
	contentClassName?: string;
}) {
	return (
		<DropdownMenu open={open} onOpenChange={onOpenChange}>
			<DropdownMenuTrigger className={triggerClass}>
				{icon}
				<span className="hidden md:inline">{label}</span>
				<ChevronDown className="size-3 opacity-60" />
			</DropdownMenuTrigger>
			<DropdownMenuContent
				side="top"
				align="start"
				sideOffset={8}
				className={cn("w-56", contentClassName)}
			>
				{children}
			</DropdownMenuContent>
		</DropdownMenu>
	);
}

/**
 * The bar shown at the bottom of a view while tasks are selected: the count,
 * the bulk changes (status, assignees, sprint, epic, priority, type), delete,
 * and clearing the selection. Every change applies to all selected tasks.
 */
export function BulkActionBar({
	projectId,
	statuses,
	taskTypes,
	sprints,
	epics,
	epicsPagination,
}: BulkActionBarProps) {
	const { t } = useTranslation("projects");
	const bulk = useBulkTaskActions();
	const selected = useTaskSelection((s) => s.selected);
	const clear = useTaskSelection((s) => s.clear);
	const count = selected.size;

	const [assigneeOpen, setAssigneeOpen] = useState(false);
	const [assigneeMode, setAssigneeMode] = useState<"add" | "replace">("add");
	const memberSearch = useMemberSearch(projectId, assigneeOpen);
	const [epicOpen, setEpicOpen] = useState(false);
	const epicTypeId = findEpicType(taskTypes)?.id;
	const epicSearch = useEpicSearch(projectId, epicTypeId, epicOpen);
	const shownEpics = epicSearch.isSearching ? epicSearch.results : epics;

	if (!bulk || count === 0) return null;
	const apply = (changes: BulkTaskChanges) => {
		void bulk.update([...selected.values()], changes);
	};

	return (
		<div className="pointer-events-none absolute inset-x-0 bottom-5 z-40 flex justify-center px-4">
			<div
				role="toolbar"
				aria-label={t("bulk.toolbarLabel")}
				className="pointer-events-auto flex max-w-full items-center gap-0.5 overflow-x-auto rounded-xl border border-border/60 bg-popover p-1 text-popover-foreground shadow-lg animate-in fade-in-0 slide-in-from-bottom-2"
			>
				<span className="px-2.5 text-sm font-semibold tabular-nums whitespace-nowrap">
					{t("bulk.selected", { count })}
				</span>
				<span aria-hidden className="mx-0.5 h-5 w-px bg-border/70" />

				{statuses.length > 0 && (
					<BarMenu
						icon={<CircleDot className="size-3.5" />}
						label={t("bulk.status")}
					>
						{statuses.map((s) => (
							<DropdownMenuItem
								key={s.id}
								onClick={() => apply({ status_id: s.id })}
							>
								<span
									className="size-2 shrink-0 rounded-full"
									style={{ background: s.color ?? undefined }}
								/>
								<span className="flex-1 truncate">{s.name}</span>
							</DropdownMenuItem>
						))}
					</BarMenu>
				)}

				<BarMenu
					icon={<User className="size-3.5" />}
					label={t("bulk.assignee")}
					open={assigneeOpen}
					onOpenChange={setAssigneeOpen}
					contentClassName="w-64"
				>
					<fieldset
						aria-label={t("bulk.assigneeMode")}
						className="mx-1 mb-1.5 mt-0.5 grid grid-cols-2 rounded-lg bg-muted/50 p-0.5 text-xs font-medium"
					>
						{(["add", "replace"] as const).map((mode) => (
							<button
								key={mode}
								type="button"
								aria-pressed={assigneeMode === mode}
								onClick={() => setAssigneeMode(mode)}
								className={cn(
									"rounded-md px-2 py-1 transition-colors",
									assigneeMode === mode
										? "bg-background text-foreground shadow-xs"
										: "text-muted-foreground hover:text-foreground",
								)}
							>
								{t(mode === "add" ? "bulk.addMode" : "bulk.replaceMode")}
							</button>
						))}
					</fieldset>
					<p className="px-2 pb-1.5 text-xs text-muted-foreground">
						{t(
							assigneeMode === "add"
								? "bulk.addAssigneeHint"
								: "bulk.replaceAssigneesHint",
						)}
					</p>
					<div className="relative px-1 pb-1.5">
						<Search className="pointer-events-none absolute left-3.5 top-1/2 size-3.5 -translate-y-1/2 text-muted-foreground/90" />
						<input
							type="text"
							value={memberSearch.query}
							onChange={(e) => memberSearch.onQueryChange(e.target.value)}
							onKeyDown={(e) => {
								// Escape still closes the menu; other keys stay in the box
								// instead of driving the menu's type-ahead.
								if (e.key !== "Escape") e.stopPropagation();
							}}
							placeholder={t("taskDetail.searchableList.searchPlaceholder")}
							aria-label={t("taskDetail.searchableList.searchPlaceholder")}
							className="w-full rounded-lg border border-border/50 bg-muted/25 py-1.5 pr-2 pl-8 text-sm placeholder:text-muted-foreground/90 focus:border-primary/40 focus:outline-none focus:ring-2 focus:ring-primary/20"
						/>
					</div>
					{assigneeMode === "replace" && (
						<DropdownMenuItem onClick={() => apply({ assignee_ids: [] })}>
							<User className="size-3.5 opacity-60" />
							<span className="flex-1 truncate">{t("bulk.unassignAll")}</span>
						</DropdownMenuItem>
					)}
					<div
						className="max-h-60 overflow-y-auto"
						onScroll={createLoadMoreScrollHandler({
							hasMore: memberSearch.hasMore,
							isLoadingMore: memberSearch.isLoadingMore,
							onLoadMore: memberSearch.onLoadMore,
						})}
					>
						{memberSearch.members.map((m) => (
							<DropdownMenuItem
								key={m.id}
								onClick={() =>
									apply(
										assigneeMode === "add"
											? { add_assignee_ids: [m.id] }
											: { assignee_ids: [m.id] },
									)
								}
							>
								<span className="flex-1 truncate">
									{m.full_name || m.username}
								</span>
							</DropdownMenuItem>
						))}
						{memberSearch.isLoading ? (
							<div className="flex justify-center py-4">
								<Spinner aria-hidden className="text-muted-foreground/90" />
							</div>
						) : memberSearch.members.length === 0 ? (
							<p className="px-3 py-4 text-center text-xs text-muted-foreground/90">
								{t("taskDetail.searchableList.noResults")}
							</p>
						) : null}
						{memberSearch.isLoadingMore && (
							<div className="flex justify-center py-2">
								<Spinner aria-hidden className="size-3" />
							</div>
						)}
					</div>
				</BarMenu>

				<BarMenu
					icon={<IterationCcw className="size-3.5" />}
					label={t("bulk.sprint")}
				>
					<DropdownMenuItem onClick={() => apply({ sprint_id: null })}>
						<span className="flex-1 truncate">{t("bulk.backlog")}</span>
					</DropdownMenuItem>
					{sprints.length > 0 && <DropdownMenuSeparator />}
					{sprints.map((sprint) => (
						<DropdownMenuItem
							key={sprint.id}
							onClick={() => apply({ sprint_id: sprint.id })}
						>
							<span className="flex-1 truncate">{sprint.name}</span>
							{sprint.status === "active" && (
								<span className="text-xs text-primary">
									{t("bulk.activeSprint")}
								</span>
							)}
						</DropdownMenuItem>
					))}
				</BarMenu>

				{epicTypeId && (
					<BarMenu
						icon={<Layers className="size-3.5" />}
						label={t("bulk.epic")}
						open={epicOpen}
						onOpenChange={setEpicOpen}
						contentClassName="w-64"
					>
						{!epicSearch.isSearching && (
							<>
								<DropdownMenuItem
									onClick={() => apply({ parent_task_id: null })}
								>
									<span className="truncate">{t("bulk.noEpic")}</span>
								</DropdownMenuItem>
								<DropdownMenuSeparator />
							</>
						)}
						<EpicPickerList
							search={epicSearch}
							pagination={epicsPagination}
							isEmpty={shownEpics.length === 0}
						>
							{shownEpics.map((epic) => (
								<DropdownMenuItem
									key={epic.id}
									onClick={() => apply({ parent_task_id: epic.id })}
								>
									<EpicIcon />
									<span className="truncate">{epic.title}</span>
								</DropdownMenuItem>
							))}
						</EpicPickerList>
					</BarMenu>
				)}

				<BarMenu
					icon={<Flag className="size-3.5" />}
					label={t("bulk.priority")}
					contentClassName="w-44"
				>
					{PRIORITY_LEVELS.map((level) => (
						<DropdownMenuItem
							key={level.value}
							onClick={() =>
								apply({
									importance: IMPORTANCE_BUCKET_VALUES[level.value] ?? 0,
								})
							}
						>
							<span
								className="size-2 shrink-0 rounded-full"
								style={{ background: level.color }}
							/>
							<span className="flex-1 truncate" style={{ color: level.color }}>
								{t(level.labelKey)}
							</span>
						</DropdownMenuItem>
					))}
				</BarMenu>

				{taskTypes.length > 0 && (
					<BarMenu
						icon={<Shapes className="size-3.5" />}
						label={t("bulk.type")}
						contentClassName="w-48"
					>
						{taskTypes.map((tt) => {
							const Icon = getTaskTypeIconComponent(tt.icon);
							return (
								<DropdownMenuItem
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
								</DropdownMenuItem>
							);
						})}
					</BarMenu>
				)}

				<span aria-hidden className="mx-0.5 h-5 w-px bg-border/70" />
				<button
					type="button"
					onClick={() => bulk.requestDelete([...selected.values()])}
					className={cn(
						triggerClass,
						"text-destructive hover:bg-destructive/10 hover:text-destructive",
					)}
				>
					<Trash2 className="size-3.5" />
					<span className="hidden md:inline">{t("bulk.delete")}</span>
				</button>
				<button
					type="button"
					onClick={clear}
					aria-label={t("bulk.clear")}
					title={t("bulk.clearHint")}
					className="ml-0.5 inline-flex size-8 items-center justify-center rounded-lg text-muted-foreground transition-colors hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-primary"
				>
					<X className="size-4" />
				</button>
			</div>
		</div>
	);
}
