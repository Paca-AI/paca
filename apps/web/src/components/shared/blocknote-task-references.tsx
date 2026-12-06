import type { BlockNoteEditor } from "@blocknote/core";
import { type UseQueryResult, useQueries } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import {
	type ReactNode,
	useCallback,
	useEffect,
	useId,
	useMemo,
	useState,
	useSyncExternalStore,
} from "react";
import { useTranslation } from "react-i18next";
import { HoverCard, HoverCardContent } from "@/components/ui/hover-card";
import { useTaskReferenceMode } from "@/hooks/use-task-reference-mode";
import { type Task, taskByKeyQueryOptions } from "@/lib/interaction-api";
import { type TaskStatus, taskStatusesQueryOptions } from "@/lib/project-api";
import type { customSchema } from "./blocknote-schema";
import { taskReferencePluginKey } from "./blocknote-task-reference-decorations";

const emptyKeys: string[] = [];

function referenceAnchor(target: EventTarget | null) {
	return target instanceof Element
		? target.closest<HTMLAnchorElement>("a[data-task-reference]")
		: null;
}

function combineTasks(results: UseQueryResult<Task>[]) {
	return results.map(({ data, isError }) => ({
		task: isError ? undefined : data,
		isError,
	}));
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
	onNavigate?: () => void;
}

export function TaskReferenceView({
	editor,
	children,
	onNavigate,
}: TaskReferenceViewProps) {
	const { mode } = useTaskReferenceMode();
	const { t } = useTranslation("profile");
	const navigate = useNavigate();
	const previewId = useId();
	const [hovered, setHovered] = useState<HTMLAnchorElement | null>(null);
	const [focused, setFocused] = useState<HTMLAnchorElement | null>(null);
	const [delayedHover, setDelayedHover] = useState<HTMLAnchorElement | null>(
		null,
	);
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
	const activeKeys =
		mode === "chip" ? keys : previewKey ? [previewKey] : emptyKeys;
	const tasks = useQueries({
		queries: activeKeys.map(taskByKeyQueryOptions),
		combine: combineTasks,
	});
	const projectIds = useMemo(
		() => [
			...new Set(
				tasks.flatMap(({ task }) => (task?.status_id ? [task.project_id] : [])),
			),
		],
		[tasks],
	);
	const statuses = useQueries({
		queries: projectIds.map(taskStatusesQueryOptions),
		combine: combineStatuses,
	});
	const taskStatuses = useMemo(
		() =>
			tasks.map(({ task }) => {
				if (!task?.status_id) return undefined;
				return statuses[projectIds.indexOf(task.project_id)]?.find(
					(status) => status.id === task.status_id,
				);
			}),
		[tasks, statuses, projectIds],
	);
	const details = useMemo(() => {
		if (mode !== "chip") return {};
		return Object.fromEntries(
			keys.flatMap((key, index) => {
				const task = tasks[index]?.task;
				const status = taskStatuses[index];
				return task
					? [[key, status ? `${task.title} · ${status.name}` : task.title]]
					: [];
			}),
		);
	}, [keys, mode, tasks, taskStatuses]);

	useEffect(() => {
		const view = editor.prosemirrorView;
		if (view)
			view.dispatch(
				view.state.tr.setMeta(taskReferencePluginKey, { mode, details }),
			);
	}, [editor, mode, details]);

	useEffect(() => {
		if (!anchor || !previewKey) return;
		anchor.setAttribute("aria-describedby", previewId);
		return () => anchor.removeAttribute("aria-describedby");
	}, [anchor, previewKey, previewId]);

	return (
		// biome-ignore lint/a11y/noStaticElementInteractions: delegate events from the links rendered by ProseMirror
		<div
			onPointerOver={(event) => {
				if (mode === "preview" && event.pointerType !== "touch")
					setHovered(referenceAnchor(event.target));
			}}
			onPointerOut={(event) => {
				if (
					referenceAnchor(event.target) !== referenceAnchor(event.relatedTarget)
				) {
					setHovered(null);
					setDelayedHover(null);
				}
			}}
			onFocus={(event) => setFocused(referenceAnchor(event.target))}
			onBlur={(event) => {
				const next = referenceAnchor(event.relatedTarget);
				setFocused(event.currentTarget.contains(next) ? next : null);
			}}
			onKeyDownCapture={(event) => {
				// Keep the anchor's native keyboard behavior even inside an
				// editable task description, where BlockNote handles Enter and Tab.
				if (
					referenceAnchor(event.target) &&
					(event.key === "Enter" || event.key === "Tab")
				) {
					event.stopPropagation();
				}
				if (event.key === "Escape" && previewKey) {
					event.stopPropagation();
					setFocused(null);
					setHovered(null);
					setDelayedHover(null);
				}
			}}
			onMouseDownCapture={(event) => {
				// Use the browser's selection and the click handler below for these
				// anchors. The editor's link mark opens links itself on mouseup.
				if (referenceAnchor(event.target)) event.stopPropagation();
			}}
			onClickCapture={(event) => {
				const link = referenceAnchor(event.target);
				const taskKey = link?.dataset.taskReference;
				if (!link || !taskKey || event.defaultPrevented) return;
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
				onNavigate?.();
				if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey)
					return;
				event.preventDefault();
				void navigate({ to: "/$taskKey", params: { taskKey } });
			}}
		>
			{children}
			{anchor && previewKey && (
				<HoverCard open>
					<HoverCardContent anchor={anchor} id={previewId} role="tooltip">
						<div className="space-y-1">
							<div className="text-xs text-muted-foreground">{previewKey}</div>
							{tasks[0]?.task ? (
								<>
									<div className="wrap-break-word font-medium">
										{tasks[0].task.title}
									</div>
									{taskStatuses[0] && (
										<div className="flex items-center gap-1.5 text-xs text-muted-foreground">
											<span
												className="size-2 rounded-full bg-muted-foreground"
												style={{
													backgroundColor: taskStatuses[0].color ?? undefined,
												}}
											/>
											{taskStatuses[0].name}
										</div>
									)}
								</>
							) : (
								<div role="status">
									{t(
										tasks[0]?.isError
											? "preferences.taskReferences.unavailable"
											: "preferences.taskReferences.loading",
									)}
								</div>
							)}
						</div>
					</HoverCardContent>
				</HoverCard>
			)}
		</div>
	);
}
