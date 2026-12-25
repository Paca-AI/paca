import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import {
	FolderKanban,
	FolderPlus,
	MoreHorizontal,
	Pencil,
	Plus,
	Trash2,
} from "lucide-react";
import {
	type ReactNode,
	type RefObject,
	useEffect,
	useRef,
	useState,
} from "react";
import { useTranslation } from "react-i18next";
import { CountBadge, GroupHeader } from "@/components/initiatives/group-header";
import { CreateProjectDialog } from "@/components/projects/create-project-dialog";
import { LoadMoreSentinel } from "@/components/shared/load-more-sentinel";
import { Button } from "@/components/ui/button";
import {
	DropdownMenu,
	DropdownMenuContent,
	DropdownMenuItem,
	DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Skeleton } from "@/components/ui/skeleton";
import { useCanCreateProject } from "@/hooks/use-can-create-project";
import { usePermissions } from "@/hooks/use-permissions";
import {
	type Project,
	projectShortlistCardsQueryOptions,
	projectsByGroupInfiniteQueryOptions,
} from "@/lib/project-api";
import {
	canAddProjectsTo,
	canManageGroup,
	type ProjectGroup,
	projectGroupsQueryOptions,
} from "@/lib/project-group-api";
import { DeleteGroupDialog, GroupNameDialog } from "./group-dialogs";
import { ProjectCard } from "./project-card";

const NO_GROUPS: ProjectGroup[] = [];
/** As many columns as fit cards wide enough for a long project name. */
const CARD_GRID =
	"grid grid-cols-[repeat(auto-fill,minmax(min(100%,22rem),1fr))] gap-3 px-4";

