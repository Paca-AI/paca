// spec: features/cli/admin.feature
//
// Every `admin` command but the Git ones (git.spec.ts): people, roles, service
// accounts, the workspace's own agents, its settings, sign-in providers and
// plugins. What changes for everyone on the instance is put back, or set to
// what it already is.

import fs from "node:fs";
import path from "node:path";
import { expect } from "@playwright/test";
import { test } from "../helpers/cli-test";
import { allowPolicy, newRunId } from "../helpers/e2e-api";
import { compose, stackReachable } from "../helpers/git-stack";
import type { PacaCli } from "../helpers/paca-cli";

const PIXEL = Buffer.from(
	"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAAAAAA6fptVAAAACklEQVR4nGNoAAAAggCBd81ytgAAAABJRU5ErkJggg==",
	"base64",
);

const picture = (cli: PacaCli) => {
	fs.writeFileSync(path.join(cli.home, "pixel.png"), PIXEL);
	return "pixel.png";
};

test.describe("Administering the workspace from the terminal", () => {
	test("people are added, given roles and networks, and removed", async ({
		cli,
	}) => {
		const username = `E2E_CLIADM_${newRunId()}`;
		const user = (...args: string[]) => cli.ok("admin", "user", ...args);
		await user(
			"create",
			"--username",
			username,
			"--password",
			"E2eTemporary123!",
			"--name",
			"Ada Added",
		);
		const view = () =>
			cli.json<Record<string, unknown>>("admin", "user", "view", username);
		try {
			await user(
				"edit",
				username,
				"--name",
				"Ada Edited",
				"--email",
				`${username.toLowerCase()}@example.com`,
			);
			expect(await view()).toMatchObject({ full_name: "Ada Edited" });
			expect(
				await cli.table("admin", "user", "list", "--search", username),
			).toEqual([expect.objectContaining({ USERNAME: username })]);
			expect(
				await cli.items("admin", "user", "scroll", "--search", username),
			).toHaveLength(1);

			await user("set-roles", username, "--role", "USER");
			expect((await user("roles", username)).stdout).toContain("USER");
			await user("set-networks", username, "--cidr", "203.0.113.0/24");
			expect((await user("networks", username)).stdout).toContain(
				"203.0.113.0/24",
			);
			await user(
				"reset-password",
				username,
				"--new-password",
				"E2eChanged123!",
			);
			await user("reset-mfa", username, "--yes");
		} finally {
			await user("delete", username, "--yes");
		}
		expect(
			await cli.items("admin", "user", "list", "--search", username),
		).toEqual([]);
	});

	test("the workspace's roles are defined and tried out", async ({ cli }) => {
		const role = (...args: string[]) => cli.ok("admin", "role", ...args);
		const name = `E2E_CLIROLE_${newRunId()}`;
		const policy = JSON.stringify(allowPolicy(["users:read"]));
		expect((await role("actions")).stdout).toContain("users:read");
		await role("attributes");
		expect(
			await cli.json("admin", "role", "validate", "--policy", policy),
		).toMatchObject({ valid: true });
		await role(
			"simulate",
			"--policy",
			policy,
			"--action",
			"users:read",
			"--resource",
			"user/*",
		);

		await role("create", "--name", name, "--policy", policy);
		await role("edit", name, "--description", "Reads people");
		expect(await cli.json("admin", "role", "view", name)).toMatchObject({
			description: "Reads people",
		});
		expect(await cli.table("admin", "role", "list")).toContainEqual(
			expect.objectContaining({ NAME: name }),
		);
		// The role new accounts start with is set to what it is already: changing
		// it would change the accounts other specs make meanwhile.
		const current = (
			await cli.items<{ name: string; is_default: boolean }>(
				"admin",
				"role",
				"list",
			)
		).find((r) => r.is_default);
		await role("set-default", current?.name ?? "USER");
		await role("delete", name, "--yes");
		expect((await role("list")).stdout).not.toContain(name);
	});

	test("service accounts are made, given roles and removed", async ({
		cli,
	}) => {
		const account = (...args: string[]) =>
			cli.ok("admin", "service-account", ...args);
		const name = `E2E_CLISVC_${newRunId()}`;
		await account("create", "--name", name);
		const view = () =>
			cli.json<{ description: string; avatar_url?: string | null }>(
				"admin",
				"service-account",
				"view",
				name,
			);
		try {
			await account("edit", name, "--description", "Runs the builds");
			expect(await view()).toMatchObject({ description: "Runs the builds" });
			expect(
				await cli.table("admin", "service-account", "list"),
			).toContainEqual(expect.objectContaining({ NAME: name }));
			await account("set-roles", name, "--role", "USER");
			expect((await account("roles", name)).stdout).toContain("USER");
			await account("avatar", "set", name, picture(cli));
			expect((await view()).avatar_url).toBeTruthy();
			await account("avatar", "remove", name, "--yes");
			expect((await view()).avatar_url).toBeFalsy();
		} finally {
			await account("delete", name, "--yes");
		}
	});

	test("a workspace agent is configured, and deleted", async ({ cli }) => {
		const agent = (...args: string[]) => cli.ok("admin", "agent", ...args);
		const handle = `e2ecli-ws-${newRunId()}`.toLowerCase();
		await agent(
			"create",
			"--name",
			handle,
			"--handle",
			handle,
			"--type",
			"llm",
			"--llm-provider",
			"anthropic",
			"--llm-model",
			"claude-sonnet-5",
			"--llm-api-key",
			"not-a-key",
		);
		const view = () =>
			cli.json<{ description: string; avatar_url?: string | null }>(
				"admin",
				"agent",
				"view",
				handle,
			);
		try {
			await agent("edit", handle, "--description", "Answers everyone");
			expect(await view()).toMatchObject({ description: "Answers everyone" });
			expect(await cli.table("admin", "agent", "list")).toContainEqual(
				expect.objectContaining({ HANDLE: handle, TYPE: "llm" }),
			);
			await agent("set-roles", handle, "--role", "USER");
			expect((await agent("roles", handle)).stdout).toContain("USER");
			await agent("avatar", "set", handle, picture(cli));
			expect((await view()).avatar_url).toBeTruthy();
			await agent("avatar", "remove", handle, "--yes");
			expect((await view()).avatar_url).toBeFalsy();

			await agent(
				"mcp-server",
				"add",
				handle,
				"--name",
				"docs",
				"--transport",
				"http",
				"--url",
				"https://mcp.example.com",
			);
			const servers = () =>
				cli.table("admin", "agent", "mcp-server", "list", handle);
			const [server] = await servers();
			expect(server).toMatchObject({ NAME: "docs", TRANSPORT: "http" });
			await agent(
				"mcp-server",
				"edit",
				handle,
				server.ID,
				"--enabled",
				"false",
			);
			expect((await servers())[0]).toMatchObject({ ENABLED: "false" });
			await agent("mcp-server", "remove", handle, server.ID, "--yes");

			await agent(
				"skill",
				"add",
				handle,
				"--name",
				"triage",
				"--source",
				"inline",
				"--content",
				"Sort the bugs.",
			);
			const [skill] = await cli.table(
				"admin",
				"agent",
				"skill",
				"list",
				handle,
			);
			expect(skill).toMatchObject({ NAME: "triage" });
			await agent("skill", "edit", handle, skill.ID, "--enabled", "false");
			await agent("skill", "remove", handle, skill.ID, "--yes");
			expect(
				await cli.items("admin", "agent", "skill", "list", handle),
			).toEqual([]);

			await agent("env", "add", handle, "--key", "REGION", "--value", "eu");
			const [variable] = await cli.table(
				"admin",
				"agent",
				"env",
				"list",
				handle,
			);
			expect(variable).toMatchObject({ KEY: "REGION" });
			await agent("env", "edit", handle, variable.ID, "--value", "us");
			await agent("env", "remove", handle, variable.ID, "--yes");
			expect(await cli.items("admin", "agent", "env", "list", handle)).toEqual(
				[],
			);
		} finally {
			await agent("delete", handle, "--yes");
		}

		// Only an agent that runs on a computer has a bridge to ask about.
		const bridged = `${handle}-acp`;
		await agent(
			"create",
			"--name",
			bridged,
			"--handle",
			bridged,
			"--type",
			"acp",
			"--acp-provider",
			"claude-code",
		);
		expect(await cli.json("admin", "agent", "status", bridged)).toMatchObject({
			connected: false,
		});
		await agent("delete", bridged, "--yes");
	});
});

