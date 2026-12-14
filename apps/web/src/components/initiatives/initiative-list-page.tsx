import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { ChartGantt, List, Plus, Target } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { getPriority } from "@/components/projects/interactions/priority";
import { EntityAvatar } from "@/components/shared/entity-avatar";
import { NoPermissionState } from "@/components/shared/no-permission-state";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { usePermissions } from "@/hooks/use-permissions";
import { currentUserQueryOptions } from "@/lib/auth-api";
import {
	INITIATIVE_STATUSES,
	type Initiative,
	type InitiativeStatus,
	initiativesInfiniteQueryOptions,
} from "@/lib/initiative-api";
import { cn } from "@/lib/utils";
import { COLUMN_HEADING, CountBadge, GroupHeader } from "./group-header";
import { InitiativeFormDialog } from "./initiative-form-dialog";
import {
	elapsedShare,
	formatDay,
	isOverdue,
	percent,
	STATUS_COLORS,
	STATUS_LABEL_KEYS,
} from "./initiative-meta";
import { PickMenu, useStatusOptions } from "./pills";
import { PortfolioTimeline } from "./portfolio-timeline";
import { ProgressBar } from "./progress-bar";
import { ViewTabs } from "./view-tabs";

export interface InitiativeListSearch {
	view?: "timeline";
	status?: InitiativeStatus;
	owner?: "me";
}

export function parseInitiativeListSearch(
	search: Record<string, unknown>,
): InitiativeListSearch {
	const out: InitiativeListSearch = {};
	if (search.view === "timeline") out.view = "timeline";
	const status = INITIATIVE_STATUSES.find((s) => s === search.status);
	if (status) out.status = status;
	if (search.owner === "me") out.owner = "me";
	return out;
}

