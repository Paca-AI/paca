import type {
	ChatMessage,
	ChatPermissionOption,
	ChatPermissionPart,
} from "@/components/chat/types";
import type {
	AgentConversation,
	AgentConversationEvent,
} from "@/lib/agent-api";
import {
	ApiErrorCode,
	getApiErrorCode,
	getApiErrorMessage,
	isForbiddenError,
} from "@/lib/api-error";
import { parseContextItems } from "@/lib/context-items";

// Literal union, not a plain string, so callers can pass this straight into
// react-i18next's `t()` — its typed key argument rejects a widened `string`
// (see the "Type 'string' is not assignable to type ..." error this
// produces if loosened).
type ChatSessionAccessDeniedKey =
	| "agents.conversationView.chatNoPermission"
	| "agents.conversationView.chatMembershipRequired"
	| "agents.conversationView.cliProviderNeedsEnvironment";

// Classifies a failed chat-session dispatch (startChatSession/sendChatMessage
// and their sibling calls in new-conversation-thread.tsx,
// conversation-view.tsx, ai-chat-float.tsx) into a projects.json translation
// key. Each onNew wraps its dispatch call in try/catch and does
// `const key = chatSessionAccessDeniedKey(err); if (key)
// setSendError(t(key)); else throw err;`, rendering the translated message
// via a local `sendError` state + `<ConversationErrorBox>` — NOT by
// throwing and letting assistant-ui catch it: a thrown error from onNew
// becomes an unhandled promise rejection rather than a rendered message, so
// re-throwing is reserved for cases the caller still wants propagated.
// Returns null for anything it doesn't classify, so the caller falls back to
// chatSessionApiErrorMessage, or re-throws the original error unchanged
// rather than misreporting a network failure or busy-dialog cancellation as
// a permission problem. Stays i18n-free like the rest of this file — callers
// own translating the returned key, this only classifies.
export function chatSessionAccessDeniedKey(
	err: unknown,
): ChatSessionAccessDeniedKey | null {
	// Checked before the generic 403: membership is fixable by the caller
	// (join the project), so it must not read as "no permission".
	if (getApiErrorCode(err) === ApiErrorCode.ProjectMembershipRequired) {
		return "agents.conversationView.chatMembershipRequired";
	}
	if (isForbiddenError(err)) {
		return "agents.conversationView.chatNoPermission";
	}
	if (
		getApiErrorCode(err) ===
		ApiErrorCode.AgentDefaultEnvironmentRequiredForCLIProvider
	) {
		return "agents.conversationView.cliProviderNeedsEnvironment";
	}
	return null;
}

// The API's own message for a rejected chat request (4xx only: a 5xx message
// can carry server internals and is not meant for the person). Null when
// there is none, so the caller re-throws.
export function chatSessionApiErrorMessage(err: unknown): string | null {
	const status = (err as { response?: { status?: number } })?.response?.status;
	if (typeof status !== "number" || status < 400 || status >= 500) return null;
	return getApiErrorMessage(err);
}

// Extract plain text from a content block array [{type:"text", text:"..."}] or a bare string.
export function extractContentText(content: unknown): string | null {
	if (Array.isArray(content)) {
		const parts = (content as Array<unknown>)
			.map((c) => {
				if (typeof c === "object" && c !== null && "text" in c) {
					const t = (c as { text: unknown }).text;
					return typeof t === "string" ? t : null;
				}
				return null;
			})
			.filter((t): t is string => t !== null && t.trim().length > 0);
		return parts.length > 0 ? parts.join("\n\n").trim() : null;
	}
	if (typeof content === "string" && content.trim().length > 0) {
		return content.trim();
	}
	return null;
}

// Extracts text from a single ACP ContentBlock object ({type, text} — not
// an array, unlike extractContentText's inputs). agent-runner (services/
// agent-runner/internal/acp/types.go) writes this shape directly as
// agent_message_chunk's `content` field and, wrapped one level deeper, as
// each entry of tool_call_update's `content` array.
function extractAcpBlockText(block: unknown): string | null {
	if (typeof block !== "object" || block === null) return null;
	const text = (block as Record<string, unknown>).text;
	return typeof text === "string" && text.length > 0 ? text : null;
}

// tool_call_update's `content` is an array of {type, content: ContentBlock}
// wrapper objects (ToolCallUpdate.Content in the Go source) — mirrors that
// struct's own Text() helper.
function extractToolCallUpdateText(content: unknown): string | null {
	if (!Array.isArray(content)) return null;
	const parts = (content as Array<unknown>)
		.map((c) => {
			if (typeof c !== "object" || c === null) return null;
			return extractAcpBlockText((c as Record<string, unknown>).content);
		})
		.filter((t): t is string => t !== null);
	return parts.length > 0 ? parts.join("") : null;
}

