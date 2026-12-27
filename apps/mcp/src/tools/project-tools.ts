import type { Tool } from "@modelcontextprotocol/sdk/types.js";
import { z } from "zod";
import type { PacaAPIClient } from "../api/index.js";
import { moreNotice, pagingFields, pagingProperties } from "../api/paginate.js";
import {
	formatList,
	formatProject,
	formatProjectGroup,
} from "../utils/index.js";

const GetProjectSchema = z.object({
	projectId: z.string(),
});

const CreateProjectSchema = z.object({
	name: z.string(),
	description: z.string().optional(),
	project_group_id: z.string().optional(),
});

const MoveProjectToGroupSchema = z.object({
	projectId: z.string(),
	project_group_id: z.string().nullable(),
});

const UpdateProjectSchema = z.object({
	projectId: z.string(),
	name: z.string().optional(),
	description: z.string().optional(),
});

const DeleteProjectSchema = z.object({
	projectId: z.string(),
});

/**
 * Returns all project-related MCP tools.
 * @returns Array of project tools
 */
const ListProjectsSchema = z.object({ ...pagingFields });

export function getProjectTools(): Tool[] {
	return [
		{
			name: "list_projects",
			description:
				"List the projects accessible to the authenticated user, one page at a time. When more remain, the reply says so and gives a cursor to pass to the next call.",
			inputSchema: {
				type: "object",
				properties: { ...pagingProperties },
			},
		},
		{
			name: "get_project",
			description: "Get details of a specific project",
			inputSchema: {
				type: "object",
				properties: {
					projectId: {
						type: "string",
						description:
							"The technical UUID of the project (e.g., '550e8400-e29b-41d4-a716-446655440000'). Use list_projects to get the project ID. Do NOT use the project name.",
					},
				},
				required: ["projectId"],
			},
		},
		{
			name: "create_project",
			description: "Create a new project",
			inputSchema: {
				type: "object",
				properties: {
					name: {
						type: "string",
						description: "The name of the project",
					},
					description: {
						type: "string",
						description: "The description of the project",
					},
					project_group_id: {
						type: "string",
						description:
							"The UUID of the project group to create the project in. Use list_project_groups to get it. The members of the group get access to the project. Omit to create the project without a group.",
					},
				},
				required: ["name"],
			},
		},
		{
			name: "update_project",
			description: "Update an existing project",
			inputSchema: {
				type: "object",
				properties: {
					projectId: {
						type: "string",
						description:
							"The technical UUID of the project (e.g., '550e8400-e29b-41d4-a716-446655440000'). Use list_projects to get the project ID. Do NOT use the project name.",
					},
					name: {
						type: "string",
						description: "The new name of the project",
					},
					description: {
						type: "string",
						description: "The new description of the project",
					},
				},
				required: ["projectId"],
			},
		},
		{
			name: "delete_project",
			description: "Delete a project",
			inputSchema: {
				type: "object",
				properties: {
					projectId: {
						type: "string",
						description:
							"The technical UUID of the project (e.g., '550e8400-e29b-41d4-a716-446655440000'). Use list_projects to get the project ID. Do NOT use the project name.",
					},
				},
				required: ["projectId"],
			},
		},
		{
			name: "list_project_groups",
			description:
				"List the project groups visible to the authenticated user, ordered by name, with the number of projects the user can see in each and what the user may do on it.",
			inputSchema: {
				type: "object",
				properties: {},
			},
		},
		{
			name: "move_project_to_group",
			description:
				"Move a project into a project group, or remove it from its group. A project is in at most one group. This changes who has access: the members of the new group get it, those of the old group lose the roles they had through it.",
			inputSchema: {
				type: "object",
				properties: {
					projectId: {
						type: "string",
						description:
							"The technical UUID of the project (e.g., '550e8400-e29b-41d4-a716-446655440000'). Use list_projects to get the project ID. Do NOT use the project name.",
					},
					project_group_id: {
						type: ["string", "null"],
						description:
							"The UUID of the target project group (use list_project_groups to get it), or null to remove the project from its group.",
					},
				},
				required: ["projectId", "project_group_id"],
			},
		},
	];
}

/**
 * Handles project-related tool calls.
 * @param toolName - Name of the tool being called
 * @param args - Tool arguments
 * @param client - Paca API client instance
 * @returns Tool response
 */
export async function handleProjectTool(
	toolName: string,
	args: any,
	client: PacaAPIClient,
): Promise<any> {
	switch (toolName) {
		case "list_projects": {
			const { cursor, pageSize } = ListProjectsSchema.parse(args ?? {});
			const page = await client.listProjects({ cursor, pageSize });
			const formatted = formatList(page.items, formatProject);
			return {
				content: [
					{
						type: "text",
						text: `Projects:\n\n${formatted}${moreNotice(page, "list_projects")}`,
					},
				],
			};
		}

		case "get_project": {
			const { projectId } = GetProjectSchema.parse(args);
			const project = await client.getProject(projectId);
			return {
				content: [
					{
						type: "text",
						text: formatProject(project),
					},
				],
			};
		}

		case "create_project": {
			const { name, description, project_group_id } =
				CreateProjectSchema.parse(args);
			const project = await client.createProject({
				name,
				description,
				project_group_id,
			});
			return {
				content: [
					{
						type: "text",
						text: `Project created successfully:\n\n${formatProject(project)}`,
					},
				],
			};
		}

		case "update_project": {
			const { projectId, name, description } = UpdateProjectSchema.parse(args);
			const project = await client.updateProject(projectId, {
				name,
				description,
			});
			return {
				content: [
					{
						type: "text",
						text: `Project updated successfully:\n\n${formatProject(project)}`,
					},
				],
			};
		}

		case "delete_project": {
			const { projectId } = DeleteProjectSchema.parse(args);
			await client.deleteProject(projectId);
			return {
				content: [
					{
						type: "text",
						text: `Project ${projectId} deleted successfully`,
					},
				],
			};
		}

		case "list_project_groups": {
			const groups = await client.listProjectGroups();
			return {
				content: [
					{
						type: "text",
						text: `Project groups:\n\n${formatList(groups, formatProjectGroup)}`,
					},
				],
			};
		}

		case "move_project_to_group": {
			const { projectId, project_group_id } =
				MoveProjectToGroupSchema.parse(args);
			const project = await client.moveProjectToGroup(
				projectId,
				project_group_id,
			);
			return {
				content: [
					{
						type: "text",
						text: `Project moved successfully:\n\n${formatProject(project)}`,
					},
				],
			};
		}

		default:
			throw new Error(`Unknown project tool: ${toolName}`);
	}
}
