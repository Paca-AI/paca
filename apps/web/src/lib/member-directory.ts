import {
	IdDirectory,
	MAX_IDS_PER_LOOKUP,
	useIdDirectory,
} from "./id-directory";
import { listProjectMembers, type ProjectMember } from "./project-api";

/** Resolves ids (a membership id or an account id) to project members without
 *  loading the whole team: ids asked for while rendering are collected and
 *  fetched in batches through the members `ids` filter, then cached. */
export class MemberDirectory extends IdDirectory<ProjectMember> {
	constructor(projectId: string) {
		super(
			async (ids) =>
				(
					await listProjectMembers(projectId, {
						ids,
						pageSize: MAX_IDS_PER_LOOKUP,
					})
				).items,
			(m) => [m.id, m.user_id, m.agent_id, m.service_account_id],
		);
	}

	/** Records members embedded in another resource (a task's assignees and
	 *  reporter). The API strips roles and description from embeds, so a member
	 *  already known keeps the ones it has: taking the embed as it is would
	 *  swap the record back and forth with every page of members (the assignee
	 *  quick filter lists the team), and each swap re-renders every card and
	 *  row showing one. */
	seedEmbedded(members: ProjectMember[]): void {
		this.seed(
			members.map((m) => {
				const known = this.peek(m.id);
				if (!known) return m;
				return {
					...m,
					roles: m.roles?.length ? m.roles : known.roles,
					group_roles: m.group_roles?.length
						? m.group_roles
						: known.group_roles,
					description: m.description || known.description,
				};
			}),
		);
	}
}

const directories = new Map<string, MemberDirectory>();

export function getMemberDirectory(projectId: string): MemberDirectory {
	let dir = directories.get(projectId);
	if (!dir) {
		dir = new MemberDirectory(projectId);
		directories.set(projectId, dir);
	}
	return dir;
}

/** Call after members are added, removed or edited so cached names, avatars
 *  and roles are fetched again. */
export function invalidateMemberDirectory(projectId: string): void {
	directories.get(projectId)?.invalidate();
}

/** The same for every project, after a change that reaches several of them. */
export function invalidateAllMemberDirectories(): void {
	for (const directory of directories.values()) directory.invalidate();
}

/** Lazy id → member lookup for a project. The returned `getMember` changes
 *  identity whenever new members resolve, so memos and callbacks that depend
 *  on it recompute. */
export function useMemberDirectory(projectId: string) {
	return useIdDirectory(getMemberDirectory(projectId));
}
