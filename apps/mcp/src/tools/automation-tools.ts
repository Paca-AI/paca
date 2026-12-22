import type { Tool } from "@modelcontextprotocol/sdk/types.js";
import { z } from "zod";
import type { PacaAPIAutomationClient } from "../api/index.js";
import { moreNotice, pagingFields, pagingProperties } from "../api/paginate.js";
import type { Automation, AutomationGraph } from "../types/index.js";
import { formatToolError } from "../utils/index.js";

const PROJECT_ID_DESC =
	"The technical UUID of the project (e.g., '550e8400-e29b-41d4-a716-446655440000'). Use list_projects to get the project ID. Do NOT use the project name.";

const AUTOMATION_ID_DESC =
	"The technical UUID of the automation. Use get_automation (without automationId) to list automations and get their IDs.";

const STATUS_ID_DESC =
	"The technical UUID of a task status in this project. Use list_task_statuses to get status IDs.";

const MEMBER_ID_DESC =
	"The technical UUID of the project member (human or agent) to assign. Use list_project_members to get member IDs.";

const CONDITION_CONFIG_DESC =
	'For type "condition", use {branches: [{handle, label?, tree}]}. A tree is a comparison {field, operator, value?, field_key?, target?, match_mode?} or a group {op, children: [tree, ...]}. Use "and" or "or" with at least two children, "not" with exactly one. Do not mix group and comparison fields. Each branch allows 8 levels including the root and 50 comparisons. match_mode combines tasks for one comparison.';

const AutomationStatusEnum = z.enum(["draft", "active", "archived"]);
const NodeKindEnum = z.enum(["trigger", "condition", "action"]);

const TRIGGER_TYPES = [
	"status_changed",
	"task_created",
	"assignee_changed",
	"priority_changed",
	"tag_added",
	"field_changed",
	"comment_added",
	"link_added",
	"attachment_added",
	"child_changed",
	"due_date_reached",
	"predecessor_done",
	"cron",
	"api_trigger",
	"sprint_created",
	"sprint_started",
	"sprint_completed",
	"sprint_deleted",
];
const ACTION_TYPES = [
	"update_task",
	"create_task",
	"add_comment",
	"notify",
	"link_task",
	"trigger_ai_agent",
	"call_api",
	"wait",
	"update_sprint",
	"complete_sprint",
];

const NODE_TYPE_DESC = `Built-in trigger types: ${TRIGGER_TYPES.join(", ")}. Built-in action types: ${ACTION_TYPES.join(", ")}. A deterministic Condition node's type is always "condition" — an N-branch switch comparing task fields. One more built-in Condition type, "jev_condition", routes on a typed decision from Jev (an AI decision API) instead of a field comparison — its config.answer_type picks "choice" (pick one of several labeled outcomes), "score" (rate along an ordered scale) or "noul" (answer a yes/no question); see the config field below for its shape. A plugin may also contribute its own reverse-DNS-namespaced type (e.g. "com.acme.github.pr_status") — check the project's installed plugins if unsure what's available.`;

