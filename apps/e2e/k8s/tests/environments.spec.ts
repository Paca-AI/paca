// An environment is a PVC, a Deployment and (with port forwards) a NodePort
// Service that agent-runner creates at runtime. The sandbox image is the stub
// of ../agent-server-stub.

import { type APIRequestContext, expect, test } from "@playwright/test";
import {
	API_URL,
	authRequest,
	cleanupProjectsByPrefix,
	createProject,
	newRunId,
} from "../../tests/helpers/e2e-api";
import { cleanupEnvironmentsInProjectsByPrefix } from "../../tests/helpers/environments";
import { kubectl, list, NAMESPACE, SANDBOX_NAMESPACE } from "./kubectl";

const PREFIX = "E2E_K8SENV_";

test.describe.configure({ mode: "serial" });

let projectId: string;
let environmentUrl: string;
let selector: string;

async function environment(request: APIRequestContext) {
	const response = await request.get(environmentUrl);
	expect(response.ok()).toBeTruthy();
	return (await response.json()).data;
}

async function waitForStatus(request: APIRequestContext, status: string) {
	await expect
		.poll(
			async () => {
				const env = await environment(request);
				// Fail with agent-runner's own diagnosis, not a timeout.
				if (env.status === "error") throw new Error(env.error_message);
				return env.status;
			},
			{ timeout: 150_000 },
		)
		.toBe(status);
}

/**
 * Deleting an environment leaves its port forwards' rows behind, and each keeps
 * its host port. kind.yaml publishes only five, so give them back first.
 */
async function releasePortForwards(request: APIRequestContext) {
	if (!environmentUrl) return;
	const response = await request.get(`${environmentUrl}/port-forwards`);
	if (response.status() === 404) return; // already deleted
	expect(response.ok()).toBeTruthy();
	for (const { id } of (await response.json()).data.items) {
		const removed = await request.delete(
			`${environmentUrl}/port-forwards/${id}`,
		);
		expect(removed.ok()).toBeTruthy();
	}
}

test.beforeEach(async ({ request }) => {
	await authRequest(request);
});

test.afterAll(async ({ request }) => {
	await authRequest(request);
	await releasePortForwards(request);
	await cleanupEnvironmentsInProjectsByPrefix(request, PREFIX);
	await cleanupProjectsByPrefix(request, PREFIX);
});

test("creating an environment provisions it in the cluster", async ({
	request,
}) => {
	projectId = await createProject(request, `${PREFIX}${newRunId()}`);
	const base = `${API_URL}/projects/${projectId}/environments`;
	const created = await request.post(base, {
		data: {
			name: "k8s",
			cpu_limit: "100m",
			memory_limit: "256Mi",
			disk_limit_gb: 1,
		},
	});
	expect(created.ok()).toBeTruthy();
	const { id } = (await created.json()).data;
	environmentUrl = `${base}/${id}`;

	await waitForStatus(request, "running");
	expect((await environment(request)).backend).toBe("kubernetes");

	const [deployment] = list("deployments", SANDBOX_NAMESPACE).filter((d) =>
		d.metadata.name.includes(id),
	);
	expect(deployment?.status.readyReplicas).toBe(1);
	selector = `paca.ai/environment=${deployment.metadata.name}`;

	const claims = list("persistentvolumeclaims", SANDBOX_NAMESPACE, selector);
	expect(claims.map((c) => c.status.phase)).toEqual(["Bound"]);
});

test("the sandbox NetworkPolicy blocks only the Docker port", () => {
	const [pod] = list("pods", SANDBOX_NAMESPACE, selector);
	const fetch = (port: number) =>
		kubectl(
			"exec",
			"-n",
			NAMESPACE,
			"deployment/paca-api",
			"--",
			"wget",
			"-qO-",
			"-T",
			"3",
			`http://${pod.status.podIP}:${port}/status`,
		);

	// The stub listens on both ports, so only the policy can stop 2375.
	expect(fetch(3284)).toBe("ok");
	expect(() => fetch(2375)).toThrow();
});

test("a port forward is published as a NodePort", async ({ request }) => {
	const added = await request.post(`${environmentUrl}/port-forwards`, {
		data: { label: "web", container_port: 8000 },
	});
	expect(added.ok()).toBeTruthy();
	const { host_port } = (await added.json()).data;

	const restarted = await request.post(`${environmentUrl}/restart`);
	expect(restarted.ok()).toBeTruthy();

	await expect
		.poll(
			async () => {
				try {
					const response = await request.get(
						`http://localhost:${host_port}/status`,
					);
					return (await response.text()).trim();
				} catch {
					return "";
				}
			},
			{ timeout: 60_000 },
		)
		.toBe("ok");
});

test("stop and start scale the Deployment and keep the volume", async ({
	request,
}) => {
	await waitForStatus(request, "running");
	const marker = "/home/paca/workspaces/marker";
	const [pod] = list("pods", SANDBOX_NAMESPACE, selector);
	kubectl(
		"exec",
		"-n",
		SANDBOX_NAMESPACE,
		pod.metadata.name,
		"--",
		"sh",
		"-c",
		`echo kept > ${marker}`,
	);

	expect((await request.post(`${environmentUrl}/stop`)).ok()).toBeTruthy();
	await waitForStatus(request, "stopped");
	await expect
		.poll(() => list("pods", SANDBOX_NAMESPACE, selector).length, {
			timeout: 60_000,
		})
		.toBe(0);

	expect((await request.post(`${environmentUrl}/start`)).ok()).toBeTruthy();
	await waitForStatus(request, "running");
	const [restarted] = list("pods", SANDBOX_NAMESPACE, selector);
	expect(
		kubectl(
			"exec",
			"-n",
			SANDBOX_NAMESPACE,
			restarted.metadata.name,
			"--",
			"cat",
			marker,
		),
	).toBe("kept");
});

test("deleting the environment removes its objects", async ({ request }) => {
	await releasePortForwards(request);
	expect((await request.delete(environmentUrl)).ok()).toBeTruthy();

	for (const kind of ["deployments", "services", "persistentvolumeclaims"]) {
		await expect
			.poll(
				() =>
					list(kind, SANDBOX_NAMESPACE).filter((o) =>
						selector.endsWith(o.metadata.name),
					).length,
				{ message: kind, timeout: 90_000 },
			)
			.toBe(0);
	}
});
