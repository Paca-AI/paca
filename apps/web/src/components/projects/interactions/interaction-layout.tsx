import {
	type UseQueryResult,
	useInfiniteQuery,
	useMutation,
	useQueries,
	useQuery,
	useQueryClient,
} from "@tanstack/react-query";
import { useNavigate, useRouter, useSearch } from "@tanstack/react-router";
import { Spinner } from "@/components/ui/spinner";
import { useStableCallback } from "@/hooks/use-stable-callback";
import { notifyError, notifyTaskUpdated } from "@/lib/notify";

// Upper bound for manual-sort positions.  All computed positions stay strictly
// inside (0, POSITION_MAX) by always taking midpoints toward the boundaries, so
// positions can never go negative and never overflow float64.
const POSITION_MAX = Number.MAX_SAFE_INTEGER; // 2^53 − 1 ≈ 9 × 10^15

import {
	CalendarDays,
	ChartGantt,
	ChevronDown,
	KanbanSquare,
	List,
	NotebookPen,
	Plus,
	Puzzle,
	Search,
	X,
} from "lucide-react";
import type { ReactNode } from "react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";

import { Button } from "@/components/ui/button";
import {
	Dialog,
	DialogContent,
	DialogDescription,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog";
import {
	DropdownMenu,
	DropdownMenuContent,
	DropdownMenuItem,
	DropdownMenuSeparator,
	DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Skeleton } from "@/components/ui/skeleton";
import { useDebouncedCallback } from "@/hooks/use-debounced-callback";
import {
	ApiErrorCode,
	getApiErrorCode,
	isTaskNotFoundError,
} from "@/lib/api-error";
import {
	adjustColumnTotals,
	applyDeletedTasks,
	beginTaskChange,
	onTaskRowsPatched,
	saveTaskOptimistically,
} from "@/lib/cache-patch";
import {
	allTasksQueryOptions,
	bulkMoveViewTaskPositions,
	type CalendarMode,
	type ChildTaskFilters,
	clearMyViewConfig,
	createSprint,
	createTask,
	createViewByContext,
	deleteTask,
	deleteViewById,
	epicTasksInfiniteQueryOptions,
	type FilterConfig,
	type GanttZoom,
	type InteractionView,
	type ListTasksOptions,
	layoutToViewType,
	listAllTasks,
	listSprints,
	listTaskColumns,
	MAX_COLUMNS,
	projectTaskLinksQueryOptions,
	reorderViewsByContext,
	resolveFilterConfig,
	resolveTaskTypeFilter,
	sprintsInfiniteQueryOptions,
	type Task,
	taskQueryOptions,
	updateMyViewConfig,
	updateSprint,
	updateTask,
	updateViewById,
	type ViewConfig,
	type ViewLayout,
	type ViewsContext,
	viewsByContextQueryOptions,
} from "@/lib/interaction-api";
import type { PluginRegistration } from "@/lib/plugin-api";
import { usePluginAccess } from "@/lib/plugins/access";
import { RemoteComponent } from "@/lib/plugins/loader";
import { usePluginBaseProps } from "@/lib/plugins/plugin-props";
import { usePluginRegistry } from "@/lib/plugins/registry";
import {
	customFieldsQueryOptions,
	findEpicType,
	projectQueryOptions,
	taskStatusesQueryOptions,
	taskTypesQueryOptions,
} from "@/lib/project-api";
import { formatChord, isMacPlatform } from "@/lib/shortcuts/keymap";
import { usePageShortcutStore } from "@/lib/shortcuts/page-shortcut-store";
import { cn } from "@/lib/utils";
import { BoardView } from "./board-view";
import { BulkTaskProvider, requestBulkDelete } from "./bulk-task-provider";
import { CalendarView } from "./calendar-view";
import type { DateUpdate } from "./gantt-scale";
import { GanttView } from "./gantt-view";
import { ListView } from "./list-view";
import { NewViewPopover } from "./new-view-popover";
import { NoteView } from "./note-view";
import { getImportanceBucketBounds } from "./priority";
import { QuickFilterBar } from "./quick-filter-bar";
import {
	availableQuickFilterFields,
	visibleQuickFilters,
} from "./quick-filter-fields";
import {
	EMPTY_QUICK_FILTERS,
	filterConfigOf,
	NO_EPIC_FILTER_ID,
	type QuickFilters,
	type QuickFilterUpdate,
	quickFiltersFromSearch,
	selectedAmong,
	UNASSIGNED_ASSIGNEE_ID,
	updateQuickFilterSearch,
} from "./quick-filters";
import { RenameViewDialog } from "./rename-view-dialog";
import type { SprintFormPayload } from "./sprint-form-modal";
import { TaskDetailModal } from "./task-detail-modal";
import { SELECTION_ROOT_ATTR, selectionIncluding } from "./task-selection";
import { resolveSubtaskMode } from "./use-subtask-expansion";
import { UNASSIGNED_FILTER_ID, ViewSettingsPanel } from "./view-settings-panel";
import {
	areColumnQueriesLoading,
	type EpicsPagination,
	getColumnGroupDefs,
	getDefaultInitialPageSize,
	getDefaultPageSize,
	getTaskColumnKeys,
	hasApiColumns,
	inSprintScope,
	keepPreviousDataOnPageSizeChangeOnly,
	peopleFromTasks,
	resolveCustomFieldFilters,
	resolveSelectedTask,
	shouldClearColumnExtras,
	syncTaskIdSearchParam,
	type TaskFieldUpdate,
	type ViewContext,
} from "./view-utils";

// ── Loading skeletons ─────────────────────────────────────────────────────────

function ListViewSkeleton() {
	return (
		<div className="flex flex-col overflow-hidden h-full">
			{/* group header */}
			<div className="flex items-center gap-2 px-4 py-2.5 border-b border-border/50 bg-muted/20">
				<Skeleton className="size-4 rounded" />
				<Skeleton className="h-3.5 w-20" />
				<Skeleton className="h-4 w-6 rounded-full ml-1" />
			</div>
			{/* column header row */}
			<div className="flex items-center gap-4 px-4 py-2 border-b border-border/50 bg-muted/10">
				<Skeleton className="h-3 w-14 shrink-0" />
				<Skeleton className="h-3 flex-1" />
				<Skeleton className="h-3 w-16 shrink-0" />
				<Skeleton className="h-3 w-14 shrink-0" />
				<Skeleton className="h-3 w-20 shrink-0" />
				<Skeleton className="h-3 w-16 shrink-0" />
			</div>
			{/* task rows */}
			{[
				{ id: "sk-r1", w: "w-48", wp: "w-16", ws: "w-20" },
				{ id: "sk-r2", w: "w-64", wp: "w-14", ws: "w-24" },
				{ id: "sk-r3", w: "w-40", wp: "w-20", ws: "w-16" },
				{ id: "sk-r4", w: "w-56", wp: "w-12", ws: "w-20" },
				{ id: "sk-r5", w: "w-52", wp: "w-18", ws: "w-24" },
			].map(({ id, w, wp, ws }) => (
				<div
					key={id}
					className="flex items-center gap-4 px-4 py-3 border-b border-border/50 last:border-0"
				>
					<Skeleton className="size-5 rounded shrink-0" />
					<Skeleton className={`h-3.5 ${w} shrink-0`} />
					<div className="flex-1" />
					<Skeleton className={`h-3 ${wp} shrink-0`} />
					<Skeleton className={`h-3 ${ws} shrink-0`} />
					<Skeleton className="size-6 rounded-full shrink-0" />
				</div>
			))}
		</div>
	);
}

function BoardViewSkeleton() {
	const cols = [
		{
			id: "sk-col1",
			w: "w-24",
			cards: [
				{ id: "sk-c1r1", tw: "w-32", th: "h-3.5" },
				{ id: "sk-c1r2", tw: "w-40", th: "h-3" },
				{ id: "sk-c1r3", tw: "w-28", th: "h-4" },
			],
		},
		{
			id: "sk-col2",
			w: "w-20",
			cards: [
				{ id: "sk-c2r1", tw: "w-36", th: "h-3.5" },
				{ id: "sk-c2r2", tw: "w-24", th: "h-3" },
			],
		},
		{
			id: "sk-col3",
			w: "w-28",
			cards: [
				{ id: "sk-c3r1", tw: "w-28", th: "h-4" },
				{ id: "sk-c3r2", tw: "w-44", th: "h-3.5" },
				{ id: "sk-c3r3", tw: "w-32", th: "h-3" },
				{ id: "sk-c3r4", tw: "w-20", th: "h-3.5" },
			],
		},
		{
			id: "sk-col4",
			w: "w-16",
			cards: [{ id: "sk-c4r1", tw: "w-40", th: "h-3" }],
		},
	];
	return (
		<div className="flex h-full gap-3 overflow-x-auto px-4 py-4">
			{cols.map((col) => (
				<div key={col.id} className="flex w-64 shrink-0 flex-col gap-2">
					{/* column header */}
					<div className="flex items-center gap-2 px-1">
						<Skeleton className={`h-3.5 ${col.w}`} />
						<Skeleton className="h-4 w-5 rounded-full" />
					</div>
					{/* cards */}
					{col.cards.map(({ id, tw, th }) => (
						<div
							key={id}
							className="rounded-xl border border-border/50 bg-card p-3.5 space-y-3"
						>
							<div className="flex items-center gap-2">
								<Skeleton className="size-4 rounded shrink-0" />
								<Skeleton className={`${th} ${tw}`} />
							</div>
							<div className="flex items-center justify-between">
								<Skeleton className="h-4 w-16 rounded-full" />
								<Skeleton className="size-5 rounded-full" />
							</div>
						</div>
					))}
				</div>
			))}
		</div>
	);
}

interface InteractionLayoutProps {
	projectId: string;
	interactionKey: string;
	title: string;
	description?: string | null;
	canCreate: boolean;
	canEdit: boolean;
	canManageViews: boolean;
	/** Gates New/Start Sprint (backlog context only) — sprints.write, a
	 * separate permission from canCreate (tasks.write): being able to
	 * create a task doesn't imply being able to create or start a sprint. */
	canManageSprints: boolean;
	onTaskClick?: (task: Task) => void;
	sprintId?: string | null;
	/** The view context — drives which API bucket is used for views */
	context: ViewsContext;
	/** Optional action buttons to show in the page header */
	headerActions?: ReactNode;
}

/**
 * Translates a column key + column_by field into the API options that list
 * that column's tasks: the server filters by group, so every column_by is
 * paginated per column.
 */
function buildColumnFilter(
	colKey: string,
	columnBy: string,
	baseOpts: ListTasksOptions,
): ListTasksOptions {
	const group = { groupBy: columnBy, groupKey: colKey };
	if (columnBy === "sprint") {
		// The column picks the sprint, so the view's own sprint scope must not
		// narrow it.
		return {
			...baseOpts,
			sprintId: undefined,
			sprintIds: undefined,
			...group,
		};
	}
	return { ...baseOpts, ...group };
}

/** The slice of each column query the layout reads. Returned through
 *  `useQueries`' `combine` so the array keeps its identity until a column's
 *  data or status really changes: a plain `useQueries()` result is a new
 *  array on every render, which made `tasks` — and everything derived from it
 *  (members, column definitions, pagination) — recompute on every render and
 *  re-render every card on the board. */
function combineColumnQueries(
	results: UseQueryResult<Awaited<ReturnType<typeof listAllTasks>>>[],
) {
	return results.map((q) => ({
		data: q.data,
		dataUpdatedAt: q.dataUpdatedAt,
		fetchStatus: q.fetchStatus,
	}));
}

/** `tasks` with those named in `order` in that order, in the places they held. */
function inOrder(tasks: Task[], order: string[]): Task[] {
	const byId = new Map(tasks.map((task) => [task.id, task]));
	const moved = order.flatMap((id) => byId.get(id) ?? []);
	const named = new Set(order);
	let next = 0;
	return tasks.map((task) => (named.has(task.id) ? moved[next++] : task));
}

export function InteractionLayout({
	projectId,
	interactionKey,
	title,
	description,
	canCreate,
	canEdit,
	canManageViews,
	canManageSprints,
	onTaskClick,
	sprintId,
	context,
	headerActions,
}: InteractionLayoutProps) {
	const { t } = useTranslation("projects");
	const qc = useQueryClient();
	const navigate = useNavigate();
	const router = useRouter({ warn: false });

	const { data: project } = useQuery(projectQueryOptions(projectId));
	const taskIdPrefix = project?.task_id_prefix ?? "";

	const { data: statuses = [] } = useQuery(taskStatusesQueryOptions(projectId));
	const { data: taskTypes = [] } = useQuery(taskTypesQueryOptions(projectId));

	// Seed default task type IDs are only needed for initial view config seeding.
	// Timeline seeds with Epics only; all other contexts seed with non-system types.
	const defaultPageTaskTypeIds = useMemo(() => {
		const defaultTypes =
			context === "timeline"
				? taskTypes.filter((tt) => tt.is_system && tt.name === "Epic")
				: taskTypes.filter((tt) => !tt.is_system);
		return defaultTypes.map((tt) => tt.id);
	}, [taskTypes, context]);
	const buildDefaultViewConfig = useCallback(
		(layout: ViewLayout, baseConfig?: ViewConfig): ViewConfig | undefined => {
			const next: ViewConfig = { ...(baseConfig ?? {}) };
			if (!next.column_by) {
				if (sprintId) next.column_by = "status";
				else if (context !== "timeline" && layout === "Table")
					next.column_by = "sprint";
			}
			if (next.filters === undefined) {
				const filters: NonNullable<ViewConfig["filters"]> = {};
				if (context === "timeline") {
					// Timeline: show only explicit epic-type task types
					if (defaultPageTaskTypeIds.length > 0) {
						const items: Record<string, boolean> = {};
						for (const id of defaultPageTaskTypeIds) items[id] = true;
						const taskTypesConfig: FilterConfig = { all: false, items };
						filters.task_types = taskTypesConfig;
					}
				} else {
					// All other contexts: use the "normal" virtual group
					const taskTypesConfig: FilterConfig = {
						all: false,
						items: { normal: { all: true } },
					};
					filters.task_types = taskTypesConfig;
				}
				if (sprintId) {
					const sprintsConfig: FilterConfig = {
						all: false,
						items: { [sprintId]: true },
					};
					filters.sprints = sprintsConfig;
				}
				if (Object.keys(filters).length > 0) {
					next.filters = filters;
				}
			}
			return Object.keys(next).length > 0 ? next : undefined;
		},
		[defaultPageTaskTypeIds, context, sprintId],
	);
	const { data: customFields = [], isSuccess: customFieldsLoaded } = useQuery(
		customFieldsQueryOptions(projectId),
	);

	const viewsQuery = useQuery(
		viewsByContextQueryOptions(projectId, context, sprintId),
	);

	const views = viewsQuery.data ?? [];

	const viewsQueryKey = viewsByContextQueryOptions(
		projectId,
		context,
		sprintId,
	).queryKey;

	const seedingRef = useRef(false);
	useEffect(() => {
		if (
			!viewsQuery.isSuccess ||
			views.length > 0 ||
			seedingRef.current ||
			taskTypes.length === 0
		)
			return;
		seedingRef.current = true;
		const seed =
			context === "sprint" && sprintId
				? Promise.all([
						createViewByContext(
							projectId,
							context,
							{
								name: "Board",
								view_type: "board",
								config: buildDefaultViewConfig("Board"),
							},
							sprintId,
						),
						createViewByContext(
							projectId,
							context,
							{
								name: "Table",
								view_type: "table",
								config: buildDefaultViewConfig("Table"),
							},
							sprintId,
						),
					])
				: context === "timeline"
					? createViewByContext(projectId, context, {
							name: "Gantt",
							view_type: "gantt",
							config: buildDefaultViewConfig("Gantt"),
						})
					: createViewByContext(projectId, context, {
							name: "Table",
							view_type: "table",
							config: buildDefaultViewConfig("Table"),
						});
		seed
			.then(() => qc.invalidateQueries({ queryKey: viewsQueryKey }))
			.catch(console.error);
	}, [
		buildDefaultViewConfig,
		viewsQuery.isSuccess,
		views.length,
		taskTypes.length,
		sprintId,
		context,
		projectId,
		qc,
		viewsQueryKey,
	]);

	const initializedFiltersRef = useRef<Set<string>>(new Set());
	useEffect(() => {
		if (!viewsQuery.isSuccess || defaultPageTaskTypeIds.length === 0) return;
		const uninitializedViews = views.filter(
			(view) =>
				view.layout !== "Plugin" &&
				view.layout !== "Note" &&
				!initializedFiltersRef.current.has(view.id) &&
				view.config?.filters === undefined,
		);
		if (uninitializedViews.length === 0) return;
		for (const view of uninitializedViews) {
			initializedFiltersRef.current.add(view.id);
		}
		Promise.all(
			uninitializedViews.map((view) => {
				const config = buildDefaultViewConfig(view.layout, view.config);
				if (!config) return Promise.resolve(view);
				// Per-user: default filters are derived from the current user's
				// preferences, so seed them into this user's override — never the
				// shared row (which would leak one user's defaults to everyone).
				return updateMyViewConfig(projectId, view.id, config);
			}),
		)
			.then(() => qc.invalidateQueries({ queryKey: viewsQueryKey }))
			.catch(console.error);
	}, [
		buildDefaultViewConfig,
		defaultPageTaskTypeIds.length,
		projectId,
		qc,
		views,
		viewsQuery.isSuccess,
		viewsQueryKey,
	]);

	const [previewConfig, setPreviewConfig] = useState<ViewConfig | undefined>(
		undefined,
	);
	const [preferredViewId, setPreferredViewId] = useState<string>(() => {
		try {
			return localStorage.getItem(`paca:active-view:${interactionKey}`) ?? "";
		} catch {
			return "";
		}
	});

	const activeView = views.find((v) => v.id === preferredViewId) ?? views[0];
	const activeViewId = activeView?.id ?? "";
	// A note view shows documents, not tasks: no task query runs for it.
	const isNoteView = activeView?.layout === "Note";
	// A calendar view loads the tasks of the days on screen itself, so none of
	// the task queries below run for it either.
	const isCalendarView = activeView?.layout === "Calendar";
	// The header element a note view's document renders its actions into.
	const [noteHeaderSlot, setNoteHeaderSlot] = useState<HTMLElement | null>(
		null,
	);

	// Plugin view registrations (for the "Add view" popover layout options)
	const { getRegistrations } = usePluginRegistry();
	const canAccessPlugin = usePluginAccess(projectId);
	const pluginViewRegistrations = getRegistrations("view").filter(
		(r) => !r.hidden && canAccessPlugin(r),
	);

	// If the active view is a plugin view, resolve its registration from config
	const activePluginView =
		activeView?.layout === "Plugin"
			? (pluginViewRegistrations.find(
					(r) =>
						r.pluginId === activeView.config?.plugin_manifest_id &&
						r.component === activeView.config?.plugin_component,
				) ?? null)
			: null;

	// BaseExtensionProps (api/ui/meta) for the active plugin view, if any —
	// every ViewExtensionProps component expects these alongside projectId.
	const activePluginViewBaseProps = usePluginBaseProps(
		activePluginView ?? undefined,
		projectId,
	);

	useEffect(() => {
		if (!activeViewId) return;
		try {
			localStorage.setItem(`paca:active-view:${interactionKey}`, activeViewId);
		} catch {
			/* ignore */
		}
	}, [activeViewId, interactionKey]);

	// biome-ignore lint/correctness/useExhaustiveDependencies: clear preview when switching views to prevent settings from bleeding across views
	useEffect(() => {
		setPreviewConfig(undefined);
	}, [activeViewId]);

	const [renameTarget, setRenameTarget] = useState<InteractionView | null>(
		null,
	);
	const [renameOpen, setRenameOpen] = useState(false);
	const [settingsOpen, setSettingsOpen] = useState(false);
	const activeViewConfig = previewConfig ?? activeView?.config;
	// The Gantt view draws "blocks" links as arrows unless the view hides them.
	const showGanttDependencies =
		activeView?.layout === "Gantt" &&
		activeViewConfig?.gantt_dependencies !== "hidden";
	const ganttLinksQuery = useQuery({
		...projectTaskLinksQueryOptions(projectId, "blocks"),
		enabled: !!projectId && showGanttDependencies,
	});
	// Creatable task types follow the active view's filter; if no filter is set,
	// all non-system types are available.  This lets views on any page control
	// which types can be created without hard-coding page-level rules.
	const creatableTaskTypes = useMemo(() => {
		const filterConfig = activeViewConfig?.filters?.task_types;
		if (filterConfig) {
			const resolvedIds = resolveTaskTypeFilter(filterConfig, taskTypes);
			if (resolvedIds.length > 0) {
				return taskTypes.filter((tt) => resolvedIds.includes(tt.id));
			}
		}
		return taskTypes.filter((tt) => !tt.is_system);
	}, [taskTypes, activeViewConfig?.filters?.task_types]);
	const isManualSort =
		!activeViewConfig?.sort_by ||
		activeViewConfig?.sort_by?.toLowerCase() === "manual";
	const [searchQuery, setSearchQuery] = useState("");
	// Debounced so search doesn't fire a request on every keystroke now that
	// it's a server-side query (needed for correct pagination — see colBaseOpts).
	const [debouncedSearchQuery, setDebouncedSearchQuery] = useState("");
	const debouncedSetSearchQuery = useDebouncedCallback(
		(q: string) => setDebouncedSearchQuery(q),
		300,
	);
	const [searchOpen, setSearchOpen] = useState(false);
	const searchRef = useRef<HTMLInputElement>(null);
	const [selectedTaskId, setSelectedTaskId] = useState<string | null>(() => {
		try {
			return new URL(window.location.href).searchParams.get("taskId");
		} catch {
			return null;
		}
	});

	// The open (active + planned) sprints: the groups when columns are by
	// sprint, and what Start Sprint checks for another active sprint. Further
	// pages load on demand via sprintsPagination.
	const openSprintsQuery = useInfiniteQuery(
		sprintsInfiniteQueryOptions(projectId, { status: ["active", "planned"] }),
	);
	const sprints = useMemo(
		() => openSprintsQuery.data?.pages.flatMap((p) => p.items) ?? [],
		[openSprintsQuery.data],
	);
	const sprintsPagination = useMemo(
		() => ({
			hasMore: !!openSprintsQuery.hasNextPage,
			isLoadingMore: openSprintsQuery.isFetchingNextPage,
			isError: openSprintsQuery.isFetchNextPageError,
			onLoadMore: () => void openSprintsQuery.fetchNextPage(),
		}),
		[
			openSprintsQuery.hasNextPage,
			openSprintsQuery.isFetchingNextPage,
			openSprintsQuery.isFetchNextPageError,
			openSprintsQuery.fetchNextPage,
		],
	);

	// Fetch Epic tasks for display in the epic field on task cards/rows.
	// Paginated 20-per-page (see epicTasksInfiniteQueryOptions) — every epic
	// picker app-wide (task detail, board/list-view cards & rows, the
	// right-click context menu) shares this single query and its
	// fetchNextPage/hasNextPage via the epicsPagination object below.
	const epicType = findEpicType(taskTypes);
	const {
		data: epicPages,
		fetchNextPage: fetchNextEpicsPage,
		hasNextPage: hasMoreEpics,
		isFetchingNextPage: isFetchingMoreEpics,
	} = useInfiniteQuery({
		...epicTasksInfiniteQueryOptions(projectId, epicType?.id ?? ""),
		enabled: !!epicType?.id,
	});
	const epicTasks = useMemo(
		() => epicPages?.pages.flatMap((page) => page.items) ?? [],
		[epicPages],
	);
	const epicsPagination: EpicsPagination = useMemo(
		() => ({
			hasMore: !!hasMoreEpics,
			isLoadingMore: isFetchingMoreEpics,
			onLoadMore: () => void fetchNextEpicsPage(),
		}),
		[hasMoreEpics, isFetchingMoreEpics, fetchNextEpicsPage],
	);

	const isRealView = !!activeViewId && !activeViewId.startsWith("__default-");
	const effectiveViewId = isManualSort && isRealView ? activeViewId : undefined;

	// Table and Timeline nest subtasks under their parents, so the top-level
	// list leaves them out (the Board stays flat and keeps them as cards).
	const subtaskViewKey = effectiveViewId ?? activeView?.id ?? "default";
	const excludeSubtasks =
		resolveSubtaskMode(activeViewConfig) !== "hidden" &&
		(activeView?.layout === "Table" || activeView?.layout === "Gantt");
	const hasExplicitFilterConfig = activeViewConfig?.filters !== undefined;
	const columnBy = activeViewConfig?.column_by ?? "status";

	// ── Quick filters ─────────────────────────────────────────────────────────
	// Assignee, type and status filters picked in the bar above the view. They
	// live in the URL, so a reload keeps them and a link reproduces the list,
	// and they narrow the view's saved filters without being written to it.
	const {
		assignee: assigneeParam,
		type: typeParam,
		status: statusParam,
		epic: epicParam,
		sprint: sprintParam,
		priority: priorityParam,
		tags: tagsParam,
		start: startParam,
		due: dueParam,
		points: pointsParam,
		cf: customParam,
	} = useSearch({ strict: false });
	const urlQuickFilters = useMemo(
		() =>
			quickFiltersFromSearch({
				assignee: assigneeParam,
				type: typeParam,
				status: statusParam,
				epic: epicParam,
				sprint: sprintParam,
				priority: priorityParam,
				tags: tagsParam,
				start: startParam,
				due: dueParam,
				points: pointsParam,
				cf: customParam,
			}),
		[
			assigneeParam,
			typeParam,
			statusParam,
			epicParam,
			sprintParam,
			priorityParam,
			tagsParam,
			startParam,
			dueParam,
			pointsParam,
			customParam,
		],
	);
	// The change is applied to the search params the router holds by then,
	// not to the filters of the last render: the navigation of an earlier
	// change may not have reached the page yet (it waits for the route to
	// load), and this one must not undo it.
	const updateQuickFilters = useStableCallback((update: QuickFilterUpdate) => {
		void navigate({
			to: ".",
			search: (prev) => ({
				...prev,
				...updateQuickFilterSearch(prev, update),
				// The open task is written to the address bar behind the router's
				// back (see syncTaskIdSearchParam), so it is restated here.
				taskId: selectedTaskId ?? undefined,
			}),
			replace: true,
			resetScroll: false,
		});
	});
	// Views without a task list (notes, plugins) have no bar, and a filter the
	// user cannot see or clear must not apply.
	const showQuickFilters =
		!!activeView && !isNoteView && activeView.layout !== "Plugin";
	// The types the view lists: what its own filter keeps, or the page's
	// default types when the view has no filters at all.
	const viewTaskTypeIds = useMemo(() => {
		if (!activeViewConfig?.filters) return defaultPageTaskTypeIds;
		if (!activeViewConfig.filters.task_types) return undefined;
		return resolveTaskTypeFilter(
			activeViewConfig.filters.task_types,
			taskTypes,
		);
	}, [activeViewConfig?.filters, defaultPageTaskTypeIds, taskTypes]);
	const viewStatusIds = useMemo(
		() =>
			activeViewConfig?.filters?.statuses
				? resolveFilterConfig(
						activeViewConfig.filters.statuses,
						statuses.map((s) => s.id),
					)
				: undefined,
		[activeViewConfig?.filters?.statuses, statuses],
	);
	// The bar offers only what the view lists, so it can narrow the view but
	// never widen it.
	const quickTaskTypeOptions = useMemo(
		() =>
			viewTaskTypeIds
				? taskTypes.filter((tt) => viewTaskTypeIds.includes(tt.id))
				: taskTypes,
		[taskTypes, viewTaskTypeIds],
	);
	const quickStatusOptions = useMemo(
		() =>
			(viewStatusIds
				? statuses.filter((s) => viewStatusIds.includes(s.id))
				: statuses
			)
				.slice()
				.sort((a, b) => a.position - b.position),
		[statuses, viewStatusIds],
	);
	// The fields the bar lists: the view's own choice, less the ones its
	// grouping or page makes pointless (see availableQuickFilterFields).
	const quickFieldKeys = useMemo(
		() =>
			availableQuickFilterFields(activeViewConfig?.quick_filters, {
				columnBy,
				context,
				customFieldKeys: customFieldsLoaded
					? customFields.map((cf) => cf.field_key)
					: undefined,
			}),
		[
			activeViewConfig?.quick_filters,
			columnBy,
			context,
			customFields,
			customFieldsLoaded,
		],
	);
	const quickFilters = useMemo((): QuickFilters => {
		if (!showQuickFilters) return EMPTY_QUICK_FILTERS;
		return visibleQuickFilters(
			{
				...urlQuickFilters,
				taskTypeIds: selectedAmong(
					urlQuickFilters.taskTypeIds,
					taskTypes.length > 0
						? quickTaskTypeOptions.map((tt) => tt.id)
						: undefined,
				),
				statusIds: selectedAmong(
					urlQuickFilters.statusIds,
					statuses.length > 0 ? quickStatusOptions.map((s) => s.id) : undefined,
				),
				// Epics load a page at a time, so a link's epic ids cannot be checked
				// against the full list; an unknown one simply matches no task.
			},
			quickFieldKeys,
		);
	}, [
		showQuickFilters,
		quickFieldKeys,
		urlQuickFilters,
		taskTypes.length,
		quickTaskTypeOptions,
		statuses.length,
		quickStatusOptions,
	]);
	// Views grouped by status hide the columns the view's status filter leaves
	// out; hand them the quick filter the same way.
	const viewsConfig = useMemo(
		() =>
			quickFilters.statusIds.length > 0
				? {
						...activeViewConfig,
						filters: {
							...activeViewConfig?.filters,
							statuses: filterConfigOf(quickFilters.statusIds),
						},
					}
				: activeViewConfig,
		[activeViewConfig, quickFilters.statusIds],
	);

	const apiFilters = useMemo(() => {
		let assignee_ids: string[] | undefined;
		let assignee_null: true | undefined;
		if (activeViewConfig?.filters?.assignees) {
			// The filter lists the chosen people explicitly (an "all" config
			// means no assignee filter), so there is no member list to expand.
			const resolved = resolveFilterConfig(
				activeViewConfig.filters.assignees,
				[],
			);
			const hasUnassigned = resolved.includes(UNASSIGNED_FILTER_ID);
			const memberIds = resolved.filter((id) => id !== UNASSIGNED_FILTER_ID);
			assignee_ids = memberIds.length > 0 ? memberIds : undefined;
			assignee_null = hasUnassigned || undefined;
		}
		// The quick filter replaces the view's assignee filter while on.
		if (quickFilters.assigneeIds.length > 0) {
			const memberIds = quickFilters.assigneeIds.filter(
				(id) => id !== UNASSIGNED_ASSIGNEE_ID,
			);
			assignee_ids = memberIds.length > 0 ? memberIds : undefined;
			assignee_null =
				quickFilters.assigneeIds.includes(UNASSIGNED_ASSIGNEE_ID) || undefined;
		}

		const quickEpicIds = quickFilters.epicIds.filter(
			(id) => id !== NO_EPIC_FILTER_ID,
		);

		const task_type_ids =
			quickFilters.taskTypeIds.length > 0
				? quickFilters.taskTypeIds
				: viewTaskTypeIds;

		const viewCustomFilters = resolveCustomFieldFilters(
			activeViewConfig?.filters?.custom_fields,
			customFields,
		);
		const quickCustomFilters = resolveCustomFieldFilters(
			quickFilters.custom,
			customFields,
		);
		// A quick filter on a custom field replaces the view's filter on that field.
		const custom_field_filters =
			viewCustomFilters || quickCustomFilters
				? { ...viewCustomFilters, ...quickCustomFilters }
				: undefined;

		let importance_ranges: { min: number; max: number }[] | undefined;
		// A quick filter on a field replaces the view's own filter on it.
		const importanceBuckets =
			quickFilters.priorities.length > 0
				? quickFilters.priorities.map(Number)
				: activeViewConfig?.filters?.importance;
		if (importanceBuckets && importanceBuckets.length > 0) {
			importance_ranges = importanceBuckets.map((bucket) =>
				getImportanceBucketBounds(bucket),
			);
		}

		const tags =
			quickFilters.tags.length > 0
				? quickFilters.tags
				: activeViewConfig?.filters?.tags &&
						activeViewConfig.filters.tags.length > 0
					? activeViewConfig.filters.tags
					: undefined;
		const startDate =
			quickFilters.startDate.after || quickFilters.startDate.before
				? quickFilters.startDate
				: activeViewConfig?.filters?.start_date;
		const dueDate =
			quickFilters.dueDate.after || quickFilters.dueDate.before
				? quickFilters.dueDate
				: activeViewConfig?.filters?.due_date;
		const storyPoints =
			quickFilters.storyPoints.min != null ||
			quickFilters.storyPoints.max != null
				? quickFilters.storyPoints
				: activeViewConfig?.filters?.story_points;
		const viewSprintIds =
			activeViewConfig?.filters !== undefined
				? activeViewConfig.filters.sprints
					? resolveFilterConfig(
							activeViewConfig.filters.sprints,
							sprints.map((s) => s.id),
						)
					: undefined
				: sprintId
					? [sprintId]
					: undefined;

		return {
			sprint_ids:
				quickFilters.sprintIds.length > 0
					? quickFilters.sprintIds
					: viewSprintIds,
			status_ids:
				quickFilters.statusIds.length > 0
					? quickFilters.statusIds
					: viewStatusIds,
			assignee_ids,
			assignee_null,
			epic_ids: quickEpicIds.length > 0 ? quickEpicIds : undefined,
			epic_null: quickFilters.epicIds.includes(NO_EPIC_FILTER_ID) || undefined,
			task_type_ids,
			custom_field_filters,
			start_date_after: startDate?.after,
			start_date_before: startDate?.before,
			due_date_after: dueDate?.after,
			due_date_before: dueDate?.before,
			story_points_min: storyPoints?.min,
			story_points_max: storyPoints?.max,
			importance_ranges,
			tags,
		};
	}, [
		activeViewConfig?.filters,
		quickFilters,
		viewTaskTypeIds,
		viewStatusIds,
		customFields,
		sprints,
		sprintId,
	]);
	// Column defs used to fetch tasks per column never depend on people (grouping
	// by assignee/reporter loads one filtered list and groups it client-side;
	// see peopleFromTasks below).
	const viewCtx: ViewContext = useMemo(
		() => ({ statuses, taskTypes, members: [], customFields, sprints }),
		[statuses, taskTypes, customFields, sprints],
	);

	// ── Per-column pagination ─────────────────────────────────────────────────
	// Initial page size: configured view setting wins; otherwise falls back to
	// the active layout's default (see PAGE_SIZE_DEFAULTS in view-utils.ts).
	// "Load more" batches use the separate configuredPageSize below.
	const configuredPageSize = activeViewConfig?.page_size;
	const configuredInitialPageSize = activeViewConfig?.initial_page_size;
	const initialColPageSize =
		configuredInitialPageSize ?? getDefaultInitialPageSize(activeView?.layout);

	// Base options for column queries (shared filters, excluding the dimension used for column grouping)
	const colBaseOpts = useMemo(
		(): ListTasksOptions => ({
			sprintId:
				context !== "timeline" && !hasExplicitFilterConfig
					? sprintId
					: undefined,
			sprintIds: apiFilters.sprint_ids,
			statusIds: columnBy !== "status" ? apiFilters.status_ids : undefined,
			assigneeIds:
				columnBy !== "assignee" ? apiFilters.assignee_ids : undefined,
			assigneeNull:
				columnBy !== "assignee" ? apiFilters.assignee_null : undefined,
			taskTypeIds: columnBy !== "type" ? apiFilters.task_type_ids : undefined,
			epicIds: apiFilters.epic_ids,
			epicNull: apiFilters.epic_null,
			excludeSubtasks: excludeSubtasks || undefined,
			pageSize: initialColPageSize,
			sumField: activeViewConfig?.field_sum,
			sortBy: activeViewConfig?.sort_by,
			viewId: effectiveViewId,
			search: debouncedSearchQuery || undefined,
			customFieldFilters: apiFilters.custom_field_filters,
			startDateAfter: apiFilters.start_date_after,
			startDateBefore: apiFilters.start_date_before,
			dueDateAfter: apiFilters.due_date_after,
			dueDateBefore: apiFilters.due_date_before,
			storyPointsMin: apiFilters.story_points_min,
			storyPointsMax: apiFilters.story_points_max,
			importanceRanges: apiFilters.importance_ranges,
			tags: apiFilters.tags,
		}),
		[
			context,
			hasExplicitFilterConfig,
			sprintId,
			apiFilters,
			columnBy,
			initialColPageSize,
			activeViewConfig?.field_sum,
			activeViewConfig?.sort_by,
			effectiveViewId,
			debouncedSearchQuery,
			excludeSubtasks,
		],
	);

	// Some column_bys have columns that come from the data (tags, assignees,
	// reporters, free-valued custom fields): the API lists them, narrowed by the
	// view's filters, instead of the client guessing from the tasks it loaded.
	// The Gantt view isn't paginated per column and keeps grouping what it loads.
	const needsApiColumns =
		hasApiColumns(columnBy, customFields) &&
		activeView?.layout !== "Gantt" &&
		!isNoteView &&
		!isCalendarView;
	const columnsFilterOpts = useMemo(() => {
		const {
			pageSize: _pageSize,
			sumField: _sumField,
			sortBy: _sortBy,
			viewId: _viewId,
			...filters
		} = colBaseOpts;
		return filters;
	}, [colBaseOpts]);
	const apiColumnsQuery = useQuery({
		queryKey: [
			"projects",
			projectId,
			"tasks",
			"columns",
			columnBy,
			columnsFilterOpts,
		],
		queryFn: () => listTaskColumns(projectId, columnBy, columnsFilterOpts),
		enabled: needsApiColumns && !viewsQuery.isLoading,
		staleTime: 15_000,
	});
	// A failed request must not leave the view loading forever: it falls back to
	// grouping the tasks it can load.
	const apiColumnsPending =
		needsApiColumns &&
		apiColumnsQuery.data === undefined &&
		!apiColumnsQuery.isError;
	const dynamicColumns = useMemo(
		() =>
			needsApiColumns
				? apiColumnsQuery.data?.columns.map(({ key, label }) => ({
						key,
						label,
					}))
				: undefined,
		[needsApiColumns, apiColumnsQuery.data],
	);
	const columnsTruncated = needsApiColumns && !!apiColumnsQuery.data?.truncated;
	const columnsCtx: ViewContext = useMemo(
		() => ({ ...viewCtx, dynamicColumns }),
		[viewCtx, dynamicColumns],
	);

	const fetchColumnDefs = useMemo(() => {
		if (activeView?.layout === "Gantt" || isCalendarView) return [];
		// Columns not listed (still loading, or the request failed): there is no
		// per-column query to run.
		if (needsApiColumns && !dynamicColumns) return [];
		return getColumnGroupDefs(columnBy, columnsCtx, t);
	}, [
		activeView?.layout,
		isCalendarView,
		needsApiColumns,
		dynamicColumns,
		columnBy,
		columnsCtx,
		t,
	]);

	// Guard: do not start column queries until views have finished loading.
	// Without this, queries fire before effectiveViewId is available, fetching
	// tasks without view_id and briefly rendering them in created_at order.
	const colQueriesEnabled =
		fetchColumnDefs.length > 0 &&
		!viewsQuery.isLoading &&
		activeView?.layout !== "Gantt" &&
		!isNoteView &&
		!isCalendarView;

	// Filters carried onto the children listed under an expanded parent row:
	// the view's own filters and sort, minus what scopes the top level.
	const childFilters = useMemo((): ChildTaskFilters => {
		const {
			sprintId: _sprintId,
			sprintIds: _sprintIds,
			taskTypeIds: _taskTypeIds,
			taskTypeNull: _taskTypeNull,
			sumField: _sumField,
			viewId: _viewId,
			pageSize: _pageSize,
			cursor: _cursor,
			parentTaskId: _parentTaskId,
			excludeSubtasks: _excludeSubtasks,
			// A row's subtasks are under its epic too; the row already matched.
			epicIds: _epicIds,
			epicNull: _epicNull,
			...rest
		} = colBaseOpts;
		return {
			...rest,
			// Grouping by status/assignee splits that dimension across groups, so
			// colBaseOpts omits it; children should still honour the user's filter.
			statusIds: apiFilters.status_ids,
			assigneeIds: apiFilters.assignee_ids,
			assigneeNull: apiFilters.assignee_null,
		};
	}, [colBaseOpts, apiFilters]);
	const childFiltersActive = useMemo(
		() =>
			Object.entries(childFilters).some(
				([k, v]) =>
					k !== "sortBy" &&
					v !== undefined &&
					v !== false &&
					!(Array.isArray(v) && v.length === 0),
			),
		[childFilters],
	);

	// Tracks per-column total visible count so WS refetches restore the same depth.
	const [colExpandedPageSizes, setColExpandedPageSizes] = useState<
		Record<string, number>
	>({});

	const columnQueries = useQueries({
		combine: combineColumnQueries,
		queries: colQueriesEnabled
			? fetchColumnDefs.map((col) => {
					const effectivePageSize =
						colExpandedPageSizes[col.key] ?? initialColPageSize;
					const colOpts = buildColumnFilter(col.key, columnBy, {
						...colBaseOpts,
						pageSize: effectivePageSize,
					});
					// pageSize is deliberately excluded from the queryKey: "load
					// more" (handleLoadMoreColumn) grows colExpandedPageSizes purely
					// so that a *future* refetch (a websocket-triggered invalidation,
					// window refocus, etc.) asks for the same depth the user has
					// already scrolled to — it fetches the next page itself directly
					// via listAllTasks, bypassing this query entirely. If pageSize
					// were part of the key, every such bump would register as a
					// brand-new query and eagerly trigger its OWN full background
					// refetch of the whole (growing) range in parallel — a second,
					// redundant fetch on top of the one load-more already made.
					// Chained across a fast scroll session (each one taking a full
					// network round trip) that queued up faster than each one could
					// resolve, which intermittently left `data` briefly undefined for
					// this column — enough to trip the `tasksLoading` skeleton gate
					// below and flash the whole board back to the loading state mid-
					// scroll, plus doubling backend load for no reason. Keeping the
					// key stable means growing colExpandedPageSizes never triggers an
					// implicit fetch — the next time this query naturally refetches
					// for any other reason, it picks up the current expanded
					// pageSize (colOpts is rebuilt fresh every render), so the
					// "same depth on refetch" behavior is preserved without the
					// eager duplicate work.
					const { pageSize: _keyPageSize, ...colOptsForKey } = colOpts;
					return {
						queryKey: [
							"projects",
							projectId,
							"tasks",
							"col",
							col.key,
							colOptsForKey,
						] as const,
						queryFn: () => listAllTasks(projectId, colOpts),
						staleTime: 15_000,
					};
				})
			: [],
	});

	// Fallback single query for non-supported column_by (importance, custom fields) or Gantt
	// Tracks total items to show so WS-triggered refetches restore the same depth.
	const [globalExpandedPageSize, setGlobalExpandedPageSize] = useState<
		number | null
	>(null);

	// Filter-only opts (no pageSize) — reference changes only when filters change,
	// not when the expanded page size grows via "view more".
	const fallbackBaseOpts = useMemo(
		() => ({
			sprintId:
				context !== "timeline" && !hasExplicitFilterConfig
					? sprintId
					: undefined,
			sprintIds: apiFilters.sprint_ids,
			statusIds: apiFilters.status_ids,
			assigneeIds: apiFilters.assignee_ids,
			assigneeNull: apiFilters.assignee_null,
			taskTypeIds: apiFilters.task_type_ids,
			epicIds: apiFilters.epic_ids,
			epicNull: apiFilters.epic_null,
			excludeSubtasks: excludeSubtasks || undefined,
			sortBy: activeViewConfig?.sort_by,
			viewId: effectiveViewId,
			search: debouncedSearchQuery || undefined,
			customFieldFilters: apiFilters.custom_field_filters,
			startDateAfter: apiFilters.start_date_after,
			startDateBefore: apiFilters.start_date_before,
			dueDateAfter: apiFilters.due_date_after,
			dueDateBefore: apiFilters.due_date_before,
			storyPointsMin: apiFilters.story_points_min,
			storyPointsMax: apiFilters.story_points_max,
			importanceRanges: apiFilters.importance_ranges,
			tags: apiFilters.tags,
		}),
		[
			context,
			hasExplicitFilterConfig,
			sprintId,
			apiFilters,
			activeViewConfig?.sort_by,
			effectiveViewId,
			debouncedSearchQuery,
			excludeSubtasks,
		],
	);

	// The calendar's filters: the view's, without the paging, sorting and
	// subtask nesting a grid of days has no use for.
	const calendarTaskFilters = useMemo((): ListTasksOptions => {
		const {
			sortBy: _sortBy,
			viewId: _viewId,
			excludeSubtasks: _excludeSubtasks,
			...filters
		} = fallbackBaseOpts;
		return filters;
	}, [fallbackBaseOpts]);

	const initialGlobalPageSize =
		configuredInitialPageSize ?? getDefaultInitialPageSize(activeView?.layout);
	const fallbackOpts = {
		...fallbackBaseOpts,
		pageSize: globalExpandedPageSize ?? initialGlobalPageSize,
	};
	const fallbackQueryOpts = allTasksQueryOptions(projectId, fallbackOpts);
	const fallbackQuery = useQuery({
		...fallbackQueryOpts,
		enabled:
			!colQueriesEnabled &&
			!viewsQuery.isLoading &&
			!apiColumnsPending &&
			!isNoteView &&
			!isCalendarView,
		// See the matching comment on the column queries above: "load more"
		// grows pageSize (and thus the queryKey), so keep showing the smaller
		// page's data while the larger one fetches instead of dropping to
		// undefined — scoped to pageSize-only key changes so a genuine
		// filter/sort/search change still shows the loading skeleton.
		placeholderData: keepPreviousDataOnPageSizeChangeOnly(fallbackOpts),
	});

	// Per-column load-more state
	const [colNextCursors, setColNextCursors] = useState<
		Record<string, string | null>
	>({});
	const [colExtraTasks, setColExtraTasks] = useState<Record<string, Task[]>>(
		{},
	);
	const [colLoadingMore, setColLoadingMore] = useState<Record<string, boolean>>(
		{},
	);
	// Mirrors colLoadingMore but reads/writes synchronously, unlike state. A
	// scroll-triggered "load more" (see board-view.tsx's onScroll handler) can
	// fire many times in the gap between calling setColLoadingMore(true) and
	// that update actually reaching this column's isLoadingMore prop — every
	// scroll tick in that window still sees the old colLoadingMore[colKey]
	// captured in its own render's closure, so state alone doesn't stop the
	// same page from being double-fetched. A ref is shared across every
	// render's closure, so the first call's synchronous write is visible to
	// the very next call regardless of whether a re-render has happened yet.
	const colLoadingMoreRef = useRef<Record<string, boolean>>({});
	// Tracks whether a column's last load-more attempt failed. board-view.tsx's
	// ColumnScrollArea auto-requests more pages on its own (no user scroll)
	// whenever a column's content doesn't yet fill its visible height — without
	// this flag, a failed fetch (network blip, 5xx) would still leave the
	// column under-filled, and that effect would immediately retry on every
	// subsequent render with no backoff, hammering the backend. Set on failure,
	// cleared on the next successful fetch; deliberately NOT checked by the
	// scroll-triggered handler, so a manual scroll (or the swimlane layout's
	// button) can still retry right away.
	const [colLoadMoreFailed, setColLoadMoreFailed] = useState<
		Record<string, boolean>
	>({});

	// Sync next cursors from initial column query results; reset extras once
	// each column's own base query has re-fetched at its expanded depth.
	const colDataUpdatedKey = columnQueries.map((q) => q.dataUpdatedAt).join(",");
	// biome-ignore lint/correctness/useExhaustiveDependencies: re-sync only when column query data changes
	useEffect(() => {
		if (!colQueriesEnabled) return;
		const updated: Record<string, string | null> = {};
		fetchColumnDefs.forEach((col, idx) => {
			const data = columnQueries[idx]?.data;
			if (data) updated[col.key] = data.next_cursor ?? null;
		});
		setColNextCursors(updated);
		// "Load more" bumps colExpandedPageSizes[col.key], which changes that
		// column's query to fetch the same expanded depth directly — once it
		// resolves, the base data already covers what the extras held, so the
		// extras are redundant and can be dropped. Dropping extras for every
		// column on *any* column's refetch (e.g. a WS-triggered invalidation
		// of an unrelated column) used to make already-loaded tasks flash out
		// of the list — and out from under an open task detail dialog — until
		// that column's own expanded refetch caught up. Only drop a column's
		// extras once its own base data has actually reached that depth —
		// or, if the true total has shrunk below that depth (a loaded task
		// got deleted or moved out of the column/filter), once the base
		// query reports there's nothing left to fetch (`next_cursor: null`),
		// since that response is authoritative even though it's shorter than
		// expected. Without the second condition, a permanently-shrunk total
		// would never satisfy the length check, leaving deleted/moved tasks
		// stuck as unclearable ghosts in colExtraTasks indefinitely.
		setColExtraTasks((prev) => {
			let changed = false;
			const next = { ...prev };
			for (const [key, extras] of Object.entries(prev)) {
				if (extras.length === 0) continue;
				const idx = fetchColumnDefs.findIndex((col) => col.key === key);
				const data = idx >= 0 ? columnQueries[idx]?.data : undefined;
				const expectedDepth = colExpandedPageSizes[key] ?? initialColPageSize;
				if (shouldClearColumnExtras(data, expectedDepth)) {
					delete next[key];
					changed = true;
				}
			}
			return changed ? next : prev;
		});
	}, [colDataUpdatedKey, colQueriesEnabled]);

	// colBaseOpts is a useMemo, but an upstream dependency (e.g. apiFilters,
	// which depends on customFields/sprints — queries the task detail modal
	// re-observes on open, both without an explicit staleTime) can recompute
	// to a *new object* with the *same values* once that background refetch
	// resolves. Comparing colBaseOpts by reference treated that as "filters
	// changed" and wiped the "load more" depth back to the initial page size
	// — confirmed via a network capture showing the resulting request had
	// every filter field unchanged, only a reverted page_size. Compare by
	// value instead, so only a genuine filter/sort/search change resets it.
	const colBaseOptsKey = useMemo(
		() => JSON.stringify(colBaseOpts),
		[colBaseOpts],
	);
	// colBaseOptsKey is a value-equality fingerprint of colBaseOpts, kept in
	// the dep array purely to control *when* this effect re-runs even though
	// the body doesn't read it.
	// biome-ignore lint/correctness/useExhaustiveDependencies: reset only when the *value* of colBaseOpts changes
	useEffect(() => {
		setColExpandedPageSizes({});
	}, [colBaseOptsKey]);

	const handleLoadMoreColumn = useCallback(
		async (colKey: string) => {
			if (colLoadingMoreRef.current[colKey]) return;
			const cursor = colNextCursors[colKey];
			if (!cursor) return;
			const colOpts = buildColumnFilter(colKey, columnBy, {
				...colBaseOpts,
				pageSize: configuredPageSize ?? getDefaultPageSize(activeView?.layout),
				cursor,
			});
			colLoadingMoreRef.current[colKey] = true;
			setColLoadingMore((prev) => ({ ...prev, [colKey]: true }));
			try {
				const result = await listAllTasks(projectId, colOpts);
				setColExtraTasks((prev) => ({
					...prev,
					[colKey]: [...(prev[colKey] ?? []), ...result.items],
				}));
				setColNextCursors((prev) => ({
					...prev,
					[colKey]: result.next_cursor ?? null,
				}));
				// Grow the effective page size so the next WS-triggered refetch
				// returns the same number of items currently visible.
				setColExpandedPageSizes((prev) => ({
					...prev,
					[colKey]: (prev[colKey] ?? initialColPageSize) + result.items.length,
				}));
				// A response with no items yet a non-null next_cursor makes no
				// progress — without treating that like a failure here, a column
				// stuck in that state would retry every render with no backoff,
				// since ColumnScrollArea's auto-fill effect only backs off when
				// lastLoadMoreFailed is set.
				const stalled =
					result.items.length === 0 && Boolean(result.next_cursor);
				setColLoadMoreFailed((prev) =>
					Boolean(prev[colKey]) === stalled
						? prev
						: { ...prev, [colKey]: stalled },
				);
			} catch (error) {
				// Caught here (rather than left to reject) so every caller —
				// ColumnScrollArea's auto-fill effect, the scroll handler, and the
				// swimlane layout's button — can fire-and-forget onLoadMore()
				// without each needing its own unhandled-rejection handling.
				console.error(error);
				setColLoadMoreFailed((prev) => ({ ...prev, [colKey]: true }));
			} finally {
				colLoadingMoreRef.current[colKey] = false;
				setColLoadingMore((prev) => ({ ...prev, [colKey]: false }));
			}
		},
		[
			colNextCursors,
			columnBy,
			colBaseOpts,
			projectId,
			initialColPageSize,
			configuredPageSize,
			activeView?.layout,
		],
	);

	// Global load-more (Gantt / non-column views)
	const [globalNextCursor, setGlobalNextCursor] = useState<string | null>(null);
	const [globalExtraTasks, setGlobalExtraTasks] = useState<Task[]>([]);
	const [globalLoadingMore, setGlobalLoadingMore] = useState(false);

	useEffect(() => {
		if (colQueriesEnabled) return;
		setGlobalNextCursor(fallbackQuery.data?.next_cursor ?? null);
		setGlobalExtraTasks([]);
	}, [colQueriesEnabled, fallbackQuery.data?.next_cursor]);

	// Compare by value, not reference (see colBaseOptsKey above): an upstream
	// dependency can recompute fallbackBaseOpts to a new object with identical
	// values after a background refetch (e.g. on tab refocus), which must not
	// wipe the "load more" depth back to the first page.
	const fallbackBaseOptsKey = useMemo(
		() => JSON.stringify(fallbackBaseOpts),
		[fallbackBaseOpts],
	);
	// biome-ignore lint/correctness/useExhaustiveDependencies: reset only when the *value* of fallbackBaseOpts or the layout page size changes
	useEffect(() => {
		setGlobalExpandedPageSize(null);
	}, [fallbackBaseOptsKey, initialGlobalPageSize]);

	const handleLoadMoreGlobal = useCallback(async () => {
		if (globalLoadingMore) return;
		if (!globalNextCursor) return;
		setGlobalLoadingMore(true);
		try {
			const result = await listAllTasks(projectId, {
				...fallbackBaseOpts,
				pageSize: configuredPageSize ?? getDefaultPageSize(activeView?.layout),
				cursor: globalNextCursor,
			});
			setGlobalExtraTasks((prev) => [...prev, ...result.items]);
			setGlobalNextCursor(result.next_cursor ?? null);
			// Grow the effective page size so the next WS-triggered refetch
			// returns the same number of items currently visible.
			setGlobalExpandedPageSize(
				(prev) => (prev ?? initialGlobalPageSize) + result.items.length,
			);
		} finally {
			setGlobalLoadingMore(false);
		}
	}, [
		globalNextCursor,
		projectId,
		fallbackBaseOpts,
		globalLoadingMore,
		initialGlobalPageSize,
		configuredPageSize,
		activeView?.layout,
	]);

	// The sprint scope of what was asked for. None when the columns are the
	// sprints: each column then asks for its own.
	const sprintScope = useMemo(() => {
		if (!colQueriesEnabled) return fallbackBaseOpts;
		return columnBy === "sprint" ? {} : colBaseOpts;
	}, [colQueriesEnabled, columnBy, colBaseOpts, fallbackBaseOpts]);

	// Rows loaded by "load more" live in state, not in the query cache: apply
	// this client's own changes to them too.
	const colExtraTasksRef = useRef(colExtraTasks);
	colExtraTasksRef.current = colExtraTasks;
	useEffect(
		() =>
			onTaskRowsPatched((changedProjectId, patch) => {
				if (changedProjectId !== projectId) return;
				adjustColumnTotals(qc, projectId, patch, {
					// A task leaving the view's sprints leaves its column too.
					columnsOf: (task) =>
						inSprintScope(task, sprintScope)
							? getTaskColumnKeys(task, columnBy, viewCtx)
							: [],
					sumField: activeViewConfig?.field_sum,
					extraRows: Object.values(colExtraTasksRef.current).flat(),
				});
				setColExtraTasks((prev) =>
					Object.fromEntries(
						Object.entries(prev).map(([key, rows]) => [key, patch(rows)]),
					),
				);
				setGlobalExtraTasks(patch);
			}),
		[
			projectId,
			qc,
			columnBy,
			viewCtx,
			activeViewConfig?.field_sum,
			sprintScope,
		],
	);

	// The order a drag left a group in, while it is being saved.
	const [pendingOrder, setPendingOrder] = useState<string[] | null>(null);

	const loadedTasks = useMemo(() => {
		if (colQueriesEnabled) {
			const base = columnQueries.flatMap((q) => q.data?.items ?? []);
			const extra = Object.values(colExtraTasks).flat();
			const seen = new Set<string>();
			return [...base, ...extra].filter((t) => {
				if (seen.has(t.id)) return false;
				seen.add(t.id);
				return true;
			});
		}
		// Deduplicate by task ID: when globalExpandedPageSize changes and triggers
		// a refetch, fallbackQuery.data.items and globalExtraTasks can momentarily
		// overlap, producing duplicate keys that corrupt React's DOM ordering.
		const combined = [
			...(fallbackQuery.data?.items ?? []),
			...globalExtraTasks,
		];
		const seen = new Set<string>();
		return combined.filter((t) => {
			if (seen.has(t.id)) return false;
			seen.add(t.id);
			return true;
		});
	}, [
		colQueriesEnabled,
		columnQueries,
		colExtraTasks,
		fallbackQuery.data,
		globalExtraTasks,
	]);
	const tasks = useMemo(() => {
		const shown = loadedTasks.filter((t) => inSprintScope(t, sprintScope));
		return pendingOrder ? inOrder(shown, pendingOrder) : shown;
	}, [loadedTasks, sprintScope, pendingOrder]);

	// "Group by assignee/reporter" offers a column per person who has tasks in
	// the loaded view — taken from the people the task list embeds — instead of
	// one per project member.
	const { assignees: members, reporters } = useMemo(
		() => peopleFromTasks(tasks),
		[tasks],
	);

	// Epics referenced by tasks currently on screen but not yet among the
	// paginated epicTasks pages (the picker loads 20 at a time — a task's
	// epic may sort past that window even though it hasn't been "loaded
	// more" by anyone). Fetch those specific epics directly so the epic
	// badge on cards/rows resolves instead of silently rendering as unset.
	const loadedEpicIds = useMemo(
		() => new Set(epicTasks.map((e) => e.id)),
		[epicTasks],
	);
	const missingEpicIds = useMemo(() => {
		// Once every epic page has been loaded, any parent_task_id that's
		// still absent from loadedEpicIds is guaranteed to be a non-epic
		// parent (story/task nesting) rather than an unpaginated epic — skip
		// fetching it. This keeps the direct-fetch fallback scoped to the
		// (typically brief) window before pagination catches up, instead of
		// firing for every non-epic parent on every board/list render.
		if (!hasMoreEpics) return [];
		const ids = new Set<string>();
		for (const task of tasks) {
			if (task.parent_task_id && !loadedEpicIds.has(task.parent_task_id)) {
				ids.add(task.parent_task_id);
			}
		}
		return Array.from(ids);
	}, [tasks, loadedEpicIds, hasMoreEpics]);
	// `combine` gives the filtered result structural-sharing/memoization
	// across renders (plain useQueries() returns a new array every render,
	// which would otherwise defeat displayEpics' useMemo below).
	const missingEpics = useQueries({
		queries: missingEpicIds.map((epicId) => ({
			...taskQueryOptions(projectId, epicId),
			enabled: !!epicType?.id,
		})),
		combine: (results) =>
			// parent_task_id also links non-epic parents (story/task nesting), so
			// only fold fetched tasks in here when they're actually Epic-typed —
			// otherwise a task's non-epic parent could render as its "epic".
			results
				.map((r) => r.data)
				.filter(
					(task): task is Task => !!task && task.task_type_id === epicType?.id,
				),
	});
	const displayEpics = useMemo(
		() =>
			missingEpics.length > 0 ? [...epicTasks, ...missingEpics] : epicTasks,
		[epicTasks, missingEpics],
	);

	// A column's queryKey changes every time its page size grows ("load
	// more" bumps colExpandedPageSizes), which makes React Query treat it as
	// a brand-new query — `isLoading` (isPending && isFetching) is true for
	// that key until it resolves, even though `placeholderData` is already
	// showing the previous page's tasks. Driving the full-list skeleton off
	// `isLoading` therefore replaced the whole list with a skeleton on every
	// "load more" and every background refetch of an expanded column. Check
	// for the absence of data instead, and once the current view/filter scope
	// has loaded, don't tear down the mounted board/list when a new column
	// starts fetching (e.g. a task edit introducing a new tag/assignee column
	// or loading more sprint columns), which would reset scroll to top-left.
	const colScopeKey = `${activeViewId}|${columnBy}|${colBaseOptsKey}`;
	const [loadedColScopeKey, setLoadedColScopeKey] = useState<string | null>(
		null,
	);
	const colQueriesLoading = colQueriesEnabled
		? areColumnQueriesLoading(columnQueries, loadedColScopeKey === colScopeKey)
		: false;
	const hasFinishedCurrentColScope =
		colQueriesEnabled &&
		columnQueries.length > 0 &&
		!columnQueries.some(
			(q) => q.data === undefined && q.fetchStatus !== "idle",
		) &&
		columnQueries.some((q) => q.data !== undefined);
	useEffect(() => {
		if (hasFinishedCurrentColScope && loadedColScopeKey !== colScopeKey) {
			setLoadedColScopeKey(colScopeKey);
		}
	}, [hasFinishedCurrentColScope, loadedColScopeKey, colScopeKey]);

	const tasksLoading =
		viewsQuery.isLoading ||
		apiColumnsPending ||
		(colQueriesEnabled
			? colQueriesLoading
			: fallbackQuery.data === undefined &&
				fallbackQuery.fetchStatus !== "idle");

	// Per-column pagination props for views
	const columnPagination = useMemo(() => {
		if (!colQueriesEnabled)
			return {} as Record<
				string,
				{
					hasMore: boolean;
					isLoadingMore: boolean;
					onLoadMore: () => void;
					totalCount?: number;
					fieldSum?: number;
					lastLoadMoreFailed?: boolean;
				}
			>;
		const result: Record<
			string,
			{
				hasMore: boolean;
				isLoadingMore: boolean;
				onLoadMore: () => void;
				totalCount?: number;
				fieldSum?: number;
				lastLoadMoreFailed?: boolean;
			}
		> = {};
		for (let i = 0; i < fetchColumnDefs.length; i++) {
			const col = fetchColumnDefs[i];
			const apiFieldSum = columnQueries[i]?.data?.field_sum;
			result[col.key] = {
				hasMore: Boolean(colNextCursors[col.key]),
				isLoadingMore: Boolean(colLoadingMore[col.key]),
				onLoadMore: () => handleLoadMoreColumn(col.key),
				totalCount: columnQueries[i]?.data?.total_count,
				fieldSum: apiFieldSum != null ? apiFieldSum : undefined,
				lastLoadMoreFailed: Boolean(colLoadMoreFailed[col.key]),
			};
		}
		return result;
	}, [
		colQueriesEnabled,
		fetchColumnDefs,
		colNextCursors,
		colLoadingMore,
		colLoadMoreFailed,
		handleLoadMoreColumn,
		columnQueries,
	]);

	const globalPagination = useMemo(
		() => ({
			hasMore: Boolean(globalNextCursor),
			isLoadingMore: globalLoadingMore,
			onLoadMore: handleLoadMoreGlobal,
		}),
		[globalNextCursor, globalLoadingMore, handleLoadMoreGlobal],
	);

	const tasksListQueryKey = useMemo(
		() => ["projects", projectId, "tasks"],
		[projectId],
	);

	// `tasks` is the paginated/grouped list currently loaded for the active
	// view, so it can transiently stop containing the selected task even
	// while the detail modal is open — e.g. the per-column "load more" extras
	// are cleared on every background refetch (see the colExtraTasks reset
	// effect below) before the expanded page is re-fetched. If `selectedTask`
	// tracked `tasks` directly, that gap would flip `open` to false and the
	// modal would flash closed. Cache the last resolved task per id so the
	// modal stays open (backed by its own fresh-task query) across such gaps,
	// and only clears when the selection itself changes.
	const lastSelectedTaskRef = useRef<Task | null>(null);
	// A task opened via a direct `?taskId=` URL (deep link, bookmark, share)
	// may not be among the currently loaded/filtered `tasks` at all — e.g. the
	// backlog view only paginates a page at a time, or the task doesn't match
	// the active view's filters. Fetch it by id directly so the dialog can
	// still open; this shares its query key with the mutations below, so it
	// stays in sync with edits made elsewhere. Only enabled when the task
	// isn't already resolvable from `tasks` — the common case of clicking a
	// task that's already loaded needs no extra request.
	const selectedTaskInList =
		!!selectedTaskId && tasks.some((t) => t.id === selectedTaskId);
	const selectedTaskDirectQuery = useQuery({
		...taskQueryOptions(projectId, selectedTaskId ?? ""),
		enabled: !!selectedTaskId && !selectedTaskInList,
		// A confirmed 404 is never worth retrying — fail fast so the `?taskId=`
		// cleanup below runs promptly. Any other error (network, 5xx) keeps the
		// default bounded retry, since those are transient and a valid deep
		// link shouldn't be abandoned after a single blip.
		retry: (failureCount, error) =>
			!isTaskNotFoundError(error) && failureCount < 3,
	});
	const selectedTask = useMemo(() => {
		const { resolved, nextLastKnown } = resolveSelectedTask(
			tasks,
			selectedTaskId,
			lastSelectedTaskRef.current,
		);
		const directFetched =
			selectedTaskId && selectedTaskDirectQuery.data?.id === selectedTaskId
				? selectedTaskDirectQuery.data
				: null;
		const final = resolved ?? directFetched;
		lastSelectedTaskRef.current = final ?? nextLastKnown;
		return final;
	}, [selectedTaskId, tasks, selectedTaskDirectQuery.data]);

	// A selected id that's absent from the loaded list and the API has
	// authoritatively confirmed (404 TASK_NOT_FOUND) doesn't exist — deleted,
	// moved to another project, or a mistyped id — can never resolve to a
	// task. Without this, a broken `?taskId=` deep link leaves the param in
	// the URL forever with no dialog and no feedback. Deliberately scoped to
	// TASK_NOT_FOUND rather than any query error: a transient network/5xx
	// failure says nothing about whether the task exists, so it must not
	// wipe out an otherwise-valid deep link.
	const selectedTaskConfirmedMissing =
		selectedTaskDirectQuery.isError &&
		isTaskNotFoundError(selectedTaskDirectQuery.error);
	useEffect(() => {
		if (!selectedTaskId || !selectedTaskConfirmedMissing) return;
		if (tasks.some((t) => t.id === selectedTaskId)) return;
		setSelectedTaskId(null);
		syncTaskIdSearchParam(null, router?.history);
	}, [selectedTaskId, selectedTaskConfirmedMissing, tasks, router]);

	const handleTaskClick = (task: Task) => {
		setSelectedTaskId(task.id);
		onTaskClick?.(task);
		syncTaskIdSearchParam(task.id, router?.history);
	};

	// The save of a task's move still in flight: a drop's position is written
	// only once the move itself has been.
	const movesRef = useRef(new Map<string, Promise<unknown>>());
	const trackMove = useCallback((taskId: string, saving: Promise<unknown>) => {
		movesRef.current.set(taskId, saving);
		const forget = () => {
			if (movesRef.current.get(taskId) === saving) {
				movesRef.current.delete(taskId);
			}
		};
		void saving.then(forget, forget);
	}, []);

	const updateStatusMutation = useMutation({
		meta: { success: "updated", subject: "task" },
		// Send only status_id: the PATCH writes just the submitted fields, so
		// echoing back sprint_id from a possibly stale cached task could
		// overwrite a concurrent sprint change.
		mutationFn: ({ taskId, statusId }: { taskId: string; statusId: string }) =>
			saveTaskOptimistically(
				qc,
				projectId,
				taskId,
				{ status_id: statusId },
				() => updateTask(projectId, taskId, { status_id: statusId }),
			),
		onSuccess: () => {
			qc.invalidateQueries({ queryKey: tasksListQueryKey });
			// Status changes affect a sprint's incomplete-task count (surfaced in
			// the Complete Sprint dialog's move-to-sprint suggestion).
			qc.invalidateQueries({ queryKey: ["projects", projectId, "sprints"] });
		},
	});

	const handleStatusChange = useCallback(
		(taskId: string, newStatusId: string) => {
			// A failure is reported by the mutation cache's own toast.
			const saving = updateStatusMutation.mutateAsync({
				taskId,
				statusId: newStatusId,
			});
			trackMove(taskId, saving);
			saving.catch(() => {});
		},
		[updateStatusMutation, trackMove],
	);

	const createTaskMutation = useMutation({
		meta: { success: "created", subject: "task" },
		mutationFn: async (payload: {
			title: string;
			statusId: string;
			taskTypeId?: string | null;
			extraFields?: TaskFieldUpdate;
		}) => {
			// sprint_id: prefer explicit extraFields.sprint_id, else fall back to route sprint param
			const sprintIdForTask =
				payload.extraFields?.sprint_id !== undefined
					? payload.extraFields.sprint_id
					: (sprintId ?? null);
			// Dates go with the create (a task added on a Calendar day), so the
			// task never shows up undated in between.
			const {
				sprint_id: _sid,
				start_date,
				due_date,
				...remainingFields
			} = payload.extraFields ?? {};
			const task = await createTask(projectId, {
				title: payload.title,
				status_id: payload.statusId || undefined,
				sprint_id: sprintIdForTask,
				task_type_id: payload.taskTypeId ?? null,
				start_date,
				due_date,
			});
			// Apply remaining extraFields (sprint_id and the dates went with the create)
			if (Object.keys(remainingFields).length > 0) {
				return updateTask(projectId, task.id, remainingFields);
			}
			return task;
		},
		onSuccess: () => {
			qc.invalidateQueries({ queryKey: tasksListQueryKey });
			// A newly created (non-done) task changes its sprint's incomplete-task
			// count (surfaced in the Complete Sprint dialog's move-to-sprint
			// suggestion), so refresh the sprint-scoped queries too.
			qc.invalidateQueries({ queryKey: ["projects", projectId, "sprints"] });
		},
	});

	const handleCreateTask = async (
		statusId: string,
		title: string,
		taskTypeId?: string | null,
		extraFields?: TaskFieldUpdate,
	) => {
		// Fall back to the first available creatable type when none is specified.
		// The creatableTaskTypes list is already filtered by the active view config,
		// so this naturally handles Epic-only views (e.g. Timeline).
		const effectiveTaskTypeId = taskTypeId ?? creatableTaskTypes[0]?.id ?? null;
		await createTaskMutation.mutateAsync({
			title,
			statusId,
			taskTypeId: effectiveTaskTypeId,
			extraFields,
		});
	};

	const handleReorderTask = useCallback(
		(groupKey: string, taskId: string, newIndex: number) => {
			if (!effectiveViewId) return;
			const groupTasks = tasks.filter((t) =>
				getTaskColumnKeys(t, columnBy, viewCtx).includes(groupKey),
			);
			// Dragging one of several selected tasks takes the others along:
			// those being moved here, and those already in the group.
			const selected = canEdit ? selectionIncluding(taskId) : null;
			const movingIds = new Set([taskId]);
			for (const { id } of selected ?? []) {
				if (movesRef.current.has(id) || groupTasks.some((t) => t.id === id)) {
					movingIds.add(id);
				}
			}
			// In the order they are on screen.
			const moving = tasks.filter((t) => movingIds.has(t.id));
			if (!moving.some((t) => t.id === taskId)) return;

			// `newIndex` counts the group without the dragged task only: find
			// the first task after the drop that stays where it is.
			const after = groupTasks
				.filter((t) => t.id !== taskId)
				.slice(newIndex)
				.find((t) => !movingIds.has(t.id));
			const rest = groupTasks.filter((t) => !movingIds.has(t.id));
			const at = after ? rest.indexOf(after) : rest.length;
			const reordered = [...rest];
			reordered.splice(at, 0, ...moving);

			// ── Virtual positions for unpositioned tasks ───────────────────────
			// Null-positioned tasks are ordered by created_at at the bottom of the
			// sorted list.  To compute correct midpoints when the drag lands next
			// to one of them, we assign each a virtual position that evenly fills
			// the range (lastPositionedValue, POSITION_MAX).  The virtual positions
			// are ordered by the tasks' slots in `reordered` (= their created_at
			// order, since only `taskId` was moved).
			const nullNonMoved = rest.filter((t) => t.view_position == null);
			const lastExplicit = rest
				.filter((t) => t.view_position != null)
				.reduce((max, t) => Math.max(max, t.view_position as number), 0);
			const virtualPosMap = new Map<string, number>();
			nullNonMoved.forEach((t, i) => {
				virtualPosMap.set(
					t.id,
					lastExplicit +
						((POSITION_MAX - lastExplicit) * (i + 1)) /
							(nullNonMoved.length + 1),
				);
			});
			const effectivePos = (t: Task): number =>
				t.view_position ?? virtualPosMap.get(t.id) ?? POSITION_MAX / 2;

			// ── Spread the moved tasks between their new neighbours ────────────
			// With no neighbour on a side, the end of the range stands in for it.
			const prevTask = rest[at - 1];
			const nextTask = rest[at];
			const prev = prevTask ? effectivePos(prevTask) : 0;
			const next = nextTask ? effectivePos(nextTask) : POSITION_MAX;
			const step = (next - prev) / (moving.length + 1);

			// ── Build update list ──────────────────────────────────────────────
			// If the drag landed next to at least one null-positioned task, also
			// materialise all null tasks so their DB positions match the order the
			// user established (otherwise they revert to created_at on re-render).
			const updates: Array<{ id: string; pos: number }> = moving.map(
				(t, i) => ({ id: t.id, pos: prev + step * (i + 1) }),
			);
			if (
				(prevTask && prevTask.view_position == null) ||
				(nextTask && nextTask.view_position == null)
			) {
				for (const [id, pos] of virtualPosMap.entries()) {
					updates.push({ id, pos });
				}
			}

			const bulkItems = updates.map((u) => ({
				task_id: u.id,
				position: u.pos,
				group_key: groupKey,
			}));
			// Show the new order at once; the server's replaces it below.
			const order = reordered.map((t) => t.id);
			setPendingOrder(order);
			const change = beginTaskChange(
				qc,
				projectId,
				new Map(updates.map((u) => [u.id, { view_position: u.pos }])),
			);
			const moves = [...movingIds].map((id) => ({
				id,
				saving: movesRef.current.get(id),
			}));
			const save = async () => {
				try {
					// A refused move reports itself, and leaves no position to save.
					const refused = new Set<string>();
					await Promise.all(
						moves.map(({ id, saving }) =>
							saving?.then(
								() => {},
								() => {
									refused.add(id);
								},
							),
						),
					);
					if (refused.size === movingIds.size) {
						// Nothing is saved: the neighbours' positions go back too.
						change.rollback();
						return;
					}
					if (refused.size > 0) change.rollback([...refused]);
					try {
						await bulkMoveViewTaskPositions(
							projectId,
							effectiveViewId,
							bulkItems.filter((i) => !refused.has(i.task_id)),
						);
					} catch (err) {
						change.rollback();
						console.error(err);
						notifyError(err);
						return;
					}
					change.commit([]);
					await qc.invalidateQueries({ queryKey: tasksListQueryKey });
				} finally {
					setPendingOrder((current) => (current === order ? null : current));
				}
			};
			void save();
		},
		[
			effectiveViewId,
			tasks,
			projectId,
			qc,
			columnBy,
			viewCtx,
			tasksListQueryKey,
			canEdit,
		],
	);

	// A bulk change is a move too, for each task it updates.
	const trackBulkMove = useStableCallback(
		(targets: Task[], saved: Promise<Task[]>) => {
			const updated = saved.then((list) => new Set(list.map((t) => t.id)));
			for (const { id } of targets) {
				trackMove(
					id,
					updated.then((ids) => {
						if (!ids.has(id)) throw new Error("task not updated");
					}),
				);
			}
		},
	);

	const handleMoveToColumn = useCallback(
		(taskId: string, update: TaskFieldUpdate) => {
			const saving = saveTaskOptimistically(qc, projectId, taskId, update, () =>
				updateTask(projectId, taskId, update),
			);
			trackMove(taskId, saving);
			saving
				.then(() => {
					notifyTaskUpdated();
					qc.invalidateQueries({ queryKey: tasksListQueryKey });
					// Moving a task between status/sprint columns affects a sprint's
					// incomplete-task count (surfaced in the Complete Sprint dialog's
					// move-to-sprint suggestion), so refresh the sprint-scoped queries too.
					return qc.invalidateQueries({
						queryKey: ["projects", projectId, "sprints"],
					});
				})
				.catch((err: unknown) => {
					// A bare promise, so the mutation cache's global toast never
					// sees it: without this a refused move (a task still blocked
					// by an open one, say) looks like a drag that did nothing.
					console.error(err);
					notifyError(err);
				});
		},
		[projectId, qc, tasksListQueryKey, trackMove],
	);

	// Gantt and Calendar: saves the dates of a dragged task. Unlike a column
	// move it resolves or rejects, so the view can drop its optimistic dates
	// and offer an undo.
	const handleRescheduleTask = useCallback(
		async (taskId: string, update: DateUpdate) => {
			const updatedTask = await saveTaskOptimistically(
				qc,
				projectId,
				taskId,
				update,
				() => updateTask(projectId, taskId, update),
			);
			void qc.invalidateQueries({ queryKey: tasksListQueryKey });
			return updatedTask;
		},
		[projectId, qc, tasksListQueryKey],
	);

	// ── Delete task (Mod+Backspace shortcut / context menu) ─────────────────
	const [deleteConfirmTask, setDeleteConfirmTask] = useState<Task | null>(null);
	const deleteTaskMutation = useMutation({
		meta: { success: "deleted", subject: "task" },
		mutationFn: (taskId: string) => deleteTask(projectId, taskId),
		onSuccess: (_, taskId) => {
			void applyDeletedTasks(qc, projectId, [taskId]);
			qc.invalidateQueries({ queryKey: tasksListQueryKey });
			// Deleting a task changes its sprint's incomplete-task count (surfaced
			// in the Complete Sprint dialog's move-to-sprint suggestion).
			qc.invalidateQueries({ queryKey: ["projects", projectId, "sprints"] });
			setDeleteConfirmTask(null);
			if (selectedTaskId === taskId) setSelectedTaskId(null);
		},
	});
	// Stable identity: it is handed to every card, and depending on `tasks`
	// would re-render all of them each time a page of tasks loads. Deleting
	// one of several selected tasks deletes them all, after one confirmation.
	const handleRequestDeleteTask = useStableCallback((taskId: string) => {
		const selection = canEdit ? selectionIncluding(taskId) : null;
		if (selection) {
			requestBulkDelete(selection);
			return;
		}
		const task = tasks.find((t) => t.id === taskId);
		if (task) setDeleteConfirmTask(task);
	});
	const handleBulkDeleted = useStableCallback((ids: string[]) => {
		if (selectedTaskId && ids.includes(selectedTaskId)) {
			setSelectedTaskId(null);
			syncTaskIdSearchParam(null, router?.history);
		}
	});

	const createViewMutation = useMutation({
		meta: { success: "created", subject: "view" },
		mutationFn: (payload: {
			name: string;
			layout: ViewLayout;
			pluginRegistration?: PluginRegistration;
		}) => {
			const view_type = layoutToViewType(payload.layout);
			// A note view lists notes, so it has no task filters to seed.
			const config =
				payload.layout === "Plugin" && payload.pluginRegistration
					? {
							plugin_manifest_id: payload.pluginRegistration.pluginId,
							plugin_component: payload.pluginRegistration.component,
						}
					: payload.layout === "Note"
						? undefined
						: buildDefaultViewConfig(payload.layout);
			return createViewByContext(
				projectId,
				context,
				{ name: payload.name, view_type, config },
				sprintId,
			);
		},
		onSuccess: (view) => {
			qc.invalidateQueries({ queryKey: viewsQueryKey });
			setPreferredViewId(view.id);
		},
	});

	const renameViewMutation = useMutation({
		meta: { success: "renamed", subject: "view" },
		mutationFn: (payload: { viewId: string; name: string }) =>
			updateViewById(projectId, payload.viewId, { name: payload.name }),
		onSuccess: () => qc.invalidateQueries({ queryKey: viewsQueryKey }),
	});

	// View settings & filters are PER-USER: persist to the current user's
	// personal override (updateMyViewConfig) instead of the shared view row, so
	// one member's sort/filter/field choices never change what others see.
	const updateViewConfigMutation = useMutation({
		mutationFn: (payload: { viewId: string; config: ViewConfig }) =>
			updateMyViewConfig(projectId, payload.viewId, payload.config),
		onSuccess: () => {
			setPreviewConfig(undefined);
			qc.invalidateQueries({ queryKey: viewsQueryKey });
		},
	});

	// Publishes the settings-panel draft as the shared view everyone sees.
	// Two steps, not one: PATCHing the shared config alone would leave the
	// publisher's own override in place — now redundant with (but no longer
	// tracking future changes to) what they just made the team default — so
	// it's cleared right after.
	const saveForEveryoneMutation = useMutation({
		meta: { success: "saved", subject: "view" },
		mutationFn: async (payload: { viewId: string; config: ViewConfig }) => {
			await updateViewById(projectId, payload.viewId, {
				config: payload.config,
			});
			await clearMyViewConfig(projectId, payload.viewId);
		},
		onSuccess: () => {
			setPreviewConfig(undefined);
			qc.invalidateQueries({ queryKey: viewsQueryKey });
		},
	});

	const deleteViewMutation = useMutation({
		meta: { success: "deleted", subject: "view" },
		mutationFn: (viewId: string) => deleteViewById(projectId, viewId),
		onSuccess: (_, deletedId) => {
			qc.invalidateQueries({ queryKey: viewsQueryKey });
			if (preferredViewId === deletedId) {
				const remaining = views.filter((v) => v.id !== deletedId);
				setPreferredViewId(remaining[0]?.id ?? "");
			}
		},
		onError: (err: unknown) => {
			notifyError(
				err,
				getApiErrorCode(err) === ApiErrorCode.ViewIsLastView
					? t("layout.shell.viewErrors.isLastView")
					: t("layout.shell.viewErrors.deleteFailed"),
			);
		},
	});

	const reorderViewMutation = useMutation({
		mutationFn: (orderedIds: string[]) =>
			reorderViewsByContext(projectId, context, orderedIds, sprintId),
		onSuccess: () => {
			qc.invalidateQueries({ queryKey: viewsQueryKey });
		},
		onError: (err: unknown) => {
			setLocalViews(null);
			notifyError(
				err,
				getApiErrorCode(err) === ApiErrorCode.ViewReorderInvalid
					? t("layout.shell.viewErrors.reorderInvalid")
					: t("layout.shell.viewErrors.reorderFailed"),
			);
		},
	});

	const [tabDragId, setTabDragId] = useState<string | null>(null);
	const [tabDragOverId, setTabDragOverId] = useState<string | null>(null);
	const [localViews, setLocalViews] = useState<InteractionView[] | null>(null);

	// biome-ignore lint/correctness/useExhaustiveDependencies: intentionally reset local order when server views refresh
	useEffect(() => {
		if (!tabDragId) setLocalViews(null);
	}, [views]);

	const displayViews = localViews ?? views;

	const handleTabDrop = (targetId: string, draggedId: string) => {
		if (!draggedId || draggedId === targetId) return;
		const current = localViews ?? views;
		const srcIdx = current.findIndex((v) => v.id === draggedId);
		const tgtIdx = current.findIndex((v) => v.id === targetId);
		if (srcIdx === -1 || tgtIdx === -1) return;
		const next = [...current];
		const [moved] = next.splice(srcIdx, 1);
		next.splice(tgtIdx, 0, moved);
		const withPositions = next.map((v, i) => ({ ...v, position: i }));
		setLocalViews(withPositions);
		reorderViewMutation.mutate(withPositions.map((v) => v.id));
	};

	// ── Sprint management (backlog only) ────────────────────────────────────
	const createSprintMutation = useMutation({
		meta: { success: "created", subject: "sprint" },
		mutationFn: async () => {
			// Number the new sprint after every existing one, not just the
			// loaded ones — the total comes from the server.
			const { total_count } = await listSprints(projectId, { pageSize: 1 });
			return createSprint(projectId, {
				name: `Sprint ${total_count + 1}`,
				status: "planned",
			});
		},
		onSuccess: () =>
			qc.invalidateQueries({ queryKey: ["projects", projectId, "sprints"] }),
	});

	const handleNewSprint = () => {
		createSprintMutation.mutate();
	};

	const updateSprintMutation = useMutation({
		// The start-sprint modal renders its own inline error.
		meta: { success: "started", subject: "sprint", silent: true },
		mutationFn: ({
			sprintId: sid,
			payload,
		}: {
			sprintId: string;
			payload: Parameters<typeof updateSprint>[2];
		}) => updateSprint(projectId, sid, payload),
		onSuccess: () => {
			qc.invalidateQueries({ queryKey: ["projects", projectId, "sprints"] });
		},
	});

	const handleStartSprint = async (sid: string, payload: SprintFormPayload) => {
		await updateSprintMutation.mutateAsync({ sprintId: sid, payload });
		navigate({
			to: "/projects/$projectId/interactions/sprints/$sprintId",
			params: { projectId, sprintId: sid },
		});
	};

	// ── Keyboard shortcuts (page scope) ─────────────────────────────────────
	const viewContentRef = useRef<HTMLDivElement>(null);

	useEffect(() => {
		usePageShortcutStore.getState().setActive({
			prevView: () => {
				if (displayViews.length < 2) return;
				const idx = displayViews.findIndex((v) => v.id === activeView?.id);
				const prevIdx = idx <= 0 ? displayViews.length - 1 : idx - 1;
				setPreferredViewId(displayViews[prevIdx].id);
			},
			nextView: () => {
				if (displayViews.length < 2) return;
				const idx = displayViews.findIndex((v) => v.id === activeView?.id);
				const nextIdx =
					idx === -1 || idx === displayViews.length - 1 ? 0 : idx + 1;
				setPreferredViewId(displayViews[nextIdx].id);
			},
			focusSearch: () => {
				if (activeView?.layout === "Note") return;
				setSearchOpen(true);
				setTimeout(() => searchRef.current?.focus(), 0);
			},
			toggleViewSettings: () => {
				if (
					!activeView ||
					activeView.layout === "Plugin" ||
					activeView.layout === "Note"
				)
					return;
				setSettingsOpen((prev) => !prev);
			},
			focusCreateTask: () => {
				viewContentRef.current
					?.querySelector<HTMLButtonElement>(
						'[data-shortcut="add-task-trigger"]',
					)
					?.click();
			},
		});
		return () => usePageShortcutStore.getState().clearActive();
	}, [displayViews, activeView]);

	return (
		<div className="flex h-full flex-col overflow-hidden">
			{/* Header */}
			<div className="shrink-0 border-b border-border/50 px-8 py-5">
				<div className="flex flex-wrap items-center gap-3">
					<h1 className="font-[Syne] text-2xl font-bold tracking-tight flex-1 min-w-[8rem]">
						{title}
					</h1>
					{headerActions}
					{context === "backlog" && canManageSprints && (
						<button
							type="button"
							onClick={handleNewSprint}
							disabled={createSprintMutation.isPending}
							className="flex items-center gap-1.5 rounded-lg border border-dashed border-border/60 bg-muted/10 px-3 py-1.5 text-xs font-semibold text-muted-foreground hover:border-primary/50 hover:bg-primary/5 hover:text-primary transition-all duration-150 disabled:opacity-50"
						>
							<Plus className="size-3.5 shrink-0" />
							{t("layout.shell.newSprint")}
						</button>
					)}
				</div>
				{description && (
					<p className="mt-1 text-sm text-muted-foreground">{description}</p>
				)}
			</div>

			{/* View tab bar */}
			<div className="flex shrink-0 items-center gap-1 border-b border-border/50 bg-muted/20 px-4">
				<div className="flex items-center gap-0.5 overflow-x-auto overflow-y-hidden flex-1 min-w-0">
					{displayViews.map((view) => {
						const isActive = view.id === activeView?.id;
						const isDragOver =
							tabDragOverId === view.id && tabDragId !== view.id;
						return (
							// biome-ignore lint/a11y/noStaticElementInteractions: draggable tab; pointer events only
							<div
								key={view.id}
								draggable={canManageViews}
								className={cn(
									"relative flex items-center shrink-0 transition-all duration-100",
									isActive && "border-b-2 border-primary -mb-px",
									isDragOver && "border-l-2 border-primary/60",
									tabDragId === view.id && "opacity-40",
									canManageViews && "cursor-grab active:cursor-grabbing",
								)}
								onDragStart={(e) => {
									setTabDragId(view.id);
									e.dataTransfer.effectAllowed = "move";
									e.dataTransfer.setData("text/plain", view.id);
								}}
								onDragEnd={() => {
									setTabDragId(null);
									setTabDragOverId(null);
								}}
								onDragOver={(e) => {
									if (!canManageViews) return;
									e.preventDefault();
									e.dataTransfer.dropEffect = "move";
									setTabDragOverId(view.id);
								}}
								onDragLeave={() => {
									if (tabDragOverId === view.id) setTabDragOverId(null);
								}}
								onDrop={(e) => {
									e.preventDefault();
									const draggedId = e.dataTransfer.getData("text/plain");
									setTabDragId(null);
									setTabDragOverId(null);
									handleTabDrop(view.id, draggedId);
								}}
							>
								<button
									type="button"
									onClick={() => {
										setPreferredViewId(view.id);
									}}
									className={cn(
										"flex items-center gap-1.5 px-2.5 py-2.5 text-xs font-medium transition-all duration-150",
										isActive
											? "text-primary"
											: "text-muted-foreground hover:text-foreground",
									)}
								>
									{view.layout === "Board" ? (
										<KanbanSquare className="size-3.5" />
									) : view.layout === "Gantt" ? (
										<ChartGantt className="size-3.5" />
									) : view.layout === "Plugin" ? (
										<Puzzle className="size-3.5" />
									) : view.layout === "Note" ? (
										<NotebookPen className="size-3.5" />
									) : view.layout === "Calendar" ? (
										<CalendarDays className="size-3.5" />
									) : (
										<List className="size-3.5" />
									)}
									{view.name}
								</button>

								{isActive && canManageViews && (
									<DropdownMenu>
										<DropdownMenuTrigger
											render={
												<button
													type="button"
													className="flex size-6 items-center justify-center rounded-md text-muted-foreground/90 hover:text-foreground hover:bg-muted/60 transition-all duration-150"
												/>
											}
										>
											<ChevronDown className="size-3" />
										</DropdownMenuTrigger>
										<DropdownMenuContent align="start" sideOffset={4}>
											<DropdownMenuItem
												onClick={() => {
													setRenameTarget(view);
													setRenameOpen(true);
												}}
											>
												{t("layout.shell.renameView")}
											</DropdownMenuItem>
											<DropdownMenuSeparator />
											<DropdownMenuItem
												disabled={views.length <= 1}
												onClick={() => {
													deleteViewMutation.mutate(view.id);
												}}
												className="text-destructive focus:text-destructive"
											>
												{t("layout.shell.deleteView")}
											</DropdownMenuItem>
										</DropdownMenuContent>
									</DropdownMenu>
								)}
							</div>
						);
					})}

					{canManageViews && (
						<NewViewPopover
							onSubmit={(name, layout, pluginRegistration) =>
								createViewMutation.mutateAsync({
									name,
									layout,
									pluginRegistration,
								})
							}
							isPending={createViewMutation.isPending}
							pluginRegistrations={pluginViewRegistrations}
						/>
					)}
				</div>

				{/* A note view's document puts its save status and comments and
				    activity toggle here, where the other views keep their settings. */}
				{isNoteView && (
					<div
						ref={setNoteHeaderSlot}
						className="flex shrink-0 items-center gap-1 pl-3 border-l border-border/50 ml-2"
					/>
				)}

				{/* Task search and view settings: a note view has neither. */}
				<div
					className={cn(
						"flex shrink-0 items-center gap-1 pl-3 border-l border-border/50 ml-2",
						isNoteView && "hidden",
					)}
				>
					{searchOpen ? (
						<div className="flex items-center gap-1.5 rounded-lg border border-border/50 bg-muted/15 px-3 py-1.5 focus-within:border-primary/40 focus-within:ring-2 focus-within:ring-primary/15 transition-all duration-150">
							<Search className="size-3.5 text-muted-foreground/90 shrink-0" />
							<input
								ref={searchRef}
								value={searchQuery}
								onChange={(e) => {
									setSearchQuery(e.target.value);
									debouncedSetSearchQuery(e.target.value);
								}}
								placeholder={t("layout.shell.searchTasksPlaceholder")}
								className="w-36 bg-transparent text-xs font-medium outline-none placeholder:text-muted-foreground/90"
								onKeyDown={(e) => {
									if (e.key === "Escape") {
										setSearchOpen(false);
										setSearchQuery("");
										setDebouncedSearchQuery("");
									}
								}}
							/>
							<button
								type="button"
								onClick={() => {
									setSearchOpen(false);
									setSearchQuery("");
									setDebouncedSearchQuery("");
								}}
								className="flex size-5 items-center justify-center rounded-md text-muted-foreground/90 hover:text-foreground transition-all duration-150"
							>
								<X className="size-3" />
							</button>
						</div>
					) : (
						<button
							type="button"
							onClick={() => setSearchOpen(true)}
							title={`${t("layout.shell.searchTasksPlaceholder")} (${formatChord({ mod: true, key: "F" }, isMacPlatform())})`}
							className="flex size-7 items-center justify-center rounded-md text-muted-foreground/90 hover:text-foreground hover:bg-muted/60 transition-all duration-150"
						>
							<Search className="size-3.5" />
						</button>
					)}

					{activeView && activeView.layout !== "Plugin" && !isNoteView && (
						<ViewSettingsPanel
							projectId={projectId}
							view={activeView}
							open={settingsOpen}
							onOpenChange={setSettingsOpen}
							onSave={(viewId, config) =>
								updateViewConfigMutation.mutateAsync({ viewId, config })
							}
							onPreview={setPreviewConfig}
							isPending={
								updateViewConfigMutation.isPending ||
								saveForEveryoneMutation.isPending
							}
							isPersonalized={activeView.is_personalized}
							canSaveForEveryone={canManageViews}
							onSaveForEveryone={(viewId, config) =>
								saveForEveryoneMutation.mutateAsync({ viewId, config })
							}
						/>
					)}
				</div>
			</div>

			{showQuickFilters && (
				<QuickFilterBar
					projectId={projectId}
					filters={quickFilters}
					onChange={updateQuickFilters}
					onClear={() => updateQuickFilters(() => EMPTY_QUICK_FILTERS)}
					fields={quickFieldKeys}
					taskTypes={quickTaskTypeOptions}
					statuses={quickStatusOptions}
					epics={epicTasks}
					epicTypeId={epicType?.id}
					epicsPagination={epicsPagination}
					customFields={customFields}
				/>
			)}

			{columnsTruncated && (
				<p className="shrink-0 border-b border-border/50 bg-muted/40 px-8 py-2 text-xs text-muted-foreground">
					{t("layout.shell.columnsTruncated", { max: MAX_COLUMNS })}
				</p>
			)}

			{/* View content */}
			<div
				ref={viewContentRef}
				{...{ [SELECTION_ROOT_ATTR]: "" }}
				className="relative isolate flex flex-1 flex-col overflow-hidden"
			>
				<BulkTaskProvider
					onMoving={trackBulkMove}
					projectId={projectId}
					taskIdPrefix={taskIdPrefix}
					canEdit={canEdit}
					scope={
						activeView &&
						(activeView.layout === "Table" ||
							activeView.layout === "Board" ||
							activeView.layout === "Gantt")
							? `${context}:${activeView.id}`
							: null
					}
					statuses={statuses}
					taskTypes={creatableTaskTypes}
					epicTypeId={epicType?.id}
					sprints={sprints}
					epics={displayEpics}
					epicsPagination={epicsPagination}
					tasksListQueryKey={tasksListQueryKey}
					onTasksDeleted={handleBulkDeleted}
				>
					{activePluginView && activeView ? (
						<RemoteComponent
							registration={activePluginView}
							componentProps={{
								...activePluginViewBaseProps,
								projectId,
								viewId: activeView.id,
								tasks: tasks,
								statuses,
								taskTypes,
								canCreate,
								canEdit,
								searchQuery,
								onTaskClick: handleTaskClick,
							}}
						/>
					) : activeView?.layout === "Plugin" ? (
						<div className="flex flex-1 items-center justify-center text-muted-foreground text-sm">
							{t("layout.shell.pluginNotAvailable")}
						</div>
					) : isNoteView && activeView ? (
						<NoteView
							key={activeView.id}
							projectId={projectId}
							viewId={activeView.id}
							headerSlot={noteHeaderSlot}
						/>
					) : isCalendarView && activeView ? (
						<CalendarView
							key={activeView.id}
							projectId={projectId}
							taskIdPrefix={taskIdPrefix}
							taskFilters={calendarTaskFilters}
							statuses={statuses}
							taskTypes={creatableTaskTypes}
							viewConfig={viewsConfig}
							canCreate={canCreate}
							canEdit={canEdit}
							onRescheduleTask={canEdit ? handleRescheduleTask : undefined}
							mode={activeViewConfig?.calendar_mode}
							onModeChange={
								isRealView
									? (mode: CalendarMode) =>
											updateViewConfigMutation.mutate({
												viewId: activeView.id,
												config: {
													...(activeView.config ?? {}),
													calendar_mode: mode,
												},
											})
									: undefined
							}
							onCreateTask={handleCreateTask}
							onTaskClick={handleTaskClick}
						/>
					) : tasksLoading ? (
						activeView?.layout === "Board" ? (
							<BoardViewSkeleton />
						) : (
							<ListViewSkeleton />
						)
					) : activeView?.layout === "Board" ? (
						<BoardView
							projectId={projectId}
							taskIdPrefix={taskIdPrefix}
							tasks={tasks}
							statuses={statuses}
							taskTypes={creatableTaskTypes}
							members={members}
							reporters={reporters}
							dynamicColumns={dynamicColumns}
							customFields={customFields}
							sprints={sprints}
							sprintsPagination={sprintsPagination}
							epics={displayEpics}
							epicsPagination={epicsPagination}
							viewConfig={viewsConfig}
							canCreate={canCreate}
							canEdit={canEdit}
							tasksQueryKey={tasksListQueryKey}
							columnPagination={columnPagination}
							onCreateTask={handleCreateTask}
							onTaskClick={handleTaskClick}
							onUpdateTask={canEdit ? handleMoveToColumn : undefined}
							onMoveToColumn={canEdit ? handleMoveToColumn : undefined}
							onDeleteTask={canEdit ? handleRequestDeleteTask : undefined}
							manualSort={isManualSort}
							onReorderTask={effectiveViewId ? handleReorderTask : undefined}
							onCollapseChange={
								isRealView && activeView
									? (columns) =>
											updateViewConfigMutation.mutate({
												viewId: activeView.id,
												config: {
													...(activeView.config ?? {}),
													collapsed_columns:
														columns.length > 0 ? columns : undefined,
												},
											})
									: undefined
							}
						/>
					) : activeView?.layout === "Gantt" ? (
						<GanttView
							projectId={projectId}
							taskIdPrefix={taskIdPrefix}
							childFilters={childFilters}
							viewKey={subtaskViewKey}
							tasks={tasks}
							statuses={statuses}
							taskTypes={creatableTaskTypes}
							members={members}
							reporters={reporters}
							sprints={sprints}
							customFields={customFields}
							columnBy={columnBy}
							viewConfig={viewsConfig}
							canCreate={canCreate}
							canEdit={canEdit}
							manualSort={isManualSort}
							onReorderTask={effectiveViewId ? handleReorderTask : undefined}
							onMoveToColumn={canEdit ? handleMoveToColumn : undefined}
							epics={displayEpics}
							epicsPagination={epicsPagination}
							onDeleteTask={canEdit ? handleRequestDeleteTask : undefined}
							onRescheduleTask={canEdit ? handleRescheduleTask : undefined}
							zoom={activeViewConfig?.gantt_zoom}
							onZoomChange={
								isRealView && activeView
									? (zoom: GanttZoom) =>
											updateViewConfigMutation.mutate({
												viewId: activeView.id,
												config: {
													...(activeView.config ?? {}),
													gantt_zoom: zoom,
												},
											})
									: undefined
							}
							showDependencies={showGanttDependencies}
							blockLinks={ganttLinksQuery.data}
							pagination={globalPagination}
							onCreateTask={handleCreateTask}
							onTaskClick={handleTaskClick}
						/>
					) : (
						<ListView
							projectId={projectId}
							tasks={tasks}
							taskIdPrefix={taskIdPrefix}
							statuses={statuses}
							taskTypes={creatableTaskTypes}
							members={members}
							reporters={reporters}
							dynamicColumns={dynamicColumns}
							customFields={customFields}
							epics={displayEpics}
							epicsPagination={epicsPagination}
							viewConfig={viewsConfig}
							canCreate={canCreate}
							childFilters={childFilters}
							filtersActive={childFiltersActive}
							viewKey={subtaskViewKey}
							columnPagination={columnPagination}
							onCreateTask={handleCreateTask}
							onTaskClick={handleTaskClick}
							manualSort={isManualSort}
							onReorderTask={effectiveViewId ? handleReorderTask : undefined}
							onStatusChange={canEdit ? handleStatusChange : undefined}
							canEdit={canEdit}
							sortBy={activeViewConfig?.sort_by}
							onUpdateTaskField={canEdit ? handleMoveToColumn : undefined}
							onDeleteTask={canEdit ? handleRequestDeleteTask : undefined}
							sprints={context === "backlog" ? sprints : undefined}
							sprintsPagination={
								context === "backlog" ? sprintsPagination : undefined
							}
							onStartSprint={
								context === "backlog" && canManageSprints
									? handleStartSprint
									: undefined
							}
							onCreateSprint={
								context === "backlog" && canManageSprints
									? handleNewSprint
									: undefined
							}
							canEditSprint={context === "backlog" && canManageSprints}
							onCollapseChange={
								isRealView && activeView
									? (columns) =>
											updateViewConfigMutation.mutate({
												viewId: activeView.id,
												config: {
													...(activeView.config ?? {}),
													collapsed_columns:
														columns.length > 0 ? columns : undefined,
												},
											})
									: undefined
							}
						/>
					)}
				</BulkTaskProvider>
			</div>

			<RenameViewDialog
				view={renameTarget}
				open={renameOpen}
				onOpenChange={(v) => {
					setRenameOpen(v);
					if (!v) setRenameTarget(null);
				}}
				onSubmit={(viewId, name) =>
					renameViewMutation.mutateAsync({ viewId, name })
				}
				isPending={renameViewMutation.isPending}
			/>

			<TaskDetailModal
				task={selectedTask}
				open={!!selectedTask}
				onOpenChange={(v) => {
					if (!v) {
						setSelectedTaskId(null);
						syncTaskIdSearchParam(null, router?.history);
					}
				}}
				projectId={projectId}
				statuses={statuses}
				taskTypes={taskTypes}
				canEdit={canEdit}
			/>

			<Dialog
				open={!!deleteConfirmTask}
				onOpenChange={(v) => {
					if (!v) setDeleteConfirmTask(null);
				}}
			>
				<DialogContent className="max-w-sm">
					<DialogHeader>
						<DialogTitle>
							{t("taskDetail.header.deleteDialog.title")}
						</DialogTitle>
						<DialogDescription>
							{t("taskDetail.header.deleteDialog.description", {
								title: deleteConfirmTask?.title ?? "",
							})}
						</DialogDescription>
					</DialogHeader>
					<DialogFooter>
						<Button
							variant="outline"
							onClick={() => setDeleteConfirmTask(null)}
							disabled={deleteTaskMutation.isPending}
						>
							{t("taskDetail.header.deleteDialog.cancel")}
						</Button>
						<Button
							variant="destructive"
							onClick={() =>
								deleteConfirmTask &&
								deleteTaskMutation.mutate(deleteConfirmTask.id)
							}
							disabled={deleteTaskMutation.isPending}
						>
							{deleteTaskMutation.isPending ? (
								<Spinner aria-hidden="true" />
							) : (
								t("taskDetail.header.deleteDialog.delete")
							)}
						</Button>
					</DialogFooter>
				</DialogContent>
			</Dialog>
		</div>
	);
}
