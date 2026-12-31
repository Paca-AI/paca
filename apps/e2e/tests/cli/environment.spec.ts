// spec: features/cli/environment.feature
//
// Every `environment` and `annotation` command, on a real sandbox: its
// lifecycle, folders, SSH keys and forwarded ports, and the comments pinned to
// a page served from one. Needs a stack that can start sandboxes (compose).

import { execFileSync } from "node:child_process";
import { generateKeyPairSync } from "node:crypto";
import { expect } from "@playwright/test";
import { cleanupProjects, newProject, test } from "../helpers/cli-test";
import {
	API_URL,
	authRequest,
	cleanupUsersByPrefix,
	newRunId,
} from "../helpers/e2e-api";
import { stackReachable } from "../helpers/git-stack";
import { asUser, createPerson } from "../helpers/iam";
import type { PacaCli } from "../helpers/paca-cli";

const PIXEL = Buffer.from(
	"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAAAAAA6fptVAAAACklEQVR4nGNoAAAAggCBd81ytgAAAABJRU5ErkJggg==",
	"base64",
);

const USERS = "e2ecli-commented-";

/** Whether the image the compose stack starts sandboxes from is built. */
function sandboxImage(): boolean {
	try {
		execFileSync(
			"docker",
			["image", "inspect", "paca-agent-server-goose:e2e"],
			{ stdio: "ignore" },
		);
		return true;
	} catch {
		return false;
	}
}

/** A new SSH public key, as `ssh-keygen` writes one. */
function sshKey(): string {
	const { publicKey } = generateKeyPairSync("ed25519");
	const raw = publicKey.export({ type: "spki", format: "der" }).subarray(-32);
	const field = (bytes: Buffer) =>
		Buffer.concat([Buffer.from([0, 0, 0, bytes.length]), bytes]);
	const blob = Buffer.concat([field(Buffer.from("ssh-ed25519")), field(raw)]);
	return `ssh-ed25519 ${blob.toString("base64")} e2e`;
}

const becomes = (cli: PacaCli, name: string, status: string) =>
	expect
		.poll(
			async () =>
				(await cli.json<{ status: string }>("environment", "view", name))
					.status,
			{ message: `${name} to be ${status}`, timeout: 120_000 },
		)
		.toBe(status);

