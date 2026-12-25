import { execFileSync } from "node:child_process";
import path from "node:path";

export const NAMESPACE = "paca";
export const SANDBOX_NAMESPACE = "paca-sandbox";

// Always the kind cluster's own kubeconfig and context: these specs delete pods,
// so they must never reach whatever cluster the developer's kubectl points at.
const KUBECONFIG = path.resolve(__dirname, "../../.k8s/kubeconfig");
const CONTEXT = "kind-paca-e2e";

export function kubectl(...args: string[]): string {
	return execFileSync(
		"kubectl",
		["--kubeconfig", KUBECONFIG, "--context", CONTEXT, ...args],
		{ encoding: "utf8", timeout: 320_000, stdio: ["ignore", "pipe", "pipe"] },
	).trim();
}

export interface K8sObject {
	metadata: { name: string; labels?: Record<string, string> };
	spec: {
		replicas?: number;
		ports?: Array<{ port: number; nodePort?: number }>;
	};
	status: { readyReplicas?: number; podIP?: string; phase?: string };
}

export function list(
	kind: string,
	namespace: string,
	selector?: string,
): K8sObject[] {
	const args = ["get", kind, "-n", namespace, "-o", "json"];
	if (selector) args.push("-l", selector);
	return JSON.parse(kubectl(...args)).items;
}
