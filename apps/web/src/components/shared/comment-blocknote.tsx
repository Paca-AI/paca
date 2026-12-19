import "@blocknote/core/fonts/inter.css";
import "@blocknote/shadcn/style.css";

import type { PartialBlock } from "@blocknote/core";
import { SideMenuController, useCreateBlockNote } from "@blocknote/react";
import { BlockNoteView } from "@blocknote/shadcn";
import { forwardRef, useEffect, useImperativeHandle, useRef } from "react";
import { useThemeMode } from "@/hooks/use-theme-mode";
import { matchAnnotationLinkOnly } from "@/lib/annotation-link";
import {
	resolveMediaUrl,
	uploadTaskAttachment,
} from "@/lib/attachment-file-handlers";
import { createAnnotationPasteHandler } from "./blocknote-annotation-paste-handler";
import { CustomSideMenu } from "./blocknote-custom-side-menu";
import { customSchema } from "./blocknote-schema";
import { TaskReferenceExtension } from "./blocknote-task-reference-decorations";
import { TaskReferenceView } from "./blocknote-task-references";
import { MentionSuggestionMenus } from "./mention-suggestion-menus";

export interface CommentEditorHandle {
	getBlocks: () => unknown[];
	focus: () => void;
	clear: () => void;
}

interface CommentEditorProps {
	initialBlocks?: unknown[];
	onSubmit?: () => void;
	/** Called with the trimmed document after every edit (see getBlocks). */
	onChange?: (blocks: unknown[]) => void;
	projectId?: string | null;
	/** When set, files and images added to the comment are stored as
	 *  attachments of this task. */
	attachmentTaskId?: string | null;
}

export const CommentEditor = forwardRef<
	CommentEditorHandle,
	CommentEditorProps
>(function CommentEditor(
	{ initialBlocks, onSubmit, onChange, projectId, attachmentTaskId },
	ref,
) {
	const { resolvedMode } = useThemeMode();
	const initializedRef = useRef(false);

	const editor = useCreateBlockNote({
		schema: customSchema,
		pasteHandler: createAnnotationPasteHandler(),
		resolveFileUrl: resolveMediaUrl,
		...(projectId &&
			attachmentTaskId && {
				uploadFile: (file: File) =>
					uploadTaskAttachment(projectId, attachmentTaskId, file),
			}),
		initialContent:
			initialBlocks && initialBlocks.length > 0
				? (initialBlocks as PartialBlock[])
				: undefined,
		_tiptapOptions: {
			editorProps: {
				handleKeyDown: (_view, event) => {
					if (event.key === "Enter" && (event.ctrlKey || event.metaKey)) {
						event.preventDefault();
						onSubmit?.();
						return true;
					}
					return false;
				},
			},
		},
	});

	useImperativeHandle(ref, () => ({
		getBlocks: () => {
			const blocks = editor.document as unknown[];
			return trimTrailingContent(blocks);
		},
		focus: () => editor.focus(),
		clear: () => {
			editor.removeBlocks(editor.document);
		},
	}));

	useEffect(() => {
		if (initializedRef.current) return;
		initializedRef.current = true;
		if (initialBlocks && initialBlocks.length > 0) {
			editor.replaceBlocks(editor.document, initialBlocks as PartialBlock[]);
		}
	}, [initialBlocks, editor]);

	return (
		<BlockNoteView
			editor={editor}
			editable
			theme={resolvedMode}
			className="bn-shadcn"
			sideMenu={false}
			slashMenu={false}
			onChange={
				onChange
					? () => onChange(trimTrailingContent(editor.document as unknown[]))
					: undefined
			}
		>
			<SideMenuController sideMenu={CustomSideMenu} />
			<MentionSuggestionMenus editor={editor} projectId={projectId} />
		</BlockNoteView>
	);
});

interface CommentDisplayProps {
	blocks: unknown[];
}

export function CommentDisplay({ blocks }: CommentDisplayProps) {
	const { resolvedMode } = useThemeMode();

	const editor = useCreateBlockNote({
		schema: customSchema,
		extensions: [TaskReferenceExtension],
		resolveFileUrl: resolveMediaUrl,
		trailingBlock: false,
	});

	useEffect(() => {
		const display = trimTrailingContent(blocks ?? []);
		editor.replaceBlocks(editor.document, display as PartialBlock[]);
	}, [blocks, editor]);

	return (
		<TaskReferenceView editor={editor}>
			<BlockNoteView
				editor={editor}
				editable={false}
				theme={resolvedMode}
				className="bn-comment-display"
				sideMenu={false}
			/>
		</TaskReferenceView>
	);
}