/** Every project the user can open: their starred ones, then group by group. */
export function ProjectsPage() {
	const { t } = useTranslation("projects");
	const { hasPermission } = usePermissions();
	const projectsQuery = useInfiniteQuery(projectsByGroupInfiniteQueryOptions());
	const groupsQuery = useQuery(projectGroupsQueryOptions);
	const shortlistQuery = useQuery(projectShortlistCardsQueryOptions);
	const [dialog, setDialog] = useState<"project" | "group" | null>(null);
	const titleRef = useRef<HTMLHeadingElement>(null);
	useFocusFallback(titleRef);

	// By id: a project created meanwhile can push another one to the next page,
	// which then comes twice.
	const projects = [
		...new Map(
			projectsQuery.data?.pages.flatMap((p) => p.items).map((p) => [p.id, p]),
		).values(),
	];
	const total = projectsQuery.data?.pages.at(-1)?.total ?? 0;
	const groups = groupsQuery.data ?? NO_GROUPS;
	const canCreateProject = useCanCreateProject();
	// Without it, a group that looks empty may hold projects the user cannot see.
	const seesEveryProject = hasPermission("projects:read");

	// The page works without the stars, so a failed shortlist is no error.
	const starred = shortlistQuery.data?.starred;
	const starredIds = starred && new Set(starred.map((p) => p.id));

	// The server lists the projects group by group, in the order of `groups`,
	// so a group whose first project is not here yet may still get one from the
	// next page. Only after the last page is it known to be empty.
	const allLoaded = !projectsQuery.hasNextPage;
	// A list from an earlier visit may lack projects the user can open by now.
	const isOutdated =
		projectsQuery.isFetching && !projectsQuery.isFetchedAfterMount;
	const isEmpty = projects.length === 0 && groups.length === 0;
	const groupIds = new Set(groups.map((g) => g.id));
	const isGrouped = (p: Project) =>
		!!p.project_group_id && groupIds.has(p.project_group_id);
	const ungrouped = projects.filter((p) => !isGrouped(p));
	const sections = groups
		.map((group) => ({
			group,
			items: projects.filter((p) => p.project_group_id === group.id),
		}))
		.filter(({ items }) => items.length > 0 || allLoaded);

	const cards = (items: Project[], showGroup = false) => (
		<ul className={`${CARD_GRID} pt-1 pb-5`}>
			{items.map((project) => (
				<ProjectCard
					key={project.id}
					project={project}
					groups={groups}
					starred={starredIds?.has(project.id)}
					showGroup={showGroup}
				/>
			))}
		</ul>
	);

	return (
		<div className="flex h-full flex-col overflow-hidden">
			<div className="shrink-0 border-b border-border/50 px-4 py-5 sm:px-8">
				<div className="flex flex-wrap items-center gap-2">
					<h1
						ref={titleRef}
						tabIndex={-1}
						className="min-w-[8rem] flex-1 rounded-sm font-[Syne] text-2xl font-bold tracking-tight outline-none focus-visible:ring-2 focus-visible:ring-primary/40"
					>
						{t("projectGroups.title")}
					</h1>
					{hasPermission("project_groups:write") && (
						<Button
							variant="outline"
							size="sm"
							onClick={() => setDialog("group")}
						>
							<FolderPlus className="size-3.5" />
							{t("projectGroups.newGroup")}
						</Button>
					)}
					{canCreateProject && (
						<Button size="sm" onClick={() => setDialog("project")}>
							<Plus className="size-3.5" />
							{t("projectGroups.newProject")}
						</Button>
					)}
				</div>
				<p className="mt-1 text-sm text-muted-foreground">
					{t("projectGroups.subtitle")}
				</p>
			</div>

			<div className="min-h-0 flex-1 overflow-auto pb-8 sm:px-4">
				{projectsQuery.isPending ||
				groupsQuery.isPending ||
				(isEmpty && isOutdated) ? (
					<div className={`${CARD_GRID} pt-4`}>
						{[0, 1, 2, 3].map((i) => (
							<Skeleton key={i} className="h-36 rounded-xl" />
						))}
					</div>
				) : !projectsQuery.data || !groupsQuery.data ? (
					<div className="mx-4 mt-6 rounded-xl border border-destructive/20 bg-destructive/5 py-10 text-center text-sm text-destructive">
						{t("projectGroups.loadError")}
						<div className="mt-2">
							<Button
								variant="outline"
								size="sm"
								onClick={() => {
									if (projectsQuery.isError) void projectsQuery.refetch();
									if (groupsQuery.isError) void groupsQuery.refetch();
								}}
							>
								{t("projectGroups.retry")}
							</Button>
						</div>
					</div>
				) : isEmpty ? (
					<div className="mx-4 mt-6 flex flex-col items-center gap-2 rounded-xl border border-dashed border-border/50 px-4 py-12 text-center">
						<FolderKanban className="size-6 text-muted-foreground" />
						<p className="text-sm font-medium">{t("projectGroups.empty")}</p>
						<p className="max-w-sm text-xs text-muted-foreground">
							{canCreateProject
								? t("projectGroups.emptyHintCreate")
								: t("projectGroups.emptyHintAsk")}
						</p>
					</div>
				) : (
					<>
						{starred && starred.length > 0 && (
							<Section name={t("projectGroups.starred")} count={starred.length}>
								{cards(starred, true)}
							</Section>
						)}
						{sections.map(({ group, items }) => (
							<Section
								key={group.id}
								name={group.name}
								count={group.project_count}
								menu={canManageGroup(group) && <GroupMenu group={group} />}
							>
								{items.length > 0 ? (
									cards(items)
								) : isOutdated ||
									(projectsQuery.isFetching && group.project_count > 0) ? (
									<div className={`${CARD_GRID} pt-1 pb-5`}>
										<Skeleton className="h-36 rounded-xl" />
									</div>
								) : (
									<p className="mx-4 mt-1 mb-5 flex items-center justify-center gap-2 rounded-xl border border-dashed border-border/60 px-4 py-6 text-xs text-muted-foreground">
										<FolderKanban className="size-4 shrink-0" />
										{seesEveryProject && canAddProjectsTo(group)
											? t("projectGroups.emptyGroupHint")
											: t("projectGroups.emptyGroup")}
									</p>
								)}
							</Section>
						))}
						{ungrouped.length > 0 && (
							<Section
								name={
									groups.length > 0
										? t("projectGroups.noGroup")
										: t("projectGroups.allProjects")
								}
								// They come last, so every grouped project is loaded. Some may
								// have been deleted since, and are missing from the total.
								count={Math.max(
									total - (projects.length - ungrouped.length),
									ungrouped.length,
								)}
							>
								{cards(ungrouped)}
							</Section>
						)}
						<LoadMoreSentinel
							hasMore={projectsQuery.hasNextPage}
							isLoadingMore={projectsQuery.isFetchingNextPage}
							onLoadMore={() => void projectsQuery.fetchNextPage()}
							isError={projectsQuery.isFetchNextPageError}
						/>
					</>
				)}
			</div>

			<CreateProjectDialog
				open={dialog === "project"}
				onOpenChange={(open) => setDialog(open ? "project" : null)}
			/>
			{dialog === "group" && (
				<GroupNameDialog onClose={() => setDialog(null)} />
			)}
		</div>
	);
}

