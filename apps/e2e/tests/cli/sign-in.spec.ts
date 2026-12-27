// spec: features/cli/sign-in.feature
// seed: tests/seed.spec.ts
//
// How the `paca` CLI signs a person in: with OAuth in their browser, or with an
// API key. The real binary runs against the stack; the consent page is answered
// in a signed-in browser. OAuth is on in the e2e stack.

import fs from "node:fs";
import os from "node:os";
import {
	type APIRequest,
	type APIRequestContext,
	expect,
	test,
} from "@playwright/test";
import {
	API_URL,
	authRequest,
	BASE_URL,
	cleanupProjectsByPrefix,
	cleanupUsersByPrefix,
	createProject,
	createUserWithProjectPermissions,
	newRunId,
	RESTRICTED_PASSWORD,
	signIn,
} from "../helpers/e2e-api";
import { buildPaca, PacaCli, signInWithBrowser } from "../helpers/paca-cli";

const PREFIX = "E2E_CLISIGNIN_";
const LOGIN = ["auth", "login", "--server", BASE_URL];

interface Stored {
	access_token: string;
	refresh_token: string;
	expires_at: string;
}

const readConfig = (cli: PacaCli) =>
	JSON.parse(fs.readFileSync(cli.configFile, "utf8")) as {
		servers: Record<string, { user: Stored }>;
	};

/** Someone of their own, so that their connected apps are only this spec's. */
async function newPerson(
	request: APIRequestContext,
	playwright: { request: Pick<APIRequest, "newContext"> },
) {
	await authRequest(request);
	const run = newRunId();
	const project = `${PREFIX}PROJECT_${run}`;
	const projectId = await createProject(request, project);
	const username = `${PREFIX}USER_${run}`;
	await createUserWithProjectPermissions(request, playwright, {
		projectId,
		username,
		roleName: `${PREFIX}ROLE_${run}`,
		permissions: { "projects:read": true },
	});
	return { username, project };
}

test.describe("Signing the CLI in", () => {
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
		await cleanupUsersByPrefix(request, PREFIX);
	});

	test("in the browser, staying signed in until signing out", async ({
		page,
		request,
		playwright,
	}) => {
		const { username, project } = await newPerson(request, playwright);
		await signIn(page, username, RESTRICTED_PASSWORD);

		const login = await signInWithBrowser(cli, page, LOGIN);
		expect(login.code, login.stderr).toBe(0);
		expect(login.stderr).toContain(`Signed in to ${BASE_URL} as ${username}`);
		expect(await cli.json("auth", "status")).toMatchObject({
			server: BASE_URL,
			signed_in_as: username,
			method: "OAuth",
		});
		expect((await cli.ok("project", "list")).stdout).toContain(project);
		// The sign-in is readable by its owner only.
		expect(fs.statSync(cli.configFile).mode & 0o777).toBe(0o600);

		// An expired access token is renewed, and the refresh token rotates.
		const config = readConfig(cli);
		const first = { ...config.servers[BASE_URL].user };
		config.servers[BASE_URL].user.expires_at = "2020-01-01T00:00:00Z";
		fs.writeFileSync(cli.configFile, JSON.stringify(config));
		await cli.ok("project", "list");
		const renewed = readConfig(cli).servers[BASE_URL].user;
		expect(renewed.access_token).not.toBe(first.access_token);
		expect(renewed.refresh_token).not.toBe(first.refresh_token);

		const connected = page.getByRole("button", {
			name: `Disconnect Paca CLI on ${os.hostname()}`,
		});
		await page.goto(`${BASE_URL}/account/security`);
		await expect(connected).toBeVisible();

		const logout = await cli.ok("auth", "logout");
		expect(logout.stderr).toContain("Signed out of");
		expect((await cli.run(["project", "list"])).code).toBe(4);
		// Signing out ends the grant at the server, not only on this computer.
		const bot = await playwright.request.newContext();
		try {
			const res = await bot.get(`${API_URL}/users/me`, {
				headers: { Authorization: `Bearer ${renewed.access_token}` },
			});
			expect(res.status()).toBe(401);
		} finally {
			await bot.dispose();
		}
		// This was their only connected app: wait for the list, not its absence.
		await page.reload();
		await expect(page.getByText("No apps are connected.")).toBeVisible();
	});

	test("turned down in the browser, leaving the computer signed out", async ({
		page,
		request,
		playwright,
	}) => {
		const { username } = await newPerson(request, playwright);
		await signIn(page, username, RESTRICTED_PASSWORD);

		const login = await signInWithBrowser(cli, page, LOGIN, "Deny");
		expect(login.code).not.toBe(0);
		expect(login.stderr).toContain("access_denied");
		expect((await cli.run(["auth", "status"])).code).toBe(4);
	});

	test("with an API key, typed once or from the environment", async ({
		request,
	}) => {
		await authRequest(request);
		const created = await request.post(`${API_URL}/users/me/api-keys`, {
			data: { name: `${PREFIX}KEY_${newRunId()}` },
		});
		expect(created.ok(), await created.text()).toBeTruthy();
		const { id, key } = (await created.json()).data as {
			id: string;
			key: string;
		};
		const fromEnv = new PacaCli({
			PACA_API_URL: BASE_URL,
			PACA_API_KEY: key,
		});
		try {
			const withKey = [...LOGIN, "--with-api-key"];
			const wrong = await cli.run(withKey, { input: "paca_not_a_key\n" });
			expect(wrong.code).not.toBe(0);
			expect(fs.existsSync(cli.configFile), "a bad key was kept").toBe(false);

			const login = await cli.run(withKey, { input: `${key}\n` });
			expect(login.code, login.stderr).toBe(0);
			expect(await cli.json("auth", "status")).toMatchObject({
				method: "API key",
			});
			expect(await fromEnv.json("auth", "status")).toMatchObject({
				method: "PACA_API_KEY",
			});
			expect(fs.existsSync(fromEnv.configFile)).toBe(false);

			const revoked = await request.delete(
				`${API_URL}/users/me/api-keys/${id}`,
			);
			expect(revoked.ok(), await revoked.text()).toBeTruthy();
			expect((await cli.run(["project", "list"])).code).toBe(4);
		} finally {
			await request.delete(`${API_URL}/users/me/api-keys/${id}`);
			await fromEnv.dispose();
		}
	});
});