const NODE_CONFIG_DESC = `Type-specific config. Trigger: {field} for field_changed (one of sprint, due_date, start_date, title, story_points, reporter, task_type, parent_task, description, custom_fields), {status_id?} for child_changed (fires on the PARENT task when a subtask is created or enters that status; omit = any create/status change — pair it with a condition on target "children"), comment_added / link_added / attachment_added need no config (comments posted by automations do not count), {status_id?} for status_changed (omit = any status; ${STATUS_ID_DESC}), {tag?} for tag_added (omit = any tag), {due_date_offset_minutes?} for due_date_reached, {watched_task_ids, target_task_id?} for predecessor_done (fires once every watched task is done; watched_task_ids is required; target_task_id is the DIFFERENT task the graph then runs against, re-evaluated using its own current state — optional, see the note below), {cron_expression, target_task_id?} for cron (cron_expression is a standard 5-field cron expression evaluated in UTC, e.g. "*/15 * * * *" — required; target_task_id is the fixed task the graph runs against on every fire — optional, see the note below), {target_task_id?} for api_trigger (fires when an external caller POSTs to this node's webhook URL with a valid secret token; target_task_id is the fixed task the graph runs against on every call — optional, see the note below; the webhook secret itself can only be generated from the web UI, not via this tool), {sprint_id?} for sprint_created / sprint_started / sprint_completed / sprint_deleted (omit = any sprint; these triggers run with a sprint, not a task). Note on target_task_id: leave it unset if the trigger should only reach actions that don't need a task — call_api, trigger_ai_agent, wait, update_sprint and complete_sprint (call_api operates on static config; trigger_ai_agent fires a standalone message at the agent instead of assigning a task when there's none; wait only pauses; update_sprint/complete_sprint act on the sprint in context) — so a task-less cron/api_trigger/predecessor_done trigger may only connect to them (edge/node-update calls that would connect it to a condition or any other action are rejected). Action: {member_id, message?} for trigger_ai_agent (${MEMBER_ID_DESC} message is a free-text instruction for the agent; it is required when the upstream trigger has no target_task_id, since there's no task for the agent to fall back to), {update: {...}} for update_task — any of title, status_id, task_type_id, sprint_id, parent_task_id, description, importance, story_points, assignee_ids, reporter_id, custom_fields ({key: value}), start_date, due_date, tags; plus: tags_mode / assignees_mode ("set" = replace the whole list, the default; "add" = keep existing and add; "remove" = remove these and keep the rest), clear (a list of fields to empty: assignee_ids, tags, sprint_id, story_points, reporter_id, start_date, due_date, parent_task_id — an unset field is otherwise left untouched) and dynamic ({field: {source: "task"|"parent"|"now", field?, offset_days?}} to compute assignee_ids, reporter_id, sprint_id, importance, story_points, start_date, due_date, tags, task_type_id or status_id when the automation runs: copy it from the triggering task, from that task's parent, or — dates only — today, shifted by offset_days; "field" picks a different source field, e.g. assignee_ids from reporter_id; an empty source leaves the field unchanged; dynamic overrides the same field's fixed value). Titles, descriptions (plain text of each paragraph) and string custom-field values accept {{variable}} templates: {{task.title}}, {{task.due_date}}, {{task.start_date}}, {{task.reporter_id}}, {{parent.title}}, {{parent.id}}, {{event.*}}, {{automation.name}}. Also {comment: {text}} for add_comment (posts a comment authored by the automation; text is a template), {notify: {recipients?: ["assignees"|"reporter"|"parent_assignees"], member_ids?, message}} for notify (an in-app notification about the task; message is a template; needs at least one recipient; agents are skipped), {link: {type, to: {kind: "self"|"parent"|"other", other_task_id?}}} for link_task (type is blocks / is_blocked_by / relates_to / duplicates / is_duplicated_by, read from the target task's side; an existing link is left alone), {create: {title, ...any other optional task field: task_type_id, status_id, sprint_id, description (BlockNote JSON), importance, story_points, assignee_ids, reporter_id, custom_fields, start_date, due_date, tags, dynamic (as for update_task), link ("blocks"/"relates_to"/... links the new task to its parent)}} for create_task (creates a NEW task as a CHILD of the target task — the walked task by default; title is a template, e.g. "{{task.title}} - Review", where {{task.title}} is the walked task's title; it is skipped, not duplicated, when that parent already has a child with exactly the rendered title; the created task does not fire other automations), {method, url, headers?, body?} for call_api (method is one of GET/POST/PUT/PATCH/DELETE; url must be http(s); headers is a string→string map; body is sent verbatim — both method and url are required), {wait_minutes} for wait (pauses the run, then continues along its edges; required, must be greater than 0), {sprint_update: {name?, start_date?, end_date?, goal?, status?}} for update_sprint (status is planned / active / completed; dates are RFC 3339 timestamps; at least one field is required; the sprint is the one that triggered the run, or the walked task's sprint), {move_to_sprint_id?} for complete_sprint (where the sprint's unfinished tasks go; omit = backlog; completes the same sprint update_sprint would use). Every action except call_api, wait, update_sprint and complete_sprint (they reject a target) also accepts {target?} (see the target note below) to retarget itself onto a task other than the one the graph is walking — e.g. update_task with update {status_id} and target {kind: "children"} sets every child task's status instead of the walked task's own. ${CONDITION_CONFIG_DESC} Fields are status_id/task_type_id/importance/assignee_ids/tags/custom_field (custom_field also needs field_key; on a multi_select one, equals / not_equals compare a single option with the task's options)/title/story_points/sprint_id/parent_task_id/reporter_id/start_date/due_date/child_count (number of subtasks); a date value is an RFC 3339 timestamp or relative to now: "now", "now+3d", "now-1d" (due_date less_than "now" = overdue), operators are equals/not_equals/contains/greater_than/less_than/is_empty/is_not_empty; target retargets the leaf the same way an action's does (see below); match_mode ("any", the default, or "all") only matters when target resolves to more than one task — "any" passes if at least one resolved task satisfies the leaf, "all" requires every one to. Target shape (shared by every action's and condition leaf's {target}): {kind, other_task_id?} — kind is one of "self" (default; the task the graph is walking, i.e. omit target entirely for today's behavior), "parent", "children", "siblings" (the walked task's parent's OTHER children, excluding the walked task itself — use match_mode "all" for "all other subtasks are done"; a task with no parent has none), "blocks", "is_blocked_by", "relates_to", "duplicates", "is_duplicated_by" (the same five relation directions as the task's Linked Tasks section, minus self), or "other" (an explicit, otherwise-unrelated task — requires other_task_id). "children", "siblings" and the four link kinds can resolve to more than one task (e.g. several children, or several blocking tasks); a retargeted action then fans out, applying once per resolved task. A trigger with no target_task_id has no task to retarget FROM, so its downstream nodes may only use target "self"/omitted with call_api, trigger_ai_agent, wait, update_sprint or complete_sprint — anything else needs a task to resolve relative to. Jev condition (type "jev_condition"; needs Jev configured on this project and a task in context — the walked task's title/description/importance/tags/custom fields are sent as context): {answer_type, instructions, ...} where answer_type is one of: "choice" — also takes {options: {option_key: description, ...}, confidence_threshold?}; instructions is the question to ask, options maps each possible outcome to a description of when to pick it, and each option key becomes a valid edges.add sourceHandle (plus the shared "else" fallback, used below confidence_threshold, default 0.6, or if the Jev call fails). "score" — also takes {levels: [level_0_description, level_1_description, ...], confidence_threshold?}; levels is an ORDERED list of 2-10 levels from lowest to highest, and the valid sourceHandles are the level's numeric index as a string ("0", "1", ...) plus "else". "noul" — also takes {true_threshold?}; instructions is a yes/no statement, e.g. "The customer is asking for a refund.", and the valid sourceHandles are "true" (the noul answer is >= true_threshold, default 0.5) and "else" (no, or uncertain). Set answer_type before adding edges: which handles are valid depends on it.`;

