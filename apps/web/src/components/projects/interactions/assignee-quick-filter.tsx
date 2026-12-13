import { useQuery } from "@tanstack/react-query";
import { User } from "lucide-react";
import { useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { EntityAvatar } from "@/components/shared/entity-avatar";
import {
	Popover,
	PopoverContent,
	PopoverTrigger,
} from "@/components/ui/popover";
import {
	Tooltip,
	TooltipContent,
	TooltipProvider,
	TooltipTrigger,
} from "@/components/ui/tooltip";
import { useMemberSearch } from "@/hooks/use-member-search";
import {
	type ProjectMember,
	projectMemberTotalQueryOptions,
} from "@/lib/project-api";
import { memberAvatar } from "@/lib/provider-logos";
import { cn } from "@/lib/utils";
import { UNASSIGNED_ASSIGNEE_ID } from "./quick-filters";
import { SearchableList } from "./task-detail/property-field/searchable-list";

/** How many member avatars the strip shows; the rest of the team is picked
 *  from the list behind the "+N" button. */
export const MAX_AVATARS = 5;

interface AssigneeQuickFilterProps {
	projectId: string;
	/** Member ids currently filtered on, and UNASSIGNED_ASSIGNEE_ID for tasks
	 *  nobody is assigned to; empty means no quick filter. */
	selectedIds: string[];
	onToggle: (id: string) => void;
	/** Shows the strip's own Clear button; left out when a parent clears it. */
	onClear?: () => void;
}

const memberName = (m: ProjectMember) => m.full_name || m.username;

const avatarButtonClass = (selected: boolean, anySelected: boolean) =>
	cn(
		"rounded-full ring-2 ring-offset-1 ring-offset-background transition-all duration-150 hover:-translate-y-0.5 focus-visible:outline-none focus-visible:ring-primary",
		selected
			? "ring-primary"
			: cn("ring-transparent", anySelected && "opacity-50 hover:opacity-100"),
	);

/**
 * The members shown as avatars: the first `max` of the team, in a stable
 * order so a click never moves an avatar, except that a selected member from
 * further down the list takes the place of an unselected one, so what is
 * filtered on stays visible.
 */
export function visibleMembers(
	members: ProjectMember[],
	selectedIds: string[],
	max: number,
): ProjectMember[] {
	const shown = members.slice(0, max);
	const swapIn = members.slice(max).filter((m) => selectedIds.includes(m.id));
	for (let i = shown.length - 1; i >= 0 && swapIn.length > 0; i--) {
		if (!selectedIds.includes(shown[i].id)) {
			shown[i] = swapIn.pop() as ProjectMember;
		}
	}
	return shown;
}

/**
 * Filters the tasks by assignee: an "unassigned" button and up to five member
 * avatars toggle on click, and a "+N" button opens a searchable list of the
 * whole team when it is larger than that. Several can be active at once
 * (tasks assigned to any of them). It is a quick filter: the selection belongs
 * to its parent and never touches the saved view config.
 */
export function AssigneeQuickFilter({
	projectId,
	selectedIds,
	onToggle,
	onClear,
}: AssigneeQuickFilterProps) {
	const { t } = useTranslation("projects");
	const [listOpen, setListOpen] = useState(false);
	// The strip reads the head of the team; the list has its own search, kept
	// apart so typing there does not reshuffle the avatars.
	const { members } = useMemberSearch(projectId, true);
	const search = useMemberSearch(projectId, listOpen);
	const { data: total } = useQuery(projectMemberTotalQueryOptions(projectId));

	// Members picked from the list may sit past the strip's first page.
	const known = useMemo(() => {
		const byId = new Map(members.map((m) => [m.id, m]));
		for (const m of search.members) if (!byId.has(m.id)) byId.set(m.id, m);
		return [...byId.values()];
	}, [members, search.members]);
	const shown = useMemo(
		() => visibleMembers(known, selectedIds, MAX_AVATARS),
		[known, selectedIds],
	);
	if (members.length === 0) return null;

	const anySelected = selectedIds.length > 0;
	const unassignedSelected = selectedIds.includes(UNASSIGNED_ASSIGNEE_ID);
	const unassignedLabel = t("layout.shell.assigneeQuickFilter.unassigned");
	const hiddenCount =
		Math.max(total ?? members.length, members.length) - shown.length;
	const hiddenSelected = selectedIds.some(
		(id) => id !== UNASSIGNED_ASSIGNEE_ID && !shown.some((m) => m.id === id),
	);

	return (
		<fieldset className="m-0 flex min-w-0 items-center gap-1.5 border-0 p-0">
			<legend className="sr-only">
				{t("layout.shell.assigneeQuickFilter.label")}
			</legend>
			{/* Side by side, not overlapping: the ring of a selected avatar would
			    otherwise cut into its neighbour's. */}
			<TooltipProvider delay={200}>
				<div className="flex items-center gap-1.5">
					<Tooltip>
						<TooltipTrigger
							render={
								<button
									type="button"
									aria-pressed={unassignedSelected}
									aria-label={unassignedLabel}
									onClick={() => onToggle(UNASSIGNED_ASSIGNEE_ID)}
									className={cn(
										avatarButtonClass(unassignedSelected, anySelected),
										"flex size-6 items-center justify-center border border-dashed border-muted-foreground/50 text-muted-foreground",
									)}
								/>
							}
						>
							<User className="size-3.5" />
						</TooltipTrigger>
						<TooltipContent side="bottom">{unassignedLabel}</TooltipContent>
					</Tooltip>
					{shown.map((m) => {
						const selected = selectedIds.includes(m.id);
						const name = memberName(m);
						return (
							<Tooltip key={m.id}>
								<TooltipTrigger
									render={
										<button
											type="button"
											aria-pressed={selected}
											aria-label={t(
												"layout.shell.assigneeQuickFilter.filterBy",
												{ name },
											)}
											onClick={() => onToggle(m.id)}
											className={avatarButtonClass(selected, anySelected)}
										/>
									}
								>
									<EntityAvatar {...memberAvatar(m)} size="sm" />
								</TooltipTrigger>
								<TooltipContent side="bottom">{name}</TooltipContent>
							</Tooltip>
						);
					})}
					{hiddenCount > 0 && (
						<Popover open={listOpen} onOpenChange={setListOpen}>
							<PopoverTrigger
								type="button"
								aria-label={t("layout.shell.assigneeQuickFilter.more", {
									count: hiddenCount,
								})}
								title={t("layout.shell.assigneeQuickFilter.more", {
									count: hiddenCount,
								})}
								className={cn(
									avatarButtonClass(hiddenSelected, false),
									"flex h-6 min-w-6 items-center justify-center bg-muted px-1 text-[10px] font-semibold tabular-nums text-muted-foreground hover:text-foreground",
								)}
							>
								+{hiddenCount}
							</PopoverTrigger>
							<PopoverContent
								className="w-56 rounded-xl border border-border/60 p-1 shadow-lg"
								align="start"
							>
								<SearchableList
									multiple
									remote={search}
									items={search.members.map((m) => ({
										key: m.id,
										label: memberName(m),
										selected: selectedIds.includes(m.id),
										onSelect: () => onToggle(m.id),
										content: (
											<>
												<EntityAvatar {...memberAvatar(m)} size="xs" />
												<span className="flex-1 truncate text-left">
													{memberName(m)}
												</span>
											</>
										),
									}))}
								/>
							</PopoverContent>
						</Popover>
					)}
				</div>
			</TooltipProvider>
			{onClear && selectedIds.length > 0 && (
				<button
					type="button"
					onClick={onClear}
					className="rounded-md px-1.5 py-0.5 text-xs font-medium text-muted-foreground hover:bg-muted/60 hover:text-foreground transition-all duration-150"
				>
					{t("layout.shell.assigneeQuickFilter.clear")}
				</button>
			)}
		</fieldset>
	);
}