/** Moving a project, removing its star or deleting a group can take the element
 *  that has the focus off the page. `target` takes the focus then. */
function useFocusFallback(target: RefObject<HTMLElement | null>) {
	const last = useRef<EventTarget | null>(null);
	useEffect(() => {
		const remember = (e: FocusEvent) => {
			last.current = e.target;
		};
		document.addEventListener("focusin", remember);
		return () => document.removeEventListener("focusin", remember);
	}, []);
	// After every render, as any of them may have removed the element.
	useEffect(() => {
		const removed = last.current instanceof Node && !last.current.isConnected;
		if (removed && document.activeElement === document.body) {
			target.current?.focus({ preventScroll: true });
		}
	});
}

/** One collapsible group of project cards. */
function Section({
	name,
	count,
	menu,
	children,
}: {
	name: string;
	count: number;
	menu?: ReactNode;
	children: ReactNode;
}) {
	const [open, setOpen] = useState(true);
	return (
		<section
			aria-label={name}
			className="border-b border-border/50 pt-1 last:border-b-0"
		>
			<GroupHeader name={name} open={open} onToggle={() => setOpen(!open)}>
				<CountBadge>{count}</CountBadge>
				{menu}
			</GroupHeader>
			{open && children}
		</section>
	);
}

function GroupMenu({ group }: { group: ProjectGroup }) {
	const { t } = useTranslation("projects");
	const [dialog, setDialog] = useState<"rename" | "delete" | null>(null);
	return (
		<>
			<DropdownMenu>
				<DropdownMenuTrigger
					render={
						<Button
							variant="ghost"
							size="icon-xs"
							aria-label={t("projectGroups.groupActions", {
								name: group.name,
							})}
							className="-ml-1 text-muted-foreground"
						/>
					}
				>
					<MoreHorizontal className="size-3.5" />
				</DropdownMenuTrigger>
				<DropdownMenuContent align="end" className="w-auto">
					<DropdownMenuItem onClick={() => setDialog("rename")}>
						<Pencil />
						{t("projectGroups.rename")}
					</DropdownMenuItem>
					<DropdownMenuItem
						variant="destructive"
						onClick={() => setDialog("delete")}
					>
						<Trash2 />
						{t("projectGroups.delete")}
					</DropdownMenuItem>
				</DropdownMenuContent>
			</DropdownMenu>
			{dialog === "rename" && (
				<GroupNameDialog group={group} onClose={() => setDialog(null)} />
			)}
			{dialog === "delete" && (
				<DeleteGroupDialog group={group} onClose={() => setDialog(null)} />
			)}
		</>
	);
}
