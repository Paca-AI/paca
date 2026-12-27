import {
	keepPreviousData,
	useInfiniteQuery,
	useQuery,
} from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Plus, Search, Users } from "lucide-react";
import { type ReactNode, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { LoadMoreSentinel } from "@/components/shared/load-more-sentinel";
import { NoPermissionState } from "@/components/shared/no-permission-state";
import {
	Breadcrumb,
	BreadcrumbItem,
	BreadcrumbList,
	BreadcrumbPage,
	BreadcrumbSeparator,
} from "@/components/ui/breadcrumb";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { useDebouncedCallback } from "@/hooks/use-debounced-callback";
import { usePermissions } from "@/hooks/use-permissions";
import { useRolesByIds } from "@/hooks/use-role-search";
import { isForbiddenError } from "@/lib/api-error";
import {
	canManageGroupMembers,
	canReadGroupMembers,
	type ProjectGroup,
	projectGroupMembersInfiniteQueryOptions,
	projectGroupsQueryOptions,
} from "@/lib/project-group-api";
import { LoadError } from "../load-error";
import { useFocusFallback } from "../use-focus-fallback";
import { AddGroupMemberDialog } from "./add-group-member-dialog";
import { GroupMemberRow } from "./group-member-row";

const LIST = "grid grid-cols-1 gap-2 lg:grid-cols-2";

/** Who has access to the projects of a group through the group. */
export function GroupMembersPage({ groupId }: { groupId: string }) {
	const { t } = useTranslation("projects");
	const query = useQuery(projectGroupsQueryOptions);
	const group = query.data?.find((g) => g.id === groupId);

	return (
		<div className="flex h-full flex-col overflow-hidden">
			<div className="shrink-0 border-b border-border/50 bg-muted/20 px-4 py-2.5 sm:px-8">
				<Breadcrumb>
					<BreadcrumbList className="gap-1.5 text-sm">
						<BreadcrumbItem>
							<Link to="/projects" className="hover:text-foreground">
								{t("projectGroups.title")}
							</Link>
						</BreadcrumbItem>
						{group && (
							<>
								<BreadcrumbSeparator />
								<BreadcrumbItem className="min-w-0">
									<BreadcrumbPage className="font-medium break-words">
										{group.name}
									</BreadcrumbPage>
								</BreadcrumbItem>
							</>
						)}
					</BreadcrumbList>
				</Breadcrumb>
			</div>
			<div className="min-h-0 flex-1 overflow-auto pb-8">
				{group ? (
					<GroupMembers group={group} />
				) : query.isPending || query.isFetching ? (
					<div className="px-4 py-5 sm:px-8">
						<Skeleton className="mb-8 h-8 w-64 max-w-full" />
						<ListSkeleton />
					</div>
				) : query.data ? (
					<Message icon={<Users className="size-6" />}>
						{t("projectGroups.membersPage.notFound")}
						<Button
							variant="outline"
							size="sm"
							nativeButton={false}
							render={<Link to="/projects" />}
						>
							{t("projectGroups.membersPage.back")}
						</Button>
					</Message>
				) : (
					<LoadError
						message={t("projectGroups.membersPage.loadError")}
						onRetry={() => void query.refetch()}
					/>
				)}
			</div>
		</div>
	);
}

function GroupMembers({ group }: { group: ProjectGroup }) {
	const { t } = useTranslation("projects");
	const { hasPermission } = usePermissions();
	const [adding, setAdding] = useState(false);
	const titleRef = useRef<HTMLHeadingElement>(null);
	useFocusFallback(titleRef);
	const [search, setSearch] = useState("");
	const [appliedSearch, setAppliedSearch] = useState("");
	const applySearch = useDebouncedCallback(setAppliedSearch, 300);
	const changeSearch = (value: string) => {
		setSearch(value);
		applySearch(value.trim());
	};

	const isSearching = !!search || !!appliedSearch;
	const canRead = canReadGroupMembers(group);
	const canManage = canManageGroupMembers(group);
	const query = useInfiniteQuery({
		...projectGroupMembersInfiniteQueryOptions(group.id, appliedSearch),
		enabled: canRead,
		placeholderData: keepPreviousData,
	});
	const members = query.data?.pages.flatMap((page) => page.items) ?? [];
	// Only adds the look and the description of each role to its badge.
	const roles = useRolesByIds(
		undefined,
		[...new Set(members.flatMap((m) => m.roles.map((role) => role.id)))].slice(
			0,
			100,
		),
		hasPermission("roles:read"),
	);
	const loadError = (
		<LoadError
			message={t("projectGroups.membersPage.loadError")}
			onRetry={() => void query.refetch()}
		/>
	);
	const addButton = canManage && (
		<Button size="sm" onClick={() => setAdding(true)}>
			<Plus className="size-3.5" />
			{t("team.addMemberDialog.addMember")}
		</Button>
	);

	return (
		<div className="px-4 py-5 sm:px-8">
			<div className="flex flex-wrap items-start gap-x-4 gap-y-3">
				<div className="min-w-[12rem] flex-1">
					<h1
						ref={titleRef}
						tabIndex={-1}
						className="rounded-sm font-[Syne] text-2xl font-bold tracking-tight break-words outline-none focus-visible:ring-2 focus-visible:ring-primary/40"
					>
						{group.name}
					</h1>
					<p className="mt-1 max-w-3xl text-sm text-muted-foreground">
						{t("projectGroups.membersPage.subtitle")}
					</p>
				</div>
				{canRead && addButton}
			</div>

			<div className="mt-6">
				{!canRead || (query.isError && isForbiddenError(query.error)) ? (
					<NoPermissionState
						icon={Users}
						title={t("projectGroups.membersPage.noPermission")}
					/>
				) : query.isPending ? (
					<ListSkeleton />
				) : !query.data && !isSearching ? (
					loadError
				) : members.length === 0 && !isSearching && !query.isPlaceholderData ? (
					<Message icon={<Users className="size-6" />}>
						<p className="font-medium text-foreground">
							{t("team.empty.title")}
						</p>
						{canManage && (
							<p className="max-w-sm text-xs">
								{t("projectGroups.membersPage.emptyHint")}
							</p>
						)}
						{addButton}
					</Message>
				) : (
					<>
						<div className="relative mb-4 max-w-md">
							<Search className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground" />
							<Input
								type="search"
								value={search}
								onChange={(e) => changeSearch(e.target.value)}
								placeholder={t("team.filters.searchPlaceholder")}
								aria-label={t("team.filters.searchLabel")}
								className="pl-8"
							/>
						</div>
						{!query.data ? (
							loadError
						) : members.length === 0 ? (
							<Message icon={<Search className="size-6" />}>
								<p role="status">{t("team.noMatch.title")}</p>
							</Message>
						) : (
							<ul aria-label={t("projectGroups.members")} className={LIST}>
								{members.map((member) => (
									<GroupMemberRow
										key={member.account_id}
										group={group}
										member={member}
										roles={roles}
										highlight={appliedSearch}
									/>
								))}
							</ul>
						)}
						<LoadMoreSentinel
							hasMore={query.hasNextPage}
							isLoadingMore={query.isFetchingNextPage}
							isError={query.isFetchNextPageError}
							onLoadMore={() => void query.fetchNextPage()}
						/>
					</>
				)}
			</div>
			{adding && (
				<AddGroupMemberDialog group={group} onClose={() => setAdding(false)} />
			)}
		</div>
	);
}

function ListSkeleton() {
	return (
		<div className={LIST}>
			{[0, 1, 2, 3].map((i) => (
				<Skeleton key={i} className="h-16 rounded-xl" />
			))}
		</div>
	);
}

function Message({ icon, children }: { icon: ReactNode; children: ReactNode }) {
	return (
		<div className="m-4 flex flex-col items-center gap-3 rounded-xl border border-dashed border-border/60 px-4 py-12 text-center text-sm text-muted-foreground">
			{icon}
			{children}
		</div>
	);
}