export interface ToolDiffBlock {
	path?: string;
	oldText: string | null;
	newText: string;
}

// ACP-spec edit tools (Claude Code / Codex / Gemini CLI) report file changes as
// `{type: "diff", path, old_text, new_text}` content blocks rather than
// exposing before/after text through `raw_input` directly — see
// ACPToolCallEvent.is_patch_edit in the SDK. `old_text` is snake_case as
// written by the backend's `model_dump(mode="json")` (no alias), but ACP's own
// JSON wire format uses camelCase, so both are checked for robustness.
function extractDiffBlocks(content: unknown): ToolDiffBlock[] | null {
	if (!Array.isArray(content)) return null;
	const diffs: ToolDiffBlock[] = [];
	for (const block of content) {
		if (typeof block !== "object" || block === null) continue;
		const b = block as Record<string, unknown>;
		if (b.type !== "diff") continue;
		const newText =
			typeof b.new_text === "string"
				? b.new_text
				: typeof b.newText === "string"
					? b.newText
					: null;
		if (newText === null) continue;
		const oldText =
			typeof b.old_text === "string"
				? b.old_text
				: typeof b.oldText === "string"
					? b.oldText
					: null;
		diffs.push({
			path: typeof b.path === "string" ? b.path : undefined,
			oldText,
			newText,
		});
	}
	return diffs.length > 0 ? diffs : null;
}

// Native OpenHands SDK `file_editor` tool (regular, non-ACP agent
// conversations) reports edits via `old_content`/`new_content` on the
// FileEditorObservation that follows the ActionEvent, not through a
// diff-type content block the way ACPToolCallEvent does. Mirrors the SDK's
// own FileEditorObservation._has_meaningful_diff so `view` calls, errors,
// and no-op edits don't render an empty/misleading diff.
function extractFileEditorDiff(
	obs: Record<string, unknown> | undefined,
): ToolDiffBlock | null {
	if (!obs || obs.kind !== "FileEditorObservation") return null;
	if (obs.is_error === true) return null;
	const path = typeof obs.path === "string" ? obs.path : null;
	if (!path) return null;

	const oldContent =
		typeof obs.old_content === "string" ? obs.old_content : null;
	const newContent =
		typeof obs.new_content === "string" ? obs.new_content : null;

	if (obs.command === "create") {
		if (!newContent || obs.prev_exist === true) return null;
		return { path, oldText: null, newText: newContent };
	}

	if (
		obs.command === "str_replace" ||
		obs.command === "insert" ||
		obs.command === "undo_edit"
	) {
		if (oldContent === null || newContent === null) return null;
		if (oldContent === newContent) return null;
		return { path, oldText: oldContent, newText: newContent };
	}

	return null;
}

// ACP tool_call/tool_call_update carry the tool's input as `rawInput` (any
// JSON value, often absent on the initial tool_call and filled in by a later
// update). Rendered as pretty JSON, or verbatim when already a string, so the
// tool card can show exactly what was run.
function formatRawInput(rawInput: unknown): string | null {
	if (rawInput === undefined || rawInput === null) return null;
	if (typeof rawInput === "string")
		return rawInput.length > 0 ? rawInput : null;
	if (typeof rawInput === "object" && Object.keys(rawInput).length === 0)
		return null;
	return JSON.stringify(rawInput, null, 2);
}

function permissionOptions(raw: unknown): ChatPermissionOption[] {
	if (!Array.isArray(raw)) return [];
	return raw.flatMap((o) => {
		const { optionId, name, kind } = (o ?? {}) as Record<string, unknown>;
		if (typeof optionId !== "string" || !optionId) return [];
		return {
			optionId,
			name: typeof name === "string" && name ? name : optionId,
			...(typeof kind === "string" ? { kind } : {}),
		};
	});
}

// What a permission request would do, from an ACP tool call's input and
// content. A field the diff shows already is not repeated; all others are kept.
function permissionDetails(
	call: Record<string, unknown>,
): Pick<
	ChatPermissionPart,
	"command" | "input" | "text" | "paths" | "artifact"
