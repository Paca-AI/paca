import { useQuery } from "@tanstack/react-query";
import { ChevronDown } from "lucide-react";
import { Fragment, type ReactNode, useState } from "react";
import { useTranslation } from "react-i18next";
import { getTaskTypeIconComponent } from "@/components/projects/task-types/task-type-icons";
import { EntityAvatar } from "@/components/shared/entity-avatar";
import {
	DropdownMenu,
	DropdownMenuCheckboxItem,
	DropdownMenuContent,
	DropdownMenuSeparator,
	DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import {
	Popover,
	PopoverContent,
	PopoverTrigger,
} from "@/components/ui/popover";
import { useMemberSearch } from "@/hooks/use-member-search";
import { useSprintSearch } from "@/hooks/use-sprint-search";
import {
	type CustomFieldFilterConfig,
	projectTagsQueryOptions,
} from "@/lib/interaction-api";
import type {
	CustomFieldDefinition,
	TaskStatus,
	TaskType,
} from "@/lib/project-api";
import { memberAvatar } from "@/lib/provider-logos";
import { cn } from "@/lib/utils";
import { AssigneeQuickFilter } from "./assignee-quick-filter";
import { EpicIcon, EpicPickerList } from "./epic-picker-list";
import {
	CustomFieldFilterSection,
	customFieldFilterCount,
	filterConfigToIds,
	idsToFilterConfig,
	RangeFilterInput,
} from "./filter-editors";
import { PRIORITY_LEVELS } from "./priority";
import {
	customFieldKeyOf,
	DEFAULT_QUICK_FILTER_FIELDS,
} from "./quick-filter-fields";
import {
	hasQuickFilters,
	NO_EPIC_FILTER_ID,
	type QuickFilters,
	type QuickFilterUpdate,
	toggleId,
} from "./quick-filters";
import { toOptionItem } from "./task-detail/property-field/option-list-button";
import { SearchableList } from "./task-detail/property-field/searchable-list";
import type { SelectOption } from "./task-detail/property-field/types";
import { useEpicSearch } from "./use-epic-search";
import type { EpicsPagination } from "./view-utils";

interface QuickFilterBarProps {
	projectId: string;
	/** The filters in effect. */
	filters: QuickFilters;
	/**
	 * Called with a change to apply. It is a function of the filters in effect
	 * when it is applied, which may be ahead of `filters`: two quick toggles
	 * reach here before the first one is rendered.
	 */
	onChange: (update: QuickFilterUpdate) => void;
	onClear: () => void;
	/**
	 * The fields to offer, in order (see quick-filter-fields.ts). The view's
	 * settings choose them; the layout leaves out the ones its grouping makes
	 * pointless. Defaults to assignee, type, status and epic.
	 */
	fields?: readonly string[];
	/** The task types to offer; the menu is left out below two. */
	taskTypes: TaskType[];
	/** The statuses to offer; the menu is left out below two. */
	statuses: TaskStatus[];
	/** The epics loaded so far; the menu is left out when there are none. */
	epics?: { id: string; title: string }[];
	/**
	 * The project's epic task type, which the epic search needs. It is not read
	 * from `taskTypes`: those are only the types the view lists, and a view that
	 * lists tasks leaves the epic type out.
	 */
	epicTypeId?: string;
	/** Loads further pages of epics from inside the menu. */
	epicsPagination?: EpicsPagination;
	/** The project's custom fields; a `cf:<key>` field is skipped when unknown. */
	customFields?: CustomFieldDefinition[];
}

/**
 * The quick filters above a backlog, sprint or timeline view. Each field the
 * view's settings list gets its own control; they narrow what the active view
 * shows without changing its saved filters.
 */
export function QuickFilterBar({
	projectId,
	filters,
	onChange,
	onClear,
	fields = DEFAULT_QUICK_FILTER_FIELDS,
	taskTypes,
	statuses,
	epics = [],
	epicTypeId,
	epicsPagination,
	customFields = [],
}: QuickFilterBarProps) {
	const { t } = useTranslation("projects");

	const renderField = (key: string): ReactNode => {
		switch (key) {
			case "assignee":
				return (
					<AssigneeQuickFilter
						projectId={projectId}
						selectedIds={filters.assigneeIds}
						onToggle={(id) =>
							onChange((f) => ({ assigneeIds: toggleId(f.assigneeIds, id) }))
						}
					/>
				);
			case "reporter":
				return (
					<ReporterQuickFilterMenu
						projectId={projectId}
						selectedIds={filters.reporterIds}
						onToggle={(id) =>
							onChange((f) => ({ reporterIds: toggleId(f.reporterIds, id) }))
						}
					/>
				);
			case "type":
				return (
					taskTypes.length > 1 && (
						<QuickFilterMenu
							label={t("layout.shell.quickFilters.type")}
							selectedIds={filters.taskTypeIds}
							onToggle={(id) =>
								onChange((f) => ({ taskTypeIds: toggleId(f.taskTypeIds, id) }))
							}
							options={taskTypes.map(taskTypeOption)}
						/>
					)
				);
			case "status":
				return (
					statuses.length > 1 && (
						<QuickFilterMenu
							label={t("layout.shell.quickFilters.status")}
							selectedIds={filters.statusIds}
							onToggle={(id) =>
								onChange((f) => ({ statusIds: toggleId(f.statusIds, id) }))
							}
							options={statuses.map((s) => ({
								value: s.id,
								label: s.name,
								colorDot: s.color ?? undefined,
							}))}
						/>
					)
				);
			case "epic":
				return (
					epics.length > 0 && (
						<EpicQuickFilterMenu
							projectId={projectId}
							epicTypeId={epicTypeId}
							selectedIds={filters.epicIds}
							onToggle={(id) =>
								onChange((f) => ({ epicIds: toggleId(f.epicIds, id) }))
							}
							epics={epics}
							epicsPagination={epicsPagination}
						/>
					)
				);
			case "sprint":
				return (
					<SprintQuickFilterMenu
						projectId={projectId}
						selectedIds={filters.sprintIds}
						onToggle={(id) =>
							onChange((f) => ({ sprintIds: toggleId(f.sprintIds, id) }))
						}
					/>
				);
			case "priority":
				return (
					<QuickFilterMenu
						label={t("layout.shell.quickFilters.priority")}
						selectedIds={filters.priorities}
						onToggle={(id) =>
							onChange((f) => ({ priorities: toggleId(f.priorities, id) }))
						}
						options={PRIORITY_LEVELS.map((level) => ({
							value: String(level.value),
							label: t(level.labelKey),
							colorDot: level.color,
						}))}
					/>
				);
			case "tags":
				return (
					<TagsQuickFilterMenu
						projectId={projectId}
						selectedTags={filters.tags}
						onToggle={(tag) =>
							onChange((f) => ({ tags: toggleId(f.tags, tag) }))
						}
					/>
				);
			case "start_date":
			case "due_date": {
				const field = key === "start_date" ? "startDate" : "dueDate";
				const range = filters[field];
				return (
					<QuickFilterPopover
						label={t(
							key === "start_date"
								? "layout.shell.quickFilters.startDate"
								: "layout.shell.quickFilters.dueDate",
						)}
						count={range.after || range.before ? 1 : 0}
					>
						<RangeFilterInput
							kind="date"
							min={range.after}
							max={range.before}
							onChange={(after, before) =>
								onChange(() => ({ [field]: { after, before } }))
							}
						/>
					</QuickFilterPopover>
				);
			}
			case "story_points": {
				const range = filters.storyPoints;
				return (
					<QuickFilterPopover
						label={t("layout.shell.quickFilters.storyPoints")}
						count={range.min != null || range.max != null ? 1 : 0}
					>
						<RangeFilterInput
							kind="number"
							min={range.min != null ? String(range.min) : undefined}
							max={range.max != null ? String(range.max) : undefined}
							onChange={(min, max) =>
								onChange(() => ({
									storyPoints: {
										min: min !== undefined ? Number(min) : undefined,
										max: max !== undefined ? Number(max) : undefined,
									},
								}))
							}
						/>
					</QuickFilterPopover>
				);
			}
			default: {
				const fieldKey = customFieldKeyOf(key);
				const cf = fieldKey
					? customFields.find((c) => c.field_key === fieldKey)
					: undefined;
				if (!cf) return null;
				return (
					<CustomFieldQuickFilter
						cf={cf}
						value={filters.custom[cf.field_key]}
						onChange={(update) =>
							onChange((f) => {
								const next = update(f.custom[cf.field_key]);
								const custom = { ...f.custom };
								if (next) custom[cf.field_key] = next;
								else delete custom[cf.field_key];
								return { custom };
							})
						}
					/>
				);
			}
		}
	};

	return (
		<fieldset className="m-0 flex min-w-0 shrink-0 flex-wrap items-center gap-x-3 gap-y-1.5 border-0 border-b border-border/50 px-4 py-1.5">
			<legend className="sr-only">
				{t("layout.shell.quickFilters.label")}
			</legend>
			{fields.map((key) => (
				<Fragment key={key}>{renderField(key)}</Fragment>
			))}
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

/** A task type as a dropdown row: its icon, or its color when it has none. */
function taskTypeOption(tt: TaskType): SelectOption {
	const Icon = getTaskTypeIconComponent(tt.icon);
	if (!Icon) {
		return {
			value: tt.id,
			label: tt.name,
			// A type without an icon is told apart by its color.
			colorDot: tt.color ?? "oklch(var(--muted-foreground))",
		};
	}
	return {
		value: tt.id,
		label: tt.name,
		icon: (
			<Icon
				aria-hidden
				className={cn(
					"size-3.5 shrink-0",
					!tt.color && "text-muted-foreground",
				)}
				style={tt.color ? { color: tt.color } : undefined}
			/>
		),
	};
}

/** The chip that opens a filter dropdown: its name, and how many values it has picked. */
function QuickFilterTrigger({
	label,
	count,
}: {
	label: string;
	count: number;
}) {
	return (
		<>
			{label}
			{count > 0 && (
				<span className="rounded-full bg-primary/15 px-1.5 text-[10px] font-semibold tabular-nums text-primary">
					{count}
				</span>
			)}
			<ChevronDown className="size-3" />
		</>
	);
}

const triggerClass = (active: boolean) =>
	cn(
		"flex items-center gap-1 rounded-md border px-2 py-1 text-xs font-medium transition-all duration-150",
		active
			? "border-primary/40 bg-primary/5 text-foreground"
			: "border-border/50 text-muted-foreground hover:bg-muted/60 hover:text-foreground",
	);

const panelClass = "p-1 rounded-xl border border-border/60 shadow-lg";

/**
 * A multi-pick filter dropdown. It opens the same searchable popover the task
 * detail panel uses for its pickers, so the rows, check marks and search box
 * match; the menu stays open while several values are picked.
 */
function QuickFilterMenu({
	label,
	options,
	selectedIds,
	onToggle,
}: {
	label: string;
	options: SelectOption[];
	selectedIds: string[];
	onToggle: (id: string) => void;
}) {
	return (
		<Popover>
			<PopoverTrigger className={triggerClass(selectedIds.length > 0)}>
				<QuickFilterTrigger label={label} count={selectedIds.length} />
			</PopoverTrigger>
			<PopoverContent className={cn("w-52", panelClass)} align="start">
				<SearchableList
					multiple
					label={label}
					items={options.map((option) =>
						toOptionItem(option, selectedIds.includes(option.value), () =>
							onToggle(option.value),
						),
					)}
				/>
			</PopoverContent>
		</Popover>
	);
}

/** A filter whose value is typed or ranged, not picked from a list: the chip opens its editor. */
function QuickFilterPopover({
	label,
	count,
	children,
}: {
	label: string;
	count: number;
	children: ReactNode;
}) {
	return (
		<Popover>
			<PopoverTrigger className={triggerClass(count > 0)}>
				<QuickFilterTrigger label={label} count={count} />
			</PopoverTrigger>
			<PopoverContent className={cn("w-64 pt-3", panelClass)} align="start">
				{children}
			</PopoverContent>
		</Popover>
	);
}

/** The sprints, searched on the server a page at a time like the assignee list. */
function SprintQuickFilterMenu({
	projectId,
	selectedIds,
	onToggle,
}: {
	projectId: string;
	selectedIds: string[];
	onToggle: (id: string) => void;
}) {
	const { t } = useTranslation("projects");
	const [open, setOpen] = useState(false);
	const search = useSprintSearch(projectId, open);
	return (
		<Popover open={open} onOpenChange={setOpen}>
			<PopoverTrigger className={triggerClass(selectedIds.length > 0)}>
				<QuickFilterTrigger
					label={t("layout.shell.quickFilters.sprint")}
					count={selectedIds.length}
				/>
			</PopoverTrigger>
			<PopoverContent className={cn("w-56", panelClass)} align="start">
				<SearchableList
					multiple
					remote={search}
					items={search.sprints.map((sprint) => ({
						key: sprint.id,
						label: sprint.name,
						selected: selectedIds.includes(sprint.id),
						onSelect: () => onToggle(sprint.id),
						content: (
							<span className="flex-1 truncate text-left">{sprint.name}</span>
						),
					}))}
				/>
			</PopoverContent>
		</Popover>
	);
}

/** The project's members, searched like the assignee list, to filter by who reported a task. */
function ReporterQuickFilterMenu({
	projectId,
	selectedIds,
	onToggle,
}: {
	projectId: string;
	selectedIds: string[];
	onToggle: (id: string) => void;
}) {
	const { t } = useTranslation("projects");
	const [open, setOpen] = useState(false);
	const search = useMemberSearch(projectId, open);
	return (
		<Popover open={open} onOpenChange={setOpen}>
			<PopoverTrigger className={triggerClass(selectedIds.length > 0)}>
				<QuickFilterTrigger
					label={t("layout.shell.quickFilters.reporter")}
					count={selectedIds.length}
				/>
			</PopoverTrigger>
			<PopoverContent className={cn("w-56", panelClass)} align="start">
				<SearchableList
					multiple
					remote={search}
					items={search.members.map((m) => {
						const name = m.full_name || m.username;
						return {
							key: m.id,
							label: name,
							selected: selectedIds.includes(m.id),
							onSelect: () => onToggle(m.id),
							content: (
								<>
									<EntityAvatar {...memberAvatar(m)} size="xs" />
									<span className="flex-1 truncate text-left">{name}</span>
								</>
							),
						};
					})}
				/>
			</PopoverContent>
		</Popover>
	);
}

/** The project's existing tags as a searchable checklist; tasks carrying any checked tag match. */
function TagsQuickFilterMenu({
	projectId,
	selectedTags,
	onToggle,
}: {
	projectId: string;
	selectedTags: string[];
	onToggle: (tag: string) => void;
}) {
	const { t } = useTranslation("projects");
	const [open, setOpen] = useState(false);
	const { data: projectTags = [] } = useQuery({
		...projectTagsQueryOptions(projectId),
		enabled: open,
	});
	// A tag saved in the view stays listed (and removable) even once no task uses it.
	const tags = [
		...selectedTags.filter((tag) => !projectTags.includes(tag)),
		...projectTags,
	];
	return (
		<Popover open={open} onOpenChange={setOpen}>
			<PopoverTrigger className={triggerClass(selectedTags.length > 0)}>
				<QuickFilterTrigger
					label={t("layout.shell.quickFilters.tags")}
					count={selectedTags.length}
				/>
			</PopoverTrigger>
			<PopoverContent className={cn("w-56", panelClass)} align="start">
				<SearchableList
					multiple
					label={t("layout.shell.quickFilters.tags")}
					items={tags.map((tag) => ({
						key: tag,
						label: tag,
						selected: selectedTags.includes(tag),
						onSelect: () => onToggle(tag),
						content: <span className="flex-1 truncate text-left">{tag}</span>,
					}))}
				/>
			</PopoverContent>
		</Popover>
	);
}

/**
 * A custom field's filter, whatever its type: a list of options for a select
 * or a yes/no field (the same dropdown as the other pickers), and the field's
 * range or text editor for a number, date or text field.
 */
function CustomFieldQuickFilter({
	cf,
	value,
	onChange,
}: {
	cf: CustomFieldDefinition;
	value: CustomFieldFilterConfig | undefined;
	/** Called with a change to apply to the field's filter of the moment. */
	onChange: (
		update: (
			current: CustomFieldFilterConfig | undefined,
		) => CustomFieldFilterConfig | undefined,
	) => void;
}) {
	const { t } = useTranslation("projects");
	const isList =
		cf.field_type === "select" ||
		cf.field_type === "multi_select" ||
		cf.field_type === "boolean";
	if (!isList) {
		return (
			<QuickFilterPopover
				label={cf.display_name}
				count={customFieldFilterCount(value)}
			>
				<CustomFieldFilterSection
					cf={cf}
					value={value}
					onChange={(next) => onChange(() => next)}
				/>
			</QuickFilterPopover>
		);
	}
	const options: SelectOption[] =
		cf.field_type === "boolean"
			? [
					{ value: "true", label: t("viewUtils.groups.yes") },
					{ value: "false", label: t("viewUtils.groups.no") },
				]
			: cf.options.map((opt) => ({ value: opt.value, label: opt.value }));
	const selectedIds = filterConfigToIds(value?.selector);
	return (
		<QuickFilterMenu
			label={cf.display_name}
			options={options}
			selectedIds={selectedIds}
			onToggle={(id) =>
				onChange((current) => {
					const selector = idsToFilterConfig(
						toggleId(filterConfigToIds(current?.selector), id),
					);
					return selector ? { selector } : undefined;
				})
			}
		/>
	);
}

/**
 * The epic filter. It opens the task detail's epic dropdown (server-side search,
 * epic rows, scroll to load more), with a check on each epic picked.
 */
function EpicQuickFilterMenu({
	projectId,
	epicTypeId,
	selectedIds,
	onToggle,
	epics,
	epicsPagination,
}: {
	projectId: string;
	epicTypeId: string | undefined;
	selectedIds: string[];
	onToggle: (id: string) => void;
	epics: { id: string; title: string }[];
	epicsPagination?: EpicsPagination;
}) {
	const { t } = useTranslation("projects");
	const [open, setOpen] = useState(false);
	const search = useEpicSearch(projectId, epicTypeId, open);
	const shown = search.isSearching ? search.results : epics;

	return (
		<DropdownMenu open={open} onOpenChange={setOpen}>
			<DropdownMenuTrigger className={triggerClass(selectedIds.length > 0)}>
				<QuickFilterTrigger
					label={t("layout.shell.quickFilters.epic")}
					count={selectedIds.length}
				/>
			</DropdownMenuTrigger>
			<DropdownMenuContent align="start" className="w-64">
				{!search.isSearching && (
					<>
						<DropdownMenuCheckboxItem
							checked={selectedIds.includes(NO_EPIC_FILTER_ID)}
							onCheckedChange={() => onToggle(NO_EPIC_FILTER_ID)}
						>
							<span className="truncate">
								{t("layout.shell.quickFilters.noEpic")}
							</span>
						</DropdownMenuCheckboxItem>
						<DropdownMenuSeparator />
					</>
				)}
				<EpicPickerList
					search={search}
					pagination={epicsPagination}
					isEmpty={shown.length === 0}
				>
					{shown.map((epic) => (
						<DropdownMenuCheckboxItem
							key={epic.id}
							checked={selectedIds.includes(epic.id)}
							onCheckedChange={() => onToggle(epic.id)}
						>
							<EpicIcon />
							<span className="truncate">{epic.title}</span>
						</DropdownMenuCheckboxItem>
					))}
				</EpicPickerList>
			</DropdownMenuContent>
		</DropdownMenu>
	);
}
