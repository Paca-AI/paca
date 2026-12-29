import { useQuery, useQueryClient } from "@tanstack/react-query";
import { AlertTriangle, Bot, Plus, X } from "lucide-react";
import { useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { Thread } from "@/components/chat/thread";
import {
	AgentPickerContext,
	AgentPickerInline,
	AUTO_AGENT_ID,
	useAgentPicker,
} from "@/components/projects/agents/agent-picker";
import { ProjectMembershipNotice } from "@/components/projects/project-membership-notice";
import { Button } from "@/components/ui/button";
import { useIsNotProjectMember } from "@/hooks/use-project-membership";
import {
	type AgentConversation,
	agentQueryOptions,
	CONVERSATION_HEARTBEAT_INTERVAL_MS,
	conversationQueryOptions,
	heartbeatConversation,
	pauseConversation,
	resolveAutoAgent,
	sendChatMessage,
	sendConversationMessage,
	startChatSession,
	stopConversation,
} from "@/lib/agent-api";
import { useContextInjectionStore } from "@/lib/context-injection-store";
import { cn } from "@/lib/utils";
import { ConversationErrorBox } from "./agents/conversation-error-box";
import {
	canReplyToConversation,
	chatSessionAccessDeniedKey,
	chatSessionApiErrorMessage,
	eventsToThreadMessages,
	isEnvironmentReady,
} from "./agents/conversation-to-thread-messages";
import { useConversationEventWindow } from "./agents/use-conversation-event-window";
import { useOptimisticUserMessage } from "./agents/use-optimistic-user-message";
import { usePermissionAnswers } from "./agents/use-permission-answers";

interface AIChatFloatProps {
	projectId: string;
}

// Floating chatbox is a compact overlay — no room for (and no need for) the
// full-page welcome heading, so suppress it here; the conversation page's
// blank composer still shows it via Thread's default.
const THREAD_COMPONENTS = {
	ComposerStart: AgentPickerInline,
	Welcome: () => null,
};

// ── Failed conversation banner ────────────────────────────────────────────────

/**
 * Shown when the current conversation failed without producing any visible
 * messages. The Thread shows nothing for such a conversation; without this
 * banner the user would see a blank chat panel with no feedback.
 */
function FloatingChatFailedBanner({
	message,
}: {
	message: string | null | undefined;
}) {
	const { t } = useTranslation("projects");
	return (
		<div className="flex flex-col items-center gap-3 px-6 py-8 text-center">
			<div className="flex size-10 items-center justify-center rounded-full bg-destructive/10">
				<AlertTriangle className="size-5 text-destructive" />
			</div>
			<div className="space-y-1">
				<p className="text-sm font-medium text-destructive">
					{t("agents.conversationView.failed")}
				</p>
				<p className="text-xs text-muted-foreground wrap-break-word">
					{message ?? t("agents.conversationView.noOutput")}
				</p>
			</div>
		</div>
	);
}

// ── Component ─────────────────────────────────────────────────────────────────

export function AIChatFloat({ projectId }: AIChatFloatProps) {
	const { t } = useTranslation("projects");
	const [open, setOpen] = useState(false);
	const [conversationId, setConversationId] = useState<string | null>(null);
	const [isSubmitting, setIsSubmitting] = useState(false);
	// assistant-ui's onNew rejection isn't caught anywhere in its own
	// send/append chain (ComposerRuntimeCore.send -> handleSend ->
	// ThreadRuntimeCore.append all call the next step unawaited, so a thrown
	// Error here becomes an unhandled promise rejection, not a rendered
	// MessageError — that primitive reads a message's own persisted
	// status.reason==="error", which only a server-confirmed failed turn ever
	// has). Driven by local state and rendered via viewportOverlay instead,
	// alongside the existing conversation.error_message box below.
	const [sendError, setSendError] = useState<string | null>(null);
	const qc = useQueryClient();

	// Locked once a conversation exists — the agent is fixed for its
	// lifetime; switching it here would silently do nothing useful.
	const { agentId, pickerState } = useAgentPicker(projectId, {
		disabled: !!conversationId,
	});

	const { data: conversation } = useQuery({
		...conversationQueryOptions(projectId, conversationId ?? ""),
		enabled: !!conversationId,
	});
	// Live window (realtime events merged in), not the plain events query:
	// persisted events only land in the live tail cache, so the plain query
	// stayed stale until the next status change.
	const { events } = useConversationEventWindow({
		projectId,
		conversationId: conversationId ?? "",
		ready: !!conversationId,
	});
	const { data: agent } = useQuery({
		...agentQueryOptions(projectId, conversation?.agent_id ?? ""),
		enabled: !!conversation?.agent_id,
	});
	const isACP = agent?.agent_type === "acp";
	const environmentReady = isEnvironmentReady(isACP, events);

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

	const messages = useMemo(
		() =>
			conversationId || optimistic.pending
				? eventsToThreadMessages(optimistic.events, isRunning)
				: [],
		[optimistic.events, optimistic.pending, isRunning, conversationId],
	);

	const invalidate = (id: string | null = conversationId) => {
		if (id) {
			qc.invalidateQueries({
				queryKey: ["projects", projectId, "conversations", id],
			});
		}
		qc.invalidateQueries({
			queryKey: ["projects", projectId, "conversations"],
		});
	};

	const onNew = async (text: string) => {
		// Snapshot now (not read again after any await) so a badge staged
		// mid-send can't sneak into this message or get cleared under it.
		const contextItems = useContextInjectionStore.getState().items;

		// Guards against a fast double-Enter firing two requests (e.g. two
		// chat sessions) before the first one resolves and flips isRunning.
		setIsSubmitting(true);
		optimistic.begin({ text, contextItems });
		setSendError(null);
		try {
			if (!conversationId) {
				if (!agentId) throw new Error(t("aiChat.selectAgentFirst"));
				// "Auto" isn't a real agent — resolve it to one via Jev, based
				// on this opening message, before starting the session.
				const resolvedAgentId =
					agentId === AUTO_AGENT_ID
						? (await resolveAutoAgent(projectId, text)).agent_id
						: agentId;
				const result = await startChatSession(projectId, resolvedAgentId, {
					message: text,
					contextItems,
				});
				// The agent has the chat_message trigger switched off: the
				// server no-ops, so there is no session and no conversation.
				if (!result.conversation) {
					optimistic.discard();
					setSendError(t("agents.triggerDisabled"));
					return;
				}
				useContextInjectionStore.getState().clear();
				// Seed the cache before flipping conversationId so the Thread
				// doesn't flash a "can't reply" state while the query resolves.
				qc.setQueryData(
					conversationQueryOptions(projectId, result.conversation.id).queryKey,
					result.conversation,
				);
				optimistic.follow(result.conversation.id);
				setConversationId(result.conversation.id);
				void qc.invalidateQueries({
					queryKey: ["projects", projectId, "conversations"],
				});
				return;
			}

			if (!conversation) {
				throw new Error(t("agents.conversationView.conversationEnded"));
			}
			if (!conversation.chat_session_id) {
				// ACP, or an LLM conversation attached to a static environment
				// (see canReplyToConversation's own doc comment) — reply in
				// place on the same conversation_id rather than through a chat
				// session.
				await sendConversationMessage(
					projectId,
					conversation.id,
					text,
					contextItems,
				);
				useContextInjectionStore.getState().clear();
				invalidate();
				return;
			}
			const result = await sendChatMessage(
				projectId,
				conversation.agent_id,
				conversation.chat_session_id,
				{ message: text, contextItems },
			);
			// See the start-session branch above: a switched-off chat_message
			// trigger no-ops on the server.
			if (!result) {
				optimistic.discard();
				setSendError(t("agents.triggerDisabled"));
				return;
			}
			useContextInjectionStore.getState().clear();
			// The previous conversation may have already ended (explicitly
			// stopped, or reaped after 3 minutes with no heartbeat) — replying
			// then silently starts a fresh conversation server-side. Follow it,
			// otherwise the UI keeps polling the old (now terminal) conversation
			// and the reply appears to vanish.
			if (result.id !== conversationId) {
				qc.setQueryData(
					conversationQueryOptions(projectId, result.id).queryKey,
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
		} finally {
			setIsSubmitting(false);
		}
	};

	const onCancel = async () => {
		if (!conversationId) return;
		await pauseConversation(projectId, conversationId);
		invalidate();
	};

	// !conversationId: no conversation yet, so there's nothing to be blocked
	// on — the composer is for starting a brand new one. See
	// canReplyToConversation's own doc comment for every other case.
	// Chatting needs a project membership, which a workspace-wide role such
	// as the super admin's "*" does not give (#950).
	const notMember = useIsNotProjectMember(projectId);
	const canReply =
		!notMember &&
		(!conversationId || canReplyToConversation(conversation, isACP));

	const permissions = usePermissionAnswers(projectId, conversationId);

	const showFailedBanner =
		!!conversationId &&
		isTerminal &&
		conversation?.status === "failed" &&
		messages.length === 0 &&
		!canReply;

	// Chat sandboxes are kept alive between replies (see conversation-view's
	// composer) — starting a new conversation in this window should
	// explicitly end the one being left behind rather than leaving it running
	// indefinitely. Best-effort: a failure here (e.g. it already ended) is
	// not worth surfacing to the user.
	//
	// Exception: while the agent is actively working (queued/running), don't
	// stop it — let it finish server-side; the user can check back later.
	// Only "paused" (idle, waiting for a reply) gets stopped here.
	//
	// Collapsing the floating panel does NOT end the conversation anymore —
	// only starting a new one here, or the tab going quiet for 3 minutes
	// (see the heartbeat effect below), does.
	function endConversation(id: string) {
		const cached = qc.getQueryData<AgentConversation>(
			conversationQueryOptions(projectId, id).queryKey,
		);
		if (cached?.status === "queued" || cached?.status === "running") return;
		void stopConversation(projectId, id).catch(() => {});
	}

	function handleNewConversation() {
		if (conversationId) endConversation(conversationId);
		setConversationId(null);
		setSendError(null);
	}

	function handleToggleOpen() {
		setOpen((o) => !o);
	}

	// Pings the agent-runner service every ~30s while this tab has a conversation
	// loaded (regardless of whether the panel is expanded or collapsed), so
	// its sandbox's idle timer never trips as long as the tab stays open. If
	// the tab closes (or the network drops), heartbeats simply stop and
	// agent-runner's idle reaper reclaims the sandbox once ~3 minutes pass with
	// no heartbeat — this replaces the old pagehide-triggered immediate stop.
	// ACP conversations skip this entirely: there's no cloud sandbox to keep
	// alive (the user's local bridge daemon owns that lifecycle instead), so
	// heartbeating one would just be a wasted round trip. Same for a
	// conversation attached to a static environment (environment_id set) —
	// see conversation-view.tsx's matching heartbeat effect for why that's a
	// guaranteed no-op server-side too.
	useEffect(() => {
		if (!conversationId || isTerminal || isACP || conversation?.environment_id)
			return;
		const id = conversationId;
		void heartbeatConversation(projectId, id).catch(() => {});
		const interval = setInterval(() => {
			void heartbeatConversation(projectId, id).catch(() => {});
		}, CONVERSATION_HEARTBEAT_INTERVAL_MS);
		return () => clearInterval(interval);
	}, [
		conversationId,
		conversation?.environment_id,
		isTerminal,
		isACP,
		projectId,
	]);

	return (
		<>
			{/* Floating trigger button */}
			<button
				type="button"
				aria-label={t("aiChat.chatWithAgent")}
				onClick={handleToggleOpen}
				className={cn(
					// z-70: must stay above the task-detail dialog (z-50, with its
					// own backdrop-blur) so the float stays clickable and unblurred
					// while that dialog is open, and above its nested field dialog
					// (z-60) too.
					"fixed bottom-6 right-6 z-70 flex size-12 items-center justify-center rounded-full shadow-lg transition-all hover:scale-105",
					open
						? "bg-muted text-foreground border border-border"
						: "bg-primary text-primary-foreground hover:bg-primary/90",
				)}
			>
				{open ? <X className="size-5" /> : <Bot className="size-5" />}
			</button>

			{/* Chat panel */}
			{open && (
				<div
					className={cn(
						"fixed bottom-20 right-6 z-70 flex w-95 flex-col overflow-hidden rounded-2xl border border-border/60 bg-background shadow-2xl",
						conversationId ? "h-150" : "max-h-150",
					)}
				>
					{/* Panel header */}
					<div className="flex shrink-0 items-center justify-between border-b border-border/60 bg-muted/30 px-4 py-3">
						<div className="flex items-center gap-2">
							<Bot className="size-4 text-primary" />
							<span className="text-sm font-semibold">
								{t("aiChat.chatWithAgent")}
							</span>
						</div>
						{conversationId && (
							<Button
								size="sm"
								variant="outline"
								className="h-7 gap-1.5 text-xs"
								onClick={handleNewConversation}
							>
								<Plus className="size-3" />
								{t("aiChat.newConversation")}
							</Button>
						)}
					</div>

					<div className="min-h-0 flex-1 overflow-y-auto">
						{showFailedBanner ? (
							<FloatingChatFailedBanner message={conversation?.error_message} />
						) : (
							<AgentPickerContext.Provider value={pickerState}>
								<Thread
									messages={messages}
									isRunning={isRunning}
									disabled={!canReply}
									onSend={onNew}
									sendDisabled={(!conversationId && !agentId) || isSubmitting}
									onCancel={onCancel}
									permissions={permissions}
									components={THREAD_COMPONENTS}
									environmentReady={environmentReady}
									// A chat_message trigger always persists the user's own
									// message before the agent runs (see handler.Handle), so
									// a failed/recoverable turn almost never has
									// messages.length === 0 — showFailedBanner above
									// essentially never fires for the common case. Rendered
									// inside the message flow (not a page footer below the
									// composer, which read as small print easy to miss) so a
									// failure with a visible message still explains itself.
									viewportOverlay={
										notMember ? (
											<ProjectMembershipNotice
												projectId={projectId}
												action="chat"
											/>
										) : conversation?.error_message || sendError ? (
											<>
												{conversation?.error_message && (
													<ConversationErrorBox
														message={conversation.error_message}
													/>
												)}
												{sendError && (
													<ConversationErrorBox message={sendError} />
												)}
											</>
										) : undefined
									}
								/>
							</AgentPickerContext.Provider>
						)}
					</div>
				</div>
			)}
		</>
	);
}