// .strict() on every item schema below is deliberate: agents occasionally
// invent a plausible-but-wrong field name. Without .strict(), Zod silently
// drops the unrecognized key; with .strict(), the caller also gets an
// explicit "Unrecognized key(s)" issue naming the mistake.

const NodeSetInputSchema = z
	.object({
		id: z
			.string()
			.optional()
			.describe(
				"Omit to CREATE a new node (kind/type are then required). Pass an existing node's id to UPDATE its config/position instead (kind/type are ignored for an update — a node's kind/type can't change after creation).",
			),
		ref: z
			.string()
			.optional()
			.describe(
				"Only meaningful when creating a new node (id omitted): a label YOU choose for this node, so edges.add in this SAME call can reference it by ref before it has a real id yet.",
			),
		kind: NodeKindEnum.optional(),
		type: z.string().optional().describe(NODE_TYPE_DESC),
		config: z
			.record(z.string(), z.unknown())
			.optional()
			.describe(NODE_CONFIG_DESC),
		posX: z.number().optional(),
		posY: z.number().optional(),
	})
	.strict();

// Tool discovery uses these JSON schemas directly. The Zod descriptions
// above are not included in tools/list.
const nodeItemSchema = {
	type: "object",
	properties: {
		id: { type: "string" },
		ref: { type: "string" },
		kind: { type: "string", enum: NodeKindEnum.options },
		type: { type: "string", description: NODE_TYPE_DESC },
		config: {
			type: "object",
			description: NODE_CONFIG_DESC,
		},
		posX: { type: "number" },
		posY: { type: "number" },
	},
};

// Mirrors EdgeAddInputSchema for tools/list, which only sees JSON schemas.
const edgeItemSchema = {
	type: "object",
	properties: {
		source: {
			type: "string",
			description:
				"An existing node's id, or a ref assigned to a node created in the same call.",
		},
		sourceHandle: {
			type: "string",
			description:
				'Required when source is a Condition node: one of its branch handles, or "else". Omit for Trigger and Action sources.',
		},
		target: {
			type: "string",
			description:
				"An existing node's id, or a ref from the same call. Cannot be a Trigger node.",
		},
	},
	required: ["source", "target"],
};