> {
	const diffs = extractDiffBlocks(call.content);
	const inDiff = new Set(
		diffs?.flatMap((d) => [d.path, d.oldText, d.newText]) ?? [],
	);
	let command: string | undefined;
	let input = call.rawInput;
	if (typeof input === "object" && input !== null && !Array.isArray(input)) {
		const fields = { ...(input as Record<string, unknown>) };
		if (typeof fields.command === "string" && fields.command.trim()) {
			command = fields.command;
			delete fields.command;
		}
		for (const [key, value] of Object.entries(fields)) {
			if (typeof value === "string" && inDiff.has(value)) delete fields[key];
		}
		input = fields;
	}
	const locations = Array.isArray(call.locations) ? call.locations : [];
	return {
		...(command ? { command } : {}),
		input: formatRawInput(input) ?? "",
		text: extractToolCallUpdateText(call.content) ?? "",
		paths: locations.flatMap((l) =>
			typeof l?.path === "string" && !inDiff.has(l.path) ? [l.path] : [],
		),
		...(diffs ? { artifact: { diffs } } : {}),
	};
}

// A permission_request's toolCall is an ACP ToolCallUpdate: only its id is
// certain. An agent that announced the call before asking may leave the rest
// out, and only then is it taken from `announced`, the payload of that
// tool_call: details of the two are never mixed.
function permissionPart(
	payload: Record<string, unknown>,
	announced: Record<string, unknown> | undefined,
): ChatPermissionPart | null {
	if (typeof payload.requestId !== "string") return null;
	const call = (payload.toolCall ?? {}) as Record<string, unknown>;
	const hasDetails = [call.rawInput, call.content, call.locations].some(
		(v) => v !== undefined && v !== null,
	);
	const shown = hasDetails ? call : { ...announced, ...call };
	return {
		type: "permission",
		requestId: payload.requestId,
		title: typeof shown.title === "string" ? shown.title : "",
		...permissionDetails(shown),
		options: permissionOptions(payload.options),
	};
}

type MutableToolCallPart = {
	type: "tool-call";
	toolCallId: string;
	toolName: string;
	argsText: string;
	result?: unknown;
	isError?: boolean;
	// UI-only: lets ToolFallback render a real diff instead of the raw args
	// JSON for ACP edit/write tool calls.
	artifact?: { diffs: ToolDiffBlock[] };
};

type MutablePart =
	| { type: "text"; text: string }
	| { type: "reasoning"; text: string }
	| MutableToolCallPart
	| ChatPermissionPart;

interface InProgressMessage {
	id: string;
	createdAt: Date;
	parts: MutablePart[];
	// Keyed by tool_call_id so a later ObservationEvent/tool_call_update can
	// attach its result to the matching tool-call part within the same
	// turn. A plain array, not a single part, per id: the ActionEvent/
	// ObservationEvent and ACPToolCallEvent vocabularies below only ever
	// keep exactly one entry per id (by their own protocol's guarantee —
	// ids aren't reused for genuinely different calls there), but the
	// tool_call/tool_call_update vocabulary's own agents CAN reuse a raw id
	// across unrelated, potentially still-overlapping calls — see
	// nextToolCallId's doc comment — so its handler below treats this as a
	// FIFO queue instead of a single slot, or a second still-open call
	// under a reused id would silently steal/overwrite the first one's
	// update.
	openToolCalls: Map<string, MutableToolCallPart[]>;
	// How many tool-call parts have already been started under each raw
	// tool_call_id in this message — see nextToolCallId's own doc comment.
	toolCallStarts: Map<string, number>;
	// The newest unfinished tool call under each raw tool_call_id, as its events
	// describe it: what a permission request that names only the id is about.
	announcedCalls: Map<string, Record<string, unknown>>;
}

function startAssistantMessage(id: string, createdAt: Date): InProgressMessage {
	return {
		id,
		createdAt,
		parts: [],
		openToolCalls: new Map(),
		toolCallStarts: new Map(),
		announcedCalls: new Map(),
	};
}

/**
 * Returns the toolCallId to store on a NEW tool-call part starting under
 * rawId — rawId itself the first time, a disambiguated `${rawId}#${n}` on
 * every reuse after that. Some ACP agents (Goose, observed in the wild) hand
 * out short, only-locally-unique ids like "call_1" per LLM completion step
 * rather than per tool call, and reuse them across otherwise-unrelated tool
 * calls within what we render as a single assistant message (one message
 * spans a whole turn — every step between a user message and the model's
 * final reply — not just one completion step). assistant-ui's `useResources`
 * requires every part's key to be unique within one message's content array
 * and throws ("Duplicate key ... in useResources") the moment it isn't, so a
 * raw id already used earlier in this same message must never be reused
 * verbatim. openToolCalls (which tool_call_update/observation events look
 * calls up by) is deliberately keyed by the untouched rawId, not this
 * disambiguated one — the most recently opened call for a given rawId is
 * always the correct match for its next update, exactly the FIFO order
 * these agents emit start/update pairs in.
 */
