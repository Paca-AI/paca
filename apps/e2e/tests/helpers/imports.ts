import { literal, sql, uuid } from "./git-stack";

export interface SeededImport {
	projectId: string;
	status: "completed" | "failed";
	progress?: Record<string, number>;
	report?: {
		notes?: Array<{ code: string; detail?: string; count: number }>;
		unmatched_people?: Array<{ account_id: string; name: string }>;
	};
	errorMessage?: string;
	/** What is stored where the encrypted Jira credentials go. */
	credentials?: string;
}

/**
 * Writes a settled Jira import to the stack's database and returns its id: the
 * stack has no Jira site to import from. Needs `docker` (stackReachable).
 */
export function seedProjectImport(imp: SeededImport): string {
	const nullable = (value?: string) => (value ? literal(value) : "NULL");
	// psql prints the returned id, then the command's own "INSERT 0 1".
	return sql(
		`INSERT INTO project_imports (project_id, source, source_site, source_key,
			status, phase, credentials, progress, report, error_message, completed_at)
		VALUES (${uuid(imp.projectId)}, 'jira', 'acme.atlassian.net', 'OPS',
			${literal(imp.status)}, ${imp.status === "completed" ? "'done'" : "'issues'"},
			${nullable(imp.credentials)}, ${literal(JSON.stringify(imp.progress ?? {}))},
			${literal(JSON.stringify(imp.report ?? {}))}, ${nullable(imp.errorMessage)},
			${imp.status === "completed" ? "now()" : "NULL"})
		RETURNING id`,
	).split("\n")[0];
}
