import type { BlockNoteEditor } from "@blocknote/core";
import { type UseQueryResult, useQueries } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import {
	type ReactNode,
	useCallback,
	useEffect,
	useId,
	useMemo,
	useRef,
	useState,
	useSyncExternalStore,
} from "react";
import { HoverCard, HoverCardContent } from "@/components/ui/hover-card";
import { useTaskReferenceMode } from "@/hooks/use-task-reference-mode";
import { type Task, taskByKeyQueryOptions } from "@/lib/interaction-api";
import { type TaskStatus, taskStatusesQueryOptions } from "@/lib/project-api";
import { isMacPlatform } from "@/lib/shortcuts/keymap";
import type { customSchema } from "./blocknote-schema";
import { taskReferencePluginKey } from "./blocknote-task-reference-decorations";

const emptyKeys: string[] = [];

function referenceElement(target: EventTarget | null) {
	return target instanceof Element
		? target.closest<HTMLElement>("[data-task-reference]")
		: null;
}

function combineTasks(results: UseQueryResult<Task>[]) {
	return results.map(({ data, isError }) => (isError ? undefined : data));
}

function combineStatuses(results: UseQueryResult<TaskStatus[]>[]) {
	return results.map(({ data, isError }) => (isError ? undefined : data));
}

interface TaskReferenceViewProps {
	editor: BlockNoteEditor<
		typeof customSchema.blockSchema,
		typeof customSchema.inlineContentSchema,
		typeof customSchema.styleSchema
	>;
	children: ReactNode;
	editable?: boolean;
	onNavigate?: () => void;
}

