import { expect, test } from "@playwright/test";
import {
	API_URL,
	authRequest,
	cleanupProjectsByPrefix,
	createProject,
	newRunId,
} from "../../tests/helpers/e2e-api";
import { kubectl, NAMESPACE } from "./kubectl";

const PREFIX = "E2E_K8SPV_";

test.afterAll(async ({ request }) => {
	await cleanupProjectsByPrefix(request, PREFIX);
});

test("data survives replacing the database and API pods", async ({
	request,
}) => {
	test.setTimeout(600_000);
	await authRequest(request);
	const name = `${PREFIX}${newRunId()}`;
	const projectId = await createProject(request, name);

	for (const workload of ["statefulset/paca-postgres", "deployment/paca-api"]) {
		kubectl("rollout", "restart", workload, "-n", NAMESPACE);
		kubectl("rollout", "status", workload, "-n", NAMESPACE, "--timeout=5m");
	}

	// The gateway can take a moment to see the new API pod.
	await expect(async () => {
		await authRequest(request);
		const response = await request.get(`${API_URL}/projects/${projectId}`);
		expect((await response.json()).data.name).toBe(name);
	}).toPass({ timeout: 60_000 });
});
