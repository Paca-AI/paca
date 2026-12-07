import { useInfiniteQuery, useQueries, useQuery } from "@tanstack/react-query";
import { ChevronDown, Copy, Plus, Search, Trash2, X } from "lucide-react";
import { useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import {
	getImportanceBucket,
	IMPORTANCE_BUCKET_VALUES,
	PRIORITY_LEVELS,
} from "@/components/projects/interactions/priority";
import { MemberSelect } from "@/components/shared/member-select";
import { SprintSelect } from "@/components/shared/sprint-select";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
	Dialog,
	DialogContent,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog";
import {
	DropdownMenu,
	DropdownMenuContent,
	DropdownMenuItem,
	DropdownMenuSeparator,
	DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
	Select,
	SelectContent,
	SelectItem,
	SelectTrigger,
	SelectValue,
} from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { useTaskPickerSearch } from "@/hooks/use-task-picker-search";
import {
	ACTION_TYPES,
	type ActionConfig,
	type AutomationNode,
	CHANGED_FIELDS,
	type ChangedField,
	CLEARABLE_FIELDS,
	CONDITION_NODE_TYPE,
	type ConditionBranch,
	type ConditionConfig,
	type ConditionField,
	type ConditionLeaf,
	type ConditionOperator,
	DEFAULT_JEV_CONFIDENCE_THRESHOLD,
	DEFAULT_JEV_NOUL_THRESHOLD,
	DYNAMIC_FIELD_SOURCES,
	type DynamicValue,
	generateWebhookToken,
	JEV_ANSWER_TYPES,
	JEV_CONDITION_NODE_TYPE,
	type JevAnswerType,
	type JevConditionConfig,
	LINK_TYPES,
	type LinkType,
	MULTI_VALUED_TARGET_KINDS,
	type NotifyRecipient,
	type PluginNodeConfigSchema,
	type PluginNodeConfigSchemaProperty,
	type TaskFieldUpdate,
	type TaskTarget,
	type TaskTargetKind,
	TRIGGER_TYPES,
	type TriggerConfig,
} from "@/lib/automation-api";
import { copyToClipboard } from "@/lib/clipboard";
import {
	type Task,
	taskQueryOptions,
	tasksPickerInfiniteQueryOptions,
} from "@/lib/interaction-api";
import { useMemberDirectory } from "@/lib/member-directory";
import type {
	CustomFieldDefinition,
	TaskStatus,
	TaskType,
} from "@/lib/project-api";
import { createLoadMoreScrollHandler } from "@/lib/scroll-pagination";

/** IANA zones the browser knows, offered as suggestions for a cron trigger's
 * time zone; the API validates whatever is typed. */
const TIME_ZONES: string[] =
	typeof Intl.supportedValuesOf === "function"
		? Intl.supportedValuesOf("timeZone")
		: [];

interface AutomationNodeConfigPanelProps {
	node: AutomationNode;
	projectId: string;
	automationId: string;
	statuses: TaskStatus[];
	customFields: CustomFieldDefinition[];
	taskTypes: TaskType[];
	canEdit: boolean;
	onSave: (config: Record<string, unknown>) => void;
	onClose: () => void;
	onRemove: () => void;
	saving?: boolean;
	/** Human-readable label for a plugin-contributed node type, from the
	 * plugin's own manifest — used instead of an i18n lookup when the
	 * node's type isn't one of the built-ins. */
	pluginLabel?: string;
	/** JSON Schema for a plugin-contributed node type's config, from the
	 * plugin's own manifest (plugin.json's
	 * automation.{triggers,conditions,actions}[].configSchema). When
	 * present with properties, drives SchemaConfigForm's UI-field
	 * rendering instead of GenericConfigForm's raw JSON textarea. */
	pluginConfigSchema?: PluginNodeConfigSchema;
}

function taskLabel(task: Task): string {
	return `#${task.task_number} ${task.title}`;
}

// <input type="date"> exchanges bare "YYYY-MM-DD" values, but every date
// leaving this form (start_date/due_date on a condition leaf or an
// update_task field) is stored as RFC 3339 — matching how dates travel
// everywhere else in this API (see compareTimePtr's doc comment in
// condition.go) and the same convention task-detail/property-field/
// helpers.ts's toISODate uses for the task detail page's own date editor.
function toDateInputValue(iso?: string): string {
	return iso ? iso.slice(0, 10) : "";
}
function fromDateInputValue(value: string): string {
	return value ? `${value}T00:00:00Z` : "";
}

// Field choices for a condition leaf's Select — matches the domain's Field
// enum in condition.go. Plugin-contributed conditions are their own
// standalone condition node type (see AutomationNodeConfigPanel's dispatch
// on node.type), not a leaf field choice here.
// Ordered to match how these fields read on the task itself — title first
// (what a task is), then status/type/assignee (classification & ownership),
// importance/story_points (planning), tags, reporter, sprint/epic
// (organization), the two dates, and custom_field last since it's the
// generic catch-all that needs a second field_key picker.
const CONDITION_FIELDS: ConditionField[] = [
	"title",
	"status_id",
	"task_type_id",
	"assignee_ids",
	"importance",
	"story_points",
	"tags",
	"reporter_id",
	"sprint_id",
	"parent_task_id",
	"start_date",
	"due_date",
	"child_count",
	"custom_field",
	"sprint_name",
	"sprint_status",
	"sprint_goal",
	"sprint_start_date",
	"sprint_end_date",
];

// SPRINT_CONDITION_FIELDS evaluate against the walk's current sprint (set
// directly by a sprint_* trigger, or resolved via a task's own sprint_id)
// rather than the task — mirrors IsSprintField in domain/automation/condition.go.
const SPRINT_CONDITION_FIELDS: ConditionField[] = [
	"sprint_name",
	"sprint_status",
	"sprint_goal",
	"sprint_start_date",
	"sprint_end_date",
];

// Mirrors validOperatorsByField in domain/automation/condition.go exactly —
// keep the two in sync.
const OPERATORS_BY_FIELD: Record<ConditionField, ConditionOperator[]> = {
	status_id: ["equals", "not_equals", "is_empty", "is_not_empty"],
	task_type_id: ["equals", "not_equals", "is_empty", "is_not_empty"],
	importance: ["equals", "not_equals", "greater_than", "less_than"],
	assignee_ids: ["contains", "not_equals", "is_empty", "is_not_empty"],
	tags: ["contains", "not_equals", "is_empty", "is_not_empty"],
	custom_field: [
		"equals",
		"not_equals",
		"is_empty",
		"is_not_empty",
		"greater_than",
		"less_than",
	],
	title: ["equals", "not_equals", "contains", "is_empty", "is_not_empty"],
	story_points: [
		"equals",
		"not_equals",
		"greater_than",
		"less_than",
		"is_empty",
		"is_not_empty",
	],
	sprint_id: ["equals", "not_equals", "is_empty", "is_not_empty"],
	parent_task_id: ["equals", "not_equals", "is_empty", "is_not_empty"],
	child_count: ["equals", "not_equals", "greater_than", "less_than"],
	reporter_id: ["equals", "not_equals", "is_empty", "is_not_empty"],
	start_date: [
		"equals",
		"not_equals",
		"greater_than",
		"less_than",
		"is_empty",
		"is_not_empty",
	],
	due_date: [
		"equals",
		"not_equals",
		"greater_than",
		"less_than",
		"is_empty",
		"is_not_empty",
	],
	sprint_name: ["equals", "not_equals", "contains", "is_empty", "is_not_empty"],
	sprint_status: ["equals", "not_equals"],
	sprint_goal: ["equals", "not_equals", "contains", "is_empty", "is_not_empty"],
	sprint_start_date: [
		"equals",
		"not_equals",
		"greater_than",
		"less_than",
		"is_empty",
		"is_not_empty",
	],
	sprint_end_date: [
		"equals",
		"not_equals",
		"greater_than",
		"less_than",
		"is_empty",
		"is_not_empty",
	],
};

// UpdatableField enumerates every TaskFieldUpdate key with an editor in
// this form — the same set the "add field" picker offers. Ordered to match
// CONDITION_FIELDS above for a consistent field-picking experience across
// conditions and actions.
type UpdatableField = Exclude<
	keyof TaskFieldUpdate,
	"tags_mode" | "assignees_mode" | "clear" | "dynamic"
>;

// How a field row applies its value. "set" is the plain fixed value (for the
// tags / assignee lists it replaces the whole list); add / remove edit the
// list in place; clear empties the field; task / parent / now compute the
// value when the automation runs (see DynamicValue).
type FieldOp = "set" | "add" | "remove" | "clear" | "task" | "parent" | "now";

const DATE_FIELDS: UpdatableField[] = ["start_date", "due_date"];

function fieldOpsFor(key: UpdatableField, isCreate: boolean): FieldOp[] {
	const ops: FieldOp[] = ["set"];
	if (!isCreate && (key === "tags" || key === "assignee_ids")) {
		ops.push("add", "remove");
	}
	if (!isCreate && (CLEARABLE_FIELDS as readonly string[]).includes(key)) {
		ops.push("clear");
	}
	if (DYNAMIC_FIELD_SOURCES[key]) {
		ops.push("task", "parent");
		if (DATE_FIELDS.includes(key)) ops.push("now");
	}
	return ops;
}

interface ParsedFieldConfig {
	fields: TaskFieldUpdate;
	enabled: Set<UpdatableField>;
	ops: Partial<Record<UpdatableField, FieldOp>>;
	dyn: Partial<Record<UpdatableField, DynamicValue>>;
}

// Splits a stored update_task / create_task config into the editor's state:
// the fixed values, which fields have a row, and each row's operation.
function parseFieldConfig(
	cfg: (TaskFieldUpdate & { link?: unknown }) | undefined,
	isCreate: boolean,
): ParsedFieldConfig {
	const { clear, dynamic, tags_mode, assignees_mode, link, ...fixed } =
		cfg ?? {};
	void link;
	const fields = fixed as TaskFieldUpdate;
	const enabled = new Set<UpdatableField>(
		(Object.keys(fields) as UpdatableField[]).filter(
			(k) => fields[k] !== undefined,
		),
	);
	const ops: ParsedFieldConfig["ops"] = {};
	const dyn: ParsedFieldConfig["dyn"] = {};
	for (const f of clear ?? []) {
		enabled.add(f as UpdatableField);
		ops[f as UpdatableField] = "clear";
	}
	for (const [f, dv] of Object.entries(dynamic ?? {})) {
		enabled.add(f as UpdatableField);
		ops[f as UpdatableField] = dv.source;
		dyn[f as UpdatableField] = dv;
	}
	if (tags_mode && tags_mode !== "set") ops.tags = tags_mode;
	if (assignees_mode && assignees_mode !== "set") {
		ops.assignee_ids = assignees_mode;
	}
	if (isCreate) enabled.add("title");
	return { fields, enabled, ops, dyn };
}

// The inverse of parseFieldConfig: the config to store for the rows the user
// has added.
function buildFieldConfig(
	state: ParsedFieldConfig,
	order: UpdatableField[],
): TaskFieldUpdate {
	const out: TaskFieldUpdate = {};
	const clear: string[] = [];
	const dynamic: Record<string, DynamicValue> = {};
	for (const key of order) {
		if (!state.enabled.has(key)) continue;
		const op = state.ops[key] ?? "set";
		if (op === "clear") {
			clear.push(key);
		} else if (op === "task" || op === "parent" || op === "now") {
			const dv: DynamicValue = { source: op };
			const d = state.dyn[key];
			if (d?.field && d.field !== key && op !== "now") dv.field = d.field;
			if (d?.offset_days) dv.offset_days = d.offset_days;
			dynamic[key] = dv;
		} else {
			// biome-ignore lint/suspicious/noExplicitAny: TaskFieldUpdate values are heterogeneous per key
			(out as any)[key] = state.fields[key];
			if (key === "tags" && op !== "set") out.tags_mode = op;
			if (key === "assignee_ids" && op !== "set") out.assignees_mode = op;
		}
	}
	if (clear.length > 0) out.clear = clear;
	if (Object.keys(dynamic).length > 0) out.dynamic = dynamic;
	return out;
}

// True once a row has something to save: a value for a "set"/"add"/"remove"
// row, or just the operation for clear / dynamic ones.
function fieldRowComplete(state: ParsedFieldConfig, key: UpdatableField) {
	const op = state.ops[key] ?? "set";
	if (op !== "set" && op !== "add" && op !== "remove") return true;
	const v = state.fields[key];
	if (Array.isArray(v)) return v.length > 0;
	return v !== undefined && v !== "";
}
const FIELD_UPDATE_ORDER: UpdatableField[] = [
	"title",
	"status_id",
	"task_type_id",
	"assignee_ids",
	"importance",
	"story_points",
	"tags",
	"reporter_id",
	"sprint_id",
	"parent_task_id",
	"start_date",
	"due_date",
	"description",
	"custom_fields",
];

// create_task offers every update_task field except parent_task_id (the new
// task's parent is always the target).
const CREATE_FIELD_ORDER: UpdatableField[] = FIELD_UPDATE_ORDER.filter(
	(k) => k !== "parent_task_id",
);

// The description is stored as BlockNote JSON (one paragraph block per line);
// the editor here is plain text, so convert both ways.
function plainTextToBlocks(text: string): unknown[] | undefined {
	if (text.trim() === "") return undefined;
	return text.split("\n").map((line) => ({
		type: "paragraph",
		content: line ? [{ type: "text", text: line, styles: {} }] : [],
	}));
}

function blocksToPlainText(blocks: unknown): string {
	if (!Array.isArray(blocks)) return "";
	return blocks
		.map((b) => {
			const content = (b as { content?: unknown }).content;
			return Array.isArray(content)
				? content.map((c) => (c as { text?: string }).text ?? "").join("")
				: "";
		})
		.join("\n");
}

export function AutomationNodeConfigPanel({
	node,
	projectId,
	automationId,
	statuses,
	customFields,
	taskTypes,
	canEdit,
	onSave,
	onClose,
	onRemove,
	saving,
	pluginLabel,
	pluginConfigSchema,
}: AutomationNodeConfigPanelProps) {
	const { t } = useTranslation("projects");
	const [removeOpen, setRemoveOpen] = useState(false);

	const isBuiltinTrigger = (TRIGGER_TYPES as readonly string[]).includes(
		node.type,
	);
	const isBuiltinAction = (ACTION_TYPES as readonly string[]).includes(
		node.type,
	);
	const isBuiltinCondition = node.type === CONDITION_NODE_TYPE;
	const isJevCondition = node.type === JEV_CONDITION_NODE_TYPE;

	if (node.kind === "trigger") {
		return (
			<Panel
				title={
					isBuiltinTrigger
						? t(
								`automation.triggerTypes.${node.type as (typeof TRIGGER_TYPES)[number]}`,
							)
						: (pluginLabel ?? node.type)
				}
				kind="trigger"
				canEdit={canEdit}
				onClose={onClose}
				onRemoveClick={() => setRemoveOpen(true)}
			>
				{isBuiltinTrigger ? (
					<TriggerConfigForm
						type={node.type}
						config={node.config as TriggerConfig}
						projectId={projectId}
						automationId={automationId}
						nodeId={node.id}
						statuses={statuses}
						canEdit={canEdit}
						onSave={onSave}
						saving={saving}
					/>
				) : pluginConfigSchema?.properties &&
					Object.keys(pluginConfigSchema.properties).length > 0 ? (
					<SchemaConfigForm
						schema={pluginConfigSchema}
						config={node.config}
						projectId={projectId}
						nodeKind="trigger"
						canEdit={canEdit}
						onSave={onSave}
						saving={saving}
					/>
				) : (
					<PluginTriggerNoConfigNotice />
				)}
				<RemoveDialog
					open={removeOpen}
					onOpenChange={setRemoveOpen}
					onConfirm={onRemove}
				/>
			</Panel>
		);
	}

	if (node.kind === "condition") {
		return (
			<Panel
				title={
					isBuiltinCondition
						? t("automation.nodeKind.condition")
						: isJevCondition
							? t("automation.conditionTypes.jev_condition")
							: (pluginLabel ?? node.type)
				}
				kind="condition"
				canEdit={canEdit}
				onClose={onClose}
				onRemoveClick={() => setRemoveOpen(true)}
			>
				{isBuiltinCondition ? (
					<ConditionConfigForm
						config={node.config as unknown as ConditionConfig}
						projectId={projectId}
						statuses={statuses}
						customFields={customFields}
						taskTypes={taskTypes}
						canEdit={canEdit}
						onSave={onSave}
						saving={saving}
					/>
				) : isJevCondition ? (
					<JevConditionConfigForm
						config={node.config as JevConditionConfig}
						canEdit={canEdit}
						onSave={onSave}
						saving={saving}
					/>
				) : pluginConfigSchema?.properties &&
					Object.keys(pluginConfigSchema.properties).length > 0 ? (
					<SchemaConfigForm
						schema={pluginConfigSchema}
						config={node.config}
						projectId={projectId}
						nodeKind="condition"
						canEdit={canEdit}
						onSave={onSave}
						saving={saving}
					/>
				) : pluginConfigSchema ? (
					<NodeNoConfigNotice />
				) : (
					<GenericConfigForm
						config={node.config}
						canEdit={canEdit}
						onSave={onSave}
						saving={saving}
					/>
				)}
				<RemoveDialog
					open={removeOpen}
					onOpenChange={setRemoveOpen}
					onConfirm={onRemove}
				/>
			</Panel>
		);
	}

	return (
		<Panel
			title={
				isBuiltinAction
					? t(
							`automation.actionTypes.${node.type as (typeof ACTION_TYPES)[number]}`,
						)
					: (pluginLabel ?? node.type)
			}
			kind="action"
			canEdit={canEdit}
			onClose={onClose}
			onRemoveClick={() => setRemoveOpen(true)}
		>
			{isBuiltinAction ? (
				<ActionConfigForm
					type={node.type}
					config={node.config as ActionConfig}
					projectId={projectId}
					statuses={statuses}
					customFields={customFields}
					taskTypes={taskTypes}
					canEdit={canEdit}
					onSave={onSave}
					saving={saving}
				/>
			) : pluginConfigSchema?.properties &&
				Object.keys(pluginConfigSchema.properties).length > 0 ? (
				<SchemaConfigForm
					schema={pluginConfigSchema}
					config={node.config}
					projectId={projectId}
					nodeKind="action"
					canEdit={canEdit}
					onSave={onSave}
					saving={saving}
				/>
			) : pluginConfigSchema ? (
				<NodeNoConfigNotice />
			) : (
				<GenericConfigForm
					config={node.config}
					canEdit={canEdit}
					onSave={onSave}
					saving={saving}
				/>
			)}
			<RemoveDialog
				open={removeOpen}
				onOpenChange={setRemoveOpen}
				onConfirm={onRemove}
			/>
		</Panel>
	);
}

// SchemaConfigForm renders real UI fields (text/number inputs, dropdowns,
// textareas, date pickers, member pickers) for a plugin-contributed node's
// config, driven by the JSON Schema the plugin declares at plugin.json's
// automation.{triggers,conditions,actions}[].configSchema. This is the
// primary editor for any plugin node that declares a configSchema with
// properties — GenericConfigForm's raw JSON textarea remains only as a
// fallback for plugin nodes that declare no schema at all (or one with no
// properties), so an older/minimal plugin never loses the ability to be
// configured.
//
// Condition and action nodes also get the same "applies to" target picker
// the built-in condition leaf/action forms have (TaskTargetSelector, plus
// MatchModeSelector for a condition whose target can resolve to more than
// one task) — stored as config.target/config.match_mode alongside the
// plugin's own declared fields, the same JSON shape ConditionLeaf/
// ActionConfig already use, so the engine picks it up with no
// plugin-specific handling required. Triggers don't get one: a
// plugin-contributed trigger fires from whatever task its own eventTopic
// payload names, not something a user can retarget from the canvas.
function SchemaConfigForm({
	schema,
	config,
	projectId,
	nodeKind,
	canEdit,
	onSave,
	saving,
}: {
	schema: PluginNodeConfigSchema;
	config: Record<string, unknown>;
	projectId: string;
	nodeKind: "trigger" | "condition" | "action";
	canEdit: boolean;
	onSave: (config: Record<string, unknown>) => void;
	saving?: boolean;
}) {
	const { t } = useTranslation("projects");
	const properties = schema.properties ?? {};
	const required = useMemo(() => new Set(schema.required ?? []), [schema]);
	const fieldNames = Object.keys(properties);
	const showTarget = nodeKind !== "trigger";

	const [values, setValues] = useState<Record<string, string | boolean>>(() => {
		const initial: Record<string, string | boolean> = {};
		for (const name of fieldNames) {
			const prop = properties[name];
			const raw = config[name];
			if (prop.type === "boolean") {
				initial[name] =
					typeof raw === "boolean" ? raw : Boolean(prop.default ?? false);
			} else {
				initial[name] =
					raw != null
						? String(raw)
						: prop.default != null
							? String(prop.default)
							: "";
			}
		}
		return initial;
	});
	const [target, setTarget] = useState<TaskTarget | undefined>(
		config.target as TaskTarget | undefined,
	);
	const [matchMode, setMatchMode] = useState<"any" | "all" | undefined>(
		config.match_mode as "any" | "all" | undefined,
	);

	function setField(name: string, value: string | boolean) {
		setValues((prev) => ({ ...prev, [name]: value }));
	}

	const missingRequired = fieldNames.some((name) => {
		if (!required.has(name)) return false;
		const prop = properties[name];
		if (prop.type === "boolean") return false;
		return !String(values[name] ?? "").trim();
	});

	function buildConfig(): Record<string, unknown> {
		const out: Record<string, unknown> = {};
		for (const name of fieldNames) {
			const prop = properties[name];
			const raw = values[name];
			if (prop.type === "boolean") {
				out[name] = Boolean(raw);
				continue;
			}
			const strVal = String(raw ?? "").trim();
			if (!strVal) {
				if (required.has(name)) out[name] = strVal;
				continue;
			}
			if (prop.type === "integer" || prop.type === "number") {
				const num = Number(strVal);
				out[name] = Number.isFinite(num) ? num : strVal;
			} else {
				out[name] = strVal;
			}
		}
		if (showTarget) {
			out.target = target;
			if (nodeKind === "condition") out.match_mode = matchMode;
		}
		return out;
	}

	if (fieldNames.length === 0 && !showTarget) {
		return (
			<GenericConfigForm
				config={config}
				canEdit={canEdit}
				onSave={onSave}
				saving={saving}
			/>
		);
	}

	return (
		<div className="space-y-3">
			<SchemaFields
				projectId={projectId}
				properties={properties}
				required={required}
				values={values}
				setField={setField}
				canEdit={canEdit}
			/>
			{showTarget && (
				<div className="space-y-1">
					<Label className="text-[10px] text-muted-foreground">
						{t("automation.nodeConfig.target.label")}
					</Label>
					<TaskTargetSelector
						projectId={projectId}
						target={target}
						onChange={setTarget}
						canEdit={canEdit}
					/>
					{nodeKind === "condition" &&
						target &&
						MULTI_VALUED_TARGET_KINDS.includes(target.kind) && (
							<MatchModeSelector
								value={matchMode}
								onChange={setMatchMode}
								canEdit={canEdit}
							/>
						)}
				</div>
			)}
			{canEdit && (
				<SaveButton
					saving={saving}
					disabled={missingRequired}
					onClick={() => onSave(buildConfig())}
				/>
			)}
		</div>
	);
}

// SchemaFields renders one input per JSON-Schema property — shared by
// SchemaConfigForm and GenericConfigForm's schema-aware sibling for any
// plugin-contributed node (trigger, condition, or action), so both stay in
// sync with configSchema's supported shapes (boolean/enum/textarea/date/
// member/number/text) automatically.
function SchemaFields({
	projectId,
	properties,
	required,
	values,
	setField,
	canEdit,
}: {
	projectId: string;
	properties: Record<string, PluginNodeConfigSchemaProperty>;
	required: Set<string>;
	values: Record<string, string | boolean>;
	setField: (name: string, value: string | boolean) => void;
	canEdit: boolean;
}) {
	const fieldNames = Object.keys(properties);
	return (
		<>
			{fieldNames.map((name) => {
				const prop = properties[name];
				const label = prop.title ?? name;
				const isRequired = required.has(name);
				const value = values[name];

				if (prop.type === "boolean") {
					return (
						<div key={name} className="flex items-center justify-between gap-2">
							<Label>{label}</Label>
							<Switch
								checked={Boolean(value)}
								onCheckedChange={(checked) => setField(name, checked)}
								disabled={!canEdit}
							/>
						</div>
					);
				}

				if (prop.format === "member") {
					return (
						<div key={name} className="space-y-1.5">
							<Label>
								{label}
								{isRequired && <span className="text-destructive"> *</span>}
							</Label>
							<MemberSelect
								projectId={projectId}
								value={typeof value === "string" ? value : ""}
								onChange={(v) => setField(name, v)}
								disabled={!canEdit}
							/>
						</div>
					);
				}

				if (prop.enum && prop.enum.length > 0) {
					return (
						<div key={name} className="space-y-1.5">
							<Label>
								{label}
								{isRequired && <span className="text-destructive"> *</span>}
							</Label>
							<Select
								value={String(value ?? "")}
								onValueChange={(v) => v && setField(name, v)}
								disabled={!canEdit}
							>
								<SelectTrigger className="w-full">
									<SelectValue>{String(value ?? "")}</SelectValue>
								</SelectTrigger>
								<SelectContent>
									{prop.enum.map((option: string) => (
										<SelectItem key={option} value={option}>
											{option}
										</SelectItem>
									))}
								</SelectContent>
							</Select>
						</div>
					);
				}

				if (prop.format === "textarea") {
					return (
						<div key={name} className="space-y-1.5">
							<Label>
								{label}
								{isRequired && <span className="text-destructive"> *</span>}
							</Label>
							<Textarea
								value={String(value ?? "")}
								onChange={(e) => setField(name, e.target.value)}
								rows={4}
								disabled={!canEdit}
							/>
						</div>
					);
				}

				const inputType =
					prop.format === "date"
						? "date"
						: prop.type === "integer" || prop.type === "number"
							? "number"
							: "text";

				return (
					<div key={name} className="space-y-1.5">
						<Label>
							{label}
							{isRequired && <span className="text-destructive"> *</span>}
						</Label>
						<Input
							type={inputType}
							value={String(value ?? "")}
							onChange={(e) => setField(name, e.target.value)}
							min={prop.minimum}
							disabled={!canEdit}
						/>
					</div>
				);
			})}
		</>
	);
}

// PluginTriggerNoConfigNotice replaces GenericConfigForm's raw-JSON editor
// for a plugin-contributed trigger that declares no configSchema (or one
// with no properties). Unlike a condition or action, a trigger's config is
// never read by the automation engine at all — it matches purely on the
// manifest's declared eventTopic (see AutomationNodeManifest.EventTopic and
// validateTriggerConfig's plugin-trigger branch in the core's
// domain/plugin/entity.go and service/automation/automation_service.go). A
// plugin wanting per-instance filtering contributes a Condition node
// instead, placed right after the trigger in the graph — so offering a JSON
// editor here would just invite the user to configure something that can
// never take effect. Mirrors the "no config fields" message
// TriggerConfigForm shows for the built-in task_created/assignee_changed/
// priority_changed triggers.
function PluginTriggerNoConfigNotice() {
	const { t } = useTranslation("projects");
	return (
		<p className="text-xs text-muted-foreground">
			{t("automation.nodeConfig.trigger.noConfigNeeded")}
		</p>
	);
}

// A plugin/Git condition or action that declares a configSchema with no
// fields (Close/Reopen Pull Request, ...) has nothing to configure — say so
// instead of offering the raw JSON editor, which is only for nodes that
// declare no schema at all.
function NodeNoConfigNotice() {
	const { t } = useTranslation("projects");
	return (
		<p className="text-xs text-muted-foreground">
			{t("automation.nodeConfig.noConfigNeeded")}
		</p>
	);
}

// GenericConfigForm is the fallback config editor for a plugin-contributed
// condition or action node type that declares no configSchema (or one with
// no properties): a raw JSON editor. Any plugin node with a real
// configSchema renders through SchemaConfigForm above instead — this
// remains reachable only so an older or minimal plugin never loses the
// ability to be configured at all. Not used for triggers — see
// PluginTriggerNoConfigNotice above.
function GenericConfigForm({
	config,
	canEdit,
	onSave,
	saving,
}: {
	config: Record<string, unknown>;
	canEdit: boolean;
	onSave: (config: Record<string, unknown>) => void;
	saving?: boolean;
}) {
	const { t } = useTranslation("projects");
	const [text, setText] = useState(() => JSON.stringify(config, null, 2));
	const [parseError, setParseError] = useState<string | null>(null);

	return (
		<div className="space-y-2">
			<Textarea
				value={text}
				onChange={(e) => setText(e.target.value)}
				rows={10}
				className="font-mono text-xs"
				disabled={!canEdit}
			/>
			{parseError && <p className="text-xs text-destructive">{parseError}</p>}
			{canEdit && (
				<SaveButton
					saving={saving}
					onClick={() => {
						try {
							const parsed = JSON.parse(text);
							setParseError(null);
							onSave(parsed);
						} catch {
							setParseError("Invalid JSON");
						}
					}}
				/>
			)}
			<p className="text-xs text-muted-foreground">
				{t("automation.nodeConfig.genericFormHint")}
			</p>
		</div>
	);
}

const NODE_KIND_LABEL_KEY = {
	trigger: "automation.nodeKind.trigger",
	condition: "automation.nodeKind.condition",
	action: "automation.nodeKind.action",
} as const;

function Panel({
	title,
	kind,
	canEdit,
	onClose,
	onRemoveClick,
	children,
}: {
	title: string;
	kind: keyof typeof NODE_KIND_LABEL_KEY;
	canEdit: boolean;
	onClose: () => void;
	onRemoveClick: () => void;
	children: React.ReactNode;
}) {
	const { t } = useTranslation("projects");
	return (
		// Absolute overlay below `lg`, since the canvas has no room to spare
		// beside a fixed-width panel at phone/tablet widths — the panel's
		// `relative` positioning context is the wrapping div in
		// automation/$automationId.tsx.
		<div className="absolute inset-y-0 right-0 z-20 flex h-full w-[88vw] max-w-80 shrink-0 flex-col border-l border-border/60 bg-card shadow-xl lg:static lg:z-auto lg:w-80 lg:shadow-none">
			<div className="flex items-center justify-between border-b border-border/60 px-4 py-3">
				<div>
					<div className="text-[10px] font-mono uppercase tracking-wide text-muted-foreground">
						{t(NODE_KIND_LABEL_KEY[kind])}
					</div>
					<div className="text-sm font-semibold">{title}</div>
				</div>
				<button
					type="button"
					onClick={onClose}
					className="text-muted-foreground hover:text-foreground"
				>
					<X className="size-4" />
				</button>
			</div>
			<div className="flex-1 overflow-y-auto px-4 py-4 space-y-4">
				{children}
			</div>
			{canEdit && (
				<div className="border-t border-border/60 px-4 py-3">
					<Button
						variant="outline"
						size="sm"
						className="w-full gap-1.5 text-destructive hover:text-destructive"
						onClick={onRemoveClick}
					>
						<Trash2 className="size-3.5" />
						{t("automation.nodeConfig.remove")}
					</Button>
				</div>
			)}
		</div>
	);
}

function RemoveDialog({
	open,
	onOpenChange,
	onConfirm,
}: {
	open: boolean;
	onOpenChange: (open: boolean) => void;
	onConfirm: () => void;
}) {
	const { t } = useTranslation("projects");
	return (
		<Dialog open={open} onOpenChange={onOpenChange}>
			<DialogContent>
				<DialogHeader>
					<DialogTitle>
						{t("automation.nodeConfig.removeConfirmTitle")}
					</DialogTitle>
				</DialogHeader>
				<p className="text-sm text-muted-foreground">
					{t("automation.nodeConfig.removeConfirmBody")}
				</p>
				<DialogFooter>
					<Button variant="outline" onClick={() => onOpenChange(false)}>
						{t("automation.nodeConfig.cancel")}
					</Button>
					<Button
						variant="destructive"
						onClick={() => {
							onConfirm();
							onOpenChange(false);
						}}
					>
						{t("automation.nodeConfig.removeConfirmAction")}
					</Button>
				</DialogFooter>
			</DialogContent>
		</Dialog>
	);
}

// ── Trigger config form ──────────────────────────────────────────────────────

function TriggerConfigForm({
	type,
	config,
	projectId,
	automationId,
	nodeId,
	statuses,
	canEdit,
	onSave,
	saving,
}: {
	type: string;
	config: TriggerConfig;
	projectId: string;
	automationId: string;
	nodeId: string;
	statuses: TaskStatus[];
	canEdit: boolean;
	onSave: (config: Record<string, unknown>) => void;
	saving?: boolean;
}) {
	const { t } = useTranslation("projects");
	const [statusId, setStatusId] = useState(config.status_id ?? "");
	const [tag, setTag] = useState(config.tag ?? "");
	const [watchedField, setWatchedField] = useState<string>(config.field ?? "");
	const [offset, setOffset] = useState(
		config.due_date_offset_minutes?.toString() ?? "0",
	);
	const [watchedTaskIds, setWatchedTaskIds] = useState<string[]>(
		config.watched_task_ids ?? [],
	);
	const [targetTaskId, setTargetTaskId] = useState(config.target_task_id ?? "");
	const [cronExpression, setCronExpression] = useState(
		config.cron_expression ?? "",
	);
	const [cronTimezone, setCronTimezone] = useState(config.timezone ?? "");
	// predecessor_done's watched tasks are added through TargetTaskPicker (a
	// searched, paged list); only the already-watched ones are loaded, by id,
	// to label their badges.
	const watchedQueries = useQueries({
		queries: watchedTaskIds.map((id) => ({
			...taskQueryOptions(projectId, id),
			enabled: type === "predecessor_done",
		})),
	});

	if (type === "field_changed") {
		return (
			<div className="space-y-3">
				<div className="space-y-1.5">
					<Label>{t("automation.nodeConfig.trigger.fieldLabel")}</Label>
					<Select
						value={watchedField}
						onValueChange={(v) => setWatchedField(v ?? "")}
						disabled={!canEdit}
					>
						<SelectTrigger className="w-full">
							<SelectValue
								placeholder={t(
									"automation.nodeConfig.trigger.fieldPlaceholder",
								)}
							>
								{watchedField
									? t(
											`automation.nodeConfig.trigger.changedFields.${watchedField as ChangedField}`,
										)
									: undefined}
							</SelectValue>
						</SelectTrigger>
						<SelectContent>
							{CHANGED_FIELDS.map((f) => (
								<SelectItem key={f} value={f}>
									{t(`automation.nodeConfig.trigger.changedFields.${f}`)}
								</SelectItem>
							))}
						</SelectContent>
					</Select>
					<p className="text-xs text-muted-foreground">
						{t("automation.nodeConfig.trigger.fieldChangedHint")}
					</p>
				</div>
				{canEdit && (
					<SaveButton
						saving={saving}
						disabled={!watchedField}
						onClick={() => onSave({ field: watchedField })}
					/>
				)}
			</div>
		);
	}

	if (type === "status_changed" || type === "child_changed") {
		return (
			<div className="space-y-3">
				{type === "child_changed" && (
					<p className="text-xs text-muted-foreground">
						{t("automation.nodeConfig.trigger.childChangedHint")}
					</p>
				)}
				<div className="space-y-1.5">
					<Label>
						{t(
							type === "child_changed"
								? "automation.nodeConfig.trigger.childStatusLabel"
								: "automation.nodeConfig.trigger.statusLabel",
						)}
					</Label>
					<Select
						value={statusId || "__any__"}
						onValueChange={(v) => setStatusId(!v || v === "__any__" ? "" : v)}
						disabled={!canEdit}
					>
						<SelectTrigger className="w-full">
							<SelectValue>
								{statusId
									? statuses.find((s) => s.id === statusId)?.name
									: t("automation.nodeConfig.trigger.anyStatus")}
							</SelectValue>
						</SelectTrigger>
						<SelectContent>
							<SelectItem value="__any__">
								{t("automation.nodeConfig.trigger.anyStatus")}
							</SelectItem>
							{statuses.map((s) => (
								<SelectItem key={s.id} value={s.id}>
									{s.name}
								</SelectItem>
							))}
						</SelectContent>
					</Select>
				</div>
				{canEdit && (
					<SaveButton
						saving={saving}
						onClick={() => onSave({ status_id: statusId || undefined })}
					/>
				)}
			</div>
		);
	}

	if (type === "tag_added") {
		return (
			<div className="space-y-3">
				<div className="space-y-1.5">
					<Label>{t("automation.nodeConfig.trigger.tagLabel")}</Label>
					<Input
						value={tag}
						onChange={(e) => setTag(e.target.value)}
						placeholder={t("automation.nodeConfig.trigger.anyTag")}
						disabled={!canEdit}
					/>
				</div>
				{canEdit && (
					<SaveButton
						saving={saving}
						onClick={() => onSave({ tag: tag || undefined })}
					/>
				)}
			</div>
		);
	}

	if (type === "due_date_reached") {
		return (
			<div className="space-y-3">
				<div className="space-y-1.5">
					<Label>{t("automation.nodeConfig.trigger.dueDateOffsetLabel")}</Label>
					<Input
						type="number"
						value={offset}
						onChange={(e) => setOffset(e.target.value)}
						disabled={!canEdit}
					/>
					<p className="text-xs text-muted-foreground">
						{t("automation.nodeConfig.trigger.dueDateOffsetHint")}
					</p>
				</div>
				{canEdit && (
					<SaveButton
						saving={saving}
						onClick={() =>
							onSave({ due_date_offset_minutes: Number(offset) || 0 })
						}
					/>
				)}
			</div>
		);
	}

	if (type === "predecessor_done") {
		const watchedTasks = watchedQueries
			.map((q) => q.data)
			.filter((t): t is Task => t != null);
		return (
			<div className="space-y-3">
				<div className="space-y-1.5">
					<Label>{t("automation.nodeConfig.trigger.targetTaskLabel")}</Label>
					<TargetTaskPicker
						projectId={projectId}
						value={targetTaskId}
						onChange={setTargetTaskId}
						canEdit={canEdit}
					/>
					<p className="text-xs text-muted-foreground">
						{t("automation.nodeConfig.trigger.targetTaskHint")}
					</p>
				</div>
				<div className="space-y-1.5">
					<Label>{t("automation.nodeConfig.trigger.watchedTasksLabel")}</Label>
					{canEdit && (
						<TargetTaskPicker
							projectId={projectId}
							value=""
							placeholder={t(
								"automation.nodeConfig.trigger.addWatchedTaskPlaceholder",
							)}
							onChange={(id) => {
								if (id && !watchedTaskIds.includes(id)) {
									setWatchedTaskIds((prev) => [...prev, id]);
								}
							}}
							canEdit={canEdit}
						/>
					)}
					{watchedTasks.length > 0 && (
						<div className="flex flex-wrap gap-1.5 pt-1">
							{watchedTasks.map((t) => (
								<Badge key={t.id} variant="secondary" className="gap-1">
									{taskLabel(t)}
									{canEdit && (
										<button
											type="button"
											onClick={() =>
												setWatchedTaskIds((prev) =>
													prev.filter((id) => id !== t.id),
												)
											}
										>
											<X className="size-3" />
										</button>
									)}
								</Badge>
							))}
						</div>
					)}
					<p className="text-xs text-muted-foreground">
						{t("automation.nodeConfig.trigger.watchedTasksHint")}
					</p>
				</div>
				{canEdit && (
					<SaveButton
						saving={saving}
						onClick={() =>
							onSave({
								target_task_id: targetTaskId.trim() || undefined,
								watched_task_ids: watchedTaskIds,
							})
						}
					/>
				)}
			</div>
		);
	}

	if (type === "cron") {
		return (
			<div className="space-y-3">
				<div className="space-y-1.5">
					<Label>
						{t("automation.nodeConfig.trigger.cronExpressionLabel")}
					</Label>
					<Input
						value={cronExpression}
						onChange={(e) => setCronExpression(e.target.value)}
						placeholder={t(
							"automation.nodeConfig.trigger.cronExpressionPlaceholder",
						)}
						disabled={!canEdit}
					/>
					<p className="text-xs text-muted-foreground">
						{t("automation.nodeConfig.trigger.cronExpressionHint")}
					</p>
				</div>
				<div className="space-y-1.5">
					<Label htmlFor="cron-timezone">
						{t("automation.nodeConfig.trigger.cronTimezoneLabel")}
					</Label>
					<Input
						id="cron-timezone"
						list="cron-timezone-options"
						value={cronTimezone}
						onChange={(e) => setCronTimezone(e.target.value)}
						placeholder={t(
							"automation.nodeConfig.trigger.cronTimezonePlaceholder",
						)}
						disabled={!canEdit}
					/>
					<datalist id="cron-timezone-options">
						{TIME_ZONES.map((zone) => (
							<option key={zone} value={zone} />
						))}
					</datalist>
					<p className="text-xs text-muted-foreground">
						{t("automation.nodeConfig.trigger.cronTimezoneHint")}
					</p>
					<p className="text-xs text-muted-foreground">
						{t("automation.nodeConfig.trigger.cronVariablesHint")}
					</p>
				</div>
				<div className="space-y-1.5">
					<Label>{t("automation.nodeConfig.trigger.targetTaskLabel")}</Label>
					<TargetTaskPicker
						projectId={projectId}
						value={targetTaskId}
						onChange={setTargetTaskId}
						canEdit={canEdit}
					/>
					<p className="text-xs text-muted-foreground">
						{t("automation.nodeConfig.trigger.cronTargetTaskHint")}
					</p>
				</div>
				{canEdit && (
					<SaveButton
						saving={saving}
						disabled={!cronExpression.trim()}
						onClick={() =>
							onSave({
								cron_expression: cronExpression.trim(),
								timezone: cronTimezone.trim() || undefined,
								target_task_id: targetTaskId.trim() || undefined,
							})
						}
					/>
				)}
			</div>
		);
	}

	if (type === "api_trigger") {
		return (
			<div className="space-y-3">
				<div className="space-y-1.5">
					<Label>{t("automation.nodeConfig.trigger.targetTaskLabel")}</Label>
					<TargetTaskPicker
						projectId={projectId}
						value={targetTaskId}
						onChange={setTargetTaskId}
						canEdit={canEdit}
					/>
					<p className="text-xs text-muted-foreground">
						{t("automation.nodeConfig.trigger.apiTriggerTargetTaskHint")}
					</p>
				</div>
				{canEdit && (
					<SaveButton
						saving={saving}
						onClick={() =>
							onSave({ target_task_id: targetTaskId.trim() || undefined })
						}
					/>
				)}
				<WebhookTokenSection
					projectId={projectId}
					automationId={automationId}
					nodeId={nodeId}
					canEdit={canEdit}
				/>
			</div>
		);
	}

	// task_created, assignee_changed, priority_changed, and the four
	// sprint_* triggers — no config fields. (The backend supports narrowing
	// a sprint_* trigger to one sprint via TriggerConfig.SprintID, but
	// there's no picker for it here yet — every sprint_* trigger fires
	// project-wide for now.)
	return (
		<p className="text-xs text-muted-foreground">
			{t("automation.nodeConfig.trigger.noConfigNeeded")}
		</p>
	);
}

// TargetTaskPicker is the target-task picker shared by predecessor_done,
// cron, and api_trigger — all three fire on a basis unrelated to any
// specific task event, so all three need this same fixed-task picker.
// Mirrors the epic picker's dropdown (task-detail/properties-panel.tsx):
// a debounced server-side search plus an infinite-scroll paginated list,
// rather than loading every project task up front — a project can have far
// more tasks than fit comfortably in one query.
function TargetTaskPicker({
	projectId,
	value,
	onChange,
	canEdit,
	placeholder,
}: {
	projectId: string;
	value: string;
	onChange: (value: string) => void;
	canEdit: boolean;
	/** Trigger text while nothing is selected; defaults to "Select a task". */
	placeholder?: string;
}) {
	const { t } = useTranslation("projects");
	const [open, setOpen] = useState(false);

	const {
		data: pages,
		fetchNextPage,
		hasNextPage,
		isFetchingNextPage,
	} = useInfiniteQuery({
		...tasksPickerInfiniteQueryOptions(projectId),
		enabled: open && !!projectId,
	});
	const tasks = useMemo(
		() => pages?.pages.flatMap((page) => page.items) ?? [],
		[pages],
	);
	const pagination = {
		hasMore: !!hasNextPage,
		isLoadingMore: isFetchingNextPage,
		onLoadMore: () => void fetchNextPage(),
	};

	const {
		search,
		setSearch,
		isSearching,
		results: searchResults,
		isLoading: searchLoading,
		pagination: searchPagination,
	} = useTaskPickerSearch(projectId, open);

	// The selected task may not be in the loaded page/search results yet —
	// fetch it directly so the trigger always shows the right label.
	const { data: selectedTask } = useQuery({
		...taskQueryOptions(projectId, value),
		enabled: !!projectId && !!value,
	});

	const displayedTasks = isSearching ? searchResults : tasks;
	const activePagination = isSearching ? searchPagination : pagination;

	return (
		<DropdownMenu open={open} onOpenChange={setOpen}>
			<DropdownMenuTrigger
				disabled={!canEdit}
				className="flex h-8 w-full items-center justify-between gap-1.5 rounded-lg border border-input bg-transparent px-2.5 py-2 text-sm outline-none transition-colors focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50 disabled:cursor-not-allowed disabled:opacity-50 dark:bg-input/30"
			>
				<span className="truncate text-left">
					{selectedTask ? (
						taskLabel(selectedTask)
					) : (
						<span className="text-muted-foreground">
							{placeholder ??
								t("automation.nodeConfig.trigger.selectTaskPlaceholder")}
						</span>
					)}
				</span>
				<ChevronDown className="size-4 shrink-0 text-muted-foreground" />
			</DropdownMenuTrigger>
			<DropdownMenuContent align="start" className="w-72">
				{value && (
					<>
						<DropdownMenuItem
							className="text-destructive focus:text-destructive"
							onClick={() => onChange("")}
						>
							<X className="size-3.5 mr-2 shrink-0" />
							{t("automation.nodeConfig.trigger.clearTargetTask")}
						</DropdownMenuItem>
						<DropdownMenuSeparator />
					</>
				)}
				<div className="px-1 pb-1">
					<div className="relative">
						<Search className="pointer-events-none absolute left-2.5 top-1/2 size-3.5 -translate-y-1/2 text-muted-foreground/90" />
						<input
							type="text"
							value={search}
							onChange={(e) => setSearch(e.target.value)}
							onKeyDown={(e) => {
								// Let Escape still close the menu; swallow everything
								// else so typing doesn't trigger the menu's own arrow-key
								// navigation / type-ahead item selection.
								if (e.key !== "Escape") e.stopPropagation();
							}}
							placeholder={t(
								"automation.nodeConfig.trigger.searchTaskPlaceholder",
							)}
							className="w-full rounded-lg border border-border/50 bg-muted/25 py-1.5 pr-2 pl-8 text-sm placeholder:text-muted-foreground/90 transition-all duration-150 focus:border-primary/40 focus:outline-none focus:ring-2 focus:ring-primary/20"
						/>
					</div>
				</div>
				<div
					className="max-h-56 overflow-y-auto"
					onScroll={createLoadMoreScrollHandler(activePagination)}
				>
					{isSearching && searchLoading ? (
						<div className="flex items-center justify-center py-4">
							<Spinner
								aria-hidden="true"
								className="text-muted-foreground/90"
							/>
						</div>
					) : (
						<>
							{displayedTasks.map((task) => (
								<DropdownMenuItem
									key={task.id}
									onClick={() => onChange(task.id)}
								>
									<span className="truncate">{taskLabel(task)}</span>
								</DropdownMenuItem>
							))}
							{displayedTasks.length === 0 && (
								<p className="px-2 py-4 text-center text-xs text-muted-foreground/90">
									{isSearching
										? t("automation.nodeConfig.trigger.noTasksFound")
										: t("automation.nodeConfig.trigger.noTasksYet")}
								</p>
							)}
						</>
					)}
					{activePagination.isLoadingMore && (
						<div className="flex items-center justify-center gap-1.5 py-2 text-xs text-muted-foreground/90">
							<Spinner aria-hidden="true" className="size-3" />
							{t("automation.nodeConfig.trigger.loadingMore")}
						</div>
					)}
				</div>
			</DropdownMenuContent>
		</DropdownMenu>
	);
}

// Every kind a condition leaf or action can retarget onto, relative to the
// walk's own bound task — "self" (the default, matching every automation's
// behavior before this existed) plus the four link-relation directions
// (mirroring the task-detail "Linked Tasks" section's vocabulary exactly),
// parent, children, and an explicit other task.
const TASK_TARGET_KINDS: TaskTargetKind[] = [
	"self",
	"parent",
	"children",
	"siblings",
	"blocks",
	"is_blocked_by",
	"relates_to",
	"duplicates",
	"is_duplicated_by",
	"other",
];

// A date condition's value is either a fixed date (RFC 3339) or relative to
// today: "now" or "now+3d" / "now-1d" (see ParseTimeValue in the Go domain).
// Relative values let a rule mean "overdue" (due date is before today) or
// "due within 3 days" without a hard-coded date.
const RELATIVE_DATE = /^now([+-]\d+d)?$/;

function DateConditionValue({
	value,
	onChange,
	canEdit,
}: {
	value: string | undefined;
	onChange: (value: string | undefined) => void;
	canEdit: boolean;
}) {
	const { t } = useTranslation("projects");
	const relative = typeof value === "string" && RELATIVE_DATE.test(value);
	const days = relative
		? Number.parseInt(value.slice(3, -1) || "0", 10) || 0
		: 0;
	return (
		<div className="space-y-1.5">
			<Select
				value={relative ? "relative" : "fixed"}
				onValueChange={(v) => onChange(v === "relative" ? "now" : undefined)}
				disabled={!canEdit}
			>
				<SelectTrigger className="h-7 w-full text-xs">
					<SelectValue>
						{t(
							relative
								? "automation.nodeConfig.condition.dateMode.relative"
								: "automation.nodeConfig.condition.dateMode.fixed",
						)}
					</SelectValue>
				</SelectTrigger>
				<SelectContent>
					<SelectItem value="fixed">
						{t("automation.nodeConfig.condition.dateMode.fixed")}
					</SelectItem>
					<SelectItem value="relative">
						{t("automation.nodeConfig.condition.dateMode.relative")}
					</SelectItem>
				</SelectContent>
			</Select>
			{relative ? (
				<div className="space-y-1">
					<Input
						type="number"
						step={1}
						value={days}
						onChange={(e) => {
							const n = Math.trunc(Number(e.target.value) || 0);
							onChange(
								n === 0 ? "now" : `now${n > 0 ? "+" : "-"}${Math.abs(n)}d`,
							);
						}}
						disabled={!canEdit}
						className="h-7 text-xs"
					/>
					<p className="text-[11px] text-muted-foreground">
						{t("automation.nodeConfig.condition.relativeHint")}
					</p>
				</div>
			) : (
				<Input
					type="date"
					value={toDateInputValue(value)}
					onChange={(e) => onChange(fromDateInputValue(e.target.value))}
					disabled={!canEdit}
					className="h-7 text-xs"
				/>
			)}
		</div>
	);
}

// The target kinds that resolve to exactly one task (link_task's "link to").
const SINGLE_TASK_TARGET_KINDS: TaskTargetKind[] = ["self", "parent", "other"];

// TaskTargetSelector is the shared "applies to" picker for both a
// condition leaf and an action — every action except call_api, and every
// condition leaf, can retarget itself onto a task other than the walk's
// own bound task via this same control.
function TaskTargetSelector({
	projectId,
	target,
	onChange,
	canEdit,
	kinds = TASK_TARGET_KINDS,
}: {
	projectId: string;
	target: TaskTarget | undefined;
	onChange: (target: TaskTarget | undefined) => void;
	canEdit: boolean;
	/** Restrict the choices (default: every kind). */
	kinds?: TaskTargetKind[];
}) {
	const { t } = useTranslation("projects");
	const kind = target?.kind ?? "self";
	return (
		<div className="space-y-1.5">
			<Select
				value={kind}
				onValueChange={(v) => {
					if (!v) return;
					const k = v as TaskTargetKind;
					onChange(k === "self" ? undefined : { kind: k });
				}}
				disabled={!canEdit}
			>
				<SelectTrigger className="h-7 w-full text-xs">
					<SelectValue>
						{t(`automation.nodeConfig.target.kinds.${kind}`)}
					</SelectValue>
				</SelectTrigger>
				<SelectContent>
					{kinds.map((k) => (
						<SelectItem key={k} value={k}>
							{t(`automation.nodeConfig.target.kinds.${k}`)}
						</SelectItem>
					))}
				</SelectContent>
			</Select>
			{kind === "other" && (
				<TargetTaskPicker
					projectId={projectId}
					value={target?.other_task_id ?? ""}
					onChange={(taskId) =>
						onChange({ kind: "other", other_task_id: taskId || undefined })
					}
					canEdit={canEdit}
				/>
			)}
		</div>
	);
}

// MatchModeSelector picks how a retargeted condition leaf's resolved tasks
// (when the target can resolve to more than one) combine into a single
// true/false. Only rendered when the leaf's target is actually multi-valued.
function MatchModeSelector({
	value,
	onChange,
	canEdit,
}: {
	value: "any" | "all" | undefined;
	onChange: (mode: "any" | "all") => void;
	canEdit: boolean;
}) {
	const { t } = useTranslation("projects");
	const mode = value ?? "any";
	return (
		<Select
			value={mode}
			onValueChange={(v) => v && onChange(v as "any" | "all")}
			disabled={!canEdit}
		>
			<SelectTrigger className="h-7 w-full text-xs">
				<SelectValue>
					{t(`automation.nodeConfig.target.matchMode.${mode}`)}
				</SelectValue>
			</SelectTrigger>
			<SelectContent>
				<SelectItem value="any">
					{t("automation.nodeConfig.target.matchMode.any")}
				</SelectItem>
				<SelectItem value="all">
					{t("automation.nodeConfig.target.matchMode.all")}
				</SelectItem>
			</SelectContent>
		</Select>
	);
}

// WebhookTokenSection generates/regenerates an api_trigger node's webhook
// secret. The raw token is shown exactly once (right after generation) and
// never fetched back afterward — mirrors the "show once" pattern used for
// user API keys (apps/web/src/routes/_authenticated/account/api-keys.tsx).
function WebhookTokenSection({
	projectId,
	automationId,
	nodeId,
	canEdit,
}: {
	projectId: string;
	automationId: string;
	nodeId: string;
	canEdit: boolean;
}) {
	const { t } = useTranslation("projects");
	const [revealedToken, setRevealedToken] = useState<string | null>(null);
	const [copied, setCopied] = useState<"token" | "url" | null>(null);
	const [generating, setGenerating] = useState(false);
	const [error, setError] = useState<string | null>(null);
	const webhookUrl = `${window.location.origin}/api/v1/webhooks/automations/${nodeId}`;

	async function handleGenerate() {
		setGenerating(true);
		setError(null);
		try {
			const result = await generateWebhookToken(
				projectId,
				automationId,
				nodeId,
			);
			setRevealedToken(result.token);
			setCopied(null);
		} catch {
			setError(t("automation.builder.genericError"));
		} finally {
			setGenerating(false);
		}
	}

	async function handleCopy(value: string, which: "token" | "url") {
		// On failure the user can still select-and-copy the visible text.
		if (await copyToClipboard(value)) setCopied(which);
	}

	return (
		<div className="space-y-2 border-t border-border/60 pt-3">
			<div className="space-y-1.5">
				<Label>{t("automation.nodeConfig.trigger.webhookUrlLabel")}</Label>
				<div className="flex items-center gap-2">
					<code className="flex-1 truncate rounded-md bg-muted px-2 py-1.5 text-xs">
						{webhookUrl}
					</code>
					<Button
						variant="outline"
						size="icon"
						className="size-7 shrink-0"
						onClick={() => handleCopy(webhookUrl, "url")}
					>
						<Copy className="size-3.5" />
					</Button>
				</div>
				{copied === "url" && (
					<p className="text-xs text-success">
						{t("automation.nodeConfig.trigger.copied")}
					</p>
				)}
			</div>

			<div className="space-y-1.5">
				<Label>{t("automation.nodeConfig.trigger.webhookTokenLabel")}</Label>
				{revealedToken ? (
					<>
						<div className="flex items-center gap-2">
							<code className="flex-1 truncate rounded-md bg-muted px-2 py-1.5 text-xs">
								{revealedToken}
							</code>
							<Button
								variant="outline"
								size="icon"
								className="size-7 shrink-0"
								onClick={() => handleCopy(revealedToken, "token")}
							>
								<Copy className="size-3.5" />
							</Button>
						</div>
						{copied === "token" && (
							<p className="text-xs text-success">
								{t("automation.nodeConfig.trigger.copied")}
							</p>
						)}
						<p className="text-xs text-destructive">
							{t("automation.nodeConfig.trigger.tokenShownOnceWarning")}
						</p>
					</>
				) : (
					<p className="text-xs text-muted-foreground">
						{t("automation.nodeConfig.trigger.noTokenYet")}
					</p>
				)}
			</div>
			{error && <p className="text-xs text-destructive">{error}</p>}
			{canEdit && (
				<Button
					type="button"
					variant="outline"
					size="sm"
					disabled={generating}
					onClick={handleGenerate}
				>
					{revealedToken
						? t("automation.nodeConfig.trigger.regenerateTokenButton")
						: t("automation.nodeConfig.trigger.generateTokenButton")}
				</Button>
			)}
		</div>
	);
}

// ── Condition config form ────────────────────────────────────────────────────
// Each branch is edited as a single leaf comparison (the common case); the
// backend/domain model supports full nested AND/OR/NOT trees for
// API/MCP-authored automations, but the canvas form intentionally keeps the
// authoring surface simple.

function ConditionConfigForm({
	config,
	projectId,
	statuses,
	customFields,
	taskTypes,
	canEdit,
	onSave,
	saving,
}: {
	config: ConditionConfig;
	projectId: string;
	statuses: TaskStatus[];
	customFields: CustomFieldDefinition[];
	taskTypes: TaskType[];
	canEdit: boolean;
	onSave: (config: Record<string, unknown>) => void;
	saving?: boolean;
}) {
	const { t } = useTranslation("projects");
	const [branches, setBranches] = useState<ConditionBranch[]>(
		config.branches ?? [],
	);

	useEffect(() => {
		setBranches(config.branches ?? []);
	}, [config.branches]);

	function updateBranch(index: number, patch: Partial<ConditionBranch>) {
		setBranches((prev) =>
			prev.map((b, i) => (i === index ? { ...b, ...patch } : b)),
		);
	}

	function updateLeaf(index: number, patch: Partial<ConditionLeaf>) {
		setBranches((prev) =>
			prev.map((b, i) => {
				if (i !== index) return b;
				const current: ConditionLeaf = b.tree ?? {
					field: "status_id",
					operator: "equals",
				};
				return { ...b, tree: { ...current, ...patch } };
			}),
		);
	}

	function addBranch() {
		const handle = `branch_${branches.length + 1}_${Date.now().toString(36)}`;
		setBranches((prev) => [
			...prev,
			{
				handle,
				label: "",
				tree: { field: "status_id", operator: "equals" },
			},
		]);
	}

	function removeBranch(index: number) {
		setBranches((prev) => prev.filter((_, i) => i !== index));
	}

	return (
		<div className="space-y-4">
			<div className="text-xs font-semibold text-muted-foreground">
				{t("automation.nodeConfig.condition.branchesTitle")}
			</div>
			{branches.map((branch, i) => {
				const leaf = branch.tree;
				const field = leaf?.field ?? "status_id";
				const operators = OPERATORS_BY_FIELD[field] ?? [];
				const selectedCustomField = customFields.find(
					(cf) => cf.field_key === leaf?.field_key,
				);
				return (
					<div
						// biome-ignore lint/suspicious/noArrayIndexKey: branch handles aren't stable input keys until saved
						key={i}
						className="space-y-2 rounded-lg border border-border/60 p-2.5"
					>
						<div className="flex items-center gap-2">
							<Input
								value={branch.label ?? ""}
								onChange={(e) => updateBranch(i, { label: e.target.value })}
								placeholder={t("automation.nodeConfig.condition.branchLabel")}
								disabled={!canEdit}
								className="h-7 text-xs"
							/>
							{canEdit && (
								<button
									type="button"
									onClick={() => removeBranch(i)}
									className="shrink-0 text-muted-foreground hover:text-destructive"
								>
									<Trash2 className="size-3.5" />
								</button>
							)}
						</div>
						<div className="grid grid-cols-2 gap-1.5">
							<Select
								value={field}
								onValueChange={(v) => {
									if (!v) return;
									const f = v as ConditionField;
									// The old value belongs to the old field (a status id is
									// not a task type id), so clear it along with field_key.
									updateLeaf(i, {
										field: f,
										operator: (OPERATORS_BY_FIELD[f] ?? [])[0],
										value: undefined,
										field_key: undefined,
									});
								}}
								disabled={!canEdit}
							>
								<SelectTrigger className="h-7 text-xs">
									<SelectValue>
										{t(`automation.nodeConfig.condition.fields.${field}`)}
									</SelectValue>
								</SelectTrigger>
								<SelectContent>
									{CONDITION_FIELDS.map((f) => (
										<SelectItem key={f} value={f}>
											{t(`automation.nodeConfig.condition.fields.${f}`)}
										</SelectItem>
									))}
								</SelectContent>
							</Select>
							<Select
								value={leaf?.operator ?? operators[0]}
								onValueChange={(v) => {
									if (v) updateLeaf(i, { operator: v as ConditionOperator });
								}}
								disabled={!canEdit}
							>
								<SelectTrigger className="h-7 text-xs">
									<SelectValue />
								</SelectTrigger>
								<SelectContent>
									{operators.map((op) => (
										<SelectItem key={op} value={op}>
											{op}
										</SelectItem>
									))}
								</SelectContent>
							</Select>
						</div>
						{field === "custom_field" && (
							<Select
								value={leaf?.field_key ?? ""}
								onValueChange={(v) => updateLeaf(i, { field_key: v ?? "" })}
								disabled={!canEdit}
							>
								<SelectTrigger className="h-7 text-xs">
									<SelectValue
										placeholder={t(
											"automation.nodeConfig.action.fieldKeyLabel",
										)}
									>
										{selectedCustomField?.display_name}
									</SelectValue>
								</SelectTrigger>
								<SelectContent>
									{customFields.map((cf) => (
										<SelectItem key={cf.id} value={cf.field_key}>
											{cf.display_name}
										</SelectItem>
									))}
								</SelectContent>
							</Select>
						)}
						{leaf?.operator !== "is_empty" &&
							leaf?.operator !== "is_not_empty" &&
							(field === "status_id" ? (
								<Select
									value={(leaf?.value as string) ?? ""}
									onValueChange={(v) => updateLeaf(i, { value: v ?? "" })}
									disabled={!canEdit}
								>
									<SelectTrigger className="h-7 w-full text-xs">
										<SelectValue
											placeholder={t("automation.nodeConfig.condition.value")}
										>
											{statuses.find((s) => s.id === leaf?.value)?.name}
										</SelectValue>
									</SelectTrigger>
									<SelectContent>
										{statuses.map((s) => (
											<SelectItem key={s.id} value={s.id}>
												{s.name}
											</SelectItem>
										))}
									</SelectContent>
								</Select>
							) : field === "task_type_id" ? (
								<Select
									value={(leaf?.value as string) ?? ""}
									onValueChange={(v) => updateLeaf(i, { value: v ?? "" })}
									disabled={!canEdit}
								>
									<SelectTrigger className="h-7 w-full text-xs">
										<SelectValue
											placeholder={t("automation.nodeConfig.condition.value")}
										>
											{taskTypes.find((tt) => tt.id === leaf?.value)?.name}
										</SelectValue>
									</SelectTrigger>
									<SelectContent>
										{taskTypes.map((tt) => (
											<SelectItem key={tt.id} value={tt.id}>
												{tt.name}
											</SelectItem>
										))}
									</SelectContent>
								</Select>
							) : field === "assignee_ids" || field === "reporter_id" ? (
								<MemberSelect
									projectId={projectId}
									value={(leaf?.value as string) ?? ""}
									onChange={(v) => updateLeaf(i, { value: v })}
									disabled={!canEdit}
									size="sm"
									placeholder={t("automation.nodeConfig.condition.value")}
								/>
							) : field === "sprint_id" ? (
								<SprintSelect
									projectId={projectId}
									value={(leaf?.value as string) ?? ""}
									onChange={(v) => updateLeaf(i, { value: v })}
									disabled={!canEdit}
									placeholder={t("automation.nodeConfig.condition.value")}
									className="h-7 text-xs"
								/>
							) : field === "parent_task_id" ? (
								<TargetTaskPicker
									projectId={projectId}
									value={(leaf?.value as string) ?? ""}
									onChange={(taskId) => updateLeaf(i, { value: taskId })}
									canEdit={canEdit}
								/>
							) : field === "start_date" ||
								field === "due_date" ||
								field === "sprint_start_date" ||
								field === "sprint_end_date" ? (
								<DateConditionValue
									value={leaf?.value as string | undefined}
									onChange={(v) => updateLeaf(i, { value: v })}
									canEdit={canEdit}
								/>
							) : field === "sprint_status" ? (
								<Select
									value={(leaf?.value as string) ?? ""}
									onValueChange={(v) => updateLeaf(i, { value: v ?? "" })}
									disabled={!canEdit}
								>
									<SelectTrigger className="h-7 w-full text-xs">
										<SelectValue
											placeholder={t("automation.nodeConfig.condition.value")}
										/>
									</SelectTrigger>
									<SelectContent>
										<SelectItem value="planned">
											{t("automation.nodeConfig.action.sprintStatusPlanned")}
										</SelectItem>
										<SelectItem value="active">
											{t("automation.nodeConfig.action.sprintStatusActive")}
										</SelectItem>
										<SelectItem value="completed">
											{t("automation.nodeConfig.action.sprintStatusCompleted")}
										</SelectItem>
									</SelectContent>
								</Select>
							) : field === "story_points" || field === "child_count" ? (
								<Input
									type="number"
									min={field === "child_count" ? 0 : undefined}
									value={(leaf?.value as string | number | undefined) ?? ""}
									onChange={(e) =>
										updateLeaf(i, {
											value:
												e.target.value === ""
													? undefined
													: Number(e.target.value),
										})
									}
									placeholder={t("automation.nodeConfig.condition.value")}
									disabled={!canEdit}
									className="h-7 text-xs"
								/>
							) : field === "custom_field" &&
								selectedCustomField &&
								selectedCustomField.options.length > 0 ? (
								<Select
									value={(leaf?.value as string) ?? ""}
									onValueChange={(v) => updateLeaf(i, { value: v ?? "" })}
									disabled={!canEdit}
								>
									<SelectTrigger className="h-7 w-full text-xs">
										<SelectValue
											placeholder={t("automation.nodeConfig.condition.value")}
										>
											{leaf?.value as string}
										</SelectValue>
									</SelectTrigger>
									<SelectContent>
										{selectedCustomField.options.map((opt) => (
											<SelectItem key={opt.value} value={opt.value}>
												{opt.value}
											</SelectItem>
										))}
									</SelectContent>
								</Select>
							) : (
								<Input
									value={(leaf?.value as string) ?? ""}
									onChange={(e) => updateLeaf(i, { value: e.target.value })}
									placeholder={t("automation.nodeConfig.condition.value")}
									disabled={!canEdit}
									className="h-7 text-xs"
								/>
							))}
						{/* A sprint-scoped field (see SPRINT_CONDITION_FIELDS) always
						 * evaluates against the walk's own sprint — Target has no
						 * effect on it server-side, so the picker is hidden rather
						 * than shown non-functional. */}
						{!SPRINT_CONDITION_FIELDS.includes(field) && (
							<div className="space-y-1">
								<Label className="text-[10px] text-muted-foreground">
									{t("automation.nodeConfig.target.label")}
								</Label>
								<TaskTargetSelector
									projectId={projectId}
									target={leaf?.target}
									onChange={(target) => updateLeaf(i, { target })}
									canEdit={canEdit}
								/>
								{leaf?.target &&
									MULTI_VALUED_TARGET_KINDS.includes(leaf.target.kind) && (
										<MatchModeSelector
											value={leaf?.match_mode}
											onChange={(mode) => updateLeaf(i, { match_mode: mode })}
											canEdit={canEdit}
										/>
									)}
							</div>
						)}
					</div>
				);
			})}
			<div className="rounded-lg border border-dashed border-border/60 p-2.5 text-xs text-muted-foreground">
				{t("automation.nodeConfig.condition.elseLabel")}
			</div>
			{canEdit && (
				<>
					<Button
						variant="outline"
						size="sm"
						className="w-full gap-1.5"
						onClick={addBranch}
					>
						<Plus className="size-3.5" />
						{t("automation.nodeConfig.condition.addBranch")}
					</Button>
					<SaveButton saving={saving} onClick={() => onSave({ branches })} />
				</>
			)}
		</div>
	);
}

// ── Jev condition config form ────────────────────────────────────────────────

// JevConditionConfigForm edits a jev_condition node. answer_type picks the
// Jev question and, with it, which editor is shown and which outgoing
// branches the node has: choice edits key→description options (each key an
// edge handle), score an ordered list of 2-10 levels (low to high), and noul
// just a yes/no threshold. Each answer type's fields are kept in their own
// state, so switching back and forth before saving loses nothing; only the
// current type's fields are saved.
function JevConditionConfigForm({
	config,
	canEdit,
	onSave,
	saving,
}: {
	config: JevConditionConfig;
	canEdit: boolean;
	onSave: (config: Record<string, unknown>) => void;
	saving?: boolean;
}) {
	const { t } = useTranslation("projects");
	const [answerType, setAnswerType] = useState<JevAnswerType>(
		config.answer_type ?? "choice",
	);
	const [instructions, setInstructions] = useState(config.instructions ?? "");
	const [choiceOptions, setChoiceOptions] = useState(() =>
		optionsToRows(config.options),
	);
	const [scoreLevels, setScoreLevels] = useState<string[]>(
		() => config.levels ?? ["", ""],
	);
	const [confidenceThreshold, setConfidenceThreshold] = useState(
		config.confidence_threshold ?? DEFAULT_JEV_CONFIDENCE_THRESHOLD,
	);
	const [trueThreshold, setTrueThreshold] = useState(
		config.true_threshold ?? DEFAULT_JEV_NOUL_THRESHOLD,
	);

	useEffect(() => {
		setAnswerType(config.answer_type ?? "choice");
		setInstructions(config.instructions ?? "");
		setChoiceOptions(optionsToRows(config.options));
		setScoreLevels(config.levels ?? ["", ""]);
		setConfidenceThreshold(
			config.confidence_threshold ?? DEFAULT_JEV_CONFIDENCE_THRESHOLD,
		);
		setTrueThreshold(config.true_threshold ?? DEFAULT_JEV_NOUL_THRESHOLD);
	}, [config]);

	function save() {
		if (answerType === "choice") {
			const options: Record<string, string> = {};
			for (const opt of choiceOptions) {
				const key = opt.key.trim();
				if (key) options[key] = opt.description;
			}
			onSave({
				answer_type: answerType,
				instructions,
				options,
				confidence_threshold: confidenceThreshold,
			});
		} else if (answerType === "score") {
			onSave({
				answer_type: answerType,
				instructions,
				levels: scoreLevels.filter((l) => l.trim() !== ""),
				confidence_threshold: confidenceThreshold,
			});
		} else {
			onSave({
				answer_type: answerType,
				instructions,
				true_threshold: trueThreshold,
			});
		}
	}

	const canSave =
		instructions.trim() !== "" &&
		(answerType !== "choice" ||
			choiceOptions.some((o) => o.key.trim() !== "")) &&
		(answerType !== "score" ||
			scoreLevels.filter((l) => l.trim() !== "").length >= 2);

	const threshold = answerType === "noul" ? trueThreshold : confidenceThreshold;
	const setThreshold =
		answerType === "noul" ? setTrueThreshold : setConfidenceThreshold;

	return (
		<div className="space-y-4">
			<div className="space-y-1.5">
				<Label className="text-xs">
					{t("automation.nodeConfig.jev.answerTypeLabel")}
				</Label>
				<Select
					value={answerType}
					onValueChange={(v) => v && setAnswerType(v as JevAnswerType)}
					disabled={!canEdit}
				>
					<SelectTrigger className="w-full">
						<SelectValue>
							{t(`automation.nodeConfig.jev.answerTypes.${answerType}`)}
						</SelectValue>
					</SelectTrigger>
					<SelectContent>
						{JEV_ANSWER_TYPES.map((type) => (
							<SelectItem key={type} value={type}>
								{t(`automation.nodeConfig.jev.answerTypes.${type}`)}
							</SelectItem>
						))}
					</SelectContent>
				</Select>
				{config.answer_type && config.answer_type !== answerType && (
					<p className="text-[11px] text-muted-foreground">
						{t("automation.nodeConfig.jev.answerTypeChangeHint")}
					</p>
				)}
			</div>

			<div className="space-y-1.5">
				<Label className="text-xs">
					{t("automation.nodeConfig.jev.instructionsLabel")}
				</Label>
				<Textarea
					value={instructions}
					onChange={(e) => setInstructions(e.target.value)}
					placeholder={t(
						`automation.nodeConfig.jev.instructionsPlaceholder.${answerType}`,
					)}
					rows={3}
					disabled={!canEdit}
					className="text-xs"
				/>
			</div>

			{answerType === "choice" && (
				<div className="space-y-2">
					<div className="text-xs font-semibold text-muted-foreground">
						{t("automation.nodeConfig.jev.optionsTitle")}
					</div>
					{choiceOptions.map((opt, i) => (
						<div
							// biome-ignore lint/suspicious/noArrayIndexKey: option keys aren't stable input keys until saved
							key={i}
							className="flex items-center gap-1.5"
						>
							<Input
								value={opt.key}
								onChange={(e) =>
									setChoiceOptions((prev) =>
										prev.map((o, idx) =>
											idx === i ? { ...o, key: e.target.value } : o,
										),
									)
								}
								placeholder={t(
									"automation.nodeConfig.jev.optionKeyPlaceholder",
								)}
								disabled={!canEdit}
								className="h-7 w-28 text-xs font-mono"
							/>
							<Input
								value={opt.description}
								onChange={(e) =>
									setChoiceOptions((prev) =>
										prev.map((o, idx) =>
											idx === i ? { ...o, description: e.target.value } : o,
										),
									)
								}
								placeholder={t(
									"automation.nodeConfig.jev.optionDescriptionPlaceholder",
								)}
								disabled={!canEdit}
								className="h-7 flex-1 text-xs"
							/>
							{canEdit && (
								<button
									type="button"
									onClick={() =>
										setChoiceOptions((prev) =>
											prev.filter((_, idx) => idx !== i),
										)
									}
									className="shrink-0 text-muted-foreground hover:text-destructive"
								>
									<Trash2 className="size-3.5" />
								</button>
							)}
						</div>
					))}
					{canEdit && (
						<Button
							variant="outline"
							size="sm"
							className="w-full gap-1.5"
							onClick={() =>
								setChoiceOptions((prev) => [
									...prev,
									{ key: "", description: "" },
								])
							}
						>
							<Plus className="size-3.5" />
							{t("automation.nodeConfig.jev.addOption")}
						</Button>
					)}
				</div>
			)}

			{answerType === "score" && (
				<div className="space-y-2">
					<div className="text-xs font-semibold text-muted-foreground">
						{t("automation.nodeConfig.jev.levelsTitle")}
					</div>
					{scoreLevels.map((level, i) => (
						<div
							// biome-ignore lint/suspicious/noArrayIndexKey: levels aren't stable input keys until saved
							key={i}
							className="flex items-center gap-1.5"
						>
							<span className="w-4 shrink-0 text-center text-[10px] text-muted-foreground">
								{i}
							</span>
							<Input
								value={level}
								onChange={(e) =>
									setScoreLevels((prev) =>
										prev.map((l, idx) => (idx === i ? e.target.value : l)),
									)
								}
								placeholder={t("automation.nodeConfig.jev.levelPlaceholder")}
								disabled={!canEdit}
								className="h-7 flex-1 text-xs"
							/>
							{canEdit && scoreLevels.length > 2 && (
								<button
									type="button"
									onClick={() =>
										setScoreLevels((prev) => prev.filter((_, idx) => idx !== i))
									}
									className="shrink-0 text-muted-foreground hover:text-destructive"
								>
									<Trash2 className="size-3.5" />
								</button>
							)}
						</div>
					))}
					{canEdit && scoreLevels.length < 10 && (
						<Button
							variant="outline"
							size="sm"
							className="w-full gap-1.5"
							onClick={() => setScoreLevels((prev) => [...prev, ""])}
						>
							<Plus className="size-3.5" />
							{t("automation.nodeConfig.jev.addLevel")}
						</Button>
					)}
				</div>
			)}

			<div className="space-y-1.5">
				<Label className="text-xs">
					{answerType === "noul"
						? t("automation.nodeConfig.jev.trueThresholdLabel")
						: t("automation.nodeConfig.jev.confidenceThresholdLabel")}
				</Label>
				<Input
					type="number"
					min={0}
					max={1}
					step={0.05}
					value={threshold}
					onChange={(e) =>
						setThreshold(Math.min(1, Math.max(0, Number(e.target.value))))
					}
					disabled={!canEdit}
					className="h-7 w-24 text-xs"
				/>
				<p className="text-[11px] text-muted-foreground">
					{t("automation.nodeConfig.jev.thresholdHint")}
				</p>
			</div>

			<div className="rounded-lg border border-dashed border-border/60 p-2.5 text-xs text-muted-foreground">
				{t("automation.nodeConfig.condition.elseLabel")}
			</div>

			{canEdit && (
				<SaveButton saving={saving} disabled={!canSave} onClick={save} />
			)}
		</div>
	);
}

function optionsToRows(
	options: Record<string, string> | undefined,
): { key: string; description: string }[] {
	return Object.entries(options ?? {}).map(([key, description]) => ({
		key,
		description,
	}));
}

// ── Action config form ───────────────────────────────────────────────────────

function ActionConfigForm({
	type,
	config,
	projectId,
	statuses,
	customFields,
	taskTypes,
	canEdit,
	onSave,
	saving,
}: {
	type: string;
	config: ActionConfig;
	projectId: string;
	statuses: TaskStatus[];
	customFields: CustomFieldDefinition[];
	taskTypes: TaskType[];
	canEdit: boolean;
	onSave: (config: Record<string, unknown>) => void;
	saving?: boolean;
}) {
	const { t } = useTranslation("projects");
	const [target, setTarget] = useState<TaskTarget | undefined>(config.target);
	const [message, setMessage] = useState(config.message ?? "");
	const [method, setMethod] = useState(config.method ?? "GET");
	const [url, setUrl] = useState(config.url ?? "");
	const [headerRows, setHeaderRows] = useState<
		{ key: string; value: string }[]
	>(
		config.headers
			? Object.entries(config.headers).map(([key, value]) => ({
					key,
					value,
				}))
			: [],
	);
	const [body, setBody] = useState(config.body ?? "");
	const [waitMinutes, setWaitMinutes] = useState(
		config.wait_minutes?.toString() ?? "",
	);
	const [sprintName, setSprintName] = useState(
		config.sprint_update?.name ?? "",
	);
	const [sprintStartDate, setSprintStartDate] = useState(
		config.sprint_update?.start_date ?? "",
	);
	const [sprintEndDate, setSprintEndDate] = useState(
		config.sprint_update?.end_date ?? "",
	);
	const [sprintGoal, setSprintGoal] = useState(
		config.sprint_update?.goal ?? "",
	);
	const [sprintStatus, setSprintStatus] = useState(
		config.sprint_update?.status ?? "",
	);
	const [moveToSprintId, setMoveToSprintId] = useState(
		config.move_to_sprint_id ?? "",
	);

	// update_task's fields, each independently enabled — an unset field is
	// left untouched on the task; only enabled fields are sent.
	const isCreate = type === "create_task";
	const [memberId, setMemberId] = useState(config.member_id ?? "");
	const [rows, setRows] = useState<ParsedFieldConfig>(() =>
		parseFieldConfig(config.update ?? config.create, isCreate),
	);
	const fields = rows.fields;
	const enabled = rows.enabled;
	const fieldOrder = isCreate ? CREATE_FIELD_ORDER : FIELD_UPDATE_ORDER;
	const [createLink, setCreateLink] = useState<string>(
		config.create?.link ?? "",
	);
	const [commentText, setCommentText] = useState(config.comment?.text ?? "");
	const [notifyRecipients, setNotifyRecipients] = useState<NotifyRecipient[]>(
		config.notify?.recipients ?? [],
	);
	const [notifyMembers, setNotifyMembers] = useState<string[]>(
		config.notify?.member_ids ?? [],
	);
	const [notifyMessage, setNotifyMessage] = useState(
		config.notify?.message ?? "",
	);
	const [linkType, setLinkType] = useState<LinkType>(
		config.link?.type ?? "relates_to",
	);
	const [linkTo, setLinkTo] = useState<TaskTarget>(
		config.link?.to ?? { kind: "parent" },
	);

	function toggleField(key: UpdatableField, on: boolean) {
		setRows((prev) => {
			const nextEnabled = new Set(prev.enabled);
			if (on) nextEnabled.add(key);
			else nextEnabled.delete(key);
			return { ...prev, enabled: nextEnabled };
		});
	}

	function setFieldValue<K extends UpdatableField>(
		key: K,
		value: TaskFieldUpdate[K],
	) {
		setRows((prev) => ({ ...prev, fields: { ...prev.fields, [key]: value } }));
	}

	function setFieldOp(key: UpdatableField, op: FieldOp) {
		setRows((prev) => ({ ...prev, ops: { ...prev.ops, [key]: op } }));
	}

	function setFieldDynamic(key: UpdatableField, patch: Partial<DynamicValue>) {
		setRows((prev) => ({
			...prev,
			dyn: {
				...prev.dyn,
				[key]: { source: "task", ...prev.dyn[key], ...patch },
			},
		}));
	}

	if (type === "trigger_ai_agent") {
		return (
			<div className="space-y-3">
				<div className="space-y-1.5">
					<Label>{t("automation.nodeConfig.action.agentLabel")}</Label>
					<MemberSelect
						projectId={projectId}
						value={memberId}
						onChange={setMemberId}
						disabled={!canEdit}
						memberType="agent"
					/>
				</div>
				<div className="space-y-1.5">
					<Label>{t("automation.nodeConfig.action.messageLabel")}</Label>
					<Textarea
						value={message}
						onChange={(e) => setMessage(e.target.value)}
						placeholder={t("automation.nodeConfig.action.messagePlaceholder")}
						rows={4}
						disabled={!canEdit}
					/>
					<p className="text-xs text-muted-foreground">
						{t("automation.nodeConfig.action.variablesHint")}
					</p>
				</div>
				<div className="space-y-1">
					<Label className="text-[10px] text-muted-foreground">
						{t("automation.nodeConfig.target.label")}
					</Label>
					<TaskTargetSelector
						projectId={projectId}
						target={target}
						onChange={setTarget}
						canEdit={canEdit}
					/>
				</div>
				{canEdit && (
					<SaveButton
						saving={saving}
						disabled={!memberId}
						onClick={() => onSave({ member_id: memberId, message, target })}
					/>
				)}
			</div>
		);
	}

	if (type === "add_comment") {
		return (
			<div className="space-y-3">
				<p className="text-xs text-muted-foreground">
					{t("automation.nodeConfig.action.commentHint")}
				</p>
				<div className="space-y-1.5">
					<Label htmlFor="automation-comment-text">
						{t("automation.nodeConfig.action.commentTextLabel")}
					</Label>
					<Textarea
						id="automation-comment-text"
						value={commentText}
						onChange={(e) => setCommentText(e.target.value)}
						placeholder={t("automation.nodeConfig.action.commentPlaceholder")}
						rows={4}
						disabled={!canEdit}
					/>
					<p className="text-xs text-muted-foreground">
						{t("automation.nodeConfig.action.variablesHint")}
					</p>
				</div>
				<ActionTargetField
					projectId={projectId}
					target={target}
					onChange={setTarget}
					canEdit={canEdit}
				/>
				{canEdit && (
					<SaveButton
						saving={saving}
						disabled={commentText.trim() === ""}
						onClick={() => onSave({ comment: { text: commentText }, target })}
					/>
				)}
			</div>
		);
	}

	if (type === "notify") {
		const recipientOptions: NotifyRecipient[] = [
			"assignees",
			"reporter",
			"parent_assignees",
		];
		return (
			<div className="space-y-3">
				<p className="text-xs text-muted-foreground">
					{t("automation.nodeConfig.action.notifyHint")}
				</p>
				<div className="space-y-1.5">
					<Label>
						{t("automation.nodeConfig.action.notifyRecipientsLabel")}
					</Label>
					<div className="space-y-1.5 rounded-lg border border-border/60 p-2.5">
						{recipientOptions.map((r) => (
							<div
								key={r}
								className="flex items-center justify-between gap-2 text-xs"
							>
								<Label
									htmlFor={`notify-recipient-${r}`}
									className="text-xs font-normal"
								>
									{t(`automation.nodeConfig.action.notifyRecipients.${r}`)}
								</Label>
								<Switch
									id={`notify-recipient-${r}`}
									checked={notifyRecipients.includes(r)}
									onCheckedChange={(on) =>
										setNotifyRecipients((prev) =>
											on ? [...prev, r] : prev.filter((x) => x !== r),
										)
									}
									disabled={!canEdit}
								/>
							</div>
						))}
					</div>
				</div>
				<div className="space-y-1.5">
					<Label>{t("automation.nodeConfig.action.notifyMembersLabel")}</Label>
					<MemberListPicker
						projectId={projectId}
						value={notifyMembers}
						onChange={setNotifyMembers}
						canEdit={canEdit}
					/>
				</div>
				<div className="space-y-1.5">
					<Label htmlFor="automation-notify-message">
						{t("automation.nodeConfig.action.notifyMessageLabel")}
					</Label>
					<Textarea
						id="automation-notify-message"
						value={notifyMessage}
						onChange={(e) => setNotifyMessage(e.target.value)}
						placeholder={t(
							"automation.nodeConfig.action.notifyMessagePlaceholder",
						)}
						rows={3}
						disabled={!canEdit}
					/>
					<p className="text-xs text-muted-foreground">
						{t("automation.nodeConfig.action.variablesHint")}
					</p>
				</div>
				<ActionTargetField
					projectId={projectId}
					target={target}
					onChange={setTarget}
					canEdit={canEdit}
				/>
				{canEdit && (
					<SaveButton
						saving={saving}
						disabled={
							notifyMessage.trim() === "" ||
							(notifyRecipients.length === 0 && notifyMembers.length === 0)
						}
						onClick={() =>
							onSave({
								notify: {
									recipients: notifyRecipients,
									member_ids: notifyMembers,
									message: notifyMessage,
								},
								target,
							})
						}
					/>
				)}
			</div>
		);
	}

	if (type === "link_task") {
		return (
			<div className="space-y-3">
				<p className="text-xs text-muted-foreground">
					{t("automation.nodeConfig.action.linkHint")}
				</p>
				<ActionTargetField
					projectId={projectId}
					target={target}
					onChange={setTarget}
					canEdit={canEdit}
				/>
				<div className="space-y-1.5">
					<Label>{t("automation.nodeConfig.action.linkTypeLabel")}</Label>
					<Select
						value={linkType}
						onValueChange={(v) => v && setLinkType(v as LinkType)}
						disabled={!canEdit}
					>
						<SelectTrigger className="w-full">
							<SelectValue>
								{t(`automation.nodeConfig.action.linkTypes.${linkType}`)}
							</SelectValue>
						</SelectTrigger>
						<SelectContent>
							{LINK_TYPES.map((lt) => (
								<SelectItem key={lt} value={lt}>
									{t(`automation.nodeConfig.action.linkTypes.${lt}`)}
								</SelectItem>
							))}
						</SelectContent>
					</Select>
				</div>
				<div className="space-y-1">
					<Label className="text-[10px] text-muted-foreground">
						{t("automation.nodeConfig.action.linkToLabel")}
					</Label>
					<TaskTargetSelector
						projectId={projectId}
						target={linkTo}
						onChange={(v) => setLinkTo(v ?? { kind: "self" })}
						canEdit={canEdit}
						kinds={SINGLE_TASK_TARGET_KINDS}
					/>
				</div>
				{canEdit && (
					<SaveButton
						saving={saving}
						disabled={linkTo.kind === "other" && !linkTo.other_task_id}
						onClick={() =>
							onSave({ link: { type: linkType, to: linkTo }, target })
						}
					/>
				)}
			</div>
		);
	}

	if (type === "wait") {
		const minutes = Math.floor(Number(waitMinutes));
		return (
			<div className="space-y-3">
				<div className="space-y-1.5">
					<Label>{t("automation.nodeConfig.action.waitMinutesLabel")}</Label>
					<Input
						type="number"
						min={1}
						step={1}
						value={waitMinutes}
						onChange={(e) => setWaitMinutes(e.target.value)}
						disabled={!canEdit}
					/>
					<p className="text-xs text-muted-foreground">
						{t("automation.nodeConfig.action.waitMinutesHint")}
					</p>
				</div>
				{canEdit && (
					<SaveButton
						saving={saving}
						disabled={!(minutes > 0)}
						onClick={() => onSave({ wait_minutes: minutes })}
					/>
				)}
			</div>
		);
	}

	if (type === "update_sprint") {
		const hasAnyField =
			sprintName.trim() !== "" ||
			sprintStartDate !== "" ||
			sprintEndDate !== "" ||
			sprintGoal.trim() !== "" ||
			sprintStatus !== "";
		return (
			<div className="space-y-3">
				<p className="text-xs text-muted-foreground">
					{t("automation.nodeConfig.action.updateSprintHint")}{" "}
					{t("automation.nodeConfig.action.variablesHint")}
				</p>
				<div className="space-y-1.5">
					<Label>{t("automation.nodeConfig.action.sprintNameLabel")}</Label>
					<Input
						value={sprintName}
						onChange={(e) => setSprintName(e.target.value)}
						disabled={!canEdit}
					/>
				</div>
				<div className="space-y-1.5">
					<Label>
						{t("automation.nodeConfig.action.sprintStartDateLabel")}
					</Label>
					<Input
						type="date"
						value={toDateInputValue(sprintStartDate)}
						onChange={(e) =>
							setSprintStartDate(fromDateInputValue(e.target.value))
						}
						disabled={!canEdit}
					/>
				</div>
				<div className="space-y-1.5">
					<Label>{t("automation.nodeConfig.action.sprintEndDateLabel")}</Label>
					<Input
						type="date"
						value={toDateInputValue(sprintEndDate)}
						onChange={(e) =>
							setSprintEndDate(fromDateInputValue(e.target.value))
						}
						disabled={!canEdit}
					/>
				</div>
				<div className="space-y-1.5">
					<Label>{t("automation.nodeConfig.action.sprintGoalLabel")}</Label>
					<Textarea
						value={sprintGoal}
						onChange={(e) => setSprintGoal(e.target.value)}
						rows={3}
						disabled={!canEdit}
					/>
				</div>
				<div className="space-y-1.5">
					<Label>{t("automation.nodeConfig.action.sprintStatusLabel")}</Label>
					<Select
						value={sprintStatus || "__unchanged__"}
						onValueChange={(v) =>
							setSprintStatus(
								!v || v === "__unchanged__"
									? ""
									: (v as "planned" | "active" | "completed"),
							)
						}
						disabled={!canEdit}
					>
						<SelectTrigger className="w-full">
							<SelectValue>
								{
									{
										"": t("automation.nodeConfig.action.sprintStatusUnchanged"),
										planned: t(
											"automation.nodeConfig.action.sprintStatusPlanned",
										),
										active: t(
											"automation.nodeConfig.action.sprintStatusActive",
										),
										completed: t(
											"automation.nodeConfig.action.sprintStatusCompleted",
										),
									}[sprintStatus]
								}
							</SelectValue>
						</SelectTrigger>
						<SelectContent>
							<SelectItem value="__unchanged__">
								{t("automation.nodeConfig.action.sprintStatusUnchanged")}
							</SelectItem>
							<SelectItem value="planned">
								{t("automation.nodeConfig.action.sprintStatusPlanned")}
							</SelectItem>
							<SelectItem value="active">
								{t("automation.nodeConfig.action.sprintStatusActive")}
							</SelectItem>
							<SelectItem value="completed">
								{t("automation.nodeConfig.action.sprintStatusCompleted")}
							</SelectItem>
						</SelectContent>
					</Select>
				</div>
				{canEdit && (
					<SaveButton
						saving={saving}
						disabled={!hasAnyField}
						onClick={() =>
							onSave({
								sprint_update: {
									name: sprintName.trim() || undefined,
									start_date: sprintStartDate || undefined,
									end_date: sprintEndDate || undefined,
									goal: sprintGoal.trim() || undefined,
									status: sprintStatus || undefined,
								},
							})
						}
					/>
				)}
			</div>
		);
	}

	if (type === "complete_sprint") {
		return (
			<div className="space-y-3">
				<p className="text-xs text-muted-foreground">
					{t("automation.nodeConfig.action.completeSprintHint")}
				</p>
				<div className="space-y-1.5">
					<Label>{t("automation.nodeConfig.action.moveToSprintLabel")}</Label>
					<SprintSelect
						projectId={projectId}
						value={moveToSprintId}
						onChange={setMoveToSprintId}
						disabled={!canEdit}
						emptyLabel={t("automation.nodeConfig.action.moveToSprintBacklog")}
					/>
					<p className="text-xs text-muted-foreground">
						{t("automation.nodeConfig.action.moveToSprintHint")}
					</p>
				</div>
				{canEdit && (
					<SaveButton
						saving={saving}
						onClick={() =>
							onSave({ move_to_sprint_id: moveToSprintId || undefined })
						}
					/>
				)}
			</div>
		);
	}

	if (type === "call_api") {
		const headersObject = () => {
			const obj: Record<string, string> = {};
			for (const row of headerRows) {
				if (row.key.trim()) obj[row.key.trim()] = row.value;
			}
			return obj;
		};
		return (
			<div className="space-y-3">
				<div className="grid grid-cols-[6rem_1fr] gap-1.5">
					<div className="space-y-1.5">
						<Label>{t("automation.nodeConfig.action.methodLabel")}</Label>
						<Select
							value={method}
							onValueChange={(v) => v && setMethod(v)}
							disabled={!canEdit}
						>
							<SelectTrigger className="w-full">
								<SelectValue>{method}</SelectValue>
							</SelectTrigger>
							<SelectContent>
								{["GET", "POST", "PUT", "PATCH", "DELETE"].map((m) => (
									<SelectItem key={m} value={m}>
										{m}
									</SelectItem>
								))}
							</SelectContent>
						</Select>
					</div>
					<div className="space-y-1.5">
						<Label>{t("automation.nodeConfig.action.urlLabel")}</Label>
						<Input
							value={url}
							onChange={(e) => setUrl(e.target.value)}
							placeholder={t("automation.nodeConfig.action.urlPlaceholder")}
							disabled={!canEdit}
						/>
					</div>
				</div>
				<p className="text-xs text-muted-foreground">
					{t("automation.nodeConfig.action.variablesHint")}
				</p>
				<div className="space-y-1.5">
					<Label>{t("automation.nodeConfig.action.headersLabel")}</Label>
					{headerRows.map((row, i) => (
						<div
							// biome-ignore lint/suspicious/noArrayIndexKey: header rows aren't stable input keys until saved
							key={i}
							className="flex items-center gap-1.5"
						>
							<Input
								value={row.key}
								onChange={(e) =>
									setHeaderRows((prev) =>
										prev.map((r, idx) =>
											idx === i ? { ...r, key: e.target.value } : r,
										),
									)
								}
								placeholder={t(
									"automation.nodeConfig.action.headerKeyPlaceholder",
								)}
								disabled={!canEdit}
								className="h-7 text-xs"
							/>
							<Input
								value={row.value}
								onChange={(e) =>
									setHeaderRows((prev) =>
										prev.map((r, idx) =>
											idx === i ? { ...r, value: e.target.value } : r,
										),
									)
								}
								placeholder={t(
									"automation.nodeConfig.action.headerValuePlaceholder",
								)}
								disabled={!canEdit}
								className="h-7 text-xs"
							/>
							{canEdit && (
								<button
									type="button"
									onClick={() =>
										setHeaderRows((prev) => prev.filter((_, idx) => idx !== i))
									}
									className="shrink-0 text-muted-foreground hover:text-destructive"
								>
									<Trash2 className="size-3.5" />
								</button>
							)}
						</div>
					))}
					{canEdit && (
						<Button
							variant="outline"
							size="sm"
							className="w-full gap-1.5"
							onClick={() =>
								setHeaderRows((prev) => [...prev, { key: "", value: "" }])
							}
						>
							<Plus className="size-3.5" />
							{t("automation.nodeConfig.action.addHeader")}
						</Button>
					)}
				</div>
				<div className="space-y-1.5">
					<Label>{t("automation.nodeConfig.action.bodyLabel")}</Label>
					<Textarea
						value={body}
						onChange={(e) => setBody(e.target.value)}
						rows={4}
						className="font-mono text-xs"
						disabled={!canEdit}
					/>
				</div>
				{canEdit && (
					<SaveButton
						saving={saving}
						disabled={!method || !url.trim()}
						onClick={() =>
							onSave({
								method,
								url: url.trim(),
								headers: headersObject(),
								body,
							})
						}
					/>
				)}
			</div>
		);
	}

	// update_task: dynamic field-update rows. Add a field via the picker,
	// which pairs it with a type-appropriate value editor below; remove it
	// via the trash icon. Fields never added here are left untouched on
	// the task (see TaskFieldUpdate — unset ≠ cleared).
	const selectedCustomFieldKeys = Object.keys(fields.custom_fields ?? {});
	const addableFields = fieldOrder.filter((k) => !enabled.has(k));

	function fieldLabel(key: UpdatableField): string {
		if (key === "custom_fields") {
			return t("automation.nodeConfig.action.customFieldsLabel");
		}
		if (key === "description") {
			return t("automation.nodeConfig.action.descriptionLabel");
		}
		return t(`automation.nodeConfig.condition.fields.${key}`);
	}

	function renderFieldEditor(key: UpdatableField) {
		switch (key) {
			case "title":
				return (
					<Input
						value={fields.title ?? ""}
						onChange={(e) => setFieldValue("title", e.target.value)}
						placeholder={
							isCreate
								? t("automation.nodeConfig.action.createTitlePlaceholder")
								: undefined
						}
						disabled={!canEdit}
						className="h-7 text-xs"
					/>
				);
			case "description":
				return (
					<Textarea
						value={blocksToPlainText(fields.description)}
						onChange={(e) =>
							setFieldValue("description", plainTextToBlocks(e.target.value))
						}
						rows={4}
						disabled={!canEdit}
						className="text-xs"
					/>
				);
			case "status_id":
				return (
					<Select
						value={fields.status_id ?? ""}
						onValueChange={(v) => setFieldValue("status_id", v ?? undefined)}
						disabled={!canEdit}
					>
						<SelectTrigger className="h-7 w-full text-xs">
							<SelectValue>
								{statuses.find((s) => s.id === fields.status_id)?.name}
							</SelectValue>
						</SelectTrigger>
						<SelectContent>
							{statuses.map((s) => (
								<SelectItem key={s.id} value={s.id}>
									{s.name}
								</SelectItem>
							))}
						</SelectContent>
					</Select>
				);
			case "task_type_id":
				return (
					<Select
						value={fields.task_type_id ?? ""}
						onValueChange={(v) => setFieldValue("task_type_id", v ?? undefined)}
						disabled={!canEdit}
					>
						<SelectTrigger className="h-7 w-full text-xs">
							<SelectValue>
								{taskTypes.find((tt) => tt.id === fields.task_type_id)?.name}
							</SelectValue>
						</SelectTrigger>
						<SelectContent>
							{taskTypes.map((tt) => (
								<SelectItem key={tt.id} value={tt.id}>
									{tt.name}
								</SelectItem>
							))}
						</SelectContent>
					</Select>
				);
			case "assignee_ids":
				return (
					<MemberListPicker
						projectId={projectId}
						value={fields.assignee_ids ?? []}
						onChange={(ids) =>
							setFieldValue("assignee_ids", ids.length > 0 ? ids : undefined)
						}
						canEdit={canEdit}
					/>
				);
			case "importance":
				return (
					<Select
						value={getImportanceBucket(fields.importance ?? 0).toString()}
						onValueChange={(v) =>
							v &&
							setFieldValue(
								"importance",
								IMPORTANCE_BUCKET_VALUES[Number(v)] ?? 0,
							)
						}
						disabled={!canEdit}
					>
						<SelectTrigger className="h-7 w-full text-xs">
							<SelectValue>
								{(() => {
									const level = PRIORITY_LEVELS.find(
										(l) =>
											l.value.toString() ===
											getImportanceBucket(fields.importance ?? 0).toString(),
									);
									return level ? t(level.labelKey) : undefined;
								})()}
							</SelectValue>
						</SelectTrigger>
						<SelectContent>
							{PRIORITY_LEVELS.map((level) => (
								<SelectItem key={level.value} value={level.value.toString()}>
									{t(level.labelKey)}
								</SelectItem>
							))}
						</SelectContent>
					</Select>
				);
			case "story_points":
				return (
					<Input
						type="number"
						value={fields.story_points ?? ""}
						onChange={(e) =>
							setFieldValue(
								"story_points",
								e.target.value ? Number(e.target.value) : undefined,
							)
						}
						disabled={!canEdit}
						className="h-7 text-xs"
					/>
				);
			case "tags":
				return (
					<Input
						value={(fields.tags ?? []).join(", ")}
						onChange={(e) =>
							setFieldValue(
								"tags",
								e.target.value
									.split(",")
									.map((s) => s.trim())
									.filter(Boolean),
							)
						}
						placeholder={t("automation.nodeConfig.action.tagLabel")}
						disabled={!canEdit}
						className="h-7 text-xs"
					/>
				);
			case "reporter_id":
				return (
					<MemberSelect
						projectId={projectId}
						value={fields.reporter_id ?? ""}
						onChange={(v) => setFieldValue("reporter_id", v || undefined)}
						disabled={!canEdit}
						size="sm"
					/>
				);
			case "sprint_id":
				return (
					<SprintSelect
						projectId={projectId}
						value={fields.sprint_id ?? ""}
						onChange={(v) => setFieldValue("sprint_id", v || undefined)}
						disabled={!canEdit}
						className="h-7 text-xs"
					/>
				);
			case "parent_task_id":
				return (
					<TargetTaskPicker
						projectId={projectId}
						value={fields.parent_task_id ?? ""}
						onChange={(taskId) => setFieldValue("parent_task_id", taskId)}
						canEdit={canEdit}
					/>
				);
			case "start_date":
				return (
					<Input
						type="date"
						value={toDateInputValue(fields.start_date)}
						onChange={(e) =>
							setFieldValue("start_date", fromDateInputValue(e.target.value))
						}
						disabled={!canEdit}
						className="h-7 text-xs"
					/>
				);
			case "due_date":
				return (
					<Input
						type="date"
						value={toDateInputValue(fields.due_date)}
						onChange={(e) =>
							setFieldValue("due_date", fromDateInputValue(e.target.value))
						}
						disabled={!canEdit}
						className="h-7 text-xs"
					/>
				);
			case "custom_fields":
				return (
					<div className="space-y-1.5">
						<Select
							value=""
							onValueChange={(v) => {
								if (!v) return;
								setFieldValue("custom_fields", {
									...fields.custom_fields,
									[v]: "",
								});
							}}
							disabled={!canEdit}
						>
							<SelectTrigger className="h-7 w-full text-xs">
								<SelectValue
									placeholder={t("automation.nodeConfig.action.addCustomField")}
								/>
							</SelectTrigger>
							<SelectContent>
								{customFields
									.filter(
										(cf) => !selectedCustomFieldKeys.includes(cf.field_key),
									)
									.map((cf) => (
										<SelectItem key={cf.id} value={cf.field_key}>
											{cf.display_name}
										</SelectItem>
									))}
							</SelectContent>
						</Select>
						{selectedCustomFieldKeys.map((key) => {
							const def = customFields.find((cf) => cf.field_key === key);
							return (
								<div key={key} className="flex items-center gap-1.5">
									<span className="w-1/3 shrink-0 truncate text-[10px] text-muted-foreground">
										{def?.display_name ?? key}
									</span>
									<Input
										value={String(fields.custom_fields?.[key] ?? "")}
										onChange={(e) =>
											setFieldValue("custom_fields", {
												...fields.custom_fields,
												[key]: e.target.value,
											})
										}
										disabled={!canEdit}
										className="h-7 text-xs"
									/>
									{canEdit && (
										<button
											type="button"
											onClick={() => {
												const next = { ...fields.custom_fields };
												delete next[key];
												setFieldValue("custom_fields", next);
											}}
											className="shrink-0 text-muted-foreground hover:text-destructive"
										>
											<Trash2 className="size-3.5" />
										</button>
									)}
								</div>
							);
						})}
					</div>
				);
			default:
				return null;
		}
	}

	return (
		<div className="space-y-3">
			<p className="text-xs text-muted-foreground">
				{t(
					isCreate
						? "automation.nodeConfig.action.createTaskHint"
						: "automation.nodeConfig.action.updateTaskHint",
				)}{" "}
				{t("automation.nodeConfig.action.variablesHint")}
			</p>
			{isCreate && (
				<p className="text-xs text-muted-foreground">
					{t("automation.nodeConfig.action.createTaskStandaloneHint")}
				</p>
			)}
			{canEdit && addableFields.length > 0 && (
				<Select
					value=""
					onValueChange={(v) => {
						if (!v) return;
						toggleField(v as UpdatableField, true);
					}}
				>
					<SelectTrigger className="h-7 w-full text-xs">
						<SelectValue
							placeholder={t("automation.nodeConfig.action.addFieldToUpdate")}
						/>
					</SelectTrigger>
					<SelectContent>
						{addableFields.map((key) => (
							<SelectItem key={key} value={key}>
								{fieldLabel(key)}
							</SelectItem>
						))}
					</SelectContent>
				</Select>
			)}
			{fieldOrder
				.filter((key) => enabled.has(key))
				.map((key) => {
					const op = rows.ops[key] ?? "set";
					const available = fieldOpsFor(key, isCreate);
					return (
						<DynamicFieldRow
							key={key}
							label={fieldLabel(key)}
							onRemove={() => toggleField(key, false)}
							removable={!(isCreate && key === "title")}
							canEdit={canEdit}
							operation={
								available.length > 1 ? (
									<FieldOperationSelect
										fieldKey={key}
										value={op}
										options={available}
										onChange={(v) => setFieldOp(key, v)}
										canEdit={canEdit}
									/>
								) : undefined
							}
						>
							{op === "clear" ? (
								<p className="text-xs text-muted-foreground">
									{t("automation.nodeConfig.action.clearHint")}
								</p>
							) : op === "task" || op === "parent" || op === "now" ? (
								<DynamicSourceEditor
									fieldKey={key}
									op={op}
									value={rows.dyn[key]}
									onChange={(patch) => setFieldDynamic(key, patch)}
									canEdit={canEdit}
								/>
							) : (
								renderFieldEditor(key)
							)}
						</DynamicFieldRow>
					);
				})}
			{isCreate && (
				<div className="space-y-1.5">
					<Label className="text-xs">
						{t("automation.nodeConfig.action.createLinkLabel")}
					</Label>
					<Select
						value={createLink || "__none__"}
						onValueChange={(v) =>
							setCreateLink(!v || v === "__none__" ? "" : v)
						}
						disabled={!canEdit}
					>
						<SelectTrigger className="h-7 w-full text-xs">
							<SelectValue>
								{createLink
									? t(
											`automation.nodeConfig.action.linkTypes.${createLink as LinkType}`,
										)
									: t("automation.nodeConfig.action.createLinkNone")}
							</SelectValue>
						</SelectTrigger>
						<SelectContent>
							<SelectItem value="__none__">
								{t("automation.nodeConfig.action.createLinkNone")}
							</SelectItem>
							{LINK_TYPES.map((lt) => (
								<SelectItem key={lt} value={lt}>
									{t(`automation.nodeConfig.action.linkTypes.${lt}`)}
								</SelectItem>
							))}
						</SelectContent>
					</Select>
					<p className="text-xs text-muted-foreground">
						{t("automation.nodeConfig.action.createLinkHint")}
					</p>
				</div>
			)}
			<ActionTargetField
				projectId={projectId}
				target={target}
				onChange={setTarget}
				canEdit={canEdit}
				labelKey={
					isCreate
						? "automation.nodeConfig.action.createParentLabel"
						: undefined
				}
			/>
			{canEdit && (
				<SaveButton
					saving={saving}
					disabled={
						isCreate
							? !(fields.title ?? "").trim()
							: enabled.size === 0 ||
								[...enabled].some((k) => !fieldRowComplete(rows, k))
					}
					onClick={() => {
						const built = buildFieldConfig(rows, fieldOrder);
						if (isCreate) {
							const { title: _title, ...rest } = built;
							onSave({
								create: {
									...rest,
									title: (fields.title ?? "").trim(),
									link: createLink || undefined,
								},
								target,
							});
							return;
						}
						onSave({ update: built, target });
					}}
				/>
			)}
		</div>
	);
}

// DynamicFieldRow pairs a field's label + value editor with a remove
// button — matches TaskFieldUpdate's "unset = untouched" semantics: a
// removed field is never sent, not sent-as-empty. Styled as a small card
// (mirrors the condition-branch cards above) so a multi-field update
// reads as a stack of distinct edits rather than a flat form.
function DynamicFieldRow({
	label,
	onRemove,
	removable = true,
	operation,
	canEdit,
	children,
}: {
	label: string;
	onRemove: () => void;
	removable?: boolean;
	/** The row's "how to apply" control, shown beside the label. */
	operation?: React.ReactNode;
	canEdit: boolean;
	children: React.ReactNode;
}) {
	return (
		<div className="group space-y-1.5 rounded-lg border border-border/60 bg-muted/20 p-2.5 transition-colors hover:border-border">
			<div className="flex items-center justify-between gap-2">
				<Label className="text-xs font-medium">{label}</Label>
				<div className="ml-auto flex items-center gap-1">{operation}</div>
				{canEdit && removable && (
					<button
						type="button"
						onClick={onRemove}
						className="shrink-0 rounded-md p-1 text-muted-foreground opacity-60 transition-opacity hover:bg-destructive/10 hover:text-destructive hover:opacity-100 group-hover:opacity-100"
					>
						<Trash2 className="size-3.5" />
					</button>
				)}
			</div>
			{children}
		</div>
	);
}

// The small "how to apply" dropdown in a field row's header: set / add /
// remove / clear / copy from the triggering task or its parent / today.
function FieldOperationSelect({
	fieldKey,
	value,
	options,
	onChange,
	canEdit,
}: {
	fieldKey: string;
	value: FieldOp;
	options: FieldOp[];
	onChange: (op: FieldOp) => void;
	canEdit: boolean;
}) {
	const { t } = useTranslation("projects");
	const isList = fieldKey === "tags" || fieldKey === "assignee_ids";
	const label = (op: FieldOp): string =>
		t(
			(op === "set" && isList
				? "automation.nodeConfig.action.ops.replace"
				: `automation.nodeConfig.action.ops.${op}`) as "automation.nodeConfig.action.ops.set",
		);
	return (
		<Select
			value={value}
			onValueChange={(v) => v && onChange(v as FieldOp)}
			disabled={!canEdit}
		>
			<SelectTrigger
				aria-label={t("automation.nodeConfig.action.opsLabel")}
				className="h-6 gap-1 border-0 bg-muted/60 px-2 text-[11px] shadow-none"
			>
				<SelectValue>{label(value)}</SelectValue>
			</SelectTrigger>
			<SelectContent align="end">
				{options.map((op) => (
					<SelectItem key={op} value={op}>
						{label(op)}
					</SelectItem>
				))}
			</SelectContent>
		</Select>
	);
}

// The body of a field row whose value is computed when the automation runs:
// which field of the source to copy (when more than one makes sense) and, for
// dates, how many days to shift it.
function DynamicSourceEditor({
	fieldKey,
	op,
	value,
	onChange,
	canEdit,
}: {
	fieldKey: string;
	op: "task" | "parent" | "now";
	value: DynamicValue | undefined;
	onChange: (patch: Partial<DynamicValue>) => void;
	canEdit: boolean;
}) {
	const { t } = useTranslation("projects");
	const sources = DYNAMIC_FIELD_SOURCES[fieldKey] ?? [fieldKey];
	const isDate = fieldKey === "start_date" || fieldKey === "due_date";
	const sourceField = value?.field ?? fieldKey;
	return (
		<div className="space-y-2">
			{op !== "now" && sources.length > 1 && (
				<div className="space-y-1">
					<Label className="text-[10px] text-muted-foreground">
						{t("automation.nodeConfig.action.dynamicFieldLabel")}
					</Label>
					<Select
						value={sourceField}
						onValueChange={(v) => v && onChange({ source: op, field: v })}
						disabled={!canEdit}
					>
						<SelectTrigger className="h-7 w-full text-xs">
							<SelectValue>
								{t(
									`automation.nodeConfig.condition.fields.${sourceField as ConditionField}`,
								)}
							</SelectValue>
						</SelectTrigger>
						<SelectContent>
							{sources.map((f) => (
								<SelectItem key={f} value={f}>
									{t(
										`automation.nodeConfig.condition.fields.${f as ConditionField}`,
									)}
								</SelectItem>
							))}
						</SelectContent>
					</Select>
				</div>
			)}
			{isDate && (
				<div className="space-y-1">
					<Label className="text-[10px] text-muted-foreground">
						{t("automation.nodeConfig.action.offsetDaysLabel")}
					</Label>
					<Input
						type="number"
						step={1}
						value={value?.offset_days ?? 0}
						onChange={(e) =>
							onChange({
								source: op,
								offset_days: Math.trunc(Number(e.target.value) || 0),
							})
						}
						disabled={!canEdit}
						className="h-7 text-xs"
					/>
					<p className="text-[11px] text-muted-foreground">
						{t("automation.nodeConfig.action.offsetDaysHint")}
					</p>
				</div>
			)}
			<p className="text-[11px] text-muted-foreground">
				{t(`automation.nodeConfig.action.dynamicHint.${op}`)}
			</p>
		</div>
	);
}

// A list of project members with an "add" picker underneath — assignees of
// update_task, extra recipients of notify.
function MemberListPicker({
	projectId,
	value,
	onChange,
	canEdit,
}: {
	projectId: string;
	value: string[];
	onChange: (ids: string[]) => void;
	canEdit: boolean;
}) {
	const { t } = useTranslation("projects");
	const getMember = useMemberDirectory(projectId);
	return (
		<div className="space-y-1.5">
			{value.length > 0 && (
				<div className="flex flex-wrap gap-1">
					{value.map((id) => {
						const m = getMember(id);
						return (
							<Badge key={id} variant="secondary" className="gap-1 pr-1">
								{m ? m.full_name || m.username : id.slice(0, 8)}
								{canEdit && (
									<button
										type="button"
										aria-label={t("automation.nodeConfig.action.removeMember")}
										onClick={() => onChange(value.filter((x) => x !== id))}
										className="rounded-sm p-0.5 hover:bg-destructive/10 hover:text-destructive"
									>
										<X className="size-3" />
									</button>
								)}
							</Badge>
						);
					})}
				</div>
			)}
			{canEdit && (
				<MemberSelect
					projectId={projectId}
					value=""
					onChange={(id) =>
						id && !value.includes(id) && onChange([...value, id])
					}
					size="sm"
					placeholder={t("automation.nodeConfig.action.addMember")}
				/>
			)}
		</div>
	);
}

// The "applies to" picker as a labelled form section — shared by the action
// forms that retarget onto another task.
function ActionTargetField({
	projectId,
	target,
	onChange,
	canEdit,
	labelKey = "automation.nodeConfig.target.label",
}: {
	projectId: string;
	target: TaskTarget | undefined;
	onChange: (target: TaskTarget | undefined) => void;
	canEdit: boolean;
	labelKey?: string;
}) {
	const { t } = useTranslation("projects");
	return (
		<div className="space-y-1">
			<Label className="text-[10px] text-muted-foreground">
				{t(labelKey as "automation.nodeConfig.target.label")}
			</Label>
			<TaskTargetSelector
				projectId={projectId}
				target={target}
				onChange={onChange}
				canEdit={canEdit}
			/>
		</div>
	);
}

function SaveButton({
	onClick,
	saving,
	disabled,
}: {
	onClick: () => void;
	saving?: boolean;
	disabled?: boolean;
}) {
	const { t } = useTranslation("projects");
	return (
		<Button
			size="sm"
			className="w-full"
			disabled={saving || disabled}
			onClick={onClick}
		>
			{t("automation.nodeConfig.save")}
		</Button>
	);
}
