import { defineConfig, devices } from "@playwright/test";

// Specs that need the kind cluster of scripts/k8s-up.sh. They check what only a
// Kubernetes deployment can break; behaviour of the app itself is covered by
// playwright.config.ts.

// The shared helpers read these when they are imported.
process.env.E2E_BASE_URL ??= "http://localhost:8088";

export default defineConfig({
	testDir: "./k8s/tests",
	// persistence.spec.ts restarts pods, so nothing may run beside it.
	workers: 1,
	fullyParallel: false,
	forbidOnly: !!process.env.CI,
	retries: 0,
	timeout: 180_000,
	expect: { timeout: 15_000 },
	outputDir: "test-results/k8s",
	reporter: [
		["list"],
		["html", { outputFolder: "playwright-report/k8s", open: "never" }],
	],
	use: {
		...devices["Desktop Chrome"],
		baseURL: process.env.E2E_BASE_URL,
		trace: "retain-on-failure",
		screenshot: "only-on-failure",
	},
});