export function textToBlocks(text: string): unknown[] {
	if (!text) return [];
	return [
		{
			type: "paragraph",
			props: {
				textColor: "default",
				backgroundColor: "default",
				textAlignment: "left",
			},
			content: [{ type: "text", text, styles: {} }],
			children: [],
		},
	];
}

export function blocksToText(blocks: unknown[]): string {
	if (!Array.isArray(blocks)) return "";
	const parts: string[] = [];
	for (const block of blocks) {
		const b = block as { content?: Array<{ text?: string }> };
		if (Array.isArray(b.content)) {
			for (const inline of b.content) {
				if (inline.text) parts.push(inline.text);
			}
		}
	}
	return parts.join(" ");
}

// getBlocks trims trailing empty blocks, so any block left (text, image,
// file, annotation card...) is content worth sending.
export function hasSendableContent(
	blocks: unknown[] | null | undefined,
): blocks is unknown[] {
	return Array.isArray(blocks) && blocks.length > 0;
}

export function isBlocksContent(content: unknown): content is unknown[] {
	return Array.isArray(content);
}

/**
 * Normalizes arbitrary stored content into a BlockNote block array so
 * editors/viewers never receive non-array data (which crashes BlockNote's
 * internal `.map()` calls over blocks). Legacy plain-text content — e.g.
 * data saved before content validation existed — is wrapped into a single
 * paragraph block so it stays visible instead of silently disappearing.
 */
export function normalizeBlockContent(content: unknown): unknown[] {
	if (Array.isArray(content)) {
		return convertAnnotationLinks(convertMermaidCodeBlocks(content));
	}
	if (typeof content === "string" && content.trim().length > 0) {
		return textToBlocks(content);
	}
	return [];
}

/**
 * Rewrites any `codeBlock` whose language is "mermaid" into the custom
 * `mermaid` block so it renders as a diagram instead of showing raw source.
 * This runs on the load path (via normalizeBlockContent), so a ```mermaid
 * fence — already stored in a doc, or typed/pasted and then saved+reopened —
 * renders as a diagram; a fence typed into an already-open editor stays a code
 * block until the content is reloaded (live in-editor conversion is out of
 * scope here). Pure and shallow (top-level blocks only; BlockNote code blocks
 * can't nest), so it's cheap to run on every load and trivially testable. The
 * custom block's `toExternalHTML` degrades back to a ```mermaid fence, so
 * nothing is trapped for a client that lacks the block type.
 */
export function convertMermaidCodeBlocks(blocks: unknown[]): unknown[] {
	let changed = false;
	const out = blocks.map((b) => {
		if (!b || typeof b !== "object") return b;
		const block = b as {
			type?: string;
			props?: { language?: string };
			content?: Array<{ type?: string; text?: string }>;
		};
		if (
			block.type !== "codeBlock" ||
			block.props?.language?.toLowerCase() !== "mermaid"
		) {
			return b;
		}
		const code = Array.isArray(block.content)
			? block.content
					.map((c) => (c?.type === "text" ? (c.text ?? "") : ""))
					.join("")
			: "";
		changed = true;
		return { type: "mermaid", props: { code }, content: [] };
	});
	return changed ? out : blocks;
}

/**
 * Rewrites any `paragraph` whose text is (or contains) a comment-detail-page
 * URL into the custom `annotationCard` block, so a task/doc description
 * generated with just that link (see services/api's
 * annotation_service.go/task_description.go — CreateTaskFromAnnotation
 * deliberately writes only the URL, not the comment body/page/console/
 * network context as text) renders the rich, live-fetching preview instead
 * of a bare link. Same load-path trick as convertMermaidCodeBlocks — this
 * runs via normalizeBlockContent, so an unconverted link already stored in a
 * doc (or one the paste handler somehow missed) still upgrades once the
 * content reloads. Pure and shallow (top-level blocks only), matching
 * convertMermaidCodeBlocks's own scope.
 *
 * Uses matchAnnotationLinkOnly, not matchAnnotationLink's plain substring
 * search: this replaces the *entire* paragraph block, so it must only fire
 * when the paragraph is nothing but the link itself (the actual shape
 * CreateTaskFromAnnotation's description generates) — matching on a link
 * merely present somewhere inside a longer sentence would silently drop
 * the rest of that sentence every time the content reloads.
 */
