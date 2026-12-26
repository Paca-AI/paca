import {
	infiniteQueryOptions,
	type QueryClient,
	queryOptions,
} from "@tanstack/react-query";

import { apiClient } from "./api-client";
import type { SuccessEnvelope } from "./api-error";
import { invalidateAllMemberDirectories } from "./member-directory";
import { hasAction } from "./policy/actions";
import type { AvatarSubject } from "./provider-logos";
import { platformRolesKey, type RoleSummary } from "./role-api";

export interface ProjectGroup {
	id: string;
	name: string;
	/** Counts only the projects the caller can see. */
	project_count: number;
	/** What the caller may do on this group. The workspace-wide permissions do
	 *  not show rights that are held on a single group. */
	actions: string[];
}

/** Someone who has their roles in every project of a group. */
export interface ProjectGroupMember {
	account_id: string;
	type: AvatarSubject;
	name: string;
	/** A person's login name or an agent's handle; empty for a service account. */
	username: string;
	roles: RoleSummary[];
	/** An agent that is not allowed in some of the group's projects, and so has
	 *  no access there through the group. */
	limited_by_allowlist: boolean;
	/** A deleted user. They have no access, and can only be taken out. */
	deleted: boolean;
}

export const PROJECT_GROUP_NAME_MAX_LENGTH = 100;

export const canManageGroup = (group: ProjectGroup) =>
	hasAction(group.actions, "project_groups:write");

/** Whether the caller may see who is in the group. */
export const canReadGroupMembers = (group: ProjectGroup) =>
	hasAction(group.actions, "project_groups:read");

/** Whether the caller may change who is in the group. Which roles they may give
 *  is only known to the API. */
export const canManageGroupMembers = (group: ProjectGroup) =>
	canReadGroupMembers(group) &&
	canManageGroup(group) &&
	hasAction(group.actions, "roles:assign");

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

interface ProjectGroupMemberPage {
	items: ProjectGroupMember[];
	next_cursor: string | null;
}

async function listProjectGroupMembers(
	groupId: string,
	params: { search?: string; cursor?: string; page_size?: number },
): Promise<ProjectGroupMemberPage> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<ProjectGroupMemberPage>
	>(`/project-groups/${groupId}/members`, { params });
	return data.data;
}

/** Gives the account exactly these roles in every project of the group. With
 *  no role at all it leaves the group. */
export async function setProjectGroupMemberRoles(
	groupId: string,
	accountId: string,
	roleIds: string[],
): Promise<void> {
	await apiClient.instance.put(
		`/project-groups/${groupId}/members/${accountId}`,
		{ role_ids: roleIds },
	);
}

const projectGroupMembersKey = (groupId: string) =>
	[...projectGroupsQueryOptions.queryKey, groupId, "members"] as const;

export const projectGroupMembersInfiniteQueryOptions = (
	groupId: string,
	search = "",
) =>
	infiniteQueryOptions({
		queryKey: [...projectGroupMembersKey(groupId), { search }],
		queryFn: ({ pageParam }: { pageParam: string | undefined }) =>
			listProjectGroupMembers(groupId, {
				search: search || undefined,
				cursor: pageParam,
			}),
		initialPageParam: undefined as string | undefined,
		getNextPageParam: (lastPage) => lastPage.next_cursor ?? undefined,
	});

/** The account ids of the whole group. Saving a member replaces their roles,
 *  so whoever is in the group already must not be offered as a new member. */
export const projectGroupMemberIdsQueryOptions = (groupId: string) =>
	queryOptions({
		queryKey: [...projectGroupMembersKey(groupId), "ids"],
		queryFn: async () => {
			const ids = new Set<string>();
			let cursor: string | undefined;
			do {
				const page = await listProjectGroupMembers(groupId, {
					cursor,
					page_size: 100,
				});
				for (const member of page.items) ids.add(member.account_id);
				cursor = page.next_cursor ?? undefined;
			} while (cursor);
			return ids;
		},
	});

/** Call after a change to who has access through a group. It reaches every
 *  project of the group: their members, the caller's own rights in them, the
 *  project lists, and how often a role is used. */
export async function invalidateGroupAccess(
	queryClient: QueryClient,
): Promise<void> {
	invalidateAllMemberDirectories();
	await Promise.all([
		queryClient.invalidateQueries({ queryKey: ["projects"] }),
		queryClient.invalidateQueries({ queryKey: platformRolesKey }),
	]);
}
