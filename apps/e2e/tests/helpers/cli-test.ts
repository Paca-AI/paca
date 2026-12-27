// What the specs in tests/cli share: a computer with `paca` on it, signed in
// as the administrator with an API key (tests/cli/sign-in.spec.ts and
// account.spec.ts cover signing in), and projects to work in.

import { type APIRequestContext, test as base } from "@playwright/test";
import {
	API_URL,
	authRequest,
	BASE_URL,
	cleanupProjectsByPrefix,
	newRunId,
} from "./e2e-api";
import { cleanupEnvironmentsInProjectsByPrefix } from "./environments";
import { buildPaca, PacaCli } from "./paca-cli";

export const test = base.extend<{ cli: PacaCli }, { apiKey: string }>({
	apiKey: [
		async ({ playwright }, use) => {
			buildPaca();
			const request = await playwright.request.newContext();
			await authRequest(request);
			const created = await request.post(`${API_URL}/users/me/api-keys`, {
				data: { name: `E2E_CLI_KEY_${newRunId()}` },
			});
			if (!created.ok()) throw new Error(await created.text());
			const { id, key } = (await created.json()).data;
			await use(key);
			await authRequest(request);
			await request.delete(`${API_URL}/users/me/api-keys/${id}`);
			await request.dispose();
		},
		// The first worker builds the CLI.
		{ scope: "worker", timeout: 180_000 },
	],
	cli: async ({ apiKey }, use) => {
		const cli = new PacaCli({
			PACA_API_URL: BASE_URL,
			PACA_API_KEY: apiKey,
		});
		await use(cli);
		await cli.dispose();
	},
});

export interface Project {
	id: string;
	/** The task key prefix, such as TW1A2. */
	prefix: string;
	name: string;
}

/**
 * Creates a project for a test and makes it the one later commands work in.
 * `tag` is a letter or two, telling the specs' projects apart.
 */
export async function newProject(cli: PacaCli, tag: string): Promise<Project> {
	const run = newRunId();
	const name = `E2E_CLI${tag}_${run}`;
	const prefix = `${tag}${run.slice(-4)}`.toUpperCase();
	const { id } = await cli.json<{ id: string }>(
		"project",
		"create",
		"--name",
		name,
		"--prefix",
		prefix,
	);
	await cli.ok("config", "set", "project", prefix);
	return { id, prefix, name };
}

/** Deletes the projects `newProject` made with `tag`, sandboxes first. */
export async function cleanupProjects(
	request: APIRequestContext,
	tag: string,
): Promise<void> {
	await authRequest(request);
	await cleanupEnvironmentsInProjectsByPrefix(request, `E2E_CLI${tag}_`);
	await cleanupProjectsByPrefix(request, `E2E_CLI${tag}_`);
}
