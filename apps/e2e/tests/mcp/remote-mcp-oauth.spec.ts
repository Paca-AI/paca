// spec: features/mcp/remote-mcp-oauth.feature
// seed: tests/seed.spec.ts
//
// Remote MCP sign-in with OAuth (#906) through the gateway.
//
// What Claude's connector does: read the 401 challenge, discover the
// authorization server, register itself (RFC 7591), send the user to
// /oauth/authorize (PKCE S256 + resource), get a code back at its redirect URI
// after the user approves on the web consent page, exchange it at /oauth/token
// and call /mcp with the access token. The consent step runs in a real
// browser; the redirect URI is a loopback address nothing listens on, so the
// spec intercepts that navigation to read the code. OAuth is on in the e2e
// stack (OAUTH_ENABLED in deploy/docker-compose.e2e.yml).

import { createHash, randomBytes } from "node:crypto";
import {
	type APIRequestContext,
	expect,
	type Page,
	test,
} from "@playwright/test";
import {
	API_URL,
	authRequest,
	BASE_URL,
	cleanupProjectsByPrefix,
	createProject,
	newRunId,
	signIn,
} from "../helpers/e2e-api";

const PREFIX = "E2E_RMCPOAUTH_";
const MCP_URL = `${BASE_URL}/mcp`;
const REDIRECT_ORIGIN = "http://127.0.0.1:53682";
const REDIRECT_URI = `${REDIRECT_ORIGIN}/callback`;

const initializeBody = {
	jsonrpc: "2.0",
	id: 1,
	method: "initialize",
	params: {
		protocolVersion: "2025-03-26",
		capabilities: {},
		clientInfo: { name: "e2e-remote-mcp-oauth", version: "0.0.0" },
	},
};

const mcpHeaders = (token?: string, session?: string) => ({
	Accept: "application/json, text/event-stream",
	"Content-Type": "application/json",
	...(token ? { Authorization: `Bearer ${token}` } : {}),
	...(session ? { "Mcp-Session-Id": session } : {}),
});

interface Tokens {
	access_token: string;
	refresh_token?: string;
	token_type: string;
	expires_in: number;
	scope?: string;
}

interface Registered {
	id: string;
	name: string;
}

const b64url = (b: Buffer) => b.toString("base64url");

function pkce() {
	const verifier = b64url(randomBytes(32));
	return {
		verifier,
		challenge: b64url(createHash("sha256").update(verifier).digest()),
	};
}

async function register(
	api: APIRequestContext,
	name: string,
	redirectUri = REDIRECT_URI,
): Promise<Registered> {
	const res = await api.post(`${BASE_URL}/oauth/register`, {
		data: {
			client_name: name,
			redirect_uris: [redirectUri],
			grant_types: ["authorization_code", "refresh_token"],
			token_endpoint_auth_method: "none",
		},
	});
	expect(res.status(), await res.text()).toBe(201);
	return { id: (await res.json()).client_id as string, name };
}

function authorizeURL(
	client: Registered,
	challenge: string,
	extra: Record<string, string | undefined> = {},
): string {
	const params: Record<string, string | undefined> = {
		response_type: "code",
		client_id: client.id,
		redirect_uri: REDIRECT_URI,
		scope: "mcp offline_access",
		state: "e2e-state",
		code_challenge: challenge,
		code_challenge_method: "S256",
		resource: MCP_URL,
		...extra,
	};
	const q = new URLSearchParams();
	for (const [k, v] of Object.entries(params)) if (v !== undefined) q.set(k, v);
	return `${BASE_URL}/oauth/authorize?${q}`;
}

/**
 * Sends the signed-in browser through /oauth/authorize and the consent page,
 * and returns where the browser was sent next: the redirect URI, which the
 * spec answers itself.
 */
