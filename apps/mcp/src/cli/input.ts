import { createInterface } from "node:readline";
import { Writable } from "node:stream";
import type { Context } from "./command.js";
import { CliError } from "./errors.js";

/** Asks one question on the terminal. The question goes to stderr, which keeps
 *  stdout for data; a hidden answer is not shown while it is typed. */
export function ask(
	ctx: Context,
	question: string,
	{ hidden = false } = {},
): Promise<string> {
	const echo = new Writable({
		write(chunk, _encoding, done) {
			if (!hidden) ctx.stderr.write(chunk);
			done();
		},
	});
	const rl = createInterface({
		input: ctx.stdin,
		output: echo,
		terminal: true,
	});
	// Only now, with the terminal's own echo off, may the answer be typed.
	if (hidden) ctx.stderr.write(question);
	return new Promise((resolve, reject) => {
		rl.on("SIGINT", () => rl.close());
		rl.on("close", () => {
			if (hidden) ctx.stderr.write("\n");
			reject(new CliError("Cancelled."));
		});
		rl.question(question, (answer) => {
			resolve(answer.trim());
			rl.close();
		});
	});
}

export async function readStdin(ctx: Context): Promise<Buffer> {
	const chunks: Buffer[] = [];
	for await (const chunk of ctx.stdin) chunks.push(Buffer.from(chunk));
	return Buffer.concat(chunks);
}
