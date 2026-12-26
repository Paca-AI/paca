import {
	type APIRequestContext,
	type APIResponse,
	expect,
} from "@playwright/test";
import { API_URL, authRequest } from "./e2e-api";

export interface ProjectGroup {
	id: string;
	name: string;
	project_count: number;
	actions: string[];
}

export async function listProjectGroups(
	request: APIRequestContext,
): Promise<ProjectGroup[]> {
	const response = await request.get(`${API_URL}/project-groups`);
	expect(response.ok()).toBeTruthy();
	return (await response.json()).data.items as ProjectGroup[];
}

export async function createProjectGroup(
	request: APIRequestContext,
	name: string,
): Promise<string> {
	const response = await request.post(`${API_URL}/project-groups`, {
		data: { name },
	});
	expect(response.status()).toBe(201);
	return (await response.json()).data.id as string;
}

export async function createProjectInGroup(
	request: APIRequestContext,
	name: string,
	groupId: string,
): Promise<string> {
	const response = await request.post(`${API_URL}/projects`, {
		data: { name, project_group_id: groupId },
	});
	expect(response.ok()).toBeTruthy();
	return (await response.json()).data.id as string;
}

/** The id of the group a project is in, or null. */
export async function groupOfProject(
	request: APIRequestContext,
	projectId: string,
): Promise<string | null> {
	const response = await request.get(`${API_URL}/projects/${projectId}`);
	expect(response.ok()).toBeTruthy();
	return (await response.json()).data.project_group_id ?? null;
}

export interface ProjectGroupMember {
	account_id: string;
	name: string;
	username: string;
	roles: Array<{ id: string; name: string }>;
	limited_by_allowlist: boolean;
}

export async function listGroupMembers(
	request: APIRequestContext,
	groupId: string,
): Promise<ProjectGroupMember[]> {
	const response = await request.get(
		`${API_URL}/project-groups/${groupId}/members`,
	);
	expect(response.ok()).toBeTruthy();
	return (await response.json()).data.items as ProjectGroupMember[];
}

/** Sets the roles of an account in a group (none removes it); returns the raw response. */
export function putGroupMember(
	request: APIRequestContext,
	groupId: string,
	accountId: string,
	roleIds: string[],
): Promise<APIResponse> {
	return request.put(
		`${API_URL}/project-groups/${groupId}/members/${accountId}`,
		{ data: { role_ids: roleIds } },
	);
}

export async function addGroupMember(
	request: APIRequestContext,
	groupId: string,
	accountId: string,
	roleIds: string[],
): Promise<void> {
	const response = await putGroupMember(request, groupId, accountId, roleIds);
	expect(response.ok(), await response.text()).toBeTruthy();
}

/** Deletes the groups whose name starts with `prefix`, and their members. */
export async function cleanupProjectGroupsByPrefix(
	request: APIRequestContext,
	prefix: string,
): Promise<void> {
	await authRequest(request);
	const groups = await listProjectGroups(request);
	await Promise.all(
		groups
			.filter((g) => g.name.startsWith(prefix))
			.map(async (g) => {
				// A group with members cannot be deleted.
				for (const member of await listGroupMembers(request, g.id)) {
					await putGroupMember(request, g.id, member.account_id, []);
				}
				await request.delete(`${API_URL}/project-groups/${g.id}`);
			}),
	);
}