export function InitiativeListPage({
	search,
}: {
	search: InitiativeListSearch;
}) {
	const { t } = useTranslation("initiatives");
	const navigate = useNavigate();
	const { hasPermission, isLoading: permissionsLoading } = usePermissions();
	const canRead = hasPermission("initiatives:read");
	const canWrite = hasPermission("initiatives:write");
	const { data: me } = useQuery(currentUserQueryOptions);
	// The status a new initiative starts in; null while the dialog is closed.
	const [creating, setCreating] = useState<InitiativeStatus | null>(null);
	const statusOptions = useStatusOptions();

	const query = useInfiniteQuery({
		...initiativesInfiniteQueryOptions({
			status: search.status,
			ownerId: search.owner === "me" ? me?.id : undefined,
		}),
		enabled: canRead && (search.owner !== "me" || !!me),
	});
	const items = query.data?.pages.flatMap((p) => p.items) ?? [];
	const view = search.view ?? "table";

	const setSearch = (patch: Partial<InitiativeListSearch>) =>
		navigate({
			to: "/initiatives",
			search: parseInitiativeListSearch({ ...search, ...patch }),
			replace: true,
		});
	const open = (id: string) =>
		navigate({
			to: "/initiatives/$initiativeId",
			params: { initiativeId: id },
		});

	if (!permissionsLoading && !canRead) {
		return (
			<div className="px-8 py-8">
				<NoPermissionState title={t("noPermission")} />
			</div>
		);
	}

	const loadMore = {
		hasMore: !!query.hasNextPage,
		isLoadingMore: query.isFetchingNextPage,
		onLoadMore: () => void query.fetchNextPage(),
	};

	return (
		<div className="flex h-full flex-col overflow-hidden">
			<div className="shrink-0 border-b border-border/50 px-8 py-5">
				<div className="flex flex-wrap items-center gap-3">
					<h1 className="min-w-[8rem] flex-1 font-[Syne] text-2xl font-bold tracking-tight">
						{t("title")}
					</h1>
					{canWrite && (
						<button
							type="button"
							onClick={() => setCreating("proposed")}
							className="flex items-center gap-1.5 rounded-lg border border-dashed border-border/60 bg-muted/10 px-3 py-1.5 text-xs font-semibold text-muted-foreground hover:border-primary/50 hover:bg-primary/5 hover:text-primary"
						>
							<Plus className="size-3.5 shrink-0" />
							{t("list.new")}
						</button>
					)}
				</div>
				<p className="mt-1 text-sm text-muted-foreground">{t("subtitle")}</p>
			</div>

			<div className="flex shrink-0 items-center border-b border-border/50 bg-muted/20 px-4">
				<ViewTabs
					label={t("list.viewLabel")}
					value={view}
					options={[
						{
							value: "table",
							label: t("list.views.table"),
							icon: <List className="size-3.5" />,
						},
						{
							value: "timeline",
							label: t("list.views.timeline"),
							icon: <ChartGantt className="size-3.5" />,
						},
					]}
					onChange={(v) =>
						void setSearch({ view: v === "timeline" ? v : undefined })
					}
				/>
			</div>

			<div className="flex shrink-0 flex-wrap items-center gap-3 border-b border-border/50 px-4 py-1.5">
				<PickMenu
					variant="chip"
					label={t("fields.status")}
					value={search.status ?? ""}
					options={[
						{ value: "", label: t("list.allStatuses") },
						...statusOptions,
					]}
					onChange={(v) =>
						void setSearch({
							status: (v || undefined) as InitiativeStatus | undefined,
						})
					}
				/>
				<PickMenu
					variant="chip"
					label={t("fields.owner")}
					value={search.owner ?? ""}
					options={[
						{ value: "", label: t("list.anyOwner") },
						{ value: "me", label: t("list.ownedByMe") },
					]}
					onChange={(v) =>
						void setSearch({ owner: v === "me" ? "me" : undefined })
					}
				/>
			</div>

			{query.isError ? (
				<div className="m-6 rounded-xl border border-destructive/20 bg-destructive/5 py-10 text-center text-sm text-destructive">
					{t("loadError")}
					<div className="mt-2">
						<Button variant="outline" size="sm" onClick={() => query.refetch()}>
							{t("retry")}
						</Button>
					</div>
				</div>
			) : query.isPending ? (
				<div className="space-y-2 p-4">
					{[0, 1, 2].map((i) => (
						<Skeleton key={i} className="h-11 w-full" />
					))}
				</div>
			) : view === "timeline" ? (
				<div className="min-h-0 flex-1">
					<PortfolioTimeline
						initiatives={items}
						canEdit={canWrite}
						onOpen={open}
						pagination={loadMore}
					/>
				</div>
			) : items.length === 0 ? (
				<div className="m-6 flex flex-col items-center gap-2 rounded-xl border border-dashed border-border/50 py-12 text-center">
					<Target className="size-6 text-muted-foreground" />
					<p className="text-sm font-medium">{t("list.empty")}</p>
					<p className="max-w-sm text-xs text-muted-foreground">
						{t("list.emptyHint")}
					</p>
				</div>
			) : (
				<div className="relative min-h-0 flex-1 overflow-auto pb-8">
					<InitiativeTable
						items={items}
						onCreate={canWrite ? setCreating : undefined}
					/>
					{loadMore.hasMore && (
						<button
							type="button"
							disabled={loadMore.isLoadingMore}
							onClick={loadMore.onLoadMore}
							className="flex w-full justify-center border-t border-border/50 py-2 text-xs font-medium text-muted-foreground hover:bg-primary/5 hover:text-primary disabled:opacity-50"
						>
							{t("loadMore")}
						</button>
					)}
				</div>
			)}

			{creating && (
				<InitiativeFormDialog
					defaultStatus={creating}
					onClose={() => setCreating(null)}
					onSaved={(saved) => void open(saved.id)}
				/>
			)}
		</div>
	);
}

/** The order the groups are read in: what is moving now comes first. */
const GROUP_ORDER: InitiativeStatus[] = [
	"active",
	"proposed",
	"paused",
	"completed",
	"canceled",
];

/** Title, owner, importance, target date and the two progress tracks; the
 *  middle columns fold into the title cell when there is no room for them. */
const ROW =
	"grid grid-cols-[minmax(0,1fr)_9rem] items-center gap-x-4 px-4 sm:grid-cols-[minmax(0,1fr)_8rem_8rem] lg:grid-cols-[minmax(0,1fr)_10rem_8rem_10rem_10rem] xl:grid-cols-[minmax(0,1fr)_11rem_7rem_8rem_13rem_13rem]";