async function decide(
	page: Page,
	client: Registered,
	url: string,
	button: "Approve" | "Deny",
): Promise<URL> {
	await page.route(`${REDIRECT_ORIGIN}/**`, (route) =>
		route.fulfill({ status: 200, body: "callback" }),
	);
	await page.goto(url);
	await expect(
		page.getByRole("heading", { name: `Connect ${client.name} to Paca` }),
	).toBeVisible();
	await page.getByRole("button", { name: button, exact: true }).click();
	await page.waitForURL(`${REDIRECT_ORIGIN}/**`);
	return new URL(page.url());
}

async function tokenRequest(
	api: APIRequestContext,
	form: Record<string, string>,
) {
	return api.post(`${BASE_URL}/oauth/token`, { form });
}

/** The whole sign-in: approve in the browser, then exchange the code. */
async function signInWithOAuth(
	page: Page,
	api: APIRequestContext,
	client: Registered,
): Promise<Tokens> {
	const { verifier, challenge } = pkce();
	const back = await decide(
		page,
		client,
		authorizeURL(client, challenge),
		"Approve",
	);
	expect(back.searchParams.get("state")).toBe("e2e-state");
	const code = back.searchParams.get("code");
	expect(code, back.href).toBeTruthy();
	const res = await tokenRequest(api, {
		grant_type: "authorization_code",
		code: code ?? "",
		redirect_uri: REDIRECT_URI,
		client_id: client.id,
		code_verifier: verifier,
		resource: MCP_URL,
	});
	expect(res.status(), await res.text()).toBe(200);
	return (await res.json()) as Tokens;
}

/** Initializes a /mcp session; returns the status and the session id. */
async function initializeMcp(api: APIRequestContext, token: string) {
	const res = await api.post(MCP_URL, {
		headers: mcpHeaders(token),
		data: initializeBody,
	});
	return { status: res.status(), session: res.headers()["mcp-session-id"] };
}

async function listProjectsText(
	api: APIRequestContext,
	token: string,
): Promise<string> {
	const { status, session } = await initializeMcp(api, token);
	expect(status).toBe(200);
	await api.post(MCP_URL, {
		headers: mcpHeaders(token, session),
		data: { jsonrpc: "2.0", method: "notifications/initialized" },
	});
	const res = await api.post(MCP_URL, {
		headers: mcpHeaders(token, session),
		data: {
			jsonrpc: "2.0",
			id: 2,
			method: "tools/call",
			params: { name: "list_projects", arguments: { pageSize: 100 } },
		},
	});
	const text = await res.text();
	await api.delete(MCP_URL, { headers: mcpHeaders(token, session) });
	return text;
}