const EdgeAddInputSchema = z
	.object({
		source: z
			.string()
			.describe(
				"Either an existing node's id, or a ref you assigned to a node being created in the SAME call's nodes.set list.",
			),
		sourceHandle: z
			.string()
			.optional()
			.describe(
				'Required when source is a Condition node: must match one of that node\'s declared branch handles, or the literal "else" for the fallback path. Must be omitted when source is a Trigger or Action node (they have exactly one outgoing path).',
			),
		target: z
			.string()
			.describe(
				"Either an existing node's id, or a ref you assigned to a node being created in the SAME call's nodes.set list. Cannot be a Trigger node (nothing can point into a trigger).",
			),
	})
	.strict();

const GetAutomationSchema = z.object({
	projectId: z.string(),
	automationId: z.string().optional(),
	status: AutomationStatusEnum.optional(),
	...pagingFields,
});

const CreateAutomationSchema = z.object({
	projectId: z.string(),
	name: z.string().trim().min(1),
	description: z.string().optional(),
	nodes: z.array(NodeSetInputSchema).optional(),
	edges: z.array(EdgeAddInputSchema).optional(),
	activate: z.boolean().optional(),
});

const UpdateAutomationSchema = z.object({
	projectId: z.string(),
	automationId: z.string(),
	name: z.string().trim().min(1).optional(),
	description: z.string().optional(),
	status: AutomationStatusEnum.optional(),
	nodes: z
		.object({
			set: z.array(NodeSetInputSchema).optional(),
			remove: z.array(z.string()).optional(),
		})
		.optional(),
	edges: z
		.object({
			add: z.array(EdgeAddInputSchema).optional(),
			remove: z.array(z.string()).optional(),
		})
		.optional(),
});

const DeleteAutomationSchema = z.object({
	projectId: z.string(),
	automationId: z.string(),
});

/**
 * Returns all automation MCP tools.
 */
