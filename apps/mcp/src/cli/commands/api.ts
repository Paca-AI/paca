import { send, toApiError } from "../../api/request.js";
import { type Context, defineCommand } from "../command.js";
import { CliError } from "../errors.js";
import { readInput } from "../input.js";
import { print, stripControl } from "../output.js";
import { apiConfig, resolveSession, serverFlags } from "../session.js";

export const api = defineCommand({
	summary: "Send any request to the API and print the answer",
	args: ["<path>"],
	flags: {
		method: {
			type: "string",
			short: "X",
			value: "<method>",
			help: "HTTP method (default GET, or POST with -f or --input)",
		},
		field: {
			type: "string",
			short: "f",
			multiple: true,
			value: "<key=value>",
			help: "Text field of the JSON body, or of the query with GET",
		},
		input: {
			type: "string",
			value: "<file>",
			help: "Send a file as the body, or - for stdin",
		},
		...serverFlags,
	},
	examples: [
		"paca api /projects",
		"paca api /projects/<id>/tasks -X GET -f search=login",
		"paca api /projects/<id>/tasks/<id> -X PATCH --input change.json",
	],
	notes: "/projects is short for /api/v1/projects.",
	async run(ctx, values, [path]) {
		if (values.field && values.input !== undefined)
			throw new CliError("Use either -f or --input, not both.");
		const hasBody = values.field || values.input !== undefined;
		const method = (values.method ?? (hasBody ? "POST" : "GET")).toUpperCase();
		if (method === "GET" && values.input !== undefined)
			throw new CliError("A GET request has no body: leave out --input.");

		const session = await resolveSession(ctx.env, values.url);
		const url = apiURL(session.origin, path);
		const fields = parseFields(values.field ?? []);
		let body: BodyInit | undefined;
		if (method === "GET")
			for (const [key, value] of fields) url.searchParams.append(key, value);
		else if (values.input !== undefined)
			body = new Uint8Array(await readInput(ctx, values.input));
		else if (fields.length > 0)
			body = JSON.stringify(Object.fromEntries(fields));

		const response = await send(
			apiConfig(session),
			method,
			url.pathname + url.search,
			{ body },
		);
		const failed = response.ok ? undefined : toApiError(response.clone());
		printBody(ctx, new Uint8Array(await response.arrayBuffer()));
		if (failed) throw await failed;
	},
});

/** The address of an API path, which cannot lead anywhere else: the request
 *  carries the API key. */
function apiURL(origin: string, path: string): URL {
	const full =
		/^\/?api\//.test(path) || URL.canParse(path)
			? path
			: `/api/v1/${path.replace(/^\//, "")}`;
	const url = new URL(full, `${origin}/`);
	if (url.origin !== origin || !url.pathname.startsWith("/api/"))
		throw new CliError(
			`${path} is not a path of the API at ${origin}. Use one like /projects.`,
		);
	return url;
}

function parseFields(fields: string[]): [string, string][] {
	return fields.map((field) => {
		const split = field.indexOf("=");
		if (split < 1) throw new CliError(`-f takes key=value, not "${field}".`);
		return [field.slice(0, split), field.slice(split + 1)];
	});
}

/** Prints the bytes as they are, except on a terminal, which they could drive
 *  and which wants a newline at the end. */
function printBody(ctx: Context, body: Uint8Array): void {
	if (body.length === 0) return;
	if (!ctx.stdout.isTTY) ctx.stdout.write(body);
	else print(ctx, stripControl(new TextDecoder().decode(body)).trimEnd());
}
