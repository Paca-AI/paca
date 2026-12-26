// spec: features/cli/agent.feature
// seed: tests/seed.spec.ts
//
// `paca agent login` and `paca agent bridge` end to end: the real binary signs
// this computer in as an ACP agent, runs a coding CLI for it (a stand-in that
// speaks ACP and has no model) and a chat gets its answer. Projects-level
// details of the sign-in are in projects/agent-sign-in.spec.ts.

import fs from "node:fs";
import path from "node:path";
import { expect, test } from "@playwright/test";
import {
	API_URL,
	authRequest,
	BASE_URL,
	cleanupProjectsByPrefix,
	newRunId,
	signIn,
} from "../helpers/e2e-api";
import { buildPaca, PacaCli, signInWithBrowser } from "../helpers/paca-cli";

const PREFIX = "E2E_CLIAGENT_";
const STAND_IN = path.resolve(__dirname, "../helpers/stand-in-acp.mjs");
const REPLY = "Hello from the stand-in coding CLI.";

interface Agent {
	id: string;
	handle: string;
	name: string;
}

/** Creates a project and an ACP agent in it that runs the stand-in. */
async function newAgent(cli: PacaCli, what: string) {
	const run = newRunId();
	const name = `${PREFIX}${what}_${run}`;
	// Handles are unique on the whole instance.
	const handle = `e2ecli-${what}-${run}`.toLowerCase();
	const prefix = `A${run.slice(-4)}`;
	const project = await cli.json<{ id: string }>(
		"project",
		"create",
		"--name",
		name,
		"--prefix",
		prefix,
	);
	await cli.ok("config", "set", "project", prefix);
	const log = path.join(cli.home, "stand-in.log");
	const agent = await cli.json<Agent>(
		"agent",
		"create",
		"--name",
		name,
		"--handle",
		handle,
		"--type",
		"acp",
		"--acp-provider",
		"custom",
		"--acp-command",
		`node,${STAND_IN},${log}`,
		"--role",
		"Editor",
	);
	return { agent, projectId: project.id, prefix, log };
}

const connected = async (cli: PacaCli, handle: string) =>
	(await cli.json<{ connected: boolean }>("agent", "status", handle)).connected;

/** Sends the agent a message and waits for the bridge's answer to arrive. */
async function chat(cli: PacaCli, handle: string): Promise<string> {
	const started = await cli.json<{ conversation: { id: string } }>(
		"chat",
		"start",
		handle,
		"--message",
		"Say hello",
	);
	const id = started.conversation.id;
	await expect
		.poll(async () => (await cli.ok("conversation", "events", id)).stdout, {
			message: "the agent's reply",
			timeout: 30_000,
		})
		.toContain(REPLY);
	return id;
}

test.describe("Running an agent on this computer", () => {
	let cli: PacaCli;

	test.beforeAll(() => {
		test.setTimeout(180_000); // The first build of the CLI.
		buildPaca();
	});
	test.beforeEach(() => {
		cli = new PacaCli();
	});
	test.afterEach(async () => {
		await cli.dispose();
	});
	test.afterAll(async ({ request }) => {
		await authRequest(request);
		await cleanupProjectsByPrefix(request, PREFIX);
	});

	test("signed in with OAuth, it answers a chat until it is disconnected", async ({
		page,
	}) => {
		await signIn(page);
		const person = await signInWithBrowser(cli, page, [
			"auth",
			"login",
			"--server",
			BASE_URL,
		]);
		expect(person.code, person.stderr).toBe(0);
		const { agent, projectId, log } = await newAgent(cli, "oauth");

		const signedIn = await signInWithBrowser(
			cli,
			page,
			["agent", "login", agent.handle],
			"Approve",
			async () => {
				await expect(
					page.getByRole("heading", { name: `run ${agent.name}?` }),
				).toBeVisible();
			},
		);
		expect(signedIn.code, signedIn.stderr).toBe(0);
		expect(signedIn.stderr).toContain(`paca agent bridge ${agent.id}`);

		// The handle that signed in names the agent to the bridge too.
		const bridge = cli.start(["agent", "bridge", agent.handle]);
		await expect
			.poll(() => connected(cli, agent.handle), {
				message: "the bridge to connect",
				timeout: 30_000,
			})
			.toBe(true);
		const conversation = await chat(cli, agent.handle);
		await page.goto(
			`${BASE_URL}/projects/${projectId}/conversations/${conversation}`,
		);
		await expect(page.getByText(REPLY)).toBeVisible();

		// The coding CLI is given Paca's tools as this agent, and no secret.
		const session = fs
			.readFileSync(log, "utf8")
			.split("\n")
			.find((line) => line.includes('"session/new"'));
		expect(session).toContain('"mcp"');
		expect(session).toContain('"--agent"');
		const stored = JSON.parse(fs.readFileSync(cli.configFile, "utf8")) as {
			servers: Record<
				string,
				{
					agents: Record<
						string,
						{ access_token: string; refresh_token: string }
					>;
				}
			>;
		};
		const token = stored.servers[BASE_URL].agents[agent.id];
		expect(token.access_token).toBeTruthy();
		const sent = fs.readFileSync(log, "utf8");
		expect(sent).not.toContain(token.access_token);
		expect(sent).not.toContain(token.refresh_token);

		await page.goto(`${BASE_URL}/account/security`);
		await page
			.getByRole("listitem")
			.filter({ hasText: `as agent ${agent.name}` })
			.getByRole("button", { name: /^Disconnect / })
			.click();
		await page
			.getByRole("dialog")
			.getByRole("button", { name: "Disconnect", exact: true })
			.click();
		await expect
			.poll(() => connected(cli, agent.handle), { timeout: 30_000 })
			.toBe(false);
		// With its sign-in gone, the bridge says so and stops.
		const ended = await bridge.result();
		expect(ended.code, ended.stderr).toBe(1);
		expect(ended.stderr).toContain("sign in again");
	});

	test("a bridge token from before still works, under the old variable names", async ({
		request,
	}) => {
		await authRequest(request);
		const created = await request.post(`${API_URL}/users/me/api-keys`, {
			data: { name: `${PREFIX}KEY_${newRunId()}` },
		});
		expect(created.ok(), await created.text()).toBeTruthy();
		const key = (await created.json()).data as { id: string; key: string };
		const person = new PacaCli({
			PACA_API_URL: BASE_URL,
			PACA_API_KEY: key.key,
		});
		try {
			const { agent, projectId } = await newAgent(person, "token");
			const minted = await request.post(
				`${API_URL}/projects/${projectId}/agents/${agent.id}/acp-bridge-token`,
			);
			expect(minted.ok(), await minted.text()).toBeTruthy();
			const { token } = (await minted.json()).data as { token: string };

			// What a paca-acp-bridge user had set; nobody is signed in here.
			cli.start(["agent", "bridge"], {
				PACA_ACP_AGENT_ID: agent.id,
				PACA_ACP_TOKEN: token,
				PACA_ACP_SERVER: BASE_URL,
				PACA_API_KEY: key.key,
			});
			await expect
				.poll(() => connected(person, agent.handle), { timeout: 30_000 })
				.toBe(true);
			await chat(person, agent.handle);
		} finally {
			await person.dispose();
			await request.delete(`${API_URL}/users/me/api-keys/${key.id}`);
		}
	});
});
