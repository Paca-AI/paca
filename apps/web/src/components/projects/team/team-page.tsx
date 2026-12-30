import {
	keepPreviousData,
	useInfiniteQuery,
	useMutation,
	useQuery,
	useQueryClient,
} from "@tanstack/react-query";
import { Plus } from "lucide-react";
import { useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { useCanAssignProjectRole } from "@/hooks/use-can-assign-project-role";
import { useDebouncedCallback } from "@/hooks/use-debounced-callback";
import { usePermissions } from "@/hooks/use-permissions";
import { useProjectPermissions } from "@/hooks/use-project-permissions";
import { useRolesByIds } from "@/hooks/use-role-search";
import { isForbiddenError } from "@/lib/api-error";
import { invalidateMemberDirectory } from "@/lib/member-directory";
import {
	type ProjectMember,
	projectMembersInfiniteQueryOptions,
	projectMembersKey,
	projectMemberTotalQueryOptions,
	projectQueryOptions,
	removeProjectMember,
} from "@/lib/project-api";
import { projectGroupsQueryOptions } from "@/lib/project-group-api";
import { projectRolesInfiniteQueryOptions } from "@/lib/role-api";
import { AccessRequests } from "./access-requests";
import { AddMemberDialog } from "./add-member-dialog";
import { RemoveMemberDialog } from "./remove-member-dialog";
import { TeamMembersContent } from "./team-members-content";

export function TeamPage({ projectId }: { projectId: string }) {
	const { t } = useTranslation("projects");
	const queryClient = useQueryClient();
	const [addMemberOpen, setAddMemberOpen] = useState(false);
	const [search, setSearch] = useState("");
	const [roleFilter, setRoleFilter] = useState("");
	const [removingMember, setRemovingMember] = useState<ProjectMember | null>(
		null,
	);

	const { hasPermission, isLoading: isGlobalPermissionsLoading } =
		usePermissions();
	const { hasProjectPermission, isLoading: isProjectPermissionsLoading } =
		useProjectPermissions(projectId);
	const isPermissionsLoading =
		isGlobalPermissionsLoading || isProjectPermissionsLoading;
	const { data: project } = useQuery(projectQueryOptions(projectId));
	const groupId = project?.project_group_id;
	const { data: groups } = useQuery({
		...projectGroupsQueryOptions,
		enabled: !!groupId,
	});
	const canReadMembers =
		hasPermission("project.members:read") ||
		hasProjectPermission("project.members:read");
	const [debouncedSearch, setDebouncedSearch] = useState("");
	const applySearch = useDebouncedCallback(setDebouncedSearch, 300);
	const rolesQuery = useInfiniteQuery(
		projectRolesInfiniteQueryOptions(projectId),
	);
	const filterRoles = useMemo(
		() => rolesQuery.data?.pages.flatMap((p) => p.items) ?? [],
		[rolesQuery.data],
	);
	const roleFilterId = filterRoles.find((r) => r.name === roleFilter)?.id;
	const {
		data: membersPages,
		isLoading: isDataLoading,
		isError,
		error,
		fetchNextPage,
		hasNextPage,
		isFetchingNextPage,
		isFetchNextPageError,
	} = useInfiniteQuery({
		...projectMembersInfiniteQueryOptions(projectId, {
			search: debouncedSearch,
			roleId: roleFilterId,
		}),
		enabled: canReadMembers,
		placeholderData: keepPreviousData,
	});
	const { data: teamTotal } = useQuery({
		...projectMemberTotalQueryOptions(projectId),
		enabled: canReadMembers,
	});
	const members = useMemo(
		() => membersPages?.pages.flatMap((p) => p.items),
		[membersPages],
	);
	const matchingCount = membersPages?.pages[0]?.total_count ?? 0;
	const isLoading = isPermissionsLoading || isDataLoading;
	const noPermission =
		!isPermissionsLoading &&
		(!canReadMembers || (isError && isForbiddenError(error)));

	const canManageMembers =
		hasPermission("project.members:write") ||
		hasProjectPermission("project.members:write");
	const { canAssignRoles } = useCanAssignProjectRole(projectId);
	const canAddMembers = canManageMembers && canAssignRoles;

	const roleChips = useMemo(
		() => filterRoles.map((r) => ({ name: r.name })),
		[filterRoles],
	);
	const roles = useRolesByIds(
		projectId,
		[
			...new Set(
				(members ?? []).flatMap((m) =>
					[...m.roles, ...m.group_roles].map((r) => r.id),
				),
			),
		].slice(0, 100),
	);
	const clearFilters = () => {
		setSearch("");
		setDebouncedSearch("");
		setRoleFilter("");
	};

	const removeMutation = useMutation({
		meta: { success: "removed", subject: "teamMember", silent: true },
		mutationFn: () => {
			if (!removingMember) return Promise.resolve();
			return removeProjectMember(projectId, removingMember.id);
		},
		// Also after an error: the member may have joined the project's group.
		onSettled: async (_data, error) => {
			await queryClient.invalidateQueries({
				queryKey: projectMembersKey(projectId),
			});
			invalidateMemberDirectory(projectId);
			if (!error) setRemovingMember(null);
		},
	});

	return (
		<div className="flex flex-col">
			<div className="relative overflow-hidden border-b border-border/50">
				<div
					className="pointer-events-none absolute inset-0 opacity-50"
					style={{
						backgroundImage:
							"radial-gradient(circle, color-mix(in oklch, var(--color-primary) 12%, transparent) 1px, transparent 1px)",
						backgroundSize: "20px 20px",
						maskImage:
							"radial-gradient(ellipse 70% 100% at 0% 0%, black 20%, transparent 70%)",
					}}
				/>
				<div className="relative flex items-end justify-between px-6 py-8">
					<div>
						<h1 className="font-[Syne] text-2xl font-bold tracking-tight">
							{t("team.title")}
						</h1>
						<p className="mt-1 text-sm text-muted-foreground">
							{project?.name} · {t("team.subtitle")}
						</p>
					</div>
					{canAddMembers ? (
						<Button
							size="sm"
							className="gap-1.5 shadow-sm shadow-primary/20"
							onClick={() => setAddMemberOpen(true)}
						>
							<Plus className="size-3.5" />
							{t("team.addMember")}
						</Button>
					) : null}
				</div>
			</div>

			{canManageMembers && (
				<AccessRequests projectId={projectId} canApprove={canAddMembers} />
			)}

			<TeamMembersContent
				projectId={projectId}
				group={groups?.find((g) => g.id === groupId)}
				noPermission={noPermission}
				isLoading={isLoading}
				members={members}
				search={search}
				debouncedSearch={debouncedSearch}
				roleFilter={roleFilter}
				roleChips={roleChips}
				rolesPagination={{
					hasMore: !!rolesQuery.hasNextPage,
					isLoadingMore: rolesQuery.isFetchingNextPage,
					isError: rolesQuery.isFetchNextPageError,
					onLoadMore: () => void rolesQuery.fetchNextPage(),
				}}
				totalCount={teamTotal}
				matchingCount={matchingCount}
				roles={roles}
				canAddMembers={canAddMembers}
				canManageMembers={canManageMembers}
				canAssignRoles={canAssignRoles}
				hasNextPage={!!hasNextPage}
				isFetchingNextPage={isFetchingNextPage}
				isFetchNextPageError={isFetchNextPageError}
				onSearchChange={(value) => {
					setSearch(value);
					applySearch(value);
				}}
				onRoleChange={setRoleFilter}
				onClear={clearFilters}
				onAddMember={() => setAddMemberOpen(true)}
				onLoadMore={() => void fetchNextPage()}
				onRemove={setRemovingMember}
			/>

			<AddMemberDialog
				open={addMemberOpen}
				onOpenChange={setAddMemberOpen}
				projectId={projectId}
			/>

			<RemoveMemberDialog
				member={removingMember}
				projectName={project?.name}
				isPending={removeMutation.isPending}
				error={removeMutation.error}
				onClose={() => {
					setRemovingMember(null);
					removeMutation.reset();
				}}
				onRemove={() => removeMutation.mutate()}
			/>
		</div>
	);
}
