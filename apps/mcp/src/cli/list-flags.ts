import type { Collected } from "../api/paginate.js";
import type { Context } from "./command.js";
import { CliError } from "./errors.js";
import { printError } from "./output.js";

const DEFAULT_LIMIT = 30;

export const listFlags = {
	limit: {
		type: "string",
		value: "<n>",
		help: `Show at most this many (default ${DEFAULT_LIMIT})`,
	},
	all: { type: "boolean", help: "Show everything" },
} as const;

/** How many rows --limit and --all ask for. */
export function listLimit(values: { limit?: string; all?: boolean }): number {
	if (values.all) {
		if (values.limit !== undefined)
			throw new CliError("Use either --limit or --all, not both.");
		return Number.POSITIVE_INFINITY;
	}
	if (values.limit === undefined) return DEFAULT_LIMIT;
	if (!/^[1-9]\d{0,8}$/.test(values.limit))
		throw new CliError(
			`--limit must be a whole number above 0, not "${values.limit}".`,
		);
	return Number(values.limit);
}

/** Says that a list was cut or is empty, on stderr. */
export function reportExtent(
	ctx: Context,
	{ items, more, total }: Collected<unknown>,
	noun: string,
): void {
	if (items.length === 0) printError(ctx, `No ${noun} found.`);
	else if (more)
		printError(
			ctx,
			`Showing the first ${items.length}${total === undefined ? "" : ` of ${total}`} ${noun}. Use --limit or --all to see more.`,
		);
}
