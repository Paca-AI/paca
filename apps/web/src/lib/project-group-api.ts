import { queryOptions } from "@tanstack/react-query";

import { apiClient } from "./api-client";
import type { SuccessEnvelope } from "./api-error";
import { hasAction } from "./policy/actions";

export interface ProjectGroup {
	id: string;
	name: string;
	/** Counts only the projects the caller can see. */
	project_count: number;
	/** What the caller may do on this group. The workspace-wide permissions do
	 *  not show rights that are held on a single group. */
	actions: string[];
}

export const PROJECT_GROUP_NAME_MAX_LENGTH = 100;

export const canManageGroup = (group: ProjectGroup) =>
	hasAction(group.actions, "project_groups:write");

/** Whether the caller may create projects in the group and move them there. */
export const canAddProjectsTo = (group: ProjectGroup) =>
	hasAction(group.actions, "projects:create");

/** Every group the caller can see, by name. */
export async function listProjectGroups(): Promise<ProjectGroup[]> {
	const { data } =
		await apiClient.instance.get<SuccessEnvelope<{ items: ProjectGroup[] }>>(
			"/project-groups",
		);
	return data.data.items;
}

export async function createProjectGroup(name: string): Promise<ProjectGroup> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<ProjectGroup>>(
		"/project-groups",
		{ name },
	);
	return data.data;
}

export async function renameProjectGroup(
	groupId: string,
	name: string,
): Promise<ProjectGroup> {
	const { data } = await apiClient.instance.patch<
		SuccessEnvelope<ProjectGroup>
	>(`/project-groups/${groupId}`, { name });
	return data.data;
}

/** The group's projects stay, without a group. */
export async function deleteProjectGroup(groupId: string): Promise<void> {
	await apiClient.instance.delete(`/project-groups/${groupId}`);
}

/** Keyed under the project lists: whatever refreshes those (a new, moved or
 *  deleted project) also changes which groups are visible and their counts. */
export const projectGroupsQueryOptions = queryOptions({
	queryKey: ["projects", "all", "groups"],
	queryFn: listProjectGroups,
});
