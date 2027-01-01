import { apiPath } from "../utils/api-path.js";
import { linkTeamMentions, type MentionableMember } from "../utils/index.js";
import { toPage, withPaging } from "./paginate.js";

/**
 * Turns `@username` / `@Name (id: ...)` text into real mention chips for
 * project members, which is what notifies them. Best-effort: on any failure the
 * text is saved as written rather than blocked. `get` reads a path of the API.
 */
export async function linkProjectMentions(
	get: (path: string) => Promise<any>,
	projectId: string,
	blocks: any[],
): Promise<any[]> {
	if (!JSON.stringify(blocks).includes("@")) return blocks;
	try {
		const members: MentionableMember[] = [];
		let cursor: string | undefined;
		// Bounded: a project has no fixed upper bound on members.
		for (let i = 0; i < 10; i++) {
			const page = toPage<MentionableMember>(
				await get(
					withPaging(apiPath`/api/v1/projects/${projectId}/members`, {
						cursor,
						pageSize: 100,
					}),
				),
			);
			members.push(...page.items);
			if (!page.nextCursor) break;
			cursor = page.nextCursor;
		}
		return linkTeamMentions(blocks, members);
	} catch {
		return blocks;
	}
}