export function TaskReferenceView({
	editor,
	children,
	editable = false,
	onNavigate,
}: TaskReferenceViewProps) {
	const { mode } = useTaskReferenceMode();
	const navigate = useNavigate();
	const previewId = useId();
	const wrapper = useRef<HTMLDivElement>(null);
	const [hovered, setHovered] = useState<HTMLElement | null>(null);
	const [focused, setFocused] = useState<HTMLElement | null>(null);
	const [delayedHover, setDelayedHover] = useState<HTMLElement | null>(null);
	useEffect(() => {
		if (mode !== "preview" || !hovered) return;
		const timer = window.setTimeout(() => setDelayedHover(hovered), 250);
		return () => window.clearTimeout(timer);
	}, [hovered, mode]);
	const anchor =
		mode === "preview"
			? (focused ?? (hovered === delayedHover ? hovered : null))
			: null;
	const previewKey = anchor?.isConnected
		? anchor.dataset.taskReference
		: undefined;
	const subscribe = useCallback(
		(listener: () => void) => editor.onChange(listener),
		[editor],
	);
	const readKeys = useCallback(
		() =>
			taskReferencePluginKey.getState(editor.prosemirrorState)?.keys ??
			emptyKeys,
		[editor],
	);
	const keys = useSyncExternalStore(subscribe, readKeys, () => emptyKeys);
	const [settledKeys, setSettledKeys] = useState(keys);
	useEffect(() => {
		if (!editable) return;
		const timer = window.setTimeout(() => setSettledKeys(keys), 300);
		return () => window.clearTimeout(timer);
	}, [editable, keys]);
	const lookupKeys = editable ? settledKeys : keys;
	// The short-link lookup checks both existence and access. A token such as
	// UTF-8 keeps rendering as text unless it resolves to an accessible task.
	const tasks = useQueries({
		queries: lookupKeys.map(taskByKeyQueryOptions),
		combine: combineTasks,
	});
	const verifiedTasks = useMemo(
		() =>
			new Map(
				lookupKeys.flatMap((key, index) => {
					const task = tasks[index];
					return task ? [[key, task] as const] : [];
				}),
			),
		[lookupKeys, tasks],
	);
	// ProseMirror can replace a link under the pointer or caret, and a removed
	// element gets no pointerout or blur: forget it, or its preview stays open
	// anchored to nothing.
	useEffect(() => {
		const element = wrapper.current;
		if (!anchor || !element) return;
		const forget = () => {
			if (anchor.isConnected) return;
			const drop = (current: HTMLElement | null) =>
				current === anchor ? null : current;
			setHovered(drop);
			setFocused(drop);
			setDelayedHover(drop);
		};
		const observer = new MutationObserver(forget);
		observer.observe(element, { childList: true, subtree: true });
		forget();
		return () => observer.disconnect();
	}, [anchor]);
	const previewTask = previewKey ? verifiedTasks.get(previewKey) : undefined;
	const projectIds = useMemo(
		() => [
			...new Set(
				(mode === "chip" ? [...verifiedTasks.values()] : [previewTask]).flatMap(
					(task) => (task?.status_id ? [task.project_id] : []),
				),
			),
		],
		[mode, previewTask, verifiedTasks],
	);
	const statuses = useQueries({
		queries: projectIds.map(taskStatusesQueryOptions),
		combine: combineStatuses,
	});
	const findStatus = useCallback(
		(task: Task) =>
			statuses[projectIds.indexOf(task.project_id)]?.find(
				(status) => status.id === task.status_id,
			),
		[statuses, projectIds],
	);
	const previewStatus = previewTask && findStatus(previewTask);
	const links = useMemo(
		() =>
			new Map(
				[...verifiedTasks].map(([key, task]) => {
					if (mode !== "chip") return [key, ""];
					const status = findStatus(task);
					return [key, status ? `${task.title} · ${status.name}` : task.title];
				}),
			),
		[mode, verifiedTasks, findStatus],
	);

	useEffect(() => {
		const view = editor.prosemirrorView;
		if (view)
			view.dispatch(
				view.state.tr.setMeta(taskReferencePluginKey, {
					mode,
					editable,
					links,
				}),
			);
	}, [editor, mode, editable, links]);

	useEffect(() => {
		const element = wrapper.current;
		if (!editable || !element) return;
		const updateModifier = (event: KeyboardEvent) => {
			element.toggleAttribute(
				"data-task-reference-modifier",
				event.ctrlKey || event.metaKey,
			);
		};
		const clearModifier = () =>
			element.removeAttribute("data-task-reference-modifier");
		window.addEventListener("keydown", updateModifier, true);
		window.addEventListener("keyup", updateModifier, true);
		window.addEventListener("blur", clearModifier);
		return () => {
			clearModifier();
			window.removeEventListener("keydown", updateModifier, true);
			window.removeEventListener("keyup", updateModifier, true);
			window.removeEventListener("blur", clearModifier);
		};
	}, [editable]);

	useEffect(() => {
		if (!anchor || !previewTask) return;
		anchor.setAttribute("aria-describedby", previewId);
		return () => anchor.removeAttribute("aria-describedby");
	}, [anchor, previewTask, previewId]);

	function openTask(taskKey: string, newTab: boolean) {
		onNavigate?.();
		if (newTab) window.open(`/${taskKey}`, "_blank", "noopener");
		else void navigate({ to: "/$taskKey", params: { taskKey } });
	}

	return (
		// biome-ignore lint/a11y/noStaticElementInteractions: delegate events from the links rendered by ProseMirror
		<div
			ref={wrapper}
			onPointerOver={(event) => {
				if (editable)
					event.currentTarget.toggleAttribute(
						"data-task-reference-modifier",
						event.ctrlKey || event.metaKey,
					);
				if (mode === "preview" && event.pointerType !== "touch")
					setHovered(referenceElement(event.target));
			}}
			onPointerOut={(event) => {
				if (
					referenceElement(event.target) !==
					referenceElement(event.relatedTarget)
				) {
					setHovered(null);
					setDelayedHover(null);
				}
			}}
			onFocus={(event) => setFocused(referenceElement(event.target))}
			onBlur={(event) => {
				const next = referenceElement(event.relatedTarget);
				setFocused(event.currentTarget.contains(next) ? next : null);
			}}
			onKeyDownCapture={(event) => {
				if (editable && event.key === "Enter") {
					const modified = event.ctrlKey || event.metaKey;
					const { selection } = editor.prosemirrorState;
					const runs = taskReferencePluginKey.getState(
						editor.prosemirrorState,
					)?.ranges;
					const atCaret =
						modified &&
						selection.empty &&
						runs?.find(
							({ from, to }) => from <= selection.from && selection.from <= to,
						);
					const key =
						referenceElement(event.target)?.dataset.taskReference ||
						(atCaret ? atCaret.key : undefined);
					if (key && links.has(key)) {
						event.preventDefault();
						event.stopPropagation();
						openTask(key, modified);
					}
				}
				if (event.key === "Escape" && previewKey) {
					event.stopPropagation();
					setFocused(null);
					setHovered(null);
					setDelayedHover(null);
				}
			}}
			onMouseDownCapture={(event) => {
				// Not on click: ProseMirror takes Mod+mousedown to select the whole
				// block and redraws, and WebKit then never sends the click. On macOS
				// Ctrl+click is the context menu, so only Cmd counts there.
				const modified = event.metaKey || (event.ctrlKey && !isMacPlatform());
				if (!editable || !modified || event.button !== 0) return;
				const taskKey = referenceElement(event.target)?.dataset.taskReference;
				if (!taskKey) return;
				event.preventDefault();
				event.stopPropagation();
				openTask(taskKey, true);
			}}
			onClickCapture={(event) => {
				const link = referenceElement(event.target);
				const taskKey = link?.dataset.taskReference;
				if (!link || !taskKey || event.defaultPrevented) return;
				const modified = event.metaKey || event.ctrlKey;
				if (editable) {
					// Already opened on mousedown.
					if (modified) event.preventDefault();
					return;
				}
				if (modified || event.shiftKey || event.altKey) return;
				const selection = window.getSelection();
				if (
					event.detail &&
					selection &&
					!selection.isCollapsed &&
					selection.containsNode(link, true)
				) {
					event.preventDefault();
					return;
				}
				event.preventDefault();
				openTask(taskKey, false);
			}}
		>
			{children}
			{anchor && previewTask && (
				<HoverCard open>
					<HoverCardContent anchor={anchor} id={previewId} role="tooltip">
						<div className="space-y-1">
							<div className="text-xs text-muted-foreground">{previewKey}</div>
							<div className="wrap-break-word font-medium">
								{previewTask.title}
							</div>
							{previewStatus && (
								<div className="flex items-center gap-1.5 text-xs text-muted-foreground">
									<span
										className="size-2 rounded-full bg-muted-foreground"
										style={{
											backgroundColor: previewStatus.color ?? undefined,
										}}
									/>
									{previewStatus.name}
								</div>
							)}
						</div>
					</HoverCardContent>
				</HoverCard>
			)}
		</div>
	);
}