export function getAutomationTools(): Tool[] {
	return [
		{
			name: "get_automation",
			description:
				"Get information about automations in a project. Pass automationId to fetch one automation's full graph: every node (Trigger/Condition/Action, with its type and config) and every edge (which node feeds which, and — for a Condition source — which branch). Omit automationId to list the automations in the project instead, one page at a time (optionally filtered by status; when more remain the reply gives a cursor to pass to the next call) — e.g. to find an automation's ID before fetching its graph.\n\n" +
				"An automation is a graph of three node kinds:\n" +
				"- Trigger: starts a run when a matching event occurs (a task's status/assignee/priority changes, a task is created, a tag is added, a due date is reached, or all of a set of watched tasks reach a 'done' status). A graph can have more than one trigger — any of them firing starts the same downstream chain.\n" +
				"- Condition: branches. Evaluates each declared branch's condition tree in order, short-circuiting nested groups, and follows the first one that matches, or the 'else' edge if none do.\n" +
				"- Action: mutates the task (assign, set status, set priority, add a tag, set a custom field, or hand off to an AI agent with a custom instruction), then continues along its own edge.\n\n" +
				"Every automation whose trigger matches an event runs independently — there's no cross-automation priority; if two automations could both act on the same event, put that decision inside one automation's Condition branches instead of splitting it across two automations.\n\n" +
				"Call this before editing an automation you didn't just create, so you know its current graph and node IDs — update_automation addresses existing nodes/edges by the IDs this tool returns.",
			inputSchema: {
				type: "object",
				properties: {
					projectId: { type: "string", description: PROJECT_ID_DESC },
					automationId: {
						type: "string",
						description: `Optional. ${AUTOMATION_ID_DESC} Omit to list all automations in the project instead of fetching one's graph.`,
					},
					status: {
						type: "string",
						enum: ["draft", "active", "archived"],
						description:
							"Optional filter by lifecycle status. Only used when automationId is omitted.",
					},
					...pagingProperties,
				},
				required: ["projectId"],
			},
		},
		{
			name: "create_automation",
			description:
				"Create a new automation, optionally building out its whole graph in one call: nodes (triggers/conditions/actions) and edges between them. Starts in 'draft' state — the engine ignores it until activated (pass activate: true once the graph is complete, or activate later via update_automation). Activating requires at least one Trigger node and at least one Action node, and the graph must remain acyclic.\n\n" +
				"Give each new node a `ref` (a label you choose) so edges in this SAME call can wire them together before they have real IDs — e.g. nodes: [{ref:'t1', kind:'trigger', type:'status_changed', config:{status_id:'...'}}, {ref:'a1', kind:'action', type:'update_task', config:{update:{assignee_ids:['...']}}}], edges: [{source:'t1', target:'a1'}]. The node-kind vocabulary and the config shape per type are in the `type` and `config` descriptions of the `nodes` items below; get_automation reads an existing automation's graph.\n\n" +
				"Each entry in nodes/edges is applied independently — one bad entry (e.g. an edge that would create a cycle) doesn't block the others; check the response for any 'failed' items. activate is only attempted if every requested item above succeeded.",
			inputSchema: {
				type: "object",
				properties: {
					projectId: { type: "string", description: PROJECT_ID_DESC },
					name: { type: "string", description: "Automation name." },
					description: {
						type: "string",
						description: "Optional description.",
					},
					nodes: {
						type: "array",
						items: nodeItemSchema,
						description:
							"Nodes to create. Each requires kind and type; config/posX/posY are optional. Assign a ref to reference this node from edges in the same call.",
					},
					edges: {
						type: "array",
						items: edgeItemSchema,
						description: "Links between the nodes above (by ref).",
					},
					activate: {
						type: "boolean",
						description:
							"If true, activate the automation immediately after building the graph above — only attempted if every item succeeded.",
					},
				},
				required: ["projectId", "name"],
			},
		},
		{
			name: "update_automation",
			description:
				"Update an automation: rename/describe it, change its lifecycle status, and/or edit its graph (nodes, edges) — all in one call. Use get_automation first to see the automation's current graph and node IDs.\n\n" +
				"Graph edits work whether the automation is 'draft' or 'active'. Only 'archived' locks the graph (delete or build a new one instead). Do not call this tool once per node; pass every node you're touching as one nodes.set array in a single call.\n\n" +
				"Pass status when you want a different lifecycle state: 'draft' to pause the engine while keeping the automation editable; 'active' to activate a currently-draft automation (requires at least one Trigger node and at least one Action node, and an acyclic graph); 'archived' to archive a currently-active one (archived automations can never be reverted — delete or build a new one instead).\n\n" +
				"nodes.set: pass id to update an existing node's config/position; omit id (and supply kind+type) to create a new node, optionally with a ref other edges.add entries in this same call can reference. nodes.remove deletes nodes by id (and their edges). edges.add creates new edges (source/target may be an id or a ref from nodes.set in this call); edges.remove deletes edges by id. Every item in every list is attempted independently — one item failing doesn't block its siblings.",
			inputSchema: {
				type: "object",
				properties: {
					projectId: { type: "string", description: PROJECT_ID_DESC },
					automationId: { type: "string", description: AUTOMATION_ID_DESC },
					name: { type: "string", description: "New name." },
					description: { type: "string", description: "New description." },
					status: {
						type: "string",
						enum: ["draft", "active", "archived"],
						description:
							"New lifecycle status. Activation is only attempted if every graph edit succeeds.",
					},
					nodes: {
						type: "object",
						description: "Add/update or remove nodes.",
						properties: {
							set: {
								type: "array",
								items: nodeItemSchema,
								description: "Nodes to create or update.",
							},
							remove: {
								type: "array",
								description: "Node IDs to remove.",
								items: { type: "string" },
							},
						},
					},
					edges: {
						type: "object",
						description: "Add or remove edges.",
						properties: {
							add: {
								type: "array",
								items: edgeItemSchema,
								description: "Edges to create.",
							},
							remove: {
								type: "array",
								description: "Edge IDs to remove.",
								items: { type: "string" },
							},
						},
					},
				},
				required: ["projectId", "automationId"],
			},
		},
		{
			name: "delete_automation",
			description: "Permanently delete an automation.",
			inputSchema: {
				type: "object",
				properties: {
					projectId: { type: "string", description: PROJECT_ID_DESC },
					automationId: { type: "string", description: AUTOMATION_ID_DESC },
				},
				required: ["projectId", "automationId"],
			},
		},
	];
}

function formatAutomation(automation: Automation): string {
	return (
		`- **${automation.name}** (status: ${automation.status})\n` +
		`  ID: ${automation.id}\n` +
		`  Description: ${automation.description || "(none)"}`
	);
}

