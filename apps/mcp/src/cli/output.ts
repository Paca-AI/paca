import { stripVTControlCharacters } from "node:util";
import type { Context } from "./command.js";

/** Writes one line of data to stdout. */
export function print(ctx: Context, line: string): void {
	ctx.stdout.write(`${line}\n`);
}

/** Writes a line about the command, not part of its data, to stderr. */
export function printError(ctx: Context, line: string): void {
	ctx.stderr.write(`${stripControl(line)}\n`);
}

/** Removes escape sequences, control characters other than tab and newline and
 *  the marks that reorder text, so text from the server can neither drive the
 *  terminal it is shown on nor look like something else there. */
export function stripControl(text: string): string {
	return stripVTControlCharacters(text).replace(
		/[^\P{Cc}\t\n]|\p{Bidi_Control}/gu,
		"",
	);
}
