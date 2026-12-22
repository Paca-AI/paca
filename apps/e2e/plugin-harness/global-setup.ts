import { type FullConfig, request } from "@playwright/test";
import fs from "node:fs";
import path from "node:path";
import baseSetup from "../global-setup";
import { installPlugin } from "../tests/helpers/plugin";

/** Signs in as the base suite does, then installs the plugin under test. */
export default async function globalSetup(config: FullConfig) {
	await baseSetup(config);

	const dir = process.env.E2E_PLUGIN_DIR;
	if (!dir) throw new Error("E2E_PLUGIN_DIR is not set: use plugin-e2e.sh");
	const manifest = JSON.parse(
		fs.readFileSync(path.join(dir, "plugin.json"), "utf8"),
	);

	const context = await request.newContext();
	try {
		await installPlugin(context, manifest);
	} finally {
		await context.dispose();
	}
}