function formatAutomationGraph(graph: AutomationGraph): string {
	const a = graph.automation;
	const nodes = graph.nodes || [];
	const edges = graph.edges || [];
	const lines = [
		`Automation '${a.name}' (status: ${a.status}, id: ${a.id})`,
		`${nodes.length} node(s), ${edges.length} edge(s):`,
		"",
	];
	for (const n of nodes) {
		lines.push(
			`- node ${n.id}: kind=${n.kind} type=${n.type} config=${JSON.stringify(n.config)} position=(${n.pos_x}, ${n.pos_y})`,
		);
	}
	for (const e of edges) {
		lines.push(
			`- edge ${e.id}: ${e.source_node_id}${e.source_handle ? ` [${e.source_handle}]` : ""} -> ${e.target_node_id}`,
		);
	}
	return lines.join("\n");
}

/** Resolves a node-set item's ref/id pairing after nodes.set has been applied. */
interface RefResolution {
	refToId: Map<string, string>;
}

async function applyNodeSet(
	client: PacaAPIAutomationClient,
	projectId: string,
	automationId: string,
	items: z.infer<typeof NodeSetInputSchema>[] | undefined,
): Promise<{ refToId: Map<string, string>; failures: string[] }> {
	const refToId = new Map<string, string>();
	const failures: string[] = [];
	for (const item of items ?? []) {
		try {
			if (item.id) {
				await client.updateAutomationNode(projectId, automationId, item.id, {
					config: item.config,
					pos_x: item.posX,
					pos_y: item.posY,
				});
				if (item.ref) refToId.set(item.ref, item.id);
			} else {
				if (!item.kind || !item.type) {
					failures.push(
						`node ${item.ref ?? "(no ref)"}: kind and type are required when creating a new node`,
					);
					continue;
				}
				const created = await client.addAutomationNode(
					projectId,
					automationId,
					{
						kind: item.kind,
						type: item.type,
						config: item.config ?? {},
						pos_x: item.posX ?? 0,
						pos_y: item.posY ?? 0,
					},
				);
				if (item.ref) refToId.set(item.ref, created.id);
			}
		} catch (err) {
			failures.push(
				`node ${item.ref ?? item.id ?? "(unknown)"}: ${err instanceof Error ? err.message : String(err)}`,
			);
		}
	}
	return { refToId, failures };
}

async function applyNodeRemovals(
	client: PacaAPIAutomationClient,
	projectId: string,
	automationId: string,
	ids: string[] | undefined,
): Promise<string[]> {
	const failures: string[] = [];
	for (const id of ids ?? []) {
		try {
			await client.removeAutomationNode(projectId, automationId, id);
		} catch (err) {
			failures.push(
				`node ${id}: ${err instanceof Error ? err.message : String(err)}`,
			);
		}
	}
	return failures;
}

async function applyEdgeAdds(
	client: PacaAPIAutomationClient,
	projectId: string,
	automationId: string,
	items: z.infer<typeof EdgeAddInputSchema>[] | undefined,
	resolution: RefResolution,
): Promise<string[]> {
	const failures: string[] = [];
	for (const item of items ?? []) {
		const sourceId = resolution.refToId.get(item.source) ?? item.source;
		const targetId = resolution.refToId.get(item.target) ?? item.target;
		try {
			await client.addAutomationEdge(projectId, automationId, {
				source_node_id: sourceId,
				source_handle: item.sourceHandle,
				target_node_id: targetId,
			});
		} catch (err) {
			failures.push(
				`edge ${item.source}->${item.target}: ${err instanceof Error ? err.message : String(err)}`,
			);
		}
	}
	return failures;
}

async function applyEdgeRemovals(
	client: PacaAPIAutomationClient,
	projectId: string,
	automationId: string,
	ids: string[] | undefined,
): Promise<string[]> {
	const failures: string[] = [];
	for (const id of ids ?? []) {
		try {
			await client.removeAutomationEdge(projectId, automationId, id);
		} catch (err) {
			failures.push(
				`edge ${id}: ${err instanceof Error ? err.message : String(err)}`,
			);
		}
	}
	return failures;
}

/**
 * Handles automation MCP tool calls.
 */
