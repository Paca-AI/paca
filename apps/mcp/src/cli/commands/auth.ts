import { PacaAPIClient } from "../../api/client.js";
import { PacaAPIError } from "../../api/request.js";
import { type Context, defineCommand } from "../command.js";
import { configPath, loadConfig, saveConfig } from "../config.js";
import { CliError } from "../errors.js";
import { ask, readStdin } from "../input.js";
import { printError, printFields } from "../output.js";
import {
	apiConfig,
	noServer,
	parseKey,
	parseOrigin,
	resolveSession,
	savedHost,
	serverFlags,
} from "../session.js";
import { EXIT } from "../state.js";

const login = defineCommand({
	summary: "Sign in to a Paca server with an API key",
	flags: {
		url: { type: "string", value: "<url>", help: "Address of the server" },
		"with-token": {
			type: "boolean",
			help: "Read the API key from stdin instead of asking for it",
		},
		"insecure-http": {
			type: "boolean",
			help: "Allow sending the key to a remote http:// address",
		},
	},
	examples: [
		"paca auth login --url https://paca.example.com",
		"paca auth login --url https://paca.example.com --with-token < key.txt",
	],
	async run(ctx, values) {
		const origin = parseOrigin(await loginAddress(ctx, values.url));
		if (!values["insecure-http"] && sendsKeyInTheClear(origin))
			throw new CliError(
				`${origin} is not encrypted, so anyone on the way could read your key. Use its https:// address, or pass --insecure-http if you trust the network.`,
			);
		const apiKey = parseKey(
			values["with-token"]
				? (await readStdin(ctx)).toString()
				: await askForKey(ctx, origin),
		);

		const client = new PacaAPIClient(apiConfig({ origin, apiKey }));
		await client.listProjects({ pageSize: 1 });
		const account = await accountName(client);

		const config = await loadConfig(ctx.env);
		config.hosts[origin] = {
			...savedHost(config, origin),
			api_key: apiKey,
		};
		config.current = origin;
		await saveConfig(ctx.env, config);
		printError(ctx, `Signed in to ${origin} as ${account}.`);
		warnAboutEnvironment(ctx, origin);
	},
});

async function loginAddress(ctx: Context, flag?: string): Promise<string> {
	const known = flag || ctx.env.PACA_API_URL;
	if (known) return known;
	if (!ctx.stdin.isTTY)
		throw new CliError(
			"Name the server: paca auth login --url https://paca.example.com --with-token",
		);
	return ask(ctx, "Server address (such as https://paca.example.com): ");
}

function askForKey(ctx: Context, origin: string): Promise<string> {
	if (!ctx.stdin.isTTY)
		throw new CliError(
			`Pass the API key on stdin: paca auth login --url ${origin} --with-token < key.txt`,
		);
	printError(ctx, `Create an API key at ${origin}/account/api-keys`);
	return ask(ctx, "Paste it here (it is not shown): ", { hidden: true });
}

function sendsKeyInTheClear(origin: string): boolean {
	const { protocol, hostname } = new URL(origin);
	const loopback =
		hostname === "[::1]" ||
		/^127\.\d+\.\d+\.\d+$/.test(hostname) ||
		/(^|\.)localhost$/.test(hostname);
	return protocol === "http:" && !loopback;
}

/** Who the key belongs to. Agents and service accounts have no user. */
async function accountName(client: PacaAPIClient): Promise<string> {
	try {
		const user = await client.getCurrentUser();
		return `${user.full_name || user.username} (${user.username})`;
	} catch (err) {
		if (err instanceof PacaAPIError && err.status === 404)
			return "an agent or a service account";
		throw err;
	}
}

/** Says when the environment, not the saved sign-in for `origin`, decides. */
function warnAboutEnvironment(ctx: Context, origin: string): void {
	const { PACA_API_URL: url, PACA_API_KEY: key } = ctx.env;
	if (key || (url && parseOrigin(url) !== origin))
		printError(
			ctx,
			`Note: ${key ? "PACA_API_KEY" : "PACA_API_URL"} is set in the environment and is used instead of the saved sign-in.`,
		);
}

const status = defineCommand({
	summary: "Show which server and account commands use",
	flags: serverFlags,
	async run(ctx, values) {
		const session = await resolveSession(ctx.env, values.url);
		const account = await accountName(new PacaAPIClient(apiConfig(session)));
		const project = ctx.env.PACA_PROJECT_ID || session.savedProject;
		const config = await loadConfig(ctx.env);
		printFields(ctx, [
			["Server", session.origin],
			["Account", account],
			["API key from", session.keySource],
			["Default project", project ?? "none"],
			["Saved sign-ins", Object.keys(config.hosts).join(", ") || "none"],
		]);
		if (!values.url && config.current)
			warnAboutEnvironment(ctx, config.current);
	},
});

const switchServer = defineCommand({
	summary: "Use another server you are signed in to",
	args: ["<url>"],
	flags: {},
	async run(ctx, _values, [address]) {
		const origin = parseOrigin(address);
		const config = await loadConfig(ctx.env);
		if (!savedHost(config, origin))
			throw new CliError(
				`You are not signed in to ${origin}. Saved: ${Object.keys(config.hosts).join(", ") || "none"}. Run: paca auth login --url ${origin}`,
				EXIT.notSignedIn,
			);
		config.current = origin;
		await saveConfig(ctx.env, config);
		printError(ctx, `Commands now use ${origin}.`);
		warnAboutEnvironment(ctx, origin);
	},
});

const logout = defineCommand({
	summary: "Remove a saved sign-in (default: the current one)",
	args: ["[url]"],
	flags: {},
	async run(ctx, _values, [address]) {
		const config = await loadConfig(ctx.env);
		const origin = address ? parseOrigin(address) : config.current;
		if (!origin) throw noServer(config);
		if (!savedHost(config, origin))
			throw new CliError(
				`There is no saved sign-in for ${origin} in ${configPath(ctx.env)}.`,
				EXIT.notSignedIn,
			);
		delete config.hosts[origin];
		if (config.current === origin) delete config.current;
		await saveConfig(ctx.env, config);
		printError(
			ctx,
			`Signed out of ${origin}. The key itself still works until you delete it at ${origin}/account/api-keys`,
		);
	},
});

export const auth = { login, status, switch: switchServer, logout };
