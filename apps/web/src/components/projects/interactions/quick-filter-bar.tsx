import { ChevronDown } from "lucide-react";
import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { getTaskTypeIconComponent } from "@/components/projects/task-types/task-type-icons";
import {
	DropdownMenu,
	DropdownMenuCheckboxItem,
	DropdownMenuContent,
	DropdownMenuItem,
	DropdownMenuSeparator,
	DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import type { TaskStatus, TaskType } from "@/lib/project-api";
import { cn } from "@/lib/utils";
import { AssigneeQuickFilter } from "./assignee-quick-filter";
import {
	hasQuickFilters,
	NO_EPIC_FILTER_ID,
	type QuickFilters,
	toggleId,
} from "./quick-filters";
import type { EpicsPagination } from "./view-utils";

interface QuickFilterBarProps {
	projectId: string;
	/** The filters in effect. */
	filters: QuickFilters;
	/** Called with the fields that changed. */
	onChange: (patch: Partial<QuickFilters>) => void;
	onClear: () => void;
	/** Off when the view already groups its tasks by assignee. */
	showAssignees: boolean;
	/** The task types to offer; the menu is left out below two. */
	taskTypes: TaskType[];
	/** The statuses to offer; the menu is left out below two. */
	statuses: TaskStatus[];
	/** The epics loaded so far; the menu is left out when there are none. */
	epics?: { id: string; title: string }[];
	/** Loads further pages of epics from inside the menu. */
	epicsPagination?: EpicsPagination;
}

/**
 * The quick filters above a backlog, sprint or timeline view: assignee, task
 * type, status and epic. They narrow what the active view shows without changing its
 * saved filters.
 */
export function QuickFilterBar({
	projectId,
	filters,
	onChange,
	onClear,
	showAssignees,
	taskTypes,
	statuses,
	epics = [],
	epicsPagination,
}: QuickFilterBarProps) {
	const { t } = useTranslation("projects");

	return (
		<fieldset className="m-0 flex min-w-0 shrink-0 flex-wrap items-center gap-x-3 gap-y-1.5 border-0 border-b border-border/50 px-4 py-1.5">
			<legend className="sr-only">
				{t("layout.shell.quickFilters.label")}
			</legend>
			{showAssignees && (
				<AssigneeQuickFilter
					projectId={projectId}
					selectedIds={filters.assigneeIds}
					onToggle={(id) =>
						onChange({ assigneeIds: toggleId(filters.assigneeIds, id) })
					}
				/>
			)}
			{taskTypes.length > 1 && (
				<QuickFilterMenu
					label={t("layout.shell.quickFilters.type")}
					selectedIds={filters.taskTypeIds}
					onToggle={(id) =>
						onChange({ taskTypeIds: toggleId(filters.taskTypeIds, id) })
					}
					options={taskTypes.map((tt) => {
						const Icon = getTaskTypeIconComponent(tt.icon);
						return {
							id: tt.id,
							label: tt.name,
							// A type without an icon is told apart by its color.
							marker: Icon ? (
								<Icon
									aria-hidden
									className={cn(
										"size-3.5 shrink-0",
										!tt.color && "text-muted-foreground",
									)}
									style={tt.color ? { color: tt.color } : undefined}
								/>
							) : (
								<ColorDot color={tt.color} />
							),
						};
					})}
				/>
			)}
			{statuses.length > 1 && (
				<QuickFilterMenu
					label={t("layout.shell.quickFilters.status")}
					selectedIds={filters.statusIds}
					onToggle={(id) =>
						onChange({ statusIds: toggleId(filters.statusIds, id) })
					}
					options={statuses.map((s) => ({
						id: s.id,
						label: s.name,
						marker: <ColorDot color={s.color} />,
					}))}
				/>
			)}
			{epics.length > 0 && (
				<QuickFilterMenu
					label={t("layout.shell.quickFilters.epic")}
					selectedIds={filters.epicIds}
					onToggle={(id) =>
						onChange({ epicIds: toggleId(filters.epicIds, id) })
					}
					options={[
						{
							id: NO_EPIC_FILTER_ID,
							label: t("layout.shell.quickFilters.noEpic"),
						},
						...epics.map((epic) => ({ id: epic.id, label: epic.title })),
					]}
					loadMore={
						epicsPagination?.hasMore
							? {
									label: t("layout.shell.quickFilters.loadMoreEpics"),
									disabled: epicsPagination.isLoadingMore,
									onClick: epicsPagination.onLoadMore,
								}
							: undefined
					}
				/>
			)}
			{hasQuickFilters(filters) && (
				<button
					type="button"
					onClick={onClear}
					className="rounded-md px-1.5 py-0.5 text-xs font-medium text-muted-foreground transition-all duration-150 hover:bg-muted/60 hover:text-foreground"
				>
					{t("layout.shell.quickFilters.clear")}
				</button>
			)}
		</fieldset>
	);
}

function ColorDot({ color }: { color?: string | null }) {
	return (
		<span
			aria-hidden
			className="size-2 shrink-0 rounded-full"
			style={{ backgroundColor: color ?? "oklch(var(--muted-foreground))" }}
		/>
	);
}

interface QuickFilterOption {
	id: string;
	label: string;
	marker?: ReactNode;
}

function QuickFilterMenu({
	label,
	options,
	selectedIds,
	onToggle,
	loadMore,
}: {
	label: string;
	options: QuickFilterOption[];
	selectedIds: string[];
	onToggle: (id: string) => void;
	/** A last entry that fetches more options and keeps the menu open. */
	loadMore?: { label: string; disabled: boolean; onClick: () => void };
}) {
	const active = selectedIds.length > 0;
	return (
		<DropdownMenu>
			<DropdownMenuTrigger
				className={cn(
					"flex items-center gap-1 rounded-md border px-2 py-1 text-xs font-medium transition-all duration-150",
					active
						? "border-primary/40 bg-primary/5 text-foreground"
						: "border-border/50 text-muted-foreground hover:bg-muted/60 hover:text-foreground",
				)}
			>
				{label}
				{active && (
					<span className="rounded-full bg-primary/15 px-1.5 text-[10px] font-semibold tabular-nums text-primary">
						{selectedIds.length}
					</span>
				)}
				<ChevronDown className="size-3" />
			</DropdownMenuTrigger>
			<DropdownMenuContent
				align="start"
				sideOffset={4}
				className="max-h-72 w-auto min-w-44 max-w-80 overflow-y-auto"
			>
				{options.map((option) => (
					<DropdownMenuCheckboxItem
						key={option.id}
						checked={selectedIds.includes(option.id)}
						onCheckedChange={() => onToggle(option.id)}
					>
						{option.marker}
						<span className="truncate">{option.label}</span>
					</DropdownMenuCheckboxItem>
				))}
				{loadMore && (
					<>
						<DropdownMenuSeparator />
						<DropdownMenuItem
							closeOnClick={false}
							disabled={loadMore.disabled}
							onClick={loadMore.onClick}
							className="text-xs text-muted-foreground"
						>
							{loadMore.label}
						</DropdownMenuItem>
					</>
				)}
			</DropdownMenuContent>
		</DropdownMenu>
	);
}
