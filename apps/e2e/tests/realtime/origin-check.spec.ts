// Cross-site WebSocket hijacking (HIGH-11 of GHSA-q6g7-6rw4-r4ff). A browser
// sends the session cookie with a WebSocket whichever page opens it, and CORS
// does not apply to WebSockets, so the realtime service must check the Origin
// itself. A token the client sends on its own needs no such check.

import { createServer } from "node:http";
import type { AddressInfo } from "node:net";
import { expect, type Page, test } from "@playwright/test";
import {
	BASE_URL,
	createProject,
	createUserWithProjectPermissions,
	RESTRICTED_PASSWORD,
	signIn,
} from "../helpers/e2e-api";
import { loginContext } from "../helpers/profile-users";
import { accessTokenOf, cookieHeaderOf, Probe } from "../helpers/realtime";
import { useSyncScaffold } from "../helpers/sync";

const { name } = useSyncScaffold("E2E_RTORIGIN_");

/** Opens the realtime WebSocket from a page and returns the server's answer. */
const connectFromPage = (page: Page) =>
	page.evaluate(
		(url) =>
			new Promise<string>((resolve) => {
				const ws = new WebSocket(url);
				ws.onerror = () => resolve("error");
				ws.onmessage = ({ data }) => {
					const packet = String(data);
					if (packet.startsWith("0")) ws.send("40");
					else if (packet.startsWith("4")) {
						ws.close();
						resolve(packet);
					}
				};
			}),
		`${BASE_URL.replace(/^http/, "ws")}/ws/socket.io/?EIO=4&transport=websocket`,
	);

test("a page from elsewhere cannot use the signed-in user's cookie", async ({
	page,
	request,
	playwright,
}) => {
	const projectId = await createProject(request, name("p"));
	await createUserWithProjectPermissions(request, playwright, {
		projectId,
		username: name("ann"),
		roleName: name("role"),
		permissions: { "tasks:read": true },
	});
	await signIn(page, name("ann"), RESTRICTED_PASSWORD);

	// The app's own page connects.
	expect(await connectFromPage(page)).toMatch(/^40/);

	// Another port of the gateway's own host: what a forwarded environment port
	// looks like, and near enough for the browser to send the cookie along. A
	// real server, as Chromium blocks a faked (page.route) page from localhost.
	const other = createServer((_, res) => {
		res.writeHead(200, { "Content-Type": "text/html" });
		res.end("<p>not paca</p>");
	});
	await new Promise<void>((resolve) => other.listen(0, resolve));
	try {
		await page.goto(
			`http://localhost:${(other.address() as AddressInfo).port}/`,
		);
		expect(await connectFromPage(page)).toContain("origin not allowed");
	} finally {
		other.closeAllConnections();
		other.close();
	}
});

test("the cookie is accepted only from an allowed origin, a sent token from any", async ({
	playwright,
}) => {
	const api = await loginContext(
		playwright,
		"admin",
		process.env.E2E_ADMIN_PASSWORD ?? "e2e-admin-password",
	);
	const cookie = await cookieHeaderOf(api);
	const token = await accessTokenOf(api);
	await api.dispose();

	for (const origin of ["https://evil.example", "null", "http://localhost:1"]) {
		const outcome = await Probe.tryConnect({ cookie, origin });
		expect(outcome.error, origin).toBe("origin not allowed");
	}
	// The gateway's own origin, and no Origin at all (not a browser).
	for (const origin of [new URL(BASE_URL).origin, undefined]) {
		const probe = await Probe.connect({ cookie, origin });
		probe.socket.close();
	}
	const probe = await Probe.connect({
		token,
		origin: "chrome-extension://abcdefgh",
	});
	probe.socket.close();
});
