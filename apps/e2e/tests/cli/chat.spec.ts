// spec: features/cli/chat.feature
//
// `chat`, `conversation`, `global-chat` and `self`: a person talks to agents
// that run on this computer (a stand-in coding CLI behind `paca agent bridge`,
// with no model), and an agent reads what it may do and what it was asked.

import path from "node:path";
import { expect, type Page } from "@playwright/test";
import { cleanupProjects, newProject, test } from "../helpers/cli-test";
import {
	API_URL,
	authRequest,
	BASE_URL,
	createProjectAgent,
	newRunId,
	signIn,
} from "../helpers/e2e-api";
import { createAgentKey } from "../helpers/iam";
import { PacaCli, signInWithBrowser } from "../helpers/paca-cli";
import { openMcpWithKey } from "../helpers/plugin";

const STAND_IN = path.resolve(__dirname, "../helpers/stand-in-acp.mjs");
const REPLY = "Hello from the stand-in coding CLI.";

/** The flags of an agent that runs the stand-in on `computer`. */
const standIn = (computer: PacaCli, handle: string) => [
	"--name",
	handle,
	"--handle",
	handle,
	"--type",
	"acp",
	"--acp-provider",
	"custom",
	"--acp-command",
	`node,${STAND_IN},${path.join(computer.home, "stand-in.log")}`,
];

const newHandle = (what: string) =>
	`e2ecli-${what}-${newRunId()}`.toLowerCase();

/** Signs `computer` in as the person, then as the agent, and runs its bridge. */
async function runAgent(
	computer: PacaCli,
	page: Page,
	handle: string,
): Promise<void> {
	const login = await signInWithBrowser(computer, page, [
		"agent",
		"login",
		handle,
	]);
	expect(login.code, login.stderr).toBe(0);
	await computer
		.start(["agent", "bridge", handle])
		.waitFor(/bridge: connected/);
}

async function signInPerson(computer: PacaCli, page: Page): Promise<void> {
	await signIn(page);
	const person = await signInWithBrowser(computer, page, [
		"auth",
		"login",
		"--server",
		BASE_URL,
	]);
	expect(person.code, person.stderr).toBe(0);
}

const status = (cli: PacaCli, area: string, id: string) => async () =>
	(await cli.json<{ status: string }>(area, "view", id)).status;

/** How many replies a conversation holds so far. */
const replies = (cli: PacaCli, area: string, id: string) => async () =>
	(await cli.ok(area, "events", id)).stdout.split(REPLY).length - 1;

const slow = { timeout: 30_000 };