export function convertAnnotationLinks(blocks: unknown[]): unknown[] {
	let changed = false;
	const out = blocks.map((b) => {
		if (!b || typeof b !== "object") return b;
		const block = b as {
			type?: string;
			content?: Array<{ type?: string; text?: string }>;
		};
		if (block.type !== "paragraph" || !Array.isArray(block.content)) {
			return b;
		}
		const text = block.content
			.map((c) => (c?.type === "text" ? (c.text ?? "") : ""))
			.join("");
		const match = matchAnnotationLinkOnly(text);
		if (!match) return b;
		changed = true;
		return {
			type: "annotationCard",
			props: {
				id: match.annotationId,
				projectId: match.projectId,
				environmentId: match.environmentId,
				portForwardId: match.portForwardId,
			},
			content: [],
		};
	});
	return changed ? out : blocks;
}

/**
 * Normalizes the end of a block array before it is saved or displayed:
 * drops every trailing block that holds nothing but whitespace, and trims
 * trailing whitespace (including line breaks) from the last text run of the
 * last remaining block. The editor renders text with `white-space: pre-wrap`,
 * so a space or empty paragraph left at the end otherwise shows up as a
 * visible gap after the content.
 *
 * Only built-in text blocks are ever considered empty; blocks without text
 * content (images, files, mermaid, annotation cards, tables) are always kept.
 * Only a trailing *text* inline is trimmed, so a mention or link at the end
 * of a block, and the space between a mention and the text that follows it,
 * are left untouched. Nested children are trimmed the same way, so the fix
 * also reaches the last item of a nested list.
 */
export function trimTrailingContent(blocks: unknown[]): unknown[] {
	if (!Array.isArray(blocks)) return blocks;
	const out = blocks.slice();
	while (out.length > 0) {
		const last = trimBlockEnd(out[out.length - 1]);
		if (isEmptyTextBlock(last)) {
			out.pop();
			continue;
		}
		out[out.length - 1] = last;
		break;
	}
	return out;
}

function trimBlockEnd(block: unknown): unknown {
	if (!block || typeof block !== "object") return block;
	const b = block as { type?: string; content?: unknown; children?: unknown[] };
	let out = block;
	if (Array.isArray(b.children) && b.children.length > 0) {
		const children = trimTrailingContent(b.children);
		if (children.length > 0) return { ...b, children };
		// A block whose children all vanished owns the trailing edge again.
		out = { ...b, children };
	}
	if (!TEXT_BLOCK_TYPES.has(b.type ?? "") || !Array.isArray(b.content)) {
		return out;
	}
	const content = trimInlineEnd(b.content);
	return content === b.content ? out : { ...(out as object), content };
}

function trimInlineEnd(content: unknown[]): unknown[] {
	const out = content.slice();
	let changed = false;
	while (out.length > 0) {
		const inline = out[out.length - 1] as {
			type?: string;
			text?: string;
		} | null;
		if (inline?.type !== "text" || typeof inline.text !== "string") break;
		const text = inline.text.trimEnd();
		if (text === "") {
			out.pop();
			changed = true;
			continue;
		}
		if (text !== inline.text) {
			out[out.length - 1] = { ...inline, text };
			changed = true;
		}
		break;
	}
	return changed ? out : content;
}

/**
 * Block types whose inline content is plain text. Only these can ever be
 * dropped as empty: custom blocks such as `mermaid` or `annotationCard` are
 * normalized with `content: []` on load and must survive whatever they hold.
 */
const TEXT_BLOCK_TYPES = new Set([
	"paragraph",
	"heading",
	"quote",
	"bulletListItem",
	"numberedListItem",
	"checkListItem",
	"toggleListItem",
	"codeBlock",
]);

function isEmptyTextBlock(block: unknown): boolean {
	if (!block || typeof block !== "object") return false;
	const b = block as { type?: string; content?: unknown; children?: unknown[] };
	if (Array.isArray(b.children) && b.children.length > 0) return false;
	if (!TEXT_BLOCK_TYPES.has(b.type ?? "")) return false;
	if (!Array.isArray(b.content)) return false;
	return b.content.every((item) => {
		const inline = item as { type?: string; text?: string } | null;
		return (
			inline?.type === "text" &&
			typeof inline.text === "string" &&
			inline.text.trim() === ""
		);
	});
}
