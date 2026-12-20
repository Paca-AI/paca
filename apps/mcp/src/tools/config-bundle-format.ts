import type {
	ConfigBundleApplyResult,
	ConfigBundleImportInput,
	ConfigBundlePreview,
	ConfigBundleResourcePreview,
} from "../api/index.js";

export function formatPreview(preview: ConfigBundlePreview): string {
	const lines = [`Can apply: ${preview.can_apply ? "yes" : "no"}`];
	if (preview.resources === null) {
		lines.push(
			"Resources: none (validation failed before resources were processed)",
		);
	} else if (preview.resources.length === 0) {
		lines.push("Resources: none");
	} else {
		lines.push("Resources:");
		for (const resource of preview.resources) {
			lines.push(formatResourcePreview(resource));
		}
	}
	if (preview.secrets_required?.length) {
		lines.push(`Secrets required: ${preview.secrets_required.join(", ")}`);
	}
	if (preview.warnings?.length) {
		lines.push(`Warnings: ${preview.warnings.join("; ")}`);
	}
	if (preview.errors?.length) {
		lines.push(`Errors: ${preview.errors.join("; ")}`);
	}
	return lines.join("\n");
}

function formatResourcePreview(resource: ConfigBundleResourcePreview): string {
	const conflict = resource.handle_conflict ? ", HANDLE CONFLICT" : "";
	const detail =
		resource.kind === "automation"
			? `name=${resource.name ?? ""}`
			: `handle=${resource.handle}${conflict}`;
	const lines = [`- ${resource.key}: action=${resource.action}, ${detail}`];
	if (resource.warnings?.length) {
		lines.push(`  warnings: ${resource.warnings.join("; ")}`);
	}
	if (resource.errors?.length) {
		lines.push(`  errors: ${resource.errors.join("; ")}`);
	}
	return lines.join("\n");
}

export function formatApplyResult(result: ConfigBundleApplyResult): string {
	const lines = ["Configuration bundle applied."];
	if (!result.agents || result.agents.length === 0) {
		lines.push("Agents created: none");
	} else {
		lines.push("Agents created:");
		for (const agent of result.agents) {
			lines.push(`- ${agent.name} (${agent.handle}) - ID: ${agent.id}`);
		}
	}
	if (result.automations && result.automations.length > 0) {
		lines.push("Automations created (inactive):");
		for (const automation of result.automations) {
			lines.push(`- ${automation.name} - ID: ${automation.id}`);
		}
	}
	if (result.secrets_required?.length) {
		lines.push(`Secrets required: ${result.secrets_required.join(", ")}`);
	}
	if (result.llm_key_required?.length) {
		lines.push(`LLM API keys required: ${result.llm_key_required.join(", ")}`);
	}
	return lines.join("\n");
}

export function toImportInput(input: {
	bundle: string;
	roleIds: string[];
	handleOverrides?: Record<string, string>;
	defaultEnvironmentId?: string;
}): ConfigBundleImportInput {
	const mapped: ConfigBundleImportInput = {
		bundle: input.bundle,
		role_ids: input.roleIds,
	};
	if (input.handleOverrides !== undefined) {
		mapped.handle_overrides = input.handleOverrides;
	}
	if (input.defaultEnvironmentId !== undefined) {
		mapped.default_environment_id = input.defaultEnvironmentId;
	}
	return mapped;
}
