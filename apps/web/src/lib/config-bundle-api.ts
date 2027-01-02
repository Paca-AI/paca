import { apiClient } from "./api-client";
import type { SuccessEnvelope } from "./api-error";

// Configuration bundles (`paca.config/v1`) expose three project-scoped
// endpoints under `/projects/{projectId}/config-bundles`: export Agents and
// Automations as JSON, preview an uploaded bundle, and apply it. Secrets
// never travel in a bundle; only their names do.

export const CONFIG_BUNDLE_MAX_FILE_BYTES = 1 << 20; // 1 MB, same cap as the API

export interface ConfigBundleEnvVar {
	key: string;
	required?: boolean;
}

export interface ConfigBundleMCPServer {
	name: string;
	type: string;
	command?: string;
	args?: string[];
	url?: string;
	env?: ConfigBundleEnvVar[];
}

export interface ConfigBundleSkill {
	name: string;
	content: string;
}

export interface ConfigBundleLimits {
	parallelism?: number;
	max_iterations?: number;
	timeout_minutes?: number;
}

export interface ConfigBundleAgentSpec {
	name: string;
	handle: string;
	agent_type: string;
	cli_provider?: string;
	cli_model?: string;
	llm_provider?: string;
	llm_model?: string;
	llm_base_url?: string;
	system_prompt?: string;
	limits?: ConfigBundleLimits;
	mcp_servers?: ConfigBundleMCPServer[];
	skills?: ConfigBundleSkill[];
	env_vars?: ConfigBundleEnvVar[];
	role_names?: string[];
}

export interface ConfigBundleAutomationNode {
	key: string;
	kind: string;
	type: string;
	config?: Record<string, unknown>;
	pos_x: number;
	pos_y: number;
}

export interface ConfigBundleAutomationEdge {
	from: string;
	to: string;
	source_handle?: string;
}

export interface ConfigBundleAutomationSpec {
	name: string;
	description?: string;
	nodes?: ConfigBundleAutomationNode[];
	edges?: ConfigBundleAutomationEdge[];
}

export interface ConfigBundleAgentResource {
	key: string;
	kind: "agent";
	spec: ConfigBundleAgentSpec;
}

export interface ConfigBundleAutomationResource {
	key: string;
	kind: "automation";
	spec: ConfigBundleAutomationSpec;
}

export type ConfigBundleResource =
	| ConfigBundleAgentResource
	| ConfigBundleAutomationResource;

export interface ConfigBundle {
	schema: string;
	source?: { instance?: string; project?: string; exported_at?: string };
	resources: ConfigBundleResource[];
	references?: { from: string; to: string }[];
	secrets_required?: string[];
}

export interface ConfigBundleExportInput {
	agent_ids?: string[];
	automation_ids?: string[];
}

export interface ConfigBundleImportInput {
	bundle: string;
	handle_overrides?: Record<string, string>;
	role_ids: string[];
	default_environment_id?: string;
}

export interface ConfigBundleResourcePreview {
	key: string;
	kind?: string;
	name?: string;
	handle: string;
	action: string;
	handle_conflict: boolean;
	warnings?: string[];
	errors?: string[];
}

export interface ConfigBundlePreview {
	can_apply: boolean;
	/** null when validation fails before any resource is processed. */
	resources: ConfigBundleResourcePreview[] | null;
	secrets_required?: string[];
	warnings?: string[];
	errors?: string[];
}

export interface ConfigBundleAppliedAgent {
	id: string;
	handle: string;
	name: string;
}

export interface ConfigBundleAppliedAutomation {
	id: string;
	name: string;
}

export interface ConfigBundleApplyResult {
	agents: ConfigBundleAppliedAgent[] | null;
	automations?: ConfigBundleAppliedAutomation[] | null;
	secrets_required?: string[];
	llm_key_required?: string[];
}

function base(projectId: string): string {
	return `/projects/${projectId}/config-bundles`;
}

/** Exports selected agents and/or automations as a paca.config/v1 bundle. */
export async function exportConfigBundle(
	projectId: string,
	input: ConfigBundleExportInput,
): Promise<ConfigBundle> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<ConfigBundle>>(
		`${base(projectId)}/export`,
		input,
	);
	return data.data;
}

/** Exports the given agents of a project as a paca.config/v1 bundle. */
export async function exportAgentsBundle(
	projectId: string,
	agentIds: string[],
): Promise<ConfigBundle> {
	return exportConfigBundle(projectId, { agent_ids: agentIds });
}

/** Validates a bundle and reports what an apply would do; writes nothing. */
export async function previewConfigBundle(
	projectId: string,
	input: ConfigBundleImportInput,
): Promise<ConfigBundlePreview> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<ConfigBundlePreview>
	>(`${base(projectId)}/preview`, input);
	return data.data;
}

/** Imports a bundle into the project in one transaction. */
export async function applyConfigBundle(
	projectId: string,
	input: ConfigBundleImportInput,
): Promise<ConfigBundleApplyResult> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<ConfigBundleApplyResult>
	>(`${base(projectId)}/apply`, input);
	return data.data;
}

/** Starts a browser download of a bundle as a pretty-printed JSON file. */
export function downloadConfigBundle(
	bundle: ConfigBundle,
	fileName: string,
): void {
	const blob = new Blob([`${JSON.stringify(bundle, null, 2)}\n`], {
		type: "application/json",
	});
	const url = URL.createObjectURL(blob);
	const anchor = document.createElement("a");
	anchor.href = url;
	anchor.download = fileName;
	document.body.appendChild(anchor);
	anchor.click();
	anchor.remove();
	URL.revokeObjectURL(url);
}

/** A message about one n8n node, or about the whole workflow without `node`. */
export interface N8nImportIssue {
	node?: string;
	type?: string;
	message: string;
}

/** `kind` and `type` are missing when the node has no equivalent in Paca. */
export type N8nImportNode = {
	key: string;
	name: string;
	source_type: string;
} & (
	| { kind: "trigger"; type: "cron" | "api_trigger" }
	| { kind: "condition"; type: "condition" }
	| { kind: "action"; type: "call_api" | "update_task" | "wait" }
	| { kind?: undefined; type?: undefined }
);

export interface N8nImportPreview {
	can_apply: boolean;
	name: string;
	name_conflict: boolean;
	nodes: N8nImportNode[];
	edges: ConfigBundleAutomationEdge[] | null;
	warnings?: N8nImportIssue[];
	unsupported?: N8nImportIssue[];
	secrets_required?: string[];
	errors?: string[];
}

export interface N8nImportInput {
	/** The exported workflow file, as text. */
	workflow: string;
	/** Replaces the name of the workflow when it is not empty. */
	name?: string;
}

/** Converts an n8n workflow and reports the result. Never writes anything. */
export async function previewN8nWorkflow(
	projectId: string,
	input: N8nImportInput,
): Promise<N8nImportPreview> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<N8nImportPreview>
	>(`${base(projectId)}/n8n/preview`, input);
	return data.data;
}

/** Creates one inactive automation from an n8n workflow. */
export async function applyN8nWorkflow(
	projectId: string,
	input: N8nImportInput,
): Promise<ConfigBundleApplyResult> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<ConfigBundleApplyResult>
	>(`${base(projectId)}/n8n/apply`, input);
	return data.data;
}
