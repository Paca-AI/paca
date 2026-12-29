import type {
	AddMemberInput,
	CreateCustomFieldInput,
	CreateRoleInput,
	CreateTaskStatusInput,
	CreateTaskTypeInput,
	CustomFieldDefinition,
	PacaConfig,
	ProjectMember,
	ProjectRole,
	ReplaceMemberRolesInput,
	SuccessEnvelope,
	TaskStatus,
	TaskType,
	UpdateCustomFieldInput,
	UpdateRoleInput,
	UpdateTaskStatusInput,
	UpdateTaskTypeInput,
} from "../types/index.js";
import { apiPath } from "../utils/api-path.js";
import { formatApiRequestError } from "../utils/index.js";
import { authHeader } from "./auth-header.js";
import { type Page, type PageOptions, toPage, withPaging } from "./paginate.js";

/**
 * Extended API client methods for additional Paca endpoints.
 * This extends the base PacaAPIClient with additional functionality.
 */
export class PacaAPIExtendedClient {
	private config: PacaConfig;

	constructor(config: PacaConfig) {
		this.config = config;
	}

	/**
	 * Makes an HTTP request to the Paca API.
	 * Handles SuccessEnvelope wrapper by extracting data.data.
	 */
	private async request(
		method: string,
		path: string,
		body?: any,
	): Promise<any> {
		const url = `${this.config.baseURL}${path}`;
		const headers: Record<string, string> = {
			"Content-Type": "application/json",
			...authHeader(this.config.apiKey),
		};

		const options: RequestInit = {
			method,
			headers,
		};

		if (body) {
			options.body = JSON.stringify(body);
		}

		const response = await fetch(url, options);

		if (!response.ok) {
			const errorText = await response.text();
			throw new Error(
				formatApiRequestError(response.status, response.statusText, errorText),
			);
		}

		if (response.status === 204) {
			return undefined;
		}

		const jsonResponse = await response.json();

		// Handle SuccessEnvelope wrapper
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

		// Fallback for responses not wrapped in SuccessEnvelope
		return jsonResponse;
	}

	private async get(path: string): Promise<any> {
		return this.request("GET", path);
	}

	private async post(path: string, body: any): Promise<any> {
		return this.request("POST", path, body);
	}

	private async patch(path: string, body: any): Promise<any> {
		return this.request("PATCH", path, body);
	}

	private async delete(path: string): Promise<any> {
		return this.request("DELETE", path);
	}

	private async put(path: string, body: any): Promise<any> {
		return this.request("PUT", path, body);
	}

	// ==================== Project Members ====================

	async listProjectMembers(
		projectId: string,
		opts: PageOptions & { search?: string } = {},
	): Promise<Page<ProjectMember>> {
		const path = apiPath`/api/v1/projects/${projectId}/members`;
		return toPage<ProjectMember>(
			await this.get(
				withPaging(
					opts.search
						? `${path}?search=${encodeURIComponent(opts.search)}`
						: path,
					opts,
				),
			),
		);
	}

	async addProjectMember(
		projectId: string,
		input: AddMemberInput,
	): Promise<ProjectMember> {
		return this.post(apiPath`/api/v1/projects/${projectId}/members`, input);
	}

	/** Returns the caller's effective IAM actions in the project. */
	async getMyProjectPermissions(projectId: string): Promise<string[]> {
		const response = await this.get(
			apiPath`/api/v1/projects/${projectId}/members/me/permissions`,
		);
		return response.actions || [];
	}

	/** Replaces the set of roles the member holds in the project. */
	async updateProjectMemberRole(
		projectId: string,
		memberId: string,
		input: ReplaceMemberRolesInput,
	): Promise<ProjectRole[]> {
		return this.put(
			apiPath`/api/v1/projects/${projectId}/members/${memberId}/roles`,
			input,
		);
	}

	async removeProjectMember(
		projectId: string,
		memberId: string,
	): Promise<void> {
		await this.delete(
			apiPath`/api/v1/projects/${projectId}/members/${memberId}`,
		);
	}

	// ==================== Project Roles ====================

	async listProjectRoles(
		projectId: string,
		opts: PageOptions & { search?: string } = {},
	): Promise<Page<ProjectRole>> {
		const path = apiPath`/api/v1/projects/${projectId}/roles`;
		return toPage<ProjectRole>(
			await this.get(
				withPaging(
					opts.search
						? `${path}?search=${encodeURIComponent(opts.search)}`
						: path,
					opts,
				),
			),
		);
	}

	async createProjectRole(
		projectId: string,
		input: CreateRoleInput,
	): Promise<ProjectRole> {
		return this.post(apiPath`/api/v1/projects/${projectId}/roles`, input);
	}