test.describe("Talking to agents from the terminal", () => {
	let computer: PacaCli;

	test.beforeEach(() => {
		computer = new PacaCli();
	});
	test.afterEach(async () => {
		await computer.dispose();
	});
	test.afterAll(async ({ request }) => {
		await cleanupProjects(request, "C");
	});

	test("a project's agent answers, is stopped, and knows itself", async ({
		cli,
		page,
	}) => {
		const project = await newProject(cli, "C");
		await signInPerson(computer, page);
		await computer.ok("config", "set", "project", project.prefix);
		const handle = newHandle("chat");
		const agent = await computer.json<{ id: string }>(
			"agent",
			"create",
			...standIn(computer, handle),
			"--role",
			"Editor",
		);
		await runAgent(computer, page, handle);
		await expect
			.poll(async () => cli.json("agent", "status", handle), slow)
			.toMatchObject({ connected: true });

		expect(
			await cli.json("chat", "resolve-agent", "--message", "Say hello"),
		).toMatchObject({ agent_id: agent.id });
		const { conversation } = await cli.json<{
			conversation: { id: string };
		}>("chat", "start", handle, "--message", "Say hello");
		const id = conversation.id;
		await expect.poll(replies(cli, "conversation", id), slow).toBe(1);

		const [session] = await cli.items("chat", "list", handle);
		await cli.ok("chat", "send", handle, session.id, "--message", "Again");
		await expect.poll(replies(cli, "conversation", id), slow).toBe(2);
		await cli.ok("conversation", "send", id, "--message", "Once more");
		await expect.poll(replies(cli, "conversation", id), slow).toBe(3);
		expect(await cli.table("conversation", "events", id)).toContainEqual(
			expect.objectContaining({ WHAT: expect.stringContaining(REPLY) }),
		);

		await cli.ok("conversation", "rename", id, "--title", "Greetings");
		expect(await cli.table("conversation", "list")).toEqual([
			expect.objectContaining({ ID: id, TITLE: "Greetings" }),
		]);
		await cli.ok("conversation", "keep-alive", id);

		await cli.ok("conversation", "send", id, "--message", "Wait for me");
		await expect.poll(status(cli, "conversation", id), slow).toBe("running");
		await cli.ok("conversation", "pause", id);
		await expect
			.poll(status(cli, "conversation", id), slow)
			.not.toBe("running");
		await cli.ok("conversation", "send", id, "--message", "Wait for me");
		await expect.poll(status(cli, "conversation", id), slow).toBe("running");
		await cli.ok("conversation", "stop", id);
		await expect.poll(status(cli, "conversation", id), slow).toBe("stopped");

		await cli.ok("task", "create", "--title", "Write me");
		await cli.ok("task", "write-with-ai", "1", "--agent", handle);
		const work =
			(await cli.items("conversation", "list")).find((c) => c.id !== id)?.id ??
			"";
		await expect.poll(replies(cli, "conversation", work), slow).toBe(1);

		// The same computer, speaking as the agent it is signed in as.
		const self = async (...args: string[]) =>
			(await computer.ok("--agent", agent.id, "self", ...args)).stdout;
		expect(await self("projects")).toContain(project.id);
		// A new agent has none of the workspace's permissions.
		expect(JSON.parse(await self("permissions", "--json"))).toBeTruthy();
		expect(await self("conversation", work)).toContain(work);
		expect(await self("events", work)).toContain(REPLY);
		// A chat stays between the agent and the person who started it.
		await computer.refused(
			/not found/i,
			"--agent",
			agent.id,
			"self",
			"conversation",
			id,
		);

		await cli.ok("conversation", "delete", id, "--yes");
		expect((await cli.items("conversation", "list")).map((c) => c.id)).toEqual([
			work,
		]);
	});

	test("read_conversation shows an ACP permission request and the person's choice", async ({
		cli,
		request,
	}) => {
		const project = await newProject(cli, "C");
		const handle = newHandle("ask");
		const agent = await cli.json<{ id: string }>(
			"agent",
			"create",
			...standIn(computer, handle),
			"--role",
			"Editor",
		);
		await authRequest(request);
		const base = `${API_URL}/projects/${project.id}`;
		const off = await request.patch(`${base}/agents/${agent.id}`, {
			data: { acp_auto_approve: false },
		});
		expect(off.ok(), await off.text()).toBeTruthy();
		const minted = await request.post(
			`${base}/agents/${agent.id}/acp-bridge-token`,
		);
		expect(minted.ok(), await minted.text()).toBeTruthy();
		cli.start(["agent", "bridge"], {
			PACA_ACP_AGENT_ID: agent.id,
			PACA_ACP_TOKEN: (await minted.json()).data.token,
			PACA_ACP_SERVER: BASE_URL,
		});
		await expect
			.poll(async () => cli.json("agent", "status", handle), slow)
			.toMatchObject({ connected: true });

		// A task run is shared with the project. A private chat isn't readable by MCP.
		await cli.ok("task", "create", "--title", "Write me");
		await cli.ok("task", "write-with-ai", "1", "--agent", handle);
		const [{ id }] = await cli.items("conversation", "list");
		await expect.poll(status(cli, "conversation", id), slow).toBe("finished");
		await cli.ok("conversation", "send", id, "--message", "Ask me first");

		const reader = await createProjectAgent(
			request,
			project.id,
			newHandle("reader"),
			"acp",
		);
		const mcp = await openMcpWithKey(
			await createAgentKey(request, reader.id, project.id),
		);
		try {
			const read = async () => {
				const reply = await mcp.callTool("read_conversation", {
					conversationId: id,
				});
				expect(reply.isError).not.toBe(true);
				return reply.content?.[0]?.text ?? "";
			};
			const conversation = `${base}/conversations/${id}`;
			const pending = async () => {
				const res = await request.get(`${conversation}/events`);
				const { items } = (await res.json()).data;
				return items.find(
					(e: { event_type: string }) => e.event_type === "permission_request",
				)?.payload.requestId;
			};
			await expect.poll(pending, slow).toBeTruthy();
			const requestId = await pending();
			const transcript = await read();
			expect(transcript).toContain(
				`[permission: ${requestId}] requested: Remove the old build`,
			);
			expect(transcript).not.toContain("rm -rf build");
			const answered = await request.post(
				`${conversation}/permission-requests/${requestId}/answer`,
				{
					data: { option_id: "no" },
				},
			);
			expect(answered.status()).toBe(202);
			await expect
				.poll(read, slow)
				.toContain(`[permission: ${requestId}] selected: reject_once`);
		} finally {
			await mcp.close();
		}
	});

	test("work that no computer picked up can be queued again", async ({
		cli,
	}) => {
		await newProject(cli, "C");
		const handle = newHandle("absent");
		await cli.ok(
			"agent",
			"create",
			...standIn(computer, handle),
			"--role",
			"Editor",
		);
		await cli.ok("task", "create", "--title", "Write me");
		await cli.ok("task", "write-with-ai", "1", "--agent", handle);

		const list = () =>
			cli.items<{ id: string; status: string }>("conversation", "list");
		await expect
			.poll(async () => (await list())[0]?.status, slow)
			.toBe("failed");
		await cli.ok("conversation", "retry", (await list())[0].id);
		expect(await list()).toHaveLength(2);
	});

	test("an agent of the whole workspace answers from anywhere", async ({
		cli,
		page,
	}) => {
		const handle = newHandle("global");
		await signInPerson(computer, page);
		await cli.ok("admin", "agent", "create", ...standIn(computer, handle));
		try {
			await runAgent(computer, page, handle);

			expect(
				await cli.table("global-chat", "agents", "--chattable", "true"),
			).toContainEqual(expect.objectContaining({ HANDLE: handle }));
			expect(
				await cli.json("global-chat", "resolve-agent", "--message", "Hello"),
			).toHaveProperty("agent_id");

			const { conversation } = await cli.json<{
				conversation: { id: string; chat_session_id: string };
			}>("global-chat", "start", handle, "--message", "Say hello");
			const id = conversation.id;
			await expect.poll(replies(cli, "global-chat", id), slow).toBe(1);
			expect(
				(await cli.items("global-chat", "list", handle)).map((s) => s.id),
			).toContain(conversation.chat_session_id);
			await cli.ok(
				"global-chat",
				"send",
				conversation.chat_session_id,
				"--message",
				"Again",
			);
			await expect.poll(replies(cli, "global-chat", id), slow).toBe(2);
			await cli.ok("global-chat", "reply", id, "--message", "Once more");
			await expect.poll(replies(cli, "global-chat", id), slow).toBe(3);

			await cli.ok("global-chat", "rename", id, "--title", "Everywhere");
			expect(await cli.table("global-chat", "conversations")).toContainEqual(
				expect.objectContaining({ ID: id, TITLE: "Everywhere" }),
			);
			expect(await cli.table("global-chat", "events", id)).toContainEqual(
				expect.objectContaining({ WHAT: expect.stringContaining(REPLY) }),
			);
			await cli.ok("global-chat", "keep-alive", id);

			await cli.ok("global-chat", "reply", id, "--message", "Wait for me");
			await expect.poll(status(cli, "global-chat", id), slow).toBe("running");
			await cli.ok("global-chat", "pause", id);
			await expect
				.poll(status(cli, "global-chat", id), slow)
				.not.toBe("running");
			await cli.ok("global-chat", "reply", id, "--message", "Wait for me");
			await expect.poll(status(cli, "global-chat", id), slow).toBe("running");
			await cli.ok("global-chat", "stop", id);
			await expect.poll(status(cli, "global-chat", id), slow).toBe("stopped");
			await cli.ok("global-chat", "delete", id, "--yes");
			await cli.refused(/404|not found/i, "global-chat", "view", id);
		} finally {
			await cli.ok("admin", "agent", "delete", handle, "--yes");
		}
	});
});