function nextToolCallId(current: InProgressMessage, rawId: string): string {
	const startsBefore = current.toolCallStarts.get(rawId) ?? 0;
	current.toolCallStarts.set(rawId, startsBefore + 1);
	return startsBefore === 0 ? rawId : `${rawId}#${startsBefore}`;
}

function toThreadMessage(
	msg: InProgressMessage,
	isTrailingAndRunning: boolean,
): ChatMessage {
	return {
		id: msg.id,
		role: "assistant",
		createdAt: msg.createdAt,
		status: isTrailingAndRunning ? "running" : "complete",
		content: msg.parts,
	};
}

/** How far a message part has grown: streamed chunks are appended to the last
 *  text or reasoning part instead of adding a part, a tool call fills in its
 *  arguments and result in place, and a permission request its outcome. */
function partSize(part: unknown): number {
	if (!part || typeof part !== "object") return 0;
	const p = part as {
		text?: unknown;
		argsText?: unknown;
		result?: unknown;
		outcome?: unknown;
	};
	let size = 0;
	if (typeof p.text === "string") size += p.text.length;
	if (typeof p.argsText === "string") size += p.argsText.length;
	if (p.result !== undefined) size += 1;
	if (p.outcome !== undefined) size += 1;
	return size;
}

/**
 * A key that changes whenever the newest message changes: a message added, its
 * status flipping, or its reply growing. The part count alone is not enough,
 * since a streaming reply grows inside its last part. The conversation view
 * re-pins to the tail on every change while the reader is at the bottom.
 */
export function threadTailKey(messages: readonly ChatMessage[]): string {
	const last = messages.at(-1);
	if (!last) return "";
	return [
		messages.length,
		last.id,
		last.content.length,
		partSize(last.content.at(-1)),
		last.status ?? "",
	].join(":");
}

/**
 * Whether the *current* turn's environment is ready — services/agent-runner
 * persists an `environment_ready` marker right before every session/prompt
 * call (see executor.Run's `onReady`), once the sandbox/ACP session is
 * actually ready to run a turn. Callers use this to switch the Thread's
 * empty-message indicator from "setting up your environment" to "thinking":
 * before this event, any wait is container/handshake setup; after it, any
 * further wait is the LLM itself.
 *
 * Compares the latest `environment_ready` against the latest `user_message`
 * rather than just checking presence anywhere in the window: a chat
 * conversation whose sandbox got idle-reaped and needs a fresh cold start
 * still has an *older* turn's `environment_ready` sitting in the loaded
 * window, which a bare "has one ever appeared" check would misread as
 * ready. Every trigger with real message text gets its own `user_message`
 * (see handler.Handle's persistAndPublish call), so its index marks where
 * the current turn began.
 */
export function hasEnvironmentReadyEvent(
	events: AgentConversationEvent[],
): boolean {
	const lastReadyIndex =
		events.findLast((e) => e.event_type === "environment_ready")?.event_index ??
		-1;
	const lastUserMessageIndex =
		events.findLast((e) => e.event_type === "user_message")?.event_index ?? -1;
	return lastReadyIndex > lastUserMessageIndex;
}

/**
 * Whether the Thread's empty-message indicator should read "thinking"
 * instead of "setting up your environment" — the single computation all
 * three chat surfaces (conversation-view, ai-chat-float,
 * ai-chat-float-global) need, so it lives here once instead of being
 * re-derived at each call site. ACP (local bridge) conversations have no
 * sandbox to provision at all (see conversation-view.tsx's isACP doc
 * comment), so they're always ready; everything else defers to
 * hasEnvironmentReadyEvent's turn-boundary check.
 */
export function isEnvironmentReady(
	isACP: boolean,
	events: AgentConversationEvent[],
): boolean {
	return isACP || hasEnvironmentReadyEvent(events);
}

/**
 * Whether the composer should accept a new message right now — the single
 * computation all three chat surfaces (conversation-view, ai-chat-float,
 * ai-chat-float-global) need, so it lives here once instead of being
 * re-derived (each slightly differently, and easy to drift out of sync) at
 * each call site.
 *
 * ACP conversations and conversations attached to a static environment are
 * always replyable, full stop — regardless of status or trigger type. An
 * ACP conversation's local bridge daemon keeps it alive by conversation_id
 * independent of Paca's own status bookkeeping (see
 * SendConversationMessage's ACP branch in services/api), and an
 * environment-attached conversation's reply carries the environment/folder
 * over onto a fresh conversation instead of dead-ending, since the
 * environment outlives any one conversation (see SendChatMessage's and
 * resumeConversationMessage's terminal branches in services/api) — both
 * reached the same way whether or not this conversation has a
 * chat_session_id, via onNew's own fallback to sendConversationMessage
 * where there's no chat session to reply through.
 *
 * Everything else is a plain LLM chat_message conversation with no
 * environment attached: only replyable through a live chat session that
 * hasn't yet reached a terminal status.
 */
