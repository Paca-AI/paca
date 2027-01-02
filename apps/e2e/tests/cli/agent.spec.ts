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

	test("with auto-approve off, a person answers what the coding CLI asks", async ({
		request,
		playwright,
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
		const withKey = await playwright.request.newContext({
			extraHTTPHeaders: { "X-API-Key": key.key },
		});
		try {
			const { agent, projectId } = await newAgent(person, "ask");
			const agentUrl = `${API_URL}/projects/${projectId}/agents/${agent.id}`;
			const minted = await request.post(`${agentUrl}/acp-bridge-token`);
			expect(minted.ok(), await minted.text()).toBeTruthy();
			const { token } = (await minted.json()).data as { token: string };
			person.start(["agent", "bridge"], {
				PACA_ACP_AGENT_ID: agent.id,
				PACA_ACP_TOKEN: token,
				PACA_ACP_SERVER: BASE_URL,
				PACA_API_KEY: key.key,
			});
			await expect
				.poll(() => connected(person, agent.handle), { timeout: 30_000 })
				.toBe(true);

			interface Event {
				event_type: string;
				payload: Record<string, unknown>;
			}
			const ask = async () => {
				const started = await person.json<{ conversation: { id: string } }>(
					"chat",
					"start",
					agent.handle,
					"--message",
					"Ask me first",
				);
				return `${API_URL}/projects/${projectId}/conversations/${started.conversation.id}`;
			};
			const event = async (conversation: string, type: string) => {
				const res = await request.get(`${conversation}/events`);
				expect(res.ok(), await res.text()).toBeTruthy();
				const { items } = (await res.json()).data as { items: Event[] };
				return items.find((e) => e.event_type === type)?.payload;
			};
			const waitForEvent = async (conversation: string, type: string) => {
				await expect
					.poll(() => event(conversation, type), {
						message: `a ${type} event`,
						timeout: 30_000,
					})
					.toBeTruthy();
				return (await event(conversation, type)) as Record<string, unknown>;
			};

			// Out of the box nobody is asked.
			const approved = await ask();
			await expect
				.poll(
					async () =>
						JSON.stringify(await event(approved, "agent_message_chunk")),
					{ timeout: 30_000 },
				)
				.toContain("The answer was: yes.");
			expect(await event(approved, "permission_request")).toBeUndefined();

			const off = await request.patch(agentUrl, {
				data: { acp_auto_approve: false },
			});
			expect(off.ok(), await off.text()).toBeTruthy();
			expect((await off.json()).data.acp_auto_approve).toBe(false);

			const asked = await ask();
			const shown = await waitForEvent(asked, "permission_request");
			expect(shown.toolCall).toMatchObject({
				title: "Remove the old build",
				rawInput: { command: "rm -rf build" },
			});
			expect(shown.options).toHaveLength(2);
			const answerUrl = `${asked}/permission-requests/${shown.requestId}/answer`;

			// The coding CLI could read this key, so it must not count.
			const refused = await withKey.post(answerUrl, {
				data: { option_id: "yes" },
			});
			expect(refused.status(), await refused.text()).toBe(403);
			const unknown = await request.post(answerUrl, {
				data: { option_id: "always" },
			});
			expect(unknown.status(), await unknown.text()).toBe(400);
			expect(await event(asked, "permission_resolved")).toBeUndefined();

			// The person who started the chat is told, as long as it waits.
			const unread = async (conversation = asked) => {
				const res = await request.get(`${API_URL}/users/me/notifications`);
				expect(res.ok(), await res.text()).toBeTruthy();
				const { items } = (await res.json()).data as {
					items: {
						type: string;
						conversation_id: string | null;
						read_at: string | null;
					}[];
				};
				return items.filter(
					(n) =>
						n.type === "question" &&
						conversation.endsWith(`/${n.conversation_id}`) &&
						!n.read_at,
				).length;
			};
			await expect.poll(() => unread(), { timeout: 30_000 }).toBe(1);

			const rejected = await request.post(answerUrl, {
				data: { option_id: "no" },
			});
			expect(rejected.status(), await rejected.text()).toBe(202);
			expect(await waitForEvent(asked, "permission_resolved")).toMatchObject({
				requestId: shown.requestId,
				outcome: "selected",
				optionId: "no",
				answeredBy: expect.any(String),
			});
			expect(
				JSON.stringify(await waitForEvent(asked, "agent_message_chunk")),
			).toContain("The answer was: no.");
			await expect.poll(() => unread(), { timeout: 30_000 }).toBe(0);
			const again = await request.post(answerUrl, {
				data: { option_id: "yes" },
			});
			expect(again.status(), await again.text()).toBe(409);

			const stopped = await ask();
			await waitForEvent(stopped, "permission_request");
			const stop = await request.post(`${stopped}/stop`);
			expect(stop.ok(), await stop.text()).toBeTruthy();
			expect(await waitForEvent(stopped, "permission_resolved")).toMatchObject({
				outcome: "cancelled",
			});

			// Nobody starts an automation's agent, so its maker is told.
			const project = `${API_URL}/projects/${projectId}`;
			const send = async (
				method: "get" | "post" | "patch",
				url: string,
				data?: unknown,
			) => {
				const res = await request[method](url, data ? { data } : {});
				expect(res.ok(), `${url}: ${await res.text()}`).toBeTruthy();
				return (await res.json()).data;
			};
			const { items: statuses } = (await send(
				"get",
				`${project}/task-statuses`,
			)) as { items: { id: string; name: string }[] };
			const inProgress = statuses.find((s) => s.name === "In Progress")?.id;
			const { items: members } = (await send("get", `${project}/members`)) as {
				items: { id: string; agent_id?: string | null }[];
			};
			const member = members.find((m) => m.agent_id === agent.id)?.id;
			const automation = `${project}/automations/${
				(await send("post", `${project}/automations`, { name: agent.name })).id
			}`;
			const node = async (kind: string, type: string, config: unknown) =>
				(
					await send("post", `${automation}/nodes`, {
						kind,
						type,
						config,
						pos_x: 0,
						pos_y: 0,
					})
				).id as string;
			const trigger = await node("trigger", "status_changed", {
				status_id: inProgress,
			});
			const start = await node("action", "trigger_ai_agent", {
				member_id: member,
				message: "Ask me first",
			});
			await send("post", `${automation}/edges`, {
				source_node_id: trigger,
				target_node_id: start,
			});
			const active = await request.post(`${automation}/activate`);
			expect(active.ok(), await active.text()).toBeTruthy();
			const task = await send("post", `${project}/tasks`, {
				title: agent.name,
			});
			await send("patch", `${project}/tasks/${task.id}`, {
				status_id: inProgress,
			});

			const runs = async () =>
				(await send("get", `${automation}/runs`)).items as {
					id: string;
					status: string;
				}[];
			await expect
				.poll(async () => (await runs()).length, { timeout: 30_000 })
				.toBe(1);
			const [run] = await runs();
			const startedConversation = async () =>
				JSON.stringify(
					await send("get", `${automation}/runs/${run.id}/steps`),
				).match(/"conversation_id":"([^"]+)"/)?.[1];
			await expect.poll(startedConversation, { timeout: 30_000 }).toBeTruthy();
			const automatic = `${project}/conversations/${await startedConversation()}`;
			const { requestId } = await waitForEvent(automatic, "permission_request");
			await expect.poll(() => unread(automatic), { timeout: 30_000 }).toBe(1);
			const allowed = await request.post(
				`${automatic}/permission-requests/${requestId}/answer`,
				{ data: { option_id: "yes" } },
			);
			expect(allowed.status(), await allowed.text()).toBe(202);
			await expect.poll(() => unread(automatic), { timeout: 30_000 }).toBe(0);
			await expect
				.poll(async () => (await runs())[0].status, { timeout: 30_000 })
				.toBe("completed");
		} finally {
			await withKey.dispose();
			await person.dispose();
			await request.delete(`${API_URL}/users/me/api-keys/${key.id}`);
		}
	});

	test("the agent's settings turn asking on, and its conversation takes the answers", async ({
		page,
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
			const { agent, projectId } = await newAgent(person, "card");
			const minted = await request.post(
				`${API_URL}/projects/${projectId}/agents/${agent.id}/acp-bridge-token`,
			);
			expect(minted.ok(), await minted.text()).toBeTruthy();
			const { token } = (await minted.json()).data as { token: string };
			person.start(["agent", "bridge"], {
				PACA_ACP_AGENT_ID: agent.id,
				PACA_ACP_TOKEN: token,
				PACA_ACP_SERVER: BASE_URL,
				PACA_API_KEY: key.key,
			});
			await expect
				.poll(() => connected(person, agent.handle), { timeout: 30_000 })
				.toBe(true);

			await signIn(page);
			await page.goto(`${BASE_URL}/projects/${projectId}/agents/${agent.id}`);
			const autoApprove = page.getByRole("switch", {
				name: "Auto-approve permission requests",
			});
			await expect(autoApprove).toBeChecked({ timeout: 30_000 });
			await autoApprove.click();
			await page.getByRole("button", { name: "Save changes" }).click();
			await expect(
				page.getByText("Agent settings updated successfully"),
			).toBeVisible();
			await page.reload();
			await expect(autoApprove).not.toBeChecked({ timeout: 30_000 });

			const openRequest = async () => {
				const started = await person.json<{ conversation: { id: string } }>(
					"chat",
					"start",
					agent.handle,
					"--message",
					"Ask me first",
				);
				await page.goto(
					`${BASE_URL}/projects/${projectId}/conversations/${started.conversation.id}`,
				);
				const card = page.getByRole("region", {
					name: "Permission needed: Remove the old build",
				});
				await expect(card).toBeVisible({ timeout: 30_000 });
				await expect(card.getByText("$ rm -rf build")).toBeVisible();
				await expect(
					card.getByRole("button", { name: "Allow once" }),
				).toBeEnabled();
				return card;
			};

			const answered = await openRequest();
			await answered.getByRole("button", { name: "Reject" }).click();
			await expect(answered.getByText(/ chose “Reject”\.$/)).toBeVisible({
				timeout: 30_000,
			});
			await expect(answered.getByRole("button")).toHaveCount(0);
			await expect(page.getByText("The answer was: no.")).toBeVisible();

			const stopped = await openRequest();
			await page.getByRole("button", { name: "Stop generating" }).click();
			await expect(stopped.getByText("Closed without an answer.")).toBeVisible({
				timeout: 30_000,
			});
			await expect(stopped.getByRole("button")).toHaveCount(0);
		} finally {
			await person.dispose();
			await request.delete(`${API_URL}/users/me/api-keys/${key.id}`);
		}
	});
});
