import { queryOptions } from "@tanstack/react-query";
import { apiClient } from "./api-client";
import type { SuccessEnvelope } from "./api-error";

// Project imports read a project from another tool into a new Paca project.
// Jira Cloud is the only source so far. The preview and start routes need
// projects:create and projects:import; the per-project routes need
// projects:read (retry: projects:write and projects:import). An import runs
// in the background: the client polls it until it settles.

export interface JiraConnection {
	/** "acme", "acme.atlassian.net" or any Jira page URL. */
	site: string;
	email: string;
	api_token: string;
}

export interface JiraPerson {
	account_id: string;
	name: string;
	/** Empty where the person's Jira profile hides it. */
	email?: string;
	/** The Paca user the import matches by email, if any, and their name. */
	user_id?: string;
	user_name?: string;
}

export interface JiraPreview {
	site: string;
	key: string;
	name: string;
	description: string;
	issue_types: string[];
	statuses: string[];
	suggested_prefix: string;
	/** Who can be assigned issues in the Jira project, at most 2000. */
	people: JiraPerson[];
	/** Jira would not list people to this account. */
	people_unavailable: boolean;
	/** There were more people than listed. */
	people_truncated: boolean;
}

export interface StartJiraImport extends JiraConnection {
	project_key: string;
	/** Empty for the Jira project's name. */
	name?: string;
	/** Empty for one made from the Jira key. */
	task_id_prefix?: string;
	/** Jira account id → Paca user id. Others are matched by email. */
	people?: Record<string, string>;
}

export type ProjectImportStatus =
	| "pending"
	| "processing"
	| "completed"
	| "failed";

export type ProjectImportPhase =
	| "schema"
	| "listing"
	| "issues"
	| "relations"
	| "done";

export interface ProjectImportProgress {
	issues_total: number;
	issues_done: number;
	comments: number;
	sprints: number;
	links: number;
	attachments: number;
	fields: number;
	members: number;
}

export type ImportNoteCode =
	| "content_unsupported"
	| "content_simplified"
	| "content_unresolved"
	| "restricted_comment"
	| "issue_unavailable"
	| "issue_failed"
	| "issue_renumbered"
	| "link_outside_project"
	| "parent_outside_project"
	| "epic_parent_dropped"
	| "link_type_mapped"
	| "attachments_skipped"
	| "attachment_too_large"
	| "attachment_unavailable"
	| "field_skipped"
	| "field_simplified"
	| "story_points_rounded"
	| "earlier_sprints"
	| "security_dropped"
	| "time_tracking_skipped"
	| "watchers_skipped"
	| "votes_skipped";

export interface ImportNote {
	code: ImportNoteCode;
	detail?: string;
	count: number;
}

export interface ProjectImport {
	id: string;
	project_id: string;
	requested_by?: string;
	source: "jira";
	source_site: string;
	source_key: string;
	status: ProjectImportStatus;
	phase: ProjectImportPhase;
	progress: ProjectImportProgress;
	report: {
		notes?: ImportNote[];
		unmatched_people?: { account_id: string; name: string }[];
	};
	error_message?: string;
	created_at: string;
	updated_at: string;
	completed_at?: string;
}

/** How often an import is re-fetched while it is queued or running. */
export const IMPORT_POLL_INTERVAL_MS = 2000;

export function isImportActive(i: Pick<ProjectImport, "status">): boolean {
	return i.status === "pending" || i.status === "processing";
}

/** The share of issues imported, 0–100; null before the issues are counted. */
export function importPercent(p: ProjectImportProgress): number | null {
	if (p.issues_total <= 0) return null;
	return Math.min(100, Math.round((p.issues_done / p.issues_total) * 100));
}

export async function previewJiraImport(
	body: JiraConnection & { project_key: string },
): Promise<JiraPreview> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<JiraPreview>>(
		"/imports/jira/preview",
		body,
	);
	return data.data;
}

export async function startJiraImport(
	body: StartJiraImport,
): Promise<ProjectImport> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<ProjectImport>
	>("/imports/jira", body);
	return data.data;
}

export async function getProjectImport(
	projectId: string,
	importId: string,
): Promise<ProjectImport> {
	const { data } = await apiClient.instance.get<SuccessEnvelope<ProjectImport>>(
		`/projects/${projectId}/imports/${importId}`,
	);
	return data.data;
}

export async function retryProjectImport(
	projectId: string,
	importId: string,
): Promise<ProjectImport> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<ProjectImport>
	>(`/projects/${projectId}/imports/${importId}/retry`);
	return data.data;
}

export const projectImportQueryKey = (projectId: string, importId: string) =>
	["projects", projectId, "imports", importId] as const;

// Polls only while the import is queued or running.
export const projectImportQueryOptions = (
	projectId: string,
	importId: string,
) =>
	queryOptions({
		queryKey: projectImportQueryKey(projectId, importId),
		queryFn: () => getProjectImport(projectId, importId),
		refetchInterval: (query) =>
			query.state.data && isImportActive(query.state.data)
				? IMPORT_POLL_INTERVAL_MS
				: false,
	});
