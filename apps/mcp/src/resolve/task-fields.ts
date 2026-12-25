import type { PacaAPIClient } from "../api/client.js";
import type { PacaAPIExtendedClient } from "../api/extended-client.js";
import { collectPages } from "../api/paginate.js";
import { PacaAPIError } from "../api/request.js";
import type { ProjectMember, Sprint } from "../types/index.js";
import { matchOne } from "./match.js";

/** Finds the status or the task type with a name or an ID. */
export function resolveNamed<T extends { id: string; name: string }>(
	kind: "status" | "task type",
	ref: string,
	items: T[],
): T {
	return matchOne(kind, ref, items, (item) => [item.name]);
}

export async function resolveSprint(
	client: PacaAPIClient,
	projectId: string,
	ref: string,
): Promise<Sprint> {
	const { items } = await collectPages((opts) =>
		client.listSprints(projectId, opts),
	);
	return matchOne("sprint", ref, items, (sprint) => [sprint.name]);
}

/** Finds project members by username, full name or membership ID; "@me" is
 *  the person the API key belongs to. */
export async function resolveMembers(
	client: PacaAPIClient,
	extended: PacaAPIExtendedClient,
	projectId: string,
	refs: string[],
): Promise<ProjectMember[]> {
	const others = refs.some((ref) => ref !== "@me")
		? await collectPages((opts) => extended.listProjectMembers(projectId, opts))
		: { items: [] };
	return Promise.all(
		refs.map((ref) =>
			ref === "@me"
				? currentMember(client, extended, projectId)
				: matchOne("member", ref.replace(/^@/, ""), others.items, (member) => [
						member.username,
						member.full_name,
					]),
		),
	);
}

async function currentMember(
	client: PacaAPIClient,
	extended: PacaAPIExtendedClient,
	projectId: string,
): Promise<ProjectMember> {
	const user = await client.getCurrentUser().catch((err) => {
		if (err instanceof PacaAPIError && err.status === 404)
			throw new Error(
				"@me needs the API key of a person; this one belongs to an agent or a service account. Name the member instead.",
			);
		throw err;
	});
	const { items } = await extended.listProjectMembers(projectId, {
		ids: [user.id],
	});
	if (items.length === 0)
		throw new Error(`@me: ${user.username} is not a member of this project.`);
	return items[0];
}
