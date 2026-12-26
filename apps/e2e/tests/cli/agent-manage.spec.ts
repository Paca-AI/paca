// spec: features/cli/agent.feature
//
// Everything `paca agent` does to an agent short of running it (agent.spec.ts
// and chat.spec.ts run one): its settings, tools, skills and variables, the
// catalogs they are picked from, and signing a coding CLI in with an account.

import fs from "node:fs";
import path from "node:path";
import { expect } from "@playwright/test";
import { cleanupProjects, newProject, test } from "../helpers/cli-test";
import { newRunId } from "../helpers/e2e-api";

const STAND_IN = path.resolve(__dirname, "../helpers/stand-in-acp.mjs");
const PIXEL = Buffer.from(
	"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAAAAAA6fptVAAAACklEQVR4nGNoAAAAggCBd81ytgAAAABJRU5ErkJggg==",
	"base64",
);

test.describe("Managing agents from the terminal", () => {
	test.afterAll(async ({ request }) => {
		await cleanupProjects(request, "M");
	});

	test("an agent is given tools, skills and variables, and is deleted", async ({
		cli,
	}) => {
		await newProject(cli, "M");
		const handle = `e2ecli-made-${newRunId()}`.toLowerCase();
		// Only an agent Paca runs itself has tools, skills and variables; no model
		// is ever called here.
		await cli.ok(
			"agent",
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
			"--role",
			"Editor",
		);
		expect(await cli.table("agent", "list")).toContainEqual(
			expect.objectContaining({ HANDLE: handle, NAME: handle, TYPE: "llm" }),
		);
		await cli.ok("agent", "edit", handle, "--description", "Writes code");
		const view = () =>
			cli.json<{ description: string; avatar_url?: string | null }>(
				"agent",
				"view",
				handle,
			);
		expect(await view()).toMatchObject({ description: "Writes code" });

		fs.writeFileSync(path.join(cli.home, "pixel.png"), PIXEL);
		await cli.ok("agent", "avatar", "set", handle, "pixel.png");
		expect((await view()).avatar_url).toBeTruthy();
		await cli.ok("agent", "avatar", "remove", handle, "--yes");
		expect((await view()).avatar_url).toBeFalsy();

		await cli.items("agent", "activity", handle);

		await cli.ok(
			"agent",
			"mcp-server",
			"add",
			handle,
			"--name",
			"docs",
			"--transport",
			"stdio",
			"--command",
			"npx",
			"--args",
			"-y,some-server",
			"--env",
			'{"TOKEN":"x"}',
		);
		const servers = () => cli.table("agent", "mcp-server", "list", handle);
		const [server] = await servers();
		expect(server).toMatchObject({ NAME: "docs", ENABLED: "true" });
		await cli.ok(
			"agent",
			"mcp-server",
			"edit",
			handle,
			server.ID,
			"--enabled",
			"false",
		);
		expect((await servers())[0]).toMatchObject({ ENABLED: "false" });
		await cli.ok("agent", "mcp-server", "remove", handle, server.ID, "--yes");
		expect(await cli.items("agent", "mcp-server", "list", handle)).toEqual([]);

		await cli.ok(
			"agent",
			"skill",
			"add",
			handle,
			"--name",
			"review",
			"--source",
			"inline",
			"--content",
			"Review carefully.",
			"--triggers",
			"review",
		);
		const [skill] = await cli.table("agent", "skill", "list", handle);
		expect(skill).toMatchObject({ NAME: "review", SOURCE: "inline" });
		await cli.ok(
			"agent",
			"skill",
			"edit",
			handle,
			skill.ID,
			"--content",
			"Review twice.",
		);
		expect(
			JSON.stringify(await cli.json("agent", "skill", "list", handle)),
		).toContain("Review twice.");
		await cli.ok("agent", "skill", "remove", handle, skill.ID, "--yes");
		expect(await cli.items("agent", "skill", "list", handle)).toEqual([]);

		await cli.ok(
			"agent",
			"env",
			"add",
			handle,
			"--key",
			"TOKEN",
			"--value",
			"first",
		);
		const [variable] = await cli.table("agent", "env", "list", handle);
		expect(variable).toMatchObject({ KEY: "TOKEN" });
		await cli.ok(
			"agent",
			"env",
			"edit",
			handle,
			variable.ID,
			"--value",
			"second",
		);
		// A value is never sent back.
		expect(
			(await cli.ok("agent", "env", "list", handle, "--json")).stdout,
		).not.toContain("second");
		await cli.ok("agent", "env", "remove", handle, variable.ID, "--yes");
		expect(await cli.items("agent", "env", "list", handle)).toEqual([]);

		await cli.ok("agent", "delete", handle, "--yes");
		expect((await cli.ok("agent", "list")).stdout).not.toContain(handle);
	});

	test("the catalogs say what agents can be given", async ({ cli }) => {
		expect(
			Object.keys(
				await cli.json<Record<string, unknown>>("catalog", "llm-models"),
			),
		).toContain("anthropic");
		expect(await cli.items("catalog", "skill-templates")).not.toEqual([]);
		expect((await cli.ok("catalog", "skills")).stdout).toContain("paca");
	});

	test("a coding CLI is signed in with an account", async ({ cli }) => {
		// Stand-ins for the programs `paca agent auth` starts: npx, which fetches
		// a provider's ACP adapter, and goose.
		const bin = path.join(cli.home, "bin");
		fs.mkdirSync(bin);
		const script = (name: string, body: string) =>
			fs.writeFileSync(path.join(bin, name), `#!/bin/sh\n${body}\n`, {
				mode: 0o755,
			});
		script("npx", `exec node "${STAND_IN}" /dev/null`);
		script("goose", 'echo "goose was asked to $1"');
		const env = {
			PATH: `${bin}${path.delimiter}${process.env.PATH}`,
			STAND_IN_SIGN_IN: "1",
		};

		const methods = await cli.run(["agent", "auth", "claude-code", "--list"], {
			env,
		});
		expect(methods.code, methods.stderr).toBe(0);
		expect(methods.stdout).toContain("claude-ai-login");
		const signedIn = await cli.run(["agent", "auth", "claude-code"], { env });
		expect(signedIn.code, signedIn.stderr).toBe(0);
		expect(signedIn.stderr).toContain('Signing in with "Claude account"');
		const goose = await cli.run(["agent", "auth", "goose"], { env });
		expect(goose.code, goose.stderr).toBe(0);
		expect(goose.stdout).toContain("goose was asked to configure");
	});
});
