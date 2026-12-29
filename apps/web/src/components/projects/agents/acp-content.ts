// Reads the content and input of ACP tool calls and messages.

// Extracts text from a single ACP ContentBlock object ({type, text} — not
// an array, unlike extractContentText's inputs). agent-runner (services/
// agent-runner/internal/acp/types.go) writes this shape directly as
// agent_message_chunk's `content` field and, wrapped one level deeper, as
// each entry of tool_call_update's `content` array.
export function extractAcpBlockText(block: unknown): string | null {
	if (typeof block !== "object" || block === null) return null;
	const text = (block as Record<string, unknown>).text;
	return typeof text === "string" && text.length > 0 ? text : null;
}

// tool_call_update's `content` is an array of {type, content: ContentBlock}
// wrapper objects (ToolCallUpdate.Content in the Go source) — mirrors that
// struct's own Text() helper.
export function extractToolCallUpdateText(content: unknown): string | null {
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
export function extractDiffBlocks(content: unknown): ToolDiffBlock[] | null {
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

// ACP tool_call/tool_call_update carry the tool's input as `rawInput` (any
// JSON value, often absent on the initial tool_call and filled in by a later
// update). Rendered as pretty JSON, or verbatim when already a string, so the
// tool card can show exactly what was run.
export function formatRawInput(rawInput: unknown): string | null {
	if (rawInput === undefined || rawInput === null) return null;
	if (typeof rawInput === "string")
		return rawInput.length > 0 ? rawInput : null;
	if (typeof rawInput === "object" && Object.keys(rawInput).length === 0)
		return null;
	return JSON.stringify(rawInput, null, 2);
}
