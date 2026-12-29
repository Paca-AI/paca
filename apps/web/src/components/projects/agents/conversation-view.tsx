import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import {
	AlertTriangle,
	Bot,
	ExternalLink,
	GitBranch,
	GitPullRequest,
	Hash,
	History,
	RotateCcw,
	Square,
} from "lucide-react";
import { useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { Thread } from "@/components/chat/thread";
import { ProjectMembershipNotice } from "@/components/projects/project-membership-notice";
import { NoPermissionState } from "@/components/shared/no-permission-state";
import { Badge } from "@/components/ui/badge";
import { Button, buttonVariants } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { useConversationAccess } from "@/hooks/use-conversation-access";
import { useIsNotProjectMember } from "@/hooks/use-project-membership";
import {
	type AgentConversation,
	agentQueryOptions,
	CONVERSATION_HEARTBEAT_INTERVAL_MS,
	CONVERSATION_RECONCILE_INTERVAL_MS,
	CONVERSATION_STATUS_COLORS,
	CONVERSATION_STATUS_LABELS,
	canRetryConversation,
	conversationEventWindowKey,
	conversationQueryOptions,
	globalConversationQueryOptions,
	heartbeatConversation,
	heartbeatGlobalConversation,
	pauseConversation,
	pauseGlobalConversation,
	retryConversation,
	sendChatMessage,
	sendConversationMessage,
	sendGlobalChatMessage,
	sendGlobalConversationMessage,
	stopConversation,
	stopGlobalConversation,
} from "@/lib/agent-api";
import { useAgentDirectory } from "@/lib/agent-directory";
import { isForbiddenError } from "@/lib/api-error";
import { useContextInjectionStore } from "@/lib/context-injection-store";
import { taskQueryOptions } from "@/lib/interaction-api";
import { cn } from "@/lib/utils";
import { useAgentBusyPrompt } from "./agent-busy-dialog";
import { ConversationErrorBox } from "./conversation-error-box";
import {
	canReplyToConversation,
	chatSessionAccessDeniedKey,
	chatSessionApiErrorMessage,
	eventsToThreadMessages,
	isEnvironmentReady,
	threadTailKey,
} from "./conversation-to-thread-messages";
import { LoadOlderEvents, TailFollowIndicator } from "./event-window-controls";
import { InterruptReasonLabel } from "./interrupt-reason-label";
import { useConversationEventWindow } from "./use-conversation-event-window";
import { useOptimisticUserMessage } from "./use-optimistic-user-message";
import { usePermissionAnswers } from "./use-permission-answers";

// ── Task link ─────────────────────────────────────────────────────────────────

/**
 * Link to the task a conversation was started from, labelled with the task's
 * title once it has loaded. A task the viewer can't read (deleted since, or
 * no permission) gets no link.
 */
export function ConversationTaskLink({
	projectId,
	taskId,
}: {
	projectId: string;
	taskId: string;
}) {
	const { t } = useTranslation("projects");
	const { data: task, isError } = useQuery(taskQueryOptions(projectId, taskId));
	if (isError) return null;
	return (
		<Link
			to="/projects/$projectId/tasks/$taskId"
			params={{ projectId, taskId }}
			title={task?.title}
			className="flex min-w-0 items-center gap-1 text-xs text-muted-foreground transition-colors hover:text-foreground"
		>
			<Hash className="size-3 shrink-0" />
			<span className="truncate">
				{task?.title ?? t("agents.conversationView.task")}
			</span>
		</Link>
	);
}

// ── Controls ──────────────────────────────────────────────────────────────────

export function ConversationControls({
	projectId,
	conversation,
	isACP,
	canControl,
}: {
	/** Absent for a global-chat conversation (home/admin pages, no project). */
	projectId?: string;
	conversation: AgentConversation;
	isACP: boolean;
	/** False for a caller who can view but not drive this conversation (conversations.read only). */
	canControl: boolean;
}) {
	const { t } = useTranslation("projects");
	const qc = useQueryClient();

	const invalidate = () => {
		if (projectId) {
			qc.invalidateQueries({
				queryKey: ["projects", projectId, "conversations", conversation.id],
			});
			qc.invalidateQueries({
				queryKey: ["projects", projectId, "conversations"],
			});
		} else {
			qc.invalidateQueries({
				queryKey: ["global-chat", "conversations", conversation.id],
			});
			qc.invalidateQueries({ queryKey: ["global-chat", "conversations"] });
		}
	};

	const stopMut = useMutation({
		meta: { success: "stopped", subject: "conversation" },
		mutationFn: async () => {
			if (projectId) {
				await stopConversation(projectId, conversation.id);
			} else {
				await stopGlobalConversation(conversation.id);
			}
		},
		onSuccess: invalidate,
	});

	// Retry re-runs a failed or stopped task/comment/automation run as a new
	// conversation and opens it. Project conversations only: the endpoint is
	// project-scoped, and global conversations are always chats, which are
	// continued by replying instead.
	const navigate = useNavigate();
	const retryMut = useMutation({
		meta: { success: "started", subject: "conversation" },
		mutationFn: () => retryConversation(projectId as string, conversation.id),
		onSuccess: (next) => {
			invalidate();
			if (projectId) {
				navigate({
					to: "/projects/$projectId/conversations/$conversationId",
					params: { projectId, conversationId: next.id },
				});
			}
		},
	});
	const showRetry =
		!!projectId && canControl && canRetryConversation(conversation);

	// assistant-ui's own composer shows a Cancel button while running, but
	// only for chat conversations — its composer is hidden entirely for
	// task/comment-triggered ones (see `isDisabled` below), which would
	// otherwise have no way to stop a running conversation at all. Show this
	// control for every non-terminal status (queued, running, paused) so a
	// stop action is always available, regardless of trigger type.
	//
	// ACP is the exception: its composer is now shown for every trigger type
	// (see canReply below), so the composer's own Cancel/pause button is
	// always reachable there — this header Stop button (a full teardown,
	// distinct from pause) would just be redundant. A conversation attached
	// to a static environment gets the same exception, for the same reason:
	// agent-runner now ends every one of its turns in a terminal status
	// (never "paused" — see handler.Handle's own isChat/EnvironmentID
	// branch), the same way an ACP conversation always has, so this is
	// effectively never reachable in a non-terminal state for one anyway;
	// excluding it explicitly rather than relying on that is what keeps this
	// correct even mid-turn (queued/running), when isTerminal is false.
	const isTerminal =
		conversation.status === "finished" ||
		conversation.status === "failed" ||
		conversation.status === "stopped";
	const showStop = !(
		isTerminal ||
		isACP ||
		conversation.environment_id ||
		!canControl
	);
	if (!showStop && !showRetry) return null;

	return (
		<div className="flex items-center gap-2">
			{showRetry && (
				<Button
					size="sm"
					variant="outline"
					className="h-7 text-xs gap-1.5"
					onClick={() => retryMut.mutate()}
					disabled={retryMut.isPending}
				>
					{retryMut.isPending ? (
						<Spinner aria-hidden="true" className="size-3" />
					) : (
						<RotateCcw className="size-3" />
					)}
					{t("agents.conversationView.retry")}
				</Button>
			)}
			{showStop && (
				<Button
					size="sm"
					variant="outline"
					className="h-7 text-xs gap-1.5 text-destructive border-destructive/30 hover:bg-destructive/10"
					onClick={() => stopMut.mutate()}
					disabled={stopMut.isPending}
				>
					{stopMut.isPending ? (
						<Spinner aria-hidden="true" className="size-3" />
					) : (
						<Square className="size-3" />
					)}
					{t("agents.conversationView.stop")}
				</Button>
			)}
		</div>
	);
}

// ── Main component ────────────────────────────────────────────────────────────

interface ConversationViewProps {
	/** Absent for a global-chat conversation (home/admin pages, no project). */
	projectId?: string;
	conversationId: string;
}

export function ConversationView({
	projectId,
	conversationId: routeConversationId,
}: ConversationViewProps) {
	const { t } = useTranslation("projects");
	const qc = useQueryClient();

	// Normally mirrors the `conversationId` prop, but a reply can silently
	// start a fresh conversation server-side (see onNew below) — tracking it
	// locally lets this view follow along without the caller (route param or
	// modal state) needing to know. Resyncs if the caller points us at a
	// genuinely different conversation (e.g. navigating to another permalink).
	const [conversationId, setConversationId] = useState(routeConversationId);
	useEffect(() => {
		setConversationId(routeConversationId);
		setSendError(null);
	}, [routeConversationId]);

	// assistant-ui's onNew rejection isn't caught anywhere in its own
	// send/append chain (ComposerRuntimeCore.send -> handleSend ->
	// ThreadRuntimeCore.append all call the next step unawaited, so a thrown
	// Error here becomes an unhandled promise rejection, not a rendered
	// MessageError — that primitive reads a message's own persisted
	// status.reason==="error", which only a server-confirmed failed turn ever
	// has). Driven by local state and rendered via viewportOverlay instead,
	// alongside the existing conversation.error_message box below.
	const [sendError, setSendError] = useState<string | null>(null);

	const {
		data: conversation,
		isLoading: convLoading,
		isError,
		error: conversationError,
	} = useQuery(
		projectId
			? conversationQueryOptions(projectId, conversationId)
			: globalConversationQueryOptions(conversationId),
	);
	// 403: the caller may not read this conversation (for global chat, may not
	// read conversations with its agent). 404: it does not exist, was deleted,
	// or is someone else's private chat. Both leave `data` undefined, or stale
	// data plus isError true on a later refetch — told apart so a caller who's
	// simply not allowed to see it gets told why, instead of a "not found"/
	// "failed" message implying the conversation itself is broken or gone.
	const noPermission = isError && isForbiddenError(conversationError);
	const {
		events,
		isLoading: eventsLoading,
		hasOlder,
		isLoadingOlder,
		loadOlder,
		newBelow,
		setFollowing,
		jumpToLatest,
		jumpCount,
	} = useConversationEventWindow({
		projectId,
		conversationId,
		ready: !convLoading,
	});
	// Project scope: GET /projects/:id/agents/:agentId (project members may
	// always read their own project's agents). Global scope: the caller may
	// not have agents.read (admin-gated), so this looks the
	// agent up by id in the list open to everyone instead (same as
	// ai-chat-float-global.tsx), which also has agents the caller may no longer
	// chat with.
	const { data: projectAgent } = useQuery({
		...agentQueryOptions(projectId ?? "", conversation?.agent_id ?? ""),
		enabled: !!projectId && !!conversation?.agent_id,
	});
	const getGlobalAgent = useAgentDirectory(null);
	const agent = projectId
		? projectAgent
		: getGlobalAgent(conversation?.agent_id);
	const isACP = agent?.agent_type === "acp";
	// ACP conversations never spin up a sandbox (the local bridge daemon runs
	// entirely on the user's own machine — see internal/acpbridge/dispatch.go's
	// doc comment), so there's no "setting up your environment" phase for
	// them at all; they're ready as soon as they're dispatched.
	const environmentReady = isEnvironmentReady(isACP, events);

	// Shows the sender's message and the "thinking" state immediately, rather
	// than once the server has persisted the turn's user_message event.
	const optimistic = useOptimisticUserMessage(
		events,
		conversationId,
		conversation?.status === "queued",
	);
	const isRunning =
		optimistic.pending ||
		conversation?.status === "queued" ||
		conversation?.status === "running";
	const isTerminal =
		conversation?.status === "finished" ||
		conversation?.status === "failed" ||
		conversation?.status === "stopped";
	// The backend requires conversations.write to reply/stop/pause, from a
	// project role or for global chat (no projectId) from a workspace role, so
	// a caller with conversations.read only gets a read-only view here instead
	// of controls that would just 403.
	const {
		canRead,
		canWrite: canControl,
		isLoading: accessLoading,
	} = useConversationAccess(projectId);
	const needsMembership = useIsNotProjectMember(projectId) && canRead;
	const canReply = canControl && canReplyToConversation(conversation, isACP);
	const { dialog: agentBusyDialog, send: sendWithBusyPrompt } =
		useAgentBusyPrompt();
	const permissions = usePermissionAnswers(projectId, conversationId);

	const messages = useMemo(
		() => eventsToThreadMessages(optimistic.events, isRunning),
		[optimistic.events, isRunning],
	);
	const tailKey = threadTailKey(messages);

	const invalidate = (id: string = conversationId) => {
		if (projectId) {
			qc.invalidateQueries({
				queryKey: ["projects", projectId, "conversations", id],
			});
			qc.invalidateQueries({
				queryKey: ["projects", projectId, "conversations"],
			});
		} else {
			qc.invalidateQueries({
				queryKey: ["global-chat", "conversations", id],
			});
			qc.invalidateQueries({ queryKey: ["global-chat", "conversations"] });
		}
	};

	const onNew = async (text: string) => {
		if (!conversation) {
			throw new Error(t("agents.conversationView.conversationEnded"));
		}
		// Snapshot now (not read again after any await) so a badge staged
		// mid-send can't sneak into this message or get cleared under it.
		const contextItems = useContextInjectionStore.getState().items;

		setSendError(null);
		optimistic.begin({ text, contextItems });
		// While the busy dialog is open the message hasn't been sent yet.
		const busyHooks = {
			onAsk: optimistic.discard,
			onResume: () => optimistic.begin({ text, contextItems }),
		};
		// Sending is the reader asking to see the reply: without this a reader
		// who had scrolled up keeps `following` off, and everything that
		// arrives afterwards (their own message included) is withheld.
		jumpToLatest();
		try {
			if (!conversation.chat_session_id) {
				// A conversation of a non-chat trigger type (task_assigned,
				// comment_mention, etc.) — either ACP, or an LLM conversation
				// attached to a static environment (see canReply's own doc
				// comment) — reply in place on the same conversation_id rather
				// than through a chat session. Routed through the same busy
				// prompt as the chat-session branch below: the server enforces
				// the exact same parallelism/folder capacity check on this
				// resume path (see services/api's resumeConversationMessage).
				await sendWithBusyPrompt(
					(onBusy) =>
						projectId
							? sendConversationMessage(
									projectId,
									conversation.id,
									text,
									contextItems,
									onBusy,
								)
							: sendGlobalConversationMessage(
									conversation.id,
									text,
									contextItems,
									onBusy,
								),
					busyHooks,
				);
				useContextInjectionStore.getState().clear();
				invalidate();
				return;
			}

			const chatSessionId = conversation.chat_session_id;
			const result = await sendWithBusyPrompt(
				(onBusy) =>
					projectId
						? sendChatMessage(projectId, conversation.agent_id, chatSessionId, {
								message: text,
								contextItems,
								on_busy: onBusy,
							})
						: sendGlobalChatMessage(chatSessionId, {
								message: text,
								contextItems,
								on_busy: onBusy,
							}),
				busyHooks,
			);
			// The agent has the chat_message trigger switched off: the server
			// no-ops, so there is no conversation to follow.
			if (!result) {
				optimistic.discard();
				setSendError(t("agents.triggerDisabled"));
				return;
			}
			useContextInjectionStore.getState().clear();
			// The previous conversation may have already ended (explicitly
			// stopped, or reaped after 3 minutes with no heartbeat) — replying
			// then silently starts a fresh conversation server-side. Follow it,
			// otherwise this view keeps polling the old (now terminal)
			// conversation and the reply appears to vanish.
			if (result.id !== conversationId) {
				qc.setQueryData(
					(projectId
						? conversationQueryOptions(projectId, result.id)
						: globalConversationQueryOptions(result.id)
					).queryKey,
					result,
				);
				optimistic.follow(result.id);
				setConversationId(result.id);
			}
			invalidate(result.id);
		} catch (err) {
			optimistic.discard();
			const key = chatSessionAccessDeniedKey(err);
			if (key) {
				setSendError(t(key));
				return;
			}
			// Any other client error the API explained: show its message instead
			// of dropping it as an unhandled rejection the person never sees.
			const apiMessage = chatSessionApiErrorMessage(err);
			if (apiMessage) {
				setSendError(apiMessage);
				return;
			}
			throw err;
		}
	};

	const onCancel = async () => {
		if (!conversation) return;
		if (projectId) {
			await pauseConversation(projectId, conversation.id);
		} else {
			await pauseGlobalConversation(conversation.id);
		}
		invalidate();
	};

	// Pings the agent-runner service every ~30s while this chat conversation is
	// loaded, so its sandbox's idle timer never trips as long as this view
	// stays open — mirrors the heartbeat in ai-chat-float.tsx. Only chat
	// conversations have a sandbox that pauses between turns; task/comment
	// triggered ones would just be a pointless no-op server-side. ACP
	// conversations have no cloud sandbox to keep alive either (the user's
	// local bridge daemon owns their lifecycle instead), so heartbeating one
	// would just be a wasted round trip. Same for a conversation attached to a
	// static environment (environment_id set): keepSandboxAlive's
	// EnvironmentID guard in agent-runner never registers it in the
	// paused-sandbox registry the heartbeat control message refreshes, so a
	// heartbeat for one is a guaranteed no-op there too — its container's
	// idle clock is driven by TouchEnvironment after each turn instead.
	useEffect(() => {
		if (
			conversation?.trigger_type !== "chat_message" ||
			isTerminal ||
			isACP ||
			conversation?.environment_id
		)
			return;
		const ping = () => {
			void (
				projectId
					? heartbeatConversation(projectId, conversationId)
					: heartbeatGlobalConversation(conversationId)
			).catch(() => {});
		};
		ping();
		const interval = setInterval(ping, CONVERSATION_HEARTBEAT_INTERVAL_MS);
		return () => clearInterval(interval);
	}, [
		conversation?.trigger_type,
		conversation?.environment_id,
		isTerminal,
		isACP,
		projectId,
		conversationId,
	]);

	// Safety net for a dropped realtime message — see
	// CONVERSATION_RECONCILE_INTERVAL_MS's doc comment. Re-invalidates exactly
	// what an "agent.*" status event already invalidates (the conversation
	// itself and its event window), so a socket miss self-heals within one
	// tick instead of requiring a page reload. Only while genuinely in
	// flight: a paused/terminal conversation has nothing new to reconcile.
	useEffect(() => {
		if (!isRunning) return;
		const reconcile = () => {
			void qc.invalidateQueries({
				queryKey: projectId
					? ["projects", projectId, "conversations", conversationId]
					: ["global-chat", "conversations", conversationId],
			});
			void qc.invalidateQueries({
				queryKey: conversationEventWindowKey(conversationId),
			});
		};
		const interval = setInterval(reconcile, CONVERSATION_RECONCILE_INTERVAL_MS);
		return () => clearInterval(interval);
	}, [isRunning, projectId, conversationId, qc]);

	// A conversation also 403s for a caller who holds the permission but no
	// membership, who must not be told they lack the permission.
	const noPermissionView = (
		<div className="flex h-full flex-col items-center justify-center p-6">
			{projectId && needsMembership ? (
				<ProjectMembershipNotice projectId={projectId} action="chat" />
			) : (
				<NoPermissionState
					title={t("agents.conversationView.noPermission.title")}
					description={t(
						projectId
							? "agents.conversationView.noPermission.description"
							: "conversationsPage.list.noPermission.globalDescription",
					)}
				/>
			)}
		</div>
	);

	// Waits for the permissions too, so a failed run does not first render as a
	// dead end, nor the thread without its composer.
	if (convLoading || eventsLoading || accessLoading) {
		return (
			<div className="flex flex-col h-full gap-4 p-6">
				<Skeleton className="h-10 w-full rounded-xl" />
				<div className="space-y-4 flex-1">
					{Array.from({ length: 4 }).map((_, i) => (
						// biome-ignore lint/suspicious/noArrayIndexKey: skeleton
						<Skeleton key={i} className="h-16 w-3/4 rounded-2xl" />
					))}
				</div>
			</div>
		);
	}

	if (!conversation) {
		if (noPermission) return noPermissionView;
		return (
			<div className="flex flex-col h-full items-center justify-center text-muted-foreground/90 gap-3">
				<Bot className="size-10" />
				<p className="text-sm">{t("agents.conversationView.notFound")}</p>
			</div>
		);
	}

	// A previously-loaded conversation whose access was revoked mid-session
	// (or whose agent just became restricted) keeps its last-known data
	// while a background refetch 403s — checked ahead of the generic failure
	// fallback below so that case reads as a permission message, not as the
	// agent run itself having failed.
	if (noPermission) return noPermissionView;

	// Show the error fallback only when the conversation failed AND produced
	// no visible messages. When messages exist, render the Thread normally so
	// the user can trace what happened before the failure — the header's
	// status badge and the bottom error footer already convey the failure.
	// Skipped when canReply is true (an ACP conversation, or one attached to
	// a static environment, both of which stay replyable straight through a
	// failure) so the user can retry instead of hitting a dead end.
	if (
		isError ||
		(conversation.status === "failed" && messages.length === 0 && !canReply)
	) {
		return (
			<div className="flex flex-col h-full items-center justify-center gap-4 p-6">
				<div className="flex size-12 items-center justify-center rounded-full bg-destructive/10">
					<AlertTriangle className="size-6 text-destructive" />
				</div>
				<div className="text-center space-y-1">
					<p className="text-sm font-medium text-destructive">
						{t("agents.conversationView.failed")}
					</p>
					<p className="text-xs text-muted-foreground wrap-break-word">
						{conversation.error_message ??
							t("agents.conversationView.noOutput")}
					</p>
				</div>
				{!isError && (
					<ConversationControls
						projectId={projectId}
						conversation={conversation}
						isACP={isACP}
						canControl={canControl}
					/>
				)}
			</div>
		);
	}

	const statusColor = CONVERSATION_STATUS_COLORS[conversation.status];
	const statusLabel = CONVERSATION_STATUS_LABELS[conversation.status];

	return (
		<div className="flex flex-col h-full min-h-0">
			{/* Header */}
			<div className="shrink-0 border-b border-border/60 px-5 py-3 flex items-center gap-3 bg-background/80 backdrop-blur-sm">
				<div className="flex items-center gap-2 min-w-0 flex-1">
					<Bot className="size-4 text-primary shrink-0" />
					<span className="text-sm font-medium truncate">
						{conversation.trigger_type === "chat_message"
							? t("agents.conversationView.chatSession")
							: t("agents.conversationView.taskSession")}
					</span>
					{projectId && conversation.task_id && (
						<ConversationTaskLink
							projectId={projectId}
							taskId={conversation.task_id}
						/>
					)}
					<Badge
						variant="outline"
						className={cn("text-xs font-semibold shrink-0", statusColor)}
					>
						{statusLabel}
					</Badge>
					{conversation.interrupt_reason && (
						<InterruptReasonLabel
							reason={conversation.interrupt_reason}
							errorMessage={conversation.error_message}
							className="text-xs"
						/>
					)}
					{projectId && conversation.retry_of_conversation_id && (
						<Link
							to="/projects/$projectId/conversations/$conversationId"
							params={{
								projectId,
								conversationId: conversation.retry_of_conversation_id,
							}}
							className="flex shrink-0 items-center gap-1 text-xs text-muted-foreground hover:text-foreground transition-colors"
						>
							<History className="size-3" aria-hidden="true" />
							{t("agents.conversationView.retryOf")}
						</Link>
					)}
				</div>

				<div className="flex items-center gap-3 shrink-0">
					{conversation.branch_name && (
						<span className="flex items-center gap-1 text-xs text-muted-foreground">
							<GitBranch className="size-3" />
							{conversation.branch_name}
						</span>
					)}
					{conversation.pr_url && (
						<a
							href={conversation.pr_url}
							target="_blank"
							rel="noreferrer"
							className="flex items-center gap-1 text-xs text-muted-foreground hover:text-foreground transition-colors"
						>
							<GitPullRequest className="size-3" />
							{t("agents.conversationView.pr")}
						</a>
					)}
					{projectId && conversation.environment_id && (
						<Link
							to="/projects/$projectId/environments/$environmentId/connect"
							params={{
								projectId,
								environmentId: conversation.environment_id,
							}}
							className={buttonVariants({ variant: "outline", size: "sm" })}
						>
							<ExternalLink className="size-3" />
							{t("agents.conversationView.connect")}
						</Link>
					)}
					<ConversationControls
						projectId={projectId}
						conversation={conversation}
						isACP={isACP}
						canControl={canControl}
					/>
				</div>
			</div>

			{/* Thread */}
			<div className="flex-1 min-h-0">
				<Thread
					messages={messages}
					isRunning={isRunning}
					disabled={!canReply}
					onSend={onNew}
					onCancel={onCancel}
					permissions={permissions}
					turnAnchor="bottom"
					environmentReady={environmentReady}
					viewportHeader={
						<LoadOlderEvents
							hasOlder={hasOlder}
							isLoadingOlder={isLoadingOlder}
							loadOlder={loadOlder}
						/>
					}
					viewportOverlay={
						<>
							{conversation.error_message && (
								<ConversationErrorBox message={conversation.error_message} />
							)}
							{sendError && <ConversationErrorBox message={sendError} />}
							<TailFollowIndicator
								newBelow={newBelow}
								setFollowing={setFollowing}
								jumpToLatest={jumpToLatest}
								jumpCount={jumpCount}
								tailKey={tailKey}
							/>
						</>
					}
				/>
			</div>
			{agentBusyDialog}
		</div>
	);
}
