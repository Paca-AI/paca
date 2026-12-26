import { Plus, Search, Users } from "lucide-react";
import { useTranslation } from "react-i18next";
import { MembersFilters } from "@/components/projects/team/MembersFilters";
import { LoadMoreSentinel } from "@/components/shared/load-more-sentinel";
import { NoPermissionState } from "@/components/shared/no-permission-state";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import type { ProjectMember } from "@/lib/project-api";
import type { ProjectGroup } from "@/lib/project-group-api";
import type { Role } from "@/lib/role-api";
import { MemberRow } from "./member-row";

export function TeamMembersContent({
	projectId,
	group,
	noPermission,
	isLoading,
	members,
	search,
	debouncedSearch,
	roleFilter,
	roleChips,
	rolesPagination,
	totalCount,
	matchingCount,
	roles,
	canAddMembers,
	canManageMembers,
	canAssignRoles,
	hasNextPage,
	isFetchingNextPage,
	isFetchNextPageError,
	onSearchChange,
	onRoleChange,
	onClear,
	onAddMember,
	onLoadMore,
	onRemove,
}: {
	projectId: string;
	group: ProjectGroup | undefined;
	noPermission: boolean;
	isLoading: boolean;
	members: ProjectMember[] | undefined;
	search: string;
	debouncedSearch: string;
	roleFilter: string;
	roleChips: { name: string }[];
	rolesPagination: {
		hasMore: boolean;
		isLoadingMore: boolean;
		isError: boolean;
		onLoadMore: () => void;
	};
	totalCount: number | undefined;
	matchingCount: number;
	roles: Role[];
	canAddMembers: boolean;
	canManageMembers: boolean;
	canAssignRoles: boolean;
	hasNextPage: boolean;
	isFetchingNextPage: boolean;
	isFetchNextPageError: boolean;
	onSearchChange: (value: string) => void;
	onRoleChange: (value: string) => void;
	onClear: () => void;
	onAddMember: () => void;
	onLoadMore: () => void;
	onRemove: (member: ProjectMember) => void;
}) {
	const { t } = useTranslation("projects");

	return (
		<div className="p-6">
			{noPermission ? (
				<NoPermissionState
					icon={Users}
					title={t("team.noPermission.title")}
					description={t("team.noPermission.description")}
				/>
			) : isLoading ? (
				<div className="grid grid-cols-1 gap-2 lg:grid-cols-2">
					{[...Array(4)].map((_, i) => (
						<div
							// biome-ignore lint/suspicious/noArrayIndexKey: static skeleton
							key={i}
							className="flex items-center gap-3 rounded-xl border border-border/50 bg-card px-4 py-3"
						>
							<Skeleton className="size-9 rounded-full shrink-0" />
							<div className="min-w-0 flex-1 space-y-1.5">
								<Skeleton className="h-3.5 w-32" />
								<Skeleton className="h-3 w-20" />
							</div>
							<Skeleton className="h-6 w-24 rounded-full shrink-0" />
							<Skeleton className="size-7 rounded-md shrink-0" />
						</div>
					))}
				</div>
			) : !members?.length && !debouncedSearch.trim() && !roleFilter ? (
				<div className="flex flex-col items-center gap-3 rounded-xl border border-dashed border-border/60 bg-muted/10 py-14">
					<div className="flex size-12 items-center justify-center rounded-xl bg-primary/10">
						<Users className="size-6 text-primary" />
					</div>
					<div className="text-center">
						<p className="text-sm font-medium">{t("team.empty.title")}</p>
						<p className="mt-0.5 text-xs text-muted-foreground">
							{t("team.empty.description")}
						</p>
					</div>
					{canAddMembers ? (
						<Button size="sm" className="gap-1.5 mt-1" onClick={onAddMember}>
							<Plus className="size-3.5" />
							{t("team.empty.addFirstMember")}
						</Button>
					) : null}
				</div>
			) : (
				<div>
					<MembersFilters
						search={search}
						roles={roleChips}
						rolesPagination={rolesPagination}
						totalCount={totalCount}
						selectedRole={roleFilter}
						shownCount={matchingCount}
						onSearchChange={onSearchChange}
						onRoleChange={onRoleChange}
						onClear={onClear}
					/>
					<div className="mb-3 flex items-center justify-between">
						<p className="text-xs font-semibold uppercase tracking-widest text-muted-foreground">
							{t("team.memberCount", { count: matchingCount })}
						</p>
					</div>
					{(members ?? []).length === 0 ? (
						<div className="flex flex-col items-center gap-3 rounded-xl border border-dashed border-border/60 bg-muted/10 py-14">
							<div className="flex size-12 items-center justify-center rounded-xl bg-muted">
								<Search className="size-6 text-muted-foreground/90" />
							</div>
							<div className="text-center">
								<p className="text-sm font-medium">{t("team.noMatch.title")}</p>
								<p className="mt-0.5 text-xs text-muted-foreground">
									{t("team.noMatch.description")}
								</p>
							</div>
							<Button size="sm" variant="outline" onClick={onClear}>
								{t("team.noMatch.clear")}
							</Button>
						</div>
					) : (
						<div className="grid grid-cols-1 gap-2 lg:grid-cols-2">
							{(members ?? []).map((member) => (
								<MemberRow
									key={member.id}
									member={member}
									projectId={projectId}
									group={group}
									roles={roles}
									canManage={canManageMembers}
									canAssignRoles={canAssignRoles}
									highlight={search}
									onRemove={onRemove}
								/>
							))}
						</div>
					)}
					<LoadMoreSentinel
						hasMore={hasNextPage}
						isLoadingMore={isFetchingNextPage}
						isError={isFetchNextPageError}
						onLoadMore={onLoadMore}
					/>
				</div>
			)}
		</div>
	);
}
