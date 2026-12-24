import {
	useInfiniteQuery,
	useMutation,
	useQuery,
	useQueryClient,
} from "@tanstack/react-query";
import { createFileRoute, Link } from "@tanstack/react-router";
import {
	ArrowRight,
	Bot,
	FolderKanban,
	GitMerge,
	Layers,
	Plus,
	Users,
	Zap,
} from "lucide-react";
import { type ComponentType, type ReactNode, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { AssignedTasksList } from "@/components/home/assigned-tasks-list";
import { summarizeDueDates } from "@/components/home/due-dates";
import { DueSoonCard } from "@/components/home/due-soon-card";
import { LegacyPluginsBanner } from "@/components/home/LegacyPluginsBanner";
import { Sparkline, weekDelta } from "@/components/home/sparkline";
import { UpdateBanner } from "@/components/home/UpdateBanner";
import { WaitingTasksList } from "@/components/home/waiting-tasks-list";
import { EntityAvatar } from "@/components/shared/entity-avatar";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import {
	Dialog,
	DialogClose,
	DialogContent,
	DialogDescription,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Separator } from "@/components/ui/separator";
import { Spinner } from "@/components/ui/spinner";
import { Textarea } from "@/components/ui/textarea";
import { useConversationAccess } from "@/hooks/use-conversation-access";
import { usePermissions } from "@/hooks/use-permissions";
import { myPermissionsQueryOptions } from "@/lib/admin-api";
import { ApiErrorCode, getApiErrorCode } from "@/lib/api-error";
import { currentUserQueryOptions } from "@/lib/auth-api";
import { formatDate } from "@/lib/format-date";
import { assignedTasksQueryOptions } from "@/lib/interaction-api";
import {
	createProject,
	type Project,
	projectsInfiniteQueryOptions,
	workspaceStatsQueryOptions,
	workspaceTrendQueryOptions,
} from "@/lib/project-api";
import { projectAvatar } from "@/lib/provider-logos";
import { cn } from "@/lib/utils";

export const Route = createFileRoute("/_authenticated/home/")({
	loader: async ({ context: { queryClient } }) => {
		await Promise.all([
			queryClient.ensureInfiniteQueryData(projectsInfiniteQueryOptions()),
			queryClient.ensureQueryData(workspaceStatsQueryOptions()),
			queryClient.ensureInfiniteQueryData(assignedTasksQueryOptions()),
			// Decides whether the AI Agents card shows, so it is ready before the
			// cards are laid out. Never throws: a failure counts as no permission.
			queryClient.prefetchQuery(myPermissionsQueryOptions),
		]);
		// Not awaited: the charts are a nice-to-have and shouldn't hold up the
		// page; the cards render without them until the series arrive.
		void queryClient.prefetchQuery(workspaceTrendQueryOptions());
	},
	component: HomePage,
});

// ── Create Project Dialog ─────────────────────────────────────────────────────

/** Mirrors the backend suggestPrefix logic: first letter of each word (up to 4)
 *  or first 4 chars of a single word, uppercased. */
function suggestPrefix(name: string): string {
	const clean = name.replace(/[^a-zA-Z0-9 ]/g, " ").trim();
	const words = clean.split(/\s+/).filter(Boolean);
	if (words.length === 0) return "";
	if (words.length === 1) return words[0].slice(0, 4).toUpperCase();
	return words
		.slice(0, 4)
		.map((w) => w[0])
		.join("")
		.toUpperCase();
}

export function CreateProjectDialog({
	open,
	onOpenChange,
}: {
	open: boolean;
	onOpenChange: (open: boolean) => void;
}) {
	const { t } = useTranslation("shared");
	const queryClient = useQueryClient();
	const [name, setName] = useState("");
	const [description, setDescription] = useState("");
	const [prefix, setPrefix] = useState("");
	const [prefixTouched, setPrefixTouched] = useState(false);
	const [nameError, setNameError] = useState<string | null>(null);
	const [prefixError, setPrefixError] = useState<string | null>(null);
	const [error, setError] = useState<string | null>(null);

	const reset = () => {
		setName("");
		setDescription("");
		setPrefix("");
		setPrefixTouched(false);
		setNameError(null);
		setPrefixError(null);
		setError(null);
	};

	const mutation = useMutation({
		meta: { success: "created", subject: "project" },
		mutationFn: () => {
			if (!name.trim()) throw new Error("name_required");
			return createProject({
				name: name.trim(),
				description: description.trim() || undefined,
				task_id_prefix: prefixTouched ? prefix.trim() || undefined : undefined,
			});
		},
		onSuccess: async () => {
			await queryClient.invalidateQueries({ queryKey: ["projects"] });
			onOpenChange(false);
			reset();
		},
		onError: (err: unknown) => {
			setNameError(null);
			setPrefixError(null);
			setError(null);
			if ((err as Error).message === "name_required") {
				setNameError(t("home.createDialog.errors.nameRequired"));
				return;
			}
			const code = getApiErrorCode(err);
			if (code === ApiErrorCode.ProjectNameTaken) {
				setNameError(t("home.createDialog.errors.nameTaken"));
				return;
			}
			if (code === ApiErrorCode.ProjectNameInvalid) {
				setNameError(t("home.createDialog.errors.nameInvalid"));
				return;
			}
			if (code === ApiErrorCode.ProjectPrefixTaken) {
				setPrefixError(t("home.createDialog.errors.prefixTaken"));
				return;
			}
			if (code === ApiErrorCode.ProjectPrefixInvalid) {
				setPrefixError(t("home.createDialog.errors.prefixInvalid"));
				return;
			}
			setError(t("home.createDialog.errors.generic"));
		},
	});

	return (
		<Dialog
			open={open}
			onOpenChange={(o) => {
				onOpenChange(o);
				if (!o) reset();
			}}
		>
			<DialogContent className="sm:max-w-md">
				<DialogHeader>
					<div className="flex size-10 items-center justify-center rounded-xl bg-primary/10 mb-2">
						<FolderKanban className="size-5 text-primary" />
					</div>
					<DialogTitle className="font-[Syne]">
						{t("home.createDialog.title")}
					</DialogTitle>
					<DialogDescription>
						{t("home.createDialog.description")}
					</DialogDescription>
				</DialogHeader>
				<div className="space-y-4">
					<div className="space-y-1.5">
						<Label htmlFor="project-name">
							{t("home.createDialog.nameLabel")}
						</Label>
						<Input
							id="project-name"
							value={name}
							onChange={(e) => {
								const val = e.target.value;
								setName(val);
								setNameError(null);
								if (!prefixTouched) {
									setPrefix(suggestPrefix(val));
									setPrefixError(null);
								}
							}}
							placeholder={t("home.createDialog.namePlaceholder")}
							autoFocus
							className={
								nameError
									? "border-destructive focus-visible:ring-destructive/30"
									: ""
							}
							onKeyDown={(e) => {
								if (e.key === "Enter") mutation.mutate();
							}}
						/>
						{nameError ? (
							<p className="text-xs text-destructive">{nameError}</p>
						) : null}
					</div>
					<div className="space-y-1.5">
						<Label htmlFor="project-prefix">
							{t("home.createDialog.prefixLabel")}{" "}
							<span className="text-muted-foreground font-normal">
								{t("home.createDialog.prefixHint")}
							</span>
						</Label>
						<div className="flex items-center gap-2">
							<Input
								id="project-prefix"
								value={prefix}
								onChange={(e) => {
									setPrefix(
										e.target.value
											.toUpperCase()
											.replace(/[^A-Z0-9]/g, "")
											.slice(0, 10),
									);
									setPrefixTouched(true);
									setPrefixError(null);
								}}
								placeholder={t("home.createDialog.prefixPlaceholder")}
								className={cn(
									"font-[JetBrains_Mono,monospace] uppercase w-32",
									prefixError
										? "border-destructive focus-visible:ring-destructive/30"
										: "",
								)}
								maxLength={10}
							/>
							{prefix ? (
								<span className="text-xs text-muted-foreground">
									{t("home.createDialog.prefixExampleLead")}{" "}
									<span className="font-[JetBrains_Mono,monospace] font-semibold text-foreground">
										{prefix}-1
									</span>
									,{" "}
									<span className="font-[JetBrains_Mono,monospace] font-semibold text-foreground">
										{prefix}-2
									</span>
									…
								</span>
							) : null}
						</div>
						{prefixError ? (
							<p className="text-xs text-destructive">{prefixError}</p>
						) : null}
					</div>
					<div className="space-y-1.5">
						<Label htmlFor="project-description">
							{t("home.createDialog.descriptionLabel")}{" "}
							<span className="text-muted-foreground font-normal">
								{t("home.createDialog.optionalHint")}
							</span>
						</Label>
						<Textarea
							id="project-description"
							value={description}
							onChange={(e) => setDescription(e.target.value)}
							placeholder={t("home.createDialog.descriptionPlaceholder")}
							rows={3}
							className="resize-none"
						/>
					</div>
					{error ? (
						<p className="text-xs text-destructive bg-destructive/10 rounded-lg px-3 py-2">
							{error}
						</p>
					) : null}
				</div>
				<DialogFooter>
					<DialogClose
						render={
							<Button
								variant="outline"
								size="sm"
								disabled={mutation.isPending}
							/>
						}
					>
						{t("home.createDialog.cancel")}
					</DialogClose>
					<Button
						size="sm"
						disabled={mutation.isPending || !name.trim()}
						onClick={() => mutation.mutate()}
						className="gap-1.5 shadow-sm shadow-primary/20"
					>
						{mutation.isPending ? (
							<Spinner aria-hidden="true" className="size-3.5" />
						) : (
							<Plus className="size-3.5" />
						)}
						{t("home.createDialog.submit")}
					</Button>
				</DialogFooter>
			</DialogContent>
		</Dialog>
	);
}

// ── Project Row ───────────────────────────────────────────────────────────────

function ProjectRow({ project }: { project: Project }) {
	const { t } = useTranslation("shared");

	const formattedDate = new Date(project.created_at).toLocaleDateString(
		"en-US",
		{ month: "short", day: "numeric", year: "numeric" },
	);

	return (
		<Link
			to="/projects/$projectId"
			params={{ projectId: project.id }}
			className="group flex items-center gap-3 rounded-lg px-2 py-2 transition-colors hover:bg-muted/50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary/40"
		>
			<EntityAvatar
				{...projectAvatar(project)}
				fallback={<FolderKanban className="size-4" />}
				size="default"
				shape="rounded"
				className="font-[Syne]"
			/>
			<div className="min-w-0 flex-1">
				<p className="font-[Syne] text-sm font-bold truncate leading-snug text-foreground">
					{project.name}
				</p>
				<p className="flex gap-1 text-xs text-muted-foreground">
					<span
						className={cn(
							"truncate",
							!project.description && "italic text-muted-foreground/90",
						)}
					>
						{project.description || t("home.projectCard.noDescription")}
					</span>
					<span aria-hidden="true">·</span>
					<span className="shrink-0">{formattedDate}</span>
				</p>
			</div>
			<ArrowRight className="size-3 shrink-0 text-muted-foreground opacity-0 transition-all duration-150 group-hover:translate-x-0.5 group-hover:opacity-60" />
		</Link>
	);
}

// ── Stat Card ─────────────────────────────────────────────────────────────────

function StatCard({
	icon: Icon,
	label,
	value,
	sub,
	iconClass,
	trend,
	increaseIsGood = true,
}: {
	icon: ComponentType<{ className?: string }>;
	label: string;
	value: string | number;
	sub: ReactNode;
	iconClass: string;
	/** Daily values, oldest first; drawn as a sparkline with a 7-day change. */
	trend?: number[];
	/** Whether a rising trend is good news (projects) or bad (open tasks). */
	increaseIsGood?: boolean;
}) {
	const { t, i18n } = useTranslation("shared");
	const delta = trend ? weekDelta(trend) : null;
	const hasChart = trend !== undefined && trend.length > 1;

	return (
		<Card className="border-border/60 py-0">
			<CardContent className="flex items-center gap-3.5 p-4">
				<div
					className={`flex size-9 shrink-0 items-center justify-center rounded-[10px] ${iconClass}`}
				>
					<Icon className="size-4" />
				</div>
				<div className="min-w-0 flex-1">
					<div className="flex items-center gap-2">
						<p className="font-mono text-2xl font-semibold leading-none tracking-tight tabular-nums">
							{value}
						</p>
						{delta !== null ? (
							<span
								className={cn(
									"truncate rounded px-1.5 py-px text-[11px] font-medium tabular-nums",
									delta === 0
										? "bg-muted text-muted-foreground"
										: delta > 0 === increaseIsGood
											? "bg-primary/10 text-primary"
											: "bg-amber-500/10 text-amber-600 dark:text-amber-400",
								)}
							>
								{delta === 0
									? t("home.stats.noChange")
									: t("home.stats.delta", {
											value: new Intl.NumberFormat(i18n.language, {
												signDisplay: "always",
											}).format(delta),
										})}
							</span>
						) : null}
					</div>
					<p className="mt-1.5 truncate text-sm font-medium text-foreground/80">
						{label}
					</p>
					<p className="truncate text-xs text-muted-foreground">{sub}</p>
				</div>
				{hasChart ? (
					<Sparkline
						values={trend}
						label={t("home.stats.trendLabel", { label, count: trend.length })}
						className="shrink-0"
					/>
				) : null}
			</CardContent>
		</Card>
	);
}

const GETTING_STARTED = [
	{
		step: 1,
		titleKey: "home.gettingStarted.steps.createProject.title",
		descriptionKey: "home.gettingStarted.steps.createProject.description",
	},
	{
		step: 2,
		titleKey: "home.gettingStarted.steps.inviteTeam.title",
		descriptionKey: "home.gettingStarted.steps.inviteTeam.description",
	},
	{
		step: 3,
		titleKey: "home.gettingStarted.steps.configureAgent.title",
		descriptionKey: "home.gettingStarted.steps.configureAgent.description",
	},
	{
		step: 4,
		titleKey: "home.gettingStarted.steps.runSprint.title",
		descriptionKey: "home.gettingStarted.steps.runSprint.description",
	},
] as const;

function Dot() {
	return (
		<span aria-hidden="true" className="mx-1.5 text-muted-foreground/60">
			·
		</span>
	);
}

function SectionHeading({
	title,
	subtitle,
}: {
	title: string;
	subtitle: string;
}) {
	return (
		<div className="mb-3">
			<h2 className="font-[Syne] text-base font-bold tracking-tight">
				{title}
			</h2>
			<p className="text-xs text-muted-foreground mt-0.5">{subtitle}</p>
		</div>
	);
}

// ── Home Page ─────────────────────────────────────────────────────────────────

function HomePage() {
	const { t } = useTranslation("shared");
	const { data: user } = useQuery(currentUserQueryOptions);
	const {
		data: projectsData,
		fetchNextPage,
		hasNextPage,
		isFetchingNextPage,
	} = useInfiniteQuery(projectsInfiniteQueryOptions());
	const { data: workspaceStats } = useQuery(workspaceStatsQueryOptions());
	const { data: trend } = useQuery(workspaceTrendQueryOptions());
	const { data: assignedData, hasNextPage: hasMoreAssigned } = useInfiniteQuery(
		assignedTasksQueryOptions(),
	);
	const { hasPermission } = usePermissions();
	const { canWrite: canUseGlobalChat } = useConversationAccess();
	const [createOpen, setCreateOpen] = useState(false);

	const canCreate = hasPermission("projects:create");
	const canManageAgents = hasPermission("agents:write");

	const projects = useMemo(
		() => projectsData?.pages.flatMap((p) => p.items) ?? [],
		[projectsData],
	);
	const assignedTasks = useMemo(
		() => assignedData?.pages.flatMap((p) => p.items) ?? [],
		[assignedData],
	);
	const dueSummary = useMemo(
		() => summarizeDueDates(assignedTasks),
		[assignedTasks],
	);
	const projectCount = projectsData?.pages[0]?.total ?? 0;
	const openTaskCount = workspaceStats?.open_task_count ?? 0;
	const teamMemberCount = workspaceStats?.team_member_count ?? 0;
	const aiAgentCount = workspaceStats?.ai_agent_count ?? 0;
	// The count covers the agents of the caller's projects, not global agents.
	// At zero the card is only useful to someone who can reach agents another
	// way: by managing the global ones or by chatting with them.
	const showAiAgents =
		aiAgentCount > 0 || hasPermission("agents:read") || canUseGlobalChat;
	// Only the loaded pages are counted; "50+" says there are more.
	const assignedLabel = hasMoreAssigned
		? `${assignedTasks.length}+`
		: String(assignedTasks.length);

	const greeting = (() => {
		const hour = new Date().getHours();
		if (hour < 12) return t("home.greeting.morning");
		if (hour < 18) return t("home.greeting.afternoon");
		return t("home.greeting.evening");
	})();

	const displayName =
		user?.full_name || user?.username || t("home.greeting.fallbackName");

	const today = formatDate(new Date().toISOString(), {
		weekday: "long",
		month: "short",
		day: "numeric",
	});

	return (
		<div className="flex flex-col">
			<UpdateBanner />
			<LegacyPluginsBanner />
			{/* Compact header: greeting plus what needs attention today */}
			<header className="flex flex-col gap-3 border-b border-border/50 px-6 py-5 sm:flex-row sm:items-center sm:justify-between">
				<div className="min-w-0">
					<h1 className="font-[Syne] text-2xl font-bold tracking-tight leading-tight">
						{greeting},{" "}
						<span
							className="bg-clip-text text-transparent"
							style={{
								backgroundImage:
									"linear-gradient(135deg, var(--color-primary) 0%, color-mix(in oklch, var(--color-primary) 70%, var(--color-secondary)) 100%)",
							}}
						>
							{displayName}
						</span>
					</h1>
					<p className="mt-1 text-sm text-muted-foreground">
						{projectCount > 0 ? (
							<>
								<span>{today}</span>
								<Dot />
								<span>
									{assignedTasks.length === 0
										? t("home.summary.noneAssigned")
										: t("home.summary.assigned", {
												count: assignedTasks.length,
												formatted: assignedLabel,
											})}
								</span>
								{dueSummary.overdue > 0 ? (
									<>
										<Dot />
										<span className="font-medium text-destructive">
											{t("home.summary.overdue", {
												count: dueSummary.overdue,
											})}
										</span>
									</>
								) : null}
								{dueSummary.dueThisWeek > 0 ? (
									<>
										<Dot />
										<span className="font-medium text-amber-600 dark:text-amber-400">
											{t("home.summary.dueThisWeek", {
												count: dueSummary.dueThisWeek,
											})}
										</span>
									</>
								) : null}
							</>
						) : (
							t("home.hero.subtitleEmpty")
						)}
					</p>
				</div>
				{canCreate ? (
					<Button
						size="sm"
						className="shrink-0 gap-1.5 self-start shadow-sm shadow-primary/20 sm:self-auto"
						onClick={() => setCreateOpen(true)}
					>
						<Plus className="size-3.5" />
						{t("home.hero.newProject")}
					</Button>
				) : null}
			</header>

			<div className="flex flex-col gap-6 p-6">
				{/* Stats row */}
				<div
					className={cn(
						"grid gap-3 sm:grid-cols-2",
						// Three cards share one row as soon as each is as wide as a card
						// of the four-column row; below that the last one spans the
						// second row, so it leaves no gap.
						showAiAgents
							? "xl:grid-cols-4"
							: "lg:grid-cols-3 sm:max-lg:[&>:last-child]:col-span-2",
					)}
				>
					<StatCard
						icon={FolderKanban}
						label={t("home.stats.projects.label")}
						value={projectCount}
						sub={
							projectCount === 0
								? t("home.stats.projects.subEmpty")
								: t("home.stats.projects.subActive", { count: projectCount })
						}
						iconClass="bg-primary/10 text-primary"
						trend={trend?.projects}
					/>
					<StatCard
						icon={Layers}
						label={t("home.stats.openTasks.label")}
						value={openTaskCount}
						sub={
							assignedTasks.length > 0
								? t("home.stats.openTasks.subAssigned", {
										count: assignedTasks.length,
										formatted: assignedLabel,
									})
								: t("home.stats.openTasks.sub")
						}
						iconClass="bg-primary/10 text-primary"
						trend={trend?.open_tasks}
						increaseIsGood={false}
					/>
					<StatCard
						icon={Users}
						label={t("home.stats.teamMembers.label")}
						value={teamMemberCount}
						sub={t("home.stats.teamMembers.sub")}
						iconClass="bg-muted text-muted-foreground"
						trend={trend?.team_members}
					/>
					{showAiAgents ? (
						<StatCard
							icon={Bot}
							label={t("home.stats.aiAgents.label")}
							value={aiAgentCount}
							sub={
								aiAgentCount > 0 ? (
									t("home.stats.aiAgents.subActive", { count: aiAgentCount })
								) : (
									<>
										{t("home.stats.aiAgents.sub")}
										{canManageAgents ? (
											<>
												<Dot />
												<Link
													to="/admin/agents"
													search={{ create: true }}
													className="font-medium text-primary hover:underline"
												>
													{t("home.stats.aiAgents.setUp")}
												</Link>
											</>
										) : null}
									</>
								)
							}
							iconClass="bg-muted text-muted-foreground"
						/>
					) : null}
				</div>

				{projectCount > 0 ? (
					<div className="grid items-start gap-6 xl:grid-cols-[minmax(0,1fr)_320px]">
						<div className="flex min-w-0 flex-col gap-6">
							{/* My Tasks — assigned to the current user across every project */}
							<section>
								<SectionHeading
									title={t("home.myTasks.title")}
									subtitle={t("home.myTasks.subtitle")}
								/>
								<AssignedTasksList />
							</section>

							{/* Waiting tasks — least recently active open tasks across
							    every project the viewer can access */}
							<section>
								<SectionHeading
									title={t("home.waitingTasks.title")}
									subtitle={t("home.waitingTasks.description")}
								/>
								<WaitingTasksList />
							</section>
						</div>

						<aside className="flex flex-col gap-6">
							<DueSoonCard />

							<section className="rounded-xl border border-border/60 bg-card">
								<header className="flex items-start justify-between gap-2 px-4 pt-4 pb-2">
									<div>
										<h2 className="font-[Syne] text-sm font-bold tracking-tight">
											{t("home.projectsSection.title")}
										</h2>
										<p className="text-xs text-muted-foreground mt-0.5">
											{t("home.projectsSection.countInWorkspace", {
												count: projectCount,
											})}
										</p>
									</div>
									{canCreate ? (
										<Button
											size="sm"
											variant="outline"
											className="h-7 gap-1 border-border/60 px-2 text-xs"
											onClick={() => setCreateOpen(true)}
										>
											<Plus className="size-3" />
											{t("home.projectsSection.newShort")}
										</Button>
									) : null}
								</header>
								<div className="px-2 pb-2">
									{projects.map((project) => (
										<ProjectRow key={project.id} project={project} />
									))}
								</div>
								{hasNextPage ? (
									<button
										type="button"
										disabled={isFetchingNextPage}
										onClick={() => fetchNextPage()}
										className="flex w-full items-center justify-center gap-1.5 border-t border-border/50 py-2.5 text-xs font-medium text-muted-foreground/90 transition-all duration-150 hover:bg-primary/5 hover:text-primary disabled:opacity-50"
									>
										{isFetchingNextPage ? (
											<Spinner aria-hidden="true" className="size-3" />
										) : null}
										{isFetchingNextPage
											? t("home.projectsSection.loadingMore")
											: t("home.projectsSection.loadMore")}
									</button>
								) : null}
							</section>
						</aside>
					</div>
				) : (
					<div className="grid gap-6 lg:grid-cols-[1fr_300px]">
						{/* Getting started checklist */}
						<Card className="border-border/60">
							<CardHeader className="pb-1">
								<div className="flex items-center justify-between">
									<CardTitle className="font-[Syne] text-base font-semibold">
										{t("home.gettingStarted.title")}
									</CardTitle>
									<Badge
										variant="outline"
										className="text-xs font-mono tabular-nums border-border/70"
									>
										{t("home.gettingStarted.progress", {
											completed: 0,
											total: 4,
										})}
									</Badge>
								</div>
								<p className="text-xs text-muted-foreground">
									{t("home.gettingStarted.subtitle")}
								</p>
							</CardHeader>
							<CardContent className="pt-3">
								<ol className="space-y-1">
									{GETTING_STARTED.map(({ step, titleKey, descriptionKey }) => {
										const isActionable = step === 1 && canCreate;
										const isLocked = step > 1;
										const inner = (
											<>
												<div className="mt-0.5 flex size-6 shrink-0 items-center justify-center rounded-full bg-primary/10 border border-primary/20 font-mono text-xs font-bold text-primary tabular-nums">
													{step}
												</div>
												<div className="min-w-0 flex-1">
													<p className="text-sm font-medium">{t(titleKey)}</p>
													<p className="mt-0.5 text-xs text-muted-foreground">
														{t(descriptionKey)}
													</p>
												</div>
												<ArrowRight
													className={cn(
														"mt-1 size-3.5 shrink-0 text-muted-foreground/90 transition-all",
														isActionable &&
															"group-hover:translate-x-0.5 group-hover:text-primary/50",
													)}
												/>
											</>
										);
										return (
											<li key={step}>
												{isActionable ? (
													<button
														type="button"
														onClick={() => setCreateOpen(true)}
														className="group flex w-full items-start gap-3.5 rounded-xl border border-border/60 bg-muted/20 px-4 py-3.5 text-left transition-all hover:bg-muted/50 hover:border-primary/20"
													>
														{inner}
													</button>
												) : (
													<div
														className={cn(
															"flex items-start gap-3.5 rounded-xl border border-border/60 bg-muted/20 px-4 py-3.5",
															isLocked && "opacity-50",
														)}
													>
														{inner}
													</div>
												)}
												{step < 4 && (
													<div className="my-0.5 ml-7 h-1.5 w-px bg-linear-to-b from-border/60 to-transparent" />
												)}
											</li>
										);
									})}
								</ol>
							</CardContent>
						</Card>

						{/* Right column: Quick actions + About */}
						<div className="flex flex-col gap-6">
							<Card className="border-border/60">
								<CardHeader className="pb-2">
									<CardTitle className="font-[Syne] text-base font-semibold">
										{t("home.quickActions.title")}
									</CardTitle>
								</CardHeader>
								<CardContent className="pt-0">
									<div className="space-y-2">
										{[
											...(canCreate
												? [
														{
															icon: FolderKanban,
															label: t("home.quickActions.newProject.label"),
															description: t(
																"home.quickActions.newProject.description",
															),
															onClick: () => setCreateOpen(true),
														},
													]
												: []),
											{
												icon: Users,
												label: t("home.quickActions.inviteTeam.label"),
												description: t(
													"home.quickActions.inviteTeam.description",
												),
												onClick: undefined,
											},
											{
												icon: Bot,
												label: t("home.quickActions.addAiAgent.label"),
												description: t(
													"home.quickActions.addAiAgent.description",
												),
												onClick: undefined,
											},
										].map(({ icon: Icon, label, description, onClick }) => (
											<button
												key={label}
												type="button"
												onClick={onClick}
												disabled={!onClick}
												className={cn(
													"group flex w-full items-center gap-3 rounded-xl border border-border/50 bg-background/50 px-3.5 py-3 text-left transition-all",
													onClick
														? "cursor-pointer hover:border-primary/30 hover:bg-primary/5 hover:shadow-sm hover:shadow-primary/5"
														: "cursor-default opacity-50",
												)}
											>
												<div
													className={cn(
														"flex size-8 shrink-0 items-center justify-center rounded-lg bg-primary/10 text-primary transition-colors",
														onClick && "group-hover:bg-primary/20",
													)}
												>
													<Icon className="size-4" />
												</div>
												<div className="min-w-0 flex-1">
													<p className="text-sm font-medium leading-none">
														{label}
													</p>
													<p className="mt-1 text-xs text-muted-foreground">
														{description}
													</p>
												</div>
												<ArrowRight
													className={cn(
														"size-3.5 shrink-0 text-muted-foreground/90 transition-all",
														onClick &&
															"group-hover:translate-x-0.5 group-hover:text-primary/60",
													)}
												/>
											</button>
										))}
									</div>
								</CardContent>
							</Card>

							<Card className="relative overflow-hidden border-border/60">
								<div className="absolute inset-x-0 top-0 h-px bg-primary/30" />
								<div className="pointer-events-none absolute -bottom-8 -right-8 size-32 rounded-full bg-primary/5" />
								<CardContent className="relative p-5">
									<div className="mb-2 flex items-center gap-2">
										<Zap className="size-3.5 text-primary" />
										<p className="font-[Syne] text-xs font-bold uppercase tracking-widest text-primary">
											{t("home.about.title")}
										</p>
									</div>
									<p className="text-sm leading-relaxed text-foreground/80">
										{t("home.about.descriptionLead")}{" "}
										<span className="font-semibold text-foreground">
											{t("home.about.workflow")}
										</span>{" "}
										{t("home.about.descriptionTrail")}
									</p>
									<Separator className="my-3 opacity-50" />
									<div className="flex items-center gap-2">
										<GitMerge className="size-3.5 text-muted-foreground" />
										<a
											href="https://github.com/Paca-AI/paca"
											target="_blank"
											rel="noopener noreferrer"
											className="text-xs text-muted-foreground transition-colors hover:text-foreground"
										>
											{t("home.about.openSource")}
										</a>
									</div>
								</CardContent>
							</Card>
						</div>
					</div>
				)}
			</div>

			<CreateProjectDialog open={createOpen} onOpenChange={setCreateOpen} />
		</div>
	);
}