	async getProjectRole(
		projectId: string,
		roleId: string,
	): Promise<ProjectRole> {
		return this.get(apiPath`/api/v1/projects/${projectId}/roles/${roleId}`);
	}

	async updateProjectRole(
		projectId: string,
		roleId: string,
		input: UpdateRoleInput,
	): Promise<ProjectRole> {
		return this.put(
			apiPath`/api/v1/projects/${projectId}/roles/${roleId}`,
			input,
		);
	}

	async deleteProjectRole(projectId: string, roleId: string): Promise<void> {
		await this.delete(apiPath`/api/v1/projects/${projectId}/roles/${roleId}`);
	}

	// ==================== Task Types ====================

	async listTaskTypes(projectId: string): Promise<TaskType[]> {
		const response = await this.get(
			apiPath`/api/v1/projects/${projectId}/task-types`,
		);
		if (Array.isArray(response)) {
			return response;
		}
		return (
			response.items ||
			response.taskTypes ||
			response.types ||
			response.data ||
			[]
		);
	}

	async createTaskType(
		projectId: string,
		input: CreateTaskTypeInput,
	): Promise<TaskType> {
		return this.post(apiPath`/api/v1/projects/${projectId}/task-types`, input);
	}

	async updateTaskType(
		projectId: string,
		typeId: string,
		input: UpdateTaskTypeInput,
	): Promise<TaskType> {
		return this.patch(
			apiPath`/api/v1/projects/${projectId}/task-types/${typeId}`,
			input,
		);
	}

	async deleteTaskType(projectId: string, typeId: string): Promise<void> {
		await this.delete(
			apiPath`/api/v1/projects/${projectId}/task-types/${typeId}`,
		);
	}

	async setDefaultTaskType(
		projectId: string,
		typeId: string,
	): Promise<TaskType> {
		return this.put(
			apiPath`/api/v1/projects/${projectId}/task-types/${typeId}/set-default`,
			{},
		);
	}

	// ==================== Task Statuses ====================

	async listTaskStatuses(projectId: string): Promise<TaskStatus[]> {
		const response = await this.get(
			apiPath`/api/v1/projects/${projectId}/task-statuses`,
		);
		if (Array.isArray(response)) {
			return response;
		}
		return (
			response.items ||
			response.taskStatuses ||
			response.statuses ||
			response.data ||
			[]
		);
	}

	async createTaskStatus(
		projectId: string,
		input: CreateTaskStatusInput,
	): Promise<TaskStatus> {
		return this.post(
			apiPath`/api/v1/projects/${projectId}/task-statuses`,
			input,
		);
	}

	async updateTaskStatus(
		projectId: string,
		statusId: string,
		input: UpdateTaskStatusInput,
	): Promise<TaskStatus> {
		return this.patch(
			apiPath`/api/v1/projects/${projectId}/task-statuses/${statusId}`,
			input,
		);
	}

	async deleteTaskStatus(projectId: string, statusId: string): Promise<void> {
		await this.delete(
			apiPath`/api/v1/projects/${projectId}/task-statuses/${statusId}`,
		);
	}

	async setDefaultTaskStatus(
		projectId: string,
		statusId: string,
	): Promise<TaskStatus> {
		return this.put(
			apiPath`/api/v1/projects/${projectId}/task-statuses/${statusId}/set-default`,
			{},
		);
	}

	// ==================== Custom Field Definitions ====================

	async listCustomFieldDefinitions(
		projectId: string,
	): Promise<CustomFieldDefinition[]> {
		const response = await this.get(
			apiPath`/api/v1/projects/${projectId}/custom-fields`,
		);
		if (Array.isArray(response)) {
			return response;
		}
		return response.items || response.customFields || response.data || [];
	}

	async getCustomFieldDefinition(
		projectId: string,
		fieldId: string,
	): Promise<CustomFieldDefinition> {
		return this.get(
			apiPath`/api/v1/projects/${projectId}/custom-fields/${fieldId}`,
		);
	}

	async createCustomFieldDefinition(
		projectId: string,
		input: CreateCustomFieldInput,
	): Promise<CustomFieldDefinition> {
		return this.post(
			apiPath`/api/v1/projects/${projectId}/custom-fields`,
			input,
		);
	}

	async updateCustomFieldDefinition(
		projectId: string,
		fieldId: string,
		input: UpdateCustomFieldInput,
	): Promise<CustomFieldDefinition> {
		return this.patch(
			apiPath`/api/v1/projects/${projectId}/custom-fields/${fieldId}`,
			input,
		);
	}

	async deleteCustomFieldDefinition(
		projectId: string,
		fieldId: string,
	): Promise<void> {
		await this.delete(
			apiPath`/api/v1/projects/${projectId}/custom-fields/${fieldId}`,
		);
	}
}
