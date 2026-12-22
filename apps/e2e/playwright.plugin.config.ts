/**
 * Runs one plugin's specs, copied into plugin-tests/<plugin id>/ by
 * scripts/plugin-e2e.sh. See the "Plugin specs" section of README.md.
 */
import { defineConfig, devices } from "@playwright/test";
import base from "./playwright.config";

export default defineConfig({
	...base,
	testDir: "./plugin-tests",
	/* A plugin's specs share one installed plugin and its global settings. */
	workers: Number(process.env.E2E_WORKERS) || 1,
	globalSetup: "./plugin-harness/global-setup.ts",
	projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"] } }],
});
