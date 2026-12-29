// The bridge refuses a plain-HTTP server on another machine unless the user
// opts out, so the connect instructions have to say so. The run command's
// server URL comes from the instance's PUBLIC_URL, which the stack fixes at
// http://localhost, so the token response is stubbed to vary it.
import { expect, test } from "@playwright/test";
import {
	BASE_URL,
	cleanupProjectsByPrefix,
	createProject,
	createProjectAgent,
	newRunId,
	signIn,
} from "../helpers/e2e-api";

const PREFIX = "E2E_ACPTRANSPORT_";
const RUN_ID = newRunId();

test.describe("ACP bridge connect command over plain HTTP", () => {
	let projectId: string;
	let agentId: string;

	test.beforeAll(async ({ request }) => {
		await cleanupProjectsByPrefix(request, PREFIX);
		projectId = await createProject(request, `${PREFIX}${RUN_ID}`);
		agentId = (
			await createProjectAgent(request, projectId, `${PREFIX}BOT`, "acp")
		).id;
	});

	test.afterAll(async ({ request }) => {
		await cleanupProjectsByPrefix(request, PREFIX);
	});

	for (const { server, warns } of [
		{ server: "http://paca.lan", warns: true },
		{ server: "https://paca.example.com", warns: false },
		{ server: "http://localhost", warns: false },
	]) {
		test(`${warns ? "warns" : "does not warn"} for ${server}`, async ({
			page,
		}) => {
			const run = `paca-acp-bridge run --agent-id ${agentId} --server ${server}`;
			// With OAuth on, the page offers sign-in instead of a token.
			await page.route("**/.well-known/oauth-authorization-server", (route) =>
				route.fulfill({ status: 404, json: {} }),
			);
			await page.route("**/acp-bridge-token", (route) =>
				route.fulfill({
					json: {
						success: true,
						data: {
							token: "stub",
							run_command: `PACA_ACP_TOKEN=stub ${run}`,
							run_command_powershell: `$env:PACA_ACP_TOKEN='stub'; ${run}`,
						},
					},
				}),
			);

			await signIn(page);
			await page.goto(`${BASE_URL}/projects/${projectId}/agents/${agentId}`);
			await page.getByRole("button", { name: "Generate token" }).click();

			await expect(page.getByText(`PACA_ACP_TOKEN=stub ${run}`)).toBeVisible();
			const warning = page
				.getByRole("alert")
				.filter({ hasText: "--allow-insecure" });
			await expect(warning).toHaveCount(warns ? 1 : 0);
		});
	}
});