test.describe("The workspace's settings from the terminal", () => {
	// These change what everyone sees for a moment, so they stay off the stack
	// where the web specs run beside them.
	test.beforeAll(() => {
		test.skip(!stackReachable(), "only on the compose stack");
	});

	test("branding, sign-in and notification settings", async ({ cli }) => {
		const settings = (...args: string[]) =>
			cli.ok("admin", "settings", ...args);
		const branding = () =>
			cli.json<Record<string, unknown>>("server", "branding");
		await settings("edit", "--feedback", "true");
		expect(await branding()).toMatchObject({ feedback_enabled: true });
		for (const image of ["logo", "favicon"]) {
			const before = await branding();
			await settings(image, "set", picture(cli));
			expect(await branding()).not.toEqual(before);
			await settings(image, "remove", "--yes");
			expect(await branding()).toEqual(before);
		}

		const redirects = (...args: string[]) =>
			cli.ok("admin", "oauth", "redirects", ...args);
		const own = "https://e2e.example.com/callback";
		await redirects("set", "--uri", own);
		expect((await redirects("view")).stdout).toContain(own);
		await redirects("reset", "--yes");
		expect((await redirects("view")).stdout).not.toContain(own);

		const policy = () => cli.json("admin", "security", "view");
		const before = await policy();
		await cli.ok("admin", "security", "set", "-f", "require_mfa:=false");
		expect(await policy()).toEqual(before);

		expect(await cli.json("admin", "notification", "health")).toMatchObject({
			status: "ok",
		});
	});

	test("a single sign-on provider is added, changed and removed", async ({
		cli,
	}) => {
		const slug = `e2ecli-${newRunId()}`.toLowerCase();
		await cli.ok(
			"admin",
			"sso",
			"create",
			"--slug",
			slug,
			"--display-name",
			"Company",
			// The stack's mock identity provider, as the API reaches it.
			"--issuer-url",
			`http://mock-oidc:9090/${slug}`,
			"--client-id",
			"paca",
			"--client-secret",
			"not-a-secret",
			"--enabled",
			"false",
		);
		const listed = async () =>
			(await cli.table("admin", "sso", "list")).find((p) => p.SLUG === slug);
		const id = (await listed())?.ID ?? "";
		await cli.ok("admin", "sso", "edit", id, "--display-name", "Company SSO");
		expect(await listed()).toMatchObject({
			NAME: "Company SSO",
			ENABLED: "false",
		});
		await cli.ok("admin", "sso", "delete", id, "--yes");
		expect(await listed()).toBeUndefined();
	});

	test("plugins are installed, upgraded, arranged and removed", async ({
		cli,
	}) => {
		test.setTimeout(240_000);
		const plugin = (...args: string[]) => cli.ok("admin", "plugin", ...args);
		// One the stack's plugin folder does not hold: a developer's own build
		// of a plugin must not be overwritten.
		const held = compose(["exec", "-T", "api", "ls", "/plugins"]).split("\n");
		const [name, other] = [
			"com.paca.gitea",
			"com.paca.bitbucket",
			"com.paca.webhook",
			"com.paca.checklist",
		].filter((candidate) => !held.includes(candidate));
		test.skip(!other, "the plugin folder already holds the marketplace's");

		expect((await plugin("marketplace")).stdout).toContain(name);
		const listed = async (wanted: string) =>
			(await cli.table("plugin", "list")).find((p) => p.NAME === wanted);
		try {
			await plugin("install", "--name", other, "--approve", "ENCRYPTION_KEY");
			expect(await listed(other)).toBeTruthy();

			// An older version by manifest, then the marketplace's.
			await plugin(
				"install-manifest",
				"--name",
				name,
				"--version",
				"0.0.1",
				"--manifest",
				JSON.stringify({ id: name, version: "0.0.1" }),
			);
			await plugin(
				"extension-settings",
				"--plugin",
				name,
				"--point",
				"sidebar",
				"--settings",
				'{"order":1}',
			);
			await plugin("upgrade", name, "--approve", "ENCRYPTION_KEY");
			expect((await listed(name))?.VERSION).not.toBe("0.0.1");
			await plugin("edit", name, "--enabled", "false");
			expect(await listed(name)).toMatchObject({ ENABLED: "false" });
		} finally {
			for (const installed of [name, other]) {
				if (await listed(installed)) {
					await plugin("delete", installed, "--yes");
				}
			}
		}
		expect(await listed(name)).toBeUndefined();
	});
});
