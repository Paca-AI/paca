// spec: features/realtime/notification-plugin-events.feature
// seed: tests/seed.spec.ts
//
// Plugins receive notifications from the plugin stream in Valkey, which nothing
// in the web app shows, so the specs read the stream with `docker exec`. The
// e2e stack has no LLM credentials, so the agent's question is put on the
// conversation event stream the way agent-runner does it.

import { execFileSync } from "node:child_process";
import {
	type APIRequestContext,
	expect,
	type Page,
	test,
} from "@playwright/test";
import {
	API_URL,
	authRequest,
	cleanupProjectsByPrefix,
	createProject,
	createProjectAgent,
	newRunId,
	signIn,
	startProjectChat,
	USERNAME,
} from "../helpers/e2e-api";

const PREFIX = "E2E_PLUGIN_EVENTS_";
const RUN_ID = newRunId();
const VALKEY_CONTAINER =
	process.env.E2E_VALKEY_CONTAINER ?? "paca-e2e-valkey-1";
const PLUGIN_STREAM = "paca.plugin_events";
const AGENT_STREAM = "paca:agent:events";

function valkey(...args: string[]): string | null {
	try {
		return execFileSync(
			"docker",
			["exec", VALKEY_CONTAINER, "valkey-cli", ...args],
			// The stream holds every event of the run: far past the 1 MB
			// execFileSync allows by default.
			{ encoding: "utf8", timeout: 10_000, maxBuffer: 64 * 1024 * 1024 },
		).trim();
	} catch {
		return null;
	}
}

interface PluginEvent {
	topic: string;
	payload: Record<string, unknown>;
}

/** The plugin events of one topic whose link opens the given page. */
function pluginEvents(topic: string, path: string): PluginEvent[] {
	const raw = valkey("--json", "XREVRANGE", PLUGIN_STREAM, "+", "-");
	const entries = JSON.parse(raw || "[]") as Array<[string, string[]]>;
	return entries
		.map(([, fields]) => {
			const value = (name: string) => fields[fields.indexOf(name) + 1];
			return { topic: value("type"), payload: JSON.parse(value("payload")) };
		})
		.filter(
			(e) =>
				e.topic === topic && String(e.payload.link_url ?? "").endsWith(path),
		);
}

/** Waits for the event, then makes sure it was published only once. */
async function onlyPluginEvent(topic: string, path: string) {
	await expect
		.poll(() => pluginEvents(topic, path).length, { timeout: 20_000 })
		.toBeGreaterThan(0);
	const events = pluginEvents(topic, path);
	expect(events).toHaveLength(1);
	return events[0].payload;
}

async function api(
	request: APIRequestContext,
	method: "get" | "post" | "patch",
	path: string,
	data?: unknown,
) {
	const response = await request[method](
		`${API_URL}${path}`,
		data ? { data } : {},
	);
	expect(response.ok(), await response.text()).toBeTruthy();
	return (await response.json()).data;
}

/** Puts the result of an agent's ask_user_question call on the event stream. */
function agentAsks(conversationId: string, block: string) {
	const payload = JSON.stringify({
		sessionUpdate: "tool_call_update",
		status: "completed",
		content: [
			{
				type: "content",
				content: {
					type: "text",
					text: `Question shown to the user.\n\n\`\`\`paca-ask\n${block}\n\`\`\``,
				},
			},
		],
	});
	const id = valkey(
		...["XADD", AGENT_STREAM, "*", "event_type", "tool_call_update"],
		...["conversation_id", conversationId, "payload", payload],
	);
	expect(id, "the event was added to the stream").toMatch(/^\d+-\d+$/);
}

async function openBell(page: Page) {
	await signIn(page);
	await page.getByRole("button", { name: "Notifications" }).click();
}

