import type { PacaConfig, SuccessEnvelope } from "../types/index.js";
import { apiPath } from "../utils/api-path.js";
import { formatApiRequestError } from "../utils/index.js";
import { authHeader } from "./auth-header.js";
import { type Page, type PageOptions, toPage, withPaging } from "./paginate.js";

export interface AgentSummary {
	id: string;
	name: string;
	handle: string;
	agent_type: string;
	agent_scope?: string;
	description?: string;
	member_id?: string;
}

/**
 * API client for project Agent reads. Kept separate from the config-bundle
 * client because it serves the agent list, not bundle operations.
 */
export class PacaAPIAgentClient {
	private config: PacaConfig;

	constructor(config: PacaConfig) {
		this.config = config;
	}

	private async get(path: string): Promise<any> {
		const response = await fetch(`${this.config.baseURL}${path}`, {
			method: "GET",
			headers: {
				"Content-Type": "application/json",
				...authHeader(this.config.apiKey),
			},
		});

		if (!response.ok) {
			const errorText = await response.text();
			throw new Error(
				formatApiRequestError(response.status, response.statusText, errorText),
			);
		}

		const jsonResponse = await response.json();
		if (
			jsonResponse &&
			typeof jsonResponse === "object" &&
			"success" in jsonResponse
		) {
			const envelope = jsonResponse as SuccessEnvelope<any>;
			if (envelope.success) {
				return envelope.data;
			}
		}
		return jsonResponse;
	}

	async listAgents(
		projectId: string,
		opts: PageOptions & { search?: string } = {},
	): Promise<Page<AgentSummary>> {
		let path = apiPath`/api/v1/projects/${projectId}/agents`;
		const search = opts.search?.trim();
		if (search) {
			path += `?search=${encodeURIComponent(search)}`;
		}
		return toPage<AgentSummary>(await this.get(withPaging(path, opts)));
	}
}