test.describe("Environments and page comments from the terminal", () => {
	test.beforeAll(() => {
		test.skip(
			!stackReachable() || !sandboxImage(),
			"needs the compose stack and its sandbox image",
		);
	});
	test.afterAll(async ({ request }) => {
		await cleanupProjects(request, "E");
		await cleanupUsersByPrefix(request, USERS);
	});

	test("a sandbox is worked in, commented on, and deleted", async ({
		cli,
		request,
		playwright,
	}) => {
		test.setTimeout(420_000);
		const project = await newProject(cli, "E");
		await cli.ok("environment", "config");
		await cli.ok("environment", "create", "--name", "Box");
		await becomes(cli, "Box", "running");
		expect(await cli.table("environment", "list")).toContainEqual(
			expect.objectContaining({ NAME: "Box" }),
		);
		await cli.ok(
			"environment",
			"edit",
			"Box",
			"--name",
			"Bench",
			"--idle-timeout-minutes",
			"60",
		);
		const environment = await cli.json<{ id: string; name: string }>(
			"environment",
			"view",
			"Bench",
		);
		expect(environment).toMatchObject({
			name: "Bench",
			idle_timeout_minutes: 60,
		});
		await cli.ok("environment", "keep-alive", "Bench");

		await cli.ok(
			"environment",
			"browse",
			"Bench",
			"--path",
			"/home/paca/workspaces",
		);
		await cli.ok(
			"environment",
			"folder",
			"add",
			"Bench",
			"--path",
			"/home/paca/workspaces/app",
		);
		const folders = () => cli.table("environment", "folder", "list", "Bench");
		const folder = (await folders()).find((f) => f.PATH.endsWith("/app"));
		expect(folder, "the added folder").toBeTruthy();
		await cli.ok(
			"environment",
			"folder",
			"remove",
			"Bench",
			folder?.ID ?? "",
			"--yes",
		);
		expect((await folders()).map((f) => f.ID)).not.toContain(folder?.ID);

		await cli.ok(
			"environment",
			"ssh-key",
			"add",
			"Bench",
			"--label",
			"laptop",
			"--key",
			sshKey(),
		);
		const [key] = await cli.table("environment", "ssh-key", "list", "Bench");
		expect(key).toMatchObject({ LABEL: "laptop" });
		expect(key.FINGERPRINT).toContain("SHA256:");
		await cli.ok("environment", "ssh-key", "remove", "Bench", key.ID, "--yes");
		expect(await cli.items("environment", "ssh-key", "list", "Bench")).toEqual(
			[],
		);

		await cli.ok(
			"environment",
			"port",
			"add",
			"Bench",
			"--label",
			"web",
			"--port",
			"3000",
		);
		const [port] = await cli.table("environment", "port", "list", "Bench");
		expect(port).toMatchObject({ LABEL: "web", PORT: "3000" });
		await cli.ok("environment", "port", "view", "Bench", port.ID);
		// Only a backend that publishes ports on a host has one to look up.
		const { host_port: hostPort } = await cli.json<{
			host_port: number | null;
		}>("environment", "port", "view", "Bench", port.ID);
		if (hostPort) {
			await cli.ok(
				"environment",
				"port",
				"resolve",
				"--host-port",
				String(hostPort),
			);
		} else {
			await cli.refused(
				/404|not found/i,
				"environment",
				"port",
				"resolve",
				"--host-port",
				"1",
			);
		}

		const at = ["Bench", port.ID];
		const note = await cli.json<{ id: string }>(
			"annotation",
			"port",
			"create",
			...at,
			"--page-path",
			"/shop",
			"--selector",
			"#buy",
			"--body",
			"Too small",
		);
		expect(await cli.table("annotation", "port", "list", ...at)).toEqual([
			{ BODY: "Too small", STATUS: "open", PAGE: "/shop", ID: note.id },
		]);
		expect(await cli.table("annotation", "list")).toContainEqual(
			expect.objectContaining({ BODY: "Too small", ID: note.id }),
		);
		await cli.ok("annotation", "view", note.id);
		await cli.ok("annotation", "comment", ...at, note.id, "--body", "Agreed");
		const viewed = () =>
			cli.json<{ status: string; task_id?: string | null }>(
				"annotation",
				"port",
				"view",
				...at,
				note.id,
			);
		expect(JSON.stringify(await viewed())).toContain("Agreed");
		await cli.ok("annotation", "resolve", ...at, note.id);
		expect(await viewed()).toMatchObject({ status: "resolved" });
		await cli.ok("annotation", "reopen", ...at, note.id);
		expect(await viewed()).toMatchObject({ status: "open" });
		await authRequest(request);
		const { username } = await createPerson(
			request,
			playwright,
			`${USERS}${newRunId()}`.toLowerCase(),
		);
		await cli.ok("member", "add", "--user", username, "--role", "Editor");
		await cli.ok(
			"annotation",
			"create-task",
			...at,
			note.id,
			"--type",
			"Bug",
			"--assignee",
			username,
		);
		const { task_id: taskId } = await viewed();
		expect(taskId).toBeTruthy();
		// Being given the task is news, as when it is made on the board.
		await asUser(playwright, username, (api) =>
			expect
				.poll(
					async () => {
						const inbox = await api.get(`${API_URL}/users/me/notifications`);
						return (await inbox.json()).data.items;
					},
					{ timeout: 30_000 },
				)
				.toContainEqual(
					expect.objectContaining({ type: "assigned", task_id: taskId }),
				),
		);

		// The browser extension takes the screenshot; the command line reads it.
		const annotations = `${API_URL}/projects/${project.id}/environments/${environment.id}/port-forwards/${port.ID}/annotations`;
		const upload = await request.post(`${annotations}/upload-url`, {
			data: {
				file_name: "shot.png",
				content_type: "image/png",
				file_size: PIXEL.length,
			},
		});
		expect(upload.ok(), await upload.text()).toBeTruthy();
		const { file_id: fileId, upload_url: uploadUrl } = (await upload.json())
			.data as { file_id: string; upload_url: string };
		const stored = await request.put(uploadUrl, {
			headers: { "Content-Type": "image/png" },
			data: PIXEL,
		});
		expect(stored.ok(), await stored.text()).toBeTruthy();
		const completed = await request.post(
			`${annotations}/${note.id}/complete-upload`,
			{ data: { file_id: fileId } },
		);
		expect(completed.ok(), await completed.text()).toBeTruthy();
		const shot = await cli.json<{ url: string }>(
			"annotation",
			"screenshot",
			"url",
			...at,
			note.id,
		);
		expect(shot.url).toContain("http");

		await cli.ok("environment", "port", "remove", "Bench", port.ID, "--yes");
		expect(await cli.items("environment", "port", "list", "Bench")).toEqual([]);

		// An agent that runs a coding CLI inside the sandbox, not signed in.
		expect(
			await cli.json(
				"environment",
				"cli-login",
				"verify",
				"Bench",
				"--provider",
				"claude-code",
			),
		).toMatchObject({ authenticated: false });
		const handle = `e2ecli-boxed-${newRunId()}`.toLowerCase();
		await cli.ok(
			"agent",
			"create",
			"--name",
			handle,
			"--handle",
			handle,
			"--type",
			"provider_cli",
			"--cli-provider",
			"claude-code",
			"--environment",
			"Bench",
			"--role",
			"Editor",
		);
		expect(
			await cli.json("agent", "cli-login", "verify", handle),
		).toMatchObject({ authenticated: false });
		await cli.ok("agent", "delete", handle, "--yes");

		await cli.ok("environment", "restart", "Bench");
		await becomes(cli, "Bench", "running");
		await cli.ok("environment", "stop", "Bench");
		await becomes(cli, "Bench", "stopped");
		await cli.ok("environment", "start", "Bench");
		await becomes(cli, "Bench", "running");
		await cli.ok("environment", "delete", "Bench", "--yes");
		await expect
			.poll(() => cli.items("environment", "list"), { timeout: 120_000 })
			.toEqual([]);
	});
});