test.describe("Notification events for plugins", () => {
	test.skip(
		valkey("PING") !== "PONG",
		"needs `docker exec` access to the e2e Valkey",
	);

	let projectId: string;
	let accountId: string;
	let counter = 0;

	test.beforeEach(async ({ request }) => {
		await authRequest(request);
		await cleanupProjectsByPrefix(request, PREFIX);
		counter += 1;
		projectId = await createProject(request, `${PREFIX}${RUN_ID}_${counter}`);
		accountId = (await api(request, "get", "/users/me")).id;
	});

	test.afterEach(async ({ request }) => {
		await authRequest(request);
		await cleanupProjectsByPrefix(request, PREFIX);
	});

	test("an automation's notify action", async ({ page, request }) => {
		const members = await api(request, "get", `/projects/${projectId}/members`);
		const admin = members.items.find(
			(m: { username: string }) => m.username === USERNAME,
		);
		const statuses = await api(
			request,
			"get",
			`/projects/${projectId}/task-statuses`,
		);
		const inProgress = statuses.items.find(
			(s: { name: string }) => s.name === "In Progress",
		).id;

		const automations = `/projects/${projectId}/automations`;
		const automation = await api(request, "post", automations, {
			name: `${PREFIX}alert`,
		});
		const node = (kind: string, type: string, config: unknown) =>
			api(request, "post", `${automations}/${automation.id}/nodes`, {
				...{ kind, type, config, pos_x: 120, pos_y: 120 },
			});
		const trigger = await node("trigger", "status_changed", {
			status_id: inProgress,
		});
		const message = `Ready for review ${RUN_ID}`;
		const action = await node("action", "notify", {
			notify: { recipients: ["assignees"], message },
		});
		await api(request, "post", `${automations}/${automation.id}/edges`, {
			source_node_id: trigger.id,
			target_node_id: action.id,
		});
		await api(request, "post", `${automations}/${automation.id}/activate`);

		const title = `${PREFIX}task`;
		const tasks = `/projects/${projectId}/tasks`;
		const task = await api(request, "post", tasks, {
			title,
			assignee_ids: [admin.id],
		});
		await api(request, "patch", `${tasks}/${task.id}`, {
			status_id: inProgress,
		});

		const path = `/projects/${projectId}/tasks/${task.id}`;
		expect(
			await onlyPluginEvent("notification.automation", path),
		).toMatchObject({
			recipient_account_id: accountId,
			actor_name: "",
			entity_title: title,
			message,
		});

		await openBell(page);
		await expect(
			page.getByText(`Automation: ${message}`).first(),
		).toBeVisible();
	});

	test("an agent's question in a project chat", async ({ page, request }) => {
		const agent = await createProjectAgent(
			request,
			projectId,
			`${PREFIX}agent_${RUN_ID}`,
		);
		const chat = await startProjectChat(request, projectId, agent.id, "Hello");
		agentAsks(
			chat.id,
			JSON.stringify({
				type: "paca-ask-question",
				question: "Which color?",
				options: [{ label: "Red" }, { label: "Blue" }],
				multiSelect: false,
			}),
		);

		const path = `/projects/${projectId}/conversations/${chat.id}`;
		expect(await onlyPluginEvent("notification.question", path)).toMatchObject({
			recipient_account_id: accountId,
			actor_name: agent.name,
			message: "Which color?",
		});

		await openBell(page);
		await page
			.getByText(/asked you a question/)
			.first()
			.click();
		await expect(page).toHaveURL(new RegExp(`${path}$`));
	});

	test("an agent's question that can't be read", async ({ request }) => {
		const agent = await createProjectAgent(
			request,
			projectId,
			`${PREFIX}damaged_${RUN_ID}`,
		);
		const chat = await startProjectChat(request, projectId, agent.id, "Hello");
		agentAsks(chat.id, '{"question": "cut off');

		const payload = await onlyPluginEvent(
			"notification.question",
			`/projects/${projectId}/conversations/${chat.id}`,
		);
		expect(payload).toMatchObject({
			recipient_account_id: accountId,
			actor_name: agent.name,
		});
		expect(payload).not.toHaveProperty("message");
	});
});