function InitiativeTable({
	items,
	onCreate,
}: {
	items: Initiative[];
	onCreate?: (status: InitiativeStatus) => void;
}) {
	const { t } = useTranslation("initiatives");
	const [closed, setClosed] = useState<InitiativeStatus[]>([]);
	const groups = GROUP_ORDER.map((status) => ({
		status,
		rows: items.filter((i) => i.status === status),
	})).filter((g) => g.rows.length > 0);

	return (
		<>
			{groups.map((group) => {
				const open = !closed.includes(group.status);
				const name = t(STATUS_LABEL_KEYS[group.status]);
				return (
					<section
						key={group.status}
						aria-label={name}
						className="border-b border-border/50"
					>
						<GroupHeader
							name={name}
							color={STATUS_COLORS[group.status]}
							open={open}
							onToggle={() =>
								setClosed((prev) =>
									open
										? [...prev, group.status]
										: prev.filter((s) => s !== group.status),
								)
							}
						>
							<CountBadge>{group.rows.length}</CountBadge>
						</GroupHeader>
						{open && (
							<>
								<ColumnHeadings />
								<ul>
									{group.rows.map((item) => (
										<InitiativeRow key={item.id} item={item} />
									))}
								</ul>
								{onCreate && (
									<button
										type="button"
										onClick={() => onCreate(group.status)}
										className="flex w-full items-center gap-2.5 px-4 py-2.5 text-sm text-muted-foreground hover:bg-muted/30 hover:text-foreground"
									>
										<Plus className="size-3" />
										{t("list.new")}
									</button>
								)}
							</>
						)}
					</section>
				);
			})}
		</>
	);
}

function ColumnHeadings() {
	const { t } = useTranslation("initiatives");
	const { t: tProjects } = useTranslation("projects");
	return (
		<div
			className={cn(
				ROW,
				COLUMN_HEADING,
				"border-y border-border/50 bg-muted/20 py-1.5",
			)}
		>
			<span>{t("fields.title")}</span>
			<span className="hidden lg:block">{t("fields.owner")}</span>
			<span className="hidden truncate xl:block">
				{tProjects("taskDetail.properties.importance")}
			</span>
			<span className="hidden sm:block">{t("fields.targetDate")}</span>
			<span className="truncate">{t("progress.outcome")}</span>
			<span className="hidden truncate lg:block">{t("progress.work")}</span>
		</div>
	);
}

function InitiativeRow({ item }: { item: Initiative }) {
	const { t, i18n } = useTranslation("initiatives");
	const { t: tProjects } = useTranslation("projects");
	const today = elapsedShare(item);
	const overdue = isOverdue(item);
	const priority = getPriority(item.importance);
	const work = item.work.total ? item.work.done / item.work.total : null;

	const track = (
		measure: "outcome" | "work",
		ratio: number | null,
		none: string,
		className?: string,
	) => (
		<div className={cn("flex items-center gap-2", className)}>
			{ratio === null ? (
				<span className="text-xs text-muted-foreground">{none}</span>
			) : (
				<>
					<ProgressBar
						measure={measure}
						label={t(`progress.${measure}`)}
						ratio={ratio}
						today={today}
						className="h-1.5 flex-1"
					/>
					<span className="w-9 shrink-0 text-right text-xs tabular-nums text-muted-foreground">
						{percent(ratio)}%
					</span>
				</>
			)}
		</div>
	);

	return (
		<li
			className={cn(
				ROW,
				"relative min-h-13 border-b border-dashed border-border/50 py-2 hover:bg-muted/30",
			)}
		>
			<div className="min-w-0">
				{/* The link covers the row. */}
				<Link
					to="/initiatives/$initiativeId"
					params={{ initiativeId: item.id }}
					className="line-clamp-2 break-words text-sm font-medium text-foreground after:absolute after:inset-0"
				>
					{item.title}
				</Link>
			</div>
			<div className="hidden min-w-0 items-center gap-2 text-xs lg:flex">
				{item.owner ? (
					<>
						<EntityAvatar name={item.owner.name} size="xs" />
						<span className="truncate">{item.owner.name}</span>
					</>
				) : (
					<span className="text-muted-foreground">—</span>
				)}
			</div>
			<div className="hidden items-center gap-1.5 text-xs font-medium xl:flex">
				{item.importance > 0 ? (
					<>
						<span
							aria-hidden
							className="size-2 shrink-0 rounded-full"
							style={{ background: priority.color }}
						/>
						<span style={{ color: priority.color }}>
							{tProjects(priority.labelKey)}
						</span>
					</>
				) : (
					<span className="text-muted-foreground">—</span>
				)}
			</div>
			<div
				className={cn(
					"hidden text-xs sm:block",
					overdue ? "font-semibold text-destructive" : "text-muted-foreground",
				)}
			>
				{item.target_date ? formatDay(item.target_date, i18n.language) : "—"}
				{overdue && <span className="block">{t("overdue")}</span>}
			</div>
			{track("outcome", item.metric.progress, "—")}
			{track(
				"work",
				work,
				item.work.partial ? t("progress.hidden") : "—",
				"hidden lg:flex",
			)}
		</li>
	);
}
