import { ApiErrorCode, getApiErrorCode } from "@/lib/api-error";
import type { JiraPerson } from "@/lib/import-api";

export type WizardStep = "connect" | "review" | "people";

export const WIZARD_STEPS: WizardStep[] = ["connect", "review", "people"];

/** Where an error from the preview or start call belongs in the wizard. */
export type WizardErrorField = "connection" | "name" | "prefix";

export interface WizardError {
	field: WizardErrorField;
	/** A key under projects:import.errors. */
	key:
		| "invalid"
		| "unauthorized"
		| "notFound"
		| "unavailable"
		| "noEncryptionKey"
		| "nameTaken"
		| "nameInvalid"
		| "prefixTaken"
		| "prefixInvalid"
		| "generic";
}

/** wizardError maps an API error to the wizard field and message it shows. */
export function wizardError(err: unknown): WizardError {
	switch (getApiErrorCode(err)) {
		case ApiErrorCode.ImportSourceInvalid:
			return { field: "connection", key: "invalid" };
		case ApiErrorCode.ImportSourceUnauthorized:
			return { field: "connection", key: "unauthorized" };
		case ApiErrorCode.ImportSourceNotFound:
			return { field: "connection", key: "notFound" };
		case ApiErrorCode.ImportSourceUnavailable:
			return { field: "connection", key: "unavailable" };
		case ApiErrorCode.ProjectImportUnavailable:
			return { field: "connection", key: "noEncryptionKey" };
		case ApiErrorCode.ProjectNameTaken:
			return { field: "name", key: "nameTaken" };
		case ApiErrorCode.ProjectNameInvalid:
			return { field: "name", key: "nameInvalid" };
		case ApiErrorCode.ProjectPrefixTaken:
			return { field: "prefix", key: "prefixTaken" };
		case ApiErrorCode.ProjectPrefixInvalid:
			return { field: "prefix", key: "prefixInvalid" };
		default:
			return { field: "connection", key: "generic" };
	}
}

/** The step an error sends the wizard back to. */
export function stepForError(e: WizardError): WizardStep {
	return e.field === "connection" ? "connect" : "review";
}

/** A Paca user chosen for a Jira person, with the name to show. */
export interface ChosenUser {
	id: string;
	name: string;
}

/** The choices the wizard starts with: the import's own email matches. */
export function initialChoices(
	people: JiraPerson[],
): Record<string, ChosenUser> {
	const out: Record<string, ChosenUser> = {};
	for (const p of people) {
		if (p.user_id) {
			out[p.account_id] = { id: p.user_id, name: p.user_name ?? "" };
		}
	}
	return out;
}

/**
 * The `people` map sent to the start call: only choices that differ from the
 * email match, since the import makes those itself.
 */
export function peopleMap(
	people: JiraPerson[],
	choices: Record<string, ChosenUser>,
): Record<string, string> {
	const out: Record<string, string> = {};
	for (const p of people) {
		const chosen = choices[p.account_id];
		if (chosen && chosen.id !== p.user_id) {
			out[p.account_id] = chosen.id;
		}
	}
	return out;
}

/** The task prefix field's value: capitals and digits, at most 10. */
export function cleanPrefix(value: string): string {
	return value
		.toUpperCase()
		.replace(/[^A-Z0-9]/g, "")
		.slice(0, 10);
}

/** The import page's search params: set once an import is started, so a
 * reload keeps showing it. */
export interface JiraImportSearch {
	project?: string;
	import?: string;
}

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

/** parseJiraImportSearch keeps a pair of ids and drops anything else. */
export function parseJiraImportSearch(
	search: Record<string, unknown>,
): JiraImportSearch {
	const project = typeof search.project === "string" ? search.project : "";
	const importId = typeof search.import === "string" ? search.import : "";
	return UUID.test(project) && UUID.test(importId)
		? { project, import: importId }
		: {};
}
