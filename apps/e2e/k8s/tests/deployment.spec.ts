import { expect, test } from "@playwright/test";
import { kubectl, list, NAMESPACE, SANDBOX_NAMESPACE } from "./kubectl";

const AGENT_RUNNER = `system:serviceaccount:${NAMESPACE}:paca-agent-runner`;

/** `kubectl auth can-i` exits non-zero on "no", which is an answer here. */
function canI(
	verb: string,
	resource: string,
	namespace: string,
	...flags: string[]
): boolean {
	try {
		return (
			kubectl(
				"auth",
				"can-i",
				verb,
				resource,
				...flags,
				"-n",
				namespace,
				"--as",
				AGENT_RUNNER,
			) === "yes"
		);
	} catch (error) {
		const stdout = String((error as { stdout?: string }).stdout ?? "").trim();
		if (stdout === "no") return false;
		throw error;
	}
}

test("every workload of the chart is ready", () => {
	const workloads = [
		...list("deployments", NAMESPACE),
		...list("statefulsets", NAMESPACE),
	];

	expect(workloads.map((w) => w.metadata.name).sort()).toEqual(
		expect.arrayContaining([
			"paca-agent-runner",
			"paca-api",
			"paca-gateway",
			"paca-mcp",
			"paca-postgres",
			"paca-realtime",
			"paca-valkey",
			"paca-web",
		]),
	);
	for (const workload of workloads) {
		expect(workload.status.readyReplicas, workload.metadata.name).toBe(
			workload.spec.replicas,
		);
	}
});

test("agent-runner can manage sandboxes, and only in their namespace", () => {
	for (const [verb, resource, ...flags] of [
		["create", "jobs.batch"],
		["create", "deployments.apps"],
		["create", "services"],
		["create", "persistentvolumeclaims"],
		["create", "pods", "--subresource=exec"],
	]) {
		const rule = [verb, resource, ...flags].join(" ");
		expect(canI(verb, resource, SANDBOX_NAMESPACE, ...flags), rule).toBe(true);
		expect(canI(verb, resource, NAMESPACE, ...flags), rule).toBe(false);
	}
	expect(canI("get", "secrets", SANDBOX_NAMESPACE)).toBe(false);
	expect(canI("get", "secrets", NAMESPACE)).toBe(false);
});
