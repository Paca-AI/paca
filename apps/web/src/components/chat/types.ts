/**
 * Message model rendered by the chat Thread. Deliberately small: the agent
 * conversation is event-sourced and converted to these by
 * `projects/agents/conversation-to-thread-messages.ts`.
 */

/** Diff blocks attached to a tool call (ACP edit/write calls). */
export type ToolCallArtifact = { diffs: unknown[] };

export type ChatTextPart = { type: "text"; text: string };
export type ChatReasoningPart = { type: "reasoning"; text: string };
export type ChatToolCallPart = {
	type: "tool-call";
	toolCallId: string;
	toolName: string;
	argsText: string;
	result?: unknown;
	isError?: boolean;
	artifact?: ToolCallArtifact;
};

/** An action the agent may only take once a person allows it. */
export type ChatPermissionPart = {
	type: "permission";
	requestId: string;
	// The fields up to `artifact` hold everything the request says, "" or empty
	// where it says nothing: a person decides on what they show, so nothing may
	// be left out without a word.
	/** What the agent wants to do, in its own words. */
	title: string;
	/** ACP's category of the action: edit, delete, execute, ... */
	kind: string;
	/** Text the agent added, such as its reason. */
	text: string;
	/** The shell command it would run. */
	command: string;
	/** The other fields of the tool's input, as JSON. */
	input: string;
	/** Content that has no place of its own, as JSON. */
	rest: string;
	/** Files the action touches. */
	paths: readonly string[];
	artifact?: ToolCallArtifact;
	/** The answers the agent offers. */
	options: readonly ChatPermissionOption[];
	/** Unset while the request waits for an answer. */
	outcome?:
		| { type: "selected"; optionId: string; answeredBy?: string }
		| { type: "cancelled" };
};

export type ChatPermissionOption = {
	optionId: string;
	name: string;
	/** ACP's hint: allow_once, allow_always, reject_once or reject_always. */
	kind?: string;
};

export type ChatPart =
	| ChatTextPart
	| ChatReasoningPart
	| ChatToolCallPart
	| ChatPermissionPart;

export type ChatMessage = {
	id: string;
	role: "user" | "assistant";
	createdAt?: Date;
	/** Only meaningful on assistant messages: still being produced. */
	status?: "running" | "complete";
	content: readonly ChatPart[];
	/** Free-form app data (attached context items on user messages). */
	metadata?: { custom?: Record<string, unknown> };
};

/** Lifecycle of a tool call as the cards render it. */
export type ToolCallStatus =
	| { type: "running" }
	| { type: "complete" }
	| { type: "incomplete"; reason: "cancelled" | "error"; error?: unknown };

/**
 * A tool call is running while its message is and no result has arrived. A
 * result-less call in a finished message was cut short (run stopped/failed).
 */
export function toolCallStatus(
	part: ChatToolCallPart,
	messageRunning: boolean,
): ToolCallStatus {
	if (part.result === undefined) {
		return messageRunning
			? { type: "running" }
			: { type: "incomplete", reason: "cancelled" };
	}
	return { type: "complete" };
}
