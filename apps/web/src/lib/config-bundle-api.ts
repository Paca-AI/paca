import { apiClient } from "./api-client";
import type { SuccessEnvelope } from "./api-error";

// Configuration bundles (`paca.config/v1`) expose three project-scoped
// endpoints under `/projects/{projectId}/config-bundles`: export an agent's
// configuration as JSON, preview an uploaded bundle, and apply it. Secrets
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

export interface ConfigBundleResource {
	key: string;
	kind: string;
	spec: ConfigBundleAgentSpec;
}

export interface ConfigBundle {
	schema: string;
	source?: { instance?: string; project?: string; exported_at?: string };
	resources: ConfigBundleResource[];
	references?: { from: string; to: string }[];
	secrets_required?: string[];
}

export interface ConfigBundleImportInput {
	bundle: string;
	handle_overrides?: Record<string, string>;
	role_ids: string[];
	default_environment_id?: string;
}

export interface ConfigBundleResourcePreview {
	key: string;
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

export interface ConfigBundleApplyResult {
	agents: ConfigBundleAppliedAgent[] | null;
	secrets_required?: string[];
	llm_key_required?: string[];
}

function base(projectId: string): string {
	return `/projects/${projectId}/config-bundles`;
}

/** Exports the given agents of a project as a paca.config/v1 bundle. */
export async function exportAgentsBundle(
	projectId: string,
	agentIds: string[],
): Promise<ConfigBundle> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<ConfigBundle>>(
		`${base(projectId)}/export`,
		{ agent_ids: agentIds },
	);
	return data.data;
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