export async function handleAutomationTool(
	name: string,
	args: unknown,
	client: PacaAPIAutomationClient,
): Promise<{
	content: Array<{ type: "text"; text: string }>;
	isError?: boolean;
}> {
	try {
		switch (name) {
			case "get_automation": {
				const input = GetAutomationSchema.parse(args);
				if (input.automationId) {
					const graph = await client.getAutomation(
						input.projectId,
						input.automationId,
					);
					return {
						content: [{ type: "text", text: formatAutomationGraph(graph) }],
					};
				}
				const page = await client.listAutomations(input.projectId, {
					status: input.status,
					cursor: input.cursor,
					pageSize: input.pageSize,
				});
				const automations = page.items;
				if (automations.length === 0) {
					return {
						content: [
							{ type: "text", text: "No automations found in this project." },
						],
					};
				}
				return {
					content: [
						{
							type: "text",
							text: `${automations.map(formatAutomation).join("\n\n")}${moreNotice(page, "get_automation")}`,
						},
					],
				};
			}

			case "create_automation": {
				const input = CreateAutomationSchema.parse(args);
				const automation = await client.createAutomation(input.projectId, {
					name: input.name,
					description: input.description,
				});

				const { refToId, failures: nodeFailures } = await applyNodeSet(
					client,
					input.projectId,
					automation.id,
					input.nodes,
				);
				const edgeFailures = await applyEdgeAdds(
					client,
					input.projectId,
					automation.id,
					input.edges,
					{ refToId },
				);

				const allFailures = [...nodeFailures, ...edgeFailures];
				let activated = false;
				if (input.activate && allFailures.length === 0) {
					await client.activateAutomation(input.projectId, automation.id);
					activated = true;
				}

				const graph = await client.getAutomation(
					input.projectId,
					automation.id,
				);
				const lines = [formatAutomationGraph(graph)];
				if (activated) lines.push("\nActivated.");
				if (allFailures.length > 0) {
					lines.push(
						`\nSome items failed:\n${allFailures.map((f) => `- ${f}`).join("\n")}`,
					);
				}
				return { content: [{ type: "text", text: lines.join("\n") }] };
			}

			case "update_automation": {
				const input = UpdateAutomationSchema.parse(args);

				if (
					input.name !== undefined ||
					input.description !== undefined ||
					(input.status !== undefined && input.status === "draft")
				) {
					await client.updateAutomation(input.projectId, input.automationId, {
						name: input.name,
						description: input.description,
					});
				}
				if (input.status === "draft") {
					await client.revertAutomationToDraft(
						input.projectId,
						input.automationId,
					);
				}

				const { refToId, failures: nodeSetFailures } = await applyNodeSet(
					client,
					input.projectId,
					input.automationId,
					input.nodes?.set,
				);
				const nodeRemoveFailures = await applyNodeRemovals(
					client,
					input.projectId,
					input.automationId,
					input.nodes?.remove,
				);
				const edgeAddFailures = await applyEdgeAdds(
					client,
					input.projectId,
					input.automationId,
					input.edges?.add,
					{ refToId },
				);
				const edgeRemoveFailures = await applyEdgeRemovals(
					client,
					input.projectId,
					input.automationId,
					input.edges?.remove,
				);

				const allFailures = nodeSetFailures.concat(
					nodeRemoveFailures,
					edgeAddFailures,
					edgeRemoveFailures,
				);
				if (input.status === "active" && allFailures.length === 0) {
					await client.activateAutomation(input.projectId, input.automationId);
				} else if (input.status === "archived") {
					await client.archiveAutomation(input.projectId, input.automationId);
				}

				const graph = await client.getAutomation(
					input.projectId,
					input.automationId,
				);
				const lines = [formatAutomationGraph(graph)];
				if (allFailures.length > 0) {
					if (input.status === "active") {
						lines.push("\nActivation skipped because some graph edits failed.");
					}
					lines.push(
						`\nSome items failed:\n${allFailures.map((f) => `- ${f}`).join("\n")}`,
					);
				}
				return { content: [{ type: "text", text: lines.join("\n") }] };
			}

			case "delete_automation": {
				const input = DeleteAutomationSchema.parse(args);
				await client.deleteAutomation(input.projectId, input.automationId);
				return {
					content: [
						{ type: "text", text: `Automation ${input.automationId} deleted.` },
					],
				};
			}

			default:
				return {
					content: [{ type: "text", text: `Unknown automation tool: ${name}` }],
					isError: true,
				};
		}
	} catch (err) {
		return {
			content: [{ type: "text", text: formatToolError(err) }],
			isError: true,
		};
	}
}
