import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { FolderInput, FolderKanban, MoreHorizontal, Star } from "lucide-react";
import { Trans, useTranslation } from "react-i18next";
import { EntityAvatar } from "@/components/shared/entity-avatar";
import { Button } from "@/components/ui/button";
import {
	DropdownMenu,
	DropdownMenuContent,
	DropdownMenuItem,
	DropdownMenuRadioGroup,
	DropdownMenuRadioItem,
	DropdownMenuSeparator,
	DropdownMenuSub,
	DropdownMenuSubContent,
	DropdownMenuSubTrigger,
	DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { useCanAssignProjectRole } from "@/hooks/use-can-assign-project-role";
import { useProjectPermissions } from "@/hooks/use-project-permissions";
import { isForbiddenError } from "@/lib/api-error";
import { showErrorToast } from "@/lib/notify";
import {
	moveProjectToGroup,
	type Project,
	projectShortlistQueryOptions,
	setProjectStarred,
} from "@/lib/project-api";
import { canAddProjectsTo, type ProjectGroup } from "@/lib/project-group-api";
import { projectAvatar } from "@/lib/provider-logos";
import { cn } from "@/lib/utils";

export function ProjectCard({
	project,
	groups,
	starred,
	showGroup = false,
}: {
	project: Project;
	groups: ProjectGroup[];
	/** Undefined while it is not known, which hides the star. */
	starred: boolean | undefined;
	/** Name the project's group, where the card stands outside of it. */
	showGroup?: boolean;
}) {
	const { t } = useTranslation("projects");
	const queryClient = useQueryClient();
	const star = useMutation({
		mutationFn: (next: boolean) => setProjectStarred(project.id, next),
		// Quick clicks reach the server in the order they were made.
		scope: { id: `star-project-${project.id}` },
		onSuccess: () =>
			queryClient.invalidateQueries({
				queryKey: projectShortlistQueryOptions.queryKey,
			}),
	});
	const isStarred = star.isPending ? star.variables : starred;
	const group = groups.find((g) => g.id === project.project_group_id);

	return (
		<li className="relative flex flex-col gap-2.5 rounded-xl border border-border/60 bg-card p-4 transition-colors hover:border-primary/40 hover:bg-primary/[0.02]">
			<div className="flex items-start gap-3">
				<EntityAvatar
					{...projectAvatar(project)}
					fallback={<FolderKanban className="size-4" />}
					shape="rounded"
				/>
				<div className="min-w-0 flex-1">
					{/* The link covers the card. */}
					<Link
						to="/projects/$projectId"
						params={{ projectId: project.id }}
						className="block text-sm leading-snug font-semibold break-words text-foreground outline-none after:absolute after:inset-0 after:rounded-xl focus-visible:after:ring-2 focus-visible:after:ring-primary/40"
					>
						{project.name}
					</Link>
					<p className="mt-0.5 line-clamp-2 text-xs break-words text-muted-foreground">
						<span className="font-[JetBrains_Mono,monospace]">
							{project.task_id_prefix}
						</span>
						{showGroup && group && <> · {group.name}</>}
					</p>
				</div>
				<div className="relative z-10 -mt-1 -mr-2 flex shrink-0">
					{isStarred !== undefined && (
						<Button
							variant="ghost"
							size="icon-xs"
							// The name stays the same; aria-pressed carries the state.
							aria-label={t("projectGroups.card.star", { name: project.name })}
							aria-pressed={isStarred}
							onClick={() => star.mutate(!isStarred)}
							className="text-muted-foreground"
						>
							<Star
								className={cn(
									"size-3.5",
									isStarred && "fill-amber-400 text-amber-400",
								)}
							/>
						</Button>
					)}
					<CardMenu project={project} groups={groups} />
				</div>
			</div>
			{project.description && (
				<p className="line-clamp-2 text-xs leading-relaxed break-words text-muted-foreground">
					{project.description}
				</p>
			)}
			{project.open_task_count !== undefined && (
				<p className="mt-auto text-xs text-muted-foreground">
					<Trans
						t={t}
						i18nKey="projectGroups.card.openTasks"
						count={project.open_task_count}
						components={{
							n: <span className="font-medium tabular-nums text-foreground" />,
						}}
					/>
				</p>
			)}
		</li>
	);
}

function CardMenu({
	project,
	groups,
}: {
	project: Project;
	groups: ProjectGroup[];
}) {
	const { t } = useTranslation("projects");
	const queryClient = useQueryClient();
	const move = useMutation({
		meta: { success: "moved", subject: "project" },
		mutationFn: (groupId: string | null) =>
			moveProjectToGroup(project.id, groupId),
		onError: (error) =>
			showErrorToast({
				title: t("projectGroups.move.failed"),
				description: isForbiddenError(error)
					? t("projectGroups.move.forbidden")
					: undefined,
				error,
			}),
		// Also after a refusal: the group may be gone.
		onSettled: () => queryClient.invalidateQueries({ queryKey: ["projects"] }),
	});

	const current = project.project_group_id ?? null;
	// The current group stays in the list, checked, also when nothing may be
	// moved there.
	const targets = groups.filter((g) => canAddProjectsTo(g) || g.id === current);
	if (targets.length === 0) return null;

	return (
		<DropdownMenu>
			<DropdownMenuTrigger
				render={
					<Button
						variant="ghost"
						size="icon-xs"
						aria-label={t("projectGroups.card.moreActions", {
							name: project.name,
						})}
						disabled={move.isPending}
						focusableWhenDisabled
						className="text-muted-foreground"
					/>
				}
			>
				<MoreHorizontal className="size-3.5" />
			</DropdownMenuTrigger>
			<DropdownMenuContent align="end" className="w-auto max-w-64">
				<MoveToGroupSubmenu
					projectId={project.id}
					groups={targets}
					current={current}
					onMove={move.mutate}
				/>
			</DropdownMenuContent>
		</DropdownMenu>
	);
}

/** Mounted while the menu is open, so the rights on a project are only asked
 *  for when they matter. Which roles one may hand out is not in that answer;
 *  the API refuses the move when it is not all of them. */
function MoveToGroupSubmenu({
	projectId,
	groups,
	current,
	onMove,
}: {
	projectId: string;
	groups: ProjectGroup[];
	current: string | null;
	onMove: (groupId: string | null) => void;
}) {
	const { t } = useTranslation("projects");
	const { hasProjectPermission } = useProjectPermissions(projectId);
	const { canAssignRoles, isLoading } = useCanAssignProjectRole(projectId);
	const canMove = hasProjectPermission("projects:write") && canAssignRoles;
	if (!isLoading && !canMove) {
		return (
			<DropdownMenuItem disabled>
				{t("projectGroups.move.notAllowed")}
			</DropdownMenuItem>
		);
	}

	return (
		<DropdownMenuSub>
			<DropdownMenuSubTrigger disabled={!canMove}>
				<FolderInput />
				{t("projectGroups.move.label")}
			</DropdownMenuSubTrigger>
			<DropdownMenuSubContent className="max-w-64 min-w-48">
				<DropdownMenuRadioGroup
					// "" stands for no group.
					value={current ?? ""}
					onValueChange={(groupId: string) => {
						if (groupId !== (current ?? "")) onMove(groupId || null);
					}}
				>
					{groups.map((g) => (
						<DropdownMenuRadioItem key={g.id} value={g.id} closeOnClick>
							<span className="min-w-0 break-words">{g.name}</span>
						</DropdownMenuRadioItem>
					))}
					<DropdownMenuSeparator />
					<DropdownMenuRadioItem value="" closeOnClick>
						{t("projectGroups.noGroup")}
					</DropdownMenuRadioItem>
				</DropdownMenuRadioGroup>
			</DropdownMenuSubContent>
		</DropdownMenuSub>
	);
}
