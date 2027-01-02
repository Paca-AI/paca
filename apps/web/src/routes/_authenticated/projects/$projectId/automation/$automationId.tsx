import {
	useInfiniteQuery,
	useMutation,
	useQuery,
	useQueryClient,
} from "@tanstack/react-query";
import { createFileRoute, Link } from "@tanstack/react-router";
import { ArrowLeft, History, Pencil, Save, Workflow, X } from "lucide-react";
import { useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { AutomationCanvas } from "@/components/projects/automation/automation-canvas";
import { AutomationNodeConfigPanel } from "@/components/projects/automation/automation-node-config-panel";
import { AutomationNodePalette } from "@/components/projects/automation/automation-node-palette";
import { AutomationRunHistoryPanel } from "@/components/projects/automation/automation-run-history-panel";
import { ExportAutomationBundleButton } from "@/components/projects/automation/export-automation-bundle-button";
import { getPriority } from "@/components/projects/interactions/priority";
import { Button, buttonVariants } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { toast } from "@/components/ui/toast";
import { useProjectPermissions } from "@/hooks/use-project-permissions";
import {
	ACTION_TYPES,
	type ActionConfig,
	type ActionType,
	type AutomationEdge,
	type AutomationNode,
	activateAutomation,
	addAutomationEdge,
	addAutomationNode,
	automationQueryOptions,
	automationRunsQueryOptions,
	type ConditionConfig,
	deactivateAutomation,
	JEV_CONDITION_NODE_TYPE,
	type JevConditionConfig,
	type PluginNodeConfigSchema,
	removeAutomationEdge,
	removeAutomationNode,
	TRIGGER_TYPES,
	type TriggerConfig,
	type TriggerType,
	updateAutomation,
	updateAutomationNode,
} from "@/lib/automation-api";
import {
	pluginConfigRows,
	pluginMatchLabel,
} from "@/lib/automation-plugin-config";
import { useMemberDirectory } from "@/lib/member-directory";
import { showErrorToast } from "@/lib/notify";
import { useLocalizedPluginNodeTypes } from "@/lib/plugins/localize";
import {
	customFieldsQueryOptions,
	taskStatusesQueryOptions,
	taskTypesQueryOptions,
} from "@/lib/project-api";
import { useCurrentContextStore } from "@/lib/shortcuts/current-context-store";
import { useSprintDirectory } from "@/lib/sprint-directory";

function extractErrorMessage(err: unknown, fallback: string): string {
	const e = err as { response?: { data?: { error?: string } } };
	return e?.response?.data?.error || fallback;
}

export const Route = createFileRoute(
	"/_authenticated/projects/$projectId/automation/$automationId",
)({
	// Only the automation graph itself is prefetched (workflows.read).
	// taskStatuses/taskTypes/members/customFields below are each used purely
	// to render human-readable labels inside node-config summaries (status
	// name instead of a bare UUID, etc.) — every one of those `useQuery`
	// calls already defaults to [] and is never this route's only content,
	// so prefetching them here just meant a role missing any one of
	// project.settings.task_statuses/task_types/custom_fields.read or
	// project.members.read (all independent permissions a role could lack
	// without lacking workflows.read) crashed the whole automation page
	// instead of showing raw IDs in a few summaries.
	loader: async ({
		context: { queryClient },
		params: { projectId, automationId },
	}) => {
		await queryClient.ensureQueryData(
			automationQueryOptions(projectId, automationId),
		);
	},
	component: AutomationBuilderPage,
});

function AutomationBuilderPage() {
	const { t } = useTranslation("projects");
	const { projectId, automationId } = Route.useParams();
	const qc = useQueryClient();
	const { hasProjectPermission } = useProjectPermissions(projectId);
	const canManage = hasProjectPermission("workflows:write");
	const canExport =
		hasProjectPermission("workflows:read") &&
		hasProjectPermission("agents:read");

	const { data: graph } = useQuery(
		automationQueryOptions(projectId, automationId),
	);

	// Register this automation as "currently on screen" for the chat
	// composer's quick-add affordance — see
	// lib/shortcuts/current-context-store.ts.
	useEffect(() => {
		if (!graph) return;
		useCurrentContextStore.getState().setActive({
			type: "automation",
			id: automationId,
			projectId,
			title: graph.automation.name,
		});
		return () => {
			useCurrentContextStore.getState().clearActive("automation", automationId);
		};
	}, [graph, automationId, projectId]);
	const { data: statuses = [] } = useQuery(taskStatusesQueryOptions(projectId));
	// Node summaries name members by id, looked up on demand.
	const getMember = useMemberDirectory(projectId);
	const { data: customFields = [] } = useQuery(
		customFieldsQueryOptions(projectId),
	);
	const { data: taskTypes = [] } = useQuery(taskTypesQueryOptions(projectId));
	const getSprint = useSprintDirectory(projectId);
	const {
		data: runPages,
		fetchNextPage: fetchMoreRuns,
		hasNextPage: hasMoreRuns,
		isFetchingNextPage: isFetchingMoreRuns,
		isFetchNextPageError: isMoreRunsError,
	} = useInfiniteQuery(automationRunsQueryOptions(projectId, automationId));
	const runs = useMemo(
		() => runPages?.pages.flatMap((p) => p.items) ?? [],
		[runPages],
	);
	const { data: pluginTypes } = useLocalizedPluginNodeTypes(projectId);

	const [tab, setTab] = useState<"graph" | "runs">("graph");
	const [selectedNodeId, setSelectedNodeId] = useState<string | null>(null);
	const [renaming, setRenaming] = useState(false);
	const [nameDraft, setNameDraft] = useState("");

	const graphKey = automationQueryOptions(projectId, automationId).queryKey;
	const invalidate = () => qc.invalidateQueries({ queryKey: graphKey });

	function reportError(err: unknown) {
		showErrorToast({
			title: extractErrorMessage(err, t("automation.builder.genericError")),
			description: "",
			error: err,
		});
	}

	function labelForType(
		kind: "trigger" | "condition" | "action",
		type: string,
	): string {
		if (kind === "condition" && type === "condition") {
			return t("automation.nodeKind.condition");
		}
		if (kind === "condition" && type === JEV_CONDITION_NODE_TYPE) {
			return t("automation.conditionTypes.jev_condition");
		}
		if (
			kind === "trigger" &&
			(TRIGGER_TYPES as readonly string[]).includes(type)
		) {
			return t(`automation.triggerTypes.${type as TriggerType}`);
		}
		if (
			kind === "action" &&
			(ACTION_TYPES as readonly string[]).includes(type)
		) {
			return t(`automation.actionTypes.${type as ActionType}`);
		}
		const pluginList =
			kind === "trigger"
				? pluginTypes?.triggers
				: kind === "condition"
					? pluginTypes?.conditions
					: pluginTypes?.actions;
		return pluginList?.find((p) => p.type === type)?.label ?? type;
	}

	function nodeLabel(nodeId: string): string {
		const node = graph?.nodes.find((n) => n.id === nodeId);
		if (!node) return nodeId;
		return labelForType(node.kind, node.type);
	}

	// Looks up the plugin-declared configSchema for a plugin-contributed
	// node type — undefined for built-in node types (which use their own
	// dedicated config forms, not the plugin schema path) or plugin types
	// that declare no configSchema.
	function configSchemaForType(
		kind: "trigger" | "condition" | "action",
		type: string,
	): PluginNodeConfigSchema | undefined {
		const pluginList =
			kind === "trigger"
				? pluginTypes?.triggers
				: kind === "condition"
					? pluginTypes?.conditions
					: pluginTypes?.actions;
		return pluginList?.find((p) => p.type === type)?.configSchema;
	}

	// Mirrors the backend's NodeRequiresTask/validateTaskReachability
	// (services/api/internal/domain/automation/entity.go,
	// internal/service/automation/automation_service.go) — checked
	// client-side too so a bad drag never round-trips to the server just to
	// be rejected. A trigger with no target_task_id (predecessor_done, cron,
	// api_trigger) has no task for the whole run, so every condition and
	// every action except call_api, trigger_ai_agent (which fires a
	// standalone message at the agent instead of assigning a task when
	// there's none) and create_task (which then creates a top-level task) is
	// off-limits downstream from it, until a create_task gives the run one.
	function nodeRequiresTask(node: AutomationNode): boolean {
		if (node.kind === "condition") return true;
		if (node.kind === "action") {
			return (
				node.type !== "call_api" &&
				node.type !== "trigger_ai_agent" &&
				node.type !== "create_task"
			);
		}
		return false;
	}

	// Mirrors the backend's NodeProvidesTask: with no task in the run,
	// create_task makes a top-level task and the run works on it from there,
	// so the nodes after it may require a task.
	function nodeProvidesTask(node: AutomationNode): boolean {
		return node.kind === "action" && node.type === "create_task";
	}

	function isTaskLessTrigger(node: AutomationNode): boolean {
		if (node.kind !== "trigger") return false;
		if (!["predecessor_done", "cron", "api_trigger"].includes(node.type)) {
			return false;
		}
		return !(node.config as TriggerConfig).target_task_id;
	}

	function wouldViolateTaskReachability(
		nodes: AutomationNode[],
		edges: AutomationEdge[],
		candidateSource: string,
		candidateTarget: string,
	): boolean {
		const nodesById = new Map(nodes.map((n) => [n.id, n]));
		const outgoing = new Map<string, string[]>();
		for (const e of edges) {
			outgoing.set(e.source_node_id, [
				...(outgoing.get(e.source_node_id) ?? []),
				e.target_node_id,
			]);
		}
		outgoing.set(candidateSource, [
			...(outgoing.get(candidateSource) ?? []),
			candidateTarget,
		]);

		for (const trigger of nodes) {
			if (!isTaskLessTrigger(trigger)) continue;
			const visited = new Set([trigger.id]);
			const queue = [...(outgoing.get(trigger.id) ?? [])];
			for (let id = queue.shift(); id !== undefined; id = queue.shift()) {
				if (visited.has(id)) continue;
				visited.add(id);
				const node = nodesById.get(id);
				if (!node) continue;
				if (nodeRequiresTask(node)) return true;
				if (nodeProvidesTask(node)) continue;
				queue.push(...(outgoing.get(id) ?? []));
			}
		}
		return false;
	}

	function describePluginNode(node: AutomationNode): string | undefined {
		// A condition's configured values show on its match output instead
		// (conditionMatchLabel), not repeated in the body.
		if (node.kind === "condition") return undefined;
		const rows = pluginConfigRows(
			configSchemaForType(node.kind, node.type),
			node.config,
		);
		if (!rows) return undefined;
		if (rows.length === 0) {
			return t("automation.nodeConfig.description.notConfigured");
		}
		return rows.map(pluginFieldText).join("\n");
	}

	function pluginFieldText(r: { title: string; value: string }): string {
		return t("automation.nodeConfig.description.pluginField", {
			field: r.title,
			value: r.value,
		});
	}

	// The label on a plugin condition's single "match" output — the expected
	// value itself ("Merged") rather than a generic "Matched", so the graph
	// reads without opening the node. Schema defaults are not filled in, so an
	// unconfigured condition falls back to "Matched".
	function conditionMatchLabel(node: AutomationNode): string | undefined {
		return pluginMatchLabel(
			pluginConfigRows(configSchemaForType(node.kind, node.type), node.config, {
				useDefaults: false,
			}),
			pluginFieldText,
		);
	}

	function describeNode(node: AutomationNode): string | undefined {
		const pluginSummary = describePluginNode(node);
		if (pluginSummary !== undefined) return pluginSummary;
		if (node.kind === "trigger") {
			const cfg = node.config as TriggerConfig;
			switch (node.type) {
				case "status_changed":
					return cfg.status_id
						? statuses.find((s) => s.id === cfg.status_id)?.name
						: t("automation.nodeConfig.trigger.anyStatus");
				case "field_changed":
					return cfg.field
						? t(`automation.nodeConfig.trigger.changedFields.${cfg.field}`)
						: t("automation.nodeConfig.description.notConfigured");
				case "child_changed":
					return cfg.status_id
						? statuses.find((s) => s.id === cfg.status_id)?.name
						: t("automation.nodeConfig.trigger.anyStatus");
				case "tag_added":
					return cfg.tag
						? `#${cfg.tag}`
						: t("automation.nodeConfig.trigger.anyTag");
				case "due_date_reached": {
					const minutes = cfg.due_date_offset_minutes ?? 0;
					if (minutes === 0) {
						return t("automation.nodeConfig.description.dueDateAt");
					}
					return minutes < 0
						? t("automation.nodeConfig.description.dueDateBefore", {
								minutes: Math.abs(minutes),
							})
						: t("automation.nodeConfig.description.dueDateAfter", {
								minutes,
							});
				}
				case "predecessor_done":
					return t("automation.dependencyMap.watchedTasks", {
						count: cfg.watched_task_ids?.length ?? 0,
					});
				case "cron":
					return cfg.cron_expression
						? t("automation.nodeConfig.description.cronSchedule", {
								expression: cfg.cron_expression,
							})
						: t("automation.nodeConfig.description.notConfigured");
				case "api_trigger":
					return t("automation.nodeConfig.description.webhookReady");
				default:
					return undefined;
			}
		}
		if (node.kind === "condition" && node.type === "condition") {
			const cfg = node.config as unknown as ConditionConfig;
			return t("automation.nodeConfig.description.branches", {
				count: cfg.branches?.length ?? 0,
			});
		}
		if (node.kind === "condition" && node.type === JEV_CONDITION_NODE_TYPE) {
			const cfg = node.config as JevConditionConfig;
			return (
				cfg.instructions || t("automation.nodeConfig.description.notConfigured")
			);
		}
		if (node.kind === "action") {
			const cfg = node.config as ActionConfig;
			switch (node.type) {
				case "trigger_ai_agent": {
					if (!cfg.member_id) {
						return t("automation.nodeConfig.description.unassigned");
					}
					const member = getMember(cfg.member_id);
					return member?.full_name || member?.username;
				}
				case "update_task": {
					const fields = cfg.update ?? {};
					const parts: string[] = [];
					const FIELD_LABEL_KEYS = {
						title: "automation.nodeConfig.condition.fields.title",
						status_id: "automation.nodeConfig.condition.fields.status_id",
						task_type_id: "automation.nodeConfig.condition.fields.task_type_id",
						assignee_ids: "automation.nodeConfig.condition.fields.assignee_ids",
						importance: "automation.nodeConfig.condition.fields.importance",
						story_points: "automation.nodeConfig.condition.fields.story_points",
						tags: "automation.nodeConfig.condition.fields.tags",
						reporter_id: "automation.nodeConfig.condition.fields.reporter_id",
						sprint_id: "automation.nodeConfig.condition.fields.sprint_id",
						start_date: "automation.nodeConfig.condition.fields.start_date",
						due_date: "automation.nodeConfig.condition.fields.due_date",
					} as const;
					const pushField = (
						fieldKey: keyof typeof FIELD_LABEL_KEYS,
						value: string | undefined,
					) => {
						if (!value) return;
						parts.push(
							t("automation.nodeConfig.description.fieldValue", {
								field: t(FIELD_LABEL_KEYS[fieldKey]),
								value,
							}),
						);
					};
					pushField("title", fields.title);
					pushField(
						"status_id",
						statuses.find((s) => s.id === fields.status_id)?.name,
					);
					pushField(
						"task_type_id",
						taskTypes.find((tt) => tt.id === fields.task_type_id)?.name,
					);
					if (fields.assignee_ids?.length) {
						const member = getMember(fields.assignee_ids?.[0]);
						pushField("assignee_ids", member?.full_name || member?.username);
					}
					if (fields.importance !== undefined) {
						pushField("importance", t(getPriority(fields.importance).labelKey));
					}
					if (fields.story_points !== undefined) {
						pushField("story_points", String(fields.story_points));
					}
					if (fields.tags?.length) {
						pushField("tags", fields.tags.map((tag) => `#${tag}`).join(" "));
					}
					pushField(
						"reporter_id",
						getMember(fields.reporter_id)?.full_name ||
							getMember(fields.reporter_id)?.username,
					);
					pushField(
						"sprint_id",
						fields.sprint_id ? getSprint(fields.sprint_id)?.name : undefined,
					);
					pushField("start_date", fields.start_date?.slice(0, 10));
					pushField("due_date", fields.due_date?.slice(0, 10));
					return parts.length > 0
						? parts.join("\n")
						: t("automation.nodeConfig.description.notConfigured");
				}
				case "call_api": {
					if (!cfg.method || !cfg.url) {
						return t("automation.nodeConfig.description.notConfigured");
					}
					let host = cfg.url;
					try {
						host = new URL(cfg.url).host;
					} catch {
						// Leave the raw (possibly still-being-typed) URL as-is.
					}
					return t("automation.nodeConfig.description.callApiSummary", {
						method: cfg.method.toUpperCase(),
						host,
					});
				}
				case "add_comment":
					return cfg.comment?.text
						? t("automation.nodeConfig.description.commentSummary", {
								text: cfg.comment.text,
							})
						: t("automation.nodeConfig.description.notConfigured");
				case "notify":
					return cfg.notify?.message
						? t("automation.nodeConfig.description.notifySummary", {
								message: cfg.notify.message,
							})
						: t("automation.nodeConfig.description.notConfigured");
				case "link_task":
					return cfg.link
						? t(`automation.nodeConfig.action.linkTypes.${cfg.link.type}`)
						: t("automation.nodeConfig.description.notConfigured");
				case "create_task":
					return cfg.create?.title
						? t("automation.nodeConfig.description.createTaskSummary", {
								title: cfg.create.title,
							})
						: t("automation.nodeConfig.description.notConfigured");
				case "wait":
					return cfg.wait_minutes && cfg.wait_minutes > 0
						? t("automation.nodeConfig.description.waitMinutes", {
								minutes: cfg.wait_minutes,
							})
						: t("automation.nodeConfig.description.notConfigured");
				default:
					return undefined;
			}
		}
		return undefined;
	}

	const randomPos = () => ({
		x: 80 + Math.random() * 300,
		y: 80 + Math.random() * 200,
	});

	const addNodeMutation = useMutation({
		mutationFn: (input: {
			kind: "trigger" | "condition" | "action";
			type: string;
		}) => {
			const pos = randomPos();
			return addAutomationNode(projectId, automationId, {
				kind: input.kind,
				type: input.type,
				config: {},
				pos_x: pos.x,
				pos_y: pos.y,
			});
		},
		onSuccess: (created) => {
			invalidate();
			setSelectedNodeId(created.id);
		},
		onError: reportError,
	});

	const updateNodeMutation = useMutation({
		mutationFn: ({
			nodeId,
			config,
		}: {
			nodeId: string;
			config?: Record<string, unknown>;
			posX?: number;
			posY?: number;
		}) =>
			updateAutomationNode(projectId, automationId, nodeId, {
				config,
			}),
		onSuccess: invalidate,
		onError: reportError,
	});

	const moveNodeMutation = useMutation({
		mutationFn: ({
			nodeId,
			posX,
			posY,
		}: {
			nodeId: string;
			posX: number;
			posY: number;
		}) =>
			updateAutomationNode(projectId, automationId, nodeId, {
				pos_x: posX,
				pos_y: posY,
			}),
		onSuccess: invalidate,
	});

	const removeNodeMutation = useMutation({
		mutationFn: (nodeId: string) =>
			removeAutomationNode(projectId, automationId, nodeId),
		onSuccess: () => {
			setSelectedNodeId(null);
			invalidate();
		},
		onError: reportError,
	});

	const addEdgeMutation = useMutation({
		mutationFn: ({
			source,
			sourceHandle,
			target,
		}: {
			source: string;
			sourceHandle: string | null;
			target: string;
		}) =>
			addAutomationEdge(projectId, automationId, {
				source_node_id: source,
				source_handle: sourceHandle,
				target_node_id: target,
			}),
		onSuccess: invalidate,
		onError: reportError,
	});

	const removeEdgeMutation = useMutation({
		mutationFn: (edgeId: string) =>
			removeAutomationEdge(projectId, automationId, edgeId),
		onSuccess: invalidate,
		onError: reportError,
	});

	const renameMutation = useMutation({
		meta: { success: "renamed", subject: "automation" },
		mutationFn: () =>
			updateAutomation(projectId, automationId, { name: nameDraft }),
		onSuccess: () => {
			setRenaming(false);
			invalidate();
		},
		onError: reportError,
	});

	const activateMutation = useMutation({
		meta: { success: "activated", subject: "automation" },
		mutationFn: () => activateAutomation(projectId, automationId),
		onSuccess: invalidate,
		onError: reportError,
	});
	const deactivateMutation = useMutation({
		meta: { success: "deactivated", subject: "automation" },
		mutationFn: () => deactivateAutomation(projectId, automationId),
		onSuccess: invalidate,
		onError: reportError,
	});

	if (!graph) {
		return (
			<div className="flex items-center justify-center flex-1">
				<Spinner aria-hidden="true" className="size-5 text-muted-foreground" />
			</div>
		);
	}

	const selectedNode = graph.nodes.find((n) => n.id === selectedNodeId) ?? null;

	return (
		<div className="flex flex-col min-h-0 flex-1">
			{/* Identity: back nav, name, active/inactive state */}
			<div className="border-b border-border/50 px-4 py-3 shrink-0">
				<div className="flex items-center justify-between gap-3">
					<div className="flex items-center gap-3 min-w-0">
						<Link
							to="/projects/$projectId/automation"
							params={{ projectId }}
							className={buttonVariants({ variant: "ghost", size: "icon" })}
						>
							<ArrowLeft className="size-4" />
						</Link>
						{renaming ? (
							<div className="flex items-center gap-1.5 min-w-0">
								<Input
									autoFocus
									value={nameDraft}
									onChange={(e) => setNameDraft(e.target.value)}
									className="h-8 w-56 min-w-0"
								/>
								<Button
									size="icon"
									variant="ghost"
									className="size-8 shrink-0"
									onClick={() => renameMutation.mutate()}
								>
									<Save className="size-3.5" />
								</Button>
								<Button
									size="icon"
									variant="ghost"
									className="size-8 shrink-0"
									onClick={() => setRenaming(false)}
								>
									<X className="size-3.5" />
								</Button>
							</div>
						) : (
							<div className="flex items-center gap-2 min-w-0">
								<h1 className="font-semibold text-sm truncate">
									{graph.automation.name}
								</h1>
								{canManage && (
									<button
										type="button"
										onClick={() => {
											setNameDraft(graph.automation.name);
											setRenaming(true);
										}}
										className="text-muted-foreground/90 hover:text-foreground transition-colors"
									>
										<Pencil className="size-3" />
									</button>
								)}
							</div>
						)}
					</div>

					<div className="flex items-center gap-2 shrink-0">
						{canExport && (
							<ExportAutomationBundleButton
								projectId={projectId}
								automationId={automationId}
								automationName={graph.automation.name}
							/>
						)}
						<span className="text-xs text-muted-foreground">
							{t(`automation.status.${graph.automation.status}`)}
						</span>
						<Switch
							checked={graph.automation.status === "active"}
							aria-label={t("automation.builder.toggleActiveLabel")}
							onCheckedChange={() =>
								canManage &&
								(graph.automation.status === "active"
									? deactivateMutation.mutate()
									: activateMutation.mutate())
							}
							disabled={
								!canManage ||
								activateMutation.isPending ||
								deactivateMutation.isPending
							}
						/>
					</div>
				</div>
			</div>

			<Tabs
				value={tab}
				onValueChange={(v) => setTab(v as "graph" | "runs")}
				className="min-h-0 flex-1 gap-0"
			>
				{/* View tabs (Graph / Run History) + view-specific actions */}
				<div className="border-b border-border/50 px-4 shrink-0">
					<div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1">
						<TabsList variant="line" className="h-10">
							<TabsTrigger value="graph" className="flex-none px-3">
								<Workflow />
								{t("automation.builder.tabGraph")}
							</TabsTrigger>
							<TabsTrigger value="runs" className="flex-none px-3">
								<History />
								{t("automation.builder.tabRuns")}
							</TabsTrigger>
						</TabsList>

						{tab === "graph" && (
							<AutomationNodePalette
								projectId={projectId}
								canEdit={canManage}
								onAddTrigger={(triggerType) =>
									addNodeMutation.mutate({ kind: "trigger", type: triggerType })
								}
								onAddCondition={(conditionType) =>
									addNodeMutation.mutate({
										kind: "condition",
										type: conditionType,
									})
								}
								onAddAction={(actionType) =>
									addNodeMutation.mutate({ kind: "action", type: actionType })
								}
							/>
						)}
					</div>
				</div>

				<TabsContent value="graph" className="relative flex min-h-0 flex-1">
					<AutomationCanvas
						nodes={graph.nodes}
						edges={graph.edges}
						nodeLabel={(n) => labelForType(n.kind, n.type)}
						nodeDescription={describeNode}
						conditionMatchLabel={conditionMatchLabel}
						canEdit={canManage}
						selectedNodeId={selectedNodeId}
						onSelectNode={setSelectedNodeId}
						onConnect={(source, sourceHandle, target) => {
							if (
								wouldViolateTaskReachability(
									graph.nodes,
									graph.edges,
									source,
									target,
								)
							) {
								toast.add({
									type: "error",
									title: t("automation.builder.taskLessTriggerConnectionError"),
									timeout: 8000,
								});
								return;
							}
							addEdgeMutation.mutate({ source, sourceHandle, target });
						}}
						onMoveNode={(nodeId, posX, posY) =>
							moveNodeMutation.mutate({ nodeId, posX, posY })
						}
						onDeleteNode={(nodeId) => removeNodeMutation.mutate(nodeId)}
						onDeleteEdge={(edgeId) => removeEdgeMutation.mutate(edgeId)}
					/>
					{selectedNode && (
						<AutomationNodeConfigPanel
							key={selectedNode.id}
							node={selectedNode}
							projectId={projectId}
							automationId={automationId}
							statuses={statuses}
							customFields={customFields}
							taskTypes={taskTypes}
							canEdit={canManage}
							saving={updateNodeMutation.isPending}
							pluginLabel={labelForType(selectedNode.kind, selectedNode.type)}
							pluginConfigSchema={configSchemaForType(
								selectedNode.kind,
								selectedNode.type,
							)}
							onSave={(config) =>
								updateNodeMutation.mutate({ nodeId: selectedNode.id, config })
							}
							onClose={() => setSelectedNodeId(null)}
							onRemove={() => removeNodeMutation.mutate(selectedNode.id)}
						/>
					)}
				</TabsContent>
				<TabsContent value="runs" className="flex min-h-0 flex-1 flex-col">
					<AutomationRunHistoryPanel
						projectId={projectId}
						automationId={automationId}
						runs={runs}
						pagination={{
							hasMore: !!hasMoreRuns,
							isLoadingMore: isFetchingMoreRuns,
							isError: isMoreRunsError,
							onLoadMore: () => void fetchMoreRuns(),
						}}
						nodeLabel={nodeLabel}
					/>
				</TabsContent>
			</Tabs>
		</div>
	);
}
