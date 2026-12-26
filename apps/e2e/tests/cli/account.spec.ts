// spec: features/cli/account.feature
//
// What is one's own (profile, notifications), what the server says about
// itself, and the commands that stand in for what has none: `api` and
// `mcp call`. Signing in is in sign-in.spec.ts.

import fs from "node:fs";
import path from "node:path";
import { expect } from "@playwright/test";
import { cleanupProjects, newProject, test } from "../helpers/cli-test";
import {
	API_URL,
	authRequest,
	BASE_URL,
	cleanupUsersByPrefix,
	createUserWithPassword,
	newRunId,
	RESTRICTED_PASSWORD,
} from "../helpers/e2e-api";
import { PacaCli } from "../helpers/paca-cli";

const USERS = "E2E_CLIACC_";
const PIXEL = Buffer.from(
	"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAAAAAA6fptVAAAACklEQVR4nGNoAAAAggCBd81ytgAAAABJRU5ErkJggg==",
	"base64",
);

test.describe("One's own account from the terminal", () => {
	test.afterAll(async ({ request }) => {
		await cleanupProjects(request, "N");
		await authRequest(request);
		await cleanupUsersByPrefix(request, USERS);
	});

	test("a profile and its notifications are one's own", async ({
		cli,
		request,
		playwright,
	}) => {
		const username = `${USERS}${newRunId()}`;
		await authRequest(request);
		await createUserWithPassword(request, playwright, {
			username,
			fullName: "Nia Notified",
		});
		const signedIn = await playwright.request.newContext();
		await signedIn.post(`${API_URL}/auth/login`, {
			data: { username, password: RESTRICTED_PASSWORD, rememberMe: false },
		});
		const created = await signedIn.post(`${API_URL}/users/me/api-keys`, {
			data: { name: "e2e" },
		});
		expect(created.ok(), await created.text()).toBeTruthy();
		const { key } = (await created.json()).data as { key: string };
		await signedIn.dispose();
		const theirs = new PacaCli({ PACA_API_URL: BASE_URL, PACA_API_KEY: key });
		try {
			await theirs.ok("profile", "edit", "--name", "Nia Renamed");
			const view = () =>
				theirs.json<{ full_name: string; avatar_url?: string | null }>(
					"profile",
					"view",
				);
			expect(await view()).toMatchObject({ full_name: "Nia Renamed" });
			fs.writeFileSync(path.join(theirs.home, "pixel.png"), PIXEL);
			await theirs.ok("profile", "avatar", "set", "pixel.png");
			expect((await view()).avatar_url).toBeTruthy();
			await theirs.ok("profile", "avatar", "remove", "--yes");
			expect((await view()).avatar_url).toBeFalsy();
			await theirs.ok("profile", "permissions");

			// Being given a task is news.
			await newProject(cli, "N");
			await cli.ok("member", "add", "--user", username, "--role", "Editor");
			await cli.ok(
				"task",
				"create",
				"--title",
				"For you",
				"--assignee",
				username,
			);
			const news = () =>
				theirs.items<{ id: string; read_at?: string | null }>(
					"notification",
					"list",
				);
			await expect
				.poll(async () => (await news()).length, { timeout: 30_000 })
				.toBeGreaterThan(0);
			const [first] = await news();
			await theirs.ok("notification", "read", first.id);
			await theirs.ok("notification", "read-all");
			expect((await news()).filter((n) => !n.read_at)).toEqual([]);

			const settings = () =>
				theirs.json<{
					preferences: { type: string; enabled: boolean }[];
				}>("notification", "settings");
			await theirs.ok(
				"notification",
				"set",
				"--type",
				"assigned",
				"--enabled",
				"false",
			);
			expect((await settings()).preferences).toContainEqual({
				type: "assigned",
				enabled: false,
			});
			const tomorrow = new Date(Date.now() + 86_400_000)
				.toISOString()
				.slice(0, 10);
			await theirs.ok("notification", "dnd", "--until", tomorrow);
			expect(JSON.stringify(await settings())).toContain(tomorrow);
			await theirs.ok("notification", "dnd", "--indefinite", "false");
			expect(JSON.stringify(await settings())).not.toContain(tomorrow);
		} finally {
			await theirs.dispose();
		}
	});

	test("what the server says about itself", async ({ cli }) => {
		expect(await cli.json("server", "health")).toMatchObject({ status: "ok" });
		expect(await cli.json("server", "version")).toHaveProperty("current");
		expect(await cli.json("server", "releases")).toHaveProperty("releases");
		await cli.ok("server", "branding");
		await cli.ok("plugin", "list");
		expect((await cli.ok("config", "get", "server")).stdout.trim()).toBe(
			BASE_URL,
		);
		const project = await newProject(cli, "N");
		expect((await cli.ok("config", "get", "project")).stdout.trim()).toBe(
			project.id,
		);
		expect(
			(await cli.ok("account", "open", "security", "--no-browser")).stdout,
		).toContain(`${BASE_URL}/account/security`);
	});

	test("what has no command of its own", async ({ cli }) => {
		expect(await cli.json("api", "GET", "users/me")).toMatchObject({
			username: "admin",
		});
		expect((await cli.ok("mcp", "tools")).stdout).toContain("list_projects");
		const project = await newProject(cli, "N");
		expect((await cli.ok("mcp", "call", "list_projects")).stdout).toContain(
			project.name,
		);
	});
});
