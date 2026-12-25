import type { PacaAPIClient } from "../api/client.js";
import { collectPages } from "../api/paginate.js";
import type { Project } from "../types/index.js";
import { isUUID, matchOne } from "./match.js";

/** The ID of a project; one given by its ID takes no request. */
export async function resolveProjectId(
	client: PacaAPIClient,
	ref: string,
): Promise<string> {
	return isUUID(ref) ? ref : (await resolveProject(client, ref)).id;
}

/** Finds a project by its ID, its task prefix or its name, in this order: a
 *  project may be named like another one's prefix. */
export async function resolveProject(
	client: PacaAPIClient,
	ref: string,
): Promise<Project> {
	if (isUUID(ref)) return client.getProject(ref);
	const { items } = await collectPages((opts) => client.listProjects(opts));
	const prefix = ref.trim().toUpperCase();
	const byPrefix = items.find(
		(project) => prefix !== "" && project.task_id_prefix === prefix,
	);
	if (byPrefix) return byPrefix;
	return matchOne("project", ref, items, (project) => [
		project.task_id_prefix,
		project.name,
	]);
}
