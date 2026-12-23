import { apiClient } from "./api-client";
import type { SuccessEnvelope } from "./api-error";

export type AuditOutcome = "success" | "denied" | "failed";

/** One attempt to change something through the administration API. */
export interface AuditEntry {
	id: string;
	occurred_at: string;
	actor_account_id: string | null;
	actor_kind: string;
	actor_name: string;
	auth_method: string;
	/** "<resource>:<verb>", e.g. "users.roles:replace". */
	action: string;
	resource: string;
	target_id: string;
	http_method: string;
	route: string;
	status: number;
	outcome: AuditOutcome;
	ip: string;
	user_agent: string;
	request_id: string;
	/** The request body with secret-looking values redacted, or null. */
	request: unknown;
}

export interface AuditLogPage {
	items: AuditEntry[];
	page_size: number;
	next_cursor: string | null;
}

export interface AuditFilter {
	/** A resource also matches its sub-resources ("users" covers "users.roles"). */
	resource?: string;
	outcome?: AuditOutcome;
	/** Local calendar days, "YYYY-MM-DD"; both inclusive. */
	fromDay?: string;
	toDay?: string;
}

/** The top-level resources the admin API audits, for the filter list. */
export const AUDIT_RESOURCES = [
	"users",
	"roles",
	"service-accounts",
	"agents",
	"settings",
	"auth-security",
	"sso",
	"plugins",
	"plugin-extension-settings",
	"audit-log",
] as const;

/** Turns the filter into query params; days become local-midnight instants. */
export function auditFilterParams(f: AuditFilter): Record<string, string> {
	const params: Record<string, string> = {};
	if (f.resource) params.resource = f.resource;
	if (f.outcome) params.outcome = f.outcome;
	if (f.fromDay) {
		const from = new Date(`${f.fromDay}T00:00:00`);
		if (!Number.isNaN(from.getTime())) params.from = from.toISOString();
	}
	if (f.toDay) {
		// "to" is exclusive on the server: the start of the next local day.
		const to = new Date(`${f.toDay}T00:00:00`);
		if (!Number.isNaN(to.getTime())) {
			to.setDate(to.getDate() + 1);
			params.to = to.toISOString();
		}
	}
	return params;
}

export async function listAuditLog(
	filter: AuditFilter,
	cursor?: string,
): Promise<AuditLogPage> {
	const { data } = await apiClient.instance.get<SuccessEnvelope<AuditLogPage>>(
		"/admin/audit-log",
		{ params: { ...auditFilterParams(filter), ...(cursor ? { cursor } : {}) } },
	);
	return data.data;
}

/** The filtered log as a CSV file. The export itself is recorded in the log. */
export async function exportAuditLog(filter: AuditFilter): Promise<Blob> {
	const { data } = await apiClient.instance.post<Blob>(
		"/admin/audit-log/export",
		null,
		{ params: auditFilterParams(filter), responseType: "blob" },
	);
	return data;
}

export const auditLogKey = (filter: AuditFilter) =>
	["admin", "audit-log", filter] as const;
