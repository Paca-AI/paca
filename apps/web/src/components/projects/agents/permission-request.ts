import { isDiffTooLarge } from "@/components/chat/tool-fallback";
import type {
	ChatPermissionOption,
	ChatPermissionPart,
} from "@/components/chat/types";
import {
	extractDiffBlocks,
	extractToolCallUpdateText,
	formatRawInput,
	type ToolDiffBlock,
} from "./acp-content";

type Fields = Record<string, unknown>;

const isFields = (v: unknown): v is Fields =>
	typeof v === "object" && v !== null && !Array.isArray(v);
const asString = (v: unknown) => (typeof v === "string" ? v : "");
const asList = (v: unknown): unknown[] => (Array.isArray(v) ? v : []);

export function withoutNulls(fields: Fields): Fields {
	return Object.fromEntries(
		Object.entries(fields).filter(([, v]) => v !== null && v !== undefined),
	);
}

/** Both lists, with what they share only once. */
function union(a: unknown, b: unknown): unknown[] {
	const byJson = new Map(
		[...asList(a), ...asList(b)].map((v) => [JSON.stringify(v), v]),
	);
	return [...byJson.values()];
}

// Input fields that repeat what a file change shows.
const DIFF_FIELDS: Record<string, keyof ToolDiffBlock> = {
	path: "path",
	file_path: "path",
	old_string: "oldText",
	new_string: "newText",
	content: "newText",
};

/** The input without what is shown elsewhere: the command, and the fields that
 *  repeat the one file change, if that is drawn. */
function otherInput(input: unknown, command: string, diffs: ToolDiffBlock[]) {
	if (!isFields(input)) return input;
	const diff = diffs[0];
	const drawn =
		diffs.length === 1 &&
		!isDiffTooLarge(diff) &&
		diff.oldText !== diff.newText;
	return Object.fromEntries(
		Object.entries(input).filter(
			([key, value]) =>
				!(key === "command" && command) &&
				!(drawn && key in DIFF_FIELDS && diff[DIFF_FIELDS[key]] === value),
		),
	);
}

/**
 * The tool call a request is about. ACP makes only its id certain: an agent
 * that announced the call before asking may leave the rest out. Without an
 * input of its own, the request is about the announced one, and whatever either
 * of them says is kept. With one, nothing is taken from elsewhere, because
 * some agents use an id again for another call.
 */
function askedCall(request: Fields, announced: Fields | undefined): Fields {
	if (!announced || formatRawInput(request.rawInput) !== null) return request;
	return {
		...announced,
		...request,
		rawInput: announced.rawInput,
		title: request.title || announced.title,
		content: union(announced.content, request.content),
		locations: union(announced.locations, request.locations),
	};
}

function permissionOptions(raw: unknown): ChatPermissionOption[] {
	return asList(raw).flatMap((o) => {
		const { optionId, name, kind } = (o ?? {}) as Fields;
		if (typeof optionId !== "string" || !optionId) return [];
		return {
			optionId,
			name: asString(name) || optionId,
			...(typeof kind === "string" ? { kind } : {}),
		};
	});
}

/** A permission_request event as the chat shows it, or null for one without an
 *  id. `announced` is the newest unfinished tool call with the same id. */
export function permissionPart(
	payload: Fields,
	announced: Fields | undefined,
): ChatPermissionPart | null {
	if (typeof payload.requestId !== "string") return null;
	const call = askedCall(
		withoutNulls(isFields(payload.toolCall) ? payload.toolCall : {}),
		announced,
	);
	const diffs: ToolDiffBlock[] = [];
	const texts: string[] = [];
	const rest: unknown[] = [];
	for (const block of asList(call.content)) {
		const diff = extractDiffBlocks([block]);
		const text = extractToolCallUpdateText([block]);
		if (diff) diffs.push(...diff);
		else if (text) texts.push(text);
		else rest.push(block);
	}
	const command = isFields(call.rawInput)
		? asString(call.rawInput.command)
		: "";
	return {
		type: "permission",
		requestId: payload.requestId,
		title: asString(call.title),
		kind: asString(call.kind),
		text: texts.join("\n\n"),
		command,
		input: formatRawInput(otherInput(call.rawInput, command, diffs)) ?? "",
		rest: rest.length > 0 ? JSON.stringify(rest, null, 2) : "",
		paths: [
			...new Set(
				asList(call.locations).flatMap((l) => {
					const path = isFields(l) ? asString(l.path) : "";
					if (!path || diffs.some((d) => d.path === path)) return [];
					const { line } = l as Fields;
					return typeof line === "number" ? `${path}:${line}` : path;
				}),
			),
		],
		...(diffs.length > 0 ? { artifact: { diffs } } : {}),
		options: permissionOptions(payload.options),
	};
}
