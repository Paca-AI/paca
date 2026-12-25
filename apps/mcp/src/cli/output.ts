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

/** Text for one table cell or field: on one line, and harmless on a terminal. */
export function cell(ctx: Context, text: string): string {
	const line = text.replace(/\s*[\t\r\n]+\s*/g, " ");
	return ctx.stdout.isTTY ? stripControl(line) : line;
}

export interface Column<T> {
	header: string;
	value: (row: T) => string;
	/** Cut this column when the table is wider than the terminal. */
	flexible?: true;
}

/** Prints a table on a terminal, and tab-separated lines without a header
 *  otherwise. */
export function printTable<T>(
	ctx: Context,
	columns: Column<T>[],
	rows: T[],
): void {
	const cells = rows.map((row) =>
		columns.map((column) => cell(ctx, column.value(row))),
	);
	if (!ctx.stdout.isTTY) {
		for (const line of cells) print(ctx, line.join("\t"));
		return;
	}
	if (rows.length === 0) return;

	const widths = columns.map((column, i) =>
		Math.max(...[column.header, ...cells.map((line) => line[i])].map(width)),
	);
	const flexible = columns.findIndex((column) => column.flexible);
	const total = widths.reduce((sum, w) => sum + w + 2, -2);
	// Some terminals say they have 0 columns when they do not know.
	const excess = total - (ctx.stdout.columns || total);
	if (flexible >= 0 && excess > 0)
		widths[flexible] = Math.max(MIN_WIDTH, widths[flexible] - excess);
	const line = (texts: string[]) =>
		texts
			.map((text, i) => setWidth(text, widths[i]))
			.join("  ")
			.trimEnd();
	print(ctx, bold(ctx, line(columns.map((column) => column.header))));
	for (const texts of cells) print(ctx, line(texts));
}

const MIN_WIDTH = 12;

function bold(ctx: Context, text: string): string {
	return ctx.env.NO_COLOR ? text : `\u001b[1m${text}\u001b[22m`;
}

/** Terminal columns a text takes: East Asian characters and emoji take two,
 *  combining marks none. */
function width(text: string): number {
	let columns = 0;
	for (const char of text) {
		if (/\p{M}/u.test(char)) continue;
		columns += WIDE.test(char) ? 2 : 1;
	}
	return columns;
}
const WIDE =
	/[\p{Script=Han}\p{Script=Hiragana}\p{Script=Katakana}\p{Script=Hangul}\p{Emoji_Presentation}\u3000-\u303f\uff01-\uff60]/u;

/** Pads or cuts a text to exactly `columns`. */
function setWidth(text: string, columns: number): string {
	let kept = text;
	if (width(text) > columns) {
		const chars = [...text];
		while (width(chars.join("")) > columns - 1) chars.pop();
		kept = `${chars.join("")}…`;
	}
	return kept + " ".repeat(columns - width(kept));
}

/** Prints text that may have several lines. */
export function printText(ctx: Context, text: string): void {
	print(ctx, ctx.stdout.isTTY ? stripControl(text) : text);
}

export function printJSON(ctx: Context, value: unknown): void {
	print(ctx, JSON.stringify(value, null, 2));
}

/** Prints labelled values: lined up on a terminal, tab-separated otherwise. */
export function printFields(ctx: Context, fields: [string, string][]): void {
	const width = Math.max(...fields.map(([label]) => label.length)) + 1;
	for (const [label, value] of fields) {
		const start = ctx.stdout.isTTY
			? `${`${label}:`.padEnd(width)}  `
			: `${label}\t`;
		print(ctx, start + cell(ctx, value));
	}
}
