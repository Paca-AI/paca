import {
	useInfiniteQuery,
	useMutation,
	useQuery,
	useQueryClient,
} from "@tanstack/react-query";
import {
	Link,
	Outlet,
	useNavigate,
	useParams,
	useSearch,
} from "@tanstack/react-router";
import type { TFunction } from "i18next";
import {
	ArrowLeft,
	Clock,
	Coins,
	MessageSquare,
	MoreVertical,
	Pencil,
	Plus,
	Trash2,
} from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { ProjectMembershipNotice } from "@/components/projects/project-membership-notice";
import { EntityAvatar } from "@/components/shared/entity-avatar";
import { NoPermissionState } from "@/components/shared/no-permission-state";
import { Badge } from "@/components/ui/badge";
import { Button, buttonVariants } from "@/components/ui/button";
import {
	Dialog,
	DialogClose,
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
import { Spinner } from "@/components/ui/spinner";
import {
	Tooltip,
	TooltipContent,
	TooltipProvider,
	TooltipTrigger,
} from "@/components/ui/tooltip";
import { useConversationAccess } from "@/hooks/use-conversation-access";
import { useGlobalAgentRealtime } from "@/hooks/use-global-agent-realtime";
import { useIsMobile } from "@/hooks/use-mobile";
import { useIsNotProjectMember } from "@/hooks/use-project-membership";
import { useProjectRealtime } from "@/hooks/use-project-realtime";
import {
	type AgentConversation,
	type ChattableAgent,
	CONVERSATION_STATUS_COLORS,
	CONVERSATION_STATUS_LABELS,
	type ConversationFilters as ConversationFiltersState,
	conversationEventWindowKey,
	conversationQueryOptions,
	conversationsQueryOptions,
	deleteConversation,
	deleteGlobalConversation,
	globalConversationQueryOptions,
	globalConversationsQueryOptions,
	updateConversationTitle,
	updateGlobalConversationTitle,
} from "@/lib/agent-api";
import { useAgentDirectory } from "@/lib/agent-directory";
import { getApiErrorMessage, isForbiddenError } from "@/lib/api-error";
import { formatCompactTokens, formatUsageCost } from "@/lib/format-usage";
import { taskQueryOptions } from "@/lib/interaction-api";
import { useMemberDirectory } from "@/lib/member-directory";
import {
	projectQueryOptions,
	taskStatusesQueryOptions,
} from "@/lib/project-api";
import { agentAvatar } from "@/lib/provider-logos";
import { cn } from "@/lib/utils";
import { ConversationFilters } from "./conversation-filters";
import { InterruptReasonLabel } from "./interrupt-reason-label";

// Shared between the project-scoped Conversations page
// (routes/_authenticated/projects/$projectId/conversations.tsx) and the
// global one (routes/_authenticated/conversations.tsx) — same list +
// filters + outlet UI either way, branching only on where the data comes
// from. See conversation-view.tsx for the equivalent generalization of the
// detail pane rendered in the Outlet.

/**
 * Human-readable label for a conversation's trigger — shared with
 * hooks/use-context-item-search.ts's conversation search results, so the
 * "why did this conversation start" synthesis lives in exactly one place
 * rather than two independently-maintained copies.
 *
 * A conversation with no human actor was fired by the automation-workflow
 * engine (see agent_service.go's TriggerTaskAssigned/TriggerDirectMessage:
 * triggeredByMemberID is nil for automation-triggered runs), not by someone
 * assigning a task or messaging the agent by hand. Global conversations are
 * never automation-triggered — they always carry actor_account_id instead.
 */
export function conversationTriggerLabel(
	conv: AgentConversation,
	t: TFunction<"projects">,
): string {
	const isAutomationTriggered =
		!conv.triggered_by_member_id &&
		!conv.actor_account_id &&
		(conv.trigger_type === "task_assigned" ||
			conv.trigger_type === "automation_message");
	return isAutomationTriggered
		? t("conversationsPage.triggerAutomation")
		: conv.trigger_type === "chat_message"
			? t("conversationsPage.triggerChat")
			: conv.trigger_type === "description_write"
				? t("conversationsPage.triggerWriteDescription")
				: t("conversationsPage.triggerTask");
}

// ── List item ─────────────────────────────────────────────────────────────────

/**
 * The trigger label of a conversation started from a task, as a link to that
 * task. Its tooltip says which task it is: key, title, status and assignees.
 * The task is fetched when the tooltip first opens, not with the list: the
 * list response carries only the task's id, and a request per row would load
 * every task up front.
 */
function ConversationTaskTriggerLink({
	projectId,
	taskId,
	label,
}: {
	projectId: string;
	taskId: string;
	label: string;
}) {
	const { t } = useTranslation("projects");
	const [open, setOpen] = useState(false);
	const { data: task } = useQuery({
		...taskQueryOptions(projectId, taskId),
		enabled: open,
	});
	const { data: project } = useQuery({
		...projectQueryOptions(projectId),
		enabled: open,
	});
	const { data: statuses } = useQuery({
		...taskStatusesQueryOptions(projectId),
		enabled: open,
	});
	const getMember = useMemberDirectory(projectId);
	const status = statuses?.find((s) => s.id === task?.status_id);
	// Names resolve as the directory loads them; an id it cannot resolve
	// (a removed member) is left out.
	const assigneeNames = (task?.assignee_ids ?? [])
		.map((id) => getMember(id))
		.filter((m) => !!m)
		.map((m) => m.full_name || m.username);
	// Empty while the names load and for a task whose assignees were all
	// removed from the project (the task keeps their ids): the line then shows
	// the status alone, with no separator left dangling.
	const assigneeText =
		(task?.assignee_ids ?? []).length === 0
			? t("taskDetail.common.unassigned")
			: assigneeNames.join(", ");
	const prefix = project?.task_id_prefix;
	const taskKey =
		task && task.task_number > 0
			? prefix
				? `${prefix}-${task.task_number}`
				: `#${task.task_number}`
			: null;

	return (
		<TooltipProvider delay={200}>
			<Tooltip open={open} onOpenChange={setOpen}>
				<TooltipTrigger
					render={
						<Link
							to="/projects/$projectId/tasks/$taskId"
							params={{ projectId, taskId }}
							className="relative z-10 truncate underline-offset-2 hover:underline"
						/>
					}
				>
					{label}
				</TooltipTrigger>
				<TooltipContent side="bottom" align="start">
					{/* Until the task loads, or when it cannot be read (deleted, or
					    no permission), the tooltip only says what the link does. */}
					{task ? (
						<span className="flex min-w-0 flex-col gap-1">
							<span className="flex min-w-0 items-baseline gap-1.5">
								{taskKey && (
									<span className="shrink-0 font-mono opacity-70">
										{taskKey}
									</span>
								)}
								<span className="line-clamp-2">{task.title}</span>
							</span>
							{(status || assigneeText) && (
								<span className="flex min-w-0 items-center gap-1.5 opacity-80">
									{status && (
										<>
											<span
												aria-hidden
												className="size-2 shrink-0 rounded-full"
												style={{
													backgroundColor: status.color ?? "currentColor",
												}}
											/>
											<span className="shrink-0">{status.name}</span>
										</>
									)}
									{status && assigneeText && <span aria-hidden>·</span>}
									{assigneeText && (
										<span className="truncate">{assigneeText}</span>
									)}
								</span>
							)}
						</span>
					) : (
						t("conversationsPage.openTask")
					)}
				</TooltipContent>
			</Tooltip>
		</TooltipProvider>
	);
}

function ConversationListItem({
	conv,
	agent,
	projectId,
	isActive,
	canManage,
	onRename,
	onDelete,
}: {
	conv: AgentConversation;
	agent: ChattableAgent | undefined;
	/** Absent for a global conversation (no project to scope the link to). */
	projectId?: string;
	isActive: boolean;
	/** Whether the rename/delete menu is shown at all: conversations.write,
	 *  in the project or, for a global item, workspace-wide. */
	canManage: boolean;
	onRename: (conv: AgentConversation) => void;
	onDelete: (conv: AgentConversation) => void;
}) {
	const { t } = useTranslation("projects");
	const statusColor = CONVERSATION_STATUS_COLORS[conv.status];
	const statusLabel = CONVERSATION_STATUS_LABELS[conv.status];
	const triggerLabel = conversationTriggerLabel(conv, t);
	// conv.title takes precedence once goose has named the underlying
	// session or the user has renamed it — falling back to exactly what
	// this list already showed before conversations could have a name at
	// all, so an unnamed conversation renders identically to today.
	const displayName = conv.title || agent?.name || conv.agent_id.slice(0, 8);

	const href = projectId
		? `/projects/${projectId}/conversations/${conv.id}`
		: `/conversations/${conv.id}`;

	return (
		<div
			className={cn(
				"group relative flex w-full flex-col gap-1.5 rounded-lg border transition-colors",
				isActive
					? "border-primary/40 bg-primary/5"
					: "border-transparent hover:border-border hover:bg-accent/30",
			)}
		>
			{/* The conversation link is stretched over the whole item (its ::after
			    covers the card) instead of wrapping it, so the task link below can
			    sit inside the item without nesting one anchor in another. */}
			<div
				className={cn(
					"flex flex-col gap-1.5 px-3 py-2.5 text-left",
					canManage && "pr-8",
				)}
			>
				<div className="flex items-center gap-2 min-w-0">
					<EntityAvatar
						{...(agent
							? agentAvatar(agent)
							: { name: "?", type: "agent" as const })}
						size="sm"
						shape="rounded"
						className="shrink-0"
					/>
					<Link
						to={href}
						className="text-sm font-medium truncate flex-1 after:absolute after:inset-0 after:rounded-lg"
					>
						{displayName}
					</Link>
					<Badge
						variant="outline"
						className={cn("text-[10px] font-semibold shrink-0", statusColor)}
					>
						{statusLabel}
					</Badge>
				</div>
				<div className="flex items-center gap-1.5 text-xs text-muted-foreground pl-8">
					{projectId && conv.task_id ? (
						<ConversationTaskTriggerLink
							projectId={projectId}
							taskId={conv.task_id}
							label={triggerLabel}
						/>
					) : (
						<span className="truncate">{triggerLabel}</span>
					)}
					{conv.interrupt_reason && (
						<>
							<span className="text-muted-foreground/90">·</span>
							<InterruptReasonLabel
								reason={conv.interrupt_reason}
								errorMessage={conv.error_message}
								className="relative z-10"
							/>
						</>
					)}
					{conv.total_tokens > 0 && (
						<>
							<span className="text-muted-foreground/90">·</span>
							{/* Above the stretched link so its tooltip still shows; a link
							    itself so a click here still opens the conversation, kept
							    in the row's muted color. */}
							<Link
								to={href}
								tabIndex={-1}
								className="relative z-10 flex items-center gap-1 shrink-0 text-muted-foreground"
								title={t("conversationsPage.usageTitle", {
									tokens: conv.total_tokens.toLocaleString(),
									cost:
										conv.cost_usd != null
											? formatUsageCost(conv.cost_usd)
											: "—",
								})}
							>
								<Coins className="size-3" />
								{formatCompactTokens(conv.total_tokens)}
								{conv.cost_usd != null &&
									` · ${formatUsageCost(conv.cost_usd)}`}
							</Link>
						</>
					)}
					<span className="ml-auto shrink-0 flex items-center gap-1">
						<Clock className="size-3" />
						{new Date(conv.created_at).toLocaleDateString()}
					</span>
				</div>
			</div>
			{canManage && (
				<DropdownMenu>
					<DropdownMenuTrigger
						aria-label={t("conversationsPage.moreActions")}
						className="absolute right-1.5 top-1/2 flex size-6 shrink-0 -translate-y-1/2 items-center justify-center rounded text-muted-foreground/90 opacity-0 transition-all duration-150 hover:bg-accent hover:text-foreground group-hover:opacity-100 data-[state=open]:opacity-100"
						onClick={(e) => {
							e.preventDefault();
							e.stopPropagation();
						}}
					>
						<MoreVertical className="size-3.5" />
					</DropdownMenuTrigger>
					<DropdownMenuContent align="end" className="w-36">
						<DropdownMenuItem onClick={() => onRename(conv)}>
							<Pencil className="size-3.5 mr-2" />
							{t("conversationsPage.rename.menuLabel")}
						</DropdownMenuItem>
						<DropdownMenuSeparator />
						<DropdownMenuItem
							className="text-destructive focus:text-destructive"
							onClick={() => onDelete(conv)}
						>
							<Trash2 className="size-3.5 mr-2" />
							{t("conversationsPage.delete.menuLabel")}
						</DropdownMenuItem>
					</DropdownMenuContent>
				</DropdownMenu>
			)}
		</div>
	);
}

// ── Rename dialog ───────────────────────────────────────────────────────────

// Mirrors the server's handler.MaxConversationTitleLength
// (services/api/internal/transport/http/handler/conversation_handler.go) —
// keep the two in sync if that limit ever changes.
const CONVERSATION_TITLE_MAX_LENGTH = 200;

function RenameConversationDialog({
	conv,
	open,
	onOpenChange,
	onSubmit,
	isPending,
	error,
}: {
	conv: AgentConversation | null;
	open: boolean;
	onOpenChange: (open: boolean) => void;
	onSubmit: (title: string) => void;
	isPending: boolean;
	/** Server-rejected-request message, if the last submit failed. */
	error?: string | null;
}) {
	const { t } = useTranslation("projects");
	const [title, setTitle] = useState(conv?.title ?? "");

	useEffect(() => {
		if (conv) setTitle(conv.title ?? "");
	}, [conv]);

	const submit = () => {
		const trimmed = title.trim();
		if (trimmed) onSubmit(trimmed);
	};

	return (
		<Dialog open={open} onOpenChange={onOpenChange}>
			<DialogContent className="sm:max-w-xs">
				<DialogHeader>
					<DialogTitle>{t("conversationsPage.rename.dialogTitle")}</DialogTitle>
				</DialogHeader>
				<input
					value={title}
					onChange={(e) => setTitle(e.target.value)}
					onKeyDown={(e) => e.key === "Enter" && submit()}
					placeholder={t("conversationsPage.rename.placeholder")}
					maxLength={CONVERSATION_TITLE_MAX_LENGTH}
					className="w-full rounded-lg border border-border/50 bg-muted/15 px-3.5 py-2.5 text-sm font-medium outline-none focus:border-primary/40 focus:ring-2 focus:ring-primary/15 placeholder:text-muted-foreground/90 transition-all duration-150"
				/>
				{error && <p className="text-xs text-destructive">{error}</p>}
				<DialogFooter>
					<DialogClose render={<Button variant="outline" size="sm" />}>
						{t("conversationsPage.rename.cancel")}
					</DialogClose>
					<Button
						size="sm"
						disabled={!title.trim() || isPending}
						onClick={submit}
					>
						{isPending
							? t("conversationsPage.rename.renaming")
							: t("conversationsPage.rename.confirm")}
					</Button>
				</DialogFooter>
			</DialogContent>
		</Dialog>
	);
}

// ── Layout ────────────────────────────────────────────────────────────────────

export function ConversationsLayout({ projectId }: { projectId?: string }) {
	const { t } = useTranslation("projects");
	const { conversationId: activeConversationId } = useParams({
		strict: false,
	});
	const navigate = useNavigate();
	const qc = useQueryClient();
	const isMobile = useIsMobile();
	// Master-detail on mobile: the list and the Outlet detail pane can't sit
	// side by side in a phone-width viewport (the list alone was eating the
	// whole screen — see the mobile audit), so only one shows at a time.
	//
	// Which one isn't just a function of activeConversationId: the bare
	// index route (no conversationId) renders NewConversationThread, not an
	// empty state — it's the landing view AND what "New conversation" links
	// to (see new-conversation-thread.tsx's own doc comment), so the same
	// URL means two different things depending on how you got there.
	// Landing fresh (e.g. the sidebar nav item) should show the list first;
	// tapping "New conversation" from the list needs to force the composer
	// into view even though the route isn't changing. `?compose=` (declared
	// on the index route's own validateSearch — see conversations/index.tsx)
	// is that explicit intent: living in the URL instead of component state
	// means browser back/forward and the in-app Back link both just
	// navigate, with no separate flag that can drift out of sync with
	// what's on screen.
	const { compose: mobileComposeIntent } = useSearch({ strict: false });
	const showList = !isMobile || (!activeConversationId && !mobileComposeIntent);
	const showDetail =
		!isMobile || !!activeConversationId || !!mobileComposeIntent;

	// Both scopes are gated on the same two actions: conversations.read to
	// browse the list, conversations.write to start or change a conversation.
	// They come from the project's roles, or for global chat (no projectId)
	// from the workspace roles.
	const {
		canRead,
		canWrite: canStartConversation,
		isLoading: isPermissionsLoading,
	} = useConversationAccess(projectId);

	useProjectRealtime(projectId);
	useGlobalAgentRealtime(!projectId && canRead);

	const [filters, setFilters] = useState<ConversationFiltersState>({});

	const {
		data,
		isLoading: isDataLoading,
		isError,
		error,
		fetchNextPage,
		hasNextPage,
		isFetchingNextPage,
	} = useInfiniteQuery({
		...(projectId
			? conversationsQueryOptions(projectId, filters)
			: globalConversationsQueryOptions(filters)),
		enabled: canRead,
	});
	// While permissions are still loading, canRead defaults to false
	// same as a confirmed denial — guard on isPermissionsLoading (and fold
	// it into isLoading) so the list shows the skeleton instead of flashing
	// NoPermissionState first.
	const isLoading = isPermissionsLoading || isDataLoading;
	const noPermission =
		!isPermissionsLoading && (!canRead || (isError && isForbiddenError(error)));
	// The list also 403s for a caller who holds the permission but no
	// membership, who must not be told to ask for that permission.
	const needsMembership = useIsNotProjectMember(projectId) && canRead;
	// Each conversation's agent is looked up by id as its row renders, rather
	// than loading every agent up front.
	const getAgent = useAgentDirectory(projectId);

	// Pages are fetched newest-first (offset-paginated, ordered by created_at
	// DESC on the backend), so concatenating them in fetch order already
	// yields the correct display order — no client-side re-sort needed.
	const conversations = data?.pages.flatMap((page) => page.items) ?? [];
	const hasActiveFilters = Object.values(filters).some((v) =>
		Array.isArray(v) ? v.length > 0 : !!v,
	);

	const scrollContainerRef = useRef<HTMLDivElement | null>(null);
	const loadMoreRef = useRef<HTMLDivElement | null>(null);

	useEffect(() => {
		const container = scrollContainerRef.current;
		const target = loadMoreRef.current;
		if (!container || !target) return;

		const observer = new IntersectionObserver(
			([entry]) => {
				if (entry?.isIntersecting && hasNextPage && !isFetchingNextPage) {
					void fetchNextPage();
				}
			},
			{ root: container, rootMargin: "150px" },
		);
		observer.observe(target);
		return () => observer.disconnect();
	}, [hasNextPage, isFetchingNextPage, fetchNextPage]);

	const newConversationHref = projectId
		? `/projects/${projectId}/conversations`
		: "/conversations";

	// Every filter variant's list query shares this key prefix (filters are
	// the queryKey's own last element — see conversationsQueryOptions/
	// globalConversationsQueryOptions), so invalidating it here catches
	// whichever filters happen to be active without needing to know them.
	const conversationsListQueryKey = projectId
		? ["projects", projectId, "conversations"]
		: ["global-chat", "conversations"];

	const [renameTarget, setRenameTarget] = useState<AgentConversation | null>(
		null,
	);
	const [deleteTarget, setDeleteTarget] = useState<AgentConversation | null>(
		null,
	);

	const renameMutation = useMutation({
		meta: { success: "renamed", subject: "conversation", silent: true },
		mutationFn: ({ id, title }: { id: string; title: string }) =>
			projectId
				? updateConversationTitle(projectId, id, title)
				: updateGlobalConversationTitle(id, title),
		onSuccess: (updated) => {
			qc.setQueryData(
				projectId
					? conversationQueryOptions(projectId, updated.id).queryKey
					: globalConversationQueryOptions(updated.id).queryKey,
				updated,
			);
			void qc.invalidateQueries({ queryKey: conversationsListQueryKey });
			setRenameTarget(null);
		},
	});

	const deleteMutation = useMutation({
		meta: { success: "deleted", subject: "conversation", silent: true },
		mutationFn: (id: string) =>
			projectId
				? deleteConversation(projectId, id)
				: deleteGlobalConversation(id),
		onSuccess: (_data, id) => {
			void qc.invalidateQueries({ queryKey: conversationsListQueryKey });
			// The conversation's own detail cache
			// (conversationQueryOptions/globalConversationQueryOptions) nests
			// under conversationsListQueryKey's own prefix, so the
			// invalidation above already covers it — but its events window
			// lives under an unrelated top-level key
			// (conversationEventWindowKey) and, per that key's own doc
			// comment, is never implicitly refetched, so a stale, pre-delete
			// transcript would otherwise sit in cache indefinitely.
			void qc.invalidateQueries({ queryKey: conversationEventWindowKey(id) });
			setDeleteTarget(null);
			if (id === activeConversationId) {
				navigate({ to: newConversationHref, search: { compose: false } });
			}
		},
	});

	// Without conversations.read there is nothing to use on the global page: no
	// list, no transcript and no composer, so one message replaces both panes.
	// (A project page keeps its panes: they carry the membership notice.)
	if (!projectId && !isPermissionsLoading && !canRead) {
		return (
			<div className="flex flex-1 flex-col items-center justify-center p-6">
				<NoPermissionState
					icon={MessageSquare}
					title={t("conversationsPage.list.noPermission.title")}
					description={t(
						"conversationsPage.list.noPermission.globalDescription",
					)}
				/>
			</div>
		);
	}

	return (
		<>
			<div className="flex flex-1 min-h-0">
				{showList && (
					<div
						className={cn(
							"shrink-0 border-r border-border/50 flex flex-col min-h-0",
							isMobile ? "w-full" : "w-80",
						)}
					>
						<div className="shrink-0 border-b border-border/50 px-4 py-3 flex items-center justify-between gap-2">
							<h2 className="text-sm font-semibold">
								{t("conversationsPage.title")}
							</h2>
							{canStartConversation && (
								<Button
									size="sm"
									className="gap-1.5"
									nativeButton={false}
									render={
										<Link to={newConversationHref} search={{ compose: true }} />
									}
								>
									<Plus className="size-3.5" />
									{t("aiChat.newConversation")}
								</Button>
							)}
						</div>
						<ConversationFilters
							projectId={projectId}
							filters={filters}
							onFiltersChange={setFilters}
						/>
						<div
							ref={scrollContainerRef}
							className="flex-1 overflow-y-auto p-2 space-y-1.5"
						>
							{noPermission && projectId && needsMembership ? (
								// On desktop the composer beside the list already shows
								// the notice with its link; a phone only has the list.
								isMobile ? (
									<ProjectMembershipNotice
										projectId={projectId}
										action="chat"
									/>
								) : (
									<NoPermissionState
										icon={MessageSquare}
										title={t("membershipNotice.title")}
										description={t("membershipNotice.chat")}
									/>
								)
							) : noPermission ? (
								<NoPermissionState
									icon={MessageSquare}
									title={t("conversationsPage.list.noPermission.title")}
									description={t(
										projectId
											? "conversationsPage.list.noPermission.description"
											: "conversationsPage.list.noPermission.globalDescription",
									)}
								/>
							) : isLoading ? (
								Array.from({ length: 4 }).map((_, i) => (
									// biome-ignore lint/suspicious/noArrayIndexKey: skeleton
									<Skeleton key={i} className="h-16 rounded-lg" />
								))
							) : conversations.length === 0 ? (
								<div className="flex flex-col items-center justify-center gap-3 py-14 px-3 text-center">
									<MessageSquare className="size-8 text-muted-foreground/90" />
									<p className="text-sm text-muted-foreground">
										{hasActiveFilters
											? t("conversationsPage.list.emptyFiltered.title")
											: t("conversationsPage.list.empty.title")}
									</p>
									<p className="text-xs text-muted-foreground max-w-xs">
										{hasActiveFilters
											? t("conversationsPage.list.emptyFiltered.description")
											: t("conversationsPage.list.empty.description")}
									</p>
								</div>
							) : (
								<>
									{conversations.map((conv) => (
										<ConversationListItem
											key={conv.id}
											conv={conv}
											agent={getAgent(conv.agent_id)}
											projectId={projectId}
											isActive={conv.id === activeConversationId}
											canManage={canStartConversation}
											onRename={setRenameTarget}
											onDelete={setDeleteTarget}
										/>
									))}
									{hasNextPage && (
										<div ref={loadMoreRef}>
											{isFetchingNextPage && (
												<Skeleton className="h-16 rounded-lg" />
											)}
										</div>
									)}
								</>
							)}
						</div>
					</div>
				)}

				{showDetail && (
					<div className="flex-1 min-h-0 flex flex-col">
						{isMobile && (activeConversationId || mobileComposeIntent) && (
							<div className="shrink-0 border-b border-border/50 px-2 py-1.5">
								<Link
									to={newConversationHref}
									search={{ compose: false }}
									className={buttonVariants({
										variant: "ghost",
										size: "sm",
										className: "gap-1.5 text-muted-foreground",
									})}
								>
									<ArrowLeft className="size-3.5" />
									{t("conversationsPage.back")}
								</Link>
							</div>
						)}
						<div className="flex-1 min-h-0">
							<Outlet />
						</div>
					</div>
				)}
			</div>
			<RenameConversationDialog
				conv={renameTarget}
				open={!!renameTarget}
				onOpenChange={(open) => !open && setRenameTarget(null)}
				onSubmit={(title) =>
					renameTarget && renameMutation.mutate({ id: renameTarget.id, title })
				}
				isPending={renameMutation.isPending}
				error={
					renameMutation.isError
						? (getApiErrorMessage(renameMutation.error) ??
							t("conversationsPage.rename.error"))
						: null
				}
			/>
			<Dialog
				open={!!deleteTarget}
				onOpenChange={(open) => !open && setDeleteTarget(null)}
			>
				<DialogContent className="sm:max-w-sm">
					<DialogHeader>
						<DialogTitle>
							{t("conversationsPage.delete.dialogTitle")}
						</DialogTitle>
						<DialogDescription>
							{t("conversationsPage.delete.dialogDescription", {
								title:
									deleteTarget?.title ??
									(deleteTarget
										? getAgent(deleteTarget.agent_id)?.name
										: undefined) ??
									"",
							})}
						</DialogDescription>
					</DialogHeader>
					{deleteMutation.isError && (
						<p className="text-xs text-destructive">
							{getApiErrorMessage(deleteMutation.error) ??
								t("conversationsPage.delete.error")}
						</p>
					)}
					<DialogFooter>
						<Button
							variant="outline"
							onClick={() => setDeleteTarget(null)}
							disabled={deleteMutation.isPending}
						>
							{t("conversationsPage.delete.cancel")}
						</Button>
						<Button
							variant="destructive"
							onClick={() =>
								deleteTarget && deleteMutation.mutate(deleteTarget.id)
							}
							disabled={deleteMutation.isPending}
						>
							{deleteMutation.isPending ? (
								<Spinner aria-hidden="true" />
							) : (
								t("conversationsPage.delete.confirm")
							)}
						</Button>
					</DialogFooter>
				</DialogContent>
			</Dialog>
		</>
	);
}