export function canReplyToConversation(
	conversation: AgentConversation | null | undefined,
	isACP: boolean,
): boolean {
	if (!conversation) return false;
	if (isACP || !!conversation.environment_id) return true;
	if (conversation.trigger_type !== "chat_message") return false;
	const isTerminal =
		conversation.status === "finished" ||
		conversation.status === "failed" ||
		conversation.status === "stopped";
	return !!conversation.chat_session_id && !isTerminal;
}

/**
 * Converts raw conversation events into assistant-ui's ChatMessage[],
 * grouping each agent turn's thought/tool-calls/reply into one assistant
 * message's content parts (rather than one bubble per raw event) — the
 * `reasoning`/`tool-call` part types are auto-grouped into collapsible
 * sections by the Thread component's `MessagePrimitive.GroupedParts`.
 *
 * `isThreadRunning` marks the trailing in-progress assistant message (if
 * any) as still running so the Thread shows its "working" indicator.
 */
export function eventsToThreadMessages(
	events: AgentConversationEvent[],
	isThreadRunning: boolean,
): ChatMessage[] {
	const messages: ChatMessage[] = [];
	let current: InProgressMessage | null = null;
	const permissions = new Map<string, ChatPermissionPart>();

	const flushCurrent = () => {
		if (current && current.parts.length > 0) {
			messages.push(toThreadMessage(current, false));
		}
		current = null;
	};

	for (const ev of events) {
		const p = ev.payload;
		const t = ev.event_type;

		// Non-user-visible bookkeeping events — already filtered server-side,
		// skipped here too as a defensive guard against legacy/unfiltered data.
		// environment_ready never renders as a bubble either — it's a marker
		// consumed separately via hasEnvironmentReadyEvent below, not part of
		// the transcript.
		if (
			t === "ConversationStateUpdateEvent" ||
			t === "SystemPromptEvent" ||
			t === "StreamingDeltaEvent" ||
			t === "environment_ready"
		) {
			continue;
		}

		// user_message / agent_message_chunk / agent_thought_chunk / tool_call
		// / tool_call_update / turn_end are the shared ACP event vocabulary
		// services/agent-runner's internal/handler established for `llm`-type
		// (Goose-in-sandbox) agents and apps/cli's Go daemon reuses
		// as-is for `acp`-type (local bridge) agents — both ultimately relay
		// the same raw ACP session/update notifications, so there was never a
		// reason for the local-bridge path to invent a second, OpenHands-
		// shaped vocabulary of its own. Handled separately from the
		// OpenHands-style types below rather than folded in, since a
		// conversation from before both of those migrations can still have
		// OpenHands-typed rows in its history that must keep rendering
		// correctly.
		//
		// user_message records what the user actually sent, written once at
		// the start of a turn (internal/handler/handler.go) — ACP itself has
		// no equivalent event (session/prompt never echoes back what it was
		// asked), so without this a chat conversation's own messages
		// wouldn't render at all, only the agent's replies.
		if (t === "user_message") {
			const text = extractAcpBlockText(p.content) ?? "";
			// context_items (snake_case, as persisted by
			// services/agent-runner's handler.go) round-trips back into the
			// camelCase ContextItem[] shape here so thread.tsx's UserMessage
			// can render a read-only badge row via metadata.custom.contextItems.
			const contextItems = parseContextItems(p.context_items);
			// A turn with attached context but no typed text still shows its
			// badges (the bubble hides itself when empty); only a turn with
			// neither is dropped.
			if (!text && contextItems.length === 0) continue;
			flushCurrent();
			// The conversation went on, so whatever asked before is gone (its
			// computer restarted, say). The API refuses an answer then, too.
			for (const asked of permissions.values())
				asked.outcome ??= { type: "cancelled" };
			messages.push({
				id: ev.id,
				role: "user",
				createdAt: new Date(ev.created_at),
				// No part at all for a context-only turn: an empty text part still
				// renders a <p>, which would defeat the bubble's empty:hidden.
				content: text ? [{ type: "text", text }] : [],
				...(contextItems.length > 0
					? { metadata: { custom: { contextItems } } }
					: {}),
			});
			continue;
		}

		if (t === "agent_message_chunk") {
			const text = extractAcpBlockText(p.content);
			if (!text) continue;
			if (!current)
				current = startAssistantMessage(ev.id, new Date(ev.created_at));
			// Chunks stream one turn's reply piece by piece — append to the
			// already-open text part instead of pushing a new one each time,
			// or the reply renders as many separate fragments/paragraphs
			// instead of one continuous message.
			const lastPart = current.parts.at(-1);
			if (lastPart && lastPart.type === "text") {
				lastPart.text += text;
			} else {
				current.parts.push({ type: "text", text });
			}
			continue;
		}

		if (t === "agent_thought_chunk") {
			const text = extractAcpBlockText(p.content);
			if (!text) continue;
			if (!current)
				current = startAssistantMessage(ev.id, new Date(ev.created_at));
			// Same streaming-append shape as agent_message_chunk above, but
			// into a "reasoning" part instead of a "text" one — the model's
			// thinking, kept visually distinct (and collapsible) from its
			// actual reply.
			const lastPart = current.parts.at(-1);
			if (lastPart && lastPart.type === "reasoning") {
				lastPart.text += text;
			} else {
				current.parts.push({ type: "reasoning", text });
			}
			continue;
		}

		if (t === "tool_call") {
			if (!current)
				current = startAssistantMessage(ev.id, new Date(ev.created_at));
			const toolCallId =
				typeof p.toolCallId === "string" ? p.toolCallId : ev.id;
			const toolName = typeof p.title === "string" ? p.title : "tool";
			const part: MutableToolCallPart = {
				type: "tool-call",
				toolCallId: nextToolCallId(current, toolCallId),
				toolName,
				argsText: formatRawInput(p.rawInput) ?? "",
			};
			current.parts.push(part);
			const queue = current.openToolCalls.get(toolCallId);
			if (queue) queue.push(part);
			else current.openToolCalls.set(toolCallId, [part]);
			current.announcedCalls.set(toolCallId, p);
			continue;
		}

		if (t === "tool_call_update") {
			const toolCallId =
				typeof p.toolCallId === "string" ? p.toolCallId : undefined;
			const status = typeof p.status === "string" ? p.status : null;
			if (toolCallId && current) {
				const announced = current.announcedCalls.get(toolCallId);
				if (status === "completed" || status === "failed")
					current.announcedCalls.delete(toolCallId);
				else if (announced)
					current.announcedCalls.set(toolCallId, { ...announced, ...p });
			}
			const resultText = extractToolCallUpdateText(p.content);
			// agent-runner appends {type:"diff",...} content blocks for
			// completed edit-type tool calls itself — see
			// services/agent-runner/internal/executor/diff.go — since Goose's
			// ACP-over-HTTP mode has no fs-delegation callback to report them
			// through natively the way Claude Code/Codex ACP sessions do.
			const diffs = extractDiffBlocks(p.content);
			const openQueue =
				toolCallId && current
					? current.openToolCalls.get(toolCallId)
					: undefined;
			// FIFO: the oldest still-open call under this raw id is always the
			// correct match for the next update to arrive for it — the same
			// order these agents emit their own start/update pairs in (see
			// nextToolCallId's doc comment). Dequeued as soon as it looks
			// terminal (a result or a failure arrived) so a later update
			// reusing the same raw id — a different, still-open call under
			// this agent's own id-reuse behavior — targets its own entry
			// instead of repeatedly hitting this already-finished one. A
			// non-terminal update (e.g. a diff with no result/failure yet)
			// leaves it in place, so a call that gets more than one update
			// before finishing still accumulates them all onto the same part.
			const openPart = openQueue?.[0];
			const argsText = formatRawInput(p.rawInput);
			if (openPart) {
				if (argsText) openPart.argsText = argsText;
				if (resultText) openPart.result = resultText;
				if (status === "failed") openPart.isError = true;
				if (diffs) openPart.artifact = { diffs };
				if (openQueue && (status === "failed" || resultText)) {
					openQueue.shift();
				}
			} else if (resultText) {
				// No matching open tool-call in this turn (history gap) —
				// append a standalone, already-complete tool-call part.
				if (!current)
					current = startAssistantMessage(ev.id, new Date(ev.created_at));
				const rawId = toolCallId ?? ev.id;
				current.parts.push({
					type: "tool-call",
					toolCallId: nextToolCallId(current, rawId),
					toolName: "tool",
					argsText: argsText ?? "",
					result: resultText,
					...(status === "failed" ? { isError: true } : {}),
					...(diffs ? { artifact: { diffs } } : {}),
				});
			}
			continue;
		}

		// An acp agent with auto-approve off asks before it acts, and its turn
		// waits until permission_resolved says how the request ended.
		if (t === "permission_request") {
			if (!current)
				current = startAssistantMessage(ev.id, new Date(ev.created_at));
			const callId = (p.toolCall as { toolCallId?: unknown } | undefined)
				?.toolCallId;
			const part = permissionPart(
				p,
				typeof callId === "string"
					? current.announcedCalls.get(callId)
					: undefined,
			);
			if (part && !permissions.has(part.requestId)) {
				permissions.set(part.requestId, part);
				current.parts.push(part);
			}
			continue;
		}

		if (t === "permission_resolved") {
			// Without its request (older than the loaded window) there is nothing
			// to show it on.
			const part =
				typeof p.requestId === "string"
					? permissions.get(p.requestId)
					: undefined;
			if (part) {
				part.outcome =
					p.outcome === "selected" && typeof p.optionId === "string"
						? {
								type: "selected",
								optionId: p.optionId,
								...(typeof p.answeredBy === "string"
									? { answeredBy: p.answeredBy }
									: {}),
							}
						: { type: "cancelled" };
			}
			continue;
		}

		// turn_end carries only a machine-readable stop reason, never
		// user-visible content.
		if (t === "turn_end") continue;

		// turn_usage carries only token/cost accounting (see
		// services/agent-runner/internal/handler/handler.go) — surfaced via
		// AgentConversation.total_tokens/cost_usd (the usage pill on each
		// conversation list item, see conversations-layout.tsx), never as a
		// transcript bubble. Currently falls through harmlessly to the
		// fallback case below anyway (its payload has no content/thought/
		// message key), but skipped explicitly rather than relying on that.
		if (t === "turn_usage") continue;

		if (t === "MessageEvent") {
			const llmMsg = p.llm_message as { content?: unknown } | undefined;
			const text =
				extractContentText(llmMsg?.content) ?? extractContentText(p.content);
			if (!text) continue;

			if (ev.event_source === "user") {
				flushCurrent();
				messages.push({
					id: ev.id,
					role: "user",
					createdAt: new Date(ev.created_at),
					content: [{ type: "text", text }],
				});
				continue;
			}

			// Agent's natural-language reply — part of the current turn.
			if (!current)
				current = startAssistantMessage(ev.id, new Date(ev.created_at));
			current.parts.push({ type: "text", text });
			continue;
		}

		if (t === "ActionEvent") {
			if (!current)
				current = startAssistantMessage(ev.id, new Date(ev.created_at));

			const thoughtText = extractContentText(p.thought);
			if (thoughtText)
				current.parts.push({ type: "reasoning", text: thoughtText });

			const toolCall = p.tool_call as
				| { name?: string; arguments?: unknown }
				| undefined;
			const toolCallId =
				typeof p.tool_call_id === "string" ? p.tool_call_id : ev.id;
			const toolName =
				(typeof p.tool_name === "string" ? p.tool_name : undefined) ??
				toolCall?.name ??
				"tool";

			// Every turn (both regular Agent and ACPAgent conversations) ends
			// with a synthetic "finish" tool call whose action carries the
			// agent's actual natural-language reply in `message` — render it
			// as reply text, not a tool-call card, or it shows up as an
			// opaque "finish" bubble instead of the agent's answer. The
			// matching ObservationEvent is skipped below since this already
			// surfaces the same text.
			if (toolName === "finish") {
				const action = p.action as { message?: unknown } | undefined;
				const finishText =
					typeof action?.message === "string" ? action.message : null;
				if (finishText) current.parts.push({ type: "text", text: finishText });
				continue;
			}

			const argsText =
				(typeof toolCall?.arguments === "string" ? toolCall.arguments : null) ??
				JSON.stringify(toolCall?.arguments ?? toolCall ?? {}, null, 2);

			const part: MutableToolCallPart = {
				type: "tool-call",
				toolCallId: nextToolCallId(current, toolCallId),
				toolName,
				argsText,
			};
			current.parts.push(part);
			current.openToolCalls.set(toolCallId, [part]);
			continue;
		}

		// ObservationEvent (tool succeeded), AgentErrorEvent (tool/scaffold
		// error), and UserRejectObservation (user/hook rejected the call) are
		// all responses to a tool call — each carries tool_call_id and must
		// resolve the matching open tool-call part, or it's left "running"
		// forever with no indication anything happened.
		if (
			t === "ObservationEvent" ||
			t === "AgentErrorEvent" ||
			t === "UserRejectObservation"
		) {
			// The matching ActionEvent already rendered the "finish" tool
			// call's message as reply text — its observation just repeats
			// the same text, so skip it rather than emitting a duplicate
			// tool-call card.
			if (p.tool_name === "finish") continue;

			const isError = t !== "ObservationEvent";
			const obs = p.observation as Record<string, unknown> | undefined;
			const resultText =
				(obs &&
					(extractContentText(obs.content) ??
						(typeof obs.message === "string" ? obs.message : null))) ??
				extractContentText(p.content) ??
				(typeof p.error === "string" ? p.error : null) ??
				(typeof p.rejection_reason === "string" ? p.rejection_reason : null) ??
				(typeof p.message === "string" ? p.message : null) ??
				(typeof p.output === "string" ? p.output : null) ??
				"";

			const toolCallId =
				typeof p.tool_call_id === "string" ? p.tool_call_id : undefined;
			const openPart =
				toolCallId && current
					? current.openToolCalls.get(toolCallId)?.[0]
					: undefined;

			const fileEditorDiff =
				p.tool_name === "file_editor" ? extractFileEditorDiff(obs) : null;

			if (openPart) {
				openPart.result = resultText;
				if (isError) openPart.isError = true;
				if (fileEditorDiff) openPart.artifact = { diffs: [fileEditorDiff] };
			} else {
				// No matching open tool-call in this turn (history gap) — append
				// a standalone, already-complete tool-call part.
				if (!current)
					current = startAssistantMessage(ev.id, new Date(ev.created_at));
				const toolName = typeof p.tool_name === "string" ? p.tool_name : "tool";
				const rawId = toolCallId ?? ev.id;
				current.parts.push({
					type: "tool-call",
					toolCallId: nextToolCallId(current, rawId),
					toolName,
					argsText: "",
					result: resultText,
					...(isError ? { isError: true } : {}),
					...(fileEditorDiff ? { artifact: { diffs: [fileEditorDiff] } } : {}),
				});
			}
			continue;
		}

		// ACPToolCallEvent — emitted by ACP-type agents in place of the
		// ActionEvent/ObservationEvent pair for every tool call the local
		// ACP CLI (Claude Code/Codex/Gemini CLI) makes. Unlike that pair,
		// ACP streams multiple updates (start, progress, terminal) for the
		// *same* tool_call_id as one call progresses, so the part is
		// created once and mutated in place on each subsequent update
		// rather than matched against a separately-typed observation event.
		if (t === "ACPToolCallEvent") {
			if (!current)
				current = startAssistantMessage(ev.id, new Date(ev.created_at));

			const toolCallId =
				typeof p.tool_call_id === "string" ? p.tool_call_id : ev.id;
			const toolName =
				(typeof p.title === "string" ? p.title : null) ??
				(typeof p.tool_kind === "string" ? p.tool_kind : null) ??
				"tool";
			const rawInput = p.raw_input;
			const argsText =
				typeof rawInput === "string"
					? rawInput
					: rawInput !== undefined && rawInput !== null
						? JSON.stringify(rawInput, null, 2)
						: "";

			// Diff content can arrive on the initial notification (edit tools
			// typically propose the full diff upfront) or only once the call
			// completes, depending on provider — check on every update but
			// never clear a diff already captured from an earlier update.
			const diffs = extractDiffBlocks(p.content);

			let part = current.openToolCalls.get(toolCallId)?.[0];
			if (!part) {
				part = {
					type: "tool-call",
					toolCallId: nextToolCallId(current, toolCallId),
					toolName,
					argsText,
				};
				if (diffs) part.artifact = { diffs };
				current.parts.push(part);
				current.openToolCalls.set(toolCallId, [part]);
			} else {
				part.toolName = toolName;
				if (argsText) part.argsText = argsText;
				if (diffs) part.artifact = { diffs };
			}

			const status = typeof p.status === "string" ? p.status : null;
			if (status === "completed" || status === "failed") {
				const rawOutput = p.raw_output;
				const resultText =
					extractContentText(p.content) ??
					(typeof rawOutput === "string"
						? rawOutput
						: rawOutput !== undefined && rawOutput !== null
							? JSON.stringify(rawOutput)
							: null) ??
					"";
				part.result = resultText;
				if (p.is_error === true) part.isError = true;
			}
			continue;
		}

		// Fallback for other/legacy event types: surface as plain text so
		// nothing silently disappears from the transcript.
		const fallbackText =
			extractContentText(p.content) ??
			extractContentText(p.thought) ??
			(typeof p.message === "string" ? p.message : null);
		if (fallbackText) {
			if (ev.event_source === "user") {
				flushCurrent();
				messages.push({
					id: ev.id,
					role: "user",
					createdAt: new Date(ev.created_at),
					content: [{ type: "text", text: fallbackText }],
				});
			} else {
				if (!current)
					current = startAssistantMessage(ev.id, new Date(ev.created_at));
				current.parts.push({ type: "text", text: fallbackText });
			}
		}
	}

	if (current && current.parts.length > 0) {
		messages.push(toThreadMessage(current, isThreadRunning));
	}

	return messages;
}
