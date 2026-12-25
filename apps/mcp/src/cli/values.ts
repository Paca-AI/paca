import { PacaAPIError } from "../api/request.js";
import { CliError } from "./errors.js";

/** Checks a YYYY-MM-DD flag value. */
export function parseDate(flag: string, text: string): string {
	const date = /^\d{4}-\d{2}-\d{2}$/.test(text) ? new Date(text) : undefined;
	// 2026-02-30 rolls over to March, so compare the way back too.
	if (
		!date ||
		Number.isNaN(date.getTime()) ||
		date.toISOString().slice(0, 10) !== text
	)
		throw new CliError(
			`--${flag} must be a date like 2026-01-31, not "${text}".`,
		);
	return text;
}

/** A date from the API as YYYY-MM-DD. The API stores a day and returns it as
 *  midnight UTC, so a conversion to local time could show the day before. */
export function formatDate(date: string | null | undefined): string {
	return date?.slice(0, 10) ?? "";
}

export function parseWholeNumber(flag: string, text: string): number {
	if (!/^\d{1,9}$/.test(text))
		throw new CliError(`--${flag} must be a whole number, not "${text}".`);
	return Number(text);
}

/** Waits for a lookup that a flag's value needs. People and sprints have
 *  permissions of their own, so the server's bare 403 would not say why a task
 *  command asked for them. */
export async function lookUp<T>(
	flag: string,
	what: string,
	lookup: Promise<T>,
): Promise<T> {
	try {
		return await lookup;
	} catch (err) {
		if (err instanceof PacaAPIError && err.status === 403)
			throw new CliError(
				`Cannot use --${flag}: you may not read the ${what} of this project.`,
			);
		throw err;
	}
}
