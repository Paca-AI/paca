import { createExtension } from "@blocknote/core";
import type { Node } from "@tiptap/pm/model";
import { Plugin, PluginKey } from "@tiptap/pm/state";
import { Decoration, DecorationSet } from "@tiptap/pm/view";
import {
	defaultTaskReferenceMode,
	type TaskReferenceMode,
} from "@/hooks/use-task-reference-mode";
import { isTaskKey } from "@/lib/interaction-api";

interface TaskReferenceRange {
	from: number;
	to: number;
	key: string;
}

interface TaskReferencePresentation {
	mode: TaskReferenceMode;
	editable: boolean;
	links: ReadonlyMap<string, string>;
}

interface TaskReferenceState {
	ranges: TaskReferenceRange[];
	keys: string[];
	presentation: TaskReferencePresentation;
	decorations: DecorationSet;
}

// Match a complete word-like token. Consuming URLs first also keeps a pasted
// URL intact before BlockNote has applied its ordinary link mark.
const referenceTokens =
	/(?:[a-z][a-z\d+.-]*:\/\/|www\.)[^\s]+|[\p{L}\p{N}_@/#-]+/giu;

function findReferences(doc: Node) {
	const refs: TaskReferenceRange[] = [];
	doc.descendants((node, pos) => {
		if (!node.isTextblock) return;
		if (node.type.spec.code || node.type.name === "codeBlock") return false;

		// Match against the whole paragraph so formatting cannot make part of
		// a longer token look like a key. A key must fit in one text run to
		// render as a single anchor in ProseMirror.
		const text = node.textBetween(0, node.content.size, "", " ");
		const linkable: { from: number; to: number }[] = [];
		node.forEach((child, offset) => {
			if (
				child.isText &&
				!child.marks.some(
					(mark) => mark.type.name === "link" || mark.type.spec.code,
				)
			) {
				linkable.push({ from: offset, to: offset + child.nodeSize });
			}
		});
		for (const match of text.matchAll(referenceTokens)) {
			const label = match[0];
			if (!isTaskKey(label)) continue;
			const from = match.index;
			const to = from + label.length;
			if (!linkable.some((range) => range.from <= from && range.to >= to))
				continue;
			refs.push({
				from: pos + 1 + from,
				to: pos + 1 + to,
				key: label.toUpperCase(),
			});
		}
		return false;
	});
	return refs;
}

function decorate(
	doc: Node,
	refs: TaskReferenceRange[],
	presentation: TaskReferencePresentation,
) {
	return DecorationSet.create(
		doc,
		refs.flatMap(({ from, to, key }) => {
			const details = presentation.links.get(key);
			if (details === undefined) return [];
			const appearance =
				presentation.mode === "chip"
					? "rounded bg-muted px-1 text-primary after:content-[attr(data-task-reference-details)]"
					: "text-primary underline underline-offset-2";
			return [
				Decoration.inline(from, to, {
					// ProseMirror treats an <a> as a native link on mouseup. Keep
					// normal caret placement in the editor and handle activation here.
					...(presentation.editable
						? {
								nodeName: "span",
								role: "link",
								"aria-keyshortcuts": "Control+Enter Meta+Enter",
							}
						: { nodeName: "a", href: `/${key}` }),
					tabindex: "0",
					"data-task-reference": key,
					class: `${appearance} ${
						presentation.editable
							? "cursor-text [[data-task-reference-modifier]_&]:cursor-pointer"
							: "cursor-pointer"
					}`,
					...(details && {
						"data-task-reference-details": ` · ${details}`,
						"aria-label": `${key} · ${details}`,
					}),
				}),
			];
		}),
	);
}

export const taskReferencePluginKey = new PluginKey<TaskReferenceState>(
	"taskReferenceDisplay",
);

export const TaskReferenceExtension = createExtension({
	key: "taskReferenceDisplay",
	prosemirrorPlugins: [
		new Plugin<TaskReferenceState>({
			key: taskReferencePluginKey,
			state: {
				init: (_, state) => {
					const ranges = findReferences(state.doc);
					const presentation = {
						mode: defaultTaskReferenceMode,
						editable: false,
						links: new Map<string, string>(),
					};
					return {
						ranges,
						keys: [...new Set(ranges.map(({ key }) => key))],
						presentation,
						decorations: decorate(state.doc, ranges, presentation),
					};
				},
				apply: (tr, previous) => {
					const next = tr.getMeta(taskReferencePluginKey) as
						| TaskReferencePresentation
						| undefined;
					if (!tr.docChanged && !next) return previous;
					const ranges = tr.docChanged
						? findReferences(tr.doc)
						: previous.ranges;
					const nextKeys = tr.docChanged
						? [...new Set(ranges.map(({ key }) => key))]
						: previous.keys;
					const keys =
						nextKeys.length === previous.keys.length &&
						nextKeys.every((key, index) => key === previous.keys[index])
							? previous.keys
							: nextKeys;
					const presentation = next ?? previous.presentation;
					return {
						ranges,
						keys,
						presentation,
						decorations: decorate(tr.doc, ranges, presentation),
					};
				},
			},
			props: {
				decorations: (state) =>
					taskReferencePluginKey.getState(state)?.decorations,
			},
		}),
	],
});