test.describe("Remote MCP with OAuth", () => {
	test.beforeEach(async ({ request }) => {
		await cleanupProjectsByPrefix(request, PREFIX);
	});

	// DCR leaves client rows behind (there is no API to delete one); the
	// grants are removed so no token outlives its spec.
	test.afterEach(async ({ request }) => {
		await authRequest(request);
		const list = await request.get(`${API_URL}/users/me/oauth-connectors`);
		if (!list.ok()) return;
		const connectors: Array<{ clientId: string; clientName: string }> =
			(await list.json()).data ?? [];
		await Promise.all(
			connectors
				.filter((c) => c.clientName.startsWith(PREFIX))
				.map((c) =>
					request.delete(`${API_URL}/users/me/oauth-connectors/${c.clientId}`),
				),
		);
	});

	test("a client finds the authorization server from the 401 challenge", async ({
		playwright,
	}) => {
		const api = await playwright.request.newContext();
		try {
			const denied = await api.post(MCP_URL, {
				headers: mcpHeaders(),
				data: initializeBody,
			});
			expect(denied.status()).toBe(401);
			const challenge = denied.headers()["www-authenticate"] ?? "";
			const metadataUrl = /resource_metadata="([^"]+)"/.exec(challenge)?.[1];
			expect(metadataUrl, challenge).toBeTruthy();

			const resource = await api.get(metadataUrl ?? "");
			expect(resource.status()).toBe(200);
			const rBody = await resource.json();
			expect(rBody.resource).toBe(MCP_URL);
			expect(rBody.authorization_servers).toEqual([BASE_URL]);
			expect(rBody.bearer_methods_supported).toEqual(["header"]);

			const meta = await api.get(
				`${rBody.authorization_servers[0]}/.well-known/oauth-authorization-server`,
			);
			expect(meta.status()).toBe(200);
			const as = await meta.json();
			expect(as.issuer).toBe(BASE_URL);
			expect(as.authorization_endpoint).toBe(`${BASE_URL}/oauth/authorize`);
			expect(as.token_endpoint).toBe(`${BASE_URL}/oauth/token`);
			expect(as.registration_endpoint).toBe(`${BASE_URL}/oauth/register`);
			expect(as.code_challenge_methods_supported).toEqual(["S256"]);
			expect(as.grant_types_supported).toEqual([
				"authorization_code",
				"refresh_token",
			]);
		} finally {
			await api.dispose();
		}
	});

	test("client registration accepts a loopback redirect and refuses the rest", async ({
		playwright,
	}) => {
		const api = await playwright.request.newContext();
		try {
			const ok = await api.post(`${BASE_URL}/oauth/register`, {
				data: {
					client_name: `${PREFIX}dcr`,
					redirect_uris: [REDIRECT_URI],
					token_endpoint_auth_method: "none",
				},
			});
			expect(ok.status()).toBe(201);
			const body = await ok.json();
			expect(body.client_id).toBeTruthy();
			// A public client has no secret to keep.
			expect(body.client_secret).toBeUndefined();

			const confidential = await api.post(`${BASE_URL}/oauth/register`, {
				data: {
					client_name: `${PREFIX}dcr-secret`,
					redirect_uris: [REDIRECT_URI],
				},
			});
			expect(confidential.status()).toBe(201);
			expect((await confidential.json()).client_secret).toBeTruthy();

			const refused: Array<[string, Record<string, unknown>]> = [
				[
					"an http redirect to a real host",
					{ redirect_uris: ["http://evil.example/callback"] },
				],
				[
					"an https redirect off the allow-list",
					{ redirect_uris: ["https://evil.example/callback"] },
				],
				["no redirect at all", { redirect_uris: [] }],
				["a wildcard redirect", { redirect_uris: ["http://127.0.0.1/*"] }],
				[
					"an unsupported grant type",
					{ redirect_uris: [REDIRECT_URI], grant_types: ["password"] },
				],
				[
					"an unsupported scope",
					{ redirect_uris: [REDIRECT_URI], scope: "admin" },
				],
			];
			for (const [what, extra] of refused) {
				const res = await api.post(`${BASE_URL}/oauth/register`, {
					data: { client_name: `${PREFIX}bad`, ...extra },
				});
				expect(res.status(), what).toBe(400);
				expect((await res.json()).error, what).toMatch(/^invalid_/);
			}
		} finally {
			await api.dispose();
		}
	});

	test("authorize refuses a request without PKCE, with another resource, or from an unknown client", async ({
		playwright,
	}) => {
		const api = await playwright.request.newContext();
		try {
			const client = await register(api, `${PREFIX}authz`);
			const { challenge } = pkce();
			const get = (url: string) => api.get(url, { maxRedirects: 0 });

			const noPkce = await get(
				authorizeURL(client, challenge, { code_challenge: undefined }),
			);
			expect(noPkce.headers().location ?? "").toContain(
				"error=invalid_request",
			);

			const plain = await get(
				authorizeURL(client, challenge, { code_challenge_method: "plain" }),
			);
			expect(plain.headers().location ?? "").toContain("error=invalid_request");

			const wrongResource = await get(
				authorizeURL(client, challenge, {
					resource: "https://other.example/mcp",
				}),
			);
			expect(wrongResource.headers().location ?? "").toContain(
				"error=invalid_target",
			);

			// A client the server does not know must never be redirected to
			// its (attacker-chosen) redirect URI.
			const unknown = await get(
				authorizeURL({ id: crypto.randomUUID(), name: "x" }, challenge),
			);
			expect(unknown.status()).toBeGreaterThanOrEqual(400);
			expect(unknown.headers().location ?? "").not.toContain(REDIRECT_ORIGIN);

			// A redirect URI the client did not register is refused outright.
			const wrongRedirect = await get(
				authorizeURL(client, challenge, {
					redirect_uri: "http://127.0.0.1:9/other",
				}),
			);
			expect(wrongRedirect.status()).toBeGreaterThanOrEqual(400);
			expect(wrongRedirect.headers().location ?? "").not.toContain(
				"127.0.0.1:9",
			);
		} finally {
			await api.dispose();
		}
	});

	test("approving in the browser gives tokens that work on /mcp as the user, and the grant is listed", async ({
		page,
		request,
		playwright,
	}) => {
		const run = newRunId();
		const projectName = `${PREFIX}proj_${run}`;
		const api = await playwright.request.newContext();
		try {
			await authRequest(request);
			await createProject(request, projectName);
			const client = await register(api, `${PREFIX}flow_${run}`);
			await signIn(page);

			const tokens = await signInWithOAuth(page, api, client);
			expect(tokens.token_type.toLowerCase()).toBe("bearer");
			expect(tokens.expires_in).toBeGreaterThan(0);
			expect(tokens.refresh_token).toBeTruthy();
			expect(tokens.scope ?? "").toContain("mcp");

			const text = await listProjectsText(api, tokens.access_token);
			expect(text).toContain(projectName);

			const list = await request.get(`${API_URL}/users/me/oauth-connectors`);
			expect(list.ok()).toBeTruthy();
			const mine = (
				(await list.json()).data as Array<{
					clientId: string;
					clientName: string;
					redirectHost: string;
					scopes: string[];
				}>
			).find((c) => c.clientId === client.id);
			expect(mine?.clientName).toBe(client.name);
			expect(mine?.redirectHost).toBe("127.0.0.1:53682");
			expect(mine?.scopes).toContain("mcp");
		} finally {
			await api.dispose();
		}
	});

	test("denying redirects with access_denied and no code", async ({
		page,
		playwright,
	}) => {
		const api = await playwright.request.newContext();
		try {
			const client = await register(api, `${PREFIX}deny_${newRunId()}`);
			await signIn(page);
			const back = await decide(
				page,
				client,
				authorizeURL(client, pkce().challenge),
				"Deny",
			);
			expect(back.searchParams.get("error")).toBe("access_denied");
			expect(back.searchParams.get("code")).toBeNull();
			expect(back.searchParams.get("state")).toBe("e2e-state");
		} finally {
			await api.dispose();
		}
	});

	test("the token endpoint refuses a wrong verifier, a reused code, a changed redirect and another resource", async ({
		page,
		playwright,
	}) => {
		const api = await playwright.request.newContext();
		try {
			const client = await register(api, `${PREFIX}tok_${newRunId()}`);
			await signIn(page);
			const exchange = (
				code: string,
				verifier: string,
				extra: Record<string, string> = {},
			) =>
				tokenRequest(api, {
					grant_type: "authorization_code",
					code,
					redirect_uri: REDIRECT_URI,
					client_id: client.id,
					code_verifier: verifier,
					...extra,
				});
			const newCode = async () => {
				const { verifier, challenge } = pkce();
				const back = await decide(
					page,
					client,
					authorizeURL(client, challenge),
					"Approve",
				);
				return { verifier, code: back.searchParams.get("code") ?? "" };
			};

			// A different verifier than the one the challenge came from.
			const a = await newCode();
			const wrong = await exchange(a.code, pkce().verifier);
			expect(wrong.status()).toBe(400);
			expect((await wrong.json()).error).toBe("invalid_grant");

			// A code is good once: the second use fails (and, per OAuth 2.1,
			// takes the tokens the first use made with it).
			const b = await newCode();
			expect((await exchange(b.code, b.verifier)).status()).toBe(200);
			const reused = await exchange(b.code, b.verifier);
			expect(reused.status()).toBe(400);
			expect((await reused.json()).error).toBe("invalid_grant");

			// The redirect URI must be the one the code was issued for.
			const c = await newCode();
			const moved = await exchange(c.code, c.verifier, {
				redirect_uri: "http://127.0.0.1:9/other",
			});
			expect(moved.status()).toBe(400);

			// A resource other than this server's MCP endpoint.
			const d = await newCode();
			const other = await exchange(d.code, d.verifier, {
				resource: "https://other.example/mcp",
			});
			expect(other.status()).toBe(400);
			expect((await other.json()).error).toBe("invalid_target");
		} finally {
			await api.dispose();
		}
	});

	test("a refresh token is single-use: it gives new tokens and the old one stops working", async ({
		page,
		playwright,
	}) => {
		const api = await playwright.request.newContext();
		try {
			const client = await register(api, `${PREFIX}refresh_${newRunId()}`);
			await signIn(page);
			const first = await signInWithOAuth(page, api, client);

			const refresh = (token: string) =>
				tokenRequest(api, {
					grant_type: "refresh_token",
					refresh_token: token,
					client_id: client.id,
				});
			const res = await refresh(first.refresh_token ?? "");
			expect(res.status(), await res.text()).toBe(200);
			const second = (await res.json()) as Tokens;
			expect(second.access_token).not.toBe(first.access_token);
			expect(second.refresh_token).toBeTruthy();
			expect(second.refresh_token).not.toBe(first.refresh_token);
			expect((await initializeMcp(api, second.access_token)).status).toBe(200);

			// Presenting the spent token again is refused.
			const replay = await refresh(first.refresh_token ?? "");
			expect(replay.status()).toBe(400);
			expect((await replay.json()).error).toBe("invalid_grant");
		} finally {
			await api.dispose();
		}
	});

	test("revoking the grant from the user's connector list or at /oauth/revoke ends access", async ({
		page,
		request,
		playwright,
	}) => {
		const api = await playwright.request.newContext();
		try {
			await authRequest(request);
			await signIn(page);

			// From the connector list: the access and refresh tokens both die.
			const listed = await register(api, `${PREFIX}revoke_a_${newRunId()}`);
			const a = await signInWithOAuth(page, api, listed);
			expect((await initializeMcp(api, a.access_token)).status).toBe(200);
			const del = await request.delete(
				`${API_URL}/users/me/oauth-connectors/${listed.id}`,
			);
			expect(del.status()).toBe(204);
			expect((await initializeMcp(api, a.access_token)).status).toBe(401);
			const afterDel = await tokenRequest(api, {
				grant_type: "refresh_token",
				refresh_token: a.refresh_token ?? "",
				client_id: listed.id,
			});
			expect(afterDel.status()).toBe(400);

			// With RFC 7009: revoking the refresh token revokes the grant.
			const direct = await register(api, `${PREFIX}revoke_b_${newRunId()}`);
			const b = await signInWithOAuth(page, api, direct);
			const revoked = await api.post(`${BASE_URL}/oauth/revoke`, {
				form: { token: b.refresh_token ?? "", client_id: direct.id },
			});
			expect(revoked.status()).toBe(200);
			expect((await initializeMcp(api, b.access_token)).status).toBe(401);
		} finally {
			await api.dispose();
		}
	});

	test("an OAuth token cannot approve connectors or manage them, only a person's own session can", async ({
		page,
		request,
		playwright,
	}) => {
		const api = await playwright.request.newContext();
		try {
			const client = await register(api, `${PREFIX}scope_${newRunId()}`);
			await signIn(page);
			const tokens = await signInWithOAuth(page, api, client);
			const bearer = { Authorization: `Bearer ${tokens.access_token}` };

			// Consent: a connector must not be able to approve itself or another.
			const consent = await api.post(`${API_URL}/oauth/consent`, {
				headers: bearer,
				data: { query: "response_type=code", approve: true },
			});
			expect([401, 403]).toContain(consent.status());

			// The connector list is the user's, not the connector's.
			const connectors = await api.get(`${API_URL}/users/me/oauth-connectors`, {
				headers: bearer,
			});
			expect([401, 403]).toContain(connectors.status());
			await authRequest(request);
		} finally {
			await api.dispose();
		}
	});
});
