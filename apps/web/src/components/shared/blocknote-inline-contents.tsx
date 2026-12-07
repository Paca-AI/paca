import type { BlockNoteEditor } from "@blocknote/core";
import { createReactInlineContentSpec } from "@blocknote/react";
import { useQuery } from "@tanstack/react-query";
import { Link, useParams, useRouter } from "@tanstack/react-router";
import { AtSign, FileText, Hash } from "lucide-react";
import {
	createContext,
	type MouseEvent,
	type ReactNode,
	useContext,
} from "react";
import { docQueryOptions } from "@/lib/doc-api";
import { taskQueryOptions } from "@/lib/interaction-api";
import { cn } from "@/lib/utils";

/** Optional project ID override for BlockNote editors rendered outside a project route. */
export const BlockNoteProjectContext = createContext<string | undefined>(
	undefined,
);

function RouterProjectId({
	children,
}: {
	children: (projectId?: string) => ReactNode;
}) {
	const { projectId } = useParams({ strict: false }) as {
		projectId?: string;
	};
	return <>{children(projectId)}</>;
}

function WithProjectId({
	children,
}: {
	children: (projectId?: string) => ReactNode;
}) {
	const contextProjectId = useContext(BlockNoteProjectContext);
	const router = useRouter({ warn: false });

	if (contextProjectId) {
		return <>{children(contextProjectId)}</>;
	}
	if (router) {
		return <RouterProjectId>{children}</RouterProjectId>;
	}
	return <>{children(undefined)}</>;
}

function handleMentionClick(
	event: MouseEvent<HTMLAnchorElement>,
	// biome-ignore lint/suspicious/noExplicitAny: accepts any BlockNote schema
	editor: BlockNoteEditor<any, any, any>,
) {
	if (editor.isEditable) {
		event.preventDefault();
		if (event.metaKey || event.ctrlKey) {
			event.stopPropagation();
			window.open(event.currentTarget.href, "_blank", "noopener");
		}
		return;
	}

	const selection = window.getSelection();
	if (
		event.detail &&
		selection &&
		!selection.isCollapsed &&
		selection.containsNode(event.currentTarget, true)
	) {
		event.preventDefault();
	}
}

export const TeamMention = createReactInlineContentSpec(
	{
		type: "teamMention",
		propSchema: {
			id: {
				default: "",
			},
			name: {
				default: "Unknown",
			},
			avatar: {
				default: undefined,
				type: "string" as const,
			},
		},
		content: "none",
	},
	{
		render: (props) => (
			<span
				className="inline-flex items-center gap-1 rounded-full bg-blue-50/80 px-1.5 py-0.5 text-xs font-medium text-blue-700 dark:bg-blue-900/40 dark:text-blue-300 hover:bg-blue-100 dark:hover:bg-blue-900/60 transition-colors"
				data-mention-type="team"
			>
				<AtSign className="shrink-0" width={12} height={12} />
				{props.inlineContent.props.name}
			</span>
		),
	},
);

function TaskReferenceChip({
	id,
	title,
	projectId,
	editor,
}: {
	id: string;
	title: string;
	projectId?: string;
	// biome-ignore lint/suspicious/noExplicitAny: accepts any BlockNote schema
	editor: BlockNoteEditor<any, any, any>;
}) {
	const { data: task, isError } = useQuery({
		...taskQueryOptions(projectId ?? "", id),
		enabled: Boolean(projectId && id),
		retry: false,
	});
	const baseClass =
		"inline-flex items-center gap-1 rounded-full bg-success/10 px-1.5 py-0.5 text-xs font-medium text-success transition-colors";

	if (!projectId || !id || isError || !task) {
		return (
			<span className={baseClass} data-mention-type="task">
				<Hash className="shrink-0" width={12} height={12} />
				{title}
			</span>
		);
	}

	return (
		<Link
			to="/projects/$projectId/tasks/$taskId"
			params={{ projectId, taskId: id }}
			className={cn(
				baseClass,
				!editor.isEditable &&
					"cursor-pointer hover:bg-success/20 hover:underline",
			)}
			data-mention-type="task"
			onClick={(event) => handleMentionClick(event, editor)}
		>
			<Hash className="shrink-0" width={12} height={12} />
			{title}
		</Link>
	);
}

function DocumentationReferenceChip({
	id,
	title,
	projectId,
	editor,
}: {
	id: string;
	title: string;
	projectId?: string;
	// biome-ignore lint/suspicious/noExplicitAny: accepts any BlockNote schema
	editor: BlockNoteEditor<any, any, any>;
}) {
	const { data: doc, isError } = useQuery({
		...docQueryOptions(projectId ?? "", id),
		enabled: Boolean(projectId && id),
		retry: false,
	});
	const baseClass =
		"inline-flex items-center gap-1 rounded-full bg-purple-50/80 px-1.5 py-0.5 text-xs font-medium text-purple-700 dark:bg-purple-900/40 dark:text-purple-300 transition-colors";

	if (!projectId || !id || isError || !doc) {
		return (
			<span className={baseClass} data-mention-type="doc">
				<FileText className="shrink-0" width={12} height={12} />
				{title}
			</span>
		);
	}

	return (
		<Link
			to="/projects/$projectId/docs/$docId"
			params={{ projectId, docId: id }}
			className={cn(
				baseClass,
				!editor.isEditable &&
					"cursor-pointer hover:bg-purple-100 dark:hover:bg-purple-900/60 hover:underline",
			)}
			data-mention-type="doc"
			onClick={(event) => handleMentionClick(event, editor)}
		>
			<FileText className="shrink-0" width={12} height={12} />
			{title}
		</Link>
	);
}

export const TaskReference = createReactInlineContentSpec(
	{
		type: "taskReference",
		propSchema: {
			id: {
				default: "",
			},
			title: {
				default: "Unknown",
			},
			status: {
				default: "open",
			},
		},
		content: "none",
	},
	{
		render: (props) => (
			<WithProjectId>
				{(projectId) => (
					<TaskReferenceChip
						id={props.inlineContent.props.id}
						title={props.inlineContent.props.title}
						projectId={projectId}
						editor={props.editor}
					/>
				)}
			</WithProjectId>
		),
	},
);

export const DocumentationReference = createReactInlineContentSpec(
	{
		type: "docReference",
		propSchema: {
			id: {
				default: "",
			},
			title: {
				default: "Unknown",
			},
		},
		content: "none",
	},
	{
		render: (props) => (
			<WithProjectId>
				{(projectId) => (
					<DocumentationReferenceChip
						id={props.inlineContent.props.id}
						title={props.inlineContent.props.title}
						projectId={projectId}
						editor={props.editor}
					/>
				)}
			</WithProjectId>
		),
	},
);
